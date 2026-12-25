import React from "react";
import { Browser } from "@wailsio/runtime";
import {
  CheckCircle2,
  Download,
  ExternalLink,
  FolderOpen,
  HardDrive,
  Loader2,
  RefreshCw,
  Sparkles,
  Terminal,
  Wifi,
  WifiOff,
  X,
  Zap,
} from "lucide-react";
import appIconImg from "../assets/appicon.png";
import type {
  AIHealthStatus,
  APIPreset,
  CLIInstallResult,
  ConnectionTestResult,
  ProviderKind,
  PublicConfig,
  SelfUpdateInfo,
} from "../types";

interface Props {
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
  onSave: (e: React.FormEvent) => void;
  onSaveAndTest: () => void;
  onClose: () => void;
}

export function SettingsSheet(p: Props) {
  return (
    <div
      onClick={p.onClose}
      className="fixed inset-0 z-40 flex items-center justify-center bg-black/30 p-5 backdrop-blur-[4px]"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook flex max-h-[88vh] w-full max-w-[740px] flex-col overflow-hidden rounded-[22px]"
      >
        {/* Header */}
        <div
          className="flex items-center justify-between border-b px-6 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div>
            <h2 className="text-[16px] font-semibold tracking-tight" style={{ color: "var(--ink-primary)" }}>
              偏好设置
            </h2>
            <p className="text-[11.5px]" style={{ color: "var(--ink-secondary)" }}>
              配对、云仓和 AI 查源使用不同的服务，请按需开启
            </p>
          </div>
          <button
            onClick={p.onClose}
            className="apple-press rounded-full p-1.5"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Scrollable Body */}
        <form onSubmit={p.onSave} className="flex-1 space-y-5 overflow-auto p-6 text-xs">
          {/* 0. AppSync 客户端版本与更新（醒目专属卡片） */}
          <section
            className="flex flex-wrap items-center justify-between gap-3 rounded-[16px] border p-4"
            style={{
              background: p.selfUpdateInfo?.hasUpdate ? "var(--accent-soft)" : "var(--bg-surface-alt)",
              borderColor: p.selfUpdateInfo?.hasUpdate ? "var(--accent)" : "var(--border-hairline)",
            }}
          >
            <div className="flex min-w-0 items-center gap-3">
              <img
                src={appIconImg}
                alt="AppSync"
                className="h-10 w-10 shrink-0 rounded-[10px] shadow-sm"
                draggable={false}
              />
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[13.5px] font-semibold tracking-tight" style={{ color: "var(--ink-primary)" }}>
                    AppSync 客户端
                  </span>
                  <span
                    className="rounded-full px-2 py-0.5 font-mono text-[10.5px] font-semibold"
                    style={{ background: "var(--bg-surface)", color: "var(--ink-secondary)" }}
                  >
                    v{p.appVersion}
                  </span>
                  {p.selfUpdateInfo?.hasUpdate ? (
                    <span
                      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-semibold text-white"
                      style={{ background: "var(--accent)" }}
                    >
                      <Sparkles className="h-2.5 w-2.5" />
                      发现新版 v{p.selfUpdateInfo.latestVersion}
                    </span>
                  ) : p.selfUpdateInfo && !p.selfUpdateInfo.hasUpdate && p.selfUpdateInfo.latestVersion ? (
                    <span
                      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                      style={{ background: "var(--ok-soft)", color: "var(--ok)" }}
                    >
                      <CheckCircle2 className="h-2.5 w-2.5" />
                      已是最新版本
                    </span>
                  ) : null}
                </div>
                <p className="mt-0.5 text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  {p.selfUpdateInfo?.hasUpdate
                    ? `新版本 v${p.selfUpdateInfo.latestVersion} 已就绪，支持一键校验并原地重启升级`
                    : "启动时静默检查一次 · 后台每 24 小时复查 · 支持完整校验后原地升级"}
                </p>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              {p.selfUpdateInfo?.hasUpdate ? (
                <button
                  type="button"
                  onClick={p.onOpenSelfUpdateModal}
                  className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-2 text-xs font-semibold text-white shadow-sm"
                  style={{ background: "var(--accent)" }}
                >
                  <Download className="h-3.5 w-3.5" />
                  立即更新 v{p.selfUpdateInfo.latestVersion}
                </button>
              ) : (
                <button
                  type="button"
                  onClick={p.onCheckSelfUpdate}
                  disabled={p.checkingSelfUpdate}
                  className="apple-press inline-flex items-center gap-1.5 rounded-full border px-4 py-2 text-xs font-semibold disabled:opacity-50"
                  style={{
                    background: "var(--bg-surface)",
                    borderColor: "var(--border-strong)",
                    color: "var(--ink-primary)",
                  }}
                >
                  {p.checkingSelfUpdate ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" style={{ color: "var(--accent)" }} />
                  ) : (
                    <Download className="h-3.5 w-3.5" style={{ color: "var(--accent)" }} />
                  )}
                  {p.checkingSelfUpdate ? "检查更新中..." : "检查客户端更新"}
                </button>
              )}
            </div>
          </section>

          {/* 1. AI 引擎选择与真实连测 */}
          <section className="space-y-3">
            <div className="flex items-center justify-between">
              <span className="text-[11px] font-semibold tracking-wide uppercase" style={{ color: "var(--ink-muted)" }}>
                后台智能引擎（BYO AI）
              </span>
              <div className="flex items-center gap-2">
                <span className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  检测到 {p.providers.filter((x) => x.category === "cli" && x.available).length} 个可用本地 Agent CLI
                </span>
                <button
                  type="button"
                  onClick={p.onReprobeProviders}
                  disabled={p.reprobingProviders || Boolean(p.installingCLI)}
                  className="apple-press inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium disabled:opacity-40"
                  style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
                  title="重新扫描本机已安装的 Agent CLI（自动读取最新系统 PATH 与常见安装目录）"
                >
                  <RefreshCw className={`h-3 w-3 ${p.reprobingProviders ? "animate-spin" : ""}`} />
                  重新检测
                </button>
              </div>
            </div>

            {p.cliInstallRes && (
              <div
                className="flex items-start gap-2.5 rounded-[14px] p-3.5"
                style={{
                  background: p.cliInstallRes.success ? "var(--ok-soft)" : "var(--warn-soft)",
                  color: p.cliInstallRes.success ? "var(--ok)" : "var(--warn)",
                }}
              >
                {p.cliInstallRes.success ? (
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" />
                ) : (
                  <Download className="mt-0.5 h-4 w-4 shrink-0" />
                )}
                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-semibold">
                      {p.cliInstallRes.success ? "安装就绪 · " : "安装提示 · "}
                      {p.cliInstallRes.name}
                    </span>
                    <div className="flex items-center gap-1.5">
                      {p.cliInstallRes.success && p.cliInstallRes.kind && (
                        <button
                          type="button"
                          onClick={() => p.onLaunchCLILogin(p.cliInstallRes!.kind)}
                          className="apple-press inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[11px] font-semibold text-white"
                          style={{ background: "var(--ok)" }}
                        >
                          <Terminal className="h-3 w-3" />
                          打开终端登录
                        </button>
                      )}
                      {p.cliInstallRes.needsNodeJs && (
                        <button
                          type="button"
                          onClick={p.onInstallNodeJS}
                          disabled={Boolean(p.installingCLI)}
                          className="apple-press inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[11px] font-semibold text-white disabled:opacity-50"
                          style={{ background: "var(--accent)" }}
                        >
                          {p.installingCLI === "nodejs" ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : (
                            <Download className="h-3 w-3" />
                          )}
                          {p.installingCLI === "nodejs" ? "正在安装 Node.js..." : "一键安装 Node.js LTS"}
                        </button>
                      )}
                      {p.cliInstallRes.docsUrl && (
                        <button
                          type="button"
                          onClick={() => void Browser.OpenURL(p.cliInstallRes!.docsUrl!).catch(() => {})}
                          className="apple-press inline-flex items-center gap-1 rounded-full px-2 py-1 text-[10.5px] font-medium"
                          style={{ background: "var(--bg-surface)", color: "var(--ink-secondary)" }}
                        >
                          <ExternalLink className="h-3 w-3" />
                          官网
                        </button>
                      )}
                    </div>
                  </div>
                  <p className="opacity-95">{p.cliInstallRes.message}</p>
                  {p.cliInstallRes.installedPath && (
                    <p className="truncate font-mono text-[10.5px] opacity-80">
                      路径：{p.cliInstallRes.installedPath}
                    </p>
                  )}
                </div>
              </div>
            )}

            {p.connResult && (
              <div
                className="flex items-start gap-2.5 rounded-[14px] p-3.5"
                style={{
                  background: p.connResult.success ? "var(--ok-soft)" : "var(--danger-soft)",
                  color: p.connResult.success ? "var(--ok)" : "var(--danger)",
                }}
              >
                {p.connResult.success ? (
                  <Wifi className="mt-0.5 h-4 w-4 shrink-0" />
                ) : (
                  <WifiOff className="mt-0.5 h-4 w-4 shrink-0" />
                )}
                <div className="min-w-0 flex-1">
                  <div className="flex items-center justify-between gap-2 font-semibold">
                    <span>
                      {p.connResult.success ? "已真实连通 · " : "连接失败 · "}
                      {p.connResult.name}
                    </span>
                    <div className="flex items-center gap-2">
                      {!p.connResult.success &&
                        p.providers.some((x) => x.category === "cli" && x.kind === p.connResult?.kind && x.available) && (
                          <button
                            type="button"
                            onClick={() => p.onLaunchCLILogin(p.connResult!.kind)}
                            className="apple-press inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-[10.5px] font-semibold"
                            style={{ background: "var(--bg-surface)", color: "var(--ink-primary)" }}
                          >
                            <Terminal className="h-3 w-3" />
                            去终端登录
                          </button>
                        )}
                      <span className="font-mono text-[10.5px]">{p.connResult.latencyMs}ms</span>
                    </div>
                  </div>
                  <p className="mt-0.5 opacity-90">{p.connResult.message}</p>
                </div>
              </div>
            )}

            <div className="grid grid-cols-3 gap-2">
              {p.providers
                .filter((x) => x.category === "cli")
                .map((cli) => {
                  const active = p.formAIProvider === cli.kind;
                  const installingThis = p.installingCLI === cli.kind;
                  return (
                    <div
                      role="button"
                      tabIndex={0}
                      key={cli.kind}
                      onClick={() => p.setFormAIProvider(cli.kind)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          p.setFormAIProvider(cli.kind);
                        }
                      }}
                      className="apple-press cursor-pointer rounded-[13px] border p-3 text-left transition"
                      style={{
                        background: active ? "var(--accent-soft)" : "var(--bg-surface)",
                        borderColor: active ? "var(--accent)" : "var(--border-hairline)",
                      }}
                    >
                      <div className="flex items-center justify-between gap-1.5 font-semibold" style={{ color: "var(--ink-primary)" }}>
                        <span className="truncate">{cli.name}</span>
                        {cli.available ? (
                          <span
                            className="shrink-0 rounded-full px-1.5 py-0.5 text-[10px] font-semibold"
                            style={{ background: "var(--ok-soft)", color: "var(--ok)" }}
                          >
                            已装
                          </span>
                        ) : (
                          <button
                            type="button"
                            disabled={Boolean(p.installingCLI)}
                            onClick={(e) => {
                              e.stopPropagation();
                              p.onInstallCLI(cli.kind);
                            }}
                            className="apple-press inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-semibold text-white disabled:opacity-50"
                            style={{ background: "var(--accent)" }}
                            title={`一键自动安装官方 ${cli.name}`}
                          >
                            {installingThis ? (
                              <Loader2 className="h-2.5 w-2.5 animate-spin" />
                            ) : (
                              <Download className="h-2.5 w-2.5" />
                            )}
                            {installingThis ? "安装中..." : "一键安装"}
                          </button>
                        )}
                      </div>
                      <div className="mt-1.5 flex items-center justify-between gap-1.5">
                        <div className="min-w-0 flex-1 truncate text-[10.5px]" style={{ color: "var(--ink-secondary)" }}>
                          {installingThis ? "正在后台安装官方 CLI，请稍候..." : cli.detail}
                        </div>
                        {cli.available && (
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              p.onLaunchCLILogin(cli.kind);
                            }}
                            className="apple-press inline-flex shrink-0 items-center gap-0.5 rounded-full px-1.5 py-0.5 text-[10px] font-medium"
                            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
                            title={`打开终端启动 ${cli.name} 登录授权`}
                          >
                            <Terminal className="h-2.5 w-2.5" />
                            登录
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
            </div>

            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => p.setFormAIProvider("openai_compat")}
                className="apple-press rounded-full border px-3.5 py-1.5 font-semibold"
                style={{
                  background: p.formAIProvider === "openai_compat" ? "var(--ink-primary)" : "var(--bg-surface)",
                  color: p.formAIProvider === "openai_compat" ? "var(--bg-surface)" : "var(--ink-primary)",
                  borderColor: "var(--border-hairline)",
                }}
              >
                直连大模型 API Key（12 家预设）
              </button>
              <button
                type="button"
                onClick={() => p.setFormAIProvider("custom_cli")}
                className="apple-press rounded-full border px-3.5 py-1.5 font-semibold"
                style={{
                  background: p.formAIProvider === "custom_cli" ? "var(--ink-primary)" : "var(--bg-surface)",
                  color: p.formAIProvider === "custom_cli" ? "var(--bg-surface)" : "var(--ink-primary)",
                  borderColor: "var(--border-hairline)",
                }}
              >
                自定义本地 CLI
              </button>
              <button
                type="button"
                onClick={() => p.setFormAIProvider("disabled")}
                className="apple-press rounded-full border px-3.5 py-1.5 font-medium"
                style={{
                  background: p.formAIProvider === "disabled" ? "var(--warn-soft)" : "var(--bg-surface)",
                  color: p.formAIProvider === "disabled" ? "var(--warn)" : "var(--ink-secondary)",
                  borderColor: "var(--border-hairline)",
                }}
              >
                纯离线（禁用 AI）
              </button>
            </div>

            {p.formAIProvider === "openai_compat" && (
              <div className="space-y-3 rounded-[15px] p-4" style={{ background: "var(--bg-surface-alt)" }}>
                <div className="flex flex-wrap gap-1.5">
                  {p.presets.map((pre) => (
                    <button
                      type="button"
                      key={pre.id}
                      onClick={() => p.onSelectPreset(pre)}
                      className="apple-press rounded-full px-2.5 py-1 text-[11px] font-medium"
                      style={{
                        background: p.formPresetId === pre.id ? "var(--accent)" : "var(--bg-surface)",
                        color: p.formPresetId === pre.id ? "#fff" : "var(--ink-secondary)",
                      }}
                    >
                      {pre.name}
                    </button>
                  ))}
                </div>
                <div className="grid grid-cols-3 gap-2.5">
                  <Field label="Base URL" value={p.formBaseUrl} onChange={p.setFormBaseUrl} />
                  <Field label="模型名称" value={p.formModel} onChange={p.setFormModel} />
                  <Field
                    label={`API Key (${p.cfg?.hasApiKey ? "已加密" : "未填"})`}
                    value={p.formApiKey}
                    onChange={p.setFormApiKey}
                    type="password"
                    placeholder={p.cfg?.hasApiKey ? "留空保持不变" : "sk-..."}
                  />
                </div>
              </div>
            )}

            {p.formAIProvider === "custom_cli" && (
              <div className="grid grid-cols-2 gap-3 rounded-[15px] p-4" style={{ background: "var(--bg-surface-alt)" }}>
                <Field label="CLI 命令或路径" value={p.formCustomCmd} onChange={p.setFormCustomCmd} placeholder="myagent" />
                <Field label="参数模板 ({prompt})" value={p.formCustomArgs} onChange={p.setFormCustomArgs} placeholder="-p {prompt}" />
              </div>
            )}
          </section>

          {/* 2. 多机同步与目录监听 */}
          <section className="space-y-3 border-t pt-4" style={{ borderColor: "var(--border-hairline)" }}>
            <div className="text-[11px] font-semibold tracking-wide uppercase" style={{ color: "var(--ink-muted)" }}>
              同步仓库、监控目录与系统行为
            </div>
            <div className="grid grid-cols-2 gap-3">
              <Field label="本机名称" value={p.formMachineName} onChange={p.setFormMachineName} />
              <Field
                label="云端私有仓库地址（GitHub / Gitee，可选）"
                value={p.formRepoUrl}
                onChange={p.setFormRepoUrl}
                placeholder="https://github.com/user/my-appsync.git"
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="mb-1 flex items-center gap-1 text-[11px] font-medium" style={{ color: "var(--ink-secondary)" }}>
                  <FolderOpen className="h-3.5 w-3.5" /> 便携软件目录（每行一个，首行默认）
                </label>
                <textarea
                  rows={2}
                  placeholder="留空时使用 AppSync 数据目录下的 portable-apps"
                  value={p.formPortableDirs}
                  onChange={(e) => p.setFormPortableDirs(e.target.value)}
                  className="w-full rounded-[11px] border px-3 py-2 font-mono text-[11.5px] outline-none"
                  style={{
                    background: "var(--bg-surface)",
                    borderColor: "var(--border-hairline)",
                    color: "var(--ink-primary)",
                  }}
                />
              </div>
              <div>
                <label className="mb-1 flex items-center gap-1 text-[11px] font-medium" style={{ color: "var(--ink-secondary)" }}>
                  <FolderOpen className="h-3.5 w-3.5" /> 额外下载监控目录（网盘/迅雷/微信）
                </label>
                <textarea
                  rows={2}
                  value={p.formExtraDownloadDirs}
                  onChange={(e) => p.setFormExtraDownloadDirs(e.target.value)}
                  placeholder={"D:\\BaiduNetdiskDownload\nD:\\QuarkDownload"}
                  className="w-full rounded-[11px] border px-3 py-2 font-mono text-[11.5px] outline-none"
                  style={{
                    background: "var(--bg-surface)",
                    borderColor: "var(--border-hairline)",
                    color: "var(--ink-primary)",
                  }}
                />
              </div>
            </div>

            <Field
              label={`GitHub Token（用于私有兜底包与新版检测 · ${p.cfg?.hasGitHubToken ? "已 DPAPI 加密" : "可选"}）`}
              value={p.formGitHubToken}
              onChange={p.setFormGitHubToken}
              type="password"
              placeholder={p.cfg?.hasGitHubToken ? "留空保持不变" : "ghp_..."}
            />

            <div className="grid grid-cols-3 gap-2.5 pt-1">
              <ToggleTile
                title="网盘链接/提取码记忆"
                sub="默认关闭。开启后从剪贴板记录到本地，不自动关联软件"
                checked={p.formCloudClip}
                onChange={p.setFormCloudClip}
              />
              <ToggleTile
                title="开机静默托盘自启"
                sub="免管理员权限后台记账"
                checked={p.autoStartOn}
                onChange={p.onToggleAutoStart}
              />
              <ToggleTile
                title="关闭最小化到托盘"
                sub="点击 × 隐藏至系统托盘"
                checked={p.formMinToTray}
                onChange={p.setFormMinToTray}
              />
            </div>
          </section>

          {/* Footer */}
          <div
            className="flex flex-wrap items-center justify-between gap-2 border-t pt-4"
            style={{ borderColor: "var(--border-hairline)" }}
          >
            <div className="flex flex-wrap items-center gap-2 text-[11px]" style={{ color: "var(--ink-muted)" }}>
              <span className="inline-flex items-center gap-1.5 opacity-80" title={p.cfg?.dataDir}>
                <HardDrive className="h-3.5 w-3.5" />
                <span className="max-w-[260px] truncate">{p.cfg?.dataDir}</span>
              </span>
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={p.onSaveAndTest}
                disabled={p.testingConn || p.savingCfg || p.formAIProvider === "disabled"}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-2 text-xs font-semibold disabled:opacity-40"
                style={{ background: "var(--ok-soft)", color: "var(--ok)" }}
              >
                {p.testingConn ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Zap className="h-3.5 w-3.5" />}
                {p.testingConn ? "真实握手中..." : "保存并测试连接"}
              </button>
              <button
                type="submit"
                disabled={p.savingCfg || p.testingConn}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-5 py-2 text-xs font-semibold text-white disabled:opacity-40"
                style={{ background: "var(--accent)" }}
              >
                {p.savingCfg ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCircle2 className="h-3.5 w-3.5" />}
                保存
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  );
}

function Field(props: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  type?: string;
  placeholder?: string;
}) {
  return (
    <div>
      <label className="mb-1 block text-[11px] font-medium" style={{ color: "var(--ink-secondary)" }}>
        {props.label}
      </label>
      <input
        type={props.type || "text"}
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        placeholder={props.placeholder}
        className="w-full rounded-[11px] border px-3 py-2 text-xs outline-none"
        style={{
          background: "var(--bg-surface)",
          borderColor: "var(--border-hairline)",
          color: "var(--ink-primary)",
        }}
      />
    </div>
  );
}

function ToggleTile(props: {
  title: string;
  sub: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label
      className="flex cursor-pointer items-center justify-between gap-2 rounded-[13px] border px-3 py-2.5"
      style={{ background: "var(--bg-surface)", borderColor: "var(--border-hairline)" }}
    >
      <div className="min-w-0">
        <div className="truncate font-semibold" style={{ color: "var(--ink-primary)" }}>
          {props.title}
        </div>
        <div className="truncate text-[10px]" style={{ color: "var(--ink-muted)" }}>
          {props.sub}
        </div>
      </div>
      <input
        type="checkbox"
        checked={props.checked}
        onChange={(e) => props.onChange(e.target.checked)}
        className="h-4 w-4 shrink-0 accent-[#0071e3]"
      />
    </label>
  );
}
