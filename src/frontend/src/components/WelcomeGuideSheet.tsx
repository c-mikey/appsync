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
  aiReady: boolean;
  onClose: () => void;
  onStartPair: () => void;
  onOpenSettings: () => void;
}

export function WelcomeGuideSheet({
  appCount,
  aiReady,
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
              一款零服务器、开源的 Windows 跨电脑软件同步工具。帮你把常用软件安全同步到另一台电脑，随时查更新、记来源、彻底卸载不留残渣。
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
                  1. 30 秒连上另一台电脑，缺啥补啥
                </div>
                <p className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  在两台电脑都打开 AppSync，点底部「配对码」即可互连（同 Wi-Fi 自动局域网直传绿色软件，跨网用加密配对码，无需注册账号）。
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
                  2. 查新版、锁自定义版、深度卸载
                </div>
                <p className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  已自动整理出本机 <strong style={{ color: "var(--ink-primary)" }}>{appCount}</strong> 款常用软件。点击任意软件可一键查源、锁定自定义版防官版覆盖，或执行两步式深度卸载（文件进回收站、注册表自动备份，可反悔）。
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
                  3. 不配 AI、不建仓库也能直接用
                </div>
                <p className="mt-0.5 text-[11.5px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  配对码同步、局域网直传、升级与深度卸载全部开箱即用。
                  {aiReady ? (
                    <span style={{ color: "var(--ok)" }}>（已检测到你本机 AI 引擎就绪，可随时补齐未知软件官网）</span>
                  ) : (
                    <>
                      如需自动查找冷门软件官网，后续在「设置」里接上自己的 AI 即可。
                    </>
                  )}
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
                  <div>首次打开内置的一份体验清单，方便你先看看双机对比效果；配对真实电脑后即可切到自己的设备。</div>
                </div>
                <div>
                  <strong style={{ color: "var(--ink-primary)" }}>· 我的软件清单和密钥会被上传到作者服务器吗？</strong>
                  <div>绝对不会。本项目零中心服务器，API Key / Token 仅用 Windows 本地加密保存在本机，配对码跨网同步全程端到端加密。</div>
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
              先看我的软件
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
