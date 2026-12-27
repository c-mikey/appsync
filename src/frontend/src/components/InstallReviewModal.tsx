import { Sheet } from "./Sheet";
import { useEffect, useRef, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { ChevronDown, ExternalLink, FolderPlus, Loader2, X } from "lucide-react";
import { api } from "../api";
import { ActionReview, type Review } from "./ActionReview";
import { chooseFolder } from "./SettingsSheet";
import type { DiffItem, InstallBatchState, InstallReview, PublicConfig } from "../types";
import { installAction, installReviewRequiresRefresh, needsConsent, previewRelease, productTitle, readableVersion, selectedInstallItems } from "../workflow";

export interface InstallRequest {
  machine: string;
  ids: string[];
  items?: DiffItem[];
  title: string;
  isCurrent: () => boolean;
  refresh: () => void;
}

export function InstallReviewModal({ request, close, started, isMac, onDirectoryAdded }: {
  request: InstallRequest;
  close: (directoryAdded: boolean) => void;
  onDirectoryAdded: (config: PublicConfig) => void;
  started: (state: InstallBatchState) => void;
  isMac: boolean;
}) {
  const [review, setReview] = useState<InstallReview>();
  const [selected, setSelected] = useState(new Set<string>());
  const [root, setRoot] = useState("");
  const [attempt, retry] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [rejected, setRejected] = useState(false);
  const [folderReview, setFolderReview] = useState<Review | null>(null);
  const [folderError, setFolderError] = useState("");
  const [picking, setPicking] = useState(false);
  const [openedPage, setOpenedPage] = useState(false);
  const directoryAdded = useRef(false);
  const previous = useRef<{items: InstallReview["items"]; selected: ReadonlySet<string>}>(undefined);
  const allBlocked = review?.items.every(row => Boolean(row.reason));
  const requiresRefresh = rejected || !request.isCurrent() || installReviewRequiresRefresh(error) ||
    (allBlocked && review?.items.some(row => installReviewRequiresRefresh(row.reason)));
  useEffect(() => {
    let active = true;
    if (!request.isCurrent()) return;
    const pending = api.prepareInstall(request.machine, request.ids, root);
    pending.then(result => {
      if (!active) return;
      setSelected(selectedInstallItems(result.items, previous.current));
      setReview(result);
    }).catch(e => { if (active) setError(String(e)); });
    return () => {
      active = false;
      void pending.cancel?.().catch(() => {});
    };
  }, [request, root, attempt]);

  function recheck(nextRoot = root) {
    if (review) previous.current = { items: review.items, selected };
    setReview(undefined);
    setFolderError("");
    setError("");
    setRoot(nextRoot);
    retry(n => n + 1);
  }

  function dismiss() {
    if (!busy && !picking) close(directoryAdded.current);
  }

  async function chooseDestination() {
    if (!review || picking || busy || requiresRefresh) return;
    setPicking(true);
    setFolderError("");
    try {
      const path = await chooseFolder("选择便携软件存放位置");
      if (!path) return;
      const key = (s: string) => s.toLowerCase().replace(/\//g, "\\").replace(/\\+$/, "");
      const existing = review.roots.find(r => key(r) === key(path));
      if (existing) {
        if (existing !== review.root) recheck(existing);
        return;
      }
      setFolderReview({
        title: "将这个文件夹加入扫描范围？",
        details: path + "\n\nAppSync 会在这里为每款便携软件创建独立文件夹。以后刷新列表时，也会扫描这里已有的软件。可在「设置」中移除此位置，移除不会删除文件。",
        confirm: "添加并重新核对",
        execute: async () => {
          const cfg = await api.addPortableDirectory(path);
          directoryAdded.current = true;
          onDirectoryAdded(cfg);
          recheck(cfg.portableDirs.find(dir => key(dir) === key(path)) || path);
        },
      });
    } catch {
      setFolderError("无法打开文件夹选择器，请重试或在设置中填写完整路径。");
    } finally {
      setPicking(false);
    }
  }

  async function submit() {
    if (!review || busy || picking || !selected.size) return;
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
  const action = !chosen.length ? (review?.items.length === 1 ? "请先勾选确认" : "请选择软件")
    : chosen.length > 1 ? "确认安装所选" : chosen[0].kind === "microsoft_store" ? "打开 Microsoft Store"
    : chosen[0].kind === "website" ? "打开网站"
    : chosen[0].kind === "portable" && !isMac ? chosen[0].chooseRoot ? "确认解压" : "确认替换"
    : previewRelease(chosen[0]) ? "安装预览版" : chosen[0].localVersion ? "确认更新" : "确认安装";
  return (
    <>
    <Sheet label={request.title} width={600} onClose={dismiss} busy={busy || picking}>
      <section className="apple-glass animate-quicklook flex max-h-[88vh] flex-col gap-4 rounded-[20px] p-5 text-[13px]">
        <header className="flex items-center justify-between gap-4">
          <h3 id="install-title" className="truncate text-base font-semibold">{request.title}</h3>
          <button type="button" aria-label="关闭安装核对" onClick={dismiss} disabled={busy || picking} className="apple-press grid place-items-center rounded-full bg-[var(--bg-surface-alt)]"><X size={16}/></button>
        </header>
        {!review && !error && !requiresRefresh && <p role="status" className="flex items-center gap-2 py-5"><Loader2 className="animate-spin" size={16}/>正在核对目标版本和安装包，还没有开始安装…</p>}
        {review && <>
          {review.items.some(i => i.chooseRoot) && (
            <div className="space-y-1.5">
              <div className="flex items-center gap-2">
                <label className="flex min-w-0 flex-1 items-center gap-3">
                  <span className="shrink-0 font-medium">存放位置</span>
                  <span className="relative block min-w-0 flex-1">
                    <select disabled={busy || picking || requiresRefresh} value={review.root} title={review.root}
                      className="w-full appearance-none truncate rounded-lg border border-[var(--border-strong)] bg-[var(--bg-surface)] py-1.5 pr-8 pl-2.5 text-xs"
                      onChange={e => recheck(e.target.value)}>
                      {review.roots.map(r => <option key={r} value={r}>{r}</option>)}
                    </select>
                    <ChevronDown size={15} className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2"/>
                  </span>
                </label>
                <button type="button" onClick={() => void chooseDestination()} disabled={busy || picking || requiresRefresh}
                  className="apple-press flex shrink-0 items-center gap-1.5 rounded-lg border border-[var(--border-strong)] px-2.5 py-1.5 text-xs font-medium">
                  <FolderPlus size={14}/>添加文件夹
                </button>
              </div>
              {folderError && <p role="alert" className="text-xs text-[var(--danger)]">{folderError}</p>}
              {attempt > 0 && !allBlocked && !chosen.length && <p role="status" className="text-xs text-[var(--ink-secondary)]">已重新核对，请勾选要继续的项目。</p>}
            </div>
          )}
          <div className="min-h-0 space-y-2 overflow-auto">
            {review.items.map(row => {
              const preview = previewRelease(row);
              const original = row.localVersion || request.items?.find(item => item.appId === row.appId)?.remoteVersion || row.version;
              return <div key={row.appId} className="rounded-xl p-3.5 leading-relaxed" style={{background:"var(--bg-surface-alt)"}}>
                <label className="flex items-center gap-2 text-[13px] font-semibold">
                  {(review.items.length > 1 || attempt > 0 || needsConsent(row)) && <input type="checkbox" aria-label={"确认选择 " + row.displayName} disabled={busy || picking || requiresRefresh || !!row.reason}
                    checked={selected.has(row.appId)} onChange={e => {
                      const checked = e.target.checked;
                      setSelected(current => {
                        const next = new Set(current);
                        if (checked) next.add(row.appId); else next.delete(row.appId);
                        return next;
                      });
                    }}/>}
                  <span className="break-words" title={row.displayName}>{productTitle(row.displayName, original)} {row.localVersion ? row.localVersion + " → " : ["website","microsoft_store"].includes(row.kind) ? " · 对方版本 " : ""}{readableVersion(row.version)}</span>
                  {preview && !row.reason && <span className="shrink-0" style={{color:"var(--warn)"}}>预览版 · 勾选后安装</span>}
                </label>
                {row.alternative && !row.reason && <p className="mt-1 font-medium" style={{color:"var(--warn)"}}>{row.alternative}，请勾选确认。</p>}
                <div className="mt-1 font-medium" style={{color:row.reason ? "var(--warn)" : "var(--accent)"}}>{installAction(row,isMac)}</div>
                {row.target && <div className="mt-1 select-text break-all">{row.channel === "winget_manifest" ? "原程序入口" : "位置"} · {row.target}</div>}
                <div className="mt-1 select-text break-all text-xs" style={{color:"var(--ink-secondary)"}}>
                  {row.channel.startsWith("github_") ? "GitHub · " : row.channel === "winget" ? "WinGet · " : ""}{row.source} {row.tag}
                  {row.downloadUrl ? <div>{row.downloadUrl}</div> : row.file && <div>{row.file}</div>}
                  {["lan_peer", "private_vault"].includes(row.channel) && !row.reason &&
                    <p className="mt-1">仅复制程序文件，配置、插件和个人资料可能不会随软件迁移。</p>}
                  {row.digest && <details className="mt-1"><summary className="cursor-pointer py-1">{row.channel === "lan_peer" ? "主程序" : "安装包"} SHA-256</summary>
                    <code className="block select-text break-all">{row.digest}</code></details>}
                </div>
                {row.reason && <div className="mt-1 break-all" style={{color:"var(--warn)"}}>{row.reason}
                  {row.manualUrl && <div className="mt-2 flex items-center gap-2">
                    <button type="button" disabled={busy} className="apple-press inline-flex shrink-0 items-center gap-1 text-[var(--accent)]"
                      onClick={() => void Browser.OpenURL(row.manualUrl!).then(() => setOpenedPage(true)).catch(e => setError(String(e)))}>
                      <ExternalLink size={13}/>{row.channel.startsWith("github_") ? "查看发布页" : "打开厂商网站"}
                    </button>
                    <span className="select-text text-xs text-[var(--ink-secondary)]">{row.manualUrl}</span>
                  </div>}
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
        {openedPage && <p role="status" className="text-xs text-[var(--ink-secondary)]">网页已打开。手动安装结束后，请刷新列表核对结果。</p>}
        <footer className="flex items-center justify-end gap-3 text-xs">
          {busy && <span role="status" className="mr-auto">正在复核本机状态…</span>}
          {openedPage && !requiresRefresh && <button disabled={busy} className="apple-press mr-auto font-medium text-[var(--accent)]" onClick={request.refresh}>已手动安装，刷新列表</button>}
          <button disabled={busy || picking} onClick={dismiss} className="apple-press rounded-full px-3 py-2">{openedPage ? "关闭" : "取消"}</button>
          {requiresRefresh ?
            <button disabled={busy} className="apple-press rounded-full px-4 py-2 font-semibold text-white" style={{background:"var(--accent-fill)"}}
              onClick={request.refresh}>{request.machine ? "返回并刷新对比" : "返回并检查更新"}</button>
            : error || allBlocked ?
            <button disabled={busy} className="apple-press px-3 py-2 font-semibold" onClick={() => recheck()}>重新核对</button>
            : review && <button disabled={busy || picking || !chosen.length} onClick={submit}
              className="apple-press rounded-full px-4 py-2 font-semibold text-white disabled:opacity-40" style={{background:"var(--accent-fill)"}}>
              {action}{review.items.length > 1 && "（" + chosen.length + "）"}
            </button>}
        </footer>
      </section>
    </Sheet>
    {folderReview && <ActionReview review={folderReview} close={() => setFolderReview(null)}/>}
    </>
  );
}
