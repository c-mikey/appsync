import React, { useEffect, useState } from "react";
import {
  ArrowUpCircle,
  ChevronDown,
  ChevronUp,
  KeyRound,
  Laptop,
  ShieldCheck,
  Sparkles,
  X,
} from "lucide-react";
import appIconImg from "../assets/appicon.png";

interface Props {
  appCount: number;
  onClose: () => void;
  onStartPair: () => void;
  onOpenSettings: () => void;
}

export function WelcomeGuideSheet({
  appCount,
  onClose,
  onStartPair,
  onOpenSettings,
}: Props) {
  const [showFaq, setShowFaq] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <div
      onClick={onClose}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/35 p-4 backdrop-blur-md"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook flex max-h-[88vh] w-full max-w-[540px] flex-col overflow-hidden rounded-[24px]"
        style={{ boxShadow: "var(--shadow-float)" }}
      >
        {/* Top Close */}
        <div className="flex justify-end px-5 pt-4">
          <button
            onClick={onClose}
            className="apple-press flex h-7 w-7 items-center justify-center rounded-full"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            aria-label="关闭指引"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Scrollable Content */}
        <div className="flex-1 overflow-auto px-7 pb-6">
          {/* Hero Explanation */}
          <div className="flex flex-col items-center text-center">
            <img
              src={appIconImg}
              alt="AppSync"
              className="h-14 w-14 rounded-[14px] select-none"
              style={{ filter: "drop-shadow(0 8px 18px rgba(16, 19, 27, 0.24))" }}
              draggable={false}
            />
            <h2
              className="mt-3.5 text-[20px] font-bold tracking-tight"
              style={{ color: "var(--ink-primary)" }}
            >
              欢迎使用 AppSync
            </h2>
            <p
              className="mt-1.5 max-w-[420px] text-[12.5px] leading-relaxed"
              style={{ color: "var(--ink-secondary)" }}
            >
              从另一台电脑的清单中选装软件，在本机管理更新与卸载。
            </p>
          </div>

          {/* 3-Step Plain Chinese Guide */}
          <div className="mt-5 space-y-2.5">
            <div
              className="flex items-start gap-3.5 rounded-[16px] p-3.5"
              style={{ background: "var(--bg-surface-alt)" }}
            >
              <div
                className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px]"
                style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
              >
                <Laptop className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-[13px] font-semibold" style={{ color: "var(--ink-primary)" }}>
                  1. 配对电脑，查看差异清单
                </div>
                <p className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  两台电脑打开 AppSync，使用配对码交换清单。差异清单只列出对方已分享、本机还没有的软件。
                </p>
              </div>
            </div>

            <div
              className="flex items-start gap-3.5 rounded-[16px] p-3.5"
              style={{ background: "var(--bg-surface-alt)" }}
            >
              <div
                className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px]"
                style={{ background: "var(--ok-soft)", color: "var(--ok)" }}
              >
                <ArrowUpCircle className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-[13px] font-semibold" style={{ color: "var(--ink-primary)" }}>
                  2. 选装软件，确认安装方式
                </div>
                <p className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  点击「安装」可先核对来源、版本和安装方式。便携版会直接解压到确认的目录，标有「下载页」的项目需自行安装。
                </p>
              </div>
            </div>

            <div
              className="flex items-start gap-3.5 rounded-[16px] p-3.5"
              style={{ background: "var(--bg-surface-alt)" }}
            >
              <div
                className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px]"
                style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
              >
                <ShieldCheck className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <div className="text-[13px] font-semibold" style={{ color: "var(--ink-primary)" }}>
                  3. 在本机软件中更新或卸载
                </div>
                <p className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  本机已识别 {appCount} 款软件。点击软件查看来源和更新信息。卸载后可逐项确认是否清理残留文件。
                </p>
              </div>
            </div>
          </div>

          {/* Expandable Plain FAQ */}
          <div className="mt-3.5">
            <button
              onClick={() => setShowFaq((v) => !v)}
              className="flex w-full items-center justify-between rounded-[12px] px-3 py-2 text-[11.5px] font-medium transition hover:bg-black/[0.03]"
              style={{ color: "var(--ink-secondary)" }}
            >
              <span>新手常见疑问（示例电脑是什么？数据安不安全？）</span>
              {showFaq ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
            </button>
            {showFaq && (
              <div
                className="mt-1 space-y-2 rounded-[14px] p-3.5 text-[11.5px] leading-relaxed"
                style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
              >
                <div>
                  <strong style={{ color: "var(--ink-primary)" }}>· 顶部「示例：公司电脑（演示用）」是什么？</strong>
                  <div>示例清单仅供预览，无法安装。配对自己的电脑后，可在顶部切换设备。</div>
                </div>
                <div>
                  <strong style={{ color: "var(--ink-primary)" }}>· 本机软件清单和密钥会被上传到作者服务器吗？</strong>
                  <div>配对会分享设备名、软件名、版本、来源和图标。可在「本机软件」预览共享清单。公网配对使用 ntfy.sh 中继加密快照。请只向可信设备分享配对码。</div>
                </div>
                <div>
                  <strong style={{ color: "var(--ink-primary)" }}>· 以后在哪里重新打开这份指引？</strong>
                  <div>随时点击窗口右上角的「?」问号按钮即可再次查看。</div>
                </div>
              </div>
            )}
          </div>
        </div>

        {/* Direct Action Footer */}
        <div
          className="flex flex-wrap items-center justify-between gap-2 border-t px-6 py-4"
          style={{ borderColor: "var(--border-hairline)", background: "var(--bg-surface-alt)" }}
        >
          <button
            onClick={() => {
              onClose();
              onOpenSettings();
            }}
            className="apple-press inline-flex items-center gap-1.5 rounded-full px-3.5 py-2 text-xs font-medium"
            style={{ color: "var(--ink-secondary)" }}
          >
            <Sparkles className="h-3.5 w-3.5" />
            偏好设置
          </button>

          <div className="flex items-center gap-2">
            <button
              onClick={onClose}
              className="apple-press rounded-full border px-4 py-2 text-xs font-semibold"
              style={{
                borderColor: "var(--border-strong)",
                background: "var(--bg-surface)",
                color: "var(--ink-primary)",
              }}
            >
              先看本机软件
            </button>
            <button
              onClick={() => {
                onClose();
                onStartPair();
              }}
              className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-2 text-xs font-semibold text-white"
              style={{ background: "var(--accent)" }}
            >
              <KeyRound className="h-3.5 w-3.5" />
              配对另一台电脑
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
