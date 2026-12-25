import React, { useEffect, useMemo, useRef, useState } from "react";
import { Window } from "@wailsio/runtime";
import {
  ArrowLeftRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  CloudUpload,
  Copy,
  HelpCircle,
  KeyRound,
  Laptop,
  LayoutGrid,
  List,
  Loader2,
  Minus,
  Monitor,
  Moon,
  Plus,
  RefreshCw,
  Search,
  Settings,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Square,
  Sun,
  X,
} from "lucide-react";
import appIconImg from "./assets/appicon.png";
import { api } from "./api";
import { AppIcon } from "./components/AppIcon";
import { CircularProgress } from "./components/CircularProgress";
import { InstallProgressModal } from "./components/InstallProgressModal";
import { PeerConnectPanel } from "./components/PeerConnectPanel";
import { QuickLookSheet } from "./components/QuickLookSheet";
import { SelfUpdateModal } from "./components/SelfUpdateModal";
import { SettingsSheet } from "./components/SettingsSheet";
import { UninstallModal } from "./components/UninstallModal";
import { WatcherEnrollPanel } from "./components/WatcherEnrollPanel";
import { WelcomeGuideSheet } from "./components/WelcomeGuideSheet";
import type {
  AIHealthStatus,
  APIPreset,
  AppEntry,
  BatchIdentifyState,
  CheckAllUpdatesResult,
  CLIInstallResult,
  ConnectionTestResult,
  DiffItem,
  DiffResult,
  InstallBatchState,
  MachineSummary,
  PeerConnectResult,
  ProviderKind,
  PublicConfig,
  ScanResult,
  SelfUpdateInfo,
  SelfUpdateState,
} from "./types";

type StageTab = "sync" | "apps" | "watcher";
type AppsLayout = "list" | "grid";

export default function App() {
  // Theme (Apple Light default, persisted) & Platform / Frameless Window State
  const isMac = useMemo(
    () =>
      typeof navigator !== "undefined" &&
      /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent),
    []
  );
  const [dark, setDark] = useState<boolean>(() => localStorage.getItem("appsync_theme") === "dark");
  const [isMaximized, setIsMaximized] = useState(false);

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
    localStorage.setItem("appsync_theme", dark ? "dark" : "light");
  }, [dark]);

  useEffect(() => {
    const syncMaxState = () => {
      Window.IsMaximised()
        .then((v) => setIsMaximized(Boolean(v)))
        .catch(() => {});
    };
    syncMaxState();
    window.addEventListener("resize", syncMaxState);
    return () => window.removeEventListener("resize", syncMaxState);
  }, []);

  async function handleToggleMaximize() {
    try {
      await Window.ToggleMaximise();
      const max = await Window.IsMaximised();
      setIsMaximized(Boolean(max));
    } catch {
      // ignore in browser preview
    }
  }

  // Core Navigation & Modals
  const [stage, setStage] = useState<StageTab>("apps");
  const [appsLayout, setAppsLayout] = useState<AppsLayout>("list");
  const [showOnboarding, setShowOnboarding] = useState<boolean>(
    () => localStorage.getItem("appsync_strip_hidden") !== "1"
  );
  const [showGuide, setShowGuide] = useState<boolean>(
    () => localStorage.getItem("appsync_guide_seen") !== "1"
  );
  const [showPeerSheet, setShowPeerSheet] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [quickLookAppId, setQuickLookAppId] = useState<string | null>(null);

  const closeGuide = () => {
    setShowGuide(false);
    localStorage.setItem("appsync_guide_seen", "1");
  };

  // Toast
  const [toast, setToast] = useState<{ type: "ok" | "err"; text: string } | null>(null);
  const formatErr = (e: unknown) =>
    String(e)
      .replace(/^RuntimeError:\s*/i, "")
      .replace(/^Error:\s*/i, "")
      .trim();
  const showToast = (type: "ok" | "err", text: string) => {
    const clean = type === "err" ? formatErr(text) : text;
    setToast({ type, text: clean });
    setTimeout(() => setToast((cur) => (cur?.text === clean ? null : cur)), 4200);
  };

  // Omnibox (Search + Paste Pair Code) & Custom Device Switcher
  const omniRef = useRef<HTMLInputElement>(null);
  const deviceMenuRef = useRef<HTMLDivElement>(null);
  const [deviceMenuOpen, setDeviceMenuOpen] = useState(false);
  const [omniText, setOmniText] = useState("");
  const [kindFilter, setKindFilter] = useState<"all" | "installer" | "portable" | "msix" | "upgradable">("all");
  const [syncFilter, setSyncFilter] = useState<"actionable" | "missing" | "outdated" | "synced" | "local_only" | "all">("actionable");
  const [onlyUsed, setOnlyUsed] = useState(true);

  // Local Scan & Real Icons
  const [scan, setScan] = useState<ScanResult | null>(null);
  const [icons, setIcons] = useState<Record<string, string>>({});
  const [scanning, setScanning] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [identifyingId, setIdentifyingId] = useState<string | null>(null);
  const [backingUpId, setBackingUpId] = useState<string | null>(null);
  const [uninstallTarget, setUninstallTarget] = useState<AppEntry | null>(null);
  const [batchAI, setBatchAI] = useState<BatchIdentifyState | null>(null);
  const [pendingEnrollPath, setPendingEnrollPath] = useState("");
  const [updatesRes, setUpdatesRes] = useState<CheckAllUpdatesResult | null>(null);
  const lastSilentAppCheckRef = useRef<number>(0);

  // Cross-Device Diff & Install
  const [machines, setMachines] = useState<MachineSummary[]>([]);
  const [selectedRemote, setSelectedRemote] = useState("");
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [confirmModalItems, setConfirmModalItems] = useState<DiffItem[] | null>(null);
  const [installBatch, setInstallBatch] = useState<InstallBatchState | null>(null);
  const [showInstallModal, setShowInstallModal] = useState(false);
  const lastIncomingSeqRef = useRef<number>(0);

  // Settings & AI Engine State
  const [cfg, setCfg] = useState<PublicConfig | null>(null);
  const [providers, setProviders] = useState<AIHealthStatus[]>([]);
  const [presets, setPresets] = useState<APIPreset[]>([]);
  const [formMachineName, setFormMachineName] = useState("");
  const [formRepoUrl, setFormRepoUrl] = useState("");
  const [formPortableDirs, setFormPortableDirs] = useState("");
  const [formExtraDownloadDirs, setFormExtraDownloadDirs] = useState("");
  const [formCloudClip, setFormCloudClip] = useState(true);
  const [formMinToTray, setFormMinToTray] = useState(true);
  const [autoStartOn, setAutoStartOn] = useState(false);
  const [formAIProvider, setFormAIProvider] = useState<ProviderKind>("codex_cli");
  const [formPresetId, setFormPresetId] = useState("deepseek");
  const [formBaseUrl, setFormBaseUrl] = useState("https://api.deepseek.com/v1");
  const [formModel, setFormModel] = useState("deepseek-chat");
  const [formCustomCmd, setFormCustomCmd] = useState("");
  const [formCustomArgs, setFormCustomArgs] = useState("-p {prompt}");
  const [formApiKey, setFormApiKey] = useState("");
  const [formGitHubToken, setFormGitHubToken] = useState("");
  const [savingCfg, setSavingCfg] = useState(false);
  const [testingConn, setTestingConn] = useState(false);
  const [connResult, setConnResult] = useState<ConnectionTestResult | null>(null);
  const [installingCLI, setInstallingCLI] = useState<ProviderKind | "nodejs" | null>(null);
  const [cliInstallRes, setCliInstallRes] = useState<CLIInstallResult | null>(null);
  const [reprobingProviders, setReprobingProviders] = useState(false);

  // AppSync Client Self-Update State
  const [appVersion, setAppVersion] = useState("0.1.0");
  const [selfUpdateInfo, setSelfUpdateInfo] = useState<SelfUpdateInfo | null>(null);
  const [selfUpdateState, setSelfUpdateState] = useState<SelfUpdateState | null>(null);
  const [checkingSelfUpdate, setCheckingSelfUpdate] = useState(false);
  const [showSelfUpdateModal, setShowSelfUpdateModal] = useState(false);

  // Ctrl+K focuses bottom VisionOS omnibox
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        omniRef.current?.focus();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  // Click outside closes custom device switcher popover
  useEffect(() => {
    if (!deviceMenuOpen) return;
    const onDocDown = (e: MouseEvent) => {
      if (deviceMenuRef.current && !deviceMenuRef.current.contains(e.target as Node)) {
        setDeviceMenuOpen(false);
      }
    };
    document.addEventListener("mousedown", onDocDown);
    return () => document.removeEventListener("mousedown", onDocDown);
  }, [deviceMenuOpen]);

  useEffect(() => {
    void bootstrap();
    void api.getAppVersion().then(setAppVersion).catch(() => {});

    const runSilentSelfCheck = () => {
      void api
        .checkAppSelfUpdate()
        .then((info) => {
          setSelfUpdateInfo(info);
        })
        .catch(() => {});
    };

    // 启动 3.5 秒后静默检查一次 AppSync 客户端更新；若长期后台运行，每 24 小时最多复查一次，绝不频繁打扰
    const autoCheck = setTimeout(runSilentSelfCheck, 3500);
    const dailyCheck = setInterval(runSilentSelfCheck, 24 * 60 * 60 * 1000);
    return () => {
      clearTimeout(autoCheck);
      clearInterval(dailyCheck);
    };
  }, []);

  // 自更新下载/校验/重启阶段实时轮询进度
  useEffect(() => {
    const stg = selfUpdateState?.stage;
    if (stg !== "downloading" && stg !== "verifying" && stg !== "applying" && stg !== "restarting") {
      return;
    }
    const timer = setInterval(async () => {
      try {
        const next = await api.getAppSelfUpdateState();
        setSelfUpdateState(next);
        if (next.stage === "error" || next.stage === "up_to_date" || next.stage === "idle") {
          clearInterval(timer);
        }
      } catch {
        // ignore
      }
    }, 350);
    return () => clearInterval(timer);
  }, [selfUpdateState?.stage]);

  // 轻量监听另一台电脑的双向握手回传（纯本地内存状态查询，零网络开销）：
  // 一旦对方在它的电脑上输入了本机的配对码，本机在 2 秒内自动显示「已连接」并载入对方软件与真实图标！
  useEffect(() => {
    const timer = setInterval(async () => {
      try {
        const st = await api.getShareStatus();
        const inc = st.lastIncomingPeer;
        if (inc && inc.seq > lastIncomingSeqRef.current) {
          lastIncomingSeqRef.current = inc.seq;
          setShowPeerSheet(false);
          const [m, mergedIcons] = await Promise.all([
            api.listSyncedMachines(),
            api.getAppIcons(),
          ]);
          setMachines(m);
          setIcons(mergedIcons);
          await handleCompare(inc.machineId);
          setStage("sync");
          showToast(
            "ok",
            `「${inc.machineName}」已与本机完成双向连接（同步 ${inc.appCount} 款软件）`
          );
        }
      } catch {
        // ignore
      }
    }, 2500);
    return () => clearInterval(timer);
  }, []);

  // Poll batch AI identification
  useEffect(() => {
    if (!batchAI?.running) return;
    const timer = setInterval(async () => {
      try {
        const next = await api.getBatchIdentifyState();
        setBatchAI(next);
        const refreshed = await api.getLastScan();
        setScan(refreshed);
        if (!next.running) {
          clearInterval(timer);
          showToast("ok", `批量识别完成：成功 ${next.succeeded} 款`);
        }
      } catch {
        // ignore
      }
    }, 900);
    return () => clearInterval(timer);
  }, [batchAI?.running]);

  // Poll active install batch so inline circular rings & live banner stay in sync
  useEffect(() => {
    if (!installBatch?.running) return;
    const timer = setInterval(async () => {
      try {
        const next = await api.getInstallBatchState();
        setInstallBatch(next);
        if (!next.running) {
          clearInterval(timer);
          const allCancelled = next.tasks.length > 0 && next.tasks.every((t) => t.status === "cancelled");
          if (allCancelled) {
            return;
          }
          if (next.failed > 0) {
            const firstErr = next.tasks.find((t) => t.status === "failed");
            showToast("err", firstErr ? `${firstErr.displayName}：${firstErr.message}` : `有 ${next.failed} 项安装/升级失败`);
          } else if (next.tasks.length === 1) {
            const only = next.tasks[0];
            showToast("ok", only.message || `${only.displayName} 已处理完成`);
          } else {
            showToast("ok", `同步安装完成：成功 ${next.succeeded} 款`);
          }
          const refreshed = await api.scanLocalApps();
          setScan(refreshed);
          void api.getAppIcons().then(setIcons).catch(() => {});
          if (selectedRemote) void handleCompare(selectedRemote);
        }
      } catch {
        // ignore
      }
    }, 600);
    return () => clearInterval(timer);
  }, [installBatch?.running, selectedRemote]);

  async function bootstrap() {
    setScanning(true);
    try {
      const [c, s, p, m, pre, pendingEnroll, autoSt] = await Promise.all([
        api.getConfig(),
        api.getLastScan(),
        api.probeAIProviders(),
        api.listSyncedMachines(),
        api.getAPIPresets(),
        api.consumePendingEnrollPath(),
        api.isAutoStartEnabled(),
      ]);
      applyConfig(c);
      setScan(s);
      setProviders(p);
      setMachines(m);
      setPresets(pre);
      setAutoStartOn(autoSt);
      if (pendingEnroll) {
        setPendingEnrollPath(pendingEnroll);
        setStage("watcher");
      }
      const other = m.find((x) => !x.isCurrent);
      if (other) {
        setSelectedRemote(other.machineId);
        void handleCompare(other.machineId);
      }
      // 后台异步加载真实 .exe 图标（首次 <0.8s，后续 0ms 读本地缓存）
      void api.getAppIcons().then(setIcons).catch(() => {});
      // 延迟 2.8 秒后后台静默检测第三方软件是否有官方新版本（零限流重定向通道，不打扰用户）
      setTimeout(() => {
        void runSilentAppUpdatesCheck(true);
      }, 2800);
    } catch (e: unknown) {
      showToast("err", `初始化失败: ${String(e)}`);
    } finally {
      setScanning(false);
    }
  }

  function applyConfig(c: PublicConfig) {
    setCfg(c);
    setFormMachineName(c.machineName || "");
    setFormRepoUrl(c.syncRepoUrl || "");
    setFormPortableDirs((c.portableDirs || []).join("\n"));
    setFormExtraDownloadDirs((c.extraDownloadDirs || []).join("\n"));
    setFormCloudClip(c.enableCloudLinkClip !== false);
    setFormMinToTray(c.minimizeToTrayOnClose !== false);
    setFormAIProvider(c.activeAiProvider || "codex_cli");
    setFormPresetId(c.apiPresetId || "deepseek");
    setFormBaseUrl(c.openaiBaseUrl || "https://api.deepseek.com/v1");
    setFormModel(c.openaiModel || "deepseek-chat");
    setFormCustomCmd(c.customCliCmd || "");
    setFormCustomArgs(c.customCliArgs || "-p {prompt}");
    setFormApiKey("");
    setFormGitHubToken("");
  }

  async function runSilentAppUpdatesCheck(force = false) {
    const now = Date.now();
    if (!force && now - lastSilentAppCheckRef.current < 30 * 60 * 1000) {
      return;
    }
    lastSilentAppCheckRef.current = now;
    try {
      const r = await api.checkAllUpdates();
      setUpdatesRes(r);
    } catch {
      // 静默检测不打扰用户
    }
  }

  async function handleRescan() {
    setScanning(true);
    try {
      const s = await api.scanLocalApps();
      setScan(s);
      void api.getAppIcons().then(setIcons).catch(() => {});
      void runSilentAppUpdatesCheck(false);
      showToast("ok", `已刷新软件列表（${s.summary.actuallyUsed} 款常用软件 · ${s.summary.durationMs}ms）`);
    } catch (e: unknown) {
      showToast("err", `刷新列表失败: ${String(e)}`);
    } finally {
      setScanning(false);
    }
  }

  async function handleSyncNow() {
    setSyncing(true);
    try {
      const st = await api.syncNow();
      const m = await api.listSyncedMachines();
      setMachines(m);
      showToast(st.success ? "ok" : "err", st.message);
    } catch (e: unknown) {
      showToast("err", String(e));
    } finally {
      setSyncing(false);
    }
  }

  async function handleCompare(machineId: string) {
    setSelectedRemote(machineId);
    if (!machineId) {
      setDiff(null);
      return;
    }
    try {
      const d = await api.compareWithMachine(machineId);
      setDiff(d);
    } catch (e: unknown) {
      showToast("err", `对比失败: ${String(e)}`);
    }
  }

  async function handleCreateDemo() {
    try {
      const m = await api.createDemoMachine();
      setMachines(m);
      const demo = m.find((x) => x.machineId === "demo-office-pc");
      if (demo) {
        await handleCompare(demo.machineId);
        setStage("sync");
        showToast("ok", "已载入示例「公司电脑」差异清单");
      }
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handlePairedSuccess(res: PeerConnectResult) {
    showToast("ok", res.message);
    const [m, mergedIcons] = await Promise.all([
      api.listSyncedMachines(),
      api.getAppIcons(),
    ]);
    setMachines(m);
    setIcons(mergedIcons);
    await handleCompare(res.machineId);
    setStage("sync");
  }

  async function handleIdentify(app: AppEntry) {
    setIdentifyingId(app.appId);
    try {
      const res = await api.identifyAppWithAI(app.appId);
      setScan(await api.getLastScan());
      showToast(
        res.safetyLevel === "red" ? "err" : "ok",
        `已识别：${res.wingetId || res.githubRepo || res.homepageUrl || "建议保留私有兜底包"}`
      );
    } catch (e: unknown) {
      showToast("err", String(e));
    } finally {
      setIdentifyingId(null);
    }
  }

  async function handleStartBatchIdentify() {
    try {
      const st = await api.startBatchIdentify(0);
      setBatchAI(st);
      showToast("ok", `正在后台识别 ${st.total} 款软件来源（识别结果将永久保存）...`);
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handleCancelBatchIdentify() {
    try {
      const st = await api.cancelBatchIdentify();
      setBatchAI(st);
      showToast("ok", "已手动停止批量 AI 识别（已识别的来源已保存）");
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handleSaveManualSource(
    app: AppEntry,
    fields: {
      githubRepo: string;
      wingetId: string;
      homepageUrl: string;
      downloadPageUrl: string;
      shareCode: string;
    }
  ) {
    try {
      const updated = await api.updateAppSource(
        app.appId,
        fields.githubRepo,
        fields.wingetId,
        fields.homepageUrl,
        fields.downloadPageUrl,
        fields.shareCode
      );
      setScan(updated);
      showToast("ok", `已永久保存「${app.displayName}」的来源档案`);
    } catch (e: unknown) {
      showToast("err", String(e));
      throw e;
    }
  }

  async function handleToggleCustomLock(app: AppEntry) {
    try {
      setScan(await api.toggleCustomLock(app.appId, !app.customLocked));
      showToast("ok", !app.customLocked ? `已锁定「${app.displayName}」为自定义来源` : `已解除「${app.displayName}」锁定`);
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handleBackupToVault(app: AppEntry) {
    setBackingUpId(app.appId);
    try {
      const asset = await api.backupAppToPrivateVault(app.appId);
      setScan(await api.getLastScan());
      showToast("ok", `已上传私有兜底包（${(asset.sizeBytes / 1024 / 1024).toFixed(1)} MB）`);
    } catch (e: unknown) {
      showToast("err", String(e));
    } finally {
      setBackingUpId(null);
    }
  }

  async function handleCancelInstall() {
    try {
      const next = await api.cancelInstallBatch();
      setInstallBatch(next);
      showToast("ok", "已手动停止当前安装 / 升级任务");
    } catch (e: unknown) {
      showToast("err", e instanceof Error ? e.message : String(e));
    }
  }

  async function handleUpgradeLocal(app: AppEntry) {
    if (installBatch?.running) {
      setShowInstallModal(true);
      const already = installBatch.tasks.find((t) => t.appId === app.appId);
      if (!already) {
        const curName = installBatch.tasks[0]?.displayName || "其他软件";
        showToast("ok", `正在处理「${curName}」，已为你打开实时进度`);
      }
      return;
    }
    try {
      const st = await api.upgradeLocalApp(app.appId);
      setInstallBatch(st);
      setShowInstallModal(true);
    } catch (e: unknown) {
      const msg = formatErr(e);
      if (msg.includes("正在运行")) {
        try {
          const cur = await api.getInstallBatchState();
          setInstallBatch(cur);
          setShowInstallModal(true);
        } catch {
          // ignore
        }
      }
      showToast("err", msg);
    }
  }

  async function handleInstallSingleDiffItem(item: DiffItem) {
    if (!selectedRemote) return;
    if (installBatch?.running) {
      setShowInstallModal(true);
      return;
    }
    try {
      const st = await api.startBatchInstall(selectedRemote, [item.appId]);
      setInstallBatch(st);
      setShowInstallModal(true);
    } catch (e: unknown) {
      showToast("err", e instanceof Error ? e.message : String(e));
    }
  }

  async function handleConfirmBatchInstall() {
    if (!confirmModalItems || !selectedRemote) return;
    const ids = confirmModalItems.map((x) => x.appId);
    setConfirmModalItems(null);
    try {
      const st = await api.startBatchInstall(selectedRemote, ids);
      setInstallBatch(st);
      setShowInstallModal(true);
    } catch (e: unknown) {
      showToast("err", e instanceof Error ? e.message : String(e));
    }
  }

  async function persistConfig(): Promise<PublicConfig> {
    const updated = await api.saveConfig({
      machineName: formMachineName,
      syncRepoUrl: formRepoUrl,
      portableDirs: formPortableDirs.split(/\r?\n/).map((x) => x.trim()).filter(Boolean),
      extraDownloadDirs: formExtraDownloadDirs.split(/\r?\n/).map((x) => x.trim()).filter(Boolean),
      enableCloudLinkClip: formCloudClip,
      minimizeToTrayOnClose: formMinToTray,
      activeAiProvider: formAIProvider,
      apiPresetId: formPresetId,
      openaiBaseUrl: formBaseUrl,
      openaiModel: formModel,
      customCliCmd: formCustomCmd,
      customCliArgs: formCustomArgs,
      apiKey: formApiKey || undefined,
      githubToken: formGitHubToken || undefined,
    });
    applyConfig(updated);
    setProviders(await api.probeAIProviders());
    return updated;
  }

  async function handleSaveConfig(e: React.FormEvent) {
    e.preventDefault();
    setSavingCfg(true);
    try {
      await persistConfig();
      showToast("ok", "偏好设置已保存");
    } catch (err: unknown) {
      showToast("err", String(err));
    } finally {
      setSavingCfg(false);
    }
  }

  async function handleSaveAndTestConnection() {
    setTestingConn(true);
    setConnResult(null);
    try {
      const updated = await persistConfig();
      const res = await api.testAIConnection(updated.activeAiProvider);
      setConnResult(res);
      showToast(res.success ? "ok" : "err", res.message);
    } catch (err: unknown) {
      showToast("err", String(err));
    } finally {
      setTestingConn(false);
    }
  }

  async function handleReprobeProviders() {
    setReprobingProviders(true);
    try {
      const next = await api.probeAIProviders();
      setProviders(next);
      const readyCount = next.filter((x) => x.category === "cli" && x.available).length;
      showToast("ok", `已重新检测本地 Agent CLI，当前可用 ${readyCount} 个`);
    } catch (err: unknown) {
      showToast("err", String(err));
    } finally {
      setReprobingProviders(false);
    }
  }

  async function handleInstallCLI(kind: ProviderKind) {
    setInstallingCLI(kind);
    setCliInstallRes(null);
    setConnResult(null);
    try {
      const res = await api.installAgentCLI(kind);
      setCliInstallRes(res);
      const next = await api.probeAIProviders();
      setProviders(next);
      if (res.success) {
        setFormAIProvider(kind);
        showToast("ok", res.message);
      } else {
        showToast("err", res.message);
      }
    } catch (err: unknown) {
      showToast("err", String(err));
    } finally {
      setInstallingCLI(null);
    }
  }

  async function handleInstallNodeJS() {
    setInstallingCLI("nodejs");
    try {
      const res = await api.installNodeJSLTS();
      setCliInstallRes(res);
      setProviders(await api.probeAIProviders());
      showToast(res.success ? "ok" : "err", res.message);
    } catch (err: unknown) {
      showToast("err", String(err));
    } finally {
      setInstallingCLI(null);
    }
  }

  async function handleLaunchCLILogin(kind: ProviderKind) {
    try {
      await api.launchAgentCLILogin(kind);
      showToast("ok", "已打开终端登录向导，完成授权后点击「保存并测试连接」即可");
    } catch (err: unknown) {
      showToast("err", String(err));
    }
  }

  async function handleCheckSelfUpdate(openModalOnResult = true) {
    setCheckingSelfUpdate(true);
    try {
      const info = await api.checkAppSelfUpdate();
      setSelfUpdateInfo(info);
      setSelfUpdateState(await api.getAppSelfUpdateState());
      if (openModalOnResult) {
        setShowSelfUpdateModal(true);
      }
      if (info.hasUpdate) {
        showToast("ok", `发现 AppSync 客户端新版 v${info.latestVersion}`);
      } else if (openModalOnResult) {
        showToast("ok", `AppSync 已是最新版（v${info.currentVersion}）`);
      }
    } catch (err: unknown) {
      const msg = formatErr(err);
      const st = await api.getAppSelfUpdateState().catch(() => null);
      if (st?.info) {
        setSelfUpdateInfo(st.info);
      }
      setSelfUpdateState(
        st && st.stage === "error"
          ? st
          : {
              stage: "error",
              progress: 0,
              message: msg,
              downloaded: 0,
              totalBytes: 0,
              error: msg,
              info: selfUpdateInfo || {
                currentVersion: appVersion,
                latestVersion: "",
                hasUpdate: false,
                releaseUrl: "https://github.com/c-mikey/appsync/releases",
                checkedAt: new Date().toISOString(),
              },
            }
      );
      if (openModalOnResult) {
        setShowSelfUpdateModal(true);
      } else {
        showToast("err", msg);
      }
    } finally {
      setCheckingSelfUpdate(false);
    }
  }

  async function handleStartSelfUpdate() {
    try {
      const st = await api.startAppSelfUpdate();
      setSelfUpdateState(st);
    } catch (err: unknown) {
      const msg = formatErr(err);
      setSelfUpdateState({
        stage: "error",
        progress: 0,
        message: msg,
        downloaded: 0,
        totalBytes: 0,
        error: msg,
        info: selfUpdateInfo || undefined,
      });
      showToast("err", msg);
    }
  }

  // Omnibox submit: if text looks like a pairing code, pair directly!
  async function handleOmniSubmit(e: React.FormEvent) {
    e.preventDefault();
    const val = omniText.trim();
    if (!val) return;
    const isPairCode =
      val.startsWith("APPSYNC-LAN:") || /^\d{4}-[a-z]+-[a-z]+$/i.test(val);
    if (isPairCode) {
      try {
        const res = await api.connectByPairCode(val, "");
        setOmniText("");
        await handlePairedSuccess(res);
      } catch (err: unknown) {
        showToast("err", String(err));
      }
    } else {
      setStage("apps");
    }
  }

  function handleCopy(label: string, text: string) {
    if (!text) return;
    void navigator.clipboard.writeText(text);
    showToast("ok", `已复制${label}`);
  }

  const filteredApps = useMemo(() => {
    if (!scan) return [];
    const q = omniText.trim().toLowerCase();
    return scan.manifest.apps.filter((a) => {
      if (onlyUsed && !a.actuallyUsed) return false;
      if (kindFilter === "upgradable") {
        const upd = updatesRes?.results?.[a.appId];
        if (!upd?.hasUpdate || a.customLocked) return false;
      } else if (kindFilter !== "all" && a.installKind !== kindFilter) {
        return false;
      }
      if (!q) return true;
      return (
        a.displayName.toLowerCase().includes(q) ||
        (a.publisher || "").toLowerCase().includes(q) ||
        (a.source.githubRepo || "").toLowerCase().includes(q) ||
        (a.source.shareCode || "").toLowerCase().includes(q) ||
        (a.exeName || "").toLowerCase().includes(q)
      );
    });
  }, [scan, omniText, onlyUsed, kindFilter, updatesRes]);

  const activeRemoteMachine = useMemo(
    () => machines.find((m) => m.machineId === selectedRemote) || null,
    [machines, selectedRemote]
  );

  const actionableDiffItems = useMemo(() => {
    if (!diff) return [];
    return diff.items.filter(
      (i) => i.status === "missing_on_local" || i.status === "outdated_local"
    );
  }, [diff]);

  const filteredDiffItems = useMemo(() => {
    if (!diff) return [];
    switch (syncFilter) {
      case "actionable":
        return diff.items.filter(
          (i) => i.status === "missing_on_local" || i.status === "outdated_local"
        );
      case "missing":
        return diff.items.filter((i) => i.status === "missing_on_local");
      case "outdated":
        return diff.items.filter((i) => i.status === "outdated_local");
      case "synced":
        return diff.items.filter((i) => i.status === "synced");
      case "local_only":
        return diff.items.filter((i) => i.status === "local_only");
      default:
        return diff.items;
    }
  }, [diff, syncFilter]);

  const quickLookApp = useMemo(
    () => scan?.manifest.apps.find((a) => a.appId === quickLookAppId) || null,
    [scan, quickLookAppId]
  );

  const remoteMachines = machines.filter((m) => !m.isCurrent);
  const activeProviderHealth = providers.find((p) => p.kind === cfg?.activeAiProvider);
  const aiReady = Boolean(connResult?.success || activeProviderHealth?.available);
  const pendingAICount = scan ? scan.summary.tier2CluesCount + scan.summary.tier3Count : 0;

  return (
    <div
      className={`relative flex h-screen w-screen flex-col overflow-hidden ${
        isMaximized ? "rounded-none border-0" : "rounded-[16px] border"
      }`}
      style={{
        background: "var(--bg-canvas)",
        color: "var(--ink-primary)",
        borderColor: isMaximized ? "transparent" : "var(--border-strong)",
      }}
    >
      {/* ================= 1. 顶部 Apple Continuity 一体化无边框桥接栏 ================= */}
      <header
        onDoubleClick={(e) => {
          if ((e.target as HTMLElement).closest(".wails-no-drag")) return;
          void handleToggleMaximize();
        }}
        className={`wails-drag flex h-[54px] shrink-0 items-center justify-between border-b pr-3 ${
          isMac ? "pl-20" : "pl-5"
        }`}
        style={{
          background: "var(--bg-glass)",
          backdropFilter: "blur(18px)",
          borderColor: "var(--border-hairline)",
        }}
      >
        {/* Brand with custom bespoke AppSync icon + Self-Update badge (only shown when client update exists) */}
        <div className="flex items-center gap-2.5">
          <img
            src={appIconImg}
            alt="AppSync"
            className="h-7 w-7 shrink-0 rounded-[7px] select-none"
            style={{ filter: "drop-shadow(0 1px 3px rgba(16, 19, 27, 0.22))" }}
            draggable={false}
          />
          <span className="text-[14px] font-semibold tracking-tight">AppSync</span>
          {selfUpdateInfo?.hasUpdate && (
            <button
              onClick={() => setShowSelfUpdateModal(true)}
              className="wails-no-drag apple-press inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-[10.5px] font-semibold"
              style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
              title={`发现 AppSync 客户端新版 v${selfUpdateInfo.latestVersion}，点击查看更新内容并一键重启升级`}
            >
              <span className="h-1.5 w-1.5 rounded-full" style={{ background: "var(--accent)" }} />
              新版 v{selfUpdateInfo.latestVersion}
            </button>
          )}
        </div>

        {/* Center Continuity Bridge Pill (Custom Apple Frosted Popover — No Native <select>) */}
        <div
          ref={deviceMenuRef}
          className="wails-no-drag apple-surface relative flex items-center gap-2 rounded-full py-1 pl-3.5 pr-1.5 text-xs"
        >
          <span className="inline-flex items-center gap-1.5 font-semibold">
            <Monitor className="h-3.5 w-3.5" style={{ color: "var(--ink-secondary)" }} />
            <span className="max-w-[120px] truncate">{cfg?.machineName || "本机"}</span>
          </span>
          <ArrowLeftRight className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--ink-muted)" }} />
          {remoteMachines.length > 0 ? (
            <>
              <button
                type="button"
                onClick={() => setDeviceMenuOpen((o) => !o)}
                className="apple-press inline-flex items-center gap-2 rounded-full px-3 py-1 text-xs font-semibold transition"
                style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                title="切换对比设备或配对新电脑"
              >
                <span className="max-w-[160px] truncate">
                  {activeRemoteMachine
                    ? `${activeRemoteMachine.machineName} · ${activeRemoteMachine.appCount}`
                    : "选择已连设备"}
                </span>
                <ChevronDown
                  className={`h-3.5 w-3.5 shrink-0 transition-transform duration-150 ${
                    deviceMenuOpen ? "rotate-180" : ""
                  }`}
                />
              </button>

              {deviceMenuOpen && (
                <div
                  className="apple-glass animate-quicklook absolute left-1/2 top-[calc(100%+8px)] z-50 w-64 -translate-x-1/2 overflow-hidden rounded-[16px] p-1.5 shadow-xl"
                >
                  <div
                    className="px-2.5 py-1.5 text-[10.5px] font-semibold uppercase tracking-wide"
                    style={{ color: "var(--ink-muted)" }}
                  >
                    已连接设备（{remoteMachines.length}）
                  </div>
                  <div className="space-y-0.5">
                    {remoteMachines.map((m) => {
                      const active = m.machineId === selectedRemote;
                      return (
                        <button
                          key={m.machineId}
                          type="button"
                          onClick={() => {
                            setDeviceMenuOpen(false);
                            void handleCompare(m.machineId);
                            setStage("sync");
                          }}
                          className="flex w-full items-center justify-between gap-2 rounded-[10px] px-2.5 py-2 text-left text-xs transition hover:bg-[var(--bg-hover)]"
                          style={{
                            background: active ? "var(--accent-soft)" : "transparent",
                            color: active ? "var(--accent)" : "var(--ink-primary)",
                          }}
                        >
                          <span className="flex min-w-0 items-center gap-2 font-medium">
                            <Laptop className="h-3.5 w-3.5 shrink-0 opacity-80" />
                            <span className="truncate">{m.machineName}</span>
                          </span>
                          <span className="flex shrink-0 items-center gap-1.5">
                            <span
                              className="rounded-full px-1.5 py-0.5 font-mono text-[10px]"
                              style={{
                                background: active ? "var(--bg-surface)" : "var(--bg-surface-alt)",
                                color: active ? "var(--accent)" : "var(--ink-secondary)",
                              }}
                            >
                              {m.appCount}
                            </span>
                            {active && <Check className="h-3.5 w-3.5" />}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                  <div
                    className="my-1.5 border-t"
                    style={{ borderColor: "var(--border-hairline)" }}
                  />
                  <button
                    type="button"
                    onClick={() => {
                      setDeviceMenuOpen(false);
                      setShowPeerSheet(true);
                    }}
                    className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-2 text-left text-xs font-semibold transition hover:bg-[var(--bg-hover)]"
                    style={{ color: "var(--accent)" }}
                  >
                    <Plus className="h-3.5 w-3.5" />
                    配对新电脑...
                  </button>
                </div>
              )}
            </>
          ) : (
            <button
              onClick={() => setShowPeerSheet(true)}
              className="apple-press inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-xs font-semibold"
              style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
            >
              <Laptop className="h-3.5 w-3.5" />
              配对另一台电脑
            </button>
          )}
        </div>

        {/* Right Controls: Live AI Dot + Theme + Settings + Seamless Window Controls */}
        <div className="wails-no-drag flex items-center gap-1.5">
          <button
            onClick={() => setShowSettings(true)}
            className="apple-press inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11.5px] font-medium"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            title="点击查看或测试 AI 后台引擎"
          >
            <span
              className="h-2 w-2 rounded-full"
              style={{
                background: connResult?.success
                  ? "var(--ok)"
                  : activeProviderHealth?.available
                  ? "var(--accent)"
                  : "var(--warn)",
              }}
            />
            <span>
              {connResult?.success
                ? `AI ${connResult.latencyMs}ms`
                : activeProviderHealth?.available
                ? "AI 就绪"
                : "配置 AI"}
            </span>
          </button>

          <button
            onClick={() => setShowGuide(true)}
            className="apple-press rounded-full p-2"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            title="产品说明与新手指引"
          >
            <HelpCircle className="h-3.5 w-3.5" />
          </button>

          <button
            onClick={() => setDark((d) => !d)}
            className="apple-press rounded-full p-2"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            title={dark ? "切换到苹果浅色模式" : "切换到暗夜模式"}
          >
            {dark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </button>

          <button
            onClick={() => setShowSettings(true)}
            className="apple-press relative rounded-full p-2"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
            title={
              selfUpdateInfo?.hasUpdate
                ? `偏好设置（发现客户端新版 v${selfUpdateInfo.latestVersion}）`
                : "偏好设置与客户端更新"
            }
          >
            <Settings className="h-3.5 w-3.5" />
            {selfUpdateInfo?.hasUpdate && (
              <span
                className="absolute right-1 top-1 h-2 w-2 rounded-full ring-2 ring-[var(--bg-surface)]"
                style={{ background: "var(--accent)" }}
              />
            )}
          </button>

          {!isMac && (
            <>
              <div
                className="mx-1 h-4 w-px"
                style={{ background: "var(--border-strong)" }}
              />

              <button
                onClick={() => void Window.Minimise().catch(() => {})}
                className="apple-press flex h-7 w-7 items-center justify-center rounded-full transition hover:bg-black/[0.06] dark:hover:bg-white/[0.09]"
                style={{ color: "var(--ink-secondary)" }}
                title="最小化"
              >
                <Minus className="h-3.5 w-3.5" />
              </button>
              <button
                onClick={() => void handleToggleMaximize()}
                className="apple-press flex h-7 w-7 items-center justify-center rounded-full transition hover:bg-black/[0.06] dark:hover:bg-white/[0.09]"
                style={{ color: "var(--ink-secondary)" }}
                title={isMaximized ? "还原窗口" : "最大化"}
              >
                {isMaximized ? <Copy className="h-3 w-3" /> : <Square className="h-3 w-3" />}
              </button>
              <button
                onClick={() => void Window.Close().catch(() => {})}
                className="apple-press flex h-7 w-7 items-center justify-center rounded-full transition hover:bg-[#ff3b30] hover:text-white"
                style={{ color: "var(--ink-secondary)" }}
                title={cfg?.minimizeToTrayOnClose ? "最小化到托盘" : "关闭窗口"}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </>
          )}
        </div>
      </header>

      {/* Subtle Floating Toast (Supports up to 2 lines cleanly — never clips mid-sentence) */}
      {toast && (
        <div
          className="apple-glass animate-quicklook fixed right-6 top-16 z-50 flex max-w-md items-start gap-2 rounded-[16px] px-4 py-2.5 text-xs font-medium leading-snug"
          style={{
            color: toast.type === "ok" ? "var(--ink-primary)" : "var(--danger)",
          }}
        >
          {toast.type === "ok" ? (
            <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" style={{ color: "var(--ok)" }} />
          ) : (
            <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0" style={{ color: "var(--danger)" }} />
          )}
          <span className="line-clamp-2 break-words">{toast.text}</span>
        </div>
      )}

      {/* ================= 2. 居中留白主舞台（极简双行冻结工作区 + 纯净无遮挡列表） ================= */}
      <main className="flex-1 overflow-auto pb-10">
        {/* 冻结常驻工作区：第 1 行主导航与搜索 + 第 2 行当前视图专属工具栏 */}
        <div
          className="sticky top-0 z-20 border-b backdrop-blur-xl"
          style={{
            background: "color-mix(in srgb, var(--bg-canvas) 88%, transparent)",
            borderColor: "var(--border-hairline)",
          }}
        >
          <div className="mx-auto max-w-[960px] space-y-2.5 px-6 py-3">
            {/* Row 1: Primary Segmented Switcher + Inline Search / Quick-Pair Box */}
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div
                className="inline-flex rounded-[11px] p-1 text-xs font-semibold"
                style={{ background: "var(--bg-surface-alt)" }}
              >
                {(
                  [
                    ["sync", "跨机对比", actionableDiffItems.length > 0 ? actionableDiffItems.length : undefined],
                    ["apps", "我的软件", scan?.summary.actuallyUsed],
                    ["watcher", "动态记账", undefined],
                  ] as const
                ).map(([key, label, count]) => {
                  const active = stage === key;
                  return (
                    <button
                      key={key}
                      onClick={() => setStage(key)}
                      className="apple-press inline-flex items-center gap-1.5 rounded-[8px] px-4 py-1.5"
                      style={{
                        background: active ? "var(--bg-surface)" : "transparent",
                        color: active ? "var(--ink-primary)" : "var(--ink-secondary)",
                        boxShadow: active ? "var(--shadow-card)" : "none",
                      }}
                    >
                      <span>{label}</span>
                      {count !== undefined && count > 0 && (
                        <span
                          className="rounded-full px-1.5 py-0.2 font-mono text-[10px]"
                          style={{
                            background: active ? "var(--accent-soft)" : "transparent",
                            color: active ? "var(--accent)" : "var(--ink-muted)",
                          }}
                        >
                          {count}
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>

              {/* Search & Quick-Pair Omnibox (Moved up from bottom so list rows are never blocked) */}
              <form
                onSubmit={handleOmniSubmit}
                className="flex w-full max-w-[320px] items-center gap-2 rounded-full border px-3 py-1.5 transition focus-within:border-[var(--accent)]"
                style={{
                  background: "var(--bg-surface)",
                  borderColor: "var(--border-hairline)",
                }}
              >
                <Search className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--ink-muted)" }} />
                <input
                  ref={omniRef}
                  value={omniText}
                  onChange={(e) => {
                    setOmniText(e.target.value);
                    if (e.target.value && stage !== "apps" && !e.target.value.startsWith("APPSYNC-LAN:")) {
                      setStage("apps");
                    }
                  }}
                  placeholder="搜软件 · 粘贴配对码回车直连..."
                  className="min-w-0 flex-1 bg-transparent text-xs outline-none placeholder:text-[var(--ink-muted)]"
                  style={{ color: "var(--ink-primary)" }}
                />
                {omniText ? (
                  <button
                    type="button"
                    onClick={() => setOmniText("")}
                    className="rounded-full px-1 text-[11px]"
                    style={{ color: "var(--ink-muted)" }}
                    aria-label="清空搜索"
                  >
                    ✕
                  </button>
                ) : (
                  <kbd
                    className="hidden rounded px-1.5 py-0.5 font-mono text-[10px] sm:inline-block"
                    style={{ background: "var(--bg-surface-alt)", color: "var(--ink-muted)" }}
                  >
                    Ctrl K
                  </kbd>
                )}
              </form>
            </div>

            {/* Row 2 (Frozen): Contextual List Header Bar for "我的软件" */}
            {stage === "apps" && (
              <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5 text-xs">
                <div className="flex flex-wrap items-center gap-1.5">
                  {(
                    [
                      ["all", "全部"],
                      ["installer", "安装版"],
                      ["portable", "绿色免安装"],
                      ["msix", "Store"],
                    ] as const
                  ).map(([k, label]) => (
                    <button
                      key={k}
                      onClick={() => setKindFilter(k)}
                      className="apple-press rounded-full px-3 py-1 font-medium"
                      style={{
                        background: kindFilter === k ? "var(--ink-primary)" : "transparent",
                        color: kindFilter === k ? "var(--bg-surface)" : "var(--ink-secondary)",
                      }}
                    >
                      {label}
                    </button>
                  ))}

                  {/* 仅当后台静默检测发现可升级软件时，克制亮出「可升级」筛选胶囊，彻底取代杂乱的手动检查按钮 */}
                  {updatesRes && updatesRes.updatesFound > 0 && (
                    <button
                      onClick={() =>
                        setKindFilter((cur) => (cur === "upgradable" ? "all" : "upgradable"))
                      }
                      className="apple-press inline-flex items-center gap-1 rounded-full px-3 py-1 font-semibold"
                      style={{
                        background: kindFilter === "upgradable" ? "var(--warn)" : "var(--warn-soft)",
                        color: kindFilter === "upgradable" ? "#fff" : "var(--warn)",
                      }}
                      title="后台已静默检测到官方新版，点击筛选可升级软件"
                    >
                      <span
                        className="h-1.5 w-1.5 rounded-full"
                        style={{
                          background: kindFilter === "upgradable" ? "#fff" : "var(--warn)",
                        }}
                      />
                      可升级 {updatesRes.updatesFound}
                    </button>
                  )}

                  <span
                    className="mx-1 h-3.5 w-px"
                    style={{ background: "var(--border-strong)" }}
                  />

                  <button
                    type="button"
                    onClick={() => setOnlyUsed((v) => !v)}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11.5px] font-medium"
                    style={{
                      background: onlyUsed ? "var(--accent-soft)" : "transparent",
                      borderColor: onlyUsed ? "transparent" : "var(--border-hairline)",
                      color: onlyUsed ? "var(--accent)" : "var(--ink-secondary)",
                    }}
                    title={onlyUsed ? "当前仅展示真正在用的软件，点击查看全部扫描项" : "当前显示全部项，点击仅看常用"}
                  >
                    <span
                      className="h-1.5 w-1.5 rounded-full"
                      style={{ background: onlyUsed ? "var(--accent)" : "var(--ink-muted)" }}
                    />
                    仅看常用 · {filteredApps.length}
                  </button>
                </div>

                {/* Right of Software List Header: AI Source Fill + Refresh List + View Mode */}
                <div className="flex items-center gap-2">
                  {pendingAICount > 0 && (
                    <button
                      onClick={handleStartBatchIdentify}
                      disabled={Boolean(batchAI?.running)}
                      className="apple-press inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-xs font-semibold disabled:opacity-50"
                      style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                    >
                      {batchAI?.running ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Sparkles className="h-3.5 w-3.5" />
                      )}
                      {batchAI?.running
                        ? `识别中 ${batchAI.completed}/${batchAI.total}`
                        : `补齐 ${pendingAICount} 款来源`}
                    </button>
                  )}

                  <button
                    onClick={handleRescan}
                    disabled={scanning}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium disabled:opacity-50"
                    style={{
                      background: "var(--bg-surface)",
                      borderColor: "var(--border-hairline)",
                      color: "var(--ink-secondary)",
                    }}
                    title="重新扫描本机已安装与免安装软件，更新当前列表"
                  >
                    <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
                    {scanning ? "刷新中..." : "刷新列表"}
                  </button>

                  <div
                    className="inline-flex rounded-[9px] p-0.5"
                    style={{ background: "var(--bg-surface-alt)" }}
                  >
                    <button
                      onClick={() => setAppsLayout("list")}
                      className="rounded-[7px] p-1.5"
                      style={{
                        background: appsLayout === "list" ? "var(--bg-surface)" : "transparent",
                        color: appsLayout === "list" ? "var(--ink-primary)" : "var(--ink-muted)",
                      }}
                      title="清爽列表视图"
                    >
                      <List className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() => setAppsLayout("grid")}
                      className="rounded-[7px] p-1.5"
                      style={{
                        background: appsLayout === "grid" ? "var(--bg-surface)" : "transparent",
                        color: appsLayout === "grid" ? "var(--ink-primary)" : "var(--ink-muted)",
                      }}
                      title="精工画廊视图"
                    >
                      <LayoutGrid className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              </div>
            )}

            {/* Row 2 (Frozen): Clickable Diff Filter Pills for "跨机对比" */}
            {stage === "sync" && (
              <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5 text-xs">
                <div className="flex flex-wrap items-center gap-1.5">
                  {diff ? (
                    (
                      [
                        ["actionable", "待补装", diff.missingCount + diff.outdatedCount, "var(--accent)"],
                        ["missing", "本机缺失", diff.missingCount, "var(--accent)"],
                        ["outdated", "本机较旧", diff.outdatedCount, "var(--warn)"],
                        ["synced", "已对齐", diff.syncedCount, "var(--ok)"],
                        ["local_only", "本机独有", diff.localOnlyCount, "var(--ink-secondary)"],
                      ] as const
                    ).map(([key, label, count, dotColor]) => {
                      const active = syncFilter === key;
                      return (
                        <button
                          key={key}
                          type="button"
                          onClick={() => setSyncFilter(key)}
                          className="apple-press inline-flex items-center gap-1.5 rounded-full px-3 py-1 font-medium"
                          style={{
                            background: active ? "var(--ink-primary)" : "transparent",
                            color: active ? "var(--bg-surface)" : "var(--ink-secondary)",
                          }}
                        >
                          <span>{label}</span>
                          <span
                            className="font-mono text-[11px] font-semibold"
                            style={{ color: active ? "var(--bg-surface)" : dotColor }}
                          >
                            {count}
                          </span>
                        </button>
                      );
                    })
                  ) : (
                    <span style={{ color: "var(--ink-secondary)" }}>
                      连接另一台电脑后，可在此对比并补装本机缺少的软件
                    </span>
                  )}
                </div>

                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setShowPeerSheet(true)}
                    className="apple-press inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium"
                    style={{
                      background: "var(--bg-surface)",
                      borderColor: "var(--border-hairline)",
                      color: "var(--ink-primary)",
                    }}
                  >
                    <KeyRound className="h-3.5 w-3.5" />
                    配对码
                  </button>

                  {cfg?.syncRepoUrl && (
                    <button
                      type="button"
                      onClick={handleSyncNow}
                      disabled={syncing}
                      className="apple-press inline-flex items-center gap-1.5 rounded-full px-3.5 py-1 text-xs font-semibold disabled:opacity-50"
                      style={{ background: "var(--ink-primary)", color: "var(--bg-surface)" }}
                    >
                      {syncing ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <CloudUpload className="h-3.5 w-3.5" />
                      )}
                      同步云仓
                    </button>
                  )}

                  {selectedRemote && (
                    <button
                      type="button"
                      onClick={async () => {
                        await handleCompare(selectedRemote);
                        showToast("ok", "已刷新双机软件对比");
                      }}
                      className="apple-press inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium"
                      style={{
                        background: "var(--bg-surface)",
                        borderColor: "var(--border-hairline)",
                        color: "var(--ink-secondary)",
                      }}
                      title="若对方同在局域网将自动拉取最新实时清单，再重新比对"
                    >
                      <RefreshCw className="h-3.5 w-3.5" />
                      刷新对比
                    </button>
                  )}
                </div>
              </div>
            )}
          </div>
        </div>

        <div className="mx-auto max-w-[960px] px-6 pt-4">

          {/* 3-Step First-Principles Onboarding Strip (Auto-retires once user has connected a peer device) */}
          {showOnboarding && remoteMachines.length === 0 && stage !== "watcher" && (
            <div
              className="apple-surface mb-5 flex items-center justify-between rounded-[14px] px-4 py-2.5 text-xs"
            >
              <div className="flex flex-wrap items-center gap-5">
                <span className="inline-flex items-center gap-1.5 font-medium">
                  <span
                    className="flex h-4 w-4 items-center justify-center rounded-full text-[10px] font-bold text-white"
                    style={{ background: "var(--ok)" }}
                  >
                    1
                  </span>
                  已识别本机 {scan?.summary.actuallyUsed ?? 0} 款常用软件
                </span>
                <button
                  onClick={() => setShowSettings(true)}
                  className="inline-flex items-center gap-1.5 font-medium transition hover:opacity-80"
                  style={{ color: aiReady ? "var(--ink-primary)" : "var(--accent)" }}
                >
                  <span
                    className="flex h-4 w-4 items-center justify-center rounded-full text-[10px] font-bold text-white"
                    style={{ background: aiReady ? "var(--ok)" : "var(--accent)" }}
                  >
                    2
                  </span>
                  {aiReady ? "后台 AI 引擎已就绪" : "连接你的 AI 引擎（可选）"}
                </button>
                <button
                  onClick={() => setShowPeerSheet(true)}
                  className="inline-flex items-center gap-1.5 font-medium transition hover:opacity-80"
                  style={{ color: remoteMachines.length > 0 ? "var(--ink-primary)" : "var(--accent)" }}
                >
                  <span
                    className="flex h-4 w-4 items-center justify-center rounded-full text-[10px] font-bold text-white"
                    style={{ background: remoteMachines.length > 0 ? "var(--ok)" : "var(--accent)" }}
                  >
                    3
                  </span>
                  {remoteMachines.length > 0
                    ? `已连接 ${remoteMachines.length} 台设备`
                    : "用配对码连上另一台电脑 →"}
                </button>
              </div>
              <div className="flex items-center gap-3">
                <button
                  onClick={() => setShowGuide(true)}
                  className="font-medium hover:underline"
                  style={{ color: "var(--accent)" }}
                >
                  使用说明
                </button>
                <button
                  onClick={() => {
                    setShowOnboarding(false);
                    localStorage.setItem("appsync_strip_hidden", "1");
                  }}
                  className="text-xs opacity-45 hover:opacity-80"
                  aria-label="隐藏引导"
                >
                  ✕
                </button>
              </div>
            </div>
          )}

          {/* Live Install / Upgrade Activity Strip (always visible when running or recently finished) */}
          {installBatch && installBatch.tasks.length > 0 && !showInstallModal && (
            <div
              onClick={() => setShowInstallModal(true)}
              className="apple-surface mb-4 cursor-pointer rounded-[14px] px-4 py-3 text-xs transition hover:opacity-95"
            >
              <div className="flex items-center justify-between gap-3">
                <div className="flex min-w-0 items-center gap-2.5">
                  {installBatch.running ? (
                    <Loader2 className="h-4 w-4 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />
                  ) : installBatch.failed > 0 ? (
                    <ShieldAlert className="h-4 w-4 shrink-0" style={{ color: "var(--danger)" }} />
                  ) : (
                    <CheckCircle2 className="h-4 w-4 shrink-0" style={{ color: "var(--ok)" }} />
                  )}
                  <span className="truncate font-semibold">
                    {installBatch.running
                      ? `正在安装/升级：${installBatch.tasks.find((t) => t.status !== "done" && t.status !== "failed")?.displayName || installBatch.tasks[0].displayName}`
                      : installBatch.failed > 0
                      ? `安装/升级结束：成功 ${installBatch.succeeded} · 失败 ${installBatch.failed}`
                      : `安装/升级完成：${installBatch.tasks[0].displayName}${installBatch.tasks.length > 1 ? ` 等 ${installBatch.tasks.length} 款` : ""}`}
                  </span>
                  <span className="hidden truncate text-[11px] sm:inline" style={{ color: "var(--ink-secondary)" }}>
                    {installBatch.tasks.find((t) => t.status !== "done" && t.status !== "failed")?.message ||
                      installBatch.tasks[0]?.message}
                  </span>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  {installBatch.running && (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleCancelInstall();
                      }}
                      className="apple-press rounded-full px-2.5 py-0.5 text-[11px] font-semibold"
                      style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
                    >
                      停止
                    </button>
                  )}
                  <span
                    className="rounded-full px-2.5 py-0.5 text-[11px] font-semibold"
                    style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                  >
                    查看详情
                  </span>
                  {!installBatch.running && (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        setInstallBatch(null);
                      }}
                      className="text-[11px]"
                      style={{ color: "var(--ink-muted)" }}
                    >
                      收起
                    </button>
                  )}
                </div>
              </div>
              {installBatch.running && (
                <div
                  className="mt-2 h-1 w-full overflow-hidden rounded-full"
                  style={{ background: "var(--bg-surface-alt)" }}
                >
                  <div
                    className="h-full transition-all duration-300"
                    style={{
                      background: "var(--accent)",
                      width: `${Math.max(
                        6,
                        Math.round(
                          installBatch.tasks.reduce((acc, t) => acc + (t.progress || 0), 0) /
                            Math.max(1, installBatch.tasks.length)
                        )
                      )}%`,
                    }}
                  />
                </div>
              )}
            </div>
          )}

          {/* Batch AI live progress strip */}
          {batchAI && batchAI.total > 0 && stage === "apps" && (
            <div className="apple-surface mb-4 rounded-[14px] px-4 py-3 text-xs">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate font-medium">
                  {batchAI.running
                    ? `正在后台识别：${batchAI.currentApp || "..."}（${batchAI.completed}/${batchAI.total}）`
                    : `批量识别已结束：成功 ${batchAI.succeeded} 款（已永久保存）`}
                </span>
                {batchAI.running ? (
                  <button
                    onClick={() => void handleCancelBatchIdentify()}
                    className="apple-press shrink-0 rounded-full px-2.5 py-0.5 text-[11px] font-semibold"
                    style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
                  >
                    停止识别
                  </button>
                ) : (
                  <button
                    onClick={() => setBatchAI(null)}
                    style={{ color: "var(--ink-muted)" }}
                  >
                    收起
                  </button>
                )}
              </div>
              <div
                className="mt-2 h-1 w-full overflow-hidden rounded-full"
                style={{ background: "var(--bg-surface-alt)" }}
              >
                <div
                  className="h-full transition-all duration-300"
                  style={{
                    background: "var(--accent)",
                    width: `${Math.round((batchAI.completed / batchAI.total) * 100)}%`,
                  }}
                />
              </div>
            </div>
          )}

          {/* ============== VIEW A: 我的软件（清爽列表 / 精工画廊） ============== */}
          {stage === "apps" && (
            <div className="space-y-4">
              {/* LIST MODE (iOS Inset Grouped List) */}
              {appsLayout === "list" && (
                <div className="apple-surface overflow-hidden rounded-[16px]">
                  {filteredApps.map((app, idx) => {
                    const upd = updatesRes?.results?.[app.appId];
                    const activeTask = installBatch?.tasks.find((t) => t.appId === app.appId);
                    const isTaskBusy =
                      Boolean(activeTask) &&
                      activeTask!.status !== "done" &&
                      activeTask!.status !== "failed" &&
                      activeTask!.status !== "cancelled" &&
                      activeTask!.status !== "opened_browser";
                    const subtitle = isTaskBusy
                      ? activeTask!.message || "正在下载与校验安装包..."
                      : app.source.shareCode
                      ? `绿色/自定义 · 网盘提取码 ${app.source.shareCode}`
                      : app.source.githubRepo
                      ? `GitHub · ${app.source.githubRepo}`
                      : app.publisher || app.signerSubject || (app.installKind === "portable" ? "绿色免安装" : "已安装");

                    return (
                      <div
                        key={app.appId}
                        onClick={() => setQuickLookAppId(app.appId)}
                        className="flex cursor-pointer items-center justify-between gap-4 px-4 py-3 transition hover:bg-[var(--bg-hover)]"
                        style={{
                          borderBottom:
                            idx === filteredApps.length - 1
                              ? "none"
                              : "1px solid var(--border-hairline)",
                        }}
                      >
                        <div className="flex min-w-0 items-center gap-3.5">
                          <AppIcon name={app.displayName} iconDataUrl={icons[app.appId]} />
                          <div className="min-w-0">
                            <div className="truncate text-[13.5px] font-semibold tracking-tight">
                              {app.displayName}
                            </div>
                            <div
                              className="mt-0.5 truncate text-[11.5px]"
                              style={{ color: isTaskBusy ? "var(--accent)" : "var(--ink-secondary)" }}
                            >
                              {subtitle}
                            </div>
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-3">
                          {isTaskBusy ? (
                            <button
                              onClick={(e) => {
                                e.stopPropagation();
                                setShowInstallModal(true);
                              }}
                              className="apple-press inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-semibold"
                              style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                              title="点击查看升级实时进度"
                            >
                              <CircularProgress
                                progress={activeTask!.progress || 10}
                                size={18}
                              />
                              <span>{activeTask!.progress > 0 ? `${activeTask!.progress}%` : "升级中"}</span>
                            </button>
                          ) : upd?.hasUpdate && !app.customLocked ? (
                            <button
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleUpgradeLocal(app);
                              }}
                              className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold"
                              style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
                            >
                              升级 {upd.latestVersion}
                            </button>
                          ) : app.customLocked ? (
                            <span className="text-[11px] font-medium" style={{ color: "var(--warn)" }}>
                              已锁自定义
                            </span>
                          ) : app.backupAsset ? (
                            <span className="text-[11px] font-medium" style={{ color: "var(--ok)" }}>
                              已备兜底
                            </span>
                          ) : app.sourceStatus === "identified" ? (
                            <span className="h-2 w-2 rounded-full" style={{ background: "var(--ok)" }} title="来源已识别" />
                          ) : (
                            <span className="h-2 w-2 rounded-full" style={{ background: "var(--border-strong)" }} title="待识别" />
                          )}

                          <span
                            className="w-20 truncate text-right font-mono text-[11.5px]"
                            style={{ color: "var(--ink-muted)" }}
                          >
                            {app.version || "—"}
                          </span>
                          <ChevronRight className="h-4 w-4" style={{ color: "var(--ink-muted)" }} />
                        </div>
                      </div>
                    );
                  })}
                  {filteredApps.length === 0 && (
                    <div className="py-16 text-center text-xs" style={{ color: "var(--ink-muted)" }}>
                      {scanning ? "正在扫描本机软件..." : "没有匹配的软件"}
                    </div>
                  )}
                </div>
              )}

              {/* GALLERY GRID MODE (Apple Store Tactile Tiles) */}
              {appsLayout === "grid" && (
                <div className="grid grid-cols-4 gap-3.5">
                  {filteredApps.map((app) => {
                    const hasUpd = Boolean(updatesRes?.results?.[app.appId]?.hasUpdate && !app.customLocked);
                    return (
                      <button
                        key={app.appId}
                        onClick={() => setQuickLookAppId(app.appId)}
                        className="apple-surface apple-press relative flex flex-col items-center rounded-[18px] px-4 py-5 text-center transition hover:-translate-y-0.5"
                      >
                        {hasUpd && (
                          <span
                            className="absolute right-3.5 top-3.5 h-2 w-2 rounded-full"
                            style={{ background: "var(--warn)" }}
                            title="有新版本"
                          />
                        )}
                        <AppIcon name={app.displayName} iconDataUrl={icons[app.appId]} size="lg" />
                        <div className="mt-3 w-full truncate text-[13px] font-semibold tracking-tight">
                          {app.displayName}
                        </div>
                        <div
                          className="mt-0.5 w-full truncate font-mono text-[11px]"
                          style={{ color: "var(--ink-muted)" }}
                        >
                          {app.version || (app.installKind === "portable" ? "绿色版" : "已安装")}
                        </div>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* ============== VIEW B: 双机同步舞台（Continuity Diff） ============== */}
          {stage === "sync" && (
            <div className="space-y-4">
              {diff ? (
                <>
                  {/* Hero Action Card */}
                  <div
                    className="flex items-center justify-between rounded-[18px] px-5 py-4"
                    style={{ background: "var(--ink-primary)", color: "var(--bg-surface)" }}
                  >
                    <div>
                      <div className="text-[15px] font-semibold tracking-tight">
                        {actionableDiffItems.length > 0
                          ? `「${diff.remoteMachineName}」有 ${diff.missingCount} 款新软件，另有 ${diff.outdatedCount} 款可更新`
                          : `本机与「${diff.remoteMachineName}」的软件已完全一致`}
                      </div>
                      <div className="mt-0.5 text-xs opacity-70">
                        本机独有 {diff.localOnlyCount} 款 · 两机一致 {diff.syncedCount} 款 · 所有安装经安全门禁校验
                      </div>
                    </div>
                    {actionableDiffItems.length > 0 && (
                      <button
                        onClick={() => setConfirmModalItems(actionableDiffItems)}
                        className="apple-press shrink-0 rounded-full px-4 py-2 text-xs font-bold"
                        style={{ background: "var(--bg-surface)", color: "var(--ink-primary)" }}
                      >
                        一键装齐全部（{actionableDiffItems.length}）
                      </button>
                    )}
                  </div>

                  {/* Actionable Diff List with Honest Source Labels & Clickable Category Filtering */}
                  <div className="apple-surface overflow-hidden rounded-[16px]">
                    {filteredDiffItems.map((it, idx) => {
                      const src = it.remoteApp?.source || it.localApp?.source;
                      const activeTask = installBatch?.tasks.find((t) => t.appId === it.appId);
                      const isActionable =
                        it.status === "missing_on_local" || it.status === "outdated_local";

                      const hasDirectInstall = Boolean(
                        src?.githubRepo || src?.wingetId || it.remoteApp?.backupAsset
                      );
                      const hasWebLink = Boolean(
                        (src?.downloadPageUrl || src?.homepageUrl) &&
                          !/auto-updater|\/manifest/i.test(
                            src?.downloadPageUrl || src?.homepageUrl || ""
                          )
                      );
                      const actionLabel =
                        it.status === "outdated_local"
                          ? hasDirectInstall
                            ? "一键升级"
                            : hasWebLink
                            ? "去官网升级"
                            : "查源升级"
                          : hasDirectInstall
                          ? "一键安装"
                          : hasWebLink
                          ? "打开下载页"
                          : "查源安装";

                      const truthfulSubtitle = activeTask
                        ? activeTask.message
                        : it.status === "synced"
                        ? "两台电脑已对齐"
                        : it.status === "local_only"
                        ? "仅本机已安装"
                        : src?.githubRepo
                        ? `GitHub 直装 · ${src.githubRepo}`
                        : src?.wingetId
                        ? `Winget 官方源 · ${src.wingetId}`
                        : it.remoteApp?.backupAsset
                        ? "私有兜底包 · 一键还原"
                        : hasWebLink
                        ? `官网/来源页 · ${src?.downloadPageUrl || src?.homepageUrl}`
                        : "暂未识别下载源（点击后将先尝试 AI 现场查源）";

                      return (
                        <div
                          key={`${it.status}-${it.appId}`}
                          className="flex items-center justify-between gap-4 px-4 py-3.5"
                          style={{
                            borderBottom:
                              idx === filteredDiffItems.length - 1
                                ? "none"
                                : "1px solid var(--border-hairline)",
                          }}
                        >
                          <div className="flex min-w-0 items-center gap-3.5">
                            <AppIcon
                              name={it.displayName}
                              iconDataUrl={
                                icons[it.appId] ||
                                (it.remoteApp ? icons[it.remoteApp.appId] : undefined) ||
                                (it.localApp ? icons[it.localApp.appId] : undefined)
                              }
                            />
                            <div className="min-w-0">
                              <div className="flex items-center gap-2">
                                <span className="truncate text-[13.5px] font-semibold">
                                  {it.displayName}
                                </span>
                                {it.status === "missing_on_local" && (
                                  <span
                                    className="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-semibold"
                                    style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                                  >
                                    本机缺失
                                  </span>
                                )}
                                {it.status === "outdated_local" && (
                                  <span
                                    className="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-semibold"
                                    style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
                                  >
                                    可升级
                                  </span>
                                )}
                              </div>
                              <div className="mt-0.5 truncate text-[11.5px]" style={{ color: "var(--ink-secondary)" }}>
                                {truthfulSubtitle}
                              </div>
                            </div>
                          </div>

                          <div className="flex shrink-0 items-center gap-3">
                            <span className="font-mono text-[11px]" style={{ color: "var(--ink-muted)" }}>
                              {it.status === "outdated_local"
                                ? `${it.localVersion || "?"} → ${it.remoteVersion || "新版"}`
                                : it.remoteVersion || it.localVersion || ""}
                            </span>

                            {activeTask && activeTask.status !== "done" && activeTask.status !== "failed" && activeTask.status !== "opened_browser" && activeTask.status !== "cancelled" ? (
                              <CircularProgress progress={activeTask.progress} />
                            ) : activeTask?.status === "done" ? (
                              <span className="inline-flex items-center gap-1 text-xs font-semibold" style={{ color: "var(--ok)" }}>
                                <CheckCircle2 className="h-4 w-4" /> 已装好
                              </span>
                            ) : isActionable ? (
                              <button
                                onClick={() => handleInstallSingleDiffItem(it)}
                                className="apple-press rounded-full px-3.5 py-1.5 text-xs font-semibold"
                                style={{
                                  background: hasDirectInstall
                                    ? "var(--accent)"
                                    : hasWebLink
                                    ? "var(--accent-soft)"
                                    : "var(--bg-surface-alt)",
                                  color: hasDirectInstall
                                    ? "#fff"
                                    : hasWebLink
                                    ? "var(--accent)"
                                    : "var(--ink-secondary)",
                                }}
                              >
                                {actionLabel}
                              </button>
                            ) : (
                              <span className="text-xs" style={{ color: "var(--ink-muted)" }}>
                                {it.status === "synced" ? "已一致" : "本机独有"}
                              </span>
                            )}
                          </div>
                        </div>
                      );
                    })}
                    {filteredDiffItems.length === 0 && (
                      <div className="py-14 text-center text-xs" style={{ color: "var(--ink-muted)" }}>
                        当前分类下没有软件项
                      </div>
                    )}
                  </div>
                </>
              ) : (
                <div className="apple-surface flex flex-col items-center justify-center rounded-[20px] px-6 py-16 text-center">
                  <div
                    className="mb-3 flex h-12 w-12 items-center justify-center rounded-[14px]"
                    style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                  >
                    <ArrowLeftRight className="h-6 w-6" />
                  </div>
                  <h3 className="text-[16px] font-semibold">还没有连上另一台电脑</h3>
                  <p className="mt-1 max-w-sm text-xs leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                    点击下方「配对码」免服务器直接把两台电脑连起来，或者先载入一份示例清单体验双机同步效果。
                  </p>
                  <div className="mt-5 flex items-center gap-2.5">
                    <button
                      onClick={() => setShowPeerSheet(true)}
                      className="apple-press rounded-full px-5 py-2 text-xs font-semibold text-white"
                      style={{ background: "var(--accent)" }}
                    >
                      用配对码连接电脑
                    </button>
                    <button
                      onClick={handleCreateDemo}
                      className="apple-press rounded-full px-4 py-2 text-xs font-semibold"
                      style={{ background: "var(--bg-surface-alt)", color: "var(--ink-primary)" }}
                    >
                      体验示例对比
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}

          {/* ============== VIEW C: 动态记账与手动收录 ============== */}
          {stage === "watcher" && (
            <WatcherEnrollPanel
              pendingEnrollPath={pendingEnrollPath}
              onClearPendingEnroll={() => setPendingEnrollPath("")}
              onEnrolled={(msg) => {
                showToast("ok", msg);
                void handleRescan();
              }}
              onNotify={showToast}
            />
          )}
        </div>
      </main>

      {/* ================= 3. Quick Look / Peer / Settings / Uninstall / Install Sheets ================= */}
      {quickLookApp && (
        <QuickLookSheet
          app={quickLookApp}
          iconDataUrl={icons[quickLookApp.appId]}
          updateInfo={updatesRes?.results?.[quickLookApp.appId]}
          identifying={identifyingId === quickLookApp.appId}
          backingUp={backingUpId === quickLookApp.appId}
          onClose={() => setQuickLookAppId(null)}
          onIdentify={handleIdentify}
          onSaveSource={handleSaveManualSource}
          onToggleLock={handleToggleCustomLock}
          onBackup={handleBackupToVault}
          onUpgrade={(a) => {
            setQuickLookAppId(null);
            void handleUpgradeLocal(a);
          }}
          onUninstall={(a) => setUninstallTarget(a)}
          onCopy={handleCopy}
        />
      )}

      {showGuide && (
        <WelcomeGuideSheet
          appCount={scan?.summary.actuallyUsed ?? 0}
          aiReady={aiReady}
          onClose={closeGuide}
          onStartPair={() => setShowPeerSheet(true)}
          onOpenSettings={() => setShowSettings(true)}
        />
      )}

      {showPeerSheet && (
        <PeerConnectPanel
          onPairedSuccess={handlePairedSuccess}
          onNotify={showToast}
          onClose={() => setShowPeerSheet(false)}
        />
      )}

      {showSettings && (
        <SettingsSheet
          cfg={cfg}
          providers={providers}
          presets={presets}
          connResult={connResult}
          formMachineName={formMachineName}
          formRepoUrl={formRepoUrl}
          formPortableDirs={formPortableDirs}
          formExtraDownloadDirs={formExtraDownloadDirs}
          formCloudClip={formCloudClip}
          formMinToTray={formMinToTray}
          autoStartOn={autoStartOn}
          formAIProvider={formAIProvider}
          formPresetId={formPresetId}
          formBaseUrl={formBaseUrl}
          formModel={formModel}
          formCustomCmd={formCustomCmd}
          formCustomArgs={formCustomArgs}
          formApiKey={formApiKey}
          formGitHubToken={formGitHubToken}
          savingCfg={savingCfg}
          testingConn={testingConn}
          installingCLI={installingCLI}
          cliInstallRes={cliInstallRes}
          reprobingProviders={reprobingProviders}
          appVersion={appVersion}
          selfUpdateInfo={selfUpdateInfo}
          checkingSelfUpdate={checkingSelfUpdate}
          setFormMachineName={setFormMachineName}
          setFormRepoUrl={setFormRepoUrl}
          setFormPortableDirs={setFormPortableDirs}
          setFormExtraDownloadDirs={setFormExtraDownloadDirs}
          setFormCloudClip={setFormCloudClip}
          setFormMinToTray={setFormMinToTray}
          onToggleAutoStart={async (v) => {
            try {
              const ok = await api.toggleAutoStart(v);
              setAutoStartOn(ok);
              showToast("ok", ok ? "已开启开机静默托盘自启" : "已关闭开机自启");
            } catch (err: unknown) {
              showToast("err", String(err));
            }
          }}
          setFormAIProvider={(v) => {
            setFormAIProvider(v);
            setConnResult(null);
          }}
          setFormBaseUrl={setFormBaseUrl}
          setFormModel={setFormModel}
          setFormCustomCmd={setFormCustomCmd}
          setFormCustomArgs={setFormCustomArgs}
          setFormApiKey={setFormApiKey}
          setFormGitHubToken={setFormGitHubToken}
          onSelectPreset={(pre) => {
            setFormAIProvider("openai_compat");
            setFormPresetId(pre.id);
            if (pre.baseUrl) setFormBaseUrl(pre.baseUrl);
            if (pre.defaultModel) setFormModel(pre.defaultModel);
            setConnResult(null);
          }}
          onInstallCLI={handleInstallCLI}
          onInstallNodeJS={handleInstallNodeJS}
          onLaunchCLILogin={handleLaunchCLILogin}
          onReprobeProviders={handleReprobeProviders}
          onCheckSelfUpdate={() => void handleCheckSelfUpdate(true)}
          onOpenSelfUpdateModal={() => setShowSelfUpdateModal(true)}
          onSave={handleSaveConfig}
          onSaveAndTest={handleSaveAndTestConnection}
          onClose={() => setShowSettings(false)}
        />
      )}

      {uninstallTarget && (
        <UninstallModal
          app={uninstallTarget}
          onClose={() => setUninstallTarget(null)}
          onCompleted={(summaryText) => {
            setUninstallTarget(null);
            showToast("ok", summaryText);
            void handleRescan();
          }}
        />
      )}

      {confirmModalItems && (
        <div
          onClick={() => setConfirmModalItems(null)}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-4 backdrop-blur-[4px]"
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="apple-glass animate-quicklook w-full max-w-md rounded-[22px] p-5"
          >
            <div className="mb-2 flex items-center gap-2 text-[15px] font-semibold">
              <ShieldCheck className="h-5 w-5" style={{ color: "var(--ok)" }} />
              安装前安全门禁确认（{confirmModalItems.length} 款）
            </div>
            <p className="mb-3 text-xs" style={{ color: "var(--ink-secondary)" }}>
              所有下载均由主程序校验来源优先级与 SHA-256，AI 无直接执行权限。
            </p>
            <div
              className="mb-4 max-h-56 divide-y overflow-auto rounded-[14px] text-xs"
              style={{ background: "var(--bg-surface-alt)", borderColor: "var(--border-hairline)" }}
            >
              {confirmModalItems.map((it) => (
                <div key={it.appId} className="flex items-center justify-between px-3.5 py-2.5">
                  <span className="font-medium">{it.displayName}</span>
                  <span className="font-mono text-[11px]" style={{ color: "var(--accent)" }}>
                    {it.remoteVersion || "latest"}
                  </span>
                </div>
              ))}
            </div>
            <div className="flex justify-end gap-2">
              <button
                onClick={() => setConfirmModalItems(null)}
                className="apple-press rounded-full px-4 py-1.5 text-xs font-medium"
                style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
              >
                取消
              </button>
              <button
                onClick={handleConfirmBatchInstall}
                className="apple-press rounded-full px-5 py-1.5 text-xs font-semibold text-white"
                style={{ background: "var(--accent)" }}
              >
                确认并开始安装
              </button>
            </div>
          </div>
        </div>
      )}

      {showSelfUpdateModal && (
        <SelfUpdateModal
          appVersion={appVersion}
          info={selfUpdateInfo}
          state={selfUpdateState}
          checking={checkingSelfUpdate}
          onCheckAgain={() => void handleCheckSelfUpdate(true)}
          onStartUpdate={() => void handleStartSelfUpdate()}
          onClose={() => setShowSelfUpdateModal(false)}
        />
      )}

      {installBatch && showInstallModal && (
        <InstallProgressModal
          initialState={installBatch}
          onCancel={handleCancelInstall}
          onClose={(refreshed) => {
            setShowInstallModal(false);
            if (refreshed && !installBatch.running) {
              setInstallBatch(null);
              void handleRescan();
              if (selectedRemote) void handleCompare(selectedRemote);
            }
          }}
        />
      )}
    </div>
  );
}
