import React from "react";
import { Browser } from "@wailsio/runtime";
import {
  CheckCircle2,
  Download,
  ExternalLink,
  Loader2,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  X,
} from "lucide-react";
import appIconImg from "../assets/appicon.png";
import type { SelfUpdateInfo, SelfUpdateState } from "../types";

interface Props {
  appVersion: string;
  info: SelfUpdateInfo | null;
  state: SelfUpdateState | null;
  checking: boolean;
  onCheckAgain: () => void;
  onStartUpdate: () => void;
  onClose: () => void;
}

export function SelfUpdateModal({
  appVersion,
  info,
  state,
  checking,
  onCheckAgain,
  onStartUpdate,
  onClose,
}: Props) {
  const stage = state?.stage || "idle";
  const busy =
    stage === "downloading" ||
    stage === "verifying" ||
    stage === "applying" ||
    stage === "restarting";
  const allowClose = stage !== "downloading" && stage !== "verifying" && stage !== "applying";
  const hasUpdate = Boolean(info?.hasUpdate);
  const sizeMB =
    info?.assetSize && info.assetSize > 0
      ? `${(info.assetSize / (1024 * 1024)).toFixed(1)} MB`
      : "";

  return (
    <div
      onClick={() => {
        if (!busy) onClose();
      }}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-5 backdrop-blur-[4px]"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook flex max-h-[82vh] w-full max-w-[460px] flex-col overflow-hidden rounded-[22px]"
      >
        {/* Header */}
        <div
          className="flex items-center justify-between border-b px-5 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div className="flex items-center gap-3">
            <img
              src={appIconImg}
              alt="AppSync"
              className="h-10 w-10 rounded-[10px] shadow-sm"
            />
            <div>
              <h2
                className="text-[15px] font-semibold tracking-tight"
                style={{ color: "var(--ink-primary)" }}
              >
                AppSync 客户端更新
              </h2>
              <p className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                {hasUpdate && info
                  ? `v${info.currentVersion} → v${info.latestVersion}${sizeMB ? ` · ${sizeMB}` : ""}`
                  : `当前版本 v${info?.currentVersion || appVersion}`}
              </p>
            </div>
          </div>
          {allowClose && (
            <button
              onClick={onClose}
              className="apple-press rounded-full p-1.5"
              style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            >
              <X className="h-4 w-4" />
            </button>
          )}
        </div>

        {/* Body */}
        <div className="space-y-4 overflow-auto p-5 text-xs">
          {stage === "error" && state?.error && (
            <div
              className="flex items-start gap-2 rounded-[13px] p-3"
              style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
            >
              <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0" />
              <div className="min-w-0 flex-1 leading-relaxed">{state.error}</div>
            </div>
          )}

          {busy ? (
            <div
              className="space-y-2.5 rounded-[14px] p-4"
              style={{ background: "var(--bg-surface-alt)" }}
            >
              <div className="flex items-center justify-between font-semibold">
                <span className="inline-flex items-center gap-2" style={{ color: "var(--ink-primary)" }}>
                  <Loader2 className="h-4 w-4 animate-spin" style={{ color: "var(--accent)" }} />
                  {state?.message || "正在准备更新..."}
                </span>
                <span className="font-mono text-[11px]" style={{ color: "var(--accent)" }}>
                  {state?.progress ?? 0}%
                </span>
              </div>
              <div
                className="h-2 w-full overflow-hidden rounded-full"
                style={{ background: "var(--bg-surface)" }}
              >
                <div
                  className="h-full rounded-full transition-all duration-200"
                  style={{
                    background: "var(--accent)",
                    width: `${Math.max(4, state?.progress ?? 0)}%`,
                  }}
                />
              </div>
              <p className="text-[11px]" style={{ color: "var(--ink-muted)" }}>
                校验通过后会自动原地替换 appsync.exe 并重新打开，无需手动覆盖。
              </p>
            </div>
          ) : hasUpdate && info ? (
            <>
              <div
                className="flex items-center gap-2 rounded-[12px] px-3.5 py-2.5 text-[11.5px] font-medium"
                style={{ background: "var(--ok-soft)", color: "var(--ok)" }}
              >
                <ShieldCheck className="h-4 w-4 shrink-0" />
                <span>
                  官方 GitHub Release 直链下载 · 自动校验 PE 文件头
                  {info.expectedSha256 ? "与 SHA-256 哈希" : ""}
                </span>
              </div>

              {info.releaseNotes && (
                <div>
                  <div
                    className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide"
                    style={{ color: "var(--ink-muted)" }}
                  >
                    更新内容 · {info.releaseTitle || `v${info.latestVersion}`}
                  </div>
                  <div
                    className="max-h-48 overflow-auto whitespace-pre-wrap rounded-[13px] border p-3.5 text-[11.5px] leading-relaxed"
                    style={{
                      background: "var(--bg-surface)",
                      borderColor: "var(--border-hairline)",
                      color: "var(--ink-secondary)",
                    }}
                  >
                    {info.releaseNotes}
                  </div>
                </div>
              )}
            </>
          ) : stage === "error" ? (
            <div
              className="rounded-[13px] border p-3.5 text-[11.5px] leading-relaxed"
              style={{
                background: "var(--bg-surface)",
                borderColor: "var(--border-hairline)",
                color: "var(--ink-secondary)",
              }}
            >
              如果当前网络暂时无法直连 GitHub，可以开启代理后点击「重新检查」，或直接点左下角「GitHub 发布页」用浏览器下载最新安装包。
            </div>
          ) : (
            <div
              className="flex items-center gap-3 rounded-[14px] p-4"
              style={{ background: "var(--bg-surface-alt)" }}
            >
              <CheckCircle2 className="h-5 w-5 shrink-0" style={{ color: "var(--ok)" }} />
              <div>
                <div className="font-semibold" style={{ color: "var(--ink-primary)" }}>
                  当前已是最新版（v{info?.currentVersion || appVersion}）
                </div>
                <p className="mt-0.5 text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  {info?.note || "仅在启动时静默检查一次（后台每 24 小时复查一次），绝不打扰日常使用。"}
                </p>
              </div>
            </div>
          )}
        </div>

        {/* Footer */}
        <div
          className="flex items-center justify-between border-t px-5 py-3.5"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <button
            type="button"
            onClick={() =>
              void Browser.OpenURL(info?.releaseUrl || "https://github.com/c-mikey/appsync/releases").catch(() => {})
            }
            className="apple-press inline-flex items-center gap-1 text-[11.5px] font-medium"
            style={{ color: "var(--ink-secondary)" }}
          >
            <ExternalLink className="h-3.5 w-3.5" />
            GitHub 发布页
          </button>

          <div className="flex items-center gap-2">
            {!busy && (
              <button
                type="button"
                onClick={onCheckAgain}
                disabled={checking}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium disabled:opacity-50"
                style={{ background: "var(--bg-surface-alt)", color: "var(--ink-primary)" }}
              >
                <RefreshCw className={`h-3.5 w-3.5 ${checking ? "animate-spin" : ""}`} />
                {checking ? "检查中..." : "重新检查"}
              </button>
            )}

            {hasUpdate && !busy && (
              <button
                type="button"
                onClick={onStartUpdate}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                style={{ background: "var(--accent)" }}
              >
                <Download className="h-3.5 w-3.5" />
                立即更新并重启
              </button>
            )}

            {!hasUpdate && !busy && (
              <button
                type="button"
                onClick={onClose}
                className="apple-press rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                style={{ background: "var(--ink-primary)", color: "var(--bg-surface)" }}
              >
                完成
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
