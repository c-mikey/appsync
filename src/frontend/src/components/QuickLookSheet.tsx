import React, { useEffect } from "react";
import {
  Archive,
  ArrowUpCircle,
  Check,
  Copy,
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
  onToggleLock,
  onBackup,
  onUpgrade,
  onUninstall,
  onCopy,
}: Props) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const kindLabel =
    app.installKind === "installer"
      ? "官方安装版"
      : app.installKind === "portable"
      ? "绿色免安装"
      : app.installKind === "msix"
      ? "Microsoft Store / MSIX"
      : "包管理器";

  const primarySource =
    app.source.wingetId
      ? `winget · ${app.source.wingetId}`
      : app.source.githubRepo
      ? `github.com/${app.source.githubRepo}`
      : app.source.downloadPageUrl || app.source.homepageUrl || "暂未识别";

  return (
    <div
      onClick={onClose}
      className="fixed inset-0 z-40 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[3px]"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook w-full max-w-[440px] overflow-hidden rounded-[22px] p-5"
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
        {updateInfo?.hasUpdate && !app.customLocked && (
          <div
            className="mt-4 flex items-center justify-between rounded-[14px] px-3.5 py-2.5 text-xs"
            style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
          >
            <div className="flex items-center gap-2 font-medium">
              <ArrowUpCircle className="h-4 w-4 shrink-0" />
              <span>发现官方新版本 {updateInfo.latestVersion}</span>
            </div>
            <button
              onClick={() => onUpgrade(app)}
              className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold text-white"
              style={{ background: "var(--accent)" }}
            >
              立即升级
            </button>
          </div>
        )}

        {/* Inset Metadata Grid */}
        <div
          className="mt-4 space-y-3 rounded-[15px] p-3.5 text-xs"
          style={{ background: "var(--bg-surface-alt)" }}
        >
          <div>
            <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
              来源档案 {app.customLocked ? "（已锁定自定义，不自动覆盖）" : ""}
            </div>
            <div className="mt-0.5 flex items-center justify-between gap-2">
              <span className="truncate font-mono text-[11.5px] font-medium" style={{ color: "var(--ink-primary)" }}>
                {primarySource}
              </span>
              {(app.source.downloadPageUrl || app.source.homepageUrl || app.source.githubRepo) && (
                <button
                  onClick={() =>
                    onCopy(
                      "来源地址",
                      app.source.downloadPageUrl ||
                        app.source.homepageUrl ||
                        `https://github.com/${app.source.githubRepo}`
                    )
                  }
                  className="apple-press inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                  style={{ background: "var(--bg-surface)", color: "var(--accent)" }}
                >
                  <Copy className="h-3 w-3" /> 复制
                </button>
              )}
            </div>
          </div>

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
                发布者 / 数字签名
              </div>
              <div className="mt-0.5 truncate font-medium" style={{ color: "var(--ink-primary)" }}>
                {app.signerSubject || app.publisher || "无签名信息"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                私有云兜底包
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
          {app.sourceStatus !== "identified" ? (
            <button
              onClick={() => onIdentify(app)}
              disabled={identifying}
              className="apple-press inline-flex items-center justify-center gap-1.5 rounded-[12px] px-3 py-2.5 text-xs font-semibold text-white disabled:opacity-50"
              style={{ background: "var(--accent)" }}
            >
              {identifying ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Sparkles className="h-3.5 w-3.5" />}
              {identifying ? "后台识别中..." : "让 AI 识别来源"}
            </button>
          ) : (
            <button
              onClick={() => onBackup(app)}
              disabled={backingUp}
              className="apple-press inline-flex items-center justify-center gap-1.5 rounded-[12px] px-3 py-2.5 text-xs font-semibold text-white disabled:opacity-50"
              style={{ background: "var(--ink-primary)", color: "var(--bg-surface)" }}
            >
              {backingUp ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}
              {backingUp ? "打包上传中..." : app.backupAsset ? "更新私有兜底包" : "备份私有兜底包"}
            </button>
          )}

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
          {app.sourceStatus !== "identified" && (
            <button
              onClick={() => onBackup(app)}
              disabled={backingUp}
              className="apple-press inline-flex flex-1 items-center justify-center gap-1.5 rounded-[12px] px-3 py-2 text-xs font-medium"
              style={{ background: "var(--bg-surface-alt)", color: "var(--ink-primary)" }}
            >
              {backingUp ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}
              备份私有兜底包
            </button>
          )}
          <button
            onClick={() => {
              onClose();
              onUninstall(app);
            }}
            className="apple-press inline-flex flex-1 items-center justify-center gap-1.5 rounded-[12px] px-3 py-2 text-xs font-semibold"
            style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
          >
            <Trash2 className="h-3.5 w-3.5" />
            深度卸载与残留清理
          </button>
        </div>
      </div>
    </div>
  );
}
