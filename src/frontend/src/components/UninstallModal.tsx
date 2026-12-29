import React, { useEffect, useMemo, useState } from "react";
import { Browser } from "@wailsio/runtime";
import {
  AlertTriangle,
  CheckCircle2,
  Database,
  ExternalLink,
  FileCode2,
  Folder,
  Link2,
  Loader2,
  RotateCcw,
  ShieldCheck,
  Trash2,
  X,
} from "lucide-react";
import { api } from "../api";
import { Sheet } from "./Sheet";
import { afterUninstaller, productTitle } from "../workflow";
import type {
  AppEntry,
  CleanResult,
  LeftoverItem,
  LeftoverScanResult,
  ScanResult,
  UninstallPlan,
} from "../types";

interface Props {
  app: AppEntry;
  onRefresh: () => Promise<ScanResult>;
  isMac: boolean;
  onClose: () => void;
  onCompleted: (summaryText: string, incomplete?: boolean) => void;
}

type Stage = "loading" | "plan" | "uninstalling" | "scanning" | "review_error" | "restart" | "leftovers" | "cleaning" | "done";

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "—";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function UninstallModal({ app, isMac, onRefresh, onClose, onCompleted }: Props) {
  const [stage, setStage] = useState<Stage>("loading");
  const [plan, setPlan] = useState<UninstallPlan | null>(null);
  const [statusNote, setStatusNote] = useState<string>("");
  const [errorMsg, setErrorMsg] = useState<string>("");
  const [scanResult, setScanResult] = useState<LeftoverScanResult | null>(null);
  const [selected, setSelected] = useState<Record<string, boolean>>({});
  const [cleanResult, setCleanResult] = useState<CleanResult | null>(null);
  const [previouslyRemoved, setPreviouslyRemoved] = useState(0);
  const [reviewRefresh, setReviewRefresh] = useState(0);
  const storeOnly = plan?.recommendedFlow === "msix_only";
  const unavailable = plan?.recommendedFlow === "unavailable";
  const canScanLeftovers =
    plan?.recommendedFlow === "standard_then_scan" || plan?.recommendedFlow === "portable_direct_scan";
  const portable = plan?.recommendedFlow === "portable_direct_scan";
  const macBundle = plan?.recommendedFlow === "standard_then_scan" && !plan.uninstallCmd;
  const cleanupIncomplete = (cleanResult?.failedCount ?? 0) > 0;
  const removed = previouslyRemoved + (cleanResult?.deletedCount ?? 0);
  const content = React.useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (content.current) content.current.scrollTop = 0;
  }, [stage, errorMsg]);

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        await Promise.resolve();
        if (!active) return;
        if (reviewRefresh > 0) {
          const latest = await onRefresh();
          if (!active) return;
          if (!latest.manifest.apps.some(entry => entry.appId === app.appId)) {
            setPlan({
              appId: app.appId, displayName: app.displayName, installKind: app.installKind,
              recommendedFlow: "unavailable", hasUninstaller: false,
              unavailableReason: "最新清单中没有找到原来的应用。AppSync 没有执行卸载或清理。",
            });
            setStage("plan");
            return;
          }
        }
        if (!active) return;
        const p = await api.getUninstallPlan(app.appId);
        if (!active) return;
        setPlan(p);
        setStage("plan");
      } catch (e: unknown) {
        if (!active) return;
        setErrorMsg(String(e));
        setStage("plan");
      }
    })();
    return () => {
      active = false;
    };
  }, [app.appId, reviewRefresh]);

  function refreshReview() {
    setPlan(null);
    setErrorMsg("");
    setStage("loading");
    setReviewRefresh((current) => current + 1);
  }

  async function scanCleanup(note?: string, confirmationId?: string) {
    if (!canScanLeftovers) return;
    if (confirmationId && plan) setPlan({ ...plan, confirmationId: undefined });
    setScanResult(null);
    setSelected({});
    setStatusNote(note ?? "");
    setErrorMsg("");
    setStage("scanning");
    try {
      const res = await api.scanAppLeftovers(app.appId, confirmationId);
      setScanResult(res);
      if (cleanResult) {
        setPreviouslyRemoved(removed);
        setCleanResult(null);
      }
      if (stage === "review_error" && !portable) setStatusNote("已复核卸载状态。请核对下方清理项目。");
      const init: Record<string, boolean> = {};
      res.items.forEach((it) => {
        init[it.id] = it.preSelected;
      });
      setSelected(init);
      setStage("leftovers");
    } catch (e: unknown) {
      setErrorMsg(`无法扫描待清理项目：${String(e)}`);
      setStage(portable && confirmationId ? "plan" : "review_error");
    }
  }

  async function handleStartStandardUninstall() {
    if (!plan?.hasUninstaller || unavailable || !plan.confirmationId) return;
    const { confirmationId } = plan;
    setPlan({ ...plan, confirmationId: undefined });
    setErrorMsg("");
    setStage("uninstalling");
    try {
      const res = await api.runStandardUninstall(app.appId, confirmationId);
      const next = afterUninstaller(res, storeOnly);
      if (next === "review_error" || next === "restart") {
        setStatusNote(res.message || "卸载结果暂未确认");
        setStage(next);
        return;
      }
      if (next === "plan") {
        setErrorMsg(res.message || "卸载未完成");
        setStage("plan");
        return;
      }
      if (next === "finished") {
        onCompleted(res.message || `已卸载 ${app.displayName}`);
        return;
      }
      await scanCleanup(res.message || `已卸载 ${app.displayName}`);
    } catch (e: unknown) {
      setErrorMsg(`执行卸载出错：${String(e)}`);
      setStage("plan");
    }
  }

  async function handleCleanSelected() {
    if (!canScanLeftovers || !scanResult) return;
    const chosen = scanResult.items.filter((it) => selected[it.id]);
    if (chosen.length === 0) return;
    setErrorMsg("");
    setStage("cleaning");
    try {
      const res = await api.cleanAppLeftovers(app.appId, chosen);
      setCleanResult(res);
      setStage("done");
    } catch (e: unknown) {
      setErrorMsg(`无法清理所选项目：${String(e)}`);
      setSelected({});
      setStage("review_error");
    }
  }

  const chosenItems = useMemo(() => {
    if (!scanResult) return [];
    return scanResult.items.filter((it) => selected[it.id]);
  }, [scanResult, selected]);

  const chosenSize = useMemo(
    () => chosenItems.reduce((acc, it) => acc + (it.sizeBytes || 0), 0),
    [chosenItems]
  );

  const inProgress = ["uninstalling","scanning","cleaning"].includes(stage);
  const dismiss = () => {
    if (inProgress) return;
    if (stage === "done") onCompleted(`${app.displayName} 已清理 ${removed} 项${cleanupIncomplete ? "，" + cleanResult?.failedCount + " 项未完成" : ""}`, cleanupIncomplete);
    else if (stage === "restart" || stage === "review_error") onCompleted(stage === "restart" ? "需要重启 Windows 后再确认卸载结果" : "未完成复核，已停止清理", true);
    else if (removed > 0) onCompleted(`已清理 ${removed} 项，未再清理其他项目`);
    else if (statusNote) onCompleted(statusNote);
    else onClose();
  };
  return (
    <Sheet label={"卸载与清理 " + app.displayName} width={672} onClose={dismiss} busy={inProgress}>
      <div
        className="apple-glass animate-quicklook flex max-h-[85vh] w-full max-w-2xl flex-col overflow-hidden rounded-[22px]"
        style={{ background: "var(--bg-surface)" }}
      >
        {/* 顶栏 */}
        <div
          className="flex items-center justify-between border-b px-6 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div className="flex min-w-0 items-center gap-3">
            <div
              className="flex h-9 w-9 items-center justify-center rounded-xl"
              style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
            >
              <Trash2 className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <h3 id="uninstall-title" className="truncate text-[15px] font-semibold" title={plan?.displayName || app.displayName}>
                {canScanLeftovers ? "卸载与清理" : "卸载应用"} · {productTitle(plan?.displayName || app.displayName, plan?.version || app.version)}
              </h3>
              {canScanLeftovers && (
                <p className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  {portable ? "核对受管的便携软件目录" : "先卸载，再核对需要清理的项目"}
                </p>
              )}
            </div>
          </div>
          {!inProgress && (
            <button
              onClick={dismiss}
              aria-label="关闭卸载窗口"
              className="apple-press flex h-7 w-7 items-center justify-center rounded-full"
              style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            >
              <X className="h-4 w-4" />
            </button>
          )}
        </div>

        {/* 内容区 */}
        <div ref={content} className="min-h-0 flex-1 overflow-auto p-6" aria-live="polite">
          {errorMsg && (
            <div
              className="mb-4 flex items-start gap-2 rounded-xl border p-3 text-xs"
              style={{
                borderColor: "var(--danger)",
                background: "var(--danger-soft)",
                color: "var(--danger)",
              }}
            >
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
              <span role="alert">{errorMsg}</span>
            </div>
          )}

          {stage === "loading" && (
            <div
              className="flex items-center justify-center gap-2 py-12 text-sm"
              style={{ color: "var(--ink-secondary)" }}
            >
              <Loader2 className="h-4 w-4 animate-spin" /> 正在分析软件卸载方式...
            </div>
          )}

          {stage === "plan" && plan && (
            <div className="space-y-4">
              {plan.quietUninstaller && (
                <p role="status" className="flex items-start gap-2 rounded-xl bg-[var(--warn-soft)] px-3.5 py-3 text-xs leading-relaxed text-[var(--ink-primary)]">
                  <AlertTriangle size={16} className="shrink-0 text-[var(--warn)]" />
                  此软件的卸载命令可能跳过确认窗口。请先保存工作并退出软件，确认后将直接开始卸载。
                </p>
              )}
              <div
                className="rounded-2xl border p-4 text-xs"
                style={{
                  borderColor: "var(--border-hairline)",
                  background: "var(--bg-surface-alt)",
                }}
              >
                <div className="grid grid-cols-2 gap-3">
                  <div>
                    <span className="text-[11px]" style={{ color: "var(--ink-muted)" }}>
                      安装方式
                    </span>
                    <div className="mt-0.5 font-medium" style={{ color: "var(--ink-primary)" }}>
                      {plan.installKind === "installer"
                        ? plan.installScope === "user"
                          ? "当前用户安装"
                          : plan.installScope === "machine" ? "所有用户安装" : "安装版"
                        : plan.installKind === "msix"
                        ? (isMac ? "App Store 应用" : "Windows 打包应用")
                        : plan.installKind === "pkg_manager"
                        ? "包管理器安装"
                        : plan.installKind === "portable" ? "便携版" : "安装方式未确认"}
                    </div>
                  </div>
                  {(!unavailable || plan.installDir) && (
                    <div>
                      <span className="text-[11px]" style={{ color: "var(--ink-muted)" }}>
                        {storeOnly ? "应用包标识" : "安装目录"}
                      </span>
                      <div
                        className="mt-0.5 select-text break-all text-xs"
                        style={{ color: "var(--ink-secondary)" }}
                        title={storeOnly ? plan.msixFamily : plan.installDir}
                      >
                        {storeOnly ? plan.msixFamily : plan.installDir || "未登记目录"}
                      </div>
                    </div>
                  )}
                  {plan.version && (
                    <div>
                      <span className="text-[11px]" style={{ color: "var(--ink-muted)" }}>版本</span>
                      <div className="mt-0.5 font-mono" style={{ color: "var(--ink-secondary)" }}>{plan.version}</div>
                    </div>
                  )}
                </div>
                {plan.uninstallCmd && (
                  <details
                    className="mt-3 border-t pt-2.5"
                    style={{ borderColor: "var(--border-hairline)" }}
                  >
                    <summary className="cursor-pointer py-1 text-xs text-[var(--ink-secondary)]">查看将执行的卸载命令</summary>
                    <div
                      className="mt-1 select-text break-all rounded-lg px-2.5 py-1.5 font-mono text-[11px]"
                      style={{ background: "var(--bg-surface)", color: "var(--ink-secondary)" }}
                    >
                      {plan.uninstallCmd}
                    </div>
                  </details>
                )}
              </div>

              {canScanLeftovers && (
                <div
                  className="rounded-2xl border p-4 text-xs"
                  style={{
                    borderColor: "transparent",
                    background: "var(--ok-soft)",
                    color: "var(--ink-primary)",
                  }}
                >
                  <div className="flex items-center gap-1.5 font-semibold" style={{ color: "var(--ok)" }}>
                    <ShieldCheck className="h-4 w-4" />
                    清理前请核对文件位置
                  </div>
                  <ul
                    className="mt-1.5 list-disc space-y-1 pl-5 text-[11px]"
                    style={{ color: "var(--ink-secondary)" }}
                  >
                    <li>{macBundle ? "应用将移入废纸篓。" : portable ? "勾选并确认后，整个软件目录将移入回收站。" : "卸载程序可能会移除软件数据。之后只会将你勾选的残留文件移入回收站。"}请保留仍需使用的配置与文档。</li>
                    {!portable && !macBundle && <li>清理 Windows 注册表前会导出并检查备份，备份未通过时保留原项。</li>}
                    {portable && <li>便携软件可能把配置保存在程序旁边。请先退出软件，再核对目录内容。</li>}
                  </ul>
                </div>
              )}
              {storeOnly && (
                <p className="text-xs" style={{ color: "var(--ink-secondary)" }}>
                  Windows 将从当前账户卸载此应用，并可能移除它的应用数据。
                </p>
              )}
              {unavailable && (
                <div className="space-y-2 text-xs leading-relaxed text-[var(--ink-secondary)]">
                  <p>{plan.unavailableReason || (plan.installKind === "pkg_manager"
                    ? "请在安装此应用的包管理器中卸载。"
                    : "此应用目前没有可确认的独立卸载方式。")}</p>
                  {plan.canOpenInstalledApps && !isMac && (
                    <button type="button" className="apple-press inline-flex items-center gap-1.5 py-1 font-medium text-[var(--accent)]"
                      onClick={() => void Browser.OpenURL("ms-settings:appsfeatures").catch(() => setErrorMsg("无法打开 Windows 设置。请手动打开「设置」→「应用」→「已安装的应用」。"))}>
                      在 Windows 设置中查看已安装的应用 <ExternalLink size={13} />
                    </button>
                  )}
                </div>
              )}
            </div>
          )}

          {(stage === "restart" || stage === "review_error") && (
            <div className="space-y-2 text-xs leading-relaxed">
              <h3 className="text-sm font-semibold">{stage === "restart" ? "需要重启 Windows" : "先确认软件状态，再清理"}</h3>
              {statusNote && <p>{statusNote}</p>}
              <p className="text-[var(--ink-secondary)]">{stage === "restart"
                ? "AppSync 不会替你重启或继续清理。重启后请刷新本机软件。"
                : "重新核对只会检查当前状态并生成新的清理清单，不会再次运行卸载程序或自动删除文件。"}</p>
            </div>
          )}

          {stage === "uninstalling" && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Loader2 className="mb-3 h-8 w-8 animate-spin" style={{ color: "var(--accent)" }} />
              <p className="text-sm font-semibold" style={{ color: "var(--ink-primary)" }}>
                {storeOnly ? "正在核对并卸载应用包…" : macBundle ? "正在核对并移入废纸篓…" : "正在核对并启动卸载程序…"}
              </p>
              <p className="mt-1 max-w-md text-xs" style={{ color: "var(--ink-secondary)" }}>
                {storeOnly
                  ? "完成后将检查应用包状态并刷新软件清单。"
                  : macBundle
                  ? "移入后会复核原应用位置。"
                  : plan?.quietUninstaller
                  ? "卸载程序退出后会复核软件状态。"
                  : "如有卸载窗口，请按提示完成。程序退出后会复核软件状态。"}
              </p>
            </div>
          )}

          {stage === "scanning" && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Loader2 className="mb-3 h-8 w-8 animate-spin" style={{ color: "var(--ok)" }} />
              <p className="text-sm font-semibold" style={{ color: "var(--ink-primary)" }}>
                {portable ? "正在核对受管便携软件目录…" : "正在扫描卸载残留…"}
              </p>
              {statusNote && (
                <p className="mt-1 text-xs" style={{ color: "var(--ink-secondary)" }}>
                  {statusNote}
                </p>
              )}
            </div>
          )}

          {stage === "leftovers" && scanResult && (
            <div className="space-y-3">
              {statusNote && (
                <div
                  className="rounded-xl border px-3.5 py-2 text-xs"
                  style={{
                    borderColor: "var(--border-hairline)",
                    background: "var(--bg-surface-alt)",
                    color: "var(--ink-secondary)",
                  }}
                >
                  {statusNote}
                </div>
              )}

              <div className="flex items-center justify-between text-xs">
                <span style={{ color: "var(--ink-secondary)" }}>
                  共扫描到{" "}
                  <strong style={{ color: "var(--ink-primary)" }}>{scanResult.totalItems}</strong>{" "}
                  项可清理{scanResult.totalSizeBytes > 0 ? `（文件约 ${formatBytes(scanResult.totalSizeBytes)}）` : ""}
                </span>
                {scanResult.items.length > 0 && (
                  <div className="flex gap-3">
                    <button
                      onClick={() => {
                        const all: Record<string, boolean> = {};
                        scanResult.items.forEach((i) => (all[i.id] = true));
                        setSelected(all);
                      }}
                      className="font-medium hover:underline"
                      style={{ color: "var(--accent)" }}
                    >
                      全选
                    </button>
                    <button
                      onClick={() => setSelected({})}
                      className="hover:underline"
                      style={{ color: "var(--ink-secondary)" }}
                    >
                      全不选
                    </button>
                  </div>
                )}
              </div>

              {scanResult.items.length === 0 ? (
                <div
                  className="flex flex-col items-center justify-center rounded-2xl py-10 text-center"
                  style={{ background: "var(--ok-soft)" }}
                >
                  <CheckCircle2 className="mb-2 h-8 w-8" style={{ color: "var(--ok)" }} />
                  <p className="text-sm font-semibold" style={{ color: "var(--ok)" }}>
                    本次扫描未找到可清理项目
                  </p>
                  <p className="mt-1 text-xs" style={{ color: "var(--ink-secondary)" }}>
                    刷新清单可查看软件的当前状态。
                  </p>
                </div>
              ) : (
                <div
                  className="divide-y rounded-2xl border overflow-hidden"
                  style={{
                    borderColor: "var(--border-hairline)",
                    background: "var(--bg-surface)",
                  }}
                >
                  {scanResult.items.map((it) => (
                    <label
                      key={it.id}
                      className="flex cursor-pointer items-start gap-3 px-4 py-3 transition hover:bg-black/[0.02]"
                      style={{ borderColor: "var(--border-hairline)" }}
                    >
                      <input
                        type="checkbox"
                        checked={Boolean(selected[it.id])}
                        onChange={(e) =>
                          setSelected((prev) => ({ ...prev, [it.id]: e.target.checked }))
                        }
                        className="mt-1 accent-[var(--danger-fill)]"
                      />
                      <div className="mt-0.5">
                        <LeftoverIcon kind={it.kind} />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span
                            className="min-w-0 select-text break-all text-xs"
                            style={{ color: "var(--ink-primary)" }}
                            title={it.path}
                          >
                            {it.path}
                            {it.valueName ? " · " + it.valueName : ""}
                          </span>
                          <span
                            className="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium"
                            style={
                              it.confidence === "high"
                                ? { background: "var(--danger-soft)", color: "var(--danger)" }
                                : { background: "var(--warn-soft)", color: "var(--warn)" }
                            }
                          >
                            {it.confidence === "high" ? "关联明确" : "请复核"}
                          </span>
                        </div>
                        <div className="mt-0.5 text-[11px]" style={{ color: "var(--ink-muted)" }}>
                          {it.reason}
                        </div>
                      </div>
                      <div
                        className="shrink-0 font-mono text-xs"
                        style={{ color: "var(--ink-secondary)" }}
                      >
                        {formatBytes(it.sizeBytes)}
                      </div>
                    </label>
                  ))}
                </div>
              )}
            </div>
          )}

          {stage === "cleaning" && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Loader2 className="mb-3 h-8 w-8 animate-spin" style={{ color: "var(--danger)" }} />
              <p className="text-sm font-semibold" style={{ color: "var(--ink-primary)" }}>
                正在清理选中项目...
              </p>
              <p className="mt-1 text-xs" style={{ color: "var(--ink-secondary)" }}>
                {macBundle ? "文件将移入废纸篓" : portable ? "便携软件目录将移入回收站" : "文件移入回收站，注册表先验证备份再删除"}
              </p>
            </div>
          )}

          {stage === "done" && cleanResult && (
            <div className="space-y-4">
              <div
                className="flex items-center gap-3 rounded-2xl p-4"
                style={{ background: cleanupIncomplete ? "var(--warn-soft)" : "var(--ok-soft)" }}
              >
                {cleanupIncomplete ? (
                  <AlertTriangle className="h-6 w-6 shrink-0" style={{ color: "var(--warn)" }} />
                ) : (
                  <CheckCircle2 className="h-6 w-6 shrink-0" style={{ color: "var(--ok)" }} />
                )}
                <div className="text-xs">
                  <div className="text-sm font-semibold" style={{ color: cleanupIncomplete ? "var(--warn)" : "var(--ok)" }}>
                    本次已清理 {cleanResult.deletedCount} 项
                    {cleanupIncomplete ? `，${cleanResult.failedCount} 项未完成` : ""}
                    {cleanResult.freedBytes > 0 ? `，已移动约 ${formatBytes(cleanResult.freedBytes)} 的文件` : ""}
                  </div>
                  {cleanResult.regBackupDir && (
                    <div
                      className="mt-1 flex select-text items-center gap-1 break-all"
                      style={{ color: "var(--ink-secondary)" }}
                    >
                      <RotateCcw className="h-3 w-3" />
                      注册表备份已保存：{cleanResult.regBackupDir}
                    </div>
                  )}
                </div>
              </div>

              <div
                className="max-h-56 divide-y overflow-auto rounded-2xl border text-xs"
                style={{
                  borderColor: "var(--border-hairline)",
                  background: "var(--bg-surface)",
                }}
              >
                {cleanResult.details.map((d, i) => (
                  <div
                    key={i}
                    className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] gap-3 px-3.5 py-2"
                    style={{ borderColor: "var(--border-hairline)" }}
                  >
                    <span
                      className="select-text break-all"
                      style={{ color: "var(--ink-primary)" }}
                      title={d.path}
                    >
                      {d.path}{d.valueName && " · " + d.valueName}
                    </span>
                    <span
                      className="break-words font-medium"
                      style={{ color: d.success ? "var(--ok)" : "var(--danger)" }}
                    >
                      {d.message}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>

        {/* 底栏按钮 */}
        <div
          className="flex items-center justify-between border-t px-6 py-4"
          style={{
            borderColor: "var(--border-hairline)",
            background: "var(--bg-surface-alt)",
          }}
        >
          {stage === "plan" && plan && (
              <div className="ml-auto flex gap-2">
                <button
                  onClick={onClose}
                  className="apple-press rounded-full border px-4 py-1.5 text-xs font-medium"
                  style={{
                    borderColor: "var(--border-strong)",
                    background: "var(--bg-surface)",
                    color: "var(--ink-primary)",
                  }}
                >
                  {unavailable ? "关闭" : "取消"}
                </button>
                {(portable || plan.hasUninstaller || plan.canOpenInstalledApps) && !plan.confirmationId && (
                  <button
                    onClick={refreshReview}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                    style={{ background: "var(--accent-fill)" }}
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                    重新核对卸载方案
                  </button>
                )}
                {portable && plan.confirmationId && (
                  <button
                    onClick={() => scanCleanup(undefined, plan.confirmationId)}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                    style={{ background: "var(--danger-fill)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    核对便携软件目录
                  </button>
                )}
                {plan.hasUninstaller && !unavailable && plan.confirmationId && (
                  <button
                    onClick={handleStartStandardUninstall}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                    style={{ background: "var(--danger-fill)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {storeOnly ? "卸载应用" : macBundle ? "移入废纸篓" : plan.quietUninstaller ? "确认直接卸载" : "启动标准卸载"}
                  </button>
                )}
              </div>
          )}

          {stage === "plan" && !plan && (
            <button onClick={refreshReview} className="apple-press ml-auto rounded-full px-4 py-1.5 text-xs font-semibold text-white" style={{ background: "var(--accent-fill)" }}>
              重新核对卸载方案
            </button>
          )}

          {stage === "restart" && <button className="apple-press ml-auto px-4 py-1.5 text-xs font-semibold" onClick={dismiss}>关闭</button>}
          {stage === "review_error" && (
            <div className="ml-auto flex items-center gap-3">
              <button onClick={dismiss} className="px-3 py-1.5 text-xs font-medium" style={{ color: "var(--ink-secondary)" }}>
                暂不清理
              </button>
              <button onClick={() => portable ? refreshReview() : scanCleanup()} className="apple-press rounded-full px-4 py-1.5 text-xs font-semibold text-white" style={{ background: "var(--accent-fill)" }}>
                重新核对
              </button>
            </div>
          )}

          {stage === "leftovers" && scanResult && (
            <>
              <span className="text-xs" style={{ color: "var(--ink-secondary)" }}>
                已勾选 {chosenItems.length} 项{chosenSize > 0 ? `（约 ${formatBytes(chosenSize)}）` : ""}
              </span>
              <div className="flex gap-2">
                <button
                  onClick={() => onCompleted(removed ? "已清理 " + removed + " 项" : statusNote || "未清理任何项目")}
                  className="apple-press rounded-full border px-4 py-1.5 text-xs font-medium"
                  style={{
                    borderColor: "var(--border-strong)",
                    background: "var(--bg-surface)",
                    color: "var(--ink-primary)",
                  }}
                >
                  {scanResult.items.length === 0 ? "刷新软件清单" : "暂不清理并刷新"}
                </button>
                {scanResult.items.length > 0 && (
                  <button
                    onClick={handleCleanSelected}
                    disabled={chosenItems.length === 0}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white disabled:opacity-40"
                    style={{ background: "var(--danger-fill)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    清理所选项目 ({chosenItems.length})
                  </button>
                )}
              </div>
            </>
          )}

          {stage === "done" && (
            <>
              <span className="text-xs text-[var(--ink-secondary)]">{cleanupIncomplete ? "未完成的项目需要重新核对" : "已清理 " + removed + " 项"}</span>
              <div className="flex items-center gap-2">
                <button onClick={dismiss} className="apple-press rounded-full px-4 py-1.5 text-xs font-semibold"
                  style={cleanupIncomplete ? undefined : { background: "var(--accent-fill)", color: "white" }}>
                  {cleanupIncomplete ? "关闭并刷新" : "完成并刷新软件清单"}
                </button>
                {cleanupIncomplete && <button className="apple-press rounded-full bg-[var(--accent-fill)] px-4 py-1.5 text-xs font-semibold text-white"
                  onClick={() => scanCleanup("请重新勾选需要清理的项目。")}>重新核对</button>}
              </div>
            </>
          )}
        </div>
      </div>
    </Sheet>
  );
}

function LeftoverIcon({ kind }: { kind: LeftoverItem["kind"] }) {
  switch (kind) {
    case "directory":
      return <Folder className="h-4 w-4" style={{ color: "var(--warn)" }} />;
    case "shortcut":
      return <Link2 className="h-4 w-4" style={{ color: "var(--accent)" }} />;
    case "reg_key":
    case "reg_value":
      return <Database className="h-4 w-4" style={{ color: "var(--ink-secondary)" }} />;
    default:
      return <FileCode2 className="h-4 w-4" style={{ color: "var(--ink-muted)" }} />;
  }
}
