import { useEffect, useRef, useState, type FormEvent } from "react";
import { Browser } from "@wailsio/runtime";
import { ChevronDown, Copy, ExternalLink, Loader2, Trash2, X } from "lucide-react";
import { Sheet } from "./Sheet";
import { AppIcon } from "./AppIcon";
import { downloadSource, installationKind, installationOrigin, productTitle, readableVersion, sourceRemoved, verifiedDeployment } from "../workflow";
import type { AppEntry, UpdateInfo } from "../types";

interface Props {
  isMac: boolean;
  app: AppEntry;
  iconDataUrl?: string;
  updateInfo?: UpdateInfo;
  installNotice: string;
  identifying: boolean;
  backingUp: boolean;
  onClose: () => void;
  onIdentify: (app: AppEntry) => void;
  onSaveSource: (
    app: AppEntry,
    fields: {
      githubRepo: string;
      wingetId: string;
      homepageUrl: string;
      downloadPageUrl: string;
      shareCode: string;
    }
  ) => Promise<void>;
  onToggleLock: (app: AppEntry) => Promise<void>;
  onBackup: (app: AppEntry) => void;
  onUpgrade: (app: AppEntry) => void;
  onUninstall: (app: AppEntry) => void;
  onCopy: (label: string, text: string) => void;
}

const quiet = "text-xs leading-relaxed text-[var(--ink-secondary)]";
const button = "apple-press inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full bg-[var(--bg-surface-alt)] px-3.5 py-1.5 text-xs font-medium enabled:hover:brightness-95 disabled:opacity-50";
const primary = "apple-press inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full bg-[var(--accent-fill)] px-4 py-1.5 text-xs font-semibold text-white disabled:opacity-50";
const textButton = "apple-press inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] disabled:opacity-50";
const input = "block w-full min-w-0 rounded-lg border border-[var(--border-strong)] bg-[var(--bg-surface)] px-2.5 py-2 text-[13px]";

const evidence: Record<string, string> = {
  app_updater_meta: "软件内置的更新配置", electron_meta: "应用包的发布配置",
  registry_url: "来自系统安装登记", known_source: "根据发布者、产品名和程序入口匹配",
  builtin_catalog: "AppSync 根据产品信息匹配", winget_registration: "来自 WinGet 安装登记",
  winget_catalog: "安装登记与 WinGet 目录相符", product_catalog: "AppSync 根据产品信息匹配",
  manual_user: "由你在本机指定", watcher_event: "手动关联的下载记录", msix: "系统登记的应用包标识",
  homebrew_cask: "本机 Homebrew 管理记录", mas_receipt: "应用包内的商店收据",
};

function Detail({label, value}: {label: string; value?: string}) {
  return value ? <div className="grid grid-cols-[88px_minmax(0,1fr)] items-baseline gap-2">
    <dt className="text-[var(--ink-secondary)]">{label}</dt>
    <dd className="select-text break-all">{value}</dd>
  </div> : null;
}

function safeWebsite(raw: string) {
  try {
    const url = new URL(raw);
    return url.protocol === "https:" && !url.username && !url.password && !url.search && !url.hash &&
      !url.port && !/^(localhost|127\.|0\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[)/i.test(url.hostname);
  } catch { return false; }
}

function EditSource({app, save, close, isMac}: {app: AppEntry; save: Props["onSaveSource"]; close: () => void; isMac: boolean}) {
  const src = app.source;
  const initial = src.githubRepo ? "github" : src.wingetId ? "package" : "website";
  const [kind, setKind] = useState(initial);
  const [repo, setRepo] = useState(src.githubRepo || "");
  const [pkg, setPkg] = useState(src.wingetId || "");
  const [url, setURL] = useState(src.downloadPageUrl || src.homepageUrl || "");
  const [code, setCode] = useState(src.shareCode || "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const heading = kind === "github" ? "GitHub 仓库" : kind === "package" ? (isMac ? "Homebrew 软件包" : "WinGet 软件包 ID") : "下载或分享链接";
  const placeholder = kind === "github" ? "owner/repo" : kind === "package" ? (isMac ? "brew:名称" : "Publisher.Product") : "https://…";
  const value = kind === "github" ? repo : kind === "package" ? pkg : url;
  const current = useRef({id:app.appId, source:JSON.stringify(src), name:app.displayName, version:app.version, publisher:app.publisher});
  const productChanged = current.current.id !== app.appId || current.current.source !== JSON.stringify(src) ||
    current.current.name !== app.displayName || current.current.version !== app.version || current.current.publisher !== app.publisher;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || productChanged || (kind !== "none" && !value.trim())) return;
    setBusy(true);
    setError("");
    try {
      await save(app, {
        githubRepo: kind === "github" ? repo.trim() : "",
        wingetId: kind === "package" ? pkg.trim() : "",
        homepageUrl: "",
        downloadPageUrl: kind === "website" ? url.trim() : "",
        shareCode: kind === "website" ? code.trim() : "",
      });
      close();
    } catch (e) {
      setError(String(e).replace(/^(RuntimeError|Error):\s*/i,""));
    } finally { setBusy(false); }
  }
  return <Sheet label="编辑下载来源" width={460} onClose={close} busy={busy}>
    <form onSubmit={submit} className="apple-glass animate-quicklook flex max-h-[88vh] flex-col overflow-hidden rounded-[20px]">
      <header className="flex items-center gap-3 px-5 pt-5 pb-3">
        <h3 className="min-w-0 flex-1 break-words text-[15px] font-semibold">为「{app.displayName}」指定下载来源</h3>
        <button type="button" aria-label="取消编辑" disabled={busy} className="apple-press grid place-items-center rounded-full bg-[var(--bg-surface-alt)]" onClick={close}><X size={15}/></button>
      </header>
      <div className="min-h-0 space-y-3 overflow-y-auto px-5 pb-4 text-[13px]">
        <p className={quiet}>保存会替换当前下载来源。请先自行核对发布者，修改不会改变原安装记录。</p>
        <div className="relative">
          <select aria-label="来源类型" value={kind} disabled={busy} className={input + " appearance-none !pr-9"}
            onChange={e => {setKind(e.target.value); setError("");}}>
            <option value="website">网站或分享链接</option>
            <option value="github">GitHub Releases</option>
            <option value="package">{isMac ? "Homebrew" : "WinGet"}</option>
            <option value="none">移除下载来源</option>
          </select>
          <ChevronDown size={15} className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2"/>
        </div>
        {kind !== "none" && <label className="block space-y-1.5"><span>{heading}</span>
          <input className={input} type="text" spellCheck={false} autoComplete="off" value={value} disabled={busy} placeholder={placeholder}
            onChange={e => {
              const next = e.target.value;
              if (kind === "github") setRepo(next);
              else if (kind === "package") setPkg(next);
              else { setURL(next); setCode(""); }
            }}/>
        </label>}
        {kind === "website" && <label className="block space-y-1.5"><span>网盘提取码（可选）</span>
          <input className={input} type="password" autoComplete="new-password" value={code} disabled={busy}
            placeholder="仅保存在本机" onChange={e => setCode(e.target.value)}/>
        </label>}
        <p className={quiet}>{kind === "none" ? "移除后不再用这个来源检查更新，也会清除关联的提取码。" :
          kind === "website" ? "更换链接会清空原提取码。请勿在网址中填写登录信息。" : "保存后可在详情中查看。能否检查更新取决于平台、安装方式和版本信息。"}</p>
        {(error || productChanged) && <p role="alert" className="text-xs text-[var(--danger)]">{productChanged ? "软件或来源已改变，请取消后重新核对。" : error}</p>}
      </div>
      <footer className="flex justify-end gap-2 border-t border-[var(--border-hairline)] px-5 py-3">
        <button type="button" className={button} disabled={busy} onClick={close}>取消</button>
        <button type="submit" className={primary} disabled={busy || productChanged || kind !== "none" && !value.trim()}>
          {busy && <Loader2 size={14} className="animate-spin"/>}{kind === "none" ? "移除来源" : "保存来源"}</button>
      </footer>
    </form>
  </Sheet>;
}

export function QuickLookSheet(p: Props) {
  const {app, updateInfo, identifying, backingUp, isMac} = p;
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState("");
  const [locking, setLocking] = useState(false);
  useEffect(() => { setError(""); }, [app.appId, app.source]);
  const kind = installationKind(app);
  const src = app.source;
  const source = downloadSource(app);
  const deployment = verifiedDeployment(app);
  const repo = src.githubRepo || "";
  const repoLink = /^[a-z\d][a-z\d_.-]*\/[a-z\d][a-z\d_.-]*$/i.test(repo) && !repo.includes("..") &&
    !/^ai/i.test(src.resolvedBy || "") ? "https://github.com/" + repo + "/releases" : "";
  const page = src.downloadPageUrl || src.homepageUrl || "";
  const pageVerified = ["product_catalog", "builtin_catalog", "known_source", "manual_user"].includes(src.resolvedBy || "");
  const link = repoLink || (pageVerified && safeWebsite(page) ? page : "");
  const pending = identifying || backingUp || locking;
  const managementBusy = pending || !!p.installNotice;
  const blocked = app.locationUnavailable || app.installKind === "unknown" || app.discoverySource === "manual_enrolled";
  const canChangeSource = !app.locationUnavailable && !src.msixFamily && app.installKind !== "msix";
  const showUpgrade = updateInfo?.hasUpdate && !app.customLocked && !app.locationUnavailable;
  const info = evidence[src.resolvedBy || ""];
  const matched = ["builtin_catalog", "known_source", "winget_catalog", "product_catalog"].includes(src.resolvedBy || "");
  return <>
    <Sheet label={app.displayName + " 软件详情"} width={524} onClose={p.onClose} busy={locking} dismissOutside={!editing}>
      <section className="apple-glass animate-quicklook flex max-h-[calc(100vh-48px)] flex-col overflow-hidden rounded-[20px] text-[13px]">
        <header className="flex items-center gap-3 border-b border-[var(--border-hairline)] px-5 py-3.5">
          <AppIcon name={app.displayName} iconDataUrl={p.iconDataUrl} size="lg"/>
          <div className="min-w-0 flex-1">
            <h2 title={app.displayName} className="select-text break-words text-base font-semibold leading-snug">{productTitle(app.displayName, app.version)}</h2>
            <p className={quiet}>{readableVersion(app.version)} · {kind}</p>
          </div>
          <button type="button" aria-label="关闭软件详情" disabled={locking} className="apple-press grid shrink-0 place-items-center rounded-full bg-[var(--bg-surface-alt)]" onClick={p.onClose}><X size={15}/></button>
        </header>
        <div className="min-h-0 divide-y divide-[var(--border-hairline)] overflow-y-auto px-5">
          {app.locationUnavailable ? <p className="py-3 text-xs leading-relaxed text-[var(--warn)]">原位置的程序已移走、被替换或无法核对。请重新收录主程序，这条记录不参与安装、共享或卸载。</p> :
            showUpgrade ? <div className="flex items-center justify-between gap-4 py-3">
              <p className="font-medium">可更新至 {updateInfo.latestVersion}</p>
              <button type="button" className={primary} disabled={managementBusy} onClick={() => p.onUpgrade(app)}>核对更新</button>
            </div> : updateInfo?.failed && !app.customLocked ? <p role="status" className="py-3 text-xs text-[var(--warn)]">检查更新失败。{updateInfo.message}</p> : null}
          <dl className="space-y-2 py-3 text-[12.5px] leading-relaxed">
            <Detail label="发布者" value={app.publisher || "未记录"}/>
            {!app.publisher && <Detail label="证书署名" value={app.signerSubject}/>}
            <Detail label="原安装渠道" value={installationOrigin(app)}/>
            <Detail label="当前版本" value={deployment && [deployment.action, deployment.channel, deployment.packageId].filter(Boolean).join(" · ")}/>
            <Detail label="程序文件" value={app.exeName}/>
            <Detail label="安装位置" value={app.installPath}/>
          </dl>
          <section className="space-y-1.5 py-3">
            <div className="flex items-center justify-between gap-3">
              <h3 className="font-semibold">{src.msixFamily && !source.address ? "应用包信息" : "下载来源"}</h3>
              {canChangeSource && <button type="button" className={textButton} disabled={pending} onClick={() => setEditing(true)}>
                {source.label ? "编辑来源" : "手动指定"}
              </button>}
            </div>
            {source.label ? <>
              <p className="select-text break-all leading-relaxed">{source.label}</p>
              {page && page !== source.label && !src.shareCode && page !== source.address &&
                <p className={quiet + " select-text break-all"}>{page}</p>}
              <p className={quiet}>{source.prefix}{info && " · " + info}{matched && "，无法据此确认原安装渠道。"}</p>
            </> : <p className={quiet}>{sourceRemoved(app)
              ? "你已移除下载来源。批量查源会跳过这款软件。"
              : src.resolvedBy === "review_required"
              ? "更新配置无法确认公开下载来源。请核对发布者信息，再手动指定来源。"
              : "下载来源未知。可以手动指定已核实的产品网站或软件包。"}</p>}
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
              {link && <button type="button" className={textButton}
                onClick={() => void Browser.OpenURL(link).catch(() => setError("无法打开浏览器，请复制地址后访问。"))}>
                <ExternalLink size={13}/>{repoLink ? "查看发布页" : "打开网站"}</button>}
              {source.address && <button type="button" className={textButton} onClick={() => p.onCopy("来源",source.address)}>
                <Copy size={13}/>{src.wingetId && !repo ? "复制软件包 ID" : "复制地址"}</button>}
              {src.shareCode && <button type="button" className={textButton} onClick={() => p.onCopy("提取码",src.shareCode!)}>复制提取码</button>}
              {canChangeSource && !app.customLocked && app.sourceStatus !== "identified" &&
                <button type="button" className={textButton} onClick={() => p.onIdentify(app)} disabled={pending}>
                  {identifying && <Loader2 size={13} className="animate-spin"/>}{identifying ? "正在查找…" : "用 AI 查找来源…"}
                </button>}
            </div>
            {error && <p role="alert" className="text-xs text-[var(--danger)]">{error}</p>}
          </section>
          {!app.locationUnavailable && <details className="group py-2.5" open={!!app.customLocked || !!app.backupAsset || undefined}>
            <summary className="flex list-none items-center justify-between py-1.5 font-medium">
              {app.customLocked ? "已锁定版本" : "版本管理"}
              <ChevronDown size={15} className="text-[var(--ink-secondary)] group-open:rotate-180"/>
            </summary>
            <div className="flex items-center justify-between gap-3 py-2">
              <p className={quiet}>锁定后不再查找更新，也不会向其他设备提供可安装副本。</p>
              <button type="button" className={button} disabled={pending} onClick={async () => {
                setLocking(true);
                try {await p.onToggleLock(app);} finally {setLocking(false);}
              }}>{app.customLocked ? "解除锁定" : "锁定版本"}</button>
            </div>
            {!isMac && !blocked && app.installKind === "portable" && <div className="flex items-center justify-between gap-3 py-2">
              <p className={quiet}>{app.backupAsset ? "已备份 " + app.backupAsset.assetName : "把独立目录中的程序文件备份到 GitHub 私有仓库。"}</p>
              <button type="button" className={button} disabled={managementBusy} onClick={() => p.onBackup(app)}>{backingUp ? "备份中…" : "私有备份…"}</button>
            </div>}
          </details>}
        </div>
        <footer className="flex shrink-0 items-center justify-between gap-4 border-t border-[var(--border-hairline)] px-5 py-3">
          {blocked ? <p className={quiet}>{app.locationUnavailable ? "此记录已暂停使用。" :
            "缺少安装凭据，请通过软件自身或系统设置更新和卸载。"}</p> :
            <button type="button" className="apple-press inline-flex shrink-0 items-center gap-1.5 rounded-full px-1 text-xs font-medium text-[var(--danger)] disabled:opacity-50"
              disabled={managementBusy} onClick={() => p.onUninstall(app)}><Trash2 size={14}/>卸载软件…</button>}
          {!blocked && p.installNotice && <p role="status" className={quiet}>{p.installNotice}</p>}
          <button type="button" onClick={p.onClose} disabled={locking} className={button}>完成</button>
        </footer>
      </section>
    </Sheet>
    {editing && <EditSource app={app} save={p.onSaveSource} close={() => setEditing(false)} isMac={isMac}/>}
  </>;
}
