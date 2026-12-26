import { useEffect, useRef, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Loader2, X } from "lucide-react";
import { api } from "../api";
import type { InstallBatchState, InstallReview } from "../types";
import { installAction, installReviewRequiresRefresh, needsConsent, previewRelease, selectedInstallItems } from "../workflow";

export interface InstallRequest {
  machine: string;
  ids: string[];
  title: string;
  isCurrent: () => boolean;
  refresh: () => void;
}

export function InstallReviewModal({ request, close, started, isMac }: {
  request: InstallRequest;
  close: () => void;
  started: (state: InstallBatchState) => void;
  isMac: boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [review, setReview] = useState<InstallReview>();
  const [selected, setSelected] = useState(new Set<string>());
  const [root, setRoot] = useState("");
  const [attempt, retry] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [rejected, setRejected] = useState(false);
  const previous = useRef<{items: InstallReview["items"]; selected: ReadonlySet<string>}>(undefined);
  const allBlocked = review?.items.every(row => Boolean(row.reason));
  const requiresRefresh = rejected || !request.isCurrent() || installReviewRequiresRefresh(error) ||
    (allBlocked && review?.items.some(row => installReviewRequiresRefresh(row.reason)));
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  useEffect(() => {
    let active = true;
    if (!request.isCurrent()) return;
    api.prepareInstall(request.machine, request.ids, root).then(result => {
      if (!active) return;
      setSelected(selectedInstallItems(result.items, previous.current));
      setReview(result);
    }).catch(e => { if (active) setError(String(e)); });
    return () => { active = false; };
  }, [request, root, attempt]);

  function recheck(nextRoot = root) {
    if (review) previous.current = { items: review.items, selected };
    setReview(undefined);
    setError("");
    setRoot(nextRoot);
    retry(n => n + 1);
  }

  async function submit() {
    if (!review || busy || !selected.size) return;
    if (!request.isCurrent()) {
      setRejected(true);
      return;
    }
    setBusy(true);
    try {
      started(await api.startBatchInstall(review.id, review.items.filter(i => selected.has(i.appId)).map(i => i.appId)));
    } catch (e) {
      setError(String(e));
      // StartBatchInstall consumes the confirmation before revalidating the plan.
      setRejected(true);
      setBusy(false);
    }
  }
  const chosen = review?.items.filter(i => selected.has(i.appId)) || [];
  const action = !chosen.length ? (review?.items.length === 1 && needsConsent(review.items[0]) ? "请先勾选确认" : "请选择软件")
    : chosen.length > 1 ? "确认安装所选" : chosen[0].kind === "website" ? "打开网站"
    : chosen[0].kind === "portable" && !isMac ? chosen[0].chooseRoot ? "确认解压" : "确认替换"
    : previewRelease(chosen[0]) ? "安装预览版" : chosen[0].localVersion ? "确认更新" : "确认安装";
  return (
    <dialog ref={dialog} onCancel={e => { e.preventDefault(); if (!busy) close(); }}
      aria-labelledby="install-title" className="m-auto w-[min(92vw,560px)] rounded-[22px] p-0 backdrop:bg-black/35 backdrop:backdrop-blur-sm"
      style={{ background: "var(--bg-surface)", color: "var(--ink-primary)", boxShadow: "var(--shadow-float)" }}>
      <section className="flex max-h-[85vh] flex-col gap-4 p-5 text-xs">
        <header className="flex items-center justify-between gap-4">
          <h3 id="install-title" className="truncate text-base font-semibold">{request.title}</h3>
          <button type="button" aria-label="关闭" onClick={close} disabled={busy} className="apple-press p-1"><X size={16}/></button>
        </header>
        {!review && !error && !requiresRefresh && <p role="status" className="flex items-center gap-2 py-5"><Loader2 className="animate-spin" size={16}/>正在核对目标版本和安装包，还没有开始安装…</p>}
        {review && <>
          {review.items.some(i => i.chooseRoot) && (
            <div>
              {review.roots.length > 1 ? <label>便携软件存放目录
                <select disabled={busy || requiresRefresh} value={review.root} className="ml-2 max-w-[70%] rounded-lg border p-1.5"
                  style={{background:"var(--bg-surface)"}} onChange={e => recheck(e.target.value)}>
                  {review.roots.map(r => <option key={r} value={r}>{r}</option>)}
                </select>
              </label> : <span>如需更换位置，请先在「设置」中添加便携软件目录。</span>}
            </div>
          )}
          <div className="min-h-0 space-y-2 overflow-auto">
            {review.items.map(row => {
              const preview = previewRelease(row);
              return <div key={row.appId} className="rounded-xl p-3.5 leading-relaxed" style={{background:"var(--bg-surface-alt)"}}>
                <label className="flex cursor-pointer items-center gap-2 text-[13px] font-semibold">
                  {(review.items.length > 1 || attempt > 0 || needsConsent(row)) && <input type="checkbox" disabled={busy || requiresRefresh || !!row.reason}
                    checked={selected.has(row.appId)} onChange={e => {
                      const checked = e.target.checked;
                      setSelected(current => {
                        const next = new Set(current);
                        if (checked) next.add(row.appId); else next.delete(row.appId);
                        return next;
                      });
                    }}/>}
                  <span className="break-all">{row.displayName} {row.localVersion && row.localVersion + " → "}{row.version || "版本未知"}</span>
                  {preview && <span className="shrink-0" style={{color:"var(--warn)"}}>预览版 · 勾选后安装</span>}
                </label>
                {row.alternative && !row.reason && <p className="mt-1 font-medium" style={{color:"var(--warn)"}}>{row.alternative}，请勾选确认。</p>}
                <div className="mt-1 font-medium" style={{color:row.reason ? "var(--warn)" : "var(--accent)"}}>{installAction(row,isMac)}</div>
                {row.target && <div className="mt-1 select-text break-all">{row.channel === "winget_manifest" ? "原程序入口" : "位置"} · {row.target}</div>}
                <div className="mt-1 select-text break-all text-[11px]" style={{color:"var(--ink-secondary)"}}>
                  {row.channel.startsWith("github_") ? "GitHub · " : row.channel === "winget" ? "WinGet · " : ""}{row.source} {row.tag}
                  {row.downloadUrl ? <div>{row.downloadUrl}</div> : row.file && <div>{row.file}</div>}
                  {row.digest && <details className="mt-1"><summary className="cursor-pointer">SHA-256</summary>{row.digest}</details>}
                </div>
                {row.reason && <div className="mt-1 break-all" style={{color:"var(--warn)"}}>{row.reason}
                  {row.manualUrl && <div className="mt-2">
                    <button className="underline" onClick={() => void Browser.OpenURL(row.manualUrl!).catch(e => setError(String(e)))}>打开厂商网站</button>
                    <span className="ml-2 select-text">{row.manualUrl}</span>
                  </div>}
                  {row.channel.startsWith("github_") && /^[\w.-]+\/[\w.-]+$/.test(row.source) &&
                    <button className="ml-2 underline" onClick={() => void Browser.OpenURL("https://github.com/" + row.source + "/releases").catch(e => setError(String(e)))}>查看发布页</button>}
                </div>}
              </div>;
            })}
          </div>
        </>}
        {(error || requiresRefresh) && <div role="alert" className="space-y-1 break-all" style={{color:"var(--danger)"}}>
          {error && <p>{error}</p>}
          {requiresRefresh && <p>{request.machine
            ? "请返回差异清单，用最新的本机扫描结果重新对比后再选择。"
            : "请返回本机软件，重新检查更新后再选择。"
          }</p>}
        </div>}
        <footer className="flex items-center justify-end gap-3">
          {busy && <span role="status" className="mr-auto">正在复核本机状态…</span>}
          <button disabled={busy} onClick={close} className="apple-press px-3 py-2">取消</button>
          {requiresRefresh ?
            <button disabled={busy} className="apple-press rounded-full px-4 py-2 font-semibold text-white" style={{background:"var(--accent)"}}
              onClick={request.refresh}>{request.machine ? "返回并刷新对比" : "返回并检查更新"}</button>
            : error || allBlocked ?
            <button disabled={busy} className="apple-press px-3 py-2 font-semibold" onClick={() => recheck()}>重新核对</button>
            : review && <button disabled={busy || !chosen.length} onClick={submit}
              className="apple-press rounded-full px-4 py-2 font-semibold text-white disabled:opacity-40" style={{background:"var(--accent)"}}>
              {action}{review.items.length > 1 && "（" + chosen.length + "）"}
            </button>}
        </footer>
      </section>
    </dialog>
  );
}
