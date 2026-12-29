import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Events, Window } from "@wailsio/runtime";
import {
  ArrowLeftRight,
  Check,
  CheckCircle2,
  CircleMinus,
  ExternalLink,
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
import { Feedback, type Notice } from "./components/Sheet";
import { ActionReview, type Review } from "./components/ActionReview";
import {
  batchSummary, canBatchIdentify, canBatchInstall, canInstall, channelLabel, comparisonRequestAction, installActionNotice, inventoryCaption, matchesLocal, matchesMissing,
  comparisonRefresh, includePairedDevice, missingPriority, packageScanNotice, pairingCode, peerIconKey, productTitle, readableVersion, readPreference, retainSelections, retrySelection, sameInstallBatch, savePreference, settlingInstallBatch,
  snapshotTime, softwareUpdateSummary, sourceHint, sourceRemoved, taskOutcome, trackSnapshotRefresh, updateInventoryKey, verifiedInstalledApp, working, type ComparisonMode, type SnapshotFailure,
} from "./workflow";
import { AppIcon } from "./components/AppIcon";
import { CircularProgress } from "./components/CircularProgress";
import { ProgressBar } from "./components/ProgressBar";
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
  IncomingPeerEvent,
  MachineSummary,
  PeerConnectResult,
  ProviderKind,
  PublicConfig,
  ScanResult,
  SelfUpdateInfo,
  SelfUpdateState,
  ShareActivity,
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
  const [dark, setDark] = useState<boolean>(() => readPreference("appsync_theme") === "dark");
  const [isMaximized, setIsMaximized] = useState(false);

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
    savePreference("appsync_theme", dark ? "dark" : "light");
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
    () => readPreference("appsync_guide_seen") !== "1"
  );
  const [showPeerSheet, setShowPeerSheet] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [settingsPage, setSettingsPage] = useState<"通用" | "AI 查源" | "同步与记录">("通用");
  const backupPreview = useRef<ReturnType<typeof api.getBackupScope> | null>(null);
  const [reviewingRecord, setReviewingRecord] = useState(false);
  const sourceLookup = useRef<ReturnType<typeof api.identifyAppWithAI> | null>(null);
  const [quickLookAppId, setQuickLookAppId] = useState<string | null>(null);

  const closeGuide = () => {
    setShowGuide(false);
    savePreference("appsync_guide_seen", "1");
  };

  // Toast
  const [toast, setToast] = useState<Notice | null>(null);
  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(null), toast.type === "err" ? 8000 : 3600);
    return () => clearTimeout(timer);
  }, [toast]);
  const formatErr = (e: unknown) =>
    String(e)
      .replace(/^RuntimeError:\s*/i, "")
      .replace(/^Error:\s*/i, "")
      .trim();
  const showToast = (type: Notice["type"], text: string) => {
    const clean = type === "err" ? formatErr(text) : text;
    setToast({ type, text: clean });
  };

  // Omnibox (Search + Paste Pair Code) & Custom Device Switcher
  const omniRef = useRef<HTMLInputElement>(null);
  const deviceMenuRef = useRef<HTMLDivElement>(null);
  const menuFocus = useRef<"first" | "last" | null>(null);
  const [deviceMenuOpen, setDeviceMenuOpen] = useState(false);
  const [localSearch, setLocalSearch] = useState("");
  const [missingSearch, setMissingSearch] = useState("");
  const omniText = stage === "sync" ? missingSearch : localSearch;
  const setOmniText = stage === "sync" ? setMissingSearch : setLocalSearch;
  const [kindFilter, setKindFilter] = useState<"all" | "installer" | "portable" | "msix" | "pkg_manager" | "unknown" | "upgradable">("all");
  const [chosen, setChosen] = useState<DiffItem[]>([]);
  const [missingFilter, setMissingFilter] = useState<number | null>(null);
  const [onlyShared, setOnlyShared] = useState(false);
  const mainRef = useRef<HTMLElement>(null);
  useEffect(() => {
    if (mainRef.current) mainRef.current.scrollTop = 0;
  }, [stage, omniText, kindFilter, missingFilter, onlyShared, appsLayout]);
  const [peerInput, setPeerInput] = useState("");
  const [comparing, setComparing] = useState(false);
  const [compareError, setCompareError] = useState("");
  const compareID = useRef(0);
  const snapshotFailures = useRef(new Map<string, SnapshotFailure>());
  const selectedID = useRef("");
  const pendingComparison = useRef<{ machineId: string; mode: ComparisonMode; reconcile: boolean } | null>(null);

  // Local Scan & Real Icons
  const [scan, setScan] = useState<ScanResult | null>(null);
  const scanRead = useRef(0);
  const localScan = useRef<Promise<ScanResult> | null>(null);
  const [icons, setIcons] = useState<Record<string, string>>({});
  const iconRequest = useRef(0);
  async function refreshIcons() {
    const request = ++iconRequest.current;
    try {
      const images = await api.getAppIcons();
      if (request === iconRequest.current) setIcons(images);
    } catch {
      // An unavailable icon must not prevent pairing, comparing or installing.
    }
  }
  const [scanning, setScanning] = useState(true);
  const [slowScan, setSlowScan] = useState(false);
  const [inventoryError, setInventoryError] = useState("");
  const [syncing, setSyncing] = useState(false);
  const [identifyingId, setIdentifyingId] = useState<string | null>(null);
  const [backingUpId, setBackingUpId] = useState<string | null>(null);
  const [uninstallTarget, setUninstallTarget] = useState<AppEntry | null>(null);
  const [batchAI, setBatchAI] = useState<BatchIdentifyState | null>(null);
  const [pendingEnrollPath, setPendingEnrollPath] = useState("");
  const [updatesRes, setUpdatesRes] = useState<CheckAllUpdatesResult | null>(null);
  const updateRequest = useRef(0);
  const inventoryKey = useRef("");
  const updateCall = useRef<ReturnType<typeof api.checkAllUpdates> | null>(null);
  const lastSilentAppCheckRef = useRef(0);
  const [checkingApps, setCheckingApps] = useState(false);
  const [updateError, setUpdateError] = useState("");

  // Cross-Device Diff & Install
  const [machines, setMachines] = useState<MachineSummary[]>([]);
  const machineRead = useRef(0);
  const [selectedRemote, setSelectedRemote] = useState("");
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [installRequest, setInstallRequest] = useState<InstallRequest | null>(null);
  const [review, setReview] = useState<Review | null>(null);
  const [installBatch, setInstallBatch] = useState<InstallBatchState | null>(null);
  const [batchSource, setBatchSource] = useState<Pick<InstallRequest, "machine" | "items"> | null>(null);
  const [progressDelayed, setProgressDelayed] = useState(false);
  const [stoppingInstall, setStoppingInstall] = useState(false);
  const stopInstallRequest = useRef(false);
  const [showInstallModal, setShowInstallModal] = useState(false);
  const lastIncomingSeqRef = useRef<number>(0);
  const [incoming, setIncoming] = useState<IncomingPeerEvent | null>(null);
  const [sharing, setSharing] = useState({hosting: false, waiting: false});
  const shareRevision = useRef(0);
  const peerScanSeen = useRef(0);
  const [pendingPath, setPendingPath] = useState("");

  function displayActivity(status: ShareActivity) {
    const {hosting, waitingForPeer} = status;
    const waiting = !!waitingForPeer;
    setSharing(prev => prev.hosting === hosting && prev.waiting === waiting ? prev : {hosting, waiting});
  }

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
  const [autoStartOn, setAutoStartOn] = useState<boolean | null>(null);
  const [formAutoStart, setFormAutoStart] = useState<boolean | null>(null);
  const [formAIProvider, setFormAIProvider] = useState<ProviderKind>("disabled");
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
  const [appVersion, setAppVersion] = useState("");
  const [selfUpdateInfo, setSelfUpdateInfo] = useState<SelfUpdateInfo | null>(null);
  const [selfUpdateState, setSelfUpdateState] = useState<SelfUpdateState | null>(null);
  const [checkingSelfUpdate, setCheckingSelfUpdate] = useState(false);
  const [showSelfUpdateModal, setShowSelfUpdateModal] = useState(false);

  // The focused dialog owns its keyboard shortcuts.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || e.defaultPrevented || document.querySelector("dialog[open]")) return;
      if ((e.ctrlKey || e.metaKey) && ["k", "f"].includes(e.key.toLowerCase()) && omniRef.current) {
        e.preventDefault();
        omniRef.current.select();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  // Move focus as soon as React commits the menu. A hidden WebView can
  // suspend animation frames, and a late frame must not take focus back.
  useLayoutEffect(() => {
    if (!deviceMenuOpen) return;
    if (menuFocus.current) {
      const choices = deviceMenuRef.current?.querySelectorAll<HTMLButtonElement>("#saved-devices button:enabled");
      if (choices?.length) choices[menuFocus.current === "first" ? 0 : choices.length - 1].focus();
      menuFocus.current = null;
    }
    const onDocDown = (e: MouseEvent) => {
      if (deviceMenuRef.current && !deviceMenuRef.current.contains(e.target as Node)) {
        setDeviceMenuOpen(false);
      }
    };
    document.addEventListener("mousedown", onDocDown);
    const onFocus = (e: FocusEvent) => {
      if (deviceMenuRef.current && !deviceMenuRef.current.contains(e.target as Node)) setDeviceMenuOpen(false);
    };
    const onMenuKey = (e: KeyboardEvent) => {
      if (e.isComposing || e.defaultPrevented || document.querySelector("dialog[open]")) return;
      if (e.key === "Escape") {
        e.preventDefault();
        setDeviceMenuOpen(false);
        deviceMenuRef.current?.querySelector<HTMLButtonElement>("button[aria-expanded]")?.focus();
        return;
      }
      const menu = deviceMenuRef.current;
      if (!menu?.contains(document.activeElement) || !["ArrowUp", "ArrowDown", "Home", "End"].includes(e.key)) return;
      const choices = Array.from(menu.querySelectorAll<HTMLButtonElement>("#saved-devices button:enabled"));
      if (!choices.length) return;
      e.preventDefault();
      const at = choices.findIndex(button => button === document.activeElement);
      const next = e.key === "Home" ? 0 : e.key === "End" ? choices.length - 1 :
        e.key === "ArrowDown" ? (at + 1) % choices.length : (at <= 0 ? choices.length : at) - 1;
      choices[next].focus();
    };
    document.addEventListener("focusin", onFocus);
    document.addEventListener("keydown", onMenuKey);
    return () => {
      document.removeEventListener("mousedown", onDocDown);
      document.removeEventListener("focusin", onFocus);
      document.removeEventListener("keydown", onMenuKey);
    };
  }, [deviceMenuOpen]);

  const clientCheck = useRef<ReturnType<typeof api.checkAppSelfUpdate> | null>(null);
  const clientCheckId = useRef(0);
  const transferRevision = useRef(0);
  const [clientAction, setClientAction] = useState<"starting" | "cancelling" | null>(null);
  const clientOccupied = useRef(false);
  const clientActive = ["downloading","verifying","applying","restarting"].includes(selfUpdateState?.stage || "");
  clientOccupied.current = showSelfUpdateModal || clientActive || !!clientAction;

  useEffect(() => {
    const cancelBootstrap = bootstrap();
    let active = true;
    let readyRetry: ReturnType<typeof setTimeout>;
    const announceMount = (attempt = 0) => {
      void api.reportWindowReady().catch(() => {
        if (active && attempt < 3) readyRetry = setTimeout(() => announceMount(attempt + 1), 600);
      });
    };
    announceMount();
    void api.getAppVersion().then(version => { if (active) setAppVersion(version); }).catch(() => {});
    let timer: ReturnType<typeof setTimeout>;
    // Reloading the webview must not hide a batch still running natively.
    void api.getInstallBatchState().then(state => {
      if (active && state.running && state.tasks?.length) setInstallBatch(prev => prev ?? state);
    }).catch(() => {});
    const dailyCheck = async () => {
      if (!clientOccupied.current && !clientCheck.current) await handleCheckSelfUpdate(false);
      if (active) timer = setTimeout(dailyCheck, 24 * 60 * 60 * 1000);
    };
    timer = setTimeout(dailyCheck, 3500);
    return () => {
      active = false;
      ++clientCheckId.current;
      cancelBootstrap();
      cancelUpdateCheck();
      clearTimeout(readyRetry);
      clearTimeout(timer);
    };
  }, []);

  useEffect(() => Events.On("appsync:refresh-inventory", () => {
    if (!scanning && pendingComparison.current?.mode !== "live") void handleRescan();
  }), [scanning, scan]);

  useEffect(() => {
    if (!scanning) { setSlowScan(false); return; }
    const timer = setTimeout(() => setSlowScan(true), 4500);
    return () => clearTimeout(timer);
  }, [scanning]);

  // Serialize status reads. A response sent before cancellation cannot bring
  // an old progress bar back over the final state.
  useEffect(() => {
    if (!clientActive) return;
    let live = true;
    let failures = 0;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      const revision = transferRevision.current;
      try {
        const next = await api.getAppSelfUpdateState();
        if (!live) return;
        if (revision === transferRevision.current) {
          setSelfUpdateState(next);
          failures = 0;
          if (next.stage === "idle" || next.stage === "error" || next.stage === "up_to_date") {
            setClientAction(null);
            return;
          }
        }
      } catch {
        if (live && ++failures === 4) showToast("err", "暂时无法读取更新进度，正在重新连接");
      }
      if (live) timer = setTimeout(poll, failures ? 1500 : 350);
    }
    timer = setTimeout(poll, 200);
    return () => { live = false; clearTimeout(timer); };
  }, [clientActive]);

  // Poll in-memory activity only. A slow IPC call must not queue more polls.
  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      const revision = shareRevision.current;
      const [path, result] = await Promise.allSettled([api.consumePendingEnrollPath(), api.getShareActivity()]);
      if (!active) return;
      if (path.status === "fulfilled" && path.value) setPendingPath(path.value);
      if (result.status === "fulfilled" && result.value && revision === shareRevision.current) {
        displayActivity(result.value);
        const revisionFromPeer = result.value.peerScanRevision || 0;
        if (revisionFromPeer > peerScanSeen.current && !localScan.current && !pendingComparison.current &&
            !document.querySelector("dialog[open]")) {
          try {
            await readInventory(() => active);
            if (!active) return;
            peerScanSeen.current = revisionFromPeer;
            // An incoming refresh can establish the return route for a
            // previously one-way pairing.
            void refreshMachines().catch(() => {});
            void refreshIcons();
            reconcileComparison();
          } catch { /* retry the same revision on the next activity poll */ }
        }
        if (!active) return;
        const inc = result.value.lastIncomingPeer;
        if (inc && inc.seq > lastIncomingSeqRef.current) {
          lastIncomingSeqRef.current = inc.seq;
          setIncoming(inc);
          void refreshIcons();
          void refreshMachines().catch(() => {});
        }
      }
      timer = setTimeout(poll, 2500);
    }
    timer = setTimeout(poll, 0);
    return () => { active = false; clearTimeout(timer); };
  }, []);

  const protectedTask = !!(review || installRequest || showInstallModal || uninstallTarget || quickLookAppId ||
    showSettings || showGuide || showSelfUpdateModal || pendingEnrollPath || reviewingRecord);

  useEffect(() => {
    if (!pendingPath || protectedTask || showPeerSheet) return;
    setPendingEnrollPath(pendingPath);
    setPendingPath("");
    setStage("watcher");
  }, [pendingPath, protectedTask, showPeerSheet]);

  function openReceived(event: IncomingPeerEvent) {
    setShowPeerSheet(false);
    setPeerInput("");
    setIncoming(null);
    snapshotFailures.current.delete(event.machineId);
    void handleCompare(event.machineId);
    setStage("sync");
    showToast("ok", `已收到「${event.machineName}」的清单，共 ${event.appCount} 款软件`);
  }

  // Poll batch AI identification
  useEffect(() => {
    if (!batchAI?.running) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const next = await api.getBatchIdentifyState();
        await readInventory(() => active);
        if (!active) return;
        setBatchAI(next);
        if (!next.running) {
          showToast(next.failed ? "err" : "ok", `查源结束，采纳 ${next.succeeded} 款，未采纳 ${next.skipped || 0} 款，失败 ${next.failed} 款`);
          reconcileComparison();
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
    let failures = 0;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const next = await api.getInstallBatchState();
        if (!active) return;
        if (!next.tasks?.length) throw new Error("任务状态暂不可用");
        failures = 0;
        setProgressDelayed(false);
        setInstallBatch(previous => sameInstallBatch(previous, next) ? previous : next);
        if (!next.running) {
          finishInstall(next);
          return;
        }
      } catch {
        if (active && ++failures >= 3) setProgressDelayed(true);
      }
      if (active) timer = setTimeout(poll, Math.min(4000, 650 * (failures + 1)));
    };
    timer = setTimeout(poll, 400);
    return () => { active = false; clearTimeout(timer); };
  }, [installBatch?.running, showInstallModal]);

  function finishInstall(next: InstallBatchState, modalVisible = showInstallModal) {
    if (!modalVisible) {
      const outcome = taskOutcome(next);
      showToast(outcome === "failed" || outcome === "review" ? "err" : outcome === "verified" ? "ok" : "info", next.refreshError ? "任务已结束，本机清单未能刷新。请在任务详情中重试。" : batchSummary(next));
    }
    void refreshAfterInstall();
  }

  async function refreshFromTask(signal: AbortSignal) {
    if (!installBatch || installBatch.running) return;
    if (localScan.current) await localScan.current.catch(() => {});
    if (signal.aborted) return;
    let latest: ScanResult;
    try {
      latest = await scanInventory();
    } catch (err) {
      setInventoryError(formatErr(err));
      throw err;
    }
    reconcileComparison();
    void refreshIcons();
    if (signal.aborted) return;
    if (installBatch.tasks.some(t => ["unverified", "opened_browser", "opened_store"].includes(t.status))) {
      const next = await api.getInstallBatchState();
      if (signal.aborted) return;
      if (next.running || next.startedAt !== installBatch.startedAt || next.tasks?.length !== installBatch.tasks.length ||
          next.tasks.some((t, i) => t.appId !== installBatch.tasks[i].appId)) {
        throw new Error("当前任务已变化，请返回查看最新任务。");
      }
      if (latest.summary.storeScanError && next.tasks.some(t => t.status === "opened_store")) {
        throw new Error("未能读取 Microsoft Store 应用，请稍后重试。");
      }
      setInstallBatch({ ...next, refreshError: undefined });
      return;
    }
    setShowInstallModal(false);
    setInstallBatch(previous => previous && { ...previous, refreshError: undefined });
    reportScan(latest);
  }

  async function refreshAfterInstall() {
    reconcileComparison();
    try {
      await readInventory();
      void refreshIcons();
    } catch (err) {
      showToast("err", "任务结束，但未能读取最新的本机清单。" + formatErr(err));
    }
  }

  function publishInventory(next: ScanResult) {
    ++scanRead.current;
    const key = updateInventoryKey(next.manifest.apps);
    if (key !== inventoryKey.current) {
      inventoryKey.current = key;
      cancelUpdateCheck();
      lastSilentAppCheckRef.current = 0;
      setCheckingApps(false);
      setUpdatesRes(null);
      setKindFilter(current => current === "upgradable" ? "all" : current);
      setUpdateError("");
    }
    setInventoryError("");
    setScan(next);
  }

  async function readInventory(isActive = () => true) {
    const request = ++scanRead.current;
    const pending = localScan.current;
    const next = await (pending ?? api.getLastScan());
    if (request === scanRead.current && isActive()) publishInventory(next);
    return next;
  }

  function scanInventory() {
    if (localScan.current) return localScan.current;
    setScanning(true);
    const request = api.scanLocalApps().then(next => {
      publishInventory(next);
      return next;
    }).finally(() => {
      localScan.current = null;
      setScanning(false);
    });
    localScan.current = request;
    return request;
  }

  async function refreshMachines() {
    const request = ++machineRead.current;
    const list = (await api.listSyncedMachines()).filter(m => m.machineId !== "demo-office-pc");
    if (request === machineRead.current) setMachines(list);
    return list;
  }

  function bootstrap() {
    let active = true;
    setScanning(true);
    const initializingError = (e: unknown) => { if (active) showToast("err", "初始化失败，" + formatErr(e)); };
    const initialInventory = readInventory(() => active);
    void initialInventory.then(() => {
      if (!active) return;
      void refreshIcons();
    }).catch(e => { if (active) setInventoryError(formatErr(e)); })
      .finally(() => { if (active && !localScan.current) setScanning(false); });
    void api.getConfig().then(c => { if (active) applyConfig(c); }).catch(initializingError);
    void api.isAutoStartEnabled().then(autoSt => { if (active) setAutoStartOn(autoSt); }).catch(() => {});
    void refreshMachines().then(async m => {
      await initialInventory.catch(() => {});
      if (!active || selectedID.current) return;
      const saved = readPreference("appsync_remote");
      const other = m.find(x => !x.isCurrent && x.machineId === saved) || m.find(x => !x.isCurrent);
      if (other) void handleCompare(other.machineId);
    }).catch(initializingError);
    return () => { active = false; };
  }

  function applyConfig(c: PublicConfig) {
    setCfg(c);
    setFormMachineName(c.machineName || "");
    setFormRepoUrl(c.syncRepoUrl || "");
    setFormPortableDirs((c.portableDirs || []).join("\n"));
    setFormExtraDownloadDirs((c.extraDownloadDirs || []).join("\n"));
    setFormCloudClip(c.enableCloudLinkClip === true);
    setFormMinToTray(c.minimizeToTrayOnClose !== false);
    setFormAIProvider(c.activeAiProvider || "disabled");
    setFormPresetId(c.apiPresetId || "deepseek");
    setFormBaseUrl(c.openaiBaseUrl || "");
    setFormModel(c.openaiModel || "");
    setFormCustomCmd(c.customCliCmd || "");
    setFormCustomArgs(c.customCliArgs || "");
    setFormApiKey("");
    setFormGitHubToken("");
  }

  function cancelUpdateCheck() {
    ++updateRequest.current;
    const active = updateCall.current;
    updateCall.current = null;
    if (active) void active.cancel?.().catch(() => {});
  }

  const deferAppCheck = scanning || !!installRequest || !!installBatch?.running || !!batchAI?.running ||
    !!uninstallTarget || clientActive || !!inventoryError;
  const updateSummary = useMemo(() => updatesRes ? softwareUpdateSummary(updatesRes) : null, [updatesRes]);

  // A fresh scan with the same installed programs should not hit every server
  // again. A deliberate recheck or a change of app/source starts a new request.
  useEffect(() => {
    if (!scan || deferAppCheck || updateCall.current) return;
    const key = inventoryKey.current;
    if (Date.now() - lastSilentAppCheckRef.current < 30 * 60 * 1000) return;
    const timer = setTimeout(() => {
      if (key === inventoryKey.current && !updateCall.current && Date.now() - lastSilentAppCheckRef.current >= 30 * 60 * 1000)
        void checkSoftwareUpdates();
    }, 2400);
    return () => clearTimeout(timer);
  }, [scan, deferAppCheck]);

  async function checkSoftwareUpdates(announce = false) {
    if (!inventoryKey.current) return;
    cancelUpdateCheck();
    const id = updateRequest.current;
    lastSilentAppCheckRef.current = Date.now();
    setCheckingApps(true);
    setUpdateError("");
    try {
      const request = api.checkAllUpdates();
      updateCall.current = request;
      const r = await request;
      if (id !== updateRequest.current) return;
      setUpdatesRes(r);
      if (!r.updatesFound) setKindFilter(cur => cur === "upgradable" ? "all" : cur);
      if (announce) {
        const summary = softwareUpdateSummary(r);
        showToast(summary.failures ? "err" : "ok", summary.message);
      }
    } catch (e) {
      if (id !== updateRequest.current) return;
      const message = "检查更新失败，" + formatErr(e);
      setUpdateError(message);
      setUpdatesRes(null);
      setKindFilter(cur => cur === "upgradable" ? "all" : cur);
      if (announce) showToast("err", message);
    } finally {
      if (id === updateRequest.current) {
        updateCall.current = null;
        setCheckingApps(false);
      }
    }
  }

  function reportScan(result: ScanResult) {
    if (result.summary.storeScanError) {
      showToast("err", "本机清单不完整，未能读取 Windows 打包应用。请稍后重试。");
      return;
    }
    showToast("ok", `已刷新本机软件，共 ${result.manifest.apps.length} 款`);
  }

  async function handleRescan({ refreshUpdates = false, afterChange = false } = {}) {
    const pending = localScan.current;
    if (pending) {
      if (!afterChange) return;
      await pending.catch(() => {});
      if (localScan.current) return;
    }
    try {
      const s = await scanInventory();
      void refreshIcons();
      reconcileComparison();
      if (refreshUpdates) void checkSoftwareUpdates(true);
      if (!refreshUpdates && !afterChange) reportScan(s);
    } catch (e: unknown) {
      setInventoryError(formatErr(e));
      if (scan) showToast("err", "刷新失败，仍显示上次的清单。" + formatErr(e));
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
          const m = await refreshMachines();
          if (selectedID.current) reconcileComparison();
          else {
            const id = m.find(x => !x.isCurrent)?.machineId;
            if (id) void handleCompare(id);
          }
          showToast("ok", st.message);
        } finally { setSyncing(false); }
      },
    });
  }

  function reconcileComparison() {
    if (selectedID.current) void handleCompare(selectedID.current, "inventory");
  }

  async function handleCompare(machineId: string, mode: ComparisonMode = "select") {
    if (!machineId) return;
    const pending = pendingComparison.current;
    const action = comparisonRequestAction(pending, machineId, mode);
    if (action === "queue" && pending) pending.reconcile = true;
    if (action !== "start") return;
    const comparison = { machineId, mode, reconcile: false };
    pendingComparison.current = comparison;
    const request = ++compareID.current;
    if (selectedID.current !== machineId) {
      setDiff(null);
      setChosen([]);
      setMissingFilter(null);
      setMissingSearch("");
    }
    selectedID.current = machineId;
    setSelectedRemote(machineId);
    setCompareError("");
    setComparing(true);
    const refresh = mode === "live";
    try {
      const result = await (refresh ? api.refreshComparison(machineId) : api.compareWithMachine(machineId));
      let localIncomplete = false;
      let readFailed = false;
      if (refresh) {
        void refreshMachines().catch(() => {});
        try {
          const inventory = await readInventory();
          localIncomplete = !!inventory.summary.storeScanError;
          void refreshIcons();
        } catch (err) {
          readFailed = true;
          setInventoryError(formatErr(err));
        }
        if (request !== compareID.current || selectedID.current !== machineId) {
          reconcileComparison();
          return;
        }
      }
      if (request !== compareID.current) return;
      setChosen(items => retainSelections(items, result.items || []));
      setDiff(trackSnapshotRefresh(result, snapshotFailures.current));
      savePreference("appsync_remote", machineId);
      if (refresh) {
        if (readFailed) showToast("err", "本机清单读取失败，请重试后再安装");
        else if (result.freshness === "live" && (localIncomplete || result.remoteStoreScanIncomplete)) showToast("err", "清单已刷新，部分 Windows 应用未能读取");
        else if (result.freshness === "live") showToast("ok", "已从对方电脑取得最新清单");
        else showToast("err", result.refreshError || "无法取得对方的新清单，当前使用已保存的快照");
      }
    } catch (e) {
      if (request !== compareID.current) return;
      setDiff(null);
      setChosen([]);
      setCompareError(formatErr(e));
      showToast("err", "对比失败，" + formatErr(e));
    } finally {
      if (request === compareID.current) {
        pendingComparison.current = null;
        if (comparison.reconcile) reconcileComparison();
        else setComparing(false);
      }
    }
  }

  function handlePairedSuccess(res: PeerConnectResult) {
    snapshotFailures.current.delete(res.machineId);
    setIncoming(event => event?.machineId === res.machineId ? null : event);
    showToast("ok", res.message);
    setMachines(current => includePairedDevice(current, res));
    void refreshIcons();
    void refreshMachines().catch(err => {
      showToast("err", "已收到清单，加载设备列表失败。" + formatErr(err));
    });
    void handleCompare(res.machineId);
    setStage("sync");
  }

  function requestLookup(app?: AppEntry) {
    if (!cfg || !cfg.activeAiProvider || cfg.activeAiProvider === "disabled") {
      openSettings("AI 查源");
      return;
    }
    const count = app ? 1 : pendingAICount;
    const providerName = cfg.activeAiProvider === "openai_compat" ? cfg.openaiBaseUrl :
      cfg.activeAiProvider === "custom_cli" ? cfg.customCliCmd : providers.find(v => v.kind === cfg.activeAiProvider)?.name || cfg.activeAiProvider.replace("_cli", " CLI");
    setReview({
      title: app ? "查找「" + app.displayName + "」的下载来源？" : "查找 " + count + " 款软件的下载来源？",
      details: "将向 " + providerName + " 提交软件名、产品名、程序文件名、版本、发布者、证书署名和安装类型。服务可能联网并使用账户额度。\n\n" +
        (app && sourceRemoved(app) ? "你已移除下载来源。本次只查看建议，不会自动保存。" : "只保存与本机证据一致的下载来源，不会改写原安装渠道。"),
      confirm: "开始查找",
      execute: async () => { if (app) void handleIdentify(app); else void handleStartBatchIdentify(); },
    });
  }

  async function handleIdentify(app: AppEntry) {
    if (sourceLookup.current) return;
    setIdentifyingId(app.appId);
    const request = api.identifyAppWithAI(app.appId);
    sourceLookup.current = request;
    try {
      const res = await request;
      if (sourceLookup.current !== request) return;
      if (res.adopted) {
        await readInventory();
        reconcileComparison();
        showToast("ok", "已核对并保存下载来源");
      } else if (res.safetyLevel === "red") {
        showToast("err", "未找到可信来源，已保留原记录");
      } else {
        const suggestions = [res.githubRepo && "GitHub · " + res.githubRepo, res.wingetId && "软件包 · " + res.wingetId,
          res.homepageUrl, res.downloadPageUrl].filter(Boolean).join("\n");
        setReview({
          title: "「" + app.displayName + "」的来源建议",
          details: "尚未核实，原记录没有改变。请独立核对发布者和产品页面。如需更改，可返回详情页手动指定。\n\n" + suggestions,
          confirm: "复制建议",
          execute: async () => { handleCopy("建议", suggestions); },
        });
      }
    } catch (e) {
      if (sourceLookup.current === request) showToast("err", formatErr(e));
    } finally {
      if (sourceLookup.current === request) {
        setIdentifyingId(null);
        sourceLookup.current = null;
      }
    }
  }

  function cancelBackupPreview() {
    const preview = backupPreview.current;
    if (!preview) return;
    backupPreview.current = null;
    setBackingUpId(null);
    void preview.cancel?.().catch(() => {});
  }

  function closeQuickLook() {
    cancelBackupPreview();
    const active = sourceLookup.current;
    sourceLookup.current = null;
    if (active) void active.cancel?.().catch(() => {});
    setIdentifyingId(null);
    setQuickLookAppId(null);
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
      await readInventory();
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
      publishInventory(updated);
      reconcileComparison();
      const removed = updated.manifest.apps.some(a => a.appId === app.appId && sourceRemoved(a));
      showToast("ok", `已${removed ? "移除" : "更新"}「${app.displayName}」的下载来源`);
    } catch (e: unknown) {
      throw e;
    }
  }

  async function handleToggleCustomLock(app: AppEntry) {
    try {
      publishInventory(await api.toggleCustomLock(app.appId, !app.customLocked));
      reconcileComparison();
      showToast("ok", !app.customLocked ? `已锁定「${app.displayName}」的版本` : `已解除「${app.displayName}」锁定`);
    } catch (e: unknown) {
      showToast("err", String(e));
    }
  }

  async function handleBackupToVault(app: AppEntry) {
    if (backingUpId) return;
    setBackingUpId(app.appId);
    const request = api.getBackupScope(app.appId);
    backupPreview.current = request;
    const scope = await request.catch(err => {
      if (backupPreview.current === request) showToast("err", formatErr(err));
      return null;
    });
    if (backupPreview.current !== request) return;
    backupPreview.current = null;
    setBackingUpId(null);
    if (!scope) return;
    setReview({
      title: "备份「" + productTitle(app.displayName, scope.version) + "」 " + scope.version,
      details: "将 " + scope.files + " 个程序文件（共 " + (scope.bytes < 1048576 ? Math.ceil(scope.bytes / 1024) + " KB" : (scope.bytes / 1048576).toFixed(1) + " MB") +
        "）上传到 GitHub 私有仓库。只备份程序文件，配置和插件可能缺失。\n\n目录  " + scope.folder +
        "\n仓库  " + scope.repository.replace(/:\/\/[^/]*@/, "://"),
      confirm: "核对仓库并备份",
      singleUse: true,
      execute: async () => {
        setBackingUpId(app.appId);
        try {
          const asset = await api.backupAppToPrivateVault(app.appId, scope.confirmationId);
          try { await readInventory(); } catch (err) {
            showToast("err", "备份已完成，刷新本机记录失败。" + formatErr(err));
            return;
          }
          reconcileComparison();
          showToast("ok", "已备份到私有仓库（" + (asset.sizeBytes / 1048576).toFixed(1) + " MB）");
        } finally { setBackingUpId(null); }
      },
    });
  }

  async function handleCancelInstall() {
    if (!installBatch?.running || settlingInstallBatch(installBatch) || stopInstallRequest.current) return;
    stopInstallRequest.current = true;
    setStoppingInstall(true);
    try {
      await api.cancelInstallBatch();
    } catch (e: unknown) {
      showToast("err", e instanceof Error ? e.message : String(e));
      setStoppingInstall(false);
    } finally {
      stopInstallRequest.current = false;
    }
  }

  function handleUpgradeLocal(app: AppEntry) {
    const update = updatesRes?.results?.[app.appId];
    if (updateCall.current || localScan.current) { showToast("err", "正在核对本机软件，请在检查完成后重试"); return; }
    if (inventoryError) { showToast("err", "本机清单未能刷新，请先刷新列表"); return; }
    if (!update?.hasUpdate || app.customLocked || app.locationUnavailable) return;
    if (installBatch?.running) { setShowInstallModal(true); return; }
    const check = updateRequest.current;
    setInstallRequest({
      machine: "", ids: [app.appId], title: "更新「" + productTitle(app.displayName, app.version) + "」",
      isCurrent: () => check === updateRequest.current,
      refresh: () => {
        setInstallRequest(null);
        setStage("apps");
        void handleRescan({ refreshUpdates: true });
      },
    });
  }

  function reviewInstall(items: DiffItem[]) {
    if (comparing || scanning || inventoryError || !selectedRemote || !items.length || !items.every(canInstall)) return;
    if (installBatch?.running) { setShowInstallModal(true); return; }
    const machine = selectedRemote;
    const request = compareID.current;
    setInstallRequest({
      machine, items, ids: items.map(i => i.appId),
      title: items.length === 1 && items[0].installChannel === "microsoft_store" ? "在 Microsoft Store 中获取" :
        items.length === 1 && items[0].installChannel === "website" ? "前往下载页面" : "确认安装到本机",
      isCurrent: () => request === compareID.current && selectedID.current === machine,
      refresh: () => {
        setInstallRequest(null);
        setStage("sync");
        if (refreshRoute.live) void handleCompare(selectedID.current || machine, "live");
        else void handleRescan();
      },
    });
  }

  async function showEnrolled(app: AppEntry, known: boolean) {
    setStage("apps");
    setOnlyShared(false);
    setKindFilter("all");
    setLocalSearch("");
    try {
      // ConfirmManualEnroll has already rescanned and matched the executable.
      const latest = await readInventory();
      reconcileComparison();
      void refreshIcons();
      const found = latest.manifest.apps.find(row => row.appId === app.appId && !row.locationUnavailable);
      if (!found) throw new Error("本机清单已变化，请刷新重试。");
      setQuickLookAppId(found.appId);
      if (!known) showToast("ok", "已将「" + found.displayName + "」添加到本机软件");
    } catch (err) {
      showToast("err", "未能显示软件详情。" + formatErr(err));
    }
  }

  async function viewInstalledApp(task: InstallTask, signal: AbortSignal) {
    if (!task.verifiedAppId && !task.detectedAppId) throw new Error("此任务没有可定位的本机软件记录。");
    let latest = await readInventory(() => !signal.aborted);
    if (signal.aborted) return;
    let app = verifiedInstalledApp(task, latest.manifest.apps);
    if (task.detectedAppId) {
      const current = await api.getInstallBatchState();
      if (signal.aborted) return;
      if (current.startedAt === installBatch?.startedAt && current.tasks?.some(t => t.appId === task.appId && t.detectedAppId === task.detectedAppId)) {
        app = latest.manifest.apps.find(a => a.appId === task.detectedAppId && !a.locationUnavailable);
      }
    } else if (!app) {
      latest = await scanInventory();
      if (signal.aborted) return;
      app = verifiedInstalledApp(task, latest.manifest.apps);
    }
    if (!app) throw new Error("最新扫描中未找到这款软件，请确认它仍然可用。");
    setShowInstallModal(false);
    setStage("apps");
    setOnlyShared(false);
    setKindFilter("all");
    setLocalSearch("");
    setQuickLookAppId(app.appId);
    void refreshIcons();
  }

  function explainBlocked(item: DiffItem) {
    const app = item.remoteApp;
    const identity = [app?.publisher, app?.exeName, app?.version].filter(Boolean).join(" · ");
    const reconnect = item.installBlockedReason?.includes("重新配对");
    const help = reconnect ? "两台电脑连到同一局域网，更新 AppSync 后开启共享并用配对码连接。只有对方确认可共享的独立便携目录才能直传。"
      : app?.customLocked ? "对方锁定了自定义来源，不会用其他版本覆盖。"
      : app?.installKind === "msix" ? ""
      : item.localApp ? "请查看本机的软件详情，核对版本和安装方式。"
      : "请在对方电脑打开「本机软件」，点击软件名称，在「下载来源」旁选择「手动指定」或「编辑来源」，填入核实过的下载页。保存后，请重新获取对方的清单。";
    setReview({
      title: productTitle(item.displayName, item.remoteVersion) + " · 如何处理",
      details: [identity, item.installBlockedReason, help].filter(Boolean).join("\n\n"),
      confirm: reconnect ? "打开配对码" : item.localApp ? "查看本机详情" : "知道了",
      execute: async () => { if (reconnect) setShowPeerSheet(true); else if (item.localApp) setQuickLookAppId(item.localApp.appId); },
    });
  }

  async function persistConfig(): Promise<PublicConfig> {
    if (!cfg) throw new Error("请等待本机设置读取完成");
    if (!formMachineName.trim()) throw new Error("请在通用设置中填写本机名称");
    if (formAIProvider === "openai_compat" && (!formBaseUrl.trim() || !formModel.trim())) {
      throw new Error("请在 AI 查源中填写服务地址和模型名称");
    }
    if (formAIProvider === "custom_cli" && !formCustomCmd.trim()) {
      throw new Error("请在 AI 查源中填写命令或完整路径");
    }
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
    if (cfg.syncRepoUrl !== updated.syncRepoUrl) {
      snapshotFailures.current.clear();
      const current = selectedID.current;
      ++compareID.current;
      pendingComparison.current = null;
      setComparing(false);
      setChosen([]);
      setDiff(null);
      setMachines([]);
      selectedID.current = "";
      setSelectedRemote("");
      void refreshMachines().then(list => {
        if (!selectedID.current && current && list.some(m => m.machineId === current && !m.isCurrent)) {
          void handleCompare(current);
        }
      }).catch(e => showToast("err", "请重新读取设备列表，" + formatErr(e)));
    }
    if (cfg?.machineName !== updated.machineName ||
        JSON.stringify(cfg?.portableDirs ?? []) !== JSON.stringify(updated.portableDirs ?? [])) {
      void handleRescan({ afterChange: true });
    }
    if (formAutoStart !== null && autoStartOn !== null && formAutoStart !== autoStartOn) {
      try {
        const enabled = await api.toggleAutoStart(formAutoStart);
        setAutoStartOn(enabled);
        if (enabled !== formAutoStart) throw new Error("请检查系统的登录项权限");
      } catch (err) {
        throw new Error("其他设置已保存，登录时启动未能更改。" + formatErr(err));
      }
    }
    setFormAutoStart(null);
    return updated;
  }

  function openSettings(page: typeof settingsPage = "通用") {
    setSettingsPage(page);
    void handleReprobeProviders(true);
    void api.getAPIPresets().then(setPresets).catch(e => showToast("err", "读取服务商列表失败，" + formatErr(e)));
    if (!cfg) {
      void api.getConfig().then(applyConfig).catch(e => showToast("err", "读取设置失败，" + formatErr(e)));
    }
    setShowSettings(true);
  }

  function closeSettings() {
    if (cfg) applyConfig(cfg);
    setFormAutoStart(null);
    setConnResult(null);
    setCliInstallRes(null);
    setShowSettings(false);
  }

  async function handleSaveConfig(e: React.FormEvent) {
    e.preventDefault();
    setSavingCfg(true);
    try {
      await persistConfig();
      setConnResult(null);
      setCliInstallRes(null);
      setShowSettings(false);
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

  async function handleReprobeProviders(silent = false) {
    if (reprobingProviders) return;
    setReprobingProviders(true);
    try {
      const next = await api.probeAIProviders();
      setProviders(next);
      if (!silent) {
        const readyCount = next.filter(x => x.category === "cli" && x.kind !== "custom_cli" && x.available).length;
        showToast("ok", `已在本机检测到 ${readyCount} 个 CLI 工具`);
      }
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
    if (clientActive || clientAction) return;
    const request = clientCheck.current ?? api.checkAppSelfUpdate();
    clientCheck.current = request;
    const id = ++clientCheckId.current;
    if (openModalOnResult) setShowSelfUpdateModal(true);
    setCheckingSelfUpdate(true);
    try {
      const info = await request;
      if (id !== clientCheckId.current) return;
      setSelfUpdateInfo(info);
      setSelfUpdateState(null);
    } catch (err) {
      if (id !== clientCheckId.current) return;
      const message = formatErr(err);
      setSelfUpdateInfo(null);
      setSelfUpdateState({stage:"error", progress:0, message, error:message, downloaded:0, totalBytes:0});
    } finally {
      if (clientCheck.current === request) clientCheck.current = null;
      if (id === clientCheckId.current) setCheckingSelfUpdate(false);
    }
  }

  async function handleStartSelfUpdate() {
    if (!selfUpdateInfo?.hasUpdate || checkingSelfUpdate || clientAction || clientActive) return;
    if (installBatch?.running || batchAI?.running || backingUpId || syncing || identifyingId || uninstallTarget || installingCLI) {
      showToast("err", "请等待安装、卸载、查源或同步结束后再更新 AppSync");
      return;
    }
    ++transferRevision.current;
    setClientAction("starting");
    try {
      setSelfUpdateState(await api.startAppSelfUpdate(selfUpdateInfo));
    } catch (err) {
      const message = formatErr(err);
      setSelfUpdateState({stage:"error", progress:0, message, error:message, downloaded:0, totalBytes:0, info:selfUpdateInfo});
    } finally {
      setClientAction(null);
    }
  }

  async function handleCancelSelfUpdate() {
    if (clientAction || !clientActive) return;
    ++transferRevision.current;
    setClientAction("cancelling");
    try {
      const next = await api.cancelAppSelfUpdate();
      ++transferRevision.current;
      setSelfUpdateState(next);
      if (next.stage === "idle") setClientAction(null);
    } catch (err) {
      setClientAction(null);
      showToast("err",formatErr(err));
    }
  }

  // Always review the sharing scope before connecting.
  async function handleOmniSubmit(e: React.FormEvent) {
    e.preventDefault();
    const val = pairingCode(omniText);
    if (val) {
      setPeerInput(val);
      setOmniText("");
      setShowPeerSheet(true);
    }
  }

  function handleCopy(label: string, text: string) {
    if (!text) return;
    void navigator.clipboard.writeText(text).then(() => showToast("ok", `已复制${label}`)).catch(() => showToast("err", "剪贴板不可用，请手动复制"));
  }

  const filteredApps = useMemo(() => {
    if (!scan) return [];
    const q = localSearch.trim().toLowerCase();
    const sharing = onlyShared && kindFilter !== "upgradable" ? new Set(scan.sharedAppIds) : null;
    return scan.manifest.apps.filter((a) => {
      if (sharing && !sharing.has(a.appId)) return false;
      if (kindFilter === "upgradable") {
        const upd = updatesRes?.results?.[a.appId];
        if (!upd?.hasUpdate || a.customLocked || a.locationUnavailable) return false;
      } else if (kindFilter !== "all" && a.installKind !== kindFilter) {
        return false;
      }
      return matchesLocal(a, q);
    });
  }, [scan, localSearch, onlyShared, kindFilter, updatesRes]);

  const activeRemoteMachine = useMemo(
    () => machines.find((m) => m.machineId === selectedRemote) || null,
    [machines, selectedRemote]
  );

  const refreshRoute = comparisonRefresh(activeRemoteMachine?.refreshMode);
  const outcome = installBatch ? taskOutcome(installBatch) : null;
  const checkingInventory = comparing || scanning || !!inventoryError;
  const retryItems = checkingInventory || selectedRemote !== batchSource?.machine
    ? [] : retrySelection(installBatch, batchSource, diff);
  const pendingCount = diff?.missingCount;
  const packageNotice = packageScanNotice(!!scan?.summary.storeScanError, !!diff?.remoteStoreScanIncomplete);
  const kinds = useMemo(() => new Set(scan?.manifest.apps.map(a => a.installKind)), [scan]);
  useEffect(() => {
    if (scan && kindFilter !== "all" && kindFilter !== "upgradable" && !kinds.has(kindFilter)) setKindFilter("all");
  }, [scan, kinds, kindFilter]);
  const matchingItems = useMemo(() =>
    (diff?.items || []).filter(item => matchesMissing(item, missingSearch))
      .sort((a,b) => missingPriority(a)-missingPriority(b)), [diff, missingSearch]);
  const groups = ["可选装", "需手动获取", "暂不可安装"].map((label, index) =>
    ({ label, index, count: matchingItems.filter(item => missingPriority(item) === index).length })).filter(g => g.count || g.index === missingFilter);
  const filteredDiffItems = missingFilter === null ? matchingItems : matchingItems.filter(item => missingPriority(item) === missingFilter);
  const chosenIDs = new Set(chosen.map(item => item.appId));
  const hiddenCount = chosen.length - filteredDiffItems.filter(item => chosenIDs.has(item.appId)).length;
  const resetMissingFilter = () => { setMissingSearch(""); setMissingFilter(null); };

  const quickLookApp = useMemo(
    () => scan?.manifest.apps.find((a) => a.appId === quickLookAppId) || null,
    [scan, quickLookAppId]
  );
  useEffect(() => {
    if (quickLookAppId && scan && !quickLookApp) closeQuickLook();
    if (showSettings || uninstallTarget || installRequest || review) cancelBackupPreview();
  }, [quickLookApp, quickLookAppId, scan, showSettings, uninstallTarget, installRequest, review]);

  const remoteMachines = machines.filter((m) => !m.isCurrent);
  const pendingAI = filteredApps.filter(canBatchIdentify);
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
              <span className="h-1.5 w-1.5 rounded-full" style={{ background: "var(--accent-fill)" }} />
              新版 v{selfUpdateInfo.latestVersion}
            </button>
          )}
        </div>

        {/* Center Continuity Bridge Pill (Custom Apple Frosted Popover — No Native <select>) */}
        <div
          ref={deviceMenuRef}
          className="wails-no-drag apple-surface relative flex items-center gap-2 rounded-full py-1 pl-3.5 pr-1.5 text-xs"
        >
          <span className="inline-flex min-w-0 items-center gap-1.5 font-semibold">
            <Monitor className="h-3.5 w-3.5" style={{ color: "var(--ink-secondary)" }} />
            <span className="max-w-[120px] truncate" title={cfg?.machineName}>{cfg?.machineName || "本机"}</span>
          </span>
          {(sharing.hosting || sharing.waiting) && (
            <button type="button" className="shrink-0 rounded-full bg-[var(--ok-soft)] px-2 py-1 text-xs font-medium text-[var(--ok)]"
              onClick={() => setShowPeerSheet(true)} title="查看共享状态和授权">
              {sharing.hosting ? "共享中" : "等待配对"}
            </button>
          )}
          <ArrowLeftRight className="h-3.5 w-3.5 shrink-0" style={{ color: "var(--ink-muted)" }} />
          {remoteMachines.length > 0 ? (
            <>
              <button
                type="button"
                aria-expanded={deviceMenuOpen}
                aria-controls={deviceMenuOpen ? "saved-devices" : undefined}
                onKeyDown={e => {
                  if (deviceMenuOpen || e.nativeEvent.isComposing || !["ArrowDown", "ArrowUp"].includes(e.key)) return;
                  e.preventDefault();
                  menuFocus.current = e.key === "ArrowDown" ? "first" : "last";
                  setDeviceMenuOpen(true);
                }}
                onClick={() => setDeviceMenuOpen((o) => !o)}
                className="apple-press inline-flex min-w-0 items-center gap-2 rounded-full px-3 py-1 text-xs font-semibold transition"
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
                  role="group" aria-label="已保存设备"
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
                          aria-current={active ? "true" : undefined}
                          onClick={() => {
                            setDeviceMenuOpen(false);
                            deviceMenuRef.current?.querySelector<HTMLButtonElement>("button[aria-expanded]")?.focus();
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
                      deviceMenuRef.current?.querySelector<HTMLButtonElement>("button[aria-expanded]")?.focus();
                      setShowPeerSheet(true);
                    }}
                    className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-2 text-left text-xs font-semibold transition hover:bg-[var(--bg-hover)]"
                    style={{ color: "var(--accent)" }}
                  >
                    <Plus className="h-3.5 w-3.5" />
                    配对与共享…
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
            title={dark ? "切换到浅色模式" : "切换到深色模式"}
          >
            {dark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </button>

          <button
            onClick={() => openSettings()}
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
                style={{ background: "var(--accent-fill)" }}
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
                className="apple-press flex h-7 w-7 items-center justify-center rounded-full transition hover:bg-[var(--danger-fill)] hover:text-white"
                style={{ color: "var(--ink-secondary)" }}
                title={cfg?.minimizeToTrayOnClose ? "最小化到托盘" : "关闭窗口"}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </>
          )}
        </div>
      </header>

      {/* ================= 2. 居中留白主舞台（极简双行冻结工作区 + 纯净无遮挡列表） ================= */}
      <main ref={mainRef} className="flex-1 overflow-auto pb-10">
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
                      aria-pressed={active}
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
              {stage !== "watcher" && <form
                role="search"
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
                  aria-label={stage === "sync" ? "搜索差异清单" : "搜索本机软件"}
                  onKeyDown={e => { if (e.key === "Escape" && !e.nativeEvent.isComposing) setOmniText(""); }}
                  onPaste={e => {
                    const code = pairingCode(e.clipboardData.getData("text"));
                    if (!code) return;
                    e.preventDefault();
                    setPeerInput(code);
                    setShowPeerSheet(true);
                  }}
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
                    onClick={() => { setOmniText(""); omniRef.current?.focus(); }}
                    className="rounded-full px-1 text-[11px]"
                    style={{ color: "var(--ink-muted)" }}
                    aria-label="清空搜索"
                  >
                    <X size={14}/>
                  </button>
                ) : (
                  <kbd
                    className="hidden rounded px-1.5 py-0.5 font-mono text-[10px] sm:inline-block"
                    style={{ background: "var(--bg-surface-alt)", color: "var(--ink-muted)" }}
                  >
                    {isMac ? "⌘ K" : "Ctrl K"}
                  </kbd>
                )}
              </form>}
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
                      {kinds.has("pkg_manager") && <option value="pkg_manager">包管理器</option>}
                      {kinds.has("unknown") && <option value="unknown">安装方式待确认</option>}
                      {kindFilter === "upgradable" && <option value="upgradable">可更新</option>}
                    </select>
                    <ChevronDown aria-hidden="true" size={14} className="pointer-events-none absolute right-2.5 text-[var(--ink-secondary)]" />
                  </label>
                  {kindFilter !== "upgradable" && <label className="mx-2 inline-flex min-h-7 cursor-pointer items-center gap-1.5 text-[var(--ink-secondary)]"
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
                        background: kindFilter === "upgradable" ? "var(--warn-fill)" : "var(--warn-soft)",
                        color: kindFilter === "upgradable" ? "#fff" : "var(--warn)",
                      }}
                      aria-pressed={kindFilter === "upgradable"} title="仅查看本机有新版的软件"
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
                    onKeyDown={e => { if (e.key === "Escape") { e.currentTarget.open = false; e.currentTarget.querySelector("summary")?.focus(); } }}>
                    <summary className="inline-flex cursor-pointer list-none items-center gap-1 rounded-lg px-2 py-1.5 hover:bg-[var(--bg-hover)]">
                      更多 <ChevronDown size={13} />
                    </summary>
                    <div className="apple-surface absolute right-0 top-full z-10 mt-1 w-56 rounded-xl p-1.5"
                      onClick={e => { e.currentTarget.closest("details")!.open = false; }}>
                      <button className="w-full rounded-lg px-3 py-2 text-left hover:bg-[var(--bg-hover)]"
                        onClick={() => setStage("watcher")}>手动添加与本机记录</button>
                      <button disabled={!scan || deferAppCheck || checkingApps} onClick={() => void checkSoftwareUpdates(true)}
                        title={updateError || "只检查本机软件的新版本，不会自动安装"}
                        className="block w-full rounded-lg px-3 py-2 text-left hover:bg-[var(--bg-hover)] disabled:opacity-60">
                        {checkingApps ? "正在检查软件更新…" : updateError || updateSummary?.failures ? "重新检查软件更新" : "检查软件更新"}
                        {!checkingApps && (updateError || updateSummary) && <span className="mt-0.5 block text-xs leading-relaxed text-[var(--ink-secondary)]">
                          {updateError ? "上次检查未完成" : updateSummary?.message}
                        </span>}
                      </button>
                      {pendingAICount > 0 && <button
                        onClick={() => requestLookup()} disabled={!!batchAI?.running}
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
                    title="重新扫描本机软件列表，安装或来源变化后自动检查更新"
                  >
                    <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
                    {scanning ? "正在刷新…" : "刷新列表"}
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
                      title="列表视图" aria-label="列表视图" aria-pressed={appsLayout === "list"}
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
                      title="网格视图" aria-label="网格视图" aria-pressed={appsLayout === "grid"}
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
                  {diff ? "本机未安装 · 来自「" + diff.remoteMachineName + "」的快照" : "配对后可选装本机缺少的软件"}
                </span>
                <div className="flex items-center gap-2">
                  {hiddenCount > 0 && <button onClick={resetMissingFilter} className="font-medium text-[var(--accent)]">
                    显示被筛选的 {hiddenCount} 项
                  </button>}
                  {chosen.length > 0 && <button onClick={() => setChosen([])} className="text-[var(--ink-secondary)]">清空选择</button>}
                  {chosen.length > 0 && <button
                    className="apple-press rounded-full bg-[var(--accent-fill)] px-4 py-1.5 font-semibold text-white disabled:opacity-50"
                    disabled={checkingInventory || !!installBatch?.running} onClick={() => reviewInstall(chosen)}>
                    安装所选 ({chosen.length})…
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
                    配对与共享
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
                      disabled={comparing || scanning}
                      onClick={() => refreshRoute.live ? void handleCompare(selectedRemote, "live") : void handleRescan()}
                      className="apple-press inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium"
                      style={{
                        background: "var(--bg-surface)",
                        borderColor: "var(--border-hairline)",
                        color: "var(--ink-secondary)",
                      }}
                      title={refreshRoute.title}
                    >
                      <RefreshCw className="h-3.5 w-3.5" />
                      {comparing ? "正在刷新…" : scanning ? "正在核对本机…" : refreshRoute.label}
                    </button>
                  )}
                </div>
              </div>
            )}
          </div>
        </div>

        <div className="mx-auto max-w-[960px] px-6 pt-4">
          {incoming && <div role="status" className="apple-surface mb-4 flex items-center gap-3 rounded-[14px] px-4 py-2.5 text-xs">
            <Laptop size={16} className="shrink-0 text-[var(--accent)]"/>
            <span className="min-w-0 flex-1 truncate">已收到「{incoming.machineName}」的清单，共 {incoming.appCount} 款软件</span>
            <button className="apple-press font-semibold text-[var(--accent)]" onClick={() => openReceived(incoming)}>查看差异</button>
            <button className="apple-press p-1 text-[var(--ink-secondary)]" onClick={() => setIncoming(null)} aria-label="收起清单提示"><X size={14}/></button>
          </div>}

          {/* Live Install / Upgrade Activity Strip (always visible when running or recently finished) */}
          {installBatch && installBatch.tasks.length > 0 && !showInstallModal && (
            <div
              className="apple-surface mb-4 rounded-[14px] px-4 py-3 text-xs transition hover:opacity-95"
            >
              <div className="flex items-center justify-between gap-3">
                <div className="flex min-w-0 items-center gap-2.5">
                  {installBatch.running ? (
                    <Loader2 className="h-4 w-4 shrink-0 animate-spin" style={{ color: "var(--accent)" }} />
                  ) : outcome === "cancelled" ? (
                    <CircleMinus size={16} className="shrink-0 text-[var(--ink-secondary)]"/>
                  ) : outcome === "manual" || outcome === "detected" ? (
                    <ExternalLink size={16} className="shrink-0 text-[var(--accent)]"/>
                  ) : outcome === "review" || outcome === "failed" ? (
                    <ShieldAlert className="h-4 w-4 shrink-0" style={{ color: outcome === "failed" ? "var(--danger)" : "var(--warn)" }} />
                  ) : (
                    <CheckCircle2 className="h-4 w-4 shrink-0" style={{ color: "var(--ok)" }} />
                  )}
                  <span className="truncate font-semibold">
                    {installBatch.running && progressDelayed ? "进度更新延迟，正在重新连接…" : installBatch.running
                      ? settlingInstallBatch(installBatch) ? "正在更新本机清单…" :
                        stoppingInstall ? "正在停止安装任务…" :
                        `正在处理 · ${installBatch.tasks.find(working)?.displayName || installBatch.tasks[0].displayName}`
                      : installBatch.refreshError ? "任务结束，本机清单待刷新"
                      : installBatch.total === 1 && installBatch.tasks[0].status === "done"
                      ? [productTitle(installBatch.tasks[0].displayName, installBatch.tasks[0].expectedVersion), installBatch.tasks[0].expectedVersion, "入口与版本已核对"].filter(Boolean).join(" ")
                      : (installBatch.total === 1 ? installBatch.tasks[0].displayName + " · " : "") + batchSummary(installBatch)}
                  </span>
                  <span className="hidden truncate text-[11px] sm:inline" style={{ color: "var(--ink-secondary)" }}>
                    {installBatch.refreshError ? "请在任务中重新刷新" : outcome === "detected" ? "查看详情可定位软件" :
                      !installBatch.running && installBatch.total === 1 && installBatch.tasks[0].status === "done"
                      ? "查看详情可定位软件"
                      : installBatch.tasks.find(working)?.message || installBatch.tasks[0]?.message}
                  </span>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  {installBatch.running && !settlingInstallBatch(installBatch) && (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleCancelInstall();
                      }}
                      disabled={stoppingInstall}
                      className="apple-press rounded-full px-2.5 py-0.5 text-[11px] font-semibold disabled:opacity-50"
                      style={{ background: "var(--danger-soft)", color: "var(--danger)" }}
                    >
                      {stoppingInstall ? "停止中" : "停止"}
                    </button>
                  )}
                  <button type="button" className="apple-press rounded-full bg-[var(--accent-soft)] px-3 py-1 text-xs font-semibold text-[var(--accent)]"
                    onClick={() => setShowInstallModal(true)}>
                    查看任务
                  </button>
                  {!installBatch.running && (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        setInstallBatch(null);
                      }}
                      className="apple-press px-2 text-xs"
                      style={{ color: "var(--ink-secondary)" }}
                    >
                      收起
                    </button>
                  )}
                </div>
              </div>
              {installBatch.running && !settlingInstallBatch(installBatch) && installBatch.tasks.some(t => working(t) && t.progress > 0) && (
                <ProgressBar label="安装与更新总进度" value={Math.round(installBatch.tasks.reduce(
                  (acc, t) => acc + (working(t) ? t.progress || 0 : 100), 0) / installBatch.tasks.length)}/>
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
                    background: "var(--accent-fill)",
                    width: `${Math.round((batchAI.completed / batchAI.total) * 100)}%`,
                  }}
                />
              </div>
            </div>
          )}

          {/* ============== VIEW A: 本机软件（清爽列表 / 精工画廊） ============== */}
          {stage === "apps" && (
            <div className="space-y-4">
              {inventoryError && scan && <div role="alert" className="flex items-center justify-between gap-3 rounded-xl bg-[var(--warn-soft)] px-4 py-2 text-xs leading-relaxed">
                <span className="min-w-0 break-words">正在显示上次的清单。刷新失败，{inventoryError}</span>
                <button type="button" className="apple-press shrink-0 px-2 font-medium text-[var(--accent)]" disabled={scanning} onClick={() => void handleRescan()}>重试</button>
              </div>}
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
                    const subtitle = isTaskBusy
                      ? activeTask!.message || "正在准备安装包…"
                      : upd?.failed && !app.locationUnavailable ? "检查更新失败 · " + upd.message
                      : inventoryCaption(app);

                    const canUpgrade = upd?.hasUpdate && !app.customLocked && !app.locationUnavailable;
                    return (
                      <div key={app.appId} className="flex min-w-0 items-center gap-2 transition hover:bg-[var(--bg-hover)]"
                        style={{borderBottom: idx === filteredApps.length - 1 ? "none" : "1px solid var(--border-hairline)"}}>
                        <button type="button" className="app-detail-button flex min-w-0 flex-1 items-center gap-3.5 px-4 py-3 text-left"
                          onClick={() => setQuickLookAppId(app.appId)}
                          aria-label={"查看 " + app.displayName + " 详情"} aria-describedby={"app-info-" + idx + " app-version-" + idx}>
                          <AppIcon name={app.displayName} iconDataUrl={icons[app.appId]} />
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[13.5px] font-semibold tracking-tight" title={app.displayName}>
                              {productTitle(app.displayName, app.version)}
                            </span>
                            <span id={"app-info-" + idx} className="mt-0.5 block truncate text-xs"
                              title={isTaskBusy || app.locationUnavailable || upd?.failed ? subtitle : subtitle + " · " + sourceHint(app)}
                              style={{color:isTaskBusy ? "var(--accent)" : "var(--ink-secondary)"}}>
                              {subtitle}
                            </span>
                          </span>
                          {app.customLocked ? <span className="shrink-0 text-xs font-medium text-[var(--warn)]">已锁定</span>
                            : app.backupAsset && <span className="shrink-0 text-xs font-medium text-[var(--ok)]">已备份</span>}
                          <span id={"app-version-" + idx} className="max-w-[18ch] shrink-0 truncate text-right text-xs tabular-nums text-[var(--ink-secondary)]"
                            title={readableVersion(app.version)}>{readableVersion(app.version)}</span>
                          {!isTaskBusy && !canUpgrade && <ChevronRight size={15} className="shrink-0 text-[var(--ink-muted)]"/>}
                        </button>
                        {isTaskBusy ? (
                          <button type="button" onClick={() => setShowInstallModal(true)}
                            className="apple-press mr-4 inline-flex shrink-0 items-center gap-1.5 rounded-full bg-[var(--accent-soft)] px-3 py-1.5 text-xs font-semibold text-[var(--accent)]"
                            aria-label={"查看 " + app.displayName + " 的任务进度"}>
                            <CircularProgress progress={activeTask!.progress} size={17}/>
                            <span>{activeTask!.progress > 0 ? activeTask!.progress + "%" : "查看进度"}</span>
                          </button>
                        ) : canUpgrade && (
                          <button type="button" disabled={checkingApps || scanning || !!inventoryError} onClick={() => handleUpgradeLocal(app)}
                            className="apple-press mr-4 disabled:opacity-50 max-w-[18ch] shrink-0 truncate rounded-full bg-[var(--accent-soft)] px-3.5 py-1.5 text-xs font-semibold text-[var(--accent)]"
                            title={app.displayName + " · 核对更新 " + upd.latestVersion}>
                            核对更新 {upd.latestVersion}
                          </button>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {filteredApps.length === 0 && (
                <div role="status" className="mx-auto max-w-lg break-words py-16 text-center text-[13px] leading-relaxed text-[var(--ink-secondary)]">
                  {scanning ? <>
                    <p>正在扫描本机软件…</p>
                    {slowScan && <p className="mt-1.5 text-xs">仍在核对应用和安装信息。可以先去配对设备，扫描会在后台继续。</p>}
                  </> : !scan && inventoryError ?
                    <><h3 className="text-sm font-semibold text-[var(--ink-primary)]">暂时无法读取本机软件</h3>
                      <p className="my-2 select-text">{inventoryError}</p>
                      <button type="button" className="apple-press rounded-lg bg-[var(--accent-fill)] px-4 py-1.5 font-medium text-white" onClick={() => void handleRescan()}>重新扫描</button>
                    </> : onlyShared || omniText || kindFilter !== "all" ? "当前筛选下没有软件" :
                      <>没有找到可管理的软件。<button className="apple-press px-2 font-medium text-[var(--accent)]" onClick={() => setStage("watcher")}>手动添加</button></>}
                  {!scanning && !!scan && (onlyShared || omniText || kindFilter !== "all") &&
                    <button className="ml-2 font-semibold" style={{color:"var(--accent)"}} onClick={() => {
                      setOnlyShared(false);setKindFilter("all");setOmniText("");
                    }}>清除筛选</button>}
                </div>
              )}
              {/* GALLERY GRID MODE (Apple Store Tactile Tiles) */}
              {appsLayout === "grid" && (
                <div className="grid grid-cols-4 gap-3.5">
                  {filteredApps.map((app) => {
                    const update = updatesRes?.results?.[app.appId];
                    const hasUpd = Boolean(update?.hasUpdate && !app.customLocked && !app.locationUnavailable);
                    const name = productTitle(app.displayName, app.version);
                    return (
                      <button
                        key={app.appId}
                        onClick={() => setQuickLookAppId(app.appId)}
                        className="apple-surface apple-press relative flex min-w-0 flex-col items-center rounded-[16px] px-4 py-5 text-center transition hover:bg-[var(--bg-hover)]"
                        aria-label={"查看 " + app.displayName + " 详情"} title={name + " · " + readableVersion(app.version) + (hasUpd ? " · 可更新至 " + update?.latestVersion : "")}
                      >
                        <AppIcon name={app.displayName} iconDataUrl={icons[app.appId]} size="lg" />
                        <span className="mt-3 w-full truncate text-[13px] font-semibold tracking-tight">
                          {name}
                        </span>
                        <span
                          className="mt-0.5 w-full truncate text-xs tabular-nums text-[var(--ink-secondary)]"
                        >
                          {app.locationUnavailable ? "原位置失效" : hasUpd ?
                            <span className="font-medium text-[var(--accent)]">可更新至 {update?.latestVersion}</span> :
                            app.customLocked ? "已锁定 · " + readableVersion(app.version) : readableVersion(app.version)}
                        </span>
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
              {inventoryError && <div role="alert" className="flex items-center justify-between gap-3 rounded-xl bg-[var(--warn-soft)] px-4 py-2 text-xs leading-relaxed">
                <span className="min-w-0 break-words">未能刷新本机软件，请先重新检查。{inventoryError}</span>
                <button type="button" className="apple-press shrink-0 px-2 font-medium text-[var(--accent)]" disabled={scanning || comparing} onClick={() => void handleRescan()}>重试</button>
              </div>}
              {diff ? (
                <>
                  <div className="text-xs leading-relaxed text-[var(--ink-secondary)]" role="status">
                    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                      {groups.length > 1 || missingFilter !== null ? <div className="flex flex-wrap gap-1" role="group" aria-label="按安装方式筛选">
                        {[{label:"全部", index:null, count:matchingItems.length}, ...groups].map(g =>
                          <button key={g.label} aria-pressed={missingFilter === g.index} onClick={() => setMissingFilter(g.index)}
                            className="apple-press rounded-full px-2 py-1 text-[11.5px] font-medium"
                            style={missingFilter === g.index ? {background:"var(--accent-soft)",color:"var(--accent)"} : undefined}>
                            {g.label} {g.count}
                          </button>)}
                      </div> : <span>{groups.map(g => g.label + " " + g.count).join("")}</span>}
                      <span className="flex flex-wrap gap-x-3 text-[11.5px] tabular-nums">
                        <span>本机扫描 {snapshotTime(scan?.summary.scannedAt)}</span>
                        <span>对方快照 {snapshotTime(diff.remoteUpdatedAt)}</span>
                      </span>
                    </div>
                    <p className="mt-1">{refreshRoute.hint}</p>
                    {diff.refreshError && <p className="break-words text-[var(--warn)]">未能刷新对方清单，仍在使用上次的快照。{diff.refreshError}</p>}
                    {packageNotice && <p className="text-[var(--warn)]">{packageNotice}</p>}
                    {diff.ambiguousCount > 0 && <p className="text-[var(--warn)]">
                      另有 {diff.ambiguousCount} 项无法确认是否已安装，暂未列入。请刷新本机软件后核对。
                    </p>}
                  </div>
                  <div className="apple-surface overflow-hidden rounded-[16px]">
                    {filteredDiffItems.map((it, idx) => {
                      const activeTask = batchSource?.machine === diff.remoteMachineId
                        ? installBatch?.tasks.find(t => t.appId === it.appId && working(t)) : undefined;
                      const available = canInstall(it);
                      const website = it.installChannel === "website";
                      const selectable = canBatchInstall(it);
                      return (
                        <div key={it.appId} className="flex items-center gap-3.5 px-4 py-3"
                          style={{borderBottom: idx === filteredDiffItems.length - 1 ? "none" : "1px solid var(--border-hairline)"}}>
                          <div className="w-7 shrink-0">
                            {selectable && <label className="grid h-8 w-7 cursor-pointer place-items-center"><input type="checkbox" aria-label={"选择 " + it.displayName}
                              disabled={checkingInventory || !!activeTask} className="h-4 w-4 cursor-pointer accent-[var(--accent)]"
                              checked={chosenIDs.has(it.appId)}
                              onChange={e => {
                                const checked = e.target.checked;
                                setChosen(prev => checked ? [...prev, it] : prev.filter(row => row.appId !== it.appId));
                              }} /></label>}
                          </div>
                          <AppIcon name={it.displayName} iconDataUrl={icons[peerIconKey(diff.remoteMachineId, it.appId)]} />
                          <div className="min-w-0 flex-1">
                            <div title={it.displayName} className="truncate text-[13.5px] font-semibold">{productTitle(it.displayName, it.remoteVersion)}</div>
                            <p className="mt-0.5 break-words text-[11.5px] text-[var(--ink-secondary)]">
                              {activeTask?.message || channelLabel(it, isMac)}
                            </p>
                          </div>
                          <span className="max-w-28 truncate text-xs tabular-nums text-[var(--ink-secondary)]" title={readableVersion(it.remoteVersion)}>{readableVersion(it.remoteVersion)}</span>
                          <button type="button" disabled={!activeTask && available && checkingInventory}
                            aria-label={(activeTask ? "查看进度 " : !available ? "查看原因 " : website ? "访问网站 " :
                              it.installChannel === "microsoft_store" ? "查看商店 " : "核对安装 ") + it.displayName}
                            className="apple-press shrink-0 rounded-full px-3.5 py-1.5 text-xs font-semibold disabled:opacity-50"
                            style={{background: available ? "var(--accent-soft)" : "var(--bg-surface-alt)", color: available ? "var(--accent)" : "var(--ink-secondary)"}}
                            onClick={() => activeTask ? setShowInstallModal(true) : available ? reviewInstall([it]) : explainBlocked(it)}>
                            {activeTask ? "查看进度" : !available ? "查看原因" : website ? "访问网站…" :
                              it.installChannel === "microsoft_store" ? "查看商店…" : "安装…"}
                          </button>
                        </div>
                      );
                    })}
                    {filteredDiffItems.length === 0 && (
                      <div className="py-14 text-center text-xs" style={{ color: "var(--ink-muted)" }}>
                        {missingSearch.trim() || missingFilter !== null ? <>没有符合当前筛选条件的软件
                          <button className="ml-3 font-medium text-[var(--accent)]" onClick={resetMissingFilter}>清除筛选</button>
                        </> : packageNotice || diff.ambiguousCount || inventoryError ? "暂未发现可确认缺少的软件" : "这份清单中没有本机缺少的软件"}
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
                      style={{ background: "var(--accent-fill)" }}
                    >
                      配对另一台电脑
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}

          {/* ============== VIEW C: 动态记账与手动收录 ============== */}
          {stage === "watcher" && (
            <button className="mb-2 min-h-8 text-[13px] font-medium text-[var(--accent)]" onClick={() => setStage("apps")}>‹ 返回本机软件</button>
          )}
          {stage === "watcher" && (
            <WatcherEnrollPanel
              isMac={isMac}
              onReviewChange={setReviewingRecord}
              pendingEnrollPath={pendingEnrollPath}
              onClearPendingEnroll={() => setPendingEnrollPath("")}
              onEnrolled={(app, known) => void showEnrolled(app, known)}
              onNotify={showToast}
            />
          )}
        </div>
      </main>
      {toast && <Feedback notice={toast} close={() => setToast(null)} />}

      {/* ================= 3. Quick Look / Peer / Settings / Uninstall / Install Sheets ================= */}
      {quickLookApp && (
        <QuickLookSheet
          key={quickLookApp.appId}
          isMac={isMac}
          app={quickLookApp}
          iconDataUrl={icons[quickLookApp.appId]}
          updateInfo={updatesRes?.results?.[quickLookApp.appId]}
          installNotice={installActionNotice(installBatch)}
          identifying={identifyingId === quickLookApp.appId}
          backingUp={backingUpId === quickLookApp.appId}
          onClose={closeQuickLook}
          onIdentify={requestLookup}
          onSaveSource={handleSaveManualSource}
          onToggleLock={handleToggleCustomLock}
          onBackup={a => cfg?.syncRepoUrl && cfg.hasGitHubToken ? void handleBackupToVault(a) : openSettings("同步与记录")}
          onUpgrade={handleUpgradeLocal}
          onUninstall={(a) => setUninstallTarget(a)}
          onCopy={handleCopy}
        />
      )}

      {showGuide && (
        <WelcomeGuideSheet
          appCount={scan?.summary.totalFound}
          onClose={closeGuide}
          onStartPair={() => setShowPeerSheet(true)}
          onOpenLocal={() => setStage("apps")}
        />
      )}

      {showPeerSheet && (
        <PeerConnectPanel
          onPairedSuccess={handlePairedSuccess}
          incoming={incoming}
          onViewIncoming={openReceived}
          waiting={sharing.waiting}
          onShareChanged={status => {
            ++shareRevision.current;
            displayActivity(status);
          }}
          onAccessChanged={id => {
            void refreshMachines().catch(() => {});
            if (selectedID.current === id) reconcileComparison();
            setIncoming(prev => prev?.machineId === id ? null : prev);
            showToast("ok", "已解除这台电脑的直连授权。本机共享已关闭。");
          }}
          initialCode={peerInput}
          initialRelay={stage === "sync" && activeRemoteMachine?.refreshMode === "relay"}
          onClose={() => { setPeerInput(""); setShowPeerSheet(false); }}
        />
      )}

      {showSettings && (
        <SettingsSheet
          initialPage={settingsPage}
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
          isMac={isMac}
          autoStartKnown={autoStartOn !== null}
          autoStartDirty={formAutoStart !== null && formAutoStart !== autoStartOn}
          autoStartOn={formAutoStart ?? autoStartOn ?? false}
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
          selfUpdateFailed={selfUpdateState?.stage === "error"}
          setFormMachineName={setFormMachineName}
          setFormRepoUrl={setFormRepoUrl}
          setFormPortableDirs={setFormPortableDirs}
          setFormExtraDownloadDirs={setFormExtraDownloadDirs}
          setFormCloudClip={setFormCloudClip}
          setFormMinToTray={setFormMinToTray}
          onToggleAutoStart={setFormAutoStart}
          setFormAIProvider={(v) => {
            setFormAIProvider(v);
            setConnResult(null);
            setCliInstallRes(null);
          }}
          setFormBaseUrl={v => {
            setFormBaseUrl(v);
            setFormPresetId("custom");
            setFormApiKey("");
            setConnResult(null);
          }}
          setFormModel={v => { setFormModel(v); setConnResult(null); }}
          setFormCustomCmd={v => { setFormCustomCmd(v); setConnResult(null); }}
          setFormCustomArgs={v => { setFormCustomArgs(v); setConnResult(null); }}
          setFormApiKey={v => { setFormApiKey(v); setConnResult(null); }}
          setFormGitHubToken={setFormGitHubToken}
          onSelectPreset={(pre) => {
            setFormAIProvider("openai_compat");
            setFormPresetId(pre.id);
            setFormBaseUrl(pre.baseUrl || "");
            setFormModel(pre.defaultModel || "");
            setFormApiKey("");
            setConnResult(null);
          }}
          onInstallCLI={handleInstallCLI}
          onInstallNodeJS={handleInstallNodeJS}
          onLaunchCLILogin={handleLaunchCLILogin}
          onReprobeProviders={() => void handleReprobeProviders()}
          onCheckSelfUpdate={() => void handleCheckSelfUpdate(true)}
          onOpenSelfUpdateModal={() => setShowSelfUpdateModal(true)}
          onSave={handleSaveConfig}
          onSaveAndTest={handleSaveAndTestConnection}
          onClose={closeSettings}
        />
      )}

      {uninstallTarget && (
        <UninstallModal
          app={uninstallTarget}
          isMac={isMac}
          onRefresh={async () => {
            const next = await scanInventory();
            reconcileComparison();
            void refreshIcons();
            return next;
          }}
          onClose={() => setUninstallTarget(null)}
          onCompleted={(summaryText, incomplete) => {
            setUninstallTarget(null);
            closeQuickLook();
            showToast(incomplete ? "err" : "ok", summaryText);
            void handleRescan({ afterChange: true });
          }}
        />
      )}

      {installRequest && <InstallReviewModal request={installRequest} isMac={isMac}
        onDirectoryAdded={applyConfig}
        close={directoryAdded => {
          setInstallRequest(null);
          if (directoryAdded) void handleRescan({ afterChange: true });
        }} started={state => {
          setInstallRequest(null);
          closeQuickLook();
          if (installRequest.machine === selectedID.current) {
            const submitted = new Set(state.tasks.map(task => task.appId));
            setChosen(prev => prev.filter(item => !submitted.has(item.appId)));
          }
          setInstallBatch(state);
          setBatchSource({machine: installRequest.machine, items: installRequest.items});
          setProgressDelayed(false);
          setStoppingInstall(false);
          setShowInstallModal(true);
          if (!state.running) finishInstall(state, true);
        }}/>}
      {/* A fast lookup may open its suggestion before the confirmation finishes closing. */}
      {review && <ActionReview key={review.title} review={review}
        close={() => setReview(current => current === review ? null : current)} />}

      {showSelfUpdateModal && (
        <SelfUpdateModal
          appVersion={appVersion}
          info={selfUpdateInfo}
          state={selfUpdateState}
          checking={checkingSelfUpdate}
          action={clientAction}
          onCancelUpdate={() => void handleCancelSelfUpdate()}
          onCheckAgain={() => void handleCheckSelfUpdate(true)}
          onStartUpdate={() => void handleStartSelfUpdate()}
          onClose={() => setShowSelfUpdateModal(false)}
        />
      )}

      {installBatch && showInstallModal && (
        <InstallProgressModal
          initialState={installBatch}
          progressDelayed={progressDelayed}
          onRetry={retryItems.length ? () => {
            if (pendingComparison.current || localScan.current || selectedID.current !== batchSource?.machine) return;
            setShowInstallModal(false);
            reviewInstall(retryItems);
          } : undefined}
          stopping={stoppingInstall}
          onCancel={handleCancelInstall}
          onClose={() => setShowInstallModal(false)}
          onRefresh={refreshFromTask}
          onView={viewInstalledApp}
        />
      )}
    </div>
  );
}
