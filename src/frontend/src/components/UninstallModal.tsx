import React, { useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  Database,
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
import type {
  AppEntry,
  CleanResult,
  LeftoverItem,
  LeftoverScanResult,
  UninstallPlan,
} from "../types";

interface Props {
  app: AppEntry;
  onClose: () => void;
  onCompleted: (summaryText: string) => void;
}

type Stage = "loading" | "plan" | "uninstalling" | "scanning" | "leftovers" | "cleaning" | "done";

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "—";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function UninstallModal({ app, onClose, onCompleted }: Props) {
  const [stage, setStage] = useState<Stage>("loading");
  const [plan, setPlan] = useState<UninstallPlan | null>(null);
  const [statusNote, setStatusNote] = useState<string>("");
  const [errorMsg, setErrorMsg] = useState<string>("");
  const [scanResult, setScanResult] = useState<LeftoverScanResult | null>(null);
  const [selected, setSelected] = useState<Record<string, boolean>>({});
  const [cleanResult, setCleanResult] = useState<CleanResult | null>(null);
  const storeOnly = plan?.recommendedFlow === "msix_only";
  const unavailable = plan?.recommendedFlow === "unavailable";
  const canScanLeftovers =
    plan?.recommendedFlow === "standard_then_scan" || plan?.recommendedFlow === "portable_direct_scan";
  const portable = plan?.recommendedFlow === "portable_direct_scan";
  const cleanupIncomplete = (cleanResult?.failedCount ?? 0) > 0;

  useEffect(() => {
    let active = true;
    (async () => {
      try {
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
  }, [app.appId]);

  async function runScanOnly(note?: string) {
    if (!canScanLeftovers) return;
    setStatusNote(note ?? "");
    setErrorMsg("");
    setStage("scanning");
    try {
      const res = await api.scanAppLeftovers(app.appId);
      setScanResult(res);
      const init: Record<string, boolean> = {};
      res.items.forEach((it) => {
        init[it.id] = it.preSelected;
      });
      setSelected(init);
      setStage("leftovers");
    } catch (e: unknown) {
      setErrorMsg(`扫描残留失败: ${String(e)}`);
      setStage("plan");
    }
  }

  async function handleStartStandardUninstall() {
    if (!plan?.hasUninstaller || unavailable) return;
    setErrorMsg("");
    setStage("uninstalling");
    try {
      const res = await api.runStandardUninstall(app.appId);
      if (!res.success || res.skipped) {
        setErrorMsg(res.message || "卸载未完成");
        setStage("plan");
        return;
      }
      if (storeOnly) {
        onCompleted(res.message || `已卸载 ${app.displayName}`);
        return;
      }
      await runScanOnly(res.message);
    } catch (e: unknown) {
      setErrorMsg(`执行卸载程序出错: ${String(e)}`);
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
      setErrorMsg(`清理失败: ${String(e)}`);
      setStage("leftovers");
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

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/35 p-4 backdrop-blur-md">
      <div
        className="apple-glass animate-quicklook flex max-h-[85vh] w-full max-w-2xl flex-col overflow-hidden rounded-[22px]"
        style={{ boxShadow: "var(--shadow-float)" }}
        role="dialog"
        aria-modal="true"
        aria-labelledby="uninstall-title"
      >
        {/* 顶栏 */}
        <div
          className="flex items-center justify-between border-b px-6 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div className="flex items-center gap-3">
            <div
              className="flex h-9 w-9 items-center justify-center rounded-xl"
              style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
            >
              <Trash2 className="h-4 w-4" />
            </div>
            <div>
              <h3 id="uninstall-title" className="text-[15px] font-semibold" style={{ color: "var(--ink-primary)" }}>
                {canScanLeftovers ? "深度卸载与清理" : "卸载应用"} · {app.displayName}
              </h3>
              {canScanLeftovers && (
                <p className="text-[11px]" style={{ color: "var(--ink-secondary)" }}>
                  {plan?.hasUninstaller ? "先卸载，再核对需要清理的项目" : "扫描并核对要清理的项目"}
                </p>
              )}
            </div>
          </div>
          {stage !== "uninstalling" && stage !== "cleaning" && (
            <button
              onClick={onClose}
              className="apple-press flex h-7 w-7 items-center justify-center rounded-full"
              style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            >
              <X className="h-4 w-4" />
            </button>
          )}
        </div>

        {/* 内容区 */}
        <div className="flex-1 overflow-auto p-6">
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
              <span>{errorMsg}</span>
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
                      软件形态
                    </span>
                    <div className="mt-0.5 font-medium" style={{ color: "var(--ink-primary)" }}>
                      {plan.installKind === "installer"
                        ? "安装版"
                        : plan.installKind === "msix"
                        ? (storeOnly || unavailable ? "Windows 打包应用" : "App Store 应用")
                        : unavailable
                        ? "安装方式未确认"
                        : "应用程序 / 便携版"}
                    </div>
                  </div>
                  {!unavailable && (
                    <div>
                      <span className="text-[11px]" style={{ color: "var(--ink-muted)" }}>
                        {storeOnly ? "包家庭标识" : "安装目录"}
                      </span>
                      <div
                        className="mt-0.5 truncate font-mono text-[11px]"
                        style={{ color: "var(--ink-secondary)" }}
                        title={storeOnly ? plan.msixFamily : plan.installDir}
                      >
                        {storeOnly ? plan.msixFamily : plan.installDir || "未登记目录"}
                      </div>
                    </div>
                  )}
                </div>
                {plan.uninstallCmd && (
                  <div
                    className="mt-3 border-t pt-2.5"
                    style={{ borderColor: "var(--border-hairline)" }}
                  >
                    <span className="text-[11px]" style={{ color: "var(--ink-muted)" }}>
                      官方卸载命令
                    </span>
                    <div
                      className="mt-1 break-all rounded-lg px-2.5 py-1.5 font-mono text-[11px]"
                      style={{ background: "var(--bg-surface)", color: "var(--ink-secondary)" }}
                    >
                      {plan.uninstallCmd}
                    </div>
                  </div>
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
                    <li>文件将移入回收站或废纸篓。请保留仍需使用的配置与文档。</li>
                    <li>清理 Windows 注册表前会导出并检查备份，备份未通过时保留原项。</li>
                    {portable && <li>便携软件可能把配置保存在程序旁边。请先退出软件，再核对目录内容。</li>}
                  </ul>
                </div>
              )}
              {plan.quietUninstaller && (
                <p className="text-xs" style={{ color: "var(--warn)" }}>
                  软件仅登记了静默卸载命令。点击后将直接执行，软件可能不会弹出卸载窗口。
                </p>
              )}
              {storeOnly && (
                <p className="text-xs" style={{ color: "var(--ink-secondary)" }}>
                  Windows 将从当前账户卸载此应用，并可能移除它的应用数据。
                </p>
              )}
              {unavailable && (
                <p className="text-xs" style={{ color: "var(--ink-secondary)" }}>
                  此应用目前没有可确认的卸载方式。
                </p>
              )}
            </div>
          )}

          {stage === "uninstalling" && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Loader2 className="mb-3 h-8 w-8 animate-spin" style={{ color: "var(--accent)" }} />
              <p className="text-sm font-semibold" style={{ color: "var(--ink-primary)" }}>
                {storeOnly ? "Windows 正在卸载应用…" : "正在运行官方卸载程序…"}
              </p>
              <p className="mt-1 max-w-md text-xs" style={{ color: "var(--ink-secondary)" }}>
                {storeOnly
                  ? "完成后将检查应用包状态并刷新软件清单。"
                  : plan?.quietUninstaller
                  ? "正在等待卸载程序退出。退出后会复核软件状态。"
                  : "请在软件卸载窗口中完成操作。退出后会复核软件状态。"}
              </p>
            </div>
          )}

          {stage === "scanning" && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Loader2 className="mb-3 h-8 w-8 animate-spin" style={{ color: "var(--ok)" }} />
              <p className="text-sm font-semibold" style={{ color: "var(--ink-primary)" }}>
                {portable ? "正在扫描便携软件及关联项目…" : "正在扫描关联文件与配置…"}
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
                  项可核对{scanResult.totalSizeBytes > 0 ? `（文件约 ${formatBytes(scanResult.totalSizeBytes)}）` : ""}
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
                        className="mt-1 accent-[#FF3B30]"
                      />
                      <div className="mt-0.5">
                        <LeftoverIcon kind={it.kind} />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span
                            className="truncate font-mono text-xs"
                            style={{ color: "var(--ink-primary)" }}
                            title={it.path}
                          >
                            {it.path}
                            {it.valueName ? ` -> [${it.valueName}]` : ""}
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
                文件移入回收站，注册表先导出 .reg 备份后删除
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
                    已清理 {cleanResult.deletedCount} 项
                    {cleanupIncomplete ? `，${cleanResult.failedCount} 项未完成` : ""}
                    {cleanResult.freedBytes > 0 ? `，已移动约 ${formatBytes(cleanResult.freedBytes)} 的文件` : ""}
                  </div>
                  {cleanResult.regBackupDir && (
                    <div
                      className="mt-1 flex items-center gap-1"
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
                      className="truncate font-mono"
                      style={{ color: "var(--ink-primary)" }}
                      title={d.path}
                    >
                      {d.path}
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
            <>
              {canScanLeftovers && plan.hasUninstaller && (
                <button
                  onClick={() => runScanOnly("请核对软件是否仍在使用，并保留需要的文件和配置。")}
                  className="text-xs font-medium hover:underline"
                  style={{ color: "var(--warn)" }}
                >
                  仅扫描关联项目
                </button>
              )}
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
                {canScanLeftovers && !plan.hasUninstaller && (
                  <button
                    onClick={() => runScanOnly(portable ? undefined : "此软件没有登记卸载程序。请核对软件是否仍在使用。")}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                    style={{ background: "var(--danger)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {portable ? "扫描便携软件及关联项目" : "扫描关联项目"}
                  </button>
                )}
                {plan.hasUninstaller && !unavailable && (
                  <button
                    onClick={handleStartStandardUninstall}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                    style={{ background: "var(--danger)" }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {storeOnly ? "卸载应用" : plan.quietUninstaller ? "执行静默卸载" : "启动标准卸载"}
                  </button>
                )}
              </div>
            </>
          )}

          {stage === "leftovers" && scanResult && (
            <>
              <span className="text-xs" style={{ color: "var(--ink-secondary)" }}>
                已勾选 {chosenItems.length} 项{chosenSize > 0 ? `（约 ${formatBytes(chosenSize)}）` : ""}
              </span>
              <div className="flex gap-2">
                <button
                  onClick={() => onCompleted(`已更新 ${app.displayName} 状态`)}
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
                    style={{ background: "var(--danger)" }}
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
              <span className="text-xs" style={{ color: "var(--ink-muted)" }}>
                请核对上方每一项的操作结果
              </span>
              <button
                onClick={() =>
                  onCompleted(
                    `${app.displayName} 已清理 ${cleanResult?.deletedCount ?? 0} 项${cleanupIncomplete ? `，${cleanResult?.failedCount} 项未完成` : ""}`
                  )
                }
                className="apple-press rounded-full px-4 py-1.5 text-xs font-semibold text-white"
                style={{ background: "var(--ok)" }}
              >
                完成并刷新软件清单
              </button>
            </>
          )}
        </div>
      </div>
    </div>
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
