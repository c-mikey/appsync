import { useState } from "react";
import { Browser } from "@wailsio/runtime";
import { ExternalLink, Loader2, X } from "lucide-react";
import appIconImg from "../assets/appicon.png";
import type { SelfUpdateInfo, SelfUpdateState } from "../types";
import { updateHighlights } from "../updateNotes";
import { Sheet } from "./Sheet";
import { ProgressBar } from "./ProgressBar";

interface Props {
  appVersion: string;
  info: SelfUpdateInfo | null;
  state: SelfUpdateState | null;
  checking: boolean;
  action: "starting" | "cancelling" | null;
  onCheckAgain: () => void;
  onStartUpdate: () => void;
  onCancelUpdate: () => void;
  onClose: () => void;
}

const secondary = "apple-press inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full bg-[var(--bg-surface-alt)] px-3.5 py-1.5 text-xs font-medium disabled:opacity-50";
const releases = "https://github.com/c-mikey/appsync/releases";
const size = (bytes: number) => (bytes / 1048576).toFixed(1) + " MB";

export function SelfUpdateModal({appVersion, info, state, checking, action, onCheckAgain, onStartUpdate, onCancelUpdate, onClose}: Props) {
  const [linkError, setLinkError] = useState(false);
  const stage = state?.stage ?? "idle";
  const cancellable = stage === "downloading" || stage === "verifying";
  const busy = !!action || cancellable || stage === "applying" || stage === "restarting";
  const progress = Math.min(100, Math.max(0, Math.floor(state?.progress ?? 0)));
  const status = action === "starting" ? "准备下载…" : action === "cancelling" ? "正在取消并清理临时文件…" :
    stage === "downloading" && state?.totalBytes && state.message.startsWith("正在下载 AppSync")
      ? "已下载 " + size(state.downloaded) + "，共 " + size(state.totalBytes)
      : state?.message || "正在更新…";
  const failed = stage === "error" && !checking;
  const offer = info?.hasUpdate && !failed && !checking;
  const ready = offer && !!info?.assetName && !!info?.downloadUrl && /^[\da-f]{64}$/i.test(info?.expectedSha256 || "");
  const link = info?.releaseUrl?.startsWith(releases + "/") ? info.releaseUrl : releases;
  const current = info?.currentVersion || appVersion;
  const highlights = updateHighlights(info?.releaseNotes);
  return <Sheet label="AppSync 更新" width={510} onClose={onClose} busy={busy}>
    <section className="apple-glass animate-quicklook flex max-h-[86vh] flex-col overflow-hidden rounded-[20px] text-[13px]">
      <header className="flex shrink-0 items-center gap-3 px-5 pt-5 pb-4">
        <img src={appIconImg} alt="" width="44" height="44" draggable={false}/>
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold">AppSync 更新</h2>
          {current && <p className="text-xs text-[var(--ink-secondary)]">{offer ? "v" + current + " → v" + info.latestVersion :
            "当前版本 v" + current}{offer && !!info.assetSize && " · " + size(info.assetSize)}</p>}
        </div>
        {!busy && <button type="button" aria-label="关闭 AppSync 更新" onClick={onClose} className="apple-press grid place-items-center rounded-full bg-[var(--bg-surface-alt)]"><X size={15}/></button>}
      </header>
      <div className="min-h-0 space-y-3 overflow-y-auto px-5 pb-5 leading-relaxed">
        {busy ? <div className="rounded-2xl border border-[var(--border-hairline)] bg-[var(--bg-surface)] p-4 text-xs">
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2 font-semibold">
              <Loader2 size={16} className="shrink-0 animate-spin text-[var(--accent)]"/>
              AppSync
              <span className="rounded-full bg-[var(--bg-surface-alt)] px-2 py-0.5 font-medium text-[var(--ink-secondary)]">GitHub Releases</span>
            </div>
            <span className="shrink-0 tabular-nums text-[var(--ink-secondary)]">{progress}%</span>
          </div>
          <ProgressBar label="AppSync 更新进度" value={progress}/>
          <p role="status" className="mt-1.5 select-text leading-relaxed text-[var(--ink-secondary)]">{status}</p>
          <p className="leading-relaxed text-[var(--ink-secondary)]">
            {action === "cancelling" ? "取消后将保留当前版本。" : stage === "applying" || stage === "restarting"
              ? "请等候 AppSync 重新打开。" : "校验通过后会自动替换客户端并重新启动。"}
          </p>
        </div> : checking ? <p className="flex items-center gap-2" role="status"><Loader2 size={15} className="animate-spin"/>正在检查 AppSync 更新…</p> :
          failed ? <>
            <p role="alert" className="select-text break-words text-[var(--danger)]">{state?.error || state?.message || "检查未完成"}</p>
            <p className="text-xs text-[var(--ink-secondary)]">可以重新检查，或在 GitHub 发布页查看版本和下载文件。</p>
          </> : offer ? <>
            {state?.stage === "idle" && state.message.includes("取消") && <p role="status">已取消更新，当前版本未变。</p>}
            {highlights.length > 0 && <section className="space-y-2 border-t border-[var(--border-hairline)] pt-3">
              <h3 className="font-semibold">本次更新</h3>
              <ul className="list-disc space-y-1.5 pl-4 select-text break-words marker:text-[var(--ink-muted)]">
                {highlights.map(item => <li key={item}>{item}</li>)}
              </ul>
            </section>}
            <p className={ready ? "text-xs text-[var(--ink-secondary)]" : "text-[var(--warn)]"}>{ready ?
              "下载并校验通过后，AppSync 将自动更新并重启。" :
              "暂未取得本平台安装包或完整校验信息，请稍后重新检查。"}</p>
            {ready && <details className="text-xs text-[var(--ink-secondary)]">
              <summary className="w-fit py-1">下载文件与校验值</summary>
              <p className="mt-1 select-text break-all">{info.assetName}</p>
              <p className="mt-1 select-text break-all font-mono">SHA-256 {info.expectedSha256}</p>
            </details>}
          </> : info?.latestVersion ? <p role="status">{info.note || "当前已是最新版本"}</p> : <p>尚未完成检查，请重新检查更新。</p>}
        {linkError && <p role="alert" className="select-text break-all text-xs text-[var(--warn)]">无法打开浏览器，请复制地址访问 {link}</p>}
      </div>
      {(!busy || cancellable) && <footer className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-[var(--border-hairline)] px-5 py-3 text-xs">
        {!busy && <button type="button" className="apple-press mr-auto inline-flex items-center gap-1 font-medium text-[var(--accent)]"
          onClick={() => void Browser.OpenURL(link).catch(() => setLinkError(true))}><ExternalLink size={13}/>GitHub 发布页</button>}
        {cancellable && <button type="button" className={secondary} onClick={onCancelUpdate} disabled={!!action}>
          {action === "cancelling" ? "正在取消…" : "取消更新"}</button>}
        {!busy && !checking && <button type="button" className={secondary} onClick={onCheckAgain}>重新检查</button>}
        {!busy && ready ? <button type="button" onClick={onStartUpdate} className="apple-press rounded-full bg-[var(--accent-fill)] px-4 py-1.5 font-semibold text-white">更新并重启</button>
          : !busy && <button type="button" className={secondary} onClick={onClose}>关闭</button>}
      </footer>}
    </section>
  </Sheet>;
}
