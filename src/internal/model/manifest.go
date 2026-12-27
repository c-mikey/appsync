package model

import "time"

const CurrentSchemaVersion = "1.0"

// InstallKind 描述软件的安装形态
type InstallKind string

const (
	InstallKindUnknown    InstallKind = "unknown"
	InstallKindInstaller  InstallKind = "installer"
	InstallKindPortable   InstallKind = "portable"
	InstallKindMSIX       InstallKind = "msix"
	InstallKindPkgManager InstallKind = "pkg_manager"
)

// PedigreeTier 描述本地静态身世提取的置信分层
type PedigreeTier string

const (
	Tier1Exact   PedigreeTier = "tier1_exact"
	Tier2Clues   PedigreeTier = "tier2_clues"
	Tier3Unknown PedigreeTier = "tier3_unknown"
)

// SourceStatus 描述来源识别状态
type SourceStatus string

const (
	SourceIdentified SourceStatus = "identified"
	SourceNeedsAI    SourceStatus = "needs_ai"
	SourceUnresolved SourceStatus = "unresolved"
)

// UserState 描述用户对该软件的同步意愿
type UserState string

const (
	StateTracked UserState = "tracked"
	StateIgnored UserState = "ignored"
	StatePinned  UserState = "pinned"
)

// SourceInfo 软件安装/更新来源元数据
type SourceInfo struct {
	Kind            string  `json:"kind"` // winget | github_release | official_web | msix | release_backup | cloud_share | unknown
	WingetID        string  `json:"wingetId,omitempty"`
	GitHubRepo      string  `json:"githubRepo,omitempty"`
	MSIXFamily      string  `json:"msixFamily,omitempty"`
	HomepageURL     string  `json:"homepageUrl,omitempty"`
	DownloadPageURL string  `json:"downloadPageUrl,omitempty"`
	ShareCode       string  `json:"shareCode,omitempty"` // 网盘分享提取码（仅在用户主动保留时记录）
	Confidence      float64 `json:"confidence"`
	ResolvedBy      string  `json:"resolvedBy,omitempty"` // registry_url | go_buildinfo | electron_meta | msix | zone_id | browser_hist | cloud_clip | ai_engine | manual
	Notes           string  `json:"notes,omitempty"`
}

// BackupAsset 指向同一私有仓库 GitHub Releases Assets 的兜底包
type BackupAsset struct {
	RepositoryKey string `json:"repositoryKey,omitempty"`
	Version       string `json:"version,omitempty"`
	ReleaseTag    string `json:"releaseTag"`
	AssetName     string `json:"assetName"`
	AssetID       int64  `json:"assetId,omitempty"`
	APIURL        string `json:"apiUrl,omitempty"`
	SHA256        string `json:"sha256"`
	SizeBytes     int64  `json:"sizeBytes"`
	UploadedAt    string `json:"uploadedAt"`
}

// UsageSignals 用于判断软件是否「真正用过」的本地痕迹
type UsageSignals struct {
	HasShortcut    bool `json:"hasShortcut"`
	UserAssistRuns int  `json:"userAssistRuns"`
	InMuiCache     bool `json:"inMuiCache"`
}

// AppEntry 单个软件的标准化清单条目
type AppEntry struct {
	AppID                  string       `json:"appId"`
	DisplayName            string       `json:"displayName"`
	Version                string       `json:"version,omitempty"`
	Publisher              string       `json:"publisher,omitempty"`
	PEProductName          string       `json:"peProductName,omitempty"`
	SignerSubject          string       `json:"signerSubject,omitempty"`
	InstallKind            InstallKind  `json:"installKind"`
	DiscoverySource        string       `json:"discoverySource"` // registry | shortcut | muicache | portable_dir
	ActuallyUsed           bool         `json:"actuallyUsed"`
	Usage                  UsageSignals `json:"usage"`
	InstallPath            string       `json:"installPath,omitempty"` // 脱敏后的路径（含 %USERPROFILE% 等）
	ExeName                string       `json:"exeName,omitempty"`
	PedigreeTier           PedigreeTier `json:"pedigreeTier"`
	SourceStatus           SourceStatus `json:"sourceStatus"`
	ExactSignals           []string     `json:"exactSignals,omitempty"`
	ClueSignals            []string     `json:"clueSignals,omitempty"`
	Source                 SourceInfo   `json:"source"`
	BackupAsset            *BackupAsset `json:"backupAsset,omitempty"`
	CustomLocked           bool         `json:"customLocked,omitempty"` // 锁定为自定义/非官方来源，不自动检查或用官版覆盖
	LocationUnavailable    bool         `json:"locationUnavailable,omitempty"`
	PortableShareAvailable bool         `json:"portableShareAvailable,omitempty"`
	UserState              UserState    `json:"userState"`
	LastSeenAt             string       `json:"lastSeenAt"`
}

// MachineManifest 单台设备的软件清单（对应 machines/<machineId>.json）
type MachineManifest struct {
	SchemaVersion string `json:"schemaVersion"`
	MachineID     string `json:"machineId"`
	MachineName   string `json:"machineName"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	UpdatedAt     string `json:"updatedAt"`
	// Only the absence of package inventory is shared, never the local error.
	StoreScanIncomplete bool       `json:"storeScanIncomplete,omitempty"`
	Apps                []AppEntry `json:"apps"`
}

// ScanSummary 本次本地扫描的汇总统计
type ScanSummary struct {
	StoreScanError  string `json:"storeScanError,omitempty"`
	ScannedAt       string `json:"scannedAt"`
	DurationMs      int64  `json:"durationMs"`
	TotalFound      int    `json:"totalFound"`
	ActuallyUsed    int    `json:"actuallyUsed"`
	RegistryCount   int    `json:"registryCount"`
	PortableCount   int    `json:"portableCount"`
	Tier1ExactCount int    `json:"tier1ExactCount"`
	Tier2CluesCount int    `json:"tier2CluesCount"`
	Tier3Count      int    `json:"tier3Count"`
}

// ScanResult 扫描接口完整返回体
type ScanResult struct {
	Summary      ScanSummary     `json:"summary"`
	Manifest     MachineManifest `json:"manifest"`
	SharedAppIDs []string        `json:"sharedAppIds"` // 本机预览，按实际配对清单生成，不随清单传输
}

// DiffStatus 对比状态
type DiffStatus string

const (
	DiffMissingOnLocal DiffStatus = "missing_on_local" // 对方有、本机无（待同步安装）
	DiffOutdatedLocal  DiffStatus = "outdated_local"   // 两机都有、对方版本更新
	DiffLocalOnly      DiffStatus = "local_only"       // 本机有、对方无
	DiffSynced         DiffStatus = "synced"           // 两机一致
	DiffLocalNewer     DiffStatus = "local_newer"
	DiffVersionUnknown DiffStatus = "version_unknown"
	DiffAmbiguous      DiffStatus = "ambiguous"
)

// DiffItem 单条双机对比差异
type DiffItem struct {
	AppID                string     `json:"appId"`
	DisplayName          string     `json:"displayName"`
	Status               DiffStatus `json:"status"`
	LocalVersion         string     `json:"localVersion,omitempty"`
	RemoteVersion        string     `json:"remoteVersion,omitempty"`
	RemoteApp            *AppEntry  `json:"remoteApp,omitempty"`
	LocalApp             *AppEntry  `json:"localApp,omitempty"`
	InstallBlockedReason string     `json:"installBlockedReason,omitempty"`
	InstallTargetPath    string     `json:"installTargetPath,omitempty"`
	InstallChannel       string     `json:"installChannel,omitempty"`
}

// DiffResult 两台机器清单对比结果
type DiffResult struct {
	LocalMachineID            string     `json:"localMachineId"`
	LocalMachineName          string     `json:"localMachineName"`
	RemoteMachineID           string     `json:"remoteMachineId"`
	RemoteMachineName         string     `json:"remoteMachineName"`
	ComparedAt                string     `json:"comparedAt"`
	MissingCount              int        `json:"missingCount"`
	OutdatedCount             int        `json:"outdatedCount"`
	LocalOnlyCount            int        `json:"localOnlyCount"`
	SyncedCount               int        `json:"syncedCount"`
	LocalNewerCount           int        `json:"localNewerCount"`
	VersionUnknownCount       int        `json:"versionUnknownCount"`
	AmbiguousCount            int        `json:"ambiguousCount"`
	Freshness                 string     `json:"freshness"`
	RemoteUpdatedAt           string     `json:"remoteUpdatedAt"`
	RemoteStoreScanIncomplete bool       `json:"remoteStoreScanIncomplete,omitempty"`
	RefreshError              string     `json:"refreshError,omitempty"`
	Items                     []DiffItem `json:"items"`
}

// NowRFC3339 统一时间戳格式
func NowRFC3339() string {
	return time.Now().Format(time.RFC3339)
}
