import * as AppService from "../bindings/github.com/appsync-project/appsync/internal/service/appservice";
import type {
  AIHealthStatus,
  APIPreset,
  BackupAsset,
  BatchIdentifyState,
  CheckAllUpdatesResult,
  CLIInstallResult,
  CleanResult,
  ConnectionTestResult,
  DiffResult,
  DiscoveredPeer,
  GitSyncStatus,
  IdentifyResult,
  InspectExeResult,
  InstallBatchState,
  InstallReview,
  LeftoverItem,
  LeftoverScanResult,
  MachineSummary,
  PeerConnectResult,
  ProviderKind,
  PublicConfig,
  SaveConfigRequest,
  ScanResult,
  SelfUpdateInfo,
  SelfUpdateState,
  ShareStatus,
  StandardUninstallResult,
  UninstallPlan,
  WatcherStatus,
} from "./types";

export const api = {
  getConfig: () => AppService.GetConfig() as unknown as Promise<PublicConfig>,
  saveConfig: (req: SaveConfigRequest) =>
    AppService.SaveConfig(req as never) as unknown as Promise<PublicConfig>,
  getAPIPresets: () => AppService.GetAPIPresets() as unknown as Promise<APIPreset[]>,
  scanLocalApps: () => AppService.ScanLocalApps() as unknown as Promise<ScanResult>,
  getAppIcons: () => AppService.GetAppIcons() as unknown as Promise<Record<string, string>>,
  getLastScan: () => AppService.GetLastScan() as unknown as Promise<ScanResult>,
  probeAIProviders: () =>
    AppService.ProbeAIProviders() as unknown as Promise<AIHealthStatus[]>,
  installAgentCLI: (kind: ProviderKind) =>
    AppService.InstallAgentCLI(kind as never) as unknown as Promise<CLIInstallResult>,
  installNodeJSLTS: () =>
    AppService.InstallNodeJSLTS() as unknown as Promise<CLIInstallResult>,
  launchAgentCLILogin: (kind: ProviderKind) =>
    AppService.LaunchAgentCLILogin(kind as never),
  testAIConnection: (kind?: ProviderKind) =>
    AppService.TestAIConnection((kind || "") as never) as unknown as Promise<ConnectionTestResult>,
  identifyAppWithAI: (appId: string) =>
    AppService.IdentifyAppWithAI(appId) as unknown as Promise<IdentifyResult>,
  updateAppSource: (
    appId: string,
    githubRepo: string,
    wingetId: string,
    homepageUrl: string,
    downloadPageUrl: string,
    shareCode: string
  ) =>
    AppService.UpdateAppSource(
      appId,
      githubRepo,
      wingetId,
      homepageUrl,
      downloadPageUrl,
      shareCode
    ) as unknown as Promise<ScanResult>,
  startBatchIdentifyForApps: (ids: string[]) =>
    AppService.StartBatchIdentifyForApps(ids) as unknown as Promise<BatchIdentifyState>,
  startBatchIdentify: (maxCount = 0) =>
    AppService.StartBatchIdentify(maxCount) as unknown as Promise<BatchIdentifyState>,
  cancelBatchIdentify: () =>
    AppService.CancelBatchIdentify() as unknown as Promise<BatchIdentifyState>,
  getBatchIdentifyState: () =>
    AppService.GetBatchIdentifyState() as unknown as Promise<BatchIdentifyState>,
  syncNow: (confirmedRemoteURL: string) => AppService.SyncNow(confirmedRemoteURL) as unknown as Promise<GitSyncStatus>,
  listSyncedMachines: () =>
    AppService.ListSyncedMachines() as unknown as Promise<MachineSummary[]>,
  createDemoMachine: () =>
    AppService.CreateDemoMachine() as unknown as Promise<MachineSummary[]>,
  compareWithMachine: (remoteMachineId: string) =>
    AppService.CompareWithMachine(remoteMachineId) as unknown as Promise<DiffResult>,
  refreshComparison: (machineId: string) => AppService.RefreshComparison(machineId) as unknown as Promise<DiffResult>,
  getUninstallPlan: (appId: string) =>
    AppService.GetUninstallPlan(appId) as unknown as Promise<UninstallPlan>,
  runStandardUninstall: (appId: string, confirmationId: string) =>
    AppService.RunStandardUninstall(appId, confirmationId) as unknown as Promise<StandardUninstallResult>,
  scanAppLeftovers: (appId: string, confirmationId = "") =>
    AppService.ScanAppLeftovers(appId, confirmationId) as unknown as Promise<LeftoverScanResult>,
  cleanAppLeftovers: (appId: string, items: LeftoverItem[]) =>
    AppService.CleanAppLeftovers(appId, items as never) as unknown as Promise<CleanResult>,
  getShareStatus: () => AppService.GetShareStatus() as unknown as Promise<ShareStatus>,
  startLANShare: () => AppService.StartLANShare() as unknown as Promise<ShareStatus>,
  stopLANShare: () => AppService.StopLANShare() as unknown as Promise<ShareStatus>,
  discoverLANPeers: () => AppService.DiscoverLANPeers() as unknown as Promise<DiscoveredPeer[]>,
  createPublicPairCode: (customRelayUrl = "") =>
    AppService.CreatePublicPairCode(customRelayUrl) as unknown as Promise<ShareStatus>,
  connectByLANPeer: (ips: string[], port: number, pin: string) =>
    AppService.ConnectByLANPeer(ips, port, pin) as unknown as Promise<PeerConnectResult>,
  connectByPairCode: (code: string, customRelayUrl = "") =>
    AppService.ConnectByPairCode(code, customRelayUrl) as unknown as Promise<PeerConnectResult>,
  prepareInstall: (machine: string, ids: string[], root: string) =>
    AppService.PrepareInstall(machine, ids, root) as unknown as Promise<InstallReview>,
  startBatchInstall: (reviewId: string, appIds: string[]) =>
    AppService.StartBatchInstall(reviewId, appIds) as unknown as Promise<InstallBatchState>,
  revealInstalledApp: (appId: string) => AppService.RevealInstalledApp(appId),
  getInstallBatchState: () =>
    AppService.GetInstallBatchState() as unknown as Promise<InstallBatchState>,
  cancelInstallBatch: () =>
    AppService.CancelInstallBatch() as unknown as Promise<InstallBatchState>,
  consumePendingEnrollPath: () =>
    AppService.ConsumePendingEnrollPath() as unknown as Promise<string>,
  getWatcherStatus: () =>
    AppService.GetWatcherStatus() as unknown as Promise<WatcherStatus>,
  toggleWatcher: (enable: boolean) =>
    AppService.ToggleWatcher(enable) as unknown as Promise<WatcherStatus>,
  dismissWatcherEvent: (id: string) =>
    AppService.DismissWatcherEvent(id) as unknown as Promise<WatcherStatus>,
  pickExeForEnroll: () =>
    AppService.PickExeForEnroll() as unknown as Promise<InspectExeResult | null>,
  inspectExePath: (exePath: string) =>
    AppService.InspectExePath(exePath) as unknown as Promise<InspectExeResult>,
  confirmManualEnroll: (exePath: string, customName: string, sourceEventId = "") =>
    AppService.ConfirmManualEnroll(exePath, customName, sourceEventId) as unknown as Promise<unknown>,
  isContextMenuInstalled: () =>
    AppService.IsContextMenuInstalled() as unknown as Promise<boolean>,
  toggleContextMenu: (enable: boolean) =>
    AppService.ToggleContextMenu(enable) as unknown as Promise<boolean>,
  toggleCustomLock: (appId: string, locked: boolean) =>
    AppService.ToggleCustomLock(appId, locked) as unknown as Promise<ScanResult>,
  checkAllUpdates: () =>
    AppService.CheckAllUpdates() as unknown as Promise<CheckAllUpdatesResult>,

  getBackupScope: (appId: string) => AppService.GetBackupScope(appId) as unknown as Promise<{
    folder: string; repository: string; version: string;
  }>,
  backupAppToPrivateVault: (appId: string, folder: string, repository: string, version: string) =>
    AppService.BackupAppToPrivateVault(appId, folder, repository, version) as unknown as Promise<BackupAsset>,
  isAutoStartEnabled: () =>
    AppService.IsAutoStartEnabled() as unknown as Promise<boolean>,
  toggleAutoStart: (enable: boolean) =>
    AppService.ToggleAutoStart(enable) as unknown as Promise<boolean>,
  getAppVersion: () => AppService.GetAppVersion() as unknown as Promise<string>,
  checkAppSelfUpdate: () =>
    AppService.CheckAppSelfUpdate() as unknown as Promise<SelfUpdateInfo>,
  startAppSelfUpdate: () =>
    AppService.StartAppSelfUpdate() as unknown as Promise<SelfUpdateState>,
  getAppSelfUpdateState: () =>
    AppService.GetAppSelfUpdateState() as unknown as Promise<SelfUpdateState>,
};
