package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	"github.com/appsync-project/appsync/internal/uninstaller"
	"github.com/appsync-project/appsync/internal/vault"
	"github.com/appsync-project/appsync/internal/watcher"
)

// AppOverride 保存在本地 data/app-overrides.json 的个性化标记（AI/手动修正来源、自定义锁定、私有兜底包）
type AppOverride struct {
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
	scanMu                  sync.Mutex
	updateMu                sync.Mutex
	sourceRevision          map[string]uint64
	pendingInstall          *installPlan
	confirmedDiffs          map[string]model.DiffResult
	pairedStoreMu           sync.Mutex
	peerCacheMu             sync.Mutex
	checkedUpdates          map[string]checkedUpdate
	store                   *config.Store
	lastScan                *model.ScanResult
	localMeta               map[string]scanner.LocalAppMeta // 仅存内存，绝不同步至 GitHub
	peerIcons               map[string]map[string]string    // machineId -> appId -> data:image/png;base64,...
	peerMgr                 *peer.Manager
	installMgr              *installer.Manager
	watchEng                *watcher.Engine
	selfUpdMgr              *selfupdate.Manager
	quitFn                  func()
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
	// 默认启动低功耗后台事件监听（多下载目录 ADS + 浏览器历史 + 网盘链接记忆 + 新解压绿色目录 + 新装软件）
	if cfg, err := store.Load(); err == nil && !cfg.WatcherPaused {
		svc.watchEng.Start(svc.portableRoots(cfg.PortableDirs), cfg.ExtraDownloadDirs, cfg.EnableCloudLinkClip)
	}
	svc.peerMgr = peer.NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return svc.sharedScan(false)
	})
	svc.peerMgr.SetFreshManifestProvider(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return svc.sharedScan(true)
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
		if err := svc.savePeerBundle(bundle); err != nil {
			return err
		}
		return svc.savePairedPeersToDisk()
	})
	svc.loadPairedPeersFromDisk()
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
			for id, data := range m {
				if !scanner.IsUsableAppIcon(data) {
					delete(m, id)
				}
			}
			machineID := strings.TrimSuffix(e.Name(), ".json")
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

func (s *AppService) extractLocalAppIcons(sharedOnly bool) map[string]string {
	_, _ = s.GetLastScan()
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
	return s.ScanLocalApps()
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
		return nil, errors.New("当前 AI 引擎已禁用，请在「AI 引擎设置」中选择本地 Agent 或填入 API Key")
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

// InstallAgentCLI 一键在后台安装指定的官方本地 Agent CLI（自动复用 npm/国内镜像或官方原生安装器）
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
		return errors.New("正在执行卸载或清理，请等待当前操作完成")
	}
	if s.installMgr != nil && s.installMgr.GetState().Running {
		s.cleanupMu.Unlock()
		return errors.New("正在安装软件，请在安装完成后重新核对")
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
	if res.Success && !res.Skipped && uninstaller.VerifyRemoved(meta) == nil {
		s.cleanup = cleanupSession{id: appID, meta: meta, expires: time.Now().Add(15 * time.Minute)}
	}
	return &res, nil
}

// Called with cleanupMu held. A tray refresh can drop the removed app from the
// inventory while the session still holds the metadata needed for review.
func (s *AppService) cleanupMeta(id string) (scanner.LocalAppMeta, error) {
	session := s.cleanup
	if session.id == "" || session.id != id || !time.Now().Before(session.expires) {
		return scanner.LocalAppMeta{}, errors.New("清理确认已失效，请重新核对卸载状态")
	}
	s.mu.RLock()
	current, exists := s.localMeta[id]
	replacement := s.hasCleanupReplacementLocked(session)
	s.mu.RUnlock()
	if replacement || (exists && !sameUninstallContext(current, session.meta)) || (session.portable && !exists) {
		return scanner.LocalAppMeta{}, errors.New("程序入口已变化，请刷新后重新核对")
	}
	if !session.portable {
		if err := uninstaller.VerifyRemoved(session.meta); err != nil {
			return scanner.LocalAppMeta{}, err
		}
	}
	return session.meta, nil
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
		s.cleanup = cleanupSession{id: appID, meta: confirmation.meta, expires: time.Now().Add(15 * time.Minute), portable: true, target: confirmation.target}
	} else if s.cleanup.id != appID {
		return nil, errors.New("请先完成并确认此软件的卸载")
	}
	root, dirs, err := s.cleanupRoots()
	if err != nil {
		return nil, err
	}
	s.cleanup.preview = nil
	meta, err := s.cleanupMeta(appID)
	if err != nil {
		return nil, err
	}
	if s.cleanup.portable && !s.cleanup.target.MatchesPortable(meta, root, dirs) {
		s.cleanup = cleanupSession{}
		return nil, errUninstallTargetChanged
	}
	res := s.scanCleanupTargets(meta, root, dirs)
	previewID := rand.Text()
	for i := range res.Items {
		res.Items[i].ID = fmt.Sprintf("%s-%d", previewID, i)
	}
	s.cleanup.preview = append([]uninstaller.LeftoverItem(nil), res.Items...)
	return &res, nil
}

// CleanAppLeftovers 第三步：安全清理选中残留（文件移入 Windows 回收站，注册表先导出 .reg 备份）
func (s *AppService) CleanAppLeftovers(appID string, items []uninstaller.LeftoverItem) (*uninstaller.CleanResult, error) {
	if err := s.lockCleanup(); err != nil {
		return nil, err
	}
	defer s.cleanupMu.Unlock()
	meta, err := s.cleanupMeta(appID)
	if err != nil {
		return nil, err
	}
	if err := uninstaller.ValidatePreview(items, s.cleanup.preview); err != nil {
		return nil, err
	}
	root, dirs, err := s.cleanupRoots()
	if err != nil {
		return nil, err
	}
	if _, err := s.ScanLocalApps(); err != nil {
		return nil, err
	}
	if _, err := s.cleanupMeta(appID); err != nil {
		s.cleanup = cleanupSession{}
		return nil, err
	}
	current := s.scanCleanupTargets(meta, root, dirs)
	selected, err := uninstaller.ResolvePreview(items, s.cleanup.preview, current.Items)
	if err != nil {
		return nil, err
	}
	backupRoot := filepath.Join(s.store.DataDir(), "uninstall-backups")
	res := uninstaller.CleanLeftovers(context.Background(), backupRoot, meta.DisplayName, selected, dirs, func(item uninstaller.LeftoverItem) error {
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
	s.cleanup = cleanupSession{}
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
	return s.peerMgr.StartLANShare()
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
	bundle, info, err := s.peerMgr.ConnectByLANTarget(context.Background(), ips, port, pin)
	if err != nil {
		return nil, err
	}
	if err := s.savePeerBundle(*bundle); err != nil {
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
	if err := s.savePeerBundle(*bundle); err != nil {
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

// GetAppVersion 返回当前 AppSync 客户端版本号
func (s *AppService) GetAppVersion() string {
	return s.selfUpdMgr.GetCurrentVersion()
}

// CheckAppSelfUpdate 检查 GitHub Releases 是否有新版 AppSync 可更新
func (s *AppService) CheckAppSelfUpdate() (selfupdate.SelfUpdateInfo, error) {
	cfg, _ := s.store.Load()
	ghToken := s.store.DecryptGitHubToken(cfg)
	return s.selfUpdMgr.Check(context.Background(), ghToken)
}

// StartAppSelfUpdate 启动 AppSync 一键下载、校验、原子替换并自动重启
func (s *AppService) StartAppSelfUpdate() (selfupdate.SelfUpdateState, error) {
	if s.installMgr.GetState().Running || s.GetBatchIdentifyState().Running {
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

func (s *AppService) DismissWatcherEvent(id string) watcher.WatcherStatus {
	return s.watchEng.DismissEvent(id)
}

func (s *AppService) PickExeForEnroll() (*watcher.InspectExeResult, error) {
	path, err := watcher.PickExeDialog(context.Background())
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, nil
	}
	return watcher.InspectExeForEnroll(context.Background(), path)
}

func (s *AppService) InspectExePath(exePath string) (*watcher.InspectExeResult, error) {
	return watcher.InspectExeForEnroll(context.Background(), exePath)
}

func (s *AppService) ConfirmManualEnroll(exePath string, customName string, sourceEventID string) (*model.AppEntry, error) {
	insp, err := watcher.InspectExeForEnroll(context.Background(), exePath)
	if err != nil {
		return nil, err
	}
	if insp.Source.DownloadPageURL == "" && sourceEventID != "" {
		if event, ok := s.watchEng.GetCapturedEvent(sourceEventID); ok && sourceURL(event.SourceURL) {
			insp.Source.DownloadPageURL = event.SourceURL
			insp.Source.ShareCode = event.ShareCode
			if insp.Source.Kind == "unknown" {
				insp.Source.Kind = "official_web"
				if event.ShareCode != "" {
					insp.Source.Kind = "cloud_share"
				}
				insp.Source.Confidence = 0.88
				insp.Source.ResolvedBy = "watcher_event"
			}
			insp.ExactSignals = append(insp.ExactSignals, "watcher_event")
		}
	}

	rec := watcher.BuildManualRecord(insp, customName)
	rec.Meta.Manual = true
	if runtime.GOOS == "windows" {
		rec.Entry.InstallKind, rec.Meta.InstallKind = model.InstallKindUnknown, model.InstallKindUnknown
	}
	if scanner.LooksLikeInstalledApp(rec.Meta.RawExePath) {
		rec.Entry.InstallKind, rec.Meta.InstallKind = model.InstallKindInstaller, model.InstallKindInstaller
	}
	s.scanMu.Lock()
	if err := watcher.SaveManualRecord(s.store.DataDir(), rec); err != nil {
		s.scanMu.Unlock()
		return nil, err
	}
	s.scanMu.Unlock()
	if sourceEventID != "" {
		s.watchEng.MarkEventEnrolled(sourceEventID)
	} else {
		s.watchEng.RecordEvent(watcher.CapturedEvent{
			Kind:        watcher.EventManualEnrolled,
			AppName:     rec.Entry.DisplayName,
			FileName:    rec.Entry.ExeName,
			DisplayPath: rec.Entry.InstallPath,
			RawPath:     rec.Meta.RawInstallDir,
			SourceURL:   rec.Entry.Source.DownloadPageURL,
			Status:      "enrolled",
		})
	}
	if _, err := s.ScanLocalApps(); err != nil {
		return nil, fmt.Errorf("已保存手动收录，刷新清单失败: %w", err)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	path := localPathKey(rec.Meta.RawExePath)
	for _, app := range s.lastScan.Manifest.Apps {
		meta := s.localMeta[app.AppID]
		if localPathKey(meta.RawExePath) == path || (filepath.Ext(path) == ".app" && localPathKey(meta.RawInstallDir) == path) {
			return &app, nil
		}
	}
	return &rec.Entry, nil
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

// --- Phase 2B：软件新版本检测、自定义来源防覆盖锁定、GitHub Releases Assets 私有兜底包 ---

type BackupScope struct {
	Folder     string `json:"folder"`
	Repository string `json:"repository"`
	Version    string `json:"version"`
}

func (s *AppService) GetBackupScope(appID string) (*BackupScope, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.SyncRepoURL) == "" {
		return nil, errors.New("请先配置用于软件备份的 GitHub 私有仓库")
	}
	if _, err := s.GetLastScan(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := s.appIndexLocked(appID)
	if idx < 0 {
		return nil, errors.New("找不到要备份的软件")
	}
	app := s.lastScan.Manifest.Apps[idx]
	if !versionMatches(app.Version, app.Version) {
		return nil, errors.New("无法确认当前软件的版本")
	}
	dir, err := peer.PortableShareDir(s.localMeta[appID], s.portableRoots(cfg.PortableDirs))
	if err != nil {
		return nil, err
	}
	return &BackupScope{Folder: dir, Repository: cfg.SyncRepoURL, Version: app.Version}, nil
}

func (s *AppService) BackupAppToPrivateVault(appID, confirmedFolder, confirmedRepo, confirmedVersion string) (*model.BackupAsset, error) {
	if _, err := s.ScanLocalApps(); err != nil {
		return nil, err
	}
	scope, err := s.GetBackupScope(appID)
	if err != nil {
		return nil, err
	}
	if scope.Folder != confirmedFolder || scope.Repository != confirmedRepo || scope.Version != confirmedVersion {
		return nil, errors.New("备份范围或版本已变更，请重新确认")
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if cfg.SyncRepoURL != confirmedRepo {
		return nil, errors.New("备份仓库已变更，请重新确认")
	}
	token := s.store.DecryptGitHubToken(cfg)
	if token == "" {
		return nil, errors.New("请先设置有权访问该私有仓库的 GitHub Token")
	}
	ctx := context.Background()
	if err := vault.VerifyPrivateGitHubRepository(ctx, scope.Repository, token); err != nil {
		return nil, err
	}
	staging, err := os.MkdirTemp(s.store.DataDir(), ".vault-staging-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(staging)
	assetName := fmt.Sprintf("pkg-%s.zip", strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(appID))
	archive := filepath.Join(staging, assetName)
	defer os.Remove(archive)
	if _, _, err := vault.PackageDirToZip(scope.Folder, archive); err != nil {
		return nil, fmt.Errorf("打包软件目录失败: %w", err)
	}
	asset, err := vault.UploadAssetToGitHubVault(ctx, scope.Repository, token, archive, assetName)
	if err != nil {
		return nil, err
	}
	asset.Version = scope.Version

	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.appIndexLocked(appID)
	if idx < 0 || !versionMatches(s.lastScan.Manifest.Apps[idx].Version, scope.Version) ||
		localPathKey(s.localMeta[appID].RawInstallDir) != localPathKey(scope.Folder) {
		return nil, errors.New("备份已上传，本机软件已变更，请在仓库核对备份附件")
	}
	app := s.lastScan.Manifest.Apps[idx]
	app.BackupAsset = asset
	if err := s.persistAppOverrideLocked(app, false); err != nil {
		return nil, fmt.Errorf("备份已上传，保存本机备份记录失败: %w", err)
	}
	s.replaceAppLocked(idx, app)
	return asset, nil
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
