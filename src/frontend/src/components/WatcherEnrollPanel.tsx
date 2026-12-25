import React, { useEffect, useState } from "react";
import {
  Activity,
  CheckCircle2,
  Download,
  FilePlus2,
  FolderPlus,
  Link2,
  Loader2,
  MousePointerClick,
  PackagePlus,
  Power,
  RefreshCw,
  ShieldCheck,
  X,
} from "lucide-react";
import { api } from "../api";
import type { CapturedEvent, InspectExeResult, WatcherStatus } from "../types";

interface Props {
  pendingEnrollPath?: string;
  onClearPendingEnroll: () => void;
  onEnrolled: (msg: string) => void;
  onNotify: (type: "ok" | "err", text: string) => void;
}

export function WatcherEnrollPanel({
  pendingEnrollPath,
  onClearPendingEnroll,
  onEnrolled,
  onNotify,
}: Props) {
  const [status, setStatus] = useState<WatcherStatus | null>(null);
  const [ctxMenuOn, setCtxMenuOn] = useState(false);
  const [busyCtx, setBusyCtx] = useState(false);
  const [picking, setPicking] = useState(false);
  const [inspecting, setInspecting] = useState<InspectExeResult | null>(null);
  const [customName, setCustomName] = useState("");
  const [enrolling, setEnrolling] = useState(false);

  async function refreshStatus() {
    try {
      const [st, cm] = await Promise.all([api.getWatcherStatus(), api.isContextMenuInstalled()]);
      setStatus(st);
      setCtxMenuOn(cm);
    } catch {
      // ignore
    }
  }

  useEffect(() => {
    void refreshStatus();
    const timer = setInterval(() => void refreshStatus(), 5000);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    if (!pendingEnrollPath) return;
    (async () => {
      try {
        const res = await api.inspectExePath(pendingEnrollPath);
        setInspecting(res);
        setCustomName(res.suggestedName);
      } catch (e: unknown) {
        onNotify("err", `读取右键收录文件失败: ${String(e)}`);
      } finally {
        onClearPendingEnroll();
      }
    })();
  }, [pendingEnrollPath]);

  async function handleToggleWatcher() {
    if (!status) return;
    try {
      const next = await api.toggleWatcher(!status.running);
      setStatus(next);
      onNotify("ok", next.running ? "已开启后台来源自动记账" : "已暂停后台记账");
    } catch (e: unknown) {
      onNotify("err", String(e));
    }
  }

  async function handleToggleContextMenu() {
    setBusyCtx(true);
    try {
      const installed = await api.toggleContextMenu(!ctxMenuOn);
      setCtxMenuOn(installed);
      onNotify(
        "ok",
        installed
          ? "已开启右键菜单：右键任意绿色 .exe 即可一键收录"
          : "已移除资源管理器右键菜单"
      );
    } catch (e: unknown) {
      onNotify("err", String(e));
    } finally {
      setBusyCtx(false);
    }
  }

  async function handlePickExe() {
    setPicking(true);
    try {
      const res = await api.pickExeForEnroll();
      if (res) {
        setInspecting(res);
        setCustomName(res.suggestedName);
      }
    } catch (e: unknown) {
      onNotify("err", String(e));
    } finally {
      setPicking(false);
    }
  }

  async function handleConfirmEnroll(e: React.FormEvent) {
    e.preventDefault();
    if (!inspecting) return;
    setEnrolling(true);
    try {
      await api.confirmManualEnroll(inspecting.rawExePath, customName, "");
      const name = customName || inspecting.suggestedName;
      setInspecting(null);
      setCustomName("");
      await refreshStatus();
      onEnrolled(`已将「${name}」收录到我的软件清单`);
    } catch (err: unknown) {
      onNotify("err", String(err));
    } finally {
      setEnrolling(false);
    }
  }

  async function handleDismiss(id: string) {
    try {
      setStatus(await api.dismissWatcherEvent(id));
    } catch {
      // ignore
    }
  }

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-3 gap-3">
        <div className="apple-surface flex items-center justify-between rounded-[16px] p-4">
          <div className="flex items-center gap-3">
            <div
              className="flex h-9 w-9 items-center justify-center rounded-[10px]"
              style={{
                background: status?.running ? "var(--ok-soft)" : "var(--bg-surface-alt)",
                color: status?.running ? "var(--ok)" : "var(--ink-muted)",
              }}
            >
              <Activity className="h-4 w-4" />
            </div>
            <div>
              <div className="text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                后台来源记账
              </div>
              <div className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                {status?.running ? (status.enableCloudLinkClip ? "下载记录与网盘记忆已开启" : "记录下载 · 网盘记忆已关闭") : "已暂停"}
              </div>
            </div>
          </div>
          <button
            onClick={handleToggleWatcher}
            className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold"
            style={{
              background: status?.running ? "var(--bg-surface-alt)" : "var(--ok-soft)",
              color: status?.running ? "var(--ink-secondary)" : "var(--ok)",
            }}
          >
            {status?.running ? "暂停" : "开启"}
          </button>
        </div>

        <div className="apple-surface flex items-center justify-between rounded-[16px] p-4">
          <div className="flex items-center gap-3">
            <div
              className="flex h-9 w-9 items-center justify-center rounded-[10px]"
              style={{
                background: ctxMenuOn ? "var(--accent-soft)" : "var(--bg-surface-alt)",
                color: ctxMenuOn ? "var(--accent)" : "var(--ink-muted)",
              }}
            >
              <MousePointerClick className="h-4 w-4" />
            </div>
            <div>
              <div className="text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                右键菜单收录
              </div>
              <div className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                {ctxMenuOn ? "右键 .exe 一键收录" : "免管理员权限开启"}
              </div>
            </div>
          </div>
          <button
            onClick={handleToggleContextMenu}
            disabled={busyCtx}
            className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold"
            style={{
              background: ctxMenuOn ? "var(--bg-surface-alt)" : "var(--accent-soft)",
              color: ctxMenuOn ? "var(--ink-secondary)" : "var(--accent)",
            }}
          >
            {ctxMenuOn ? "关闭" : "开启"}
          </button>
        </div>

        <button
          onClick={handlePickExe}
          disabled={picking}
          className="apple-surface apple-press flex items-center justify-between rounded-[16px] p-4 text-left"
        >
          <div className="flex items-center gap-3">
            <div
              className="flex h-9 w-9 items-center justify-center rounded-[10px]"
              style={{ background: "var(--accent)", color: "#fff" }}
            >
              {picking ? <Loader2 className="h-4 w-4 animate-spin" /> : <FilePlus2 className="h-4 w-4" />}
            </div>
            <div>
              <div className="text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                手动收录绿色软件
              </div>
              <div className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                选中 .exe 自动认领身世
              </div>
            </div>
          </div>
        </button>
      </div>

      {/* Apple Inset Grouped Timeline */}
      <div>
        <div className="mb-2 flex items-center justify-between px-1">
          <span className="text-[11px] font-semibold" style={{ color: "var(--ink-muted)" }}>
            最近自动记录的下载、网盘提取码与新装事件（{status?.totalCaptured ?? 0}）
          </span>
          <button
            onClick={() => void refreshStatus()}
            className="inline-flex items-center gap-1 text-[11px] font-medium"
            style={{ color: "var(--accent)" }}
          >
            <RefreshCw className="h-3 w-3" /> 刷新
          </button>
        </div>

        <div className="apple-surface overflow-hidden rounded-[16px]">
          {(status?.recentEvents || []).map((ev, idx) => (
            <EventRow key={ev.id} ev={ev} isLast={idx === (status?.recentEvents.length ?? 0) - 1} onDismiss={handleDismiss} />
          ))}
          {(!status || status.recentEvents.length === 0) && (
            <div className="px-6 py-14 text-center">
              <div className="text-sm font-medium" style={{ color: "var(--ink-primary)" }}>
                正在静默守候新下载与新装软件
              </div>
              <p className="mx-auto mt-1 max-w-md text-xs" style={{ color: "var(--ink-muted)" }}>
                开启记账后可在这里查看捕获的下载记录。网盘链接记忆需在设置中单独开启。
              </p>
            </div>
          )}
        </div>
      </div>

      {inspecting && (
        <div
          onClick={() => setInspecting(null)}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-4 backdrop-blur-[4px]"
        >
          <form
            onClick={(e) => e.stopPropagation()}
            onSubmit={handleConfirmEnroll}
            className="apple-glass animate-quicklook w-full max-w-md rounded-[22px] p-5"
          >
            <div className="mb-3 flex items-center justify-between">
              <div className="flex items-center gap-2 text-sm font-semibold" style={{ color: "var(--ink-primary)" }}>
                <PackagePlus className="h-4 w-4" style={{ color: "var(--accent)" }} />
                收录到我的软件清单
              </div>
              <button
                type="button"
                onClick={() => setInspecting(null)}
                className="rounded-full p-1"
                style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="space-y-3 text-xs">
              <div>
                <label className="mb-1 block text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  软件名称
                </label>
                <input
                  value={customName}
                  onChange={(e) => setCustomName(e.target.value)}
                  className="w-full rounded-[11px] border px-3 py-2 text-sm outline-none"
                  style={{
                    background: "var(--bg-surface)",
                    borderColor: "var(--border-hairline)",
                    color: "var(--ink-primary)",
                  }}
                />
              </div>
              <div className="space-y-1.5 rounded-[13px] p-3" style={{ background: "var(--bg-surface-alt)" }}>
                <div className="truncate font-mono text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  {inspecting.displayPath}
                </div>
                <div style={{ color: "var(--ink-primary)" }}>
                  {inspecting.source.githubRepo
                    ? `GitHub · ${inspecting.source.githubRepo}`
                    : inspecting.source.downloadPageUrl ||
                      inspecting.source.homepageUrl ||
                      "收录后可交由 AI 后台认领来源（无需手贴网址）"}
                </div>
              </div>
            </div>
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setInspecting(null)}
                className="apple-press rounded-full px-4 py-1.5 text-xs font-medium"
                style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
              >
                取消
              </button>
              <button
                type="submit"
                disabled={enrolling}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                style={{ background: "var(--accent)" }}
              >
                {enrolling ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ShieldCheck className="h-3.5 w-3.5" />}
                确认收录
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}

function EventRow({
  ev,
  isLast,
  onDismiss,
}: {
  ev: CapturedEvent;
  isLast: boolean;
  onDismiss: (id: string) => void;
}) {
  const meta: Record<CapturedEvent["kind"], [string, string, React.ReactNode]> = {
    download_detected: ["var(--accent)", "新下载", <Download key="d" className="h-3.5 w-3.5" />],
    portable_extracted: ["var(--ok)", "新解压绿色版", <FolderPlus key="p" className="h-3.5 w-3.5" />],
    registry_installed: ["var(--accent)", "新装软件", <CheckCircle2 key="r" className="h-3.5 w-3.5" />],
    manual_enrolled: ["var(--ink-primary)", "手动收录", <PackagePlus key="m" className="h-3.5 w-3.5" />],
    cloud_link_captured: ["var(--warn)", "网盘分享", <Link2 key="c" className="h-3.5 w-3.5" />],
  };
  const [color, label, icon] = meta[ev.kind] || meta.download_detected;

  return (
    <div
      className="flex items-center justify-between gap-3 px-4 py-3 text-xs"
      style={{ borderBottom: isLast ? "none" : "1px solid var(--border-hairline)" }}
    >
      <div className="flex min-w-0 items-center gap-3">
        <div
          className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[9px]"
          style={{ background: "var(--bg-surface-alt)", color }}
        >
          {icon}
        </div>
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="font-semibold" style={{ color: "var(--ink-primary)" }}>
              {ev.appName}
            </span>
            <span className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
              {label} · {ev.timestamp.slice(11, 19)}
            </span>
            {ev.shareCode && (
              <span
                className="rounded-full px-2 py-0.5 font-mono text-[10.5px] font-semibold"
                style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
              >
                提取码 {ev.shareCode}
              </span>
            )}
          </div>
          <div className="mt-0.5 truncate font-mono text-[11px]" style={{ color: "var(--ink-secondary)" }}>
            {ev.sourceUrl || ev.displayPath || ev.fileName || "已记录本地事件"}
          </div>
        </div>
      </div>
      <button
        title="删除本地记录" aria-label="删除本地记录"
        onClick={() => onDismiss(ev.id)}
        className="rounded-full p-1 transition hover:opacity-80"
        style={{ color: "var(--ink-muted)" }}
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}
