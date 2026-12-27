export type InstallKind = "installer" | "portable" | "msix" | "pkg_manager" | "unknown";
export type PedigreeTier = "tier1_exact" | "tier2_clues" | "tier3_unknown";
export type SourceStatus = "identified" | "needs_ai" | "unresolved";
export type ProviderKind =
  | "disabled"
  | "codex_cli"
  | "claude_cli"
  | "kimi_cli"
  | "qwen_cli"
  | "codebuddy_cli"
  | "gemini_cli"
  | "opencode_cli"
  | "custom_cli"
  | "openai_compat";

export interface APIPreset {
  id: string;
  name: string;
  region: "cn" | "global" | "local" | "custom";
  baseUrl: string;
  defaultModel: string;
  hint: string;
  needsKey: boolean;
}

export interface ConnectionTestResult {
  success: boolean;
  kind: ProviderKind;
  name: string;
  latencyMs: number;
  reply?: string;
  message: string;
  testedAt: string;
}

export interface SourceInfo {
  kind: string;
  wingetId?: string;
  githubRepo?: string;
  msixFamily?: string;
  homepageUrl?: string;
  downloadPageUrl?: string;
  shareCode?: string;
  confidence: number;
  resolvedBy?: string;
  notes?: string;
}

export interface BackupAsset {
  repositoryKey?: string;
  releaseTag: string;
  assetName: string;
  assetId?: number;
  apiUrl?: string;
  sha256: string;
  sizeBytes: number;
  uploadedAt: string;
}

export interface UsageSignals {
  hasShortcut: boolean;
  userAssistRuns: number;
  inMuiCache: boolean;
}

export interface AppEntry {
  appId: string;
  displayName: string;
  version?: string;
  publisher?: string;
  peProductName?: string;
  signerSubject?: string;
  installKind: InstallKind;
  discoverySource: string;
  locationUnavailable?: boolean;
  actuallyUsed: boolean;
  usage: UsageSignals;
  installPath?: string;
  exeName?: string;
  pedigreeTier: PedigreeTier;
  sourceStatus: SourceStatus;
  exactSignals?: string[];
  clueSignals?: string[];
  source: SourceInfo;
  backupAsset?: BackupAsset;
  customLocked?: boolean;
  userState: string;
  lastSeenAt: string;
}

export interface ScanSummary {
  scannedAt: string;
  durationMs: number;
  totalFound: number;
  actuallyUsed: number;
  registryCount: number;
  portableCount: number;
  storeScanError?: string;
  tier1ExactCount: number;
  tier2CluesCount: number;
  tier3Count: number;
}

export interface MachineManifest {
  schemaVersion: string;
  machineId: string;
  machineName: string;
  os: string;
  arch: string;
  updatedAt: string;
  storeScanIncomplete?: boolean;
  apps: AppEntry[];
}

export interface ScanResult {
  summary: ScanSummary;
  manifest: MachineManifest;
  sharedAppIds: string[];
}

export interface PublicConfig {
  machineId: string;
  machineName: string;
  syncRepoUrl: string;
  portableDirs: string[];
  extraDownloadDirs: string[];
  enableCloudLinkClip: boolean;
  minimizeToTrayOnClose: boolean;
  activeAiProvider: ProviderKind;
  apiPresetId: string;
  openaiBaseUrl: string;
  openaiModel: string;
  customCliCmd: string;
  customCliArgs: string;
  hasApiKey: boolean;
  hasGitHubToken: boolean;
  dataDir: string;
}

export interface SaveConfigRequest {
  machineName: string;
  syncRepoUrl: string;
  portableDirs: string[];
  extraDownloadDirs: string[];
  enableCloudLinkClip: boolean;
  minimizeToTrayOnClose: boolean;
  activeAiProvider: ProviderKind;
  apiPresetId: string;
  openaiBaseUrl: string;
  openaiModel: string;
  customCliCmd: string;
  customCliArgs: string;
  apiKey?: string;
  githubToken?: string;
}

export interface AIHealthStatus {
  kind: ProviderKind;
  category: "cli" | "api";
  name: string;
  available: boolean;
  detail: string;
  pathOrUrl?: string;
}

export interface CLIInstallResult {
  success: boolean;
  kind: ProviderKind;
  name: string;
  message: string;
  installedPath?: string;
  detail?: string;
  needsNodeJs?: boolean;
  usedMirror?: boolean;
  docsUrl?: string;
}

export interface IdentifyResult {
  adopted?: boolean;
  wingetId?: string;
  githubRepo?: string;
  homepageUrl?: string;
  downloadPageUrl?: string;
  confidence: number;
  safetyLevel: "green" | "yellow" | "red";
  reason: string;
  providerUsed: string;
}

export interface GitSyncStatus {
  success: boolean;
  message: string;
  repoDir: string;
  remoteUrl: string;
  syncedAt: string;
}

export interface MachineSummary {
  machineId: string;
  machineName: string;
  updatedAt: string;
  appCount: number;
  isCurrent: boolean;
  refreshMode?: "direct" | "relay" | "incoming" | "cloud" | "saved";
}

export type DiffStatus = "missing_on_local" | "outdated_local" | "local_only" | "synced" | "local_newer" | "version_unknown" | "ambiguous";

export interface DiffItem {
  appId: string;
  displayName: string;
  status: DiffStatus;
  installBlockedReason?: string;
  installTargetPath?: string;
  installChannel?: string;
  localVersion?: string;
  remoteVersion?: string;
  remoteApp?: AppEntry;
  localApp?: AppEntry;
}

export interface DiffResult {
  localMachineId: string;
  localMachineName: string;
  remoteMachineId: string;
  remoteMachineName: string;
  comparedAt: string;
  missingCount: number;
  outdatedCount: number;
  localOnlyCount: number;
  syncedCount: number;
  localNewerCount: number;
  versionUnknownCount: number;
  ambiguousCount: number;
  freshness: "live" | "cached";
  remoteUpdatedAt: string;
  remoteStoreScanIncomplete?: boolean;
  refreshError?: string;
  items: DiffItem[];
}

export type LeftoverKind = "directory" | "file" | "shortcut" | "reg_key" | "reg_value";

export interface LeftoverItem {
  id: string;
  kind: LeftoverKind;
  path: string;
  valueName: string;
  sizeBytes: number;
  confidence: "high" | "medium";
  reason: string;
  preSelected: boolean;
}

export interface UninstallPlan {
  appId: string;
  displayName: string;
  confirmationId?: string;
  version?: string;
  installScope?: string;
  installKind: InstallKind;
  hasUninstaller: boolean;
  unavailableReason?: string;
  canOpenInstalledApps?: boolean;
  quietUninstaller?: boolean;
  uninstallCmd?: string;
  installDir?: string;
  msixFamily?: string;
  recommendedFlow: "standard_then_scan" | "msix_only" | "portable_direct_scan" | "unavailable";
}

export interface StandardUninstallResult {
  success: boolean;
  message: string;
  skipped: boolean;
  exitCode: number;
  reviewPending?: boolean;
}

export interface LeftoverScanResult {
  appId: string;
  displayName: string;
  scannedAt: string;
  durationMs: number;
  totalItems: number;
  totalSizeBytes: number;
  items: LeftoverItem[];
}

export interface CleanItemResult {
  path: string;
  valueName?: string;
  success: boolean;
  message: string;
}

export interface CleanResult {
  deletedCount: number;
  failedCount: number;
  freedBytes: number;
  regBackupDir?: string;
  details: CleanItemResult[];
}

export interface IncomingPeerEvent {
  seq: number;
  machineId: string;
  machineName: string;
  appCount: number;
  iconCount: number;
  mode: "lan_direct" | "public_relay";
  pairedAt: string;
}

export interface ShareStatus {
  hosting: boolean;
  port: number;
  lanIps: string[];
  lanPin: string;
  directShareKey: string;
  publicPairCode: string;
  publicState?: "idle" | "waiting" | "paired" | "expired";
  publicExpiresAt?: string;
  publicRelayUrl: string;
  publicReadyAt?: string;
  waitingForPeer?: boolean;
  lastIncomingPeer?: IncomingPeerEvent;
}

export type ShareActivity = Pick<ShareStatus, "hosting" | "waitingForPeer" | "lastIncomingPeer"> & {
  peerScanRevision?: number;
};

export interface LANAuthorization {
  machineId: string;
  machineName: string;
  pairedAt: string;
}

export interface DiscoveredPeer {
  machineId: string;
  machineName: string;
  ips: string[];
  port: number;
  appCount: number;
  lastSeenAt: string;
}

export interface PairedPeerInfo {
  machineId: string;
  machineName: string;
  baseUrl?: string;
  authToken?: string;
  mode: "lan_direct" | "public_relay";
  pairedAt: string;
}

export interface PeerConnectResult {
  success: boolean;
  message: string;
  machineId: string;
  machineName: string;
  appCount: number;
  iconCount?: number;
  mode: "lan_direct" | "public_relay";
  peerInfo?: PairedPeerInfo;
}

export interface BatchIdentifyState {
  skipped?: number;
  cancelled?: boolean;
  running: boolean;
  total: number;
  completed: number;
  succeeded: number;
  failed: number;
  currentApp: string;
  lastError?: string;
  logs: string[];
}

export type InstallTaskStatus =
  | "queued"
  | "resolving"
  | "downloading"
  | "verifying"
  | "installing"
  | "done"
  | "opened_browser"
  | "opened_store"
  | "unverified"
  | "cancelled"
  | "failed";

export interface InstallReviewItem {
  appId: string;
  displayName: string;
  version: string;
  localVersion: string;
  channel: string;
  source: string;
  kind: string;
  tag: string;
  prerelease?: boolean;
  manualUrl?: string;
  alternative?: string;
  downloadUrl?: string;
  file: string;
  digest: string;
  target: string;
  chooseRoot: boolean;
  reason: string;
}

export interface InstallReview {
  id: string;
  root: string;
  roots: string[];
  items: InstallReviewItem[];
}

export interface InstallTask {
  unpacked?: boolean;
  appId: string;
  verifiedAppId?: string;
  detectedAppId?: string;
  detectedVersion?: string;
  displayName: string;
  status: InstallTaskStatus;
  channel: string;
  progress: number;
  message: string;
  sha256?: string;
  signer?: string;
  targetPath?: string;
  expectedVersion?: string;
}

export interface InstallBatchState {
  refreshError?: string;
  running: boolean;
  startedAt?: string;
  finishedAt?: string;
  total: number;
  completed: number;
  succeeded: number;
  failed: number;
  tasks: InstallTask[];
}

export type WatcherEventKind =
  | "download_detected"
  | "portable_extracted"
  | "registry_installed"
  | "manual_enrolled"
  | "cloud_link_captured";

export interface CapturedEvent {
  id: string;
  timestamp: string;
  kind: WatcherEventKind;
  appName: string;
  fileName?: string;
  displayPath?: string;
  rawPath?: string;
  sourceUrl?: string;
  shareCode?: string;
  sourceDomain?: string;
  linkedArchive?: string;
  status: "new" | "enrolled" | "dismissed";
}

export interface WatcherStatus {
  storageError?: string;
  running: boolean;
  downloadsDir: string;
  extraDownloadDirs: string[];
  portableDirs: string[];
  enableCloudLinkClip: boolean;
  startedAt?: string;
  lastCheckAt?: string;
  totalCaptured: number;
  recentEvents: CapturedEvent[];
}

export interface UpdateInfo {
  failed?: boolean;
  appId: string;
  displayName: string;
  currentVersion: string;
  latestVersion: string;
  hasUpdate: boolean;
  skippedLocked: boolean;
  releaseUrl?: string;
  checkedAt: string;
  message: string;
}

export interface CheckAllUpdatesResult {
  checkedCount: number;
  updatesFound: number;
  skippedLocked: number;
  checkedAt: string;
  results: Record<string, UpdateInfo>;
}

export interface InspectExeResult {
  confirmationId: string;
  rawExePath: string;
  displayPath: string;
  suggestedName: string;
  version: string;
  publisher: string;
  signer: string;
  exactSignals: string[];
  source: SourceInfo;
  alreadyKnown: boolean;
}

export interface SelfUpdateInfo {
  currentVersion: string;
  latestVersion: string;
  hasUpdate: boolean;
  releaseTitle?: string;
  releaseNotes?: string;
  releaseUrl?: string;
  assetName?: string;
  downloadUrl?: string;
  assetSize?: number;
  expectedSha256?: string;
  publishedAt?: string;
  checkedAt: string;
  note?: string;
}

export interface SelfUpdateState {
  stage:
    | "idle"
    | "checking"
    | "downloading"
    | "verifying"
    | "applying"
    | "restarting"
    | "up_to_date"
    | "error";
  progress: number;
  message: string;
  downloaded: number;
  totalBytes: number;
  info?: SelfUpdateInfo;
  error?: string;
}
