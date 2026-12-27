import { useEffect, useRef, useState, type FormEvent } from "react";
import { Browser, Dialogs } from "@wailsio/runtime";
import { Check, FolderPlus, Loader2, RefreshCw, X } from "lucide-react";
import { ActionReview, type Review } from "./ActionReview";
import { Sheet } from "./Sheet";
import appIconImg from "../assets/appicon.png";
import type {
  AIHealthStatus, APIPreset, CLIInstallResult, ConnectionTestResult, ProviderKind, PublicConfig, SelfUpdateInfo,
} from "../types";

interface Props {
  initialPage: Page;
  autoStartDirty: boolean;
  autoStartKnown: boolean;
  isMac: boolean;
  cfg: PublicConfig | null;
  providers: AIHealthStatus[];
  presets: APIPreset[];
  connResult: ConnectionTestResult | null;
  formMachineName: string;
  formRepoUrl: string;
  formPortableDirs: string;
  formExtraDownloadDirs: string;
  formCloudClip: boolean;
  formMinToTray: boolean;
  autoStartOn: boolean;
  formAIProvider: ProviderKind;
  formPresetId: string;
  formBaseUrl: string;
  formModel: string;
  formCustomCmd: string;
  formCustomArgs: string;
  formApiKey: string;
  formGitHubToken: string;
  savingCfg: boolean;
  testingConn: boolean;
  installingCLI: ProviderKind | "nodejs" | null;
  cliInstallRes: CLIInstallResult | null;
  reprobingProviders: boolean;
  appVersion: string;
  selfUpdateInfo: SelfUpdateInfo | null;
  checkingSelfUpdate: boolean;
  selfUpdateFailed: boolean;
  setFormMachineName: (v: string) => void;
  setFormRepoUrl: (v: string) => void;
  setFormPortableDirs: (v: string) => void;
  setFormExtraDownloadDirs: (v: string) => void;
  setFormCloudClip: (v: boolean) => void;
  setFormMinToTray: (v: boolean) => void;
  onToggleAutoStart: (v: boolean) => void;
  setFormAIProvider: (v: ProviderKind) => void;
  setFormBaseUrl: (v: string) => void;
  setFormModel: (v: string) => void;
  setFormCustomCmd: (v: string) => void;
  setFormCustomArgs: (v: string) => void;
  setFormApiKey: (v: string) => void;
  setFormGitHubToken: (v: string) => void;
  onSelectPreset: (p: APIPreset) => void;
  onInstallCLI: (kind: ProviderKind) => void;
  onInstallNodeJS: () => void;
  onLaunchCLILogin: (kind: ProviderKind) => void;
  onReprobeProviders: () => void;
  onCheckSelfUpdate: () => void;
  onOpenSelfUpdateModal: () => void;
  onSave: (e: FormEvent) => void;
  onSaveAndTest: () => void;
  onClose: () => void;
}

const pages = ["通用", "同步与记录", "AI 查源"] as const;
type Page = typeof pages[number];

const inputStyle = "w-full min-w-0 rounded-lg border border-[var(--border-strong)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-[13px] text-[var(--ink-primary)]";
const secondary = "apple-press inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full bg-[var(--bg-surface-alt)] px-3.5 py-1.5 text-xs font-medium enabled:hover:brightness-95 disabled:opacity-50";
const primary = "apple-press inline-flex items-center justify-center gap-1.5 rounded-full bg-[var(--accent-fill)] px-4 py-1.5 text-xs font-semibold text-white disabled:opacity-50";
const muted = "text-xs leading-relaxed text-[var(--ink-secondary)]";

function Field({label, value, change, placeholder, password = false, inline = false}: {
  label: string; value: string; change: (v: string) => void; placeholder?: string; password?: boolean; inline?: boolean;
}) {
  return <label className={inline ? "flex min-w-0 items-center gap-2" : "block min-w-0 space-y-1.5"}>
    <span className={inline ? "min-w-14 shrink-0 font-medium" : "block font-medium"}>{label}</span>
    <input type={password ? "password" : "text"} autoComplete={password ? "new-password" : "off"} spellCheck={false}
      className={inputStyle} value={value} placeholder={placeholder} onChange={e => change(e.target.value)} />
  </label>;
}

function Credential({label, value, change, saved, replace, inline}: {
  label: string; value: string; change: (v: string) => void; saved?: boolean; replace?: boolean; inline?: boolean;
}) {
  const clear = value === "__CLEAR__";
  return <div className="space-y-1.5">
    <div className="flex items-end gap-3">
      <div className="min-w-0 flex-1">
        <Field password inline={inline} label={label} value={clear ? "" : value} change={change}
          placeholder={clear ? "保存时清除" : saved && !replace ? "已保存在本机，留空保持不变" : "输入新密钥"} />
      </div>
      {saved && <button type="button" className={secondary} onClick={() => change(clear ? "" : "__CLEAR__")}>
        {clear ? "撤销清除" : "清除已存密钥"}
      </button>}
    </div>
    {saved && replace && !value.trim() &&
      <p role="alert" className="text-xs text-[var(--warn)]">地址已改变。请填写新密钥，或清除原密钥。</p>}
  </div>;
}

function Toggle({title, note, checked, change, disabled}: {
  title: string; note: string; checked: boolean; change: (v: boolean) => void; disabled?: boolean;
}) {
  return <label className="flex cursor-pointer items-center justify-between gap-5 py-2.5">
    <span><span className="block font-medium">{title}</span><span className={muted}>{note}</span></span>
    <input type="checkbox" role="switch" className="settings-switch shrink-0" checked={checked}
      aria-label={title} onChange={e => change(e.target.checked)} disabled={disabled}/>
  </label>;
}

const toolLabels: Partial<Record<ProviderKind, string>> = {
  codex_cli: "Codex CLI", claude_cli: "Claude Code", kimi_cli: "Kimi Code", qwen_cli: "Qwen Code",
  codebuddy_cli: "CodeBuddy", gemini_cli: "Gemini CLI", opencode_cli: "OpenCode",
};

function SourceChoice({kind, label, available, selected, change}: {
  kind: ProviderKind; label: string; available?: boolean; selected: ProviderKind; change: (kind: ProviderKind) => void;
}) {
  const active = selected === kind;
  const tool = kind.endsWith("_cli");
  const status = kind === "custom_cli" ? "手动填写命令" : available === undefined ? "待检测" : available ? "已检测到" : "未检测到";
  return <label title={label} className={"flex min-h-9 min-w-0 cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-1.5 has-disabled:cursor-default " +
    (tool ? "" : "col-span-2 ") +
    (active ? "border-[var(--accent)] bg-[var(--accent-soft)]" : "border-[var(--border-strong)] hover:bg-[var(--bg-hover)]")}>
    <input type="radio" name="ai-provider" value={kind} checked={active} onChange={() => change(kind)}
      aria-label={tool ? label + "，" + status : label} className="size-3.5 shrink-0"/>
    <span className="min-w-0 flex-1 wrap-anywhere">
      <span className="block font-medium">{toolLabels[kind] || label}</span>
      {tool && <span className={"block text-xs " + (available ? "text-[var(--ok)]" : "text-[var(--ink-muted)]")}>{status}</span>}
    </span>
  </label>;
}

const presetLabels: Record<string, string> = {
  kimi: "Kimi", gemini: "Gemini", ollama: "Ollama", custom: "自定义",
};

function PresetChoices({presets, selected, change}: {
  presets: APIPreset[]; selected: string; change: (preset: APIPreset) => void;
}) {
  return <fieldset className="min-w-0">
    <legend className="mb-2 font-medium">服务商</legend>
    <div className="grid grid-cols-3 gap-1.5 min-[680px]:grid-cols-6">
      {presets.map(pre => <label key={pre.id} className="relative min-w-0 cursor-pointer has-disabled:cursor-default" title={pre.name}>
        <input className="peer sr-only" type="radio" name="api-preset" value={pre.id} aria-label={pre.name}
          checked={pre.id === selected} onChange={() => change(pre)}/>
        <span className="flex h-full min-h-8 items-center justify-center rounded-lg bg-[var(--bg-surface-alt)] px-1 py-1 text-center text-xs font-medium wrap-anywhere hover:bg-[var(--bg-hover)] peer-checked:bg-[var(--accent-fill)] peer-checked:text-white peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-[var(--accent)]">
          {presetLabels[pre.id] || pre.name.split("（")[0]}
        </span>
      </label>)}
    </div>
    {!presets.length && <p className={muted}>暂未读取到预设，可在下方手动填写。</p>}
  </fieldset>;
}

export async function chooseFolder(title: string) {
  return Dialogs.OpenFile({Title: title, CanChooseFiles: false, CanChooseDirectories: true,
    CanCreateDirectories: true, AllowsMultipleSelection: false});
}

function Folders({title, value, note, change, isMac, fallback}: {
  title: string; value: string; note: string; change: (v: string) => void; isMac: boolean; fallback?: string;
}) {
  const [error, setError] = useState("");
  const [picking, setPicking] = useState(false);
  const rows = value.split(/\r?\n/).map(row => row.trim()).filter(Boolean);
  async function add() {
    setPicking(true);
    setError("");
    try {
      const next = await chooseFolder(title);
      if (!next) return;
      const key = (path: string) => isMac ? path : path.toLowerCase().replace(/\//g, "\\").replace(/\\+$/, "");
      if (rows.some(row => key(row) === key(next))) { setError("该目录已添加。"); return; }
      change([...rows, next].join("\n"));
    } catch {
      setError("无法打开目录选择器。请重试，或在下方手动填写完整路径。");
    } finally {
      setPicking(false);
    }
  }
  return <section className="space-y-2">
    <div className="flex items-center justify-between gap-4">
      <h3 className="font-semibold">{title}</h3>
      <button type="button" className={secondary} onClick={add} disabled={picking}>
        <FolderPlus size={14}/>添加文件夹
      </button>
    </div>
    <p className={muted}>{note}</p>
    {(rows.length > 0 || fallback) && <ul className="divide-y divide-[var(--border-hairline)] rounded-xl bg-[var(--bg-surface-alt)] px-3">
      {(rows.length ? rows : [fallback!]).map((row,i) => <li key={i} className="flex items-center gap-2 py-2">
        {fallback && i === 0 && <span className="shrink-0 text-xs font-medium text-[var(--accent)]">默认</span>}
        <span className="min-w-0 flex-1 select-text break-all text-xs">{row}</span>
        {fallback && i > 0 && <button type="button" className="apple-press shrink-0 px-1 text-xs text-[var(--accent)]"
          onClick={() => change([row,...rows.filter((_,j) => i !== j)].join("\n"))}>设为默认</button>}
        {rows.length > 0 && <button type="button" aria-label={"移除目录 " + row} title="从设置中移除，保留文件"
          className="apple-press grid shrink-0 place-items-center rounded-full hover:bg-[var(--bg-hover)]"
          onClick={() => change(rows.filter((_,j) => i !== j).join("\n"))}><X size={14}/></button>}
      </li>)}
    </ul>}
    {error && <p role="alert" className="text-xs text-[var(--warn)]">{error}</p>}
    <details className={muted}>
      <summary className="w-fit py-0.5">手动填写路径</summary>
      <textarea rows={2} className={inputStyle + " mt-1 resize-y"} value={value} aria-label={title}
        onChange={e => change(e.target.value)} placeholder="每行填写一个本地文件夹的完整路径" spellCheck={false}/>
    </details>
  </section>;
}

export function SettingsSheet(p: Props) {
  const [page, setPage] = useState<Page>(p.initialPage);
  const [review, setReview] = useState<Review | null>(null);
  const body = useRef<HTMLDivElement>(null);
  const results = useRef<HTMLDivElement>(null);
  const cfg = p.cfg;
  const busy = p.savingCfg || p.testingConn || !!p.installingCLI;
  const baseChanged = (cfg?.openaiBaseUrl || "").trim().replace(/\/+$/, "") !== p.formBaseUrl.trim().replace(/\/+$/, "");
  const missingKeyAction = !!cfg?.hasApiKey && baseChanged && !p.formApiKey.trim();
  const dirty = !!cfg && (
    p.formMachineName !== cfg.machineName || p.formRepoUrl !== (cfg.syncRepoUrl || "") ||
    p.formPortableDirs !== (cfg.portableDirs || []).join("\n") || p.formExtraDownloadDirs !== (cfg.extraDownloadDirs || []).join("\n") ||
    p.formCloudClip !== !!cfg.enableCloudLinkClip || p.formMinToTray !== (cfg.minimizeToTrayOnClose !== false) ||
    p.formAIProvider !== (cfg.activeAiProvider || "disabled") || p.formPresetId !== (cfg.apiPresetId || "deepseek") ||
    p.formBaseUrl !== (cfg.openaiBaseUrl || "") || p.formModel !== (cfg.openaiModel || "") ||
    p.formCustomCmd !== (cfg.customCliCmd || "") || p.formCustomArgs !== (cfg.customCliArgs || "") ||
    !!p.formApiKey || !!p.formGitHubToken || p.autoStartDirty
  );
  function close() {
    if (busy) return;
    if (!dirty) { p.onClose(); return; }
    setReview({title:"放弃未保存的更改？", details:"本次编辑的设置和密钥会被丢弃。", confirm:"放弃更改",
      execute: async () => p.onClose()});
  }
  useEffect(() => { if (body.current) body.current.scrollTop = 0; }, [page]);
  useEffect(() => {
    if (p.connResult || p.cliInstallRes) results.current?.scrollIntoView({block:"nearest"});
  }, [p.connResult, p.cliInstallRes]);
  const cli = p.providers.filter(x => x.category === "cli" && x.kind !== "custom_cli");
  const currentCLI = cli.find(x => x.kind === p.formAIProvider);
  const selection = {selected: p.formAIProvider, change: p.setFormAIProvider};
  const preset = p.presets.find(x => x.id === p.formPresetId);
  const release = p.selfUpdateInfo;
  const cliResult = p.cliInstallRes;
  const connection = p.connResult;
  function confirmTool(kind: ProviderKind | "nodejs", name: string) {
    setReview({
      title: "安装 " + name + "？",
      details: (kind === "nodejs" ? (p.isMac ? "通过 Homebrew 安装 node。" : "将通过 WinGet 安装 OpenJS.NodeJS.LTS，使用系统默认位置并接受该软件和来源的许可条款。")
        : "通过 npm 从 registry.npmjs.org 全局安装命令行工具，使用本机 npm 的默认安装目录。") +
        "\n\n安装会立即在后台进行，可能需要系统授权。取消其他设置不会撤销已安装的软件。",
      confirm:"安装", execute: async () => kind === "nodejs" ? p.onInstallNodeJS() : p.onInstallCLI(kind)
    });
  }

  return <>
    <Sheet label="设置" width={660} onClose={close} busy={busy}>
      <form onSubmit={e => {
        if (!cfg || busy) { e.preventDefault(); return; }
        if (missingKeyAction) { e.preventDefault(); setPage("AI 查源"); return; }
        p.onSave(e);
      }} className="apple-glass animate-quicklook flex h-[min(640px,90vh)] flex-col overflow-hidden rounded-[20px] text-[13px]">
        <header className="grid shrink-0 grid-cols-[1fr_auto_1fr] items-center gap-4 border-b border-[var(--border-hairline)] px-5 py-3.5">
          <h2 className="text-base font-semibold">设置</h2>
          <div className="flex rounded-xl bg-[var(--bg-surface-alt)] p-[3px]" role="radiogroup" aria-label="设置分类">
            {pages.map(name => <label key={name} className="relative cursor-pointer">
              <input className="peer sr-only" name="settings-page" type="radio" value={name} checked={page === name} onChange={() => setPage(name)}/>
              <span className="block rounded-[9px] px-4 py-1.5 text-xs font-medium text-[var(--ink-secondary)] peer-checked:bg-[var(--bg-surface)] peer-checked:text-[var(--ink-primary)] peer-checked:shadow-sm peer-focus-visible:ring-2 peer-focus-visible:ring-[var(--accent)]">{name}</span>
            </label>)}
          </div>
          <button type="button" aria-label="关闭设置" disabled={busy} onClick={close}
            className="apple-press grid place-items-center justify-self-end rounded-full bg-[var(--bg-surface-alt)]"><X size={15}/></button>
        </header>
        <div ref={body} className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
          {!cfg && <p role="alert" className={muted}>暂时无法读取设置。请关闭后重试，原有配置已保留。</p>}
          {cfg && <fieldset disabled={busy} className={page === "AI 查源" ? "min-w-0 space-y-3" : "min-w-0 space-y-5"}>
            {page === "通用" && <>
              <div className="flex items-center gap-3">
                <img src={appIconImg} width="40" height="40" alt="" draggable={false}/>
                <div className="min-w-0 flex-1">
                  <h3 className="font-semibold">AppSync <span className="ml-1 font-normal tabular-nums">v{p.appVersion || "…"}</span></h3>
                  <p className={muted}>{dirty ? "请先保存或取消更改，再检查或安装更新。" :
                    p.checkingSelfUpdate ? "正在检查 AppSync 更新…" :
                    p.selfUpdateFailed ? "上次检查或更新未完成，可以重新检查。" :
                    release?.hasUpdate ? "有新版本，更新前可查看版本说明。" :
                    release?.latestVersion ? "已是当前发布的最新版本" : "启动时检查更新，此后每 24 小时检查一次"}</p>
                </div>
                <button type="button" disabled={p.checkingSelfUpdate || dirty} title={dirty ? "请先保存或取消更改，以免重启时丢失" : undefined} className={release?.hasUpdate ? primary : secondary}
                  onClick={release?.hasUpdate ? p.onOpenSelfUpdateModal : p.onCheckSelfUpdate}>
                  {p.checkingSelfUpdate && <Loader2 size={14} className="animate-spin"/>}
                  {release?.hasUpdate ? "查看 v" + release.latestVersion : p.checkingSelfUpdate ? "正在检查…" : "检查 AppSync 更新"}
                </button>
              </div>
              <div className="border-t border-[var(--border-hairline)] pt-4">
                <Field label="本机名称" value={p.formMachineName} change={p.setFormMachineName} placeholder="用于在其他电脑上识别这台设备"/>
              </div>
              <Folders title="便携软件目录" value={p.formPortableDirs} change={p.setFormPortableDirs} isMac={p.isMac}
                fallback={cfg.dataDir + (p.isMac ? "/" : "\\") + "portable-apps"}
                note="扫描这些文件夹中的软件。新装便携软件时可以另选目录，移除目录会保留其中的文件。"/>
              <div className="divide-y divide-[var(--border-hairline)] border-t border-[var(--border-hairline)]">
                <Toggle title="登录时启动 AppSync" note={p.isMac ? "启动后在菜单栏运行" : "启动后在系统托盘运行"}
                  checked={p.autoStartOn} change={p.onToggleAutoStart} disabled={!p.autoStartKnown}/>
                <Toggle title="关闭窗口后继续运行" note={p.isMac ? "可从菜单栏重新打开窗口" : "可从系统托盘重新打开窗口"}
                  checked={p.formMinToTray} change={p.setFormMinToTray}/>
              </div>
              <p className={muted}>本机数据目录 <span className="select-text break-all">{cfg.dataDir}</span></p>
            </>}
            {page === "同步与记录" && <>
              <div className="space-y-1.5">
                <Field label="私有 Git 仓库地址（可选）" value={p.formRepoUrl} change={p.setFormRepoUrl} placeholder="https://github.com/账户/仓库.git"/>
                <p className={muted}>两台电脑直接配对时无需填写。手动同步清单使用本机 Git 登录信息，请使用自己的私有仓库。</p>
              </div>
              <div className="space-y-1.5">
                <Credential label="GitHub 访问令牌（可选）" value={p.formGitHubToken} saved={cfg.hasGitHubToken} change={p.setFormGitHubToken}/>
                <p className={muted}>用于访问 GitHub 的版本信息和私有备份，只保存在本机。</p>
              </div>
              <div className="border-t border-[var(--border-hairline)] pt-4">
                <Folders title="额外下载目录" value={p.formExtraDownloadDirs} change={p.setFormExtraDownloadDirs} isMac={p.isMac}
                  note="开启下载记录后，也会在这些位置查找下载的软件包。"/>
              </div>
              <Toggle title="记住复制的网盘链接和提取码" note="在「本机软件 › 更多」开启自动记录后生效。只保存在本机，不用来推断软件来源。"
                checked={p.formCloudClip} change={p.setFormCloudClip}/>
            </>}
            {page === "AI 查源" && <>
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 id="source-method" className="font-semibold">查源方式</h3>
                  <button type="button" className={secondary} disabled={p.reprobingProviders} onClick={p.onReprobeProviders}>
                    <RefreshCw size={13} className={p.reprobingProviders ? "animate-spin" : ""}/>{p.reprobingProviders ? "正在检测…" : "重新检测本机工具"}
                  </button>
                </div>
                <div role="radiogroup" aria-labelledby="source-method" className="grid grid-cols-2 gap-2 min-[680px]:grid-cols-4">
                  {cli.map(item => <SourceChoice key={item.kind} kind={item.kind} label={item.name} available={item.available} {...selection}/>)}
                  {p.formAIProvider.endsWith("_cli") && p.formAIProvider !== "custom_cli" && !currentCLI &&
                    <SourceChoice kind={p.formAIProvider} label={p.formAIProvider.replace("_cli", " CLI")} {...selection}/>}
                  <SourceChoice kind="custom_cli" label="自定义 CLI" {...selection}/>
                  <SourceChoice kind="openai_compat" label="模型 API（API Key）" {...selection}/>
                  <SourceChoice kind="disabled" label="关闭 AI 查源" {...selection}/>
                </div>
                {!cli.length && <p role="status" className={muted}>{p.reprobingProviders ? "正在读取本机工具…" : "未读取到本机工具列表，请重新检测。"}</p>}
              </div>
              {currentCLI && <div className="flex flex-wrap items-center gap-3">
                <p className={muted + " min-w-0 flex-1 select-text"}>
                  <span className="font-medium text-[var(--ink-primary)]">{currentCLI.name}</span> · {currentCLI.detail}
                  {currentCLI.available && currentCLI.pathOrUrl && <span className="mt-1 block break-all">{currentCLI.pathOrUrl}</span>}
                </p>
                {currentCLI.available ?
                  <button type="button" className={secondary} onClick={() => p.onLaunchCLILogin(currentCLI.kind)}>打开终端登录</button>
                  : <button type="button" className={secondary} onClick={() => confirmTool(currentCLI.kind,currentCLI.name)}>安装工具…</button>}
              </div>}
              {p.formAIProvider === "openai_compat" && <div className="space-y-3">
                <PresetChoices presets={p.presets} selected={p.formPresetId} change={p.onSelectPreset}/>
                <div className="grid grid-cols-1 gap-3 min-[640px]:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
                  <Field inline label="服务地址" value={p.formBaseUrl} change={p.setFormBaseUrl} placeholder="https://…/v1"/>
                  <Field inline label="模型名称" value={p.formModel} change={p.setFormModel}/>
                </div>
                <Credential inline label={preset?.needsKey === false ? "API Key（可选）" : "API Key"}
                  saved={cfg.hasApiKey} replace={baseChanged} value={p.formApiKey} change={p.setFormApiKey}/>
              </div>}
              {missingKeyAction && p.formAIProvider !== "openai_compat" &&
                <p role="alert" className="text-xs text-[var(--warn)]">服务地址已更改，请在「模型 API」中填写新密钥或清除原密钥后再保存。</p>}
              {p.formAIProvider === "custom_cli" && <>
                <Field label="命令或完整路径" value={p.formCustomCmd} change={p.setFormCustomCmd} placeholder="myagent"/>
                <Field label="参数模板" value={p.formCustomArgs} change={p.setFormCustomArgs} placeholder="-p {prompt}"/>
                <p className={muted}>只使用自己信任的本机程序。执行时会将 {"{prompt}"} 替换为查源请求。</p>
              </>}
              <p className={muted}>配对和安装不需要 AI。主动查源时，所选服务会收到软件名、版本、发布者、签名和程序文件名等信息。命令行工具也可能联网。</p>
              <div ref={results} className="space-y-3 empty:hidden">
                {p.installingCLI && <p role="status" className="flex items-center gap-2"><Loader2 size={15} className="animate-spin"/>正在安装，请稍候…</p>}
                {cliResult && <div role="status" className="space-y-1.5">
                  <p className={cliResult.success ? "text-[var(--ok)]" : "text-[var(--warn)]"}>{cliResult.message}</p>
                  <div className="flex items-center gap-3">
                    {cliResult.needsNodeJs && <button type="button" className={secondary} onClick={() => confirmTool("nodejs", "Node.js")}>安装 Node.js…</button>}
                    {cliResult.docsUrl?.startsWith("https://") && <button type="button" className={secondary}
                      onClick={() => void Browser.OpenURL(cliResult.docsUrl!).catch(() => setReview({
                        title:"无法打开网站", details:cliResult.docsUrl!, confirm:"知道了", execute:async () => {}
                      }))}>查看安装说明</button>}
                  </div>
                </div>}
                {connection && <p role="status" className={connection.success ? "text-[var(--ok)]" : "text-[var(--danger)]"}>{connection.message}</p>}
              </div>
            </>}
          </fieldset>}
        </div>
        <footer className="flex shrink-0 items-center justify-end gap-2 border-t border-[var(--border-hairline)] px-5 py-3">
          {page === "AI 查源" && p.formAIProvider !== "disabled" &&
            <button type="button" className={secondary + " mr-auto"} disabled={!cfg || busy || missingKeyAction}
              onClick={p.onSaveAndTest}>{p.testingConn && <Loader2 size={14} className="animate-spin"/>}
              {p.testingConn ? "正在测试…" : "保存并测试连接"}</button>}
          {missingKeyAction && page !== "AI 查源" && <button type="button" className="mr-auto text-xs text-[var(--warn)]"
            onClick={() => setPage("AI 查源")}>请先核对 AI 密钥</button>}
          <button type="button" className={secondary} onClick={close} disabled={busy}>{dirty ? "取消" : "关闭"}</button>
          <button type="submit" className={primary} disabled={!cfg || busy || !dirty || missingKeyAction}>
            {p.savingCfg ? <Loader2 size={14} className="animate-spin"/> : <Check size={14}/>}保存
          </button>
        </footer>
      </form>
    </Sheet>
    {review && <ActionReview review={review} close={() => setReview(null)}/>}
  </>;
}
