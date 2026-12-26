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
  Square,
  Sun,
  X,
} from "lucide-react";
import appIconImg from "./assets/appicon.png";
import { api } from "./api";
import { InstallReviewModal, type InstallRequest } from "./components/InstallReviewModal";
import { ActionReview, type Review } from "./components/ActionReview";
import { batchSummary, canInstall, channelLabel, matchesMissing, downloadSource, working, missingPriority, peerIconKey, sourceHint, verifiedInstalledApp } from "./workflow";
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
  InstallTask,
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
  const [kindFilter, setKindFilter] = useState<"all" | "installer" | "portable" | "msix" | "unknown" | "upgradable">("all");
  const [chosen, setChosen] = useState<string[]>([]);
  const [missingFilter, setMissingFilter] = useState<number | null>(null);
  useEffect(() => { setChosen([]); setMissingFilter(null); }, [stage, omniText]);
  const [peerInput, setPeerInput] = useState("");
  const [comparing, setComparing] = useState(false);
  const [compareError, setCompareError] = useState("");
  const compareID = useRef(0);
  const selectedID = useRef("");
  const [onlyShared, setOnlyShared] = useState(false);

  // Local Scan & Real Icons
  const [scan, setScan] = useState<ScanResult | null>(null);
  const [icons, setIcons] = useState<Record<string, string>>({});
  const iconRequest = useRef(0);
  async function refreshIcons() {
    const request = ++iconRequest.current;
    try {
      const images = await api.getAppIcons();
      if (request === iconRequest.current) setIcons(images);
    } catch {
      // An unavailable icon must not prevent pairing, comparing or installing.
      if (request === iconRequest.current) setIcons({});
    }
  }
  const [scanning, setScanning] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [identifyingId, setIdentifyingId] = useState<string | null>(null);
  const [backingUpId, setBackingUpId] = useState<string | null>(null);
  const [uninstallTarget, setUninstallTarget] = useState<AppEntry | null>(null);
  const [batchAI, setBatchAI] = useState<BatchIdentifyState | null>(null);
  const [pendingEnrollPath, setPendingEnrollPath] = useState("");
  const [updatesRes, setUpdatesRes] = useState<CheckAllUpdatesResult | null>(null);
  const updateRequest = useRef(0);
  const lastSilentAppCheckRef = useRef<number>(0);

  // Cross-Device Diff & Install
  const [machines, setMachines] = useState<MachineSummary[]>([]);
  const [selectedRemote, setSelectedRemote] = useState("");
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [installRequest, setInstallRequest] = useState<InstallRequest | null>(null);
  const [review, setReview] = useState<Review | null>(null);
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
  const [formCloudClip, setFormCloudClip] = useState(false);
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
    const onEscape = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setDeviceMenuOpen(false);
        deviceMenuRef.current?.querySelector("button")?.focus();
      }
    };
    document.addEventListener("keydown", onEscape);
    return () => {
      document.removeEventListener("mousedown", onDocDown);
      document.removeEventListener("keydown", onEscape);
    };
  }, [deviceMenuOpen]);

  useEffect(() => {
    void bootstrap();
    void api.getAppVersion().then(setAppVersion).catch(() => {});

    const runSilentSelfCheck = () => {
      void api
        .checkAppSelfUpdate()
        .then((info) => {
          setSelfUpdateState(prev => prev?.stage === "error" ? null : prev);
          setSelfUpdateInfo(info);
        })
        .catch(() => setSelfUpdateInfo(null));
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
  useEffect(() => {
    const timer = setInterval(async () => {
      try {
        const pending = await api.consumePendingEnrollPath();
        if (pending) {
          setPendingEnrollPath(pending);
          setStage("watcher");
        }
        const st = await api.getShareStatus();
        const inc = st.lastIncomingPeer;
        if (inc && inc.seq > lastIncomingSeqRef.current) {
          lastIncomingSeqRef.current = inc.seq;
          setShowPeerSheet(false);
          setPeerInput("");
          void refreshIcons();
          setMachines(await api.listSyncedMachines());
          await handleCompare(inc.machineId);
          setStage("sync");
          showToast(
            "ok",
            `「${inc.machineName}」已发来清单（收到 ${inc.appCount} 款软件）`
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
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const next = await api.getBatchIdentifyState();
        const refreshed = await api.getLastScan();
        if (!active) return;
        setScan(refreshed);
        setBatchAI(next);
        if (!next.running) {
          showToast(next.failed ? "err" : "ok", `查源结束，采纳 ${next.succeeded} 款，未采纳 ${next.skipped || 0} 款，失败 ${next.failed} 款`);
          if (selectedID.current) void handleCompare(selectedID.current);
          return;
        }
      } catch { /* transient IPC error */ }
      if (active) timer = setTimeout(poll, 900);
    };
    timer = setTimeout(poll, 500);
    return () => { active = false; clearTimeout(timer); };
  }, [batchAI?.running]);

  // Poll active install batch so inline circular rings & live banner stay in sync
  useEffect(() => {
    if (!installBatch?.running) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const next = await api.getInstallBatchState();
        if (!active) return;
        setInstallBatch(next);
        if (!next.running) {
          showToast(next.succeeded === next.total ? "ok" : "err", batchSummary(next));
          void refreshAfterInstall();
          return;
        }
      } catch { /* retry temporary IPC errors */ }
      if (active) timer = setTimeout(poll, 650);
    };
    timer = setTimeout(poll, 400);
    return () => { active = false; clearTimeout(timer); };
  }, [installBatch?.running]);

  async function refreshAfterInstall() {
    setUpdatesRes(null);
    try {
      setScan(await api.getLastScan());
      void runSilentAppUpdatesCheck(true);
      void refreshIcons();
      if (selectedID.current) await handleCompare(selectedID.current);
    } catch (err) {
      showToast("err", "任务结束，但未能重扫本机。" + formatErr(err));
    }
  }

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
      const saved = localStorage.getItem("appsync_remote");
      const other = m.find(x => !x.isCurrent && x.machineId === saved)
        || m.find(x => !x.isCurrent && x.machineId !== "demo-office-pc")
        || m.find(x => !x.isCurrent);
      if (other) {
        void handleCompare(other.machineId);
      }
      void refreshIcons();
      // 首次扫描完成后在后台检查受支持的更新来源。
      setTimeout(() => {
        void runSilentAppUpdatesCheck();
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
    setFormCloudClip(c.enableCloudLinkClip === true);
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

  async function runSilentAppUpdatesCheck(force = false, announce = false) {
    const now = Date.now();
    if (!force && now - lastSilentAppCheckRef.current < 30 * 60 * 1000) {
      return;
    }
    lastSilentAppCheckRef.current = now;
    const id = ++updateRequest.current;
    try {
      const r = await api.checkAllUpdates();
      if (id !== updateRequest.current) return;
      setUpdatesRes(r);
      if (!r.updatesFound) setKindFilter(cur => cur === "upgradable" ? "all" : cur);
      if (announce) {
        const failures = Object.values(r.results).filter(result => result.failed).length;
        if (failures) {
          showToast("err", `发现 ${r.updatesFound} 款软件有新版，另有 ${failures} 款检查失败`);
        } else {
          showToast("ok", r.updatesFound ? `检查完成，发现 ${r.updatesFound} 款软件有新版` : "检查完成，暂无可用更新");
        }
      }
    } catch (e) {
      if (announce && id === updateRequest.current) showToast("err", "检查更新失败，" + formatErr(e));
    }
  }

  async function handleRescan(refreshUpdates = false) {
    if (refreshUpdates) {
      ++updateRequest.current;
      setUpdatesRes(null);
    }
    setScanning(true);
    try {
      const s = await api.scanLocalApps();
      setScan(s);
      void refreshIcons();
      setUpdatesRes(null);
      if (selectedID.current) void handleCompare(selectedID.current);
      if (refreshUpdates) {
        await runSilentAppUpdatesCheck(true, true);
      } else {
        void runSilentAppUpdatesCheck(true);
        showToast("ok", `已刷新本机软件，共 ${s.manifest.apps.length} 款`);
      }
    } catch (e: unknown) {
      showToast("err", `刷新列表失败: ${String(e)}`);
    } finally {
      setScanning(false);
    }
  }

  function handleSyncNow() {
    const target = cfg?.syncRepoUrl || "";
    if (!target) return;
    setReview({
      title: "同步本机清单到云仓",
      details: "请确认这是你的私有仓库。仓库成员可以查看设备名、共享清单中的软件、版本和可分享的来源。不会提交配对缓存、安装路径或提取码。\n\n" + target.replace(/:\/\/[^/]*@/, "://"),
      confirm: "确认同步",
      execute: async () => {
        setSyncing(true);
        try {
          const st = await api.syncNow(target);
          if (!st.success) throw new Error(st.message);
          const m = await api.listSyncedMachines();
          setMachines(m);
          const id = selectedID.current || m.find(x => !x.isCurrent)?.machineId;
          if (id) await handleCompare(id);
          showToast("ok", st.message);
        } finally { setSyncing(false); }
      },
    });
  }

  async function handleCompare(machineId: string, refresh = false) {
    const request = ++compareID.current;
    setChosen([]);
    setMissingFilter(null);
    if (selectedID.current !== machineId) {
      setDiff(null);

      setOmniText("");
    }
    selectedID.current = machineId;
    setSelectedRemote(machineId);
    setCompareError("");
    setComparing(Boolean(machineId));
    if (!machineId) return;
    try {
      const result = await (refresh ? api.refreshComparison(machineId) : api.compareWithMachine(machineId));
      if (request !== compareID.current) return;
      setDiff(result);
      localStorage.setItem("appsync_remote", machineId);
      if (refresh) {
        void refreshIcons();
        const [list, scan] = await Promise.all([api.listSyncedMachines(), api.getLastScan()]);
        if (request !== compareID.current) return;
        setMachines(list);
        setScan(scan);
        void runSilentAppUpdatesCheck(true);
        if (result.freshness === "live") showToast("ok", "已从对方电脑取得最新清单");
        else showToast("err", result.refreshError || "无法取得实时清单，当前使用已保存的快照");
      }
    } catch (e) {
      if (request !== compareID.current) return;
      setDiff(null);
      setCompareError(formatErr(e));
      showToast("err", "对比失败，" + formatErr(e));
    } finally {
      if (request === compareID.current) setComparing(false);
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
    void refreshIcons();
    const data = await api.listSyncedMachines().catch(err => {
      showToast("err", "已收到清单，加载设备列表失败。" + formatErr(err));
      return null;
    });
    if (!data) return;
    setMachines(data);
    await handleCompare(res.machineId);
    setStage("sync");
  }

  async function handleIdentify(app: AppEntry) {
    setIdentifyingId(app.appId);
    try {
      const res = await api.identifyAppWithAI(app.appId);
      setScan(await api.getLastScan());
      if (res.adopted) {
        showToast("ok", "已核对并保存来源");
      } else if (res.safetyLevel === "red") {
        showToast("err", "未找到可信来源，已保留原记录");
      } else {
        const suggestions = [res.githubRepo && "GitHub · " + res.githubRepo, res.wingetId && "软件包 · " + res.wingetId,
          res.homepageUrl, res.downloadPageUrl].filter(Boolean).join("\n");
        setReview({
          title: "核对「" + app.displayName + "」的来源",
          details: "以下是 AI 建议，尚未核实发布者。确认后将替换原来源及提取码，后续安装会使用此来源。\n\n" + suggestions,
          confirm: "采用并保存",
          execute: async () => {
            setScan(await api.updateAppSource(app.appId, res.githubRepo || "", res.wingetId || "", res.homepageUrl || "", res.downloadPageUrl || "", ""));
            setUpdatesRes(null);
            void runSilentAppUpdatesCheck(true);
            if (selectedID.current) void handleCompare(selectedID.current);
            showToast("ok", "已保存所选来源");
          },
        });
      }
    } catch (e: unknown) {
      showToast("err", String(e));
    } finally {
      setIdentifyingId(null);
    }
  }

  async function handleStartBatchIdentify() {
    try {
      const st = await api.startBatchIdentifyForApps(pendingAI.map(app => app.appId));
      setBatchAI(st);
      showToast("ok", `正在后台识别 ${st.total} 款软件来源（仅保存可核实的来源）...`);
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handleCancelBatchIdentify() {
    try {
      const st = await api.cancelBatchIdentify();
      setBatchAI(st);
      setScan(await api.getLastScan());
      showToast("ok", "已请求停止，保留已保存的来源");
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
      setUpdatesRes(null);
      if (selectedID.current) void handleCompare(selectedID.current);
      void runSilentAppUpdatesCheck(true);
      showToast("ok", `已保存「${app.displayName}」的来源档案`);
    } catch (e: unknown) {
      showToast("err", String(e));
      throw e;
    }
  }

  async function handleToggleCustomLock(app: AppEntry) {
    try {
      setScan(await api.toggleCustomLock(app.appId, !app.customLocked));
      setUpdatesRes(null);
      void runSilentAppUpdatesCheck(true);
      if (selectedID.current) void handleCompare(selectedID.current);
      showToast("ok", !app.customLocked ? `已锁定「${app.displayName}」为自定义来源` : `已解除「${app.displayName}」锁定`);
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handleBackupToVault(app: AppEntry) {
    const scope = await api.getBackupScope(app.appId).catch(err => {
      showToast("err", formatErr(err));
      return null;
    });
    if (!scope) return;
    setReview({
      title: "备份「" + app.displayName + "」 " + scope.version,
      details: "仅打包独立目录内可识别的程序文件，上传至 GitHub 私有仓库。此备份不用于迁移配置或账号，部分软件仍需原安装包。\n\n目录  " + scope.folder +
        "\n仓库  " + scope.repository.replace(/:\/\/[^/]*@/, "://"),
      confirm: "核对仓库并备份",
      execute: async () => {
        setBackingUpId(app.appId);
        try {
          const asset = await api.backupAppToPrivateVault(app.appId, scope.folder, scope.repository, scope.version);
          setScan(await api.getLastScan());
          showToast("ok", "已备份到私有仓库（" + (asset.sizeBytes / 1048576).toFixed(1) + " MB）");
        } finally { setBackingUpId(null); }
      },
    });
  }

  async function handleCancelInstall() {
    try {
      const next = await api.cancelInstallBatch();
      setInstallBatch(next);
      showToast("ok", next.running ? "正在停止，请等待当前操作结束" : batchSummary(next));
    } catch (e: unknown) {
      showToast("err", e instanceof Error ? e.message : String(e));
    }
  }

  function handleUpgradeLocal(app: AppEntry) {
    const update = updatesRes?.results?.[app.appId];
    if (!update?.hasUpdate || app.customLocked || app.locationUnavailable) return;
    if (installBatch?.running) { setShowInstallModal(true); return; }
    const check = updateRequest.current;
    setInstallRequest({
      machine: "", ids: [app.appId], title: "更新「" + app.displayName + "」",
      isCurrent: () => check === updateRequest.current,
      refresh: () => {
        setInstallRequest(null);
        setStage("apps");
        void handleRescan(true);
      },
    });
  }

  function reviewInstall(items: DiffItem[]) {
    if (comparing || !selectedRemote || !items.length || !items.every(canInstall)) return;
    if (installBatch?.running) { setShowInstallModal(true); return; }
    const machine = selectedRemote;
    const request = compareID.current;
    setInstallRequest({
      machine, ids: items.map(i => i.appId),
      title: "确认安装到本机",
      isCurrent: () => request === compareID.current && selectedID.current === machine,
      refresh: () => {
        setInstallRequest(null);
        setStage("sync");
        void handleCompare(selectedID.current || machine, true);
      },
    });
  }

  async function viewInstalledApp(task: InstallTask, signal: AbortSignal) {
    if (!task.verifiedAppId) throw new Error("此任务缺少已验证的本机软件记录。");
    let latest = await api.getLastScan();
    if (signal.aborted) return;
    let app = verifiedInstalledApp(task, latest.manifest.apps);
    if (!app) {
      latest = await api.scanLocalApps();
      if (signal.aborted) return;
      app = verifiedInstalledApp(task, latest.manifest.apps);
    }
    setScan(latest);
    if (!app) throw new Error("最新扫描中未找到这款软件，请确认它仍然可用。");
    setShowInstallModal(false);
    setStage("apps");
    setOnlyShared(false);
    setKindFilter("all");
    setOmniText("");
    setQuickLookAppId(app.appId);
    void refreshIcons();
  }

  function explainBlocked(item: DiffItem) {
    const app = item.remoteApp;
    const identity = [app?.publisher, app?.exeName, app?.version].filter(Boolean).join(" · ");
    const reconnect = selectedRemote !== "demo-office-pc" && item.installBlockedReason?.includes("重新配对");
    const help = selectedRemote === "demo-office-pc" ? "请先配对自己的电脑。"
      : reconnect ? "两台电脑连到同一局域网，更新 AppSync 后开启共享并用配对码连接。只有对方确认可共享的独立便携目录才能直传。"
      : app?.customLocked ? "对方锁定了自定义来源，不会用其他版本覆盖。"
      : app?.installKind === "msix" ? "Windows 打包应用需要从商店或发布者重新获取，包名不能直接用于下载。"
      : item.localApp ? "请查看本机的软件详情，核对版本和安装方式。"
      : "对方分享的是软件清单，其中没有安装文件。可在对方电脑打开「本机软件」，点击软件名称，在「手动修正来源」里补充官方下载页，再刷新清单。";
    setReview({
      title: item.displayName + " · 如何处理",
      details: [identity, item.installBlockedReason, help].filter(Boolean).join("\n\n"),
      confirm: reconnect ? "打开配对码" : item.localApp ? "查看本机详情" : "知道了",
      execute: async () => { if (reconnect) setShowPeerSheet(true); else if (item.localApp) setQuickLookAppId(item.localApp.appId); },
    });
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
      setSelfUpdateInfo(null);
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
    if (installBatch?.running || batchAI?.running || backingUpId || syncing || identifyingId) {
      showToast("err", "请等待安装、查源或同步结束后再更新 AppSync");
      return;
    }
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

  // Always review the sharing scope before connecting.
  async function handleOmniSubmit(e: React.FormEvent) {
    e.preventDefault();
    const val = omniText.trim();
    if (!val) return;
    const isPairCode =
      val.startsWith("APPSYNC-LAN:") || /^\d{4}-[a-z]+-[a-z]+$/i.test(val);
    if (isPairCode) {
      setPeerInput(val);
      setOmniText("");
      setShowPeerSheet(true);
    } else if (stage !== "sync") setStage("apps");
  }

  function handleCopy(label: string, text: string) {
    if (!text) return;
    void navigator.clipboard.writeText(text).then(() => showToast("ok", `已复制${label}`)).catch(() => showToast("err", "剪贴板不可用，请手动复制"));
  }

  const filteredApps = useMemo(() => {
    if (!scan) return [];
    const q = omniText.trim().toLowerCase();
    const sharing = onlyShared && kindFilter !== "upgradable" ? new Set(scan.sharedAppIds) : null;
    return scan.manifest.apps.filter((a) => {
      if (sharing && !sharing.has(a.appId)) return false;
      if (kindFilter === "upgradable") {
        const upd = updatesRes?.results?.[a.appId];
        if (!upd?.hasUpdate || a.customLocked || a.locationUnavailable) return false;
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
  }, [scan, omniText, onlyShared, kindFilter, updatesRes]);

  const activeRemoteMachine = useMemo(
    () => machines.find((m) => m.machineId === selectedRemote) || null,
    [machines, selectedRemote]
  );

  const pendingCount = diff?.missingCount;
  const kinds = useMemo(() => new Set(scan?.manifest.apps.map(a => a.installKind)), [scan]);
  useEffect(() => {
    if (scan && kindFilter !== "all" && kindFilter !== "upgradable" && !kinds.has(kindFilter)) setKindFilter("all");
  }, [scan, kinds, kindFilter]);
  const matchingItems = useMemo(() =>
    (diff?.items || []).filter(item => matchesMissing(item, omniText))
      .sort((a,b) => missingPriority(a)-missingPriority(b)), [diff, omniText]);
  const groups = ["可核对安装", "需访问网站", "待补充"].map((label, index) =>
    ({ label, index, count: matchingItems.filter(item => missingPriority(item) === index).length })).filter(g => g.count);
  const filteredDiffItems = missingFilter === null ? matchingItems : matchingItems.filter(item => missingPriority(item) === missingFilter);
  const selectedItems = filteredDiffItems.filter(item =>
    chosen.includes(item.appId) && canInstall(item) && item.installChannel !== "website");

  const quickLookApp = useMemo(
    () => scan?.manifest.apps.find((a) => a.appId === quickLookAppId) || null,
    [scan, quickLookAppId]
  );

  const remoteMachines = machines.filter((m) => !m.isCurrent);
  const pendingAI = filteredApps.filter(app => !app.customLocked && !app.locationUnavailable && app.sourceStatus !== "identified");
  const pendingAICount = pendingAI.length;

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
        className={`wails-drag relative z-30 flex h-[54px] shrink-0 items-center justify-between border-b pr-3 ${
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
                aria-expanded={deviceMenuOpen}
                aria-controls={deviceMenuOpen ? "saved-devices" : undefined}
                onClick={() => setDeviceMenuOpen((o) => !o)}
                className="apple-press inline-flex items-center gap-2 rounded-full px-3 py-1 text-xs font-semibold transition"
                style={{ background: "var(--accent-soft)", color: "var(--accent)" }}
                title="切换对比设备或配对新电脑"
              >
                <span className="max-w-[160px] truncate">
                  {activeRemoteMachine
                    ? `${activeRemoteMachine.machineName} · ${activeRemoteMachine.appCount}`
                    : "选择已保存设备"}
                </span>
                <ChevronDown
                  className={`h-3.5 w-3.5 shrink-0 transition-transform duration-150 ${
                    deviceMenuOpen ? "rotate-180" : ""
                  }`}
                />
              </button>

              {deviceMenuOpen && (
                <div
                  id="saved-devices"
                  style={{background:"var(--bg-surface)"}}
                  className="apple-glass animate-quicklook absolute left-1/2 top-[calc(100%+8px)] z-50 w-64 -translate-x-1/2 overflow-hidden rounded-[16px] p-1.5 shadow-xl"
                >
                  <div
                    className="px-2.5 py-1.5 text-[10.5px] font-semibold uppercase tracking-wide"
                    style={{ color: "var(--ink-muted)" }}
                  >
                    已保存设备（{remoteMachines.length}）
                  </div>
                  <div className="max-h-[45vh] space-y-0.5 overflow-auto">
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

        <div className="wails-no-drag flex items-center gap-1.5">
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
          className="apple-glass animate-quicklook fixed right-6 top-16 z-[90] flex max-w-md items-start gap-2 rounded-[16px] px-4 py-2.5 text-xs font-medium leading-snug"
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
                    ["sync", "差异清单", pendingCount],
                    ["apps", "本机软件", scan?.manifest.apps.length],
                  ] as const
                ).map(([key, label, count]) => {
                  const active = stage === key || (stage === 'watcher' && key === 'apps');
                  return (
                    <button
                      key={key}
                      onClick={() => { if (stage !== key) setOmniText(""); setStage(key); }}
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
                  }}
                  placeholder={stage === "sync" ? "搜索差异清单或粘贴配对码" : "搜索本机软件或粘贴配对码"}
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

            {/* Row 2 (Frozen): Contextual List Header Bar for "本机软件" */}
            {stage === "apps" && (
              <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5 text-xs">
                <div className="flex flex-wrap items-center gap-1.5">
                  <label className="relative inline-flex items-center font-medium">
                    <select className="cursor-pointer appearance-none rounded-lg border py-1.5 pl-3 pr-8 text-xs"
                      style={{background:"var(--bg-surface)", borderColor:"var(--border-hairline)"}}
                      aria-label="筛选本机软件" value={kindFilter}
                      onChange={e => setKindFilter(e.target.value as typeof kindFilter)}>
                      <option value="all">全部类型</option>
                      {kinds.has("installer") && <option value="installer">安装版</option>}
                      {kinds.has("portable") && <option value="portable">便携版</option>}
                      {kinds.has("msix") && <option value="msix">{isMac ? "App Store" : "Windows 应用包"}</option>}
                      {kinds.has("unknown") && <option value="unknown">安装方式待确认</option>}
                      {kindFilter === "upgradable" && <option value="upgradable">可更新</option>}
                    </select>
                    <ChevronDown aria-hidden="true" size={14} className="pointer-events-none absolute right-2.5 text-[var(--ink-secondary)]" />
                  </label>
                  {kindFilter !== "upgradable" && <label className="mx-2 inline-flex cursor-pointer items-center gap-1.5 text-[var(--ink-secondary)]"
                    title="查看配对时会出现在对方清单中的软件。筛选不会开启共享或发送文件。">
                    <input type="checkbox" className="accent-[var(--accent)]" checked={onlyShared}
                      onChange={e => setOnlyShared(e.target.checked)} />仅看共享清单
                  </label>}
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
                      title="发现新版，点击核对当前系统的安装包"
                    >
                      <span
                        className="h-1.5 w-1.5 rounded-full"
                        style={{
                          background: kindFilter === "upgradable" ? "#fff" : "var(--warn)",
                        }}
                      />
                      有新版 {updatesRes.updatesFound}
                    </button>
                  )}

                </div>
                <div className="flex items-center gap-2">
                  <details className="relative text-[var(--ink-secondary)]"
                    onBlur={e => { if (!e.currentTarget.contains(e.relatedTarget)) e.currentTarget.open = false; }}
                    onKeyDown={e => { if (e.key === "Escape") e.currentTarget.open = false; }}>
                    <summary className="inline-flex cursor-pointer list-none items-center gap-1 rounded-lg px-2 py-1.5 hover:bg-[var(--bg-hover)]">
                      更多 <ChevronDown size={13} />
                    </summary>
                    <div className="apple-surface absolute right-0 top-full z-10 mt-1 w-44 rounded-xl p-1.5"
                      onClick={e => { e.currentTarget.closest("details")!.open = false; }}>
                      <button className="w-full rounded-lg px-3 py-2 text-left hover:bg-[var(--bg-hover)]"
                        onClick={() => setStage("watcher")}>收录记录与手动添加</button>
                      {pendingAICount > 0 && <button
                        onClick={handleStartBatchIdentify} disabled={!!batchAI?.running}
                        className="w-full rounded-lg px-3 py-2 text-left hover:bg-[var(--bg-hover)] disabled:opacity-50">
                        {batchAI?.running ? "正在查找来源…" : "AI 查找下载来源 (" + pendingAICount + ")"}
                      </button>}
                    </div>
                  </details>
                  <button
                    onClick={() => void handleRescan()}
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

            {stage === "sync" && (
              <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5 text-xs">
                <span className="min-w-0 flex-1 truncate text-[var(--ink-secondary)]">
                  {diff ? (selectedRemote === "demo-office-pc" ? "示例清单 · 仅供预览" :
                    "来自「" + diff.remoteMachineName + "」· 本机未安装") : "配对后可选装本机缺少的软件"}
                </span>
                <div className="flex items-center gap-2">
                  {selectedItems.length > 0 && <button
                    className="apple-press rounded-full bg-[var(--accent)] px-4 py-1.5 font-semibold text-white disabled:opacity-50"
                    disabled={comparing} onClick={() => reviewInstall(selectedItems)}>
                    安装所选 ({selectedItems.length})
                  </button>}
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
                      disabled={comparing || selectedRemote === "demo-office-pc"}
                      onClick={() => void handleCompare(selectedRemote, true)}
                      className="apple-press inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium"
                      style={{
                        background: "var(--bg-surface)",
                        borderColor: "var(--border-hairline)",
                        color: "var(--ink-secondary)",
                      }}
                      title="若对方同在局域网将自动拉取最新实时清单，再重新比对"
                    >
                      <RefreshCw className="h-3.5 w-3.5" />
                      {comparing ? "正在刷新…" : "刷新清单"}
                    </button>
                  )}
                </div>
              </div>
            )}
          </div>
        </div>

        <div className="mx-auto max-w-[960px] px-6 pt-4">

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
                  ) : installBatch.succeeded !== installBatch.total ? (
                    <ShieldAlert className="h-4 w-4 shrink-0" style={{ color: "var(--danger)" }} />
                  ) : (
                    <CheckCircle2 className="h-4 w-4 shrink-0" style={{ color: "var(--ok)" }} />
                  )}
                  <span className="truncate font-semibold">
                    {installBatch.running
                      ? `正在安装/升级：${installBatch.tasks.find(working)?.displayName || installBatch.tasks[0].displayName}`
                      : installBatch.total === 1 && installBatch.tasks[0].status === "done"
                      ? [installBatch.tasks[0].displayName, installBatch.tasks[0].expectedVersion, "已安装并验证"].filter(Boolean).join(" ")
                      : (installBatch.total === 1 ? installBatch.tasks[0].displayName + " · " : "") + batchSummary(installBatch)}
                  </span>
                  <span className="hidden truncate text-[11px] sm:inline" style={{ color: "var(--ink-secondary)" }}>
                    {!installBatch.running && installBatch.total === 1 && installBatch.tasks[0].status === "done"
                      ? "查看详情可定位软件"
                      : installBatch.tasks.find(working)?.message || installBatch.tasks[0]?.message}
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
                    : `${batchAI.cancelled ? "已停止" : "查源结束"} · 采纳 ${batchAI.succeeded} · 未采纳 ${batchAI.skipped || 0} · 失败 ${batchAI.failed}`}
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

          {/* ============== VIEW A: 本机软件（清爽列表 / 精工画廊） ============== */}
          {stage === "apps" && (
            <div className="space-y-4">
              {scan?.summary.storeScanError && <p role="status" className="my-2 text-xs" style={{color:"var(--warn)"}} title={scan.summary.storeScanError}>Windows 打包应用扫描未完成，请刷新软件列表重试。</p>}
              {kindFilter === "unknown" && <p className="my-2 text-xs">找到了程序，但缺少安装记录或便携版凭据。暂不提供目录清理和原地升级。</p>}
              {kindFilter === "msix" && !isMac && <p className="my-2 text-xs">由 Windows 管理的应用包（MSIX / AppX），可能来自 Microsoft Store 或发布者网站。</p>}
              {/* LIST MODE (iOS Inset Grouped List) */}
              {appsLayout === "list" && (
                <div className="apple-surface overflow-hidden rounded-[16px]">
                  {filteredApps.map((app, idx) => {
                    const upd = updatesRes?.results?.[app.appId];
                    const activeTask = installBatch?.tasks.find((t) => t.appId === app.appId);
                    const isTaskBusy = working(activeTask);
                    const source = downloadSource(app);
                    const subtitle = isTaskBusy
                      ? activeTask!.message || "正在准备安装包…"
                      : app.locationUnavailable ? "原位置失效 · 请核对程序路径"
                      : app.source.shareCode ? "网盘来源 · 提取码仅详情可见"
                      : upd?.failed ? "查更未完成 · " + upd.message
                      : app.source.msixFamily ? ["Windows 应用包", app.publisher].filter(Boolean).join(" · ")
                      : source.label ? source.prefix + " · " + source.label
                      : ["下载来源待确认", app.publisher || app.signerSubject].filter(Boolean).join(" · ");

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
                            <button className="block max-w-full truncate text-left text-[13.5px] font-semibold tracking-tight"
                              aria-label={"查看 " + app.displayName + " 详情"}
                              onClick={e => {e.stopPropagation(); setQuickLookAppId(app.appId);}}>
                              {app.displayName}
                            </button>
                            <div
                              className="mt-0.5 truncate text-[11.5px]"
                              title={isTaskBusy || app.locationUnavailable || upd?.failed ? subtitle : subtitle + " · " + sourceHint(app)}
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
                          ) : upd?.hasUpdate && !app.customLocked && !app.locationUnavailable ? (
                            <button
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleUpgradeLocal(app);
                              }}
                              className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold"
                              style={{ background: "var(--warn-soft)", color: "var(--warn)" }}
                            >
                              核对更新 {upd.latestVersion}
                            </button>
                          ) : app.customLocked ? (
                            <span className="text-[11px] font-medium" style={{ color: "var(--warn)" }}>
                              已锁定
                            </span>
                          ) : app.backupAsset ? (
                            <span className="text-[11px] font-medium" style={{ color: "var(--ok)" }}>
                              已备份
                            </span>
                          ) : null}

                          <span
                            className="w-[18ch] truncate text-right font-mono text-[11.5px]"
                            title={app.version}
                            style={{ color: "var(--ink-muted)" }}
                          >
                            {app.version || "—"}
                          </span>
                          <ChevronRight className="h-4 w-4" style={{ color: "var(--ink-muted)" }} />
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}

              {filteredApps.length === 0 && (
                <div className="py-16 text-center text-xs" style={{color:"var(--ink-muted)"}}>
                  {scanning ? "正在扫描本机软件…" : "当前筛选下没有软件"}
                  {!scanning && (onlyShared || omniText || kindFilter !== "all") &&
                    <button className="ml-2 font-semibold" style={{color:"var(--accent)"}} onClick={() => {
                      setOnlyShared(false);setKindFilter("all");setOmniText("");
                    }}>清除筛选</button>}
                </div>
              )}
              {/* GALLERY GRID MODE (Apple Store Tactile Tiles) */}
              {appsLayout === "grid" && (
                <div className="grid grid-cols-4 gap-3.5">
                  {filteredApps.map((app) => {
                    const hasUpd = Boolean(updatesRes?.results?.[app.appId]?.hasUpdate && !app.customLocked && !app.locationUnavailable);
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
                          {app.locationUnavailable ? "原位置失效" : app.version || (app.installKind === "portable" ? "便携版" : app.installKind === "unknown" ? "待确认" : "已安装")}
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
                  <div className="text-xs leading-relaxed text-[var(--ink-secondary)]" role="status">
                    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                      {groups.length > 1 ? <div className="flex flex-wrap gap-1" role="group" aria-label="按安装方式筛选">
                        {[{label:"全部", index:null, count:matchingItems.length}, ...groups].map(g =>
                          <button key={g.label} aria-pressed={missingFilter === g.index} onClick={() => setMissingFilter(g.index)}
                            className="apple-press rounded-full px-2 py-1 text-[11.5px] font-medium"
                            style={missingFilter === g.index ? {background:"var(--accent-soft)",color:"var(--accent)"} : undefined}>
                            {g.label} {g.count}
                          </button>)}
                      </div> : <span>{groups.map(g => g.label + " " + g.count).join("")}</span>}
                      <span className="text-[11px]">
                        {scan?.summary.scannedAt && "本机 " + new Date(scan.summary.scannedAt).toLocaleTimeString([], {hour:"2-digit",minute:"2-digit"}) + " · "}
                        {diff.freshness === "live" ? "对方实时清单" : "对方快照"}
                        {diff.remoteUpdatedAt && " " + new Date(diff.remoteUpdatedAt).toLocaleString([], {month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit"})}
                      </span>
                    </div>
                    {diff.refreshError && <p className="break-words text-[var(--warn)]">刷新失败，已保留上次的清单。{diff.refreshError}</p>}
                    {diff.ambiguousCount > 0 && <p className="text-[var(--warn)]">
                      另有 {diff.ambiguousCount} 项无法确认是否已安装，暂未列入。请刷新本机软件后核对。
                    </p>}
                  </div>
                  <div className="apple-surface overflow-hidden rounded-[16px]">
                    {filteredDiffItems.map((it, idx) => {
                      const activeTask = installBatch?.tasks.find((t) => t.appId === it.appId && working(t));
                      const available = canInstall(it);
                      const website = it.installChannel === "website";
                      const selectable = available && !website;
                      return (
                        <div key={it.appId} className="flex items-center gap-3.5 px-4 py-3"
                          style={{borderBottom: idx === filteredDiffItems.length - 1 ? "none" : "1px solid var(--border-hairline)"}}>
                          <div className="w-4 shrink-0">
                            {selectable && <input type="checkbox" aria-label={"选择 " + it.displayName}
                              disabled={comparing || !!activeTask} className="h-4 w-4 cursor-pointer accent-[var(--accent)]"
                              checked={chosen.includes(it.appId)}
                              onChange={e => {
                                const checked = e.target.checked;
                                setChosen(prev => checked ? [...prev, it.appId] : prev.filter(id => id !== it.appId));
                              }} />}
                          </div>
                          <AppIcon name={it.displayName} iconDataUrl={icons[peerIconKey(diff.remoteMachineId, it.appId)]} />
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-[13.5px] font-semibold">{it.displayName}</div>
                            <p className="mt-0.5 break-words text-[11.5px] text-[var(--ink-secondary)]">
                              {activeTask?.message || channelLabel(it, isMac)}
                            </p>
                          </div>
                          <span className="max-w-28 truncate font-mono text-[11.5px] text-[var(--ink-muted)]">{it.remoteVersion}</span>
                          <button disabled={comparing} className="apple-press shrink-0 rounded-full px-3.5 py-1.5 text-xs font-semibold disabled:opacity-50"
                            style={{background: available ? "var(--accent-soft)" : "var(--bg-surface-alt)", color: available ? "var(--accent)" : "var(--ink-secondary)"}}
                            onClick={() => activeTask ? setShowInstallModal(true) : available ? reviewInstall([it]) : explainBlocked(it)}>
                            {activeTask ? "查看进度" : !available ? "查看原因" : website ? "访问网站" : "核对安装"}
                          </button>
                        </div>
                      );
                    })}
                    {filteredDiffItems.length === 0 && (
                      <div className="py-14 text-center text-xs" style={{ color: "var(--ink-muted)" }}>
                        {omniText.trim() ? "没有匹配的软件" : diff.ambiguousCount ? "暂未发现可确认缺少的软件" : "这份清单中没有本机缺少的软件"}
                      </div>
                    )}
                  </div>
                </>
              ) : selectedRemote ? (
                <div className="apple-surface rounded-[20px] px-6 py-16 text-center text-sm">
                  {comparing ? "正在对比清单…" : compareError || "暂时无法读取这台设备的清单"}
                  {!comparing && <button className="ml-3 underline" onClick={() => void handleCompare(selectedRemote)}>重试</button>}
                </div>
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
                    用配对码交换软件清单，再选择要安装到本机的软件。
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
                      查看示例
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}

          {/* ============== VIEW C: 动态记账与手动收录 ============== */}
          {stage === "watcher" && (
            <button className="mb-3 text-xs font-medium text-[var(--accent)]" onClick={() => setStage("apps")}>‹ 返回本机软件</button>
          )}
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
          appCount={scan?.manifest.apps.length ?? 0}
          onClose={closeGuide}
          onStartPair={() => setShowPeerSheet(true)}
          onOpenSettings={() => setShowSettings(true)}
        />
      )}

      {showPeerSheet && (
        <PeerConnectPanel
          onPairedSuccess={handlePairedSuccess}
          onNotify={showToast}
          initialCode={peerInput}
          onClose={() => { setPeerInput(""); setShowPeerSheet(false); }}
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

      {installRequest && <InstallReviewModal request={installRequest} isMac={isMac}
        close={() => setInstallRequest(null)} started={state => {
          setInstallRequest(null);
          setChosen([]);
          setInstallBatch(state);
          setShowInstallModal(true);
          if (!state.running) void refreshAfterInstall();
        }}/>}
      {review && <ActionReview review={review} close={() => setReview(null)} />}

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
          onClose={() => setShowInstallModal(false)}
          onView={viewInstalledApp}
        />
      )}
    </div>
  );
}
