import { Sheet } from "./Sheet";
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
import { batchSummary, readableVersion, settlingInstallBatch, taskOutcome, working } from "../workflow";
import type { InstallBatchState, InstallTask } from "../types";

interface Props {
  initialState: InstallBatchState;
  stopping: boolean;
  progressDelayed: boolean;
  onRetry?: () => void;
  onView: (task: InstallTask, signal: AbortSignal) => Promise<void>;
  onCancel: () => Promise<void>;
  onRefresh: (signal: AbortSignal) => Promise<void>;
  onClose: () => void;
}

export function InstallProgressModal({ initialState, stopping, progressDelayed, onRetry, onCancel, onClose, onView, onRefresh }: Props) {
  const state = initialState;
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

  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState("");
  const [refreshed, setRefreshed] = useState(false);
  const external = state.tasks.some(t => t.status === "opened_browser" || t.status === "opened_store");
  const manual = external || state.tasks.some(t => t.status === "unverified");
  async function refresh() {
    if (viewRequest.current) return;
    const request = new AbortController();
    viewRequest.current = request;
    setRefreshing(true);
    setRefreshed(false);
    setRefreshError("");
    try {
      await onRefresh(request.signal);
      if (!request.signal.aborted) setRefreshed(true);
    } catch (err) {
      if (!request.signal.aborted) setRefreshError(err instanceof Error ? err.message : String(err));
    } finally {
      viewRequest.current = null;
      if (!request.signal.aborted) setRefreshing(false);
    }
  }

  const settling = settlingInstallBatch(state);
  const outcome = taskOutcome(state);
  const tone = outcome === "verified" ? "ok" : outcome === "review" ? "warn" : outcome === "failed" ? "danger" : "accent";
  const OutcomeIcon = outcome === "verified" ? ShieldCheck : outcome === "detected" ? CheckCircle2 : outcome === "manual" ? ExternalLink :
    outcome === "cancelled" ? Ban : ShieldAlert;
  const heading = state.running
    ? progressDelayed ? "进度更新延迟，正在重新连接…" : settling ? "正在更新本机清单…" : stopping ? "正在停止安装任务…"
      : "正在处理" + (state.total === 1 ? " · " + state.tasks[0].displayName : "")
    : state.refreshError ? "任务结束，本机清单待刷新"
    : outcome === "verified" ? "已核对程序入口和版本"
    : outcome === "cancelled" ? state.succeeded ? "部分任务已取消" : "任务已取消"
    : outcome === "detected" ? "已在本机找到这款软件"
    : outcome === "manual" && refreshed ? "本机暂未识别到这款软件"
    : outcome === "manual" ? state.tasks.some(task => task.status === "opened_store") ? "请在 Microsoft Store 中获取" : "请在下载页完成安装"
    : outcome === "failed" ? state.succeeded ? "部分软件未能安装" : "未能完成安装" : "需要核对安装结果";

  return (
    <Sheet label={heading} width={672} onClose={close} dismissOutside>
      <div
        className="apple-glass animate-quicklook flex max-h-[85vh] w-full max-w-2xl flex-col overflow-hidden rounded-[22px]"
        style={{ boxShadow: "var(--shadow-float)" }}
      >
        <div
          className="flex shrink-0 items-center justify-between gap-3 border-b px-6 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div className="flex min-w-0 items-center gap-3">
            <div
              className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl"
              style={{
                background: outcome === "cancelled" ? "var(--bg-surface-alt)" : "var(--" + tone + "-soft)",
                color: outcome === "cancelled" ? "var(--ink-secondary)" : "var(--" + tone + ")",
              }}
            >
              {state.running ? <Loader2 className="h-4 w-4 animate-spin" /> : <OutcomeIcon size={17} />}
            </div>
            <div className="min-w-0">
              <h3 aria-live="polite" title={heading} className="truncate text-[15px] font-semibold" style={{ color: "var(--ink-primary)" }}>
                {heading}
              </h3>
              <p className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                {state.completed} / {state.total} · {batchSummary(state)}
              </p>
            </div>
          </div>
          <button
            onClick={close}
            className="apple-press flex h-7 w-7 shrink-0 items-center justify-center rounded-full"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            aria-label={state.running ? "隐藏进度，继续执行" : "关闭任务详情"}
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="min-h-0 flex-1 space-y-2.5 overflow-auto px-5 py-4">
          {(refreshError || state.refreshError) && <p role="alert" className="select-text text-xs leading-relaxed text-[var(--danger)]">未能核对本机结果。{refreshError || state.refreshError}</p>}
          {state.tasks.map((t) => (
            <TaskRow key={t.appId} task={t} refreshed={refreshed} viewingId={refreshing ? "" : viewingId} onView={view} />
          ))}
        </div>

        <div
          className="flex shrink-0 items-center justify-between gap-3 border-t px-5 py-3"
          style={{
            borderColor: "var(--border-hairline)",
            background: "var(--bg-surface-alt)",
          }}
        >
          <span className="text-xs leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
            {progressDelayed && state.running ? "暂时无法读取最新进度，请勿重复安装。" :
              settling ? "安装项目已处理完毕，正在刷新本机软件记录。" : state.running
              ? "停止会取消待处理项，已启动的系统安装程序可能继续运行。"
              : state.succeeded === state.total ? "可在「本机软件」查看安装位置和版本。"
              : state.tasks.some(task => task.status === "unverified") ? "待复核的项目，请按对应提示操作后刷新本机软件列表。"
              : outcome === "detected" ? "本机已识别，安装来源未由 AppSync 验证。"
              : external ? refreshed ? "如果还在安装，请等安装完成后再次刷新。" : "安装完成后刷新列表，核对本机是否已识别。"
              : onRetry ? "仅重新核对未完成的项目，确认后才会安装。"
              : outcome === "cancelled" || outcome === "failed" ? "可返回列表，重新核对要安装的软件。" : ""}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            {state.running && !settling && (
              <button
                onClick={() => void onCancel()}
                disabled={stopping}
                className="apple-press inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-semibold disabled:opacity-50"
                style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
              >
                {stopping ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Square className="h-3 w-3 fill-current" />
                )}
                {stopping ? "停止中" : "停止任务"}
              </button>
            )}
            {!state.running && onRetry && <button type="button" onClick={onRetry} disabled={refreshing || !!viewingId}
              className="apple-press rounded-full bg-[var(--accent-fill)] px-3.5 py-1.5 text-xs font-semibold text-white disabled:opacity-50">
              重新核对…
            </button>}
            {!state.running && outcome !== "detected" && (manual || state.refreshError) && <button type="button"
              onClick={() => void refresh()} disabled={refreshing || !!viewingId}
              className="apple-press inline-flex items-center gap-1.5 rounded-full bg-[var(--accent-fill)] px-3.5 py-1.5 text-xs font-semibold text-white disabled:opacity-50">
              {refreshing && <Loader2 size={14} className="animate-spin"/>}
              {refreshing ? "正在核对…" : refreshed ? "再次刷新" : manual ? "安装后刷新列表" : "重新刷新列表"}
            </button>}
            <button
              onClick={close}
              className="apple-press rounded-full px-4 py-1.5 text-xs font-semibold"
              style={
                state.running || onRetry || (manual && outcome !== "detected") || state.refreshError
                  ? {
                      background: "var(--bg-surface)",
                      color: "var(--ink-primary)",
                      border: "1px solid var(--border-strong)",
                    }
                  : {
                      background: "var(--accent-fill)",
                      color: "#ffffff",
                    }
              }
            >
              {state.running ? "隐藏到后台继续" : "关闭"}
            </button>
          </div>
        </div>
      </div>
    </Sheet>
  );
}

function TaskRow({ task, refreshed, viewingId, onView }: {
  refreshed: boolean;
  task: InstallTask;
  viewingId: string | null;
  onView: (task: InstallTask) => Promise<void>;
}) {
  const [error, setError] = useState("");
  const isDone = task.status === "done";
  const isStore = task.status === "opened_store";
  const isBrowser = task.status === "opened_browser" || isStore;
  const detected = !!task.detectedAppId;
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
        <div className="flex min-w-0 items-center gap-2 font-semibold" style={{ color: "var(--ink-primary)" }}>
          {isDone && <CheckCircle2 className="h-4 w-4" style={{ color: "var(--ok)" }} />}
          {isBrowser && !detected && <ExternalLink className="h-4 w-4" style={{ color: "var(--accent)" }} />}
          {isBrowser && detected && <CheckCircle2 size={16} className="text-[var(--accent)]"/>}
          {isCancelled && <Ban className="h-4 w-4" style={{ color: "var(--ink-secondary)" }} />}
          {isFailed && <ShieldAlert className="h-4 w-4" style={{ color: "var(--danger)" }} />}
          {unverified && <ShieldAlert size={16} style={{ color: "var(--warn)" }} />}
          {isWorking && (
            <Loader2 className="h-4 w-4 animate-spin" style={{ color: "var(--accent)" }} />
          )}
          <span className="min-w-0 break-all">{task.displayName}</span>
          {task.channel && (
            <span
              className="shrink-0 rounded-full px-2 py-0.5 text-xs font-medium"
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
                : task.channel === "homebrew" ? "Homebrew" : task.channel === "microsoft_store" ? "Microsoft Store" : "来源页面"}
            </span>
          )}
        </div>
        <span className="shrink-0 text-xs tabular-nums text-[var(--ink-secondary)]">
          {isCancelled ? "已取消" : isFailed ? "未完成" : unverified ? "待复核" : detected ? "本机已识别" : isStore ? "待手动获取" : isBrowser ? "网页已打开" :
            isDone ? "已核对" : task.status === "queued" ? "等待中" : task.progress > 0 ? task.progress + "%" : "核对中"}
        </span>
      </div>

      {isWorking && task.status !== "queued" && task.progress > 0 && <div role="progressbar" aria-label={task.displayName + " 进度"} aria-valuenow={task.progress > 0 ? task.progress : undefined}
        className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-[var(--bg-surface-alt)]">
        <div className="h-full rounded-full bg-[var(--accent)] transition-all duration-300"
          style={{width: task.progress + "%"}}/>
      </div>}

      <div className="mt-1.5 select-text break-words text-xs leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
        {isBrowser && !detected ? "需手动安装 · " : unverified ? "待复核 · " : ""}
        {(!isBrowser || !detected) && (task.message || (isWorking ? "正在准备…" : ""))}
        {detected && <div role="status">本机版本 {readableVersion(task.detectedVersion)}{unverified ? " · 安装结果仍需复核" : ""}</div>}
        {refreshed && unverified && !detected && <div role="status">本次刷新未找到可唯一匹配的目标版本。</div>}
        {task.expectedVersion && <div>{isBrowser ? "对方版本" : "目标版本"} {task.expectedVersion}</div>}
        {task.targetPath && <div className="break-all">目标位置 {task.targetPath}</div>}
      </div>
      {(isDone || detected) && <div className="mt-2 space-y-1">
        {isDone && task.unpacked && task.targetPath && <p>已解压到上方位置，无需运行安装向导。</p>}
        <div className="flex gap-4 font-semibold" style={{color:"var(--accent)"}}>
          {(task.verifiedAppId || detected) && <button disabled={viewingId !== null} className="apple-press px-1 disabled:opacity-50"
            onClick={() => {
              setError("");
              void onView(task).catch(e => setError(String(e)));
            }}>{viewingId === task.appId ? "正在定位…" : "在本机软件中查看"}</button>}
          {isDone && task.targetPath && <button className="apple-press px-1" onClick={() => void api.revealInstalledApp(task.appId).catch(e => setError(String(e)))}>打开文件位置</button>}
        </div>
        {error && <p role="alert">{error}</p>}
      </div>}
      {task.sha256 && (
        <details className="mt-2 select-text break-all text-xs" style={{ color: "var(--ink-muted)" }}>
          <summary className="cursor-pointer">查看文件校验信息</summary>
          SHA-256 {task.sha256}
          {task.signer ? ` | 证书主体 ${task.signer}` : ""}
        </details>
      )}
    </div>
  );
}
