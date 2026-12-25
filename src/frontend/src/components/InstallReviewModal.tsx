import { useEffect, useRef, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { Loader2, X } from "lucide-react";
import { api } from "../api";
import type { InstallBatchState, InstallReview } from "../types";
import { installAction, previewRelease } from "../workflow";

export interface InstallRequest {
  machine: string;
  ids: string[];
  title: string;
  isCurrent: () => boolean;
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
  const previous = useRef<Set<string> | null>(null);
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  useEffect(() => {
    let active = true;
    setReview(undefined);
    setError("");
    api.prepareInstall(request.machine, request.ids, root).then(result => {
      if (!active) return;
      const chosen = result.items.filter(i => !i.reason && (previous.current
        ? previous.current.has(i.appId) : !previewRelease(i)));
      setSelected(new Set(chosen.map(i => i.appId)));
      setReview(result);
    }).catch(e => { if (active) setError(String(e)); });
    return () => { active = false; };
  }, [request, root, attempt]);

  async function submit() {
    if (!review || busy || !selected.size) return;
    setBusy(true);
    try {
      if (!request.isCurrent()) throw new Error("清单已刷新，请返回列表重新选择");
      started(await api.startBatchInstall(review.id, review.items.filter(i => selected.has(i.appId)).map(i => i.appId)));
    } catch (e) {
      setError(String(e));
      setBusy(false);
    }
  }
  const chosen = review?.items.filter(i => selected.has(i.appId)) || [];
  const action = !chosen.length ? (review?.items.length === 1 && previewRelease(review.items[0]) ? "请先勾选预览版" : "请选择软件")
    : chosen.length > 1 ? "确认安装所选 (" + chosen.length + ")" : chosen[0].kind === "website" ? "打开下载页"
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
        {!review && !error && <p role="status" className="flex items-center gap-2 py-5"><Loader2 className="animate-spin" size={16}/>正在核对目标版本和安装包，还没有开始安装…</p>}
        {review && <>
          {review.items.some(i => i.chooseRoot) && (
            <div>
              {review.roots.length > 1 ? <label>便携软件存放目录
                <select disabled={busy} value={review.root} className="ml-2 max-w-[70%] rounded-lg border p-1.5"
                  style={{background:"var(--bg-surface)"}} onChange={e => {
                    previous.current = review.items.length > 1 ? selected : null;
                    setRoot(e.target.value);
                  }}>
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
                  {(review.items.length > 1 || preview) && <input type="checkbox" disabled={busy || !!row.reason}
                    checked={selected.has(row.appId)} onChange={e => {
                      const next = new Set(selected);
                      if (e.target.checked) next.add(row.appId); else next.delete(row.appId);
                      setSelected(next);
                    }}/>}
                  <span className="break-all">{row.displayName} {row.localVersion && row.localVersion + " → "}{row.version || "版本未知"}</span>
                  {preview && <span className="shrink-0" style={{color:"var(--warn)"}}>预览版 · 勾选后安装</span>}
                </label>
                <div className="mt-1 font-medium" style={{color:row.reason ? "var(--warn)" : "var(--accent)"}}>{installAction(row,isMac)}</div>
                {row.target && <div className="mt-1 select-text break-all">位置 · {row.target}</div>}
                <div className="mt-1 select-text break-all text-[11px]" style={{color:"var(--ink-secondary)"}}>
                  {row.channel === "github_release" ? "GitHub · " : row.channel === "winget" ? "WinGet · " : ""}{row.source} {row.tag}
                  {row.file && <div>{row.file}</div>}
                  {row.digest && <details className="mt-1"><summary className="cursor-pointer">SHA-256</summary>{row.digest}</details>}
                </div>
                {row.reason && <div className="mt-1 break-all" style={{color:"var(--warn)"}}>{row.reason}
                  {row.channel === "winget" && row.manualUrl && <div className="mt-2">
                    <button className="underline" onClick={() => void Browser.OpenURL(row.manualUrl!).catch(e => setError(String(e)))}>打开下载页</button>
                    <span className="ml-2 select-text">{row.manualUrl}</span>
                  </div>}
                  {row.channel === "github_release" && /^[\w.-]+\/[\w.-]+$/.test(row.source) &&
                    <button className="ml-2 underline" onClick={() => void Browser.OpenURL("https://github.com/" + row.source + "/releases").catch(e => setError(String(e)))}>查看发布页</button>}
                </div>}
              </div>;
            })}
          </div>
        </>}
        {error && <p role="alert" className="break-all" style={{color:"var(--danger)"}}>{error}</p>}
        <footer className="flex items-center justify-end gap-3">
          {busy && <span role="status" className="mr-auto">正在复核本机状态…</span>}
          <button disabled={busy} onClick={close} className="apple-press px-3 py-2">取消</button>
          {error || review?.items.every(i => i.reason) ?
            <button className="apple-press px-3 py-2 font-semibold" onClick={() => retry(n => n + 1)}>重新核对</button>
            : review && <button disabled={busy || !chosen.length} onClick={submit}
              className="apple-press rounded-full px-4 py-2 font-semibold text-white disabled:opacity-40" style={{background:"var(--accent)"}}>
              {action}{review.items.length > 1 && "（" + chosen.length + "）"}
            </button>}
        </footer>
      </section>
    </dialog>
  );
}
