import React, { useEffect, useState } from "react";
import {
  Ban,
  CheckCircle2,
  ExternalLink,
  Loader2,
  ShieldAlert,
  ShieldCheck,
  Square,
  X,
} from "lucide-react";
import { api } from "../api";
import type { InstallBatchState, InstallTask } from "../types";

interface Props {
  initialState: InstallBatchState;
  onCancel: () => Promise<void>;
  onClose: (refreshed: boolean) => void;
}

export function InstallProgressModal({ initialState, onCancel, onClose }: Props) {
  const [state, setState] = useState<InstallBatchState>(initialState);
  const [cancelling, setCancelling] = useState(false);

  useEffect(() => {
    setState(initialState);
  }, [initialState]);

  useEffect(() => {
    if (!state.running) return;
    const timer = setInterval(async () => {
      try {
        const next = await api.getInstallBatchState();
        setState(next);
        if (!next.running) {
          clearInterval(timer);
        }
      } catch {
        // ignore transient poll error
      }
    }, 600);
    return () => clearInterval(timer);
  }, [state.running]);

  async function handleStopClick() {
    setCancelling(true);
    try {
      await onCancel();
      const next = await api.getInstallBatchState();
      setState(next);
    } finally {
      setCancelling(false);
    }
  }

  const singleTask = state.tasks.length === 1 ? state.tasks[0] : null;
  const hasCancelled = state.tasks.some((t) => t.status === "cancelled");
  const heading = state.running
    ? singleTask
      ? `正在处理 · ${singleTask.displayName}`
      : "正在安全下载与安装软件..."
    : hasCancelled && state.succeeded === 0
    ? "升级 / 安装已手动停止"
    : singleTask
    ? state.failed > 0
      ? `${singleTask.displayName} 安装/升级未完成`
      : `${singleTask.displayName} 处理完成`
    : "批量同步安装已结束";

  return (
    <div
      onClick={() => onClose(!state.running)}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/35 p-4 backdrop-blur-md"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook flex max-h-[85vh] w-full max-w-2xl flex-col overflow-hidden rounded-[22px]"
        style={{ boxShadow: "var(--shadow-float)" }}
      >
        <div
          className="flex items-center justify-between border-b px-6 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div className="flex items-center gap-3">
            <div
              className="flex h-9 w-9 items-center justify-center rounded-xl"
              style={{
                background: state.running
                  ? "var(--accent-soft)"
                  : hasCancelled && state.succeeded === 0
                  ? "var(--warn-soft)"
                  : state.failed > 0
                  ? "var(--danger-soft)"
                  : "var(--ok-soft)",
                color: state.running
                  ? "var(--accent)"
                  : hasCancelled && state.succeeded === 0
                  ? "var(--warn)"
                  : state.failed > 0
                  ? "var(--danger)"
                  : "var(--ok)",
              }}
            >
              {state.running ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : hasCancelled && state.succeeded === 0 ? (
                <Ban className="h-4 w-4" />
              ) : state.failed > 0 ? (
                <ShieldAlert className="h-4 w-4" />
              ) : (
                <ShieldCheck className="h-4 w-4" />
              )}
            </div>
            <div>
              <h3 className="text-[15px] font-semibold" style={{ color: "var(--ink-primary)" }}>
                {heading}
              </h3>
              <p className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                进度 {state.completed} / {state.total}（成功 {state.succeeded} · 失败 {state.failed}）
              </p>
            </div>
          </div>
          <button
            onClick={() => onClose(!state.running)}
            className="apple-press flex h-7 w-7 items-center justify-center rounded-full"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            title={state.running ? "隐藏到后台继续执行" : "关闭"}
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="flex-1 space-y-2.5 overflow-auto p-6">
          {state.tasks.map((t) => (
            <TaskRow key={t.appId} task={t} />
          ))}
        </div>

        <div
          className="flex items-center justify-between gap-3 border-t px-6 py-4"
          style={{
            borderColor: "var(--border-hairline)",
            background: "var(--bg-surface-alt)",
          }}
        >
          <span className="text-xs" style={{ color: "var(--ink-muted)" }}>
            {state.running
              ? "下载缓慢或不想继续？可随时点「停止升级」立即中断并清理临时文件"
              : "你可以直接关闭窗口，或重新点击软件发起升级"}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            {state.running && (
              <button
                onClick={handleStopClick}
                disabled={cancelling}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-semibold disabled:opacity-50"
                style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
              >
                {cancelling ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Square className="h-3 w-3 fill-current" />
                )}
                停止升级
              </button>
            )}
            <button
              onClick={() => onClose(!state.running)}
              className="apple-press rounded-full px-4 py-1.5 text-xs font-semibold"
              style={
                state.running
                  ? {
                      background: "var(--bg-surface)",
                      color: "var(--ink-primary)",
                      border: "1px solid var(--border-strong)",
                    }
                  : {
                      background: "var(--accent)",
                      color: "#ffffff",
                    }
              }
            >
              {state.running ? "隐藏到后台继续" : "完成并关闭"}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

function TaskRow({ task }: { task: InstallTask }) {
  const isDone = task.status === "done";
  const isBrowser = task.status === "opened_browser";
  const isCancelled = task.status === "cancelled";
  const isFailed = task.status === "failed";
  const isWorking = !isDone && !isBrowser && !isFailed && !isCancelled && task.status !== "queued";

  return (
    <div
      className="rounded-2xl border p-4 text-xs"
      style={{
        borderColor: "var(--border-hairline)",
        background: "var(--bg-surface)",
      }}
    >
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2 font-semibold" style={{ color: "var(--ink-primary)" }}>
          {isDone && <CheckCircle2 className="h-4 w-4" style={{ color: "var(--ok)" }} />}
          {isBrowser && <ExternalLink className="h-4 w-4" style={{ color: "var(--accent)" }} />}
          {isCancelled && <Ban className="h-4 w-4" style={{ color: "var(--warn)" }} />}
          {isFailed && <ShieldAlert className="h-4 w-4" style={{ color: "var(--danger)" }} />}
          {(isWorking || task.status === "queued") && (
            <Loader2 className="h-4 w-4 animate-spin" style={{ color: "var(--accent)" }} />
          )}
          <span>{task.displayName}</span>
          {task.channel && (
            <span
              className="rounded-full px-2 py-0.5 font-mono text-[10px] font-medium"
              style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            >
              {task.channel === "winget"
                ? "Winget官方"
                : task.channel === "github_release"
                ? "GitHub Releases"
                : task.channel === "lan_peer"
                ? "局域网直传"
                : task.channel === "private_vault"
                ? "私有云兜底包"
                : "官网/记录页"}
            </span>
          )}
        </div>
        <span className="font-mono text-[11px]" style={{ color: "var(--ink-secondary)" }}>
          {task.progress}%
        </span>
      </div>

      <div
        className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full"
        style={{ background: "var(--bg-surface-alt)" }}
      >
        <div
          className="h-full rounded-full transition-all duration-300"
          style={{
            width: `${Math.max(4, task.progress)}%`,
            background: isFailed
              ? "var(--danger)"
              : isCancelled
              ? "var(--warn)"
              : isDone || isBrowser
              ? "var(--ok)"
              : "var(--accent)",
          }}
        />
      </div>

      <div className="mt-1.5 text-[11px]" style={{ color: "var(--ink-secondary)" }}>
        {task.message || "正在准备下载源..."}
      </div>
      {task.sha256 && (
        <div className="mt-1 truncate font-mono text-[10px]" style={{ color: "var(--ink-muted)" }}>
          SHA-256: {task.sha256}
          {task.signer ? ` | 签名: ${task.signer}` : ""}
        </div>
      )}
    </div>
  );
}
