import { downloadSource, installationOrigin, verifiedDeployment } from "../workflow";
import { Browser } from "@wailsio/runtime";
import React, { useEffect, useState } from "react";
import {
  Archive,
  ArrowUpCircle,
  Check,
  Copy,
  Edit3,
  Loader2,
  Lock,
  Sparkles,
  Trash2,
  Unlock,
  X,
} from "lucide-react";
import { AppIcon } from "./AppIcon";
import type { AppEntry, UpdateInfo } from "../types";

interface Props {
  app: AppEntry;
  iconDataUrl?: string;
  updateInfo?: UpdateInfo;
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
  onToggleLock: (app: AppEntry) => void;
  onBackup: (app: AppEntry) => void;
  onUpgrade: (app: AppEntry) => void;
  onUninstall: (app: AppEntry) => void;
  onCopy: (label: string, text: string) => void;
}

export function QuickLookSheet({
  app,
  iconDataUrl,
  updateInfo,
  identifying,
  backingUp,
  onClose,
  onIdentify,
  onSaveSource,
  onToggleLock,
  onBackup,
  onUpgrade,
  onUninstall,
  onCopy,
}: Props) {
  const [editingSource, setEditingSource] = useState(false);
  const [savingSource, setSavingSource] = useState(false);
  const [openError, setOpenError] = useState("");
  const [ghInput, setGhInput] = useState(app.source.githubRepo || "");
  const [wingetInput, setWingetInput] = useState(app.source.wingetId || "");
  const [urlInput, setUrlInput] = useState(
    app.source.downloadPageUrl || app.source.homepageUrl || ""
  );
  const [shareCodeInput, setShareCodeInput] = useState(app.source.shareCode || "");

  useEffect(() => {
    setGhInput(app.source.githubRepo || "");
    setWingetInput(app.source.wingetId || "");
    setUrlInput(app.source.downloadPageUrl || app.source.homepageUrl || "");
    setShareCodeInput(app.source.shareCode || "");
  }, [app.appId, app.source.githubRepo, app.source.wingetId, app.source.downloadPageUrl, app.source.homepageUrl, app.source.shareCode]);

  async function handleSaveManualSource(e: React.FormEvent) {
    e.preventDefault();
    setSavingSource(true);
    try {
      await onSaveSource(app, {
        githubRepo: ghInput.trim(),
        wingetId: wingetInput.trim(),
        homepageUrl: urlInput.trim(),
        downloadPageUrl: urlInput.trim(),
        shareCode: shareCodeInput.trim(),
      });
      setEditingSource(false);
    } catch {
      // Parent displays the backend error. Keep edits for retry.
    } finally {
      setSavingSource(false);
    }
  }
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const kindLabel =
    app.installKind === "installer"
      ? "安装版"
      : app.installKind === "portable"
      ? "便携版"
      : app.installKind === "msix"
      ? (navigator.userAgent.includes("Macintosh") ? "Mac App Store" : "Windows 打包应用（MSIX / AppX）")
      : app.installKind === "unknown" ? "安装方式待确认"
      : "包管理器";

  const source = downloadSource(app);
  const repo = app.source.githubRepo || "";
  const releasePage = !app.customLocked && !!repo && /^[a-z\d][a-z\d_.-]*\/[a-z\d][a-z\d_.-]*$/i.test(repo)
    && !repo.includes("..") && !/^ai/i.test(app.source.resolvedBy || "") ? "https://github.com/" + repo + "/releases" : "";
  const vendorPage = ["product_catalog", "builtin_catalog"].includes(app.source.resolvedBy || "") ? app.source.homepageUrl : "";
  const moreInfo = releasePage || vendorPage;
  const deployment = verifiedDeployment(app);
  const evidence: Record<string, string> = {
    app_updater_meta: "软件内置的更新配置", electron_meta: "软件包中登记的项目",
    registry_url: "系统登记的网址", known_source: "发布者、产品名与程序入口匹配",
    builtin_catalog: "本机软件信息与产品目录匹配", winget_registration: "WinGet 安装记录",
    winget_catalog: "安装登记与 WinGet 目录匹配",
    product_catalog: "软件名、发布者、入口与产品目录相符，安装前将复核厂商安装包",
  };

  return (
    <div
      onClick={onClose}
      className="fixed inset-0 z-[65] flex items-center justify-center bg-black/25 p-4 backdrop-blur-[3px]"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook w-full max-h-[90vh] max-w-[440px] overflow-y-auto rounded-[22px] p-5"
      >
        {/* Header */}
        <div className="flex items-start justify-between gap-3">
          <div className="flex items-center gap-3.5">
            <AppIcon name={app.displayName} iconDataUrl={iconDataUrl} size="lg" />
            <div className="min-w-0">
              <h3 className="truncate text-[17px] font-semibold tracking-tight" style={{ color: "var(--ink-primary)" }}>
                {app.displayName}
              </h3>
              <p className="mt-0.5 text-xs" style={{ color: "var(--ink-secondary)" }}>
                {app.version ? `v${app.version}` : "版本未知"} · {kindLabel}
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="apple-press rounded-full p-1.5"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            aria-label="关闭"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Update Callout if available */}
        {app.locationUnavailable && <p className="my-3 text-xs" style={{color: "var(--warn)"}}>原程序位置已失效，请重新收录有效位置。此条目不参与安装、备份或卸载。</p>}
        {updateInfo?.hasUpdate && !app.customLocked && !app.locationUnavailable && (
          <div
            className="mt-4 flex items-center justify-between rounded-[14px] px-3.5 py-2.5 text-xs"
            style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
          >
            <div className="flex items-center gap-2 font-medium">
              <ArrowUpCircle className="h-4 w-4 shrink-0" />
              <span>发现新版本 {updateInfo.latestVersion}</span>
            </div>
            <button
              onClick={() => onUpgrade(app)}
              className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold text-white"
              style={{ background: "var(--accent)" }}
            >
              确认更新方式
            </button>
          </div>
        )}

        <div className="mt-3 space-y-1 break-words text-xs text-[var(--ink-secondary)]">
          <p>原安装渠道 · {installationOrigin(app)}</p>
          {deployment && <p>当前版本由 AppSync 通过 {deployment} 安装或更新</p>}
          {!!updateInfo?.message && !updateInfo.hasUpdate && <p style={updateInfo.failed ? {color:"var(--warn)"} : undefined}>更新检查 · {updateInfo.message}</p>}
          {!updateInfo && !app.locationUnavailable && !app.customLocked && app.installKind === "unknown" &&
            <p>还不能确认安装方式，请使用软件自带的更新功能，以免覆盖原文件。</p>}
        </div>
        <div
          className="mt-4 space-y-3 rounded-[15px] p-3.5 text-xs"
          style={{ background: "var(--bg-surface-alt)" }}
        >
          <div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                {source.prefix} {app.customLocked ? "（已锁定自定义，不自动覆盖）" : ""}
              </span>
              <button
                type="button"
                onClick={() => setEditingSource((v) => !v)}
                className="apple-press inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                style={{ background: "var(--bg-surface)", color: "var(--accent)" }}
              >
                <Edit3 className="h-3 w-3" />
                {editingSource ? "取消编辑" : "手动修正来源"}
              </button>
            </div>

            {editingSource ? (
              <form onSubmit={handleSaveManualSource} className="mt-2 space-y-2">
                <input
                  value={ghInput}
                  onChange={(e) => setGhInput(e.target.value)}
                  placeholder="GitHub 仓库（如 joeseesun/sip）"
                  className="w-full rounded-[9px] border px-2.5 py-1.5 font-mono text-[11px] outline-none"
                  style={{
                    background: "var(--bg-surface)",
                    borderColor: "var(--border-hairline)",
                    color: "var(--ink-primary)",
                  }}
                />
                <input
                  value={urlInput}
                  onChange={(e) => setUrlInput(e.target.value)}
                  placeholder="官网 / 下载页 / 网盘链接（如 https://...）"
                  className="w-full rounded-[9px] border px-2.5 py-1.5 font-mono text-[11px] outline-none"
                  style={{
                    background: "var(--bg-surface)",
                    borderColor: "var(--border-hairline)",
                    color: "var(--ink-primary)",
                  }}
                />
                <div className="grid grid-cols-2 gap-2">
                  <input
                    value={wingetInput}
                    onChange={(e) => setWingetInput(e.target.value)}
                    placeholder="Winget ID（可选）"
                    className="w-full rounded-[9px] border px-2.5 py-1.5 font-mono text-[11px] outline-none"
                    style={{
                      background: "var(--bg-surface)",
                      borderColor: "var(--border-hairline)",
                      color: "var(--ink-primary)",
                    }}
                  />
                  <input
                    value={shareCodeInput}
                    onChange={(e) => setShareCodeInput(e.target.value)}
                    placeholder="网盘提取码（可选）"
                    className="w-full rounded-[9px] border px-2.5 py-1.5 font-mono text-[11px] outline-none"
                    style={{
                      background: "var(--bg-surface)",
                      borderColor: "var(--border-hairline)",
                      color: "var(--ink-primary)",
                    }}
                  />
                </div>
                <div className="flex justify-end">
                  <button
                    type="submit"
                    disabled={savingSource}
                    className="apple-press inline-flex items-center gap-1 rounded-full px-3.5 py-1 text-[11px] font-semibold text-white disabled:opacity-50"
                    style={{ background: "var(--accent)" }}
                  >
                    {savingSource ? <Loader2 className="h-3 w-3 animate-spin" /> : <Check className="h-3 w-3" />}
                    保存来源
                  </button>
                </div>
              </form>
            ) : (
              <div className="mt-0.5 flex items-center justify-between gap-2">
                <span className="truncate font-mono text-[11.5px] font-medium" style={{ color: "var(--ink-primary)" }}>
                  {source.label || "尚未确认"}
                </span>
                {source.address && (
                  <button
                    onClick={() => onCopy(source.prefix, source.address)}
                    className="apple-press inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                    style={{ background: "var(--bg-surface)", color: "var(--accent)" }}
                  >
                    <Copy className="h-3 w-3" /> 复制
                  </button>
                )}
              </div>
            )}
          </div>

          {!editingSource && source.label && evidence[app.source.resolvedBy || ""] &&
            <p className="text-[11px] text-[var(--ink-secondary)]">依据 · {evidence[app.source.resolvedBy || ""]}</p>}
          {!editingSource && moreInfo?.startsWith("https://") && (
            <button className="text-[var(--accent)] underline" title={moreInfo}
              onClick={() => void Browser.OpenURL(moreInfo).catch(() => setOpenError("无法打开浏览器，请复制地址后访问。"))}>
              {releasePage ? "查看 GitHub 发布页" : "打开厂商网站"}
            </button>
          )}
          {openError && <p role="alert">{openError}</p>}
          {app.source.shareCode && (
            <div
              className="flex items-center justify-between border-t pt-2.5"
              style={{ borderColor: "var(--border-hairline)" }}
            >
              <div>
                <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                  网盘提取码 / 分享码
                </div>
                <div className="mt-0.5 font-mono text-sm font-bold tracking-wider" style={{ color: "var(--warn)" }}>
                  {app.source.shareCode}
                </div>
              </div>
              <button
                onClick={() => onCopy("网盘提取码", app.source.shareCode || "")}
                className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold"
                style={{ background: "var(--bg-surface)", color: "var(--ink-primary)" }}
              >
                复制提取码
              </button>
            </div>
          )}

          <div
            className="grid grid-cols-2 gap-3 border-t pt-2.5"
            style={{ borderColor: "var(--border-hairline)" }}
          >
            <div className="min-w-0">
              <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                {app.clueSignals?.includes("verified_product_signer") ? "已验证的签名者" : "登记或文件中的发布者"}
              </div>
              <div className="mt-0.5 truncate font-medium" style={{ color: "var(--ink-primary)" }}>
                {(app.clueSignals?.includes("verified_product_signer") ? app.signerSubject : app.publisher) || "未记录"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                私有备份
              </div>
              <div
                className="mt-0.5 truncate font-medium"
                style={{ color: app.backupAsset ? "var(--ok)" : "var(--ink-secondary)" }}
              >
                {app.backupAsset
                  ? `已备份 (${(app.backupAsset.sizeBytes / 1024 / 1024).toFixed(1)} MB)`
                  : "尚未备份"}
              </div>
            </div>
          </div>

          {app.installPath && (
            <div
              className="border-t pt-2.5"
              style={{ borderColor: "var(--border-hairline)" }}
            >
              <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                安装目录（已隐私脱敏）
              </div>
              <div className="mt-0.5 truncate font-mono text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                {app.installPath}
              </div>
            </div>
          )}
        </div>

        {/* Clean Action Buttons */}
        <div className="mt-4 grid grid-cols-2 gap-2">
          <button
            onClick={() => onIdentify(app)}
            disabled={identifying || app.customLocked || app.locationUnavailable}
            className="apple-press inline-flex items-center justify-center gap-1.5 rounded-[12px] px-3 py-2.5 text-xs font-semibold text-white disabled:opacity-50"
            style={{ background: "var(--accent)" }}
          >
            {identifying ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Sparkles className="h-3.5 w-3.5" />}
            {identifying ? "后台识别中..." : app.sourceStatus === "identified" ? "重新 AI 识别" : "让 AI 识别来源"}
          </button>

          <button
            onClick={() => onToggleLock(app)}
            className="apple-press inline-flex items-center justify-center gap-1.5 rounded-[12px] px-3 py-2.5 text-xs font-semibold"
            style={{
              background: app.customLocked ? "var(--warn-soft)" : "var(--bg-surface-alt)",
              color: app.customLocked ? "var(--warn)" : "var(--ink-primary)",
            }}
          >
            {app.customLocked ? <Lock className="h-3.5 w-3.5" /> : <Unlock className="h-3.5 w-3.5" />}
            {app.customLocked ? "已锁定自定义" : "锁定自定义版"}
          </button>
        </div>

        <div className="mt-2 flex items-center gap-2">
          <button
            onClick={() => onBackup(app)}
            disabled={backingUp || app.installKind !== "portable" || app.locationUnavailable}
            title="仅支持已确认独立目录的便携软件"
            className="apple-press inline-flex flex-1 disabled:opacity-40 items-center justify-center gap-1.5 rounded-[12px] px-3 py-2 text-xs font-medium"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-primary)" }}
          >
            {backingUp ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}
            {app.backupAsset ? "更新私有备份" : "创建私有备份"}
          </button>
          <button
            disabled={app.locationUnavailable || app.installKind === "unknown"}
            onClick={() => {
              onClose();
              onUninstall(app);
            }}
            className="apple-press inline-flex flex-1 disabled:opacity-40 items-center justify-center gap-1.5 rounded-[12px] px-3 py-2 text-xs font-semibold"
            style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
          >
            <Trash2 className="h-3.5 w-3.5" />
            {app.installKind === "unknown" ? "安装方式待确认，暂不清理" : app.installKind === "msix" ? "卸载应用" : "卸载与清理"}
          </button>
        </div>
      </div>
    </div>
  );
}
