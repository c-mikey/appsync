import { api } from "../api";
import { useEffect, useRef, useState } from "react";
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
import { batchSummary, working } from "../workflow";
import type { InstallBatchState, InstallTask } from "../types";

interface Props {
  initialState: InstallBatchState;
  onView: (task: InstallTask, signal: AbortSignal) => Promise<void>;
  onCancel: () => Promise<void>;
  onClose: () => void;
}

export function InstallProgressModal({ initialState, onCancel, onClose, onView }: Props) {
  const state = initialState;
  const [cancelling, setCancelling] = useState(false);
  const [viewingId, setViewingId] = useState<string | null>(null);
  const viewRequest = useRef<AbortController | null>(null);
  useEffect(() => () => viewRequest.current?.abort(), []);

  function close() {
    viewRequest.current?.abort();
    onClose();
  }

  async function view(task: InstallTask) {
    if (viewRequest.current) return;
    const request = new AbortController();
    viewRequest.current = request;
    setViewingId(task.appId);
    try {
      await onView(task, request.signal);
    } catch (e) {
      if (!request.signal.aborted) throw e;
    } finally {
      viewRequest.current = null;
      if (!request.signal.aborted) setViewingId(null);
    }
  }

  async function handleStopClick() {
    setCancelling(true);
    try { await onCancel(); } finally { setCancelling(false); }
  }
  const needsReview = state.failed === 0 && state.succeeded !== state.total;
  const heading = state.running
    ? "正在处理" + (state.total === 1 ? " · " + state.tasks[0].displayName : "")
    : state.total === state.succeeded ? "安装结果已验证" : "请查看处理结果";

  return (
    <div
      onClick={close}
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
                  : needsReview
                  ? "var(--warn-soft)"
                  : state.failed > 0
                  ? "var(--danger-soft)"
                  : "var(--ok-soft)",
                color: state.running
                  ? "var(--accent)"
                  : needsReview
                  ? "var(--warn)"
                  : state.failed > 0
                  ? "var(--danger)"
                  : "var(--ok)",
              }}
            >
              {state.running ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : needsReview ? (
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
                {state.completed} / {state.total} · {batchSummary(state)}
              </p>
            </div>
          </div>
          <button
            onClick={close}
            className="apple-press flex h-7 w-7 items-center justify-center rounded-full"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            title={state.running ? "隐藏到后台继续执行" : "关闭"}
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="flex-1 space-y-2.5 overflow-auto p-6">
          {state.tasks.map((t) => (
            <TaskRow key={t.appId} task={t} viewingId={viewingId} onView={view} />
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
              ? "停止会取消待处理项，已启动的系统安装程序可能继续运行。"
              : state.succeeded === state.total ? "已验证的软件可在「本机软件」查看。"
              : state.tasks.some(task => task.status === "unverified") ? "待复核的项目，请按对应提示操作后刷新本机软件列表。"
              : state.tasks.some(task => task.status === "opened_browser") ? "需手动安装的项目，请在安装后刷新本机软件列表。" : ""}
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
                停止任务
              </button>
            )}
            <button
              onClick={close}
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
              {state.running ? "隐藏到后台继续" : "关闭"}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

function TaskRow({ task, viewingId, onView }: {
  task: InstallTask;
  viewingId: string | null;
  onView: (task: InstallTask) => Promise<void>;
}) {
  const [error, setError] = useState("");
  const isDone = task.status === "done";
  const isBrowser = task.status === "opened_browser";
  const isCancelled = task.status === "cancelled";
  const isFailed = task.status === "failed";
  const isWorking = working(task);
  const unverified = task.status === "unverified";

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
          {unverified && <ShieldAlert size={16} style={{ color: "var(--warn)" }} />}
          {isWorking && (
            <Loader2 className="h-4 w-4 animate-spin" style={{ color: "var(--accent)" }} />
          )}
          <span>{task.displayName}</span>
          {task.channel && (
            <span
              className="rounded-full px-2 py-0.5 font-mono text-[10px] font-medium"
              style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            >
              {task.channel === "winget"
                ? "WinGet"
                : task.channel === "winget_manifest" ? "厂商安装包"
                : task.channel === "github_release"
                ? "GitHub Releases"
                : task.channel === "lan_peer"
                ? "局域网直传"
                : task.channel === "private_vault"
                ? "私有备份"
                : task.channel === "homebrew" ? "Homebrew" : "来源页面"}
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
              : isCancelled || unverified || isBrowser
              ? "var(--warn)"
              : isDone
              ? "var(--ok)"
              : "var(--accent)",
          }}
        />
      </div>

      <div className="mt-1.5 text-[11px]" style={{ color: "var(--ink-secondary)" }}>
        {isBrowser ? "需手动安装 · " : unverified ? "待复核 · " : ""}
        {task.message || (isWorking ? "正在准备…" : "")}
        {task.expectedVersion && <div>目标版本 {task.expectedVersion}</div>}
        {task.targetPath && <div className="break-all">目标位置 {task.targetPath}</div>}
      </div>
      {isDone && <div className="mt-2 space-y-1">
        {task.targetPath?.toLowerCase().endsWith(".exe") && <p>已解压到上方位置，无需运行安装向导。</p>}
        <div className="flex gap-4 font-semibold" style={{color:"var(--accent)"}}>
          {task.verifiedAppId && <button disabled={viewingId !== null} className="disabled:opacity-50"
            onClick={() => {
              setError("");
              void onView(task).catch(e => setError(String(e)));
            }}>{viewingId === task.appId ? "正在定位…" : "在本机软件中查看"}</button>}
          {task.targetPath && <button onClick={() => void api.revealInstalledApp(task.appId).catch(e => setError(String(e)))}>打开文件位置</button>}
        </div>
        {error && <p role="alert">{error}</p>}
      </div>}
      {task.sha256 && (
        <details className="mt-2 break-all font-mono text-[10px]" style={{ color: "var(--ink-muted)" }}>
          <summary className="cursor-pointer">查看文件校验信息</summary>
          SHA-256 {task.sha256}
          {task.signer ? ` | 证书主体 ${task.signer}` : ""}
        </details>
      )}
    </div>
  );
}
