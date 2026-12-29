package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/ai"
	"github.com/appsync-project/appsync/internal/autostart"
	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/selfupdate"
	"github.com/appsync-project/appsync/internal/syncer"
	"github.com/appsync-project/appsync/internal/uninstaller"
	"github.com/appsync-project/appsync/internal/watcher"
)

// AppOverride 保存在本地 data/app-overrides.json 的个性化标记（AI/手动修正来源、自定义锁定、私有兜底包）
type AppOverride struct {
	Identity     *overrideIdentity  `json:"identity,omitempty"`
	CustomLocked bool               `json:"customLocked,omitempty"`
	BackupAsset  *model.BackupAsset `json:"backupAsset,omitempty"`
	Source       *model.SourceInfo  `json:"source,omitempty"`
	SourceStatus model.SourceStatus `json:"sourceStatus,omitempty"`
	PedigreeTier model.PedigreeTier `json:"pedigreeTier,omitempty"`
}

// BatchIdentifyState 批量 AI 查源的实时进度
type BatchIdentifyState struct {
	Running    bool     `json:"running"`
	Total      int      `json:"total"`
	Completed  int      `json:"completed"`
	Succeeded  int      `json:"succeeded"`
	Failed     int      `json:"failed"`
	Skipped    int      `json:"skipped"`
	Cancelled  bool     `json:"cancelled"`
	CurrentApp string   `json:"currentApp"`
	LastError  string   `json:"lastError,omitempty"`
	Logs       []string `json:"logs"`
}

// PeerConnectResult 通过配对码连接对方电脑后的返回结果
type PeerConnectResult struct {
	Success     bool   `json:"success"`
	Message     string `json:"message"`
	MachineID   string `json:"machineId"`
	MachineName string `json:"machineName"`
	AppCount    int    `json:"appCount"`
	IconCount   int    `json:"iconCount"`
	Mode        string `json:"mode"` // lan_direct | public_relay
}

// AppService 暴露给 Wails v3 前端调用的核心业务服务（自动生成 TypeScript 绑定）
type cleanupSession struct {
	id       string
	meta     scanner.LocalAppMeta
	expires  time.Time
	portable bool
	target   uninstaller.UninstallTarget
	preview  []uninstaller.LeftoverItem
}

type AppService struct {
	cleanupMu               sync.Mutex
	cleanup                 cleanupSession
	mu                      sync.RWMutex
	uninstallReviewRevision uint64
	pendingUninstall        uninstallConfirmation
	scanMu                  scanGate
	updateMu                sync.Mutex
	updateGeneration        uint64
	updateCancel            context.CancelFunc
	clientUpdateMu          sync.Mutex
	sourceRevision          map[string]uint64
	pendingInstall          *installPlan
	pendingBackup           *backupReview
	pendingEnrollment       *enrollmentReview
	confirmedDiffs          map[string]model.DiffResult
	pairedStoreMu           sync.Mutex
	peerCacheMu             sync.Mutex
	localIconMu             sync.Mutex
	checkedUpdates          map[string]checkedUpdate
	store                   *config.Store
	lastScan                *model.ScanResult
	peerScanRevision        uint64
	localMeta               map[string]scanner.LocalAppMeta // 仅存内存，绝不同步至 GitHub
	peerIcons               map[string]map[string]string    // machineId -> appId -> data:image/png;base64,...
	peerMgr                 *peer.Manager
	installMgr              *installer.Manager
	watchEng                *watcher.Engine
	selfUpdMgr              *selfupdate.Manager
	quitFn                  func()
	readyFn                 func()
	batchAIState            BatchIdentifyState
	batchAICancel           context.CancelFunc
	pendingEnroll           string
}

func NewAppService(store *config.Store) *AppService {
	svc := &AppService{
		store:      store,
		localMeta:  make(map[string]scanner.LocalAppMeta),
		peerIcons:  make(map[string]map[string]string),
		installMgr: installer.NewManager(filepath.Join(store.DataDir(), "downloads")),
		watchEng:   watcher.NewEngine(store.DataDir()),
		selfUpdMgr: selfupdate.NewManager(),
	}
	svc.loadAllPeerIconsFromDisk()
	// 保留用户的本机记录选项。下载记录不会用来推断软件来源。
	if cfg, err := store.Load(); err == nil && !cfg.WatcherPaused {
		svc.watchEng.Start(svc.portableRoots(cfg.PortableDirs), cfg.ExtraDownloadDirs, cfg.EnableCloudLinkClip)
	}
	svc.peerMgr = peer.NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return svc.sharedScan(false)
	})
	svc.peerMgr.SetSummaryProvider(svc.shareSummary)
	svc.peerMgr.SetOnLANRouteChanged(svc.saveLANAuthorizationState)
	svc.peerMgr.SetFreshManifestProviderWithContext(func(ctx context.Context) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return svc.sharedScanWithContext(ctx, true)
	})
	svc.peerMgr.SetPortableRootsProvider(func() []string {
		cfg, err := svc.store.Load()
		if err != nil {
			return nil
		}
		return svc.portableRoots(cfg.PortableDirs)
	})
	svc.peerMgr.SetIconProvider(func() map[string]string {
		return scanner.CompactIconsForTransfer(svc.extractLocalAppIcons(true), 48, 0)
	})
	svc.peerMgr.SetOnIncomingPeer(func(bundle peer.PeerBundle, _ peer.PairedPeerInfo) error {
		if err := svc.savePairedBundle(bundle); err != nil {
			return err
		}
		return svc.savePairedPeersToDisk()
	})
	svc.loadPairedPeersFromDisk()
	svc.restoreLANRevocations()
	return svc
}

// GetConfig 获取当前脱敏配置
func (s *AppService) GetConfig() (*config.PublicConfig, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	return s.store.ToPublic(cfg), nil
}

// SaveConfig 保存本地配置与 DPAPI 加密后的 API Key / GitHub Token
func (s *AppService) SaveConfig(req config.SaveConfigRequest) (*config.PublicConfig, error) {
	pub, err := s.store.Update(req)
	if err == nil && pub != nil {
		s.watchEng.UpdateOptions(s.portableRoots(pub.PortableDirs), pub.ExtraDownloadDirs, pub.EnableCloudLinkClip)
	}
	return pub, err
}

func (s *AppService) pairedPeersPath() string {
	return filepath.Join(s.store.DataDir(), "paired-peers.json")
}

func (s *AppService) savePairedPeersToDisk() error {
	if s.peerMgr == nil {
		return nil
	}
	s.pairedStoreMu.Lock()
	defer s.pairedStoreMu.Unlock()
	return writePrivateJSON(s.pairedPeersPath(), s.peerMgr.AllPairedPeers())
}

func (s *AppService) loadPairedPeersFromDisk() {
	if s.peerMgr == nil {
		return
	}
	raw, err := os.ReadFile(s.pairedPeersPath())
	if err != nil {
		return
	}
	var peers map[string]peer.PairedPeerInfo
	if json.Unmarshal(raw, &peers) == nil && len(peers) > 0 {
		s.peerMgr.LoadPairedPeers(peers)
	}
}

func (s *AppService) peerIconsDir() string {
	return filepath.Join(s.store.DataDir(), "peer-icons")
}

func (s *AppService) savePeerIcons(machineID string, icons map[string]string) {
	if machineID == "" {
		return
	}
	clean := make(map[string]string, len(icons))
	for k, v := range icons {
		if scanner.IsUsableAppIcon(v) {
			clean[k] = v
		}
	}
	s.mu.Lock()
	if s.peerIcons == nil {
		s.peerIcons = make(map[string]map[string]string)
	}
	s.peerIcons[machineID] = clean
	s.mu.Unlock()

	dir := s.peerIconsDir()
	_ = os.MkdirAll(dir, 0o755)
	safeName := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "..", "_").Replace(machineID) + ".json"
	if raw, err := json.Marshal(clean); err == nil {
		_ = os.WriteFile(filepath.Join(dir, safeName), raw, 0o644)
	}
}

func (s *AppService) loadAllPeerIconsFromDisk() {
	entries, err := os.ReadDir(s.peerIconsDir())
	if err != nil {
		return
	}
	loaded := make(map[string]map[string]string)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.peerIconsDir(), e.Name()))
		if err != nil {
			continue
		}
		var m map[string]string
		if json.Unmarshal(raw, &m) == nil && len(m) > 0 {
			machineID := strings.TrimSuffix(e.Name(), ".json")
			// Older caches can keep icons for entries filtered out on read.
			if manifest, err := syncer.LoadMachineByID(s.peerCacheDir(), machineID); err == nil {
				m = peer.ManifestIcons(*manifest, m)
			}
			for id, data := range m {
				if !scanner.IsUsableAppIcon(data) {
					delete(m, id)
				}
			}
			loaded[machineID] = m
		}
	}
	if len(loaded) > 0 {
		s.mu.Lock()
		for k, v := range loaded {
			s.peerIcons[k] = v
		}
		s.mu.Unlock()
	}
}

// PrepareInitialInventory overlaps the same fresh scan requested by the UI
// with WebView startup. Never restore a stale inventory from a previous run.
func PrepareInitialInventory(s *AppService) {
	s.extractLocalAppIcons(false)
}

func (s *AppService) extractLocalAppIcons(sharedOnly bool) map[string]string {
	if _, err := s.GetLastScan(); err != nil {
		return map[string]string{}
	}
	// Serialize cold extraction into the same cache, independent of s.mu.
	s.localIconMu.Lock()
	defer s.localIconMu.Unlock()
	s.mu.RLock()
	metaCopy := make(map[string]scanner.LocalAppMeta, len(s.localMeta))
	if sharedOnly {
		if s.lastScan != nil {
			for _, app := range usedManifest(s.lastScan.Manifest).Apps {
				if meta, ok := s.localMeta[app.AppID]; ok {
					metaCopy[app.AppID] = meta
				}
			}
		}
	} else {
		for k, v := range s.localMeta {
			metaCopy[k] = v
		}
	}
	s.mu.RUnlock()
	cacheDir := filepath.Join(s.store.DataDir(), "icons")
	return scanner.ExtractAppIconsBatch(context.Background(), cacheDir, metaCopy)
}

// GetAppIcons keeps local IDs separate from device-scoped peer icons. A missing
// icon must never be filled by another machine's app with a colliding ID.
func (s *AppService) GetAppIcons() map[string]string {
	localIcons := s.extractLocalAppIcons(false)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for machine, iconMap := range s.peerIcons {
		for appID, dataURL := range iconMap {
			localIcons[peerIconKey(machine, appID)] = dataURL
		}
	}
	return localIcons
}

func peerIconKey(machine, appID string) string {
	return "peer:" + machine + ":" + appID
}

// GetLastScan 返回最近一次扫描缓存（无缓存则自动触发一次扫描）
func (s *AppService) GetLastScan() (*model.ScanResult, error) {
	s.mu.RLock()
	cached := s.lastScan
	s.mu.RUnlock()
	if cached != nil {
		return cached, nil
	}
	// Another reader or an explicit refresh may have filled the cache while
	// this first read waited. Installation and removal still force fresh scans.
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	s.mu.RLock()
	cached = s.lastScan
	s.mu.RUnlock()
	if cached != nil {
		return cached, nil
	}
	return s.scanLocalAppsLocked(context.Background())
}

// GetAPIPresets 返回国内外主流大模型一键预设（DeepSeek / Kimi / 阿里百炼 / 腾讯混元 / 智谱 / 豆包 / OpenAI / Ollama 等）
func (s *AppService) GetAPIPresets() []ai.APIPreset {
	return ai.BuiltinAPIPresets()
}

func (s *AppService) buildProvider(cfg *config.AppConfig, kind ai.ProviderKind) (ai.Provider, error) {
	switch kind {
	case ai.ProviderCodexCLI:
		return ai.NewCodexCLIProvider(), nil
	case ai.ProviderClaudeCLI:
		return ai.NewClaudeCLIProvider(), nil
	case ai.ProviderKimiCLI:
		return ai.NewKimiCLIProvider(), nil
	case ai.ProviderQwenCLI:
		return ai.NewQwenCLIProvider(), nil
	case ai.ProviderCodeBuddyCLI:
		return ai.NewCodeBuddyCLIProvider(), nil
	case ai.ProviderGeminiCLI:
		return ai.NewGeminiCLIProvider(), nil
	case ai.ProviderOpenCodeCLI:
		return ai.NewOpenCodeCLIProvider(), nil
	case ai.ProviderCustomCLI:
		return ai.NewCustomCLIProvider(cfg.CustomCLICmd, cfg.CustomCLIArgs), nil
	case ai.ProviderOpenAICompat:
		return ai.NewOpenAICompatProvider(ai.OpenAICompatConfig{
			PresetID: cfg.APIPresetID,
			BaseURL:  cfg.OpenAIBaseURL,
			APIKey:   s.store.DecryptAPIKey(cfg),
			Model:    cfg.OpenAIModel,
		}), nil
	default:
		return nil, errors.New("请先在「设置 → AI 查源」中选择查源方式")
	}
}

// ProbeAIProviders 探测本机全部支持的国内外 Agent CLI 与 API Key 配置状态
func (s *AppService) ProbeAIProviders() []ai.HealthStatus {
	ctx := context.Background()
	cfg, _ := s.store.Load()
	apiKey := s.store.DecryptAPIKey(cfg)

	providers := make([]ai.Provider, 0, 10)
	for _, cli := range ai.AllBuiltinCLIProviders() {
		providers = append(providers, cli)
	}
	if cfg != nil && cfg.CustomCLICmd != "" {
		providers = append(providers, ai.NewCustomCLIProvider(cfg.CustomCLICmd, cfg.CustomCLIArgs))
	}
	presetID, baseURL, modelName := "", "", ""
	if cfg != nil {
		presetID = cfg.APIPresetID
		baseURL = cfg.OpenAIBaseURL
		modelName = cfg.OpenAIModel
	}
	providers = append(providers, ai.NewOpenAICompatProvider(ai.OpenAICompatConfig{
		PresetID: presetID,
		BaseURL:  baseURL,
		APIKey:   apiKey,
		Model:    modelName,
	}))

	out := make([]ai.HealthStatus, 0, len(providers))
	for _, p := range providers {
		out = append(out, p.HealthCheck(ctx))
	}
	return out
}

// InstallAgentCLI 使用 npm 安装明确选择的命令行工具
func (s *AppService) InstallAgentCLI(kind ai.ProviderKind) ai.CLIInstallResult {
	return ai.InstallCLI(context.Background(), kind)
}

// InstallNodeJSLTS 通过系统内置 winget 一键静默安装 Node.js LTS，供基于 npm 的 Agent CLI 使用
func (s *AppService) InstallNodeJSLTS() ai.CLIInstallResult {
	return ai.InstallNodeJSLTS(context.Background())
}

// LaunchAgentCLILogin 打开交互式终端并自动启动对应 CLI 的登录授权流程，降低小白用户上手门槛
func (s *AppService) LaunchAgentCLILogin(kind ai.ProviderKind) error {
	return ai.LaunchCLILogin(kind)
}

// TestAIConnection 真实发送一条极简握手请求，给用户明确可信的「已连通 / 失败原因 + 延迟」反馈
func (s *AppService) TestAIConnection(kind ai.ProviderKind) (*ai.ConnectionTestResult, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if kind == "" {
		kind = cfg.ActiveAIProvider
	}
	provider, err := s.buildProvider(cfg, kind)
	if err != nil {
		res := ai.ConnectionTestResult{
			Success:  false,
			Kind:     kind,
			Name:     "未启用",
			Message:  err.Error(),
			TestedAt: model.NowRFC3339(),
		}
		return &res, nil
	}
	res := provider.TestConnection(context.Background())
	return &res, nil
}

// --- 卸载与残留清理 ---

func (s *AppService) getMeta(appID string) (scanner.LocalAppMeta, error) {
	s.mu.RLock()
	meta, ok := s.localMeta[appID]
	s.mu.RUnlock()
	if !ok {
		return scanner.LocalAppMeta{}, fmt.Errorf("未找到软件 %s 的本地卸载信息，请先刷新扫描", appID)
	}
	if meta.InstallKind == model.InstallKindUnknown || meta.InstallKind == "" {
		return scanner.LocalAppMeta{}, fmt.Errorf("安装方式待确认，请在系统设置中管理该软件")
	}
	return meta, nil
}

func (s *AppService) cleanupRoots() (string, []string, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return "", nil, err
	}
	return s.defaultPortableRoot(), s.portableRoots(cfg.PortableDirs), nil
}

func (s *AppService) lockCleanup() error {
	if !s.cleanupMu.TryLock() {
		return errors.New("正在执行备份、卸载或清理，请等待当前操作完成")
	}
	if s.installMgr != nil {
		if batch := s.installMgr.GetState(); batch.Running {
			s.cleanupMu.Unlock()
			if batch.Completed == batch.Total {
				return errors.New("正在结束安装任务，请稍后重新核对")
			}
			return errors.New("正在安装软件，请在安装完成后重新核对")
		}
	}
	if s.selfUpdMgr != nil {
		switch s.selfUpdMgr.GetState().Stage {
		case "downloading", "verifying", "applying", "restarting":
			s.cleanupMu.Unlock()
			return errors.New("AppSync 正在更新，请等待更新结束")
		}
	}
	return nil
}

// RunStandardUninstall 第一步：启动软件自带卸载程序或 MSIX 卸载并等待完成
func (s *AppService) RunStandardUninstall(appID, confirmationID string) (*uninstaller.StandardUninstallResult, error) {
	if err := s.lockCleanup(); err != nil {
		return nil, err
	}
	defer s.cleanupMu.Unlock()
	confirmation, err := s.recheckUninstallConfirmation(appID, confirmationID, false)
	if err != nil {
		return nil, err
	}
	root, dirs, err := s.cleanupRoots()
	if err != nil {
		return nil, err
	}
	s.cleanup = cleanupSession{}
	meta := confirmation.meta
	res := confirmation.target.RunStandardUninstall(context.Background(), meta, append([]string{root}, dirs...)...)
	s.startCleanupReview(meta, &res)
	return &res, nil
}

func (s *AppService) cleanupMeta(id string) (scanner.LocalAppMeta, error) {
	if err := s.checkCleanupContext(id, false); err != nil {
		return scanner.LocalAppMeta{}, err
	}
	return s.cleanup.meta, nil
}

// Called with cleanupMu held. A standard uninstall leaves review context even
// after the app disappears from inventory. Only a fresh preview can authorize cleanup.
func (s *AppService) checkCleanupContext(id string, newPreview bool) error {
	session := s.cleanup
	if session.id == "" || session.id != id || ((!newPreview || session.portable) && !time.Now().Before(session.expires)) {
		return errors.New("清理确认已失效，请重新核对卸载状态")
	}
	s.mu.RLock()
	current, exists := s.localMeta[id]
	replacement := s.hasCleanupReplacementLocked(session)
	s.mu.RUnlock()
	if replacement || (exists && !sameUninstallContext(current, session.meta)) || (session.portable && !exists) {
		return errors.New("检测到软件已重新安装或安装信息已变化，请核对当前安装状态")
	}
	if !session.portable {
		return uninstaller.VerifyRemoved(session.meta)
	}
	return nil
}

// ScanAppLeftovers prepares a fresh, single-use cleanup preview.
func (s *AppService) ScanAppLeftovers(appID, confirmationID string) (*uninstaller.LeftoverScanResult, error) {
	if err := s.lockCleanup(); err != nil {
		return nil, err
	}
	defer s.cleanupMu.Unlock()
	if confirmationID != "" {
		confirmation, err := s.recheckUninstallConfirmation(appID, confirmationID, true)
		if err != nil {
			return nil, err
		}
		s.cleanup = cleanupSession{id: appID, meta: confirmation.meta, expires: time.Now().Add(cleanupPreviewTTL), portable: true, target: confirmation.target}
	} else if s.cleanup.id != appID {
		return nil, errors.New("请先完成并确认此软件的卸载")
	}
	s.cleanup.preview = nil
	if !s.cleanup.portable {
		if _, err := s.ScanLocalApps(); err != nil {
			return nil, err
		}
	}
	root, dirs, err := s.cleanupRoots()
	if err != nil {
		return nil, err
	}
	if err := s.checkCleanupContext(appID, true); err != nil {
		return nil, err
	}
	meta := s.cleanup.meta
	if s.cleanup.portable && !s.cleanup.target.MatchesPortable(meta, root, dirs) {
		s.cleanup = cleanupSession{}
		return nil, errUninstallTargetChanged
	}
	res := s.scanCleanupTargets(meta, root, dirs)
	if err := s.checkCleanupContext(appID, true); err != nil {
		return nil, err
	}
	previewID := rand.Text()
	for i := range res.Items {
		res.Items[i].ID = fmt.Sprintf("%s-%d", previewID, i)
	}
	s.cleanup.preview = append([]uninstaller.LeftoverItem(nil), res.Items...)
	if !s.cleanup.portable {
		s.cleanup.expires = time.Now().Add(cleanupPreviewTTL)
	}
	return &res, nil
}

// CleanAppLeftovers 第三步：安全清理选中残留（文件移入 Windows 回收站，注册表先导出 .reg 备份）
func (s *AppService) CleanAppLeftovers(appID string, items []uninstaller.LeftoverItem) (*uninstaller.CleanResult, error) {
	return s.cleanAppLeftovers(appID, items, s.ScanLocalApps, uninstaller.CleanLeftovers)
}

func (s *AppService) cleanAppLeftovers(appID string, items []uninstaller.LeftoverItem,
	refreshInventory func() (*model.ScanResult, error), execute cleanupExecutor,
) (*uninstaller.CleanResult, error) {
	if err := s.lockCleanup(); err != nil {
		return nil, err
	}
	defer s.cleanupMu.Unlock()
	meta, err := s.cleanupMeta(appID)
	if err != nil {
		return nil, err
	}
	preview, err := s.takeCleanupPreview(items)
	if err != nil {
		return nil, err
	}
	root, dirs, err := s.cleanupRoots()
	if err != nil {
		return nil, err
	}
	if _, err := refreshInventory(); err != nil {
		return nil, err
	}
	if _, err := s.cleanupMeta(appID); err != nil {
		if s.cleanup.portable {
			s.cleanup = cleanupSession{}
		}
		return nil, err
	}
	current := s.scanCleanupTargets(meta, root, dirs)
	selected, err := uninstaller.ResolvePreview(items, preview, current.Items)
	if err != nil {
		return nil, err
	}
	backupRoot := filepath.Join(s.store.DataDir(), "uninstall-backups")
	res := execute(context.Background(), backupRoot, meta.DisplayName, selected, dirs, func(item uninstaller.LeftoverItem) error {
		if _, err := s.cleanupMeta(appID); err != nil {
			return err
		}
		check := uninstaller.LeftoverScanResult{Items: []uninstaller.LeftoverItem{item}}
		s.excludeSharedLeftovers(appID, &check)
		if len(check.Items) == 0 {
			return errors.New("此项目与其他应用共用，请重新核对")
		}
		if s.cleanup.portable {
			currentRoot, currentDirs, err := s.cleanupRoots()
			if err != nil {
				return err
			}
			if !s.cleanup.target.MatchesPortable(meta, currentRoot, currentDirs) {
				return errUninstallTargetChanged
			}
			return uninstaller.VerifyPortableReady(meta, currentRoot, currentDirs)
		}
		return nil
	})
	if res.FailedCount == 0 {
		s.cleanup = cleanupSession{}
	}
	return &res, nil
}

func (s *AppService) scanCleanupTargets(meta scanner.LocalAppMeta, root string, dirs []string) uninstaller.LeftoverScanResult {
	var res uninstaller.LeftoverScanResult
	if s.cleanup.portable {
		res = uninstaller.ScanManagedPortable(meta, root, dirs)
	} else {
		res = uninstaller.ScanLeftovers(context.Background(), meta, dirs)
	}
	s.excludeSharedLeftovers(meta.AppID, &res)
	return res
}

// --- 模块 1：无服务器「配对码多机互联」（局域网自动发现 + 6位PIN直连 + 公网 AES-256-GCM 加密配对码） ---

func (s *AppService) GetShareStatus() peer.ShareStatus {
	return s.peerMgr.GetStatus()
}

func (s *AppService) StartLANShare() (peer.ShareStatus, error) {
	if _, err := s.GetLastScan(); err != nil {
		return s.peerMgr.GetStatus(), err
	}
	// Paired devices may still have our previous OS-assigned port. The
	// preference is local and optional, never part of the shared manifest.
	path := filepath.Join(s.store.DataDir(), "lan-port.json")
	var previous int
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &previous) == nil {
		s.peerMgr.RestoreLANPort(previous)
	}
	status, err := s.peerMgr.StartLANShare()
	if err == nil && status.Hosting && status.Port != previous {
		_ = writePrivateJSON(path, status.Port)
	}
	return status, err
}

func (s *AppService) StopLANShare() peer.ShareStatus {
	return s.peerMgr.StopLANShare()
}

func (s *AppService) DiscoverLANPeers() []peer.DiscoveredPeer {
	cfg, _ := s.store.Load()
	selfID := ""
	if cfg != nil {
		selfID = cfg.MachineID
	}
	return peer.DiscoverLANPeers(context.Background(), selfID)
}

func (s *AppService) CreatePublicPairCode(customRelayURL string) (peer.ShareStatus, error) {
	return s.peerMgr.CreatePublicPairCode(context.Background(), customRelayURL)
}

func (s *AppService) ConnectByLANPeer(ips []string, port int, pin string) (*PeerConnectResult, error) {
	return s.finishLANPairing(s.peerMgr.ConnectByLANTarget(context.Background(), ips, port, pin))
}

// ConnectByLANDevice binds a discovery selection to the advertised computer,
// even if its previous IP address has been reassigned since discovery.
func (s *AppService) ConnectByLANDevice(ips []string, port int, pin, machineID string) (*PeerConnectResult, error) {
	return s.finishLANPairing(s.peerMgr.ConnectByLANDevice(context.Background(), ips, port, pin, machineID))
}

func (s *AppService) finishLANPairing(bundle *peer.PeerBundle, info *peer.PairedPeerInfo, err error) (*PeerConnectResult, error) {
	if err != nil {
		return nil, err
	}
	if err := s.savePairedBundle(*bundle); err != nil {
		return nil, err
	}
	if err := s.savePairedPeersToDisk(); err != nil {
		return nil, fmt.Errorf("已交换清单，但保存配对记录失败: %w", err)
	}
	return &PeerConnectResult{
		Success:     true,
		Message:     fmt.Sprintf("已收到「%s」的软件快照（%d 款软件）", bundle.Manifest.MachineName, len(bundle.Manifest.Apps)),
		MachineID:   bundle.Manifest.MachineID,
		MachineName: bundle.Manifest.MachineName,
		AppCount:    len(bundle.Manifest.Apps),
		IconCount:   len(bundle.Icons),
		Mode:        info.Mode,
	}, nil
}

func (s *AppService) ConnectByPairCode(code string, customRelayURL string) (*PeerConnectResult, error) {
	bundle, info, err := s.peerMgr.ConnectByAnyCode(context.Background(), code, customRelayURL)
	if err != nil {
		return nil, err
	}
	if err := s.savePairedBundle(*bundle); err != nil {
		return nil, err
	}
	if err := s.savePairedPeersToDisk(); err != nil {
		return nil, fmt.Errorf("已交换清单，但保存配对记录失败: %w", err)
	}
	modeTip := "已收到对方快照，并发出本机回传"
	if info.Mode == "lan_direct" {
		modeTip = "已通过局域网收到软件快照"
	}
	return &PeerConnectResult{
		Success:     true,
		Message:     fmt.Sprintf("「%s」的清单有 %d 款软件 · %s", bundle.Manifest.MachineName, len(bundle.Manifest.Apps), modeTip),
		MachineID:   bundle.Manifest.MachineID,
		MachineName: bundle.Manifest.MachineName,
		AppCount:    len(bundle.Manifest.Apps),
		IconCount:   len(bundle.Icons),
		Mode:        info.Mode,
	}, nil
}

// --- Phase 2A：后台三合一实时监听 + 手动/右键收录绿色软件 ---

func (s *AppService) SetPendingEnrollPath(exePath string) {
	s.mu.Lock()
	s.pendingEnroll = exePath
	s.mu.Unlock()
}

func (s *AppService) ConsumePendingEnrollPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pendingEnroll
	s.pendingEnroll = ""
	return p
}

// RegisterQuitHandler 注入主程序优雅退出回调（供自更新替换可执行文件后自动重启使用，使用包级函数避免暴露无意义前端绑定）
func RegisterQuitHandler(s *AppService, fn func()) {
	s.mu.Lock()
	s.quitFn = fn
	s.mu.Unlock()
}

func RegisterWindowReadyHandler(s *AppService, fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readyFn = fn
}

func (s *AppService) ReportWindowReady() {
	s.mu.Lock()
	fn := s.readyFn
	s.readyFn = nil
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// GetAppVersion 返回当前 AppSync 客户端版本号
func (s *AppService) GetAppVersion() string {
	return s.selfUpdMgr.GetCurrentVersion()
}

// CheckAppSelfUpdate 检查 GitHub Releases 是否有新版 AppSync 可更新
func (s *AppService) CheckAppSelfUpdate(ctx context.Context) (selfupdate.SelfUpdateInfo, error) {
	if !s.clientUpdateMu.TryLock() {
		return selfupdate.SelfUpdateInfo{}, errors.New("正在检查 AppSync 更新")
	}
	defer s.clientUpdateMu.Unlock()
	cfg, err := s.store.Load()
	if err != nil {
		return selfupdate.SelfUpdateInfo{}, err
	}
	ghToken := s.store.DecryptGitHubToken(cfg)
	return s.selfUpdMgr.Check(ctx, ghToken)
}

// StartAppSelfUpdate 启动 AppSync 一键下载、校验、原子替换并自动重启
func (s *AppService) StartAppSelfUpdate(version, asset, sha256 string) (selfupdate.SelfUpdateState, error) {
	if err := s.lockCleanup(); err != nil {
		return selfupdate.SelfUpdateState{}, err
	}
	defer s.cleanupMu.Unlock()
	if !s.clientUpdateMu.TryLock() {
		return selfupdate.SelfUpdateState{}, errors.New("正在检查更新，请等待检查完成")
	}
	defer s.clientUpdateMu.Unlock()
	st := s.selfUpdMgr.GetState()
	if st.Stage != "idle" || st.Info == nil || !st.Info.HasUpdate || st.Info.LatestVersion != version || asset == "" || st.Info.AssetName != asset || st.Info.ExpectedSHA256 != sha256 {
		return st, errors.New("待更新的版本或文件已经变化，请重新检查并确认")
	}
	if s.GetBatchIdentifyState().Running {
		return selfupdate.SelfUpdateState{}, errors.New("请等待安装或批量查源结束后再更新 AppSync")
	}
	cfg, err := s.store.Load()
	if err != nil {
		return selfupdate.SelfUpdateState{}, err
	}
	ghToken := s.store.DecryptGitHubToken(cfg)
	s.mu.RLock()
	qfn := s.quitFn
	s.mu.RUnlock()
	return s.selfUpdMgr.StartUpdate(ghToken, qfn)
}

func (s *AppService) CancelAppSelfUpdate() (selfupdate.SelfUpdateState, error) {
	return s.selfUpdMgr.CancelUpdate()
}

// GetAppSelfUpdateState 获取当前 AppSync 自更新实时状态与下载进度
func (s *AppService) GetAppSelfUpdateState() selfupdate.SelfUpdateState {
	return s.selfUpdMgr.GetState()
}

// GetWatcherStatus 返回后台实时监听状态
func (s *AppService) GetWatcherStatus() watcher.WatcherStatus {
	return s.watchEng.GetStatus()
}

func (s *AppService) ToggleWatcher(enable bool) (watcher.WatcherStatus, error) {
	if err := s.store.SetWatcherPaused(!enable); err != nil {
		return s.watchEng.GetStatus(), err
	}
	if !enable {
		return s.watchEng.Stop(), nil
	}
	cfg, err := s.store.Load()
	if err != nil {
		return s.watchEng.GetStatus(), err
	}
	return s.watchEng.Start(s.portableRoots(cfg.PortableDirs), cfg.ExtraDownloadDirs, cfg.EnableCloudLinkClip), nil
}

func (s *AppService) DismissWatcherEvent(id string) (watcher.WatcherStatus, error) {
	return s.watchEng.DismissEvent(id)
}

func (s *AppService) IsContextMenuInstalled() bool {
	return watcher.IsContextMenuInstalled()
}

func (s *AppService) ToggleContextMenu(enable bool) (bool, error) {
	if enable {
		if err := watcher.InstallContextMenu(""); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := watcher.UninstallContextMenu(); err != nil {
		return watcher.IsContextMenuInstalled(), err
	}
	return false, nil
}

// --- Phase 3：Windows 开机静默托盘自启与托盘关闭策略 ---

func (s *AppService) ShouldMinimizeToTray() bool {
	cfg, err := s.store.Load()
	if err != nil || cfg == nil {
		return true
	}
	return cfg.MinimizeToTrayOnClose
}

func (s *AppService) IsAutoStartEnabled() bool {
	return autostart.IsEnabled()
}

func (s *AppService) ToggleAutoStart(enable bool) (bool, error) {
	if err := autostart.SetEnabled(enable); err != nil {
		return autostart.IsEnabled(), err
	}
	return autostart.IsEnabled(), nil
}
