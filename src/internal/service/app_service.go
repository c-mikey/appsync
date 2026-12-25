package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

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
	"github.com/appsync-project/appsync/internal/updater"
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
	CurrentApp string   `json:"currentApp"`
	LastError  string   `json:"lastError,omitempty"`
	Logs       []string `json:"logs"`
}

// PeerConnectResult 通过配对码连接对方电脑后的返回结果
type PeerConnectResult struct {
	Success     bool                 `json:"success"`
	Message     string               `json:"message"`
	MachineID   string               `json:"machineId"`
	MachineName string               `json:"machineName"`
	AppCount    int                  `json:"appCount"`
	IconCount   int                  `json:"iconCount"`
	Mode        string               `json:"mode"` // lan_direct | public_relay
	PeerInfo    *peer.PairedPeerInfo `json:"peerInfo,omitempty"`
}

// AppService 暴露给 Wails v3 前端调用的核心业务服务（自动生成 TypeScript 绑定）
type AppService struct {
	mu            sync.RWMutex
	store         *config.Store
	lastScan      *model.ScanResult
	localMeta     map[string]scanner.LocalAppMeta // 仅存内存，绝不同步至 GitHub
	peerIcons     map[string]map[string]string    // machineId -> appId -> data:image/png;base64,...
	peerMgr       *peer.Manager
	installMgr    *installer.Manager
	watchEng      *watcher.Engine
	selfUpdMgr    *selfupdate.Manager
	quitFn        func()
	batchAIState  BatchIdentifyState
	batchAICancel context.CancelFunc
	pendingEnroll string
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
	if cfg, err := store.Load(); err == nil {
		svc.watchEng.Start(cfg.PortableDirs, cfg.ExtraDownloadDirs, cfg.EnableCloudLinkClip)
	}
	svc.peerMgr = peer.NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		scan, err := svc.GetLastScan()
		if err != nil {
			return model.MachineManifest{}, nil, err
		}
		// 仅共享「真用过」的软件清单
		filtered := scan.Manifest
		used := make([]model.AppEntry, 0, len(scan.Manifest.Apps))
		for _, a := range scan.Manifest.Apps {
			if a.ActuallyUsed && a.UserState != model.StateIgnored {
				used = append(used, a)
			}
		}
		filtered.Apps = used
		svc.mu.RLock()
		metaCopy := make(map[string]scanner.LocalAppMeta, len(svc.localMeta))
		for k, v := range svc.localMeta {
			metaCopy[k] = v
		}
		svc.mu.RUnlock()
		return filtered, metaCopy, nil
	})
	svc.peerMgr.SetIconProvider(func() map[string]string {
		localIcons := svc.extractLocalAppIconsOnly()
		return scanner.CompactIconsForTransfer(localIcons, 48, 260)
	})
	svc.peerMgr.SetOnIncomingPeer(func(bundle peer.PeerBundle, info peer.PairedPeerInfo) {
		if bundle.Manifest.MachineID == "" {
			return
		}
		_, _ = syncer.SaveLocalManifest(svc.store.SyncRepoDir(), bundle.Manifest)
		if len(bundle.Icons) > 0 {
			svc.savePeerIcons(bundle.Manifest.MachineID, bundle.Icons)
		}
		svc.savePairedPeersToDisk()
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
		s.watchEng.UpdateOptions(pub.PortableDirs, pub.ExtraDownloadDirs, pub.EnableCloudLinkClip)
	}
	return pub, err
}

// ScanLocalApps 扫描本机已安装及绿色免安装软件（离线主干，< 1.5s），并合并手动收录、自定义锁定、私有兜底包与后台捕获来源
func (s *AppService) ScanLocalApps() (*model.ScanResult, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	res, metaMap := scanner.ScanLocalMachineWithMeta(context.Background(), cfg.MachineID, cfg.MachineName, cfg.PortableDirs)
	overrides := s.loadOverrides()

	// 1. 合并后台监听捕获的来源（含网盘分享链接+提取码）及持久化的 AI/手动来源、自定义锁定、私有兜底包
	for i := range res.Manifest.Apps {
		app := &res.Manifest.Apps[i]
		if app.Source.DownloadPageURL == "" && app.Source.HomepageURL == "" && app.Source.GitHubRepo == "" {
			rawDir := metaMap[app.AppID].RawInstallDir
			if capturedURL, shareCode := s.watchEng.FindCapturedSourceForApp(app.DisplayName, rawDir); capturedURL != "" {
				app.Source.DownloadPageURL = capturedURL
				app.Source.ShareCode = shareCode
				app.Source.Kind = "official_web"
				if shareCode != "" {
					app.Source.Kind = "cloud_share"
				}
				app.Source.Confidence = 0.90
				app.Source.ResolvedBy = "watcher_event"
				app.PedigreeTier = model.Tier1Exact
				app.SourceStatus = model.SourceIdentified
				app.ExactSignals = append(app.ExactSignals, "watcher_event")
			}
		}
		ov, ok := overrides[app.AppID]
		if !ok {
			if ck := scanner.CanonicalAppKey(app.DisplayName); ck != "" {
				ov, ok = overrides["canon:"+ck]
			}
		}
		if ok {
			app.CustomLocked = ov.CustomLocked
			if ov.BackupAsset != nil {
				app.BackupAsset = ov.BackupAsset
			}
			if ov.Source != nil && (ov.Source.WingetID != "" || ov.Source.GitHubRepo != "" || ov.Source.HomepageURL != "" || ov.Source.DownloadPageURL != "") {
				app.Source = *ov.Source
				if ov.SourceStatus != "" {
					app.SourceStatus = ov.SourceStatus
				} else {
					app.SourceStatus = model.SourceIdentified
				}
				if ov.PedigreeTier != "" {
					app.PedigreeTier = ov.PedigreeTier
				} else {
					app.PedigreeTier = model.Tier1Exact
				}
			}
		}
	}

	// 重新汇总分层统计（纳入持久化 AI/手动来源与后台监听来源）
	res.Summary.Tier1ExactCount = 0
	res.Summary.Tier2CluesCount = 0
	res.Summary.Tier3Count = 0
	for _, a := range res.Manifest.Apps {
		if !a.ActuallyUsed {
			continue
		}
		switch a.PedigreeTier {
		case model.Tier1Exact:
			res.Summary.Tier1ExactCount++
		case model.Tier2Clues:
			res.Summary.Tier2CluesCount++
		default:
			res.Summary.Tier3Count++
		}
	}

	// 2. 合并用户手动/右键收录的绿色免安装软件
	existing := make(map[string]bool, len(res.Manifest.Apps))
	for _, a := range res.Manifest.Apps {
		existing[a.AppID] = true
	}
	for _, rec := range watcher.LoadManualRecords(s.store.DataDir()) {
		if !existing[rec.Entry.AppID] {
			if ov, ok := overrides[rec.Entry.AppID]; ok {
				rec.Entry.CustomLocked = ov.CustomLocked
				if ov.BackupAsset != nil {
					rec.Entry.BackupAsset = ov.BackupAsset
				}
			}
			res.Manifest.Apps = append([]model.AppEntry{rec.Entry}, res.Manifest.Apps...)
			metaMap[rec.Entry.AppID] = rec.Meta
			res.Summary.TotalFound++
			res.Summary.ActuallyUsed++
			res.Summary.PortableCount++
			if rec.Entry.PedigreeTier == model.Tier1Exact {
				res.Summary.Tier1ExactCount++
			} else if rec.Entry.PedigreeTier == model.Tier2Clues {
				res.Summary.Tier2CluesCount++
			} else {
				res.Summary.Tier3Count++
			}
		}
	}

	s.mu.Lock()
	s.lastScan = &res
	s.localMeta = metaMap
	s.mu.Unlock()

	// 同步刷新磁盘上的本机清单快照，保证重启、局域网共享与对比始终读到最新数据
	s.saveCurrentLocalManifestSnapshot(&res)
	return &res, nil
}

func (s *AppService) saveCurrentLocalManifestSnapshot(res *model.ScanResult) {
	if res == nil || res.Manifest.MachineID == "" {
		return
	}
	filtered := res.Manifest
	used := make([]model.AppEntry, 0, len(res.Manifest.Apps))
	for _, a := range res.Manifest.Apps {
		if a.ActuallyUsed && a.UserState != model.StateIgnored {
			used = append(used, a)
		}
	}
	filtered.Apps = used
	_, _ = syncer.SaveLocalManifest(s.store.SyncRepoDir(), filtered)
}

func (s *AppService) pairedPeersPath() string {
	return filepath.Join(s.store.DataDir(), "paired-peers.json")
}

func (s *AppService) savePairedPeersToDisk() {
	if s.peerMgr == nil {
		return
	}
	peers := s.peerMgr.AllPairedPeers()
	if len(peers) == 0 {
		return
	}
	if raw, err := json.MarshalIndent(peers, "", "  "); err == nil {
		_ = os.WriteFile(s.pairedPeersPath(), raw, 0o600)
	}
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
	if machineID == "" || len(icons) == 0 {
		return
	}
	clean := make(map[string]string, len(icons))
	for k, v := range icons {
		if strings.HasPrefix(v, "data:image/png;base64,") {
			clean[k] = v
		}
	}
	if len(clean) == 0 {
		return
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

func (s *AppService) extractLocalAppIconsOnly() map[string]string {
	s.mu.RLock()
	metaCopy := make(map[string]scanner.LocalAppMeta, len(s.localMeta))
	for k, v := range s.localMeta {
		metaCopy[k] = v
	}
	s.mu.RUnlock()
	if len(metaCopy) == 0 {
		_, _ = s.GetLastScan()
		s.mu.RLock()
		for k, v := range s.localMeta {
			metaCopy[k] = v
		}
		s.mu.RUnlock()
	}
	cacheDir := filepath.Join(s.store.DataDir(), "icons")
	return scanner.ExtractAppIconsBatch(context.Background(), cacheDir, metaCopy)
}

// GetAppIcons 异步批量返回「已配对远端软件真实图标 + 本机软件真实 .exe 图标」（本机高清图标优先）
func (s *AppService) GetAppIcons() map[string]string {
	localIcons := s.extractLocalAppIconsOnly()
	merged := make(map[string]string, len(localIcons)+64)

	s.mu.RLock()
	for _, iconMap := range s.peerIcons {
		for appID, dataURL := range iconMap {
			if dataURL != "" {
				merged[appID] = dataURL
			}
		}
	}
	s.mu.RUnlock()

	for appID, dataURL := range localIcons {
		if dataURL != "" {
			merged[appID] = dataURL
		}
	}
	return merged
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

// IdentifyAppWithAI 针对单个待识别软件，由主程序调度当前启用的 AI 引擎进行来源考古
func (s *AppService) IdentifyAppWithAI(appID string) (*ai.IdentifyResult, error) {
	s.mu.RLock()
	scan := s.lastScan
	s.mu.RUnlock()
	if scan == nil {
		return nil, errors.New("请先执行一次本机扫描")
	}

	var target *model.AppEntry
	targetIdx := -1
	for i := range scan.Manifest.Apps {
		if scan.Manifest.Apps[i].AppID == appID {
			target = &scan.Manifest.Apps[i]
			targetIdx = i
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("未找到软件: %s", appID)
	}

	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}

	provider, err := s.buildProvider(cfg, cfg.ActiveAIProvider)
	if err != nil {
		return nil, err
	}

	res, err := provider.IdentifyAppSource(context.Background(), ai.ToIdentifyRequest(*target))
	if err != nil {
		return nil, err
	}

	// 将 AI 建议写回内存扫描缓存并永久持久化到 app-overrides.json（刷新列表或重启绝不丢失！）
	if targetIdx >= 0 && res.SafetyLevel != ai.SafetyRed {
		var savedApp model.AppEntry
		var scanSnap *model.ScanResult
		s.mu.Lock()
		app := &s.lastScan.Manifest.Apps[targetIdx]
		app.Source.WingetID = res.WingetID
		app.Source.GitHubRepo = res.GitHubRepo
		app.Source.HomepageURL = res.HomepageURL
		app.Source.DownloadPageURL = res.DownloadPageURL
		app.Source.Confidence = res.Confidence
		app.Source.ResolvedBy = "ai:" + res.ProviderUsed
		app.Source.Notes = res.Reason
		if res.GitHubRepo != "" {
			app.Source.Kind = "github_release"
		} else if res.WingetID != "" {
			app.Source.Kind = "winget"
		} else if res.HomepageURL != "" || res.DownloadPageURL != "" {
			app.Source.Kind = "official_web"
		}
		app.SourceStatus = model.SourceIdentified
		app.PedigreeTier = model.Tier1Exact
		savedApp = *app
		s.recomputeSummaryLocked()
		scanSnap = s.lastScan
		s.mu.Unlock()

		s.persistAppSourceOverride(savedApp)
		s.saveCurrentLocalManifestSnapshot(scanSnap)
	}
	return res, nil
}

// UpdateAppSource 允许用户手动修正或补充任意软件的来源（GitHub 仓库 / Winget / 官方或破解版下载页 / 网盘提取码）并永久落盘
func (s *AppService) UpdateAppSource(appID, githubRepo, wingetID, homepageURL, downloadPageURL, shareCode string) (*model.ScanResult, error) {
	s.mu.Lock()
	if s.lastScan == nil {
		s.mu.Unlock()
		return nil, errors.New("请先扫描本机软件")
	}
	idx := -1
	for i := range s.lastScan.Manifest.Apps {
		if s.lastScan.Manifest.Apps[i].AppID == appID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return nil, fmt.Errorf("未找到软件: %s", appID)
	}

	app := &s.lastScan.Manifest.Apps[idx]
	gh := strings.Trim(strings.TrimSpace(githubRepo), "/")
	gh = strings.TrimPrefix(strings.TrimPrefix(gh, "https://github.com/"), "http://github.com/")
	wg := strings.TrimSpace(wingetID)
	hp := strings.TrimSpace(homepageURL)
	dl := strings.TrimSpace(downloadPageURL)
	sc := strings.TrimSpace(shareCode)

	app.Source.GitHubRepo = gh
	app.Source.WingetID = wg
	app.Source.HomepageURL = hp
	app.Source.DownloadPageURL = dl
	app.Source.ShareCode = sc
	app.Source.ResolvedBy = "manual_user"
	app.Source.Confidence = 1.0
	switch {
	case gh != "":
		app.Source.Kind = "github_release"
	case wg != "":
		app.Source.Kind = "winget"
	case sc != "" && (dl != "" || hp != ""):
		app.Source.Kind = "cloud_share"
	case dl != "" || hp != "":
		app.Source.Kind = "official_web"
	default:
		app.Source.Kind = "unknown"
	}
	if app.Source.Kind != "unknown" {
		app.SourceStatus = model.SourceIdentified
		app.PedigreeTier = model.Tier1Exact
	} else {
		app.SourceStatus = model.SourceUnresolved
	}
	savedApp := *app
	s.recomputeSummaryLocked()
	scanSnap := s.lastScan
	s.mu.Unlock()

	s.persistAppSourceOverride(savedApp)
	s.saveCurrentLocalManifestSnapshot(scanSnap)
	return scanSnap, nil
}

func (s *AppService) persistAppSourceOverride(app model.AppEntry) {
	ov := s.loadOverrides()
	srcCopy := app.Source
	entry := ov[app.AppID]
	entry.Source = &srcCopy
	entry.SourceStatus = app.SourceStatus
	entry.PedigreeTier = app.PedigreeTier
	ov[app.AppID] = entry
	if ck := scanner.CanonicalAppKey(app.DisplayName); ck != "" {
		cEntry := ov["canon:"+ck]
		cEntry.Source = &srcCopy
		cEntry.SourceStatus = app.SourceStatus
		cEntry.PedigreeTier = app.PedigreeTier
		cEntry.CustomLocked = entry.CustomLocked
		if entry.BackupAsset != nil {
			cEntry.BackupAsset = entry.BackupAsset
		}
		ov["canon:"+ck] = cEntry
	}
	_ = s.saveOverrides(ov)
}

func (s *AppService) recomputeSummaryLocked() {
	if s.lastScan == nil {
		return
	}
	var t1, t2, t3 int
	for _, a := range s.lastScan.Manifest.Apps {
		if !a.ActuallyUsed {
			continue
		}
		switch a.PedigreeTier {
		case model.Tier1Exact:
			t1++
		case model.Tier2Clues:
			t2++
		default:
			t3++
		}
	}
	s.lastScan.Summary.Tier1ExactCount = t1
	s.lastScan.Summary.Tier2CluesCount = t2
	s.lastScan.Summary.Tier3Count = t3
}

// SyncNow 将本机清单写入分设备 JSON，并与配置的 GitHub 私有仓库同步
func (s *AppService) SyncNow() (*syncer.GitSyncStatus, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	scan, err := s.GetLastScan()
	if err != nil {
		return nil, err
	}
	// 只同步「真用过」且未被忽略的软件，保持清单精炼
	filtered := scan.Manifest
	tracked := make([]model.AppEntry, 0, len(scan.Manifest.Apps))
	for _, a := range scan.Manifest.Apps {
		if a.ActuallyUsed && a.UserState != model.StateIgnored {
			tracked = append(tracked, a)
		}
	}
	filtered.Apps = tracked

	st := syncer.SyncWithGitHub(context.Background(), s.store.SyncRepoDir(), cfg.SyncRepoURL, filtered)
	return &st, nil
}

// ListSyncedMachines 列出同步库中所有设备清单
func (s *AppService) ListSyncedMachines() ([]syncer.MachineSummary, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	return syncer.ListMachines(s.store.SyncRepoDir(), cfg.MachineID)
}

// CreateDemoMachine 生成一份示例远程电脑清单，方便单机开发阶段体验双机差异对比界面
func (s *AppService) CreateDemoMachine() ([]syncer.MachineSummary, error) {
	if err := syncer.CreateDemoRemoteManifest(s.store.SyncRepoDir()); err != nil {
		return nil, err
	}
	return s.ListSyncedMachines()
}

// CompareWithMachine 对比本机与指定远程设备的软件清单差异（若为已配对局域网设备且在线，自动拉取最新实时清单）
func (s *AppService) CompareWithMachine(remoteMachineID string) (*model.DiffResult, error) {
	scan, err := s.GetLastScan()
	if err != nil {
		return nil, err
	}
	// 尝试通过持久化的局域网通道静默拉取对方最新清单与真实图标（离线或非局域网时 4s 内无感回退本地缓存）
	if bundle, rErr := s.peerMgr.RefreshLANPeer(context.Background(), remoteMachineID); rErr == nil && bundle != nil && bundle.Manifest.MachineID != "" {
		_, _ = syncer.SaveLocalManifest(s.store.SyncRepoDir(), bundle.Manifest)
		if len(bundle.Icons) > 0 {
			s.savePeerIcons(bundle.Manifest.MachineID, bundle.Icons)
		}
	}

	remote, err := syncer.LoadMachineByID(s.store.SyncRepoDir(), remoteMachineID)
	if err != nil {
		return nil, fmt.Errorf("读取目标设备清单失败: %w", err)
	}
	// 为旧版快照中尚未包含内置权威源的远端条目自动补齐官方目录（如 Sip / Node.js / WinRAR / Tailscale）
	for i := range remote.Apps {
		if !remote.Apps[i].CustomLocked {
			if scanner.ApplyKnownOfficialSource(remote.Apps[i].DisplayName, &remote.Apps[i].Source) {
				remote.Apps[i].SourceStatus = model.SourceIdentified
			}
		}
	}
	// 只对比本机「真用过」的软件
	localFiltered := scan.Manifest
	used := make([]model.AppEntry, 0, len(scan.Manifest.Apps))
	for _, a := range scan.Manifest.Apps {
		if a.ActuallyUsed {
			used = append(used, a)
		}
	}
	localFiltered.Apps = used
	diff := syncer.CompareManifests(localFiltered, *remote)
	return &diff, nil
}

// --- Geek Uninstaller 风格两步式深度卸载与安全清理 ---

func (s *AppService) getMeta(appID string) (scanner.LocalAppMeta, error) {
	s.mu.RLock()
	meta, ok := s.localMeta[appID]
	s.mu.RUnlock()
	if !ok {
		return scanner.LocalAppMeta{}, fmt.Errorf("未找到软件 %s 的本地卸载信息，请先刷新扫描", appID)
	}
	return meta, nil
}

// GetUninstallPlan 获取指定软件的卸载方案（标准卸载 / MSIX / 绿色版直接清理）
func (s *AppService) GetUninstallPlan(appID string) (*uninstaller.UninstallPlan, error) {
	meta, err := s.getMeta(appID)
	if err != nil {
		return nil, err
	}
	plan := uninstaller.BuildPlan(meta)
	return &plan, nil
}

// RunStandardUninstall 第一步：启动软件自带卸载程序或 MSIX 卸载并等待完成
func (s *AppService) RunStandardUninstall(appID string) (*uninstaller.StandardUninstallResult, error) {
	meta, err := s.getMeta(appID)
	if err != nil {
		return nil, err
	}
	res := uninstaller.RunStandardUninstall(context.Background(), meta)
	return &res, nil
}

// ScanAppLeftovers 第二步：卸载后深度残留扫描（安装目录 / AppData / 快捷方式 / 注册表）
func (s *AppService) ScanAppLeftovers(appID string) (*uninstaller.LeftoverScanResult, error) {
	meta, err := s.getMeta(appID)
	if err != nil {
		return nil, err
	}
	cfg, _ := s.store.Load()
	var portableDirs []string
	if cfg != nil {
		portableDirs = cfg.PortableDirs
	}
	res := uninstaller.ScanLeftovers(context.Background(), meta, portableDirs)
	return &res, nil
}

// CleanAppLeftovers 第三步：安全清理选中残留（文件移入 Windows 回收站，注册表先导出 .reg 备份）
func (s *AppService) CleanAppLeftovers(appID string, items []uninstaller.LeftoverItem) (*uninstaller.CleanResult, error) {
	meta, err := s.getMeta(appID)
	if err != nil {
		return nil, err
	}
	cfg, _ := s.store.Load()
	var portableDirs []string
	if cfg != nil {
		portableDirs = cfg.PortableDirs
	}
	backupRoot := filepath.Join(s.store.DataDir(), "uninstall-backups")
	res := uninstaller.CleanLeftovers(context.Background(), backupRoot, meta.DisplayName, items, portableDirs)
	return &res, nil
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
	if _, err := syncer.SaveLocalManifest(s.store.SyncRepoDir(), bundle.Manifest); err != nil {
		return nil, err
	}
	if len(bundle.Icons) > 0 {
		s.savePeerIcons(bundle.Manifest.MachineID, bundle.Icons)
	}
	s.savePairedPeersToDisk()
	return &PeerConnectResult{
		Success:     true,
		Message:     fmt.Sprintf("已与「%s」完成局域网双向配对（同步 %d 款软件、%d 个真实图标）", bundle.Manifest.MachineName, len(bundle.Manifest.Apps), len(bundle.Icons)),
		MachineID:   bundle.Manifest.MachineID,
		MachineName: bundle.Manifest.MachineName,
		AppCount:    len(bundle.Manifest.Apps),
		IconCount:   len(bundle.Icons),
		Mode:        info.Mode,
		PeerInfo:    info,
	}, nil
}

func (s *AppService) ConnectByPairCode(code string, customRelayURL string) (*PeerConnectResult, error) {
	bundle, info, err := s.peerMgr.ConnectByAnyCode(context.Background(), code, customRelayURL)
	if err != nil {
		return nil, err
	}
	if _, err := syncer.SaveLocalManifest(s.store.SyncRepoDir(), bundle.Manifest); err != nil {
		return nil, err
	}
	if len(bundle.Icons) > 0 {
		s.savePeerIcons(bundle.Manifest.MachineID, bundle.Icons)
	}
	s.savePairedPeersToDisk()
	modeTip := "双方已端到端加密双向同步"
	if info.Mode == "lan_direct" {
		modeTip = "双方已局域网双向直连（绿色版支持点对点直传）"
	}
	return &PeerConnectResult{
		Success:     true,
		Message:     fmt.Sprintf("已与「%s」完成双向连接（%d 款软件 · %s）", bundle.Manifest.MachineName, len(bundle.Manifest.Apps), modeTip),
		MachineID:   bundle.Manifest.MachineID,
		MachineName: bundle.Manifest.MachineName,
		AppCount:    len(bundle.Manifest.Apps),
		IconCount:   len(bundle.Icons),
		Mode:        info.Mode,
		PeerInfo:    info,
	}, nil
}

// --- 模块 2A：批量 AI 查源（一键把所有「待 AI」软件交给当前启用的 AI 引擎补齐来源） ---

func (s *AppService) GetBatchIdentifyState() BatchIdentifyState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.batchAIState
	cp.Logs = append([]string(nil), s.batchAIState.Logs...)
	return cp
}

func (s *AppService) CancelBatchIdentify() BatchIdentifyState {
	s.mu.Lock()
	cancel := s.batchAICancel
	s.batchAICancel = nil
	if s.batchAIState.Running {
		s.batchAIState.Running = false
		s.batchAIState.CurrentApp = ""
		s.batchAIState.Logs = append(s.batchAIState.Logs, "已由用户手动停止批量识别。")
	}
	cp := s.batchAIState
	cp.Logs = append([]string(nil), s.batchAIState.Logs...)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return cp
}

func (s *AppService) StartBatchIdentify(maxCount int) (BatchIdentifyState, error) {
	s.mu.Lock()
	if s.batchAIState.Running {
		cp := s.batchAIState
		s.mu.Unlock()
		return cp, errors.New("批量 AI 查源正在运行中")
	}
	if s.lastScan == nil {
		s.mu.Unlock()
		return BatchIdentifyState{}, errors.New("请先扫描本机软件")
	}
	cfg, err := s.store.Load()
	if err != nil {
		s.mu.Unlock()
		return BatchIdentifyState{}, err
	}
	if _, err := s.buildProvider(cfg, cfg.ActiveAIProvider); err != nil {
		s.mu.Unlock()
		return BatchIdentifyState{}, err
	}

	type pendingItem struct {
		appID string
		name  string
	}
	var pending []pendingItem
	for _, a := range s.lastScan.Manifest.Apps {
		if a.ActuallyUsed && a.SourceStatus != model.SourceIdentified {
			pending = append(pending, pendingItem{appID: a.AppID, name: a.DisplayName})
		}
	}
	if len(pending) == 0 {
		s.mu.Unlock()
		return BatchIdentifyState{Running: false, Total: 0}, errors.New("所有常用软件均已完成来源识别，无需重复查源")
	}
	if maxCount > 0 && len(pending) > maxCount {
		pending = pending[:maxCount]
	}

	bctx, bcancel := context.WithCancel(context.Background())
	s.batchAICancel = bcancel
	s.batchAIState = BatchIdentifyState{
		Running: true,
		Total:   len(pending),
		Logs:    []string{fmt.Sprintf("开始批量查源，共 %d 款待识别软件...", len(pending))},
	}
	snap := s.batchAIState
	s.mu.Unlock()

	go func() {
		defer bcancel()
		for _, item := range pending {
			if bctx.Err() != nil {
				break
			}
			s.mu.Lock()
			s.batchAIState.CurrentApp = item.name
			s.mu.Unlock()

			res, err := s.IdentifyAppWithAI(item.appID)
			if bctx.Err() != nil {
				break
			}
			s.mu.Lock()
			s.batchAIState.Completed++
			if err != nil {
				s.batchAIState.Failed++
				s.batchAIState.LastError = err.Error()
				s.batchAIState.Logs = append(s.batchAIState.Logs, fmt.Sprintf("❌ %s：%s", item.name, err.Error()))
			} else {
				s.batchAIState.Succeeded++
				src := res.WingetID
				if src == "" {
					src = res.GitHubRepo
				}
				if src == "" {
					src = res.HomepageURL
				}
				if src == "" {
					src = "低置信度，建议保留兜底包"
				}
				s.batchAIState.Logs = append(s.batchAIState.Logs, fmt.Sprintf("✅ %s -> %s [%s]", item.name, src, res.SafetyLevel))
			}
			s.mu.Unlock()
		}
		s.mu.Lock()
		s.batchAIState.Running = false
		s.batchAIState.CurrentApp = ""
		s.batchAICancel = nil
		s.batchAIState.Logs = append(s.batchAIState.Logs, "批量 AI 查源已结束（结果已永久保存）。")
		s.mu.Unlock()
	}()

	return snap, nil
}

// --- 模块 2B：真正的一键安全下载、校验与安装执行器 ---

func (s *AppService) GetInstallBatchState() installer.InstallBatchState {
	return s.installMgr.GetState()
}

func (s *AppService) CancelInstallBatch() installer.InstallBatchState {
	return s.installMgr.Cancel()
}

func (s *AppService) StartBatchInstall(remoteMachineID string, appIDs []string) (installer.InstallBatchState, error) {
	if len(appIDs) == 0 {
		return installer.InstallBatchState{}, errors.New("请先勾选要安装的软件")
	}
	remote, err := syncer.LoadMachineByID(s.store.SyncRepoDir(), remoteMachineID)
	if err != nil {
		return installer.InstallBatchState{}, fmt.Errorf("读取目标电脑清单失败: %w", err)
	}
	wanted := make(map[string]bool, len(appIDs))
	for _, id := range appIDs {
		wanted[id] = true
	}
	selected := make([]model.AppEntry, 0, len(appIDs))
	for _, a := range remote.Apps {
		if wanted[a.AppID] {
			selected = append(selected, a)
		}
	}
	if len(selected) == 0 {
		return installer.InstallBatchState{}, errors.New("未匹配到选中的远程软件条目")
	}

	cfg, _ := s.store.Load()
	portableRoot := filepath.Join(s.store.DataDir(), "portable-apps")
	if cfg != nil && len(cfg.PortableDirs) > 0 {
		portableRoot = cfg.PortableDirs[0]
	}

	var peerPtr *peer.PairedPeerInfo
	if info, ok := s.peerMgr.GetPairedPeer(remoteMachineID); ok {
		peerPtr = &info
	}
	ghToken := s.store.DecryptGitHubToken(cfg)

	// 体验增强：
	// 1) 先用内置权威官方目录补齐旧版远端清单缺失的来源（如 Sip / Node.js / WinRAR / Tailscale）；
	// 2) 若仍无可用下载源且本机已配可用 AI，不再因历史局域网记录而误跳过，直接现场查源并回写磁盘缓存！
	remoteUpdated := false
	for i := range selected {
		a := &selected[i]
		if !a.CustomLocked {
			if scanner.ApplyKnownOfficialSource(a.DisplayName, &a.Source) {
				a.SourceStatus = model.SourceIdentified
				remoteUpdated = true
			}
		}
	}
	if cfg != nil && len(selected) <= 5 {
		var provider ai.Provider
		for i := range selected {
			a := &selected[i]
			noSource := a.Source.WingetID == "" && a.Source.GitHubRepo == "" && a.Source.HomepageURL == "" && a.Source.DownloadPageURL == ""
			if !noSource || a.BackupAsset != nil {
				continue
			}
			if provider == nil {
				p, pErr := s.buildProvider(cfg, cfg.ActiveAIProvider)
				if pErr != nil {
					break
				}
				provider = p
			}
			res, idErr := provider.IdentifyAppSource(context.Background(), ai.IdentifyRequest{
				DisplayName:   a.DisplayName,
				Version:       a.Version,
				Publisher:     a.Publisher,
				PEProductName: a.PEProductName,
				SignerSubject: a.SignerSubject,
				ExeName:       a.ExeName,
				InstallKind:   string(a.InstallKind),
			})
			if idErr == nil && res != nil && res.SafetyLevel != "red" {
				a.Source.WingetID = res.WingetID
				a.Source.GitHubRepo = res.GitHubRepo
				a.Source.HomepageURL = res.HomepageURL
				a.Source.DownloadPageURL = res.DownloadPageURL
				a.Source.Confidence = res.Confidence
				a.Source.ResolvedBy = "ai_ondemand"
				switch {
				case res.GitHubRepo != "":
					a.Source.Kind = "github_release"
				case res.WingetID != "":
					a.Source.Kind = "winget"
				case res.HomepageURL != "" || res.DownloadPageURL != "":
					a.Source.Kind = "official_web"
				}
				a.SourceStatus = model.SourceIdentified
				remoteUpdated = true
			}
		}
	}
	if remoteUpdated {
		byID := make(map[string]model.AppEntry, len(selected))
		for _, a := range selected {
			byID[a.AppID] = a
		}
		for i := range remote.Apps {
			if upd, ok := byID[remote.Apps[i].AppID]; ok {
				remote.Apps[i].Source = upd.Source
				remote.Apps[i].SourceStatus = upd.SourceStatus
			}
		}
		_, _ = syncer.SaveLocalManifest(s.store.SyncRepoDir(), *remote)
	}

	return s.installMgr.StartBatch(selected, portableRoot, peerPtr, ghToken, func() {
		// 安装批次结束后自动重新扫描一次本机软件
		_, _ = s.ScanLocalApps()
	})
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
	cfg, _ := s.store.Load()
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

func (s *AppService) ToggleWatcher(enable bool) watcher.WatcherStatus {
	if !enable {
		return s.watchEng.Stop()
	}
	cfg, _ := s.store.Load()
	var dirs, extraDls []string
	cloudClip := true
	if cfg != nil {
		dirs = cfg.PortableDirs
		extraDls = cfg.ExtraDownloadDirs
		cloudClip = cfg.EnableCloudLinkClip
	}
	return s.watchEng.Start(dirs, extraDls, cloudClip)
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
	// 如果是从监听事件一键收录，自动继承事件里捕获到的下载 URL
	if insp.Source.DownloadPageURL == "" {
		if u, code := s.watchEng.FindCapturedSourceForApp(insp.SuggestedName, filepath.Dir(exePath)); u != "" {
			insp.Source.DownloadPageURL = u
			insp.Source.ShareCode = code
			if insp.Source.Kind == "unknown" {
				insp.Source.Kind = "official_web"
				if code != "" {
					insp.Source.Kind = "cloud_share"
				}
				insp.Source.Confidence = 0.88
				insp.Source.ResolvedBy = "watcher_event"
			}
			insp.ExactSignals = append(insp.ExactSignals, "watcher_event")
		}
	}

	rec := watcher.BuildManualRecord(insp, customName)
	if err := watcher.SaveManualRecord(s.store.DataDir(), rec); err != nil {
		return nil, err
	}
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
	_, _ = s.ScanLocalApps()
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

func (s *AppService) overridesPath() string {
	return filepath.Join(s.store.DataDir(), "app-overrides.json")
}

func (s *AppService) loadOverrides() map[string]AppOverride {
	out := make(map[string]AppOverride)
	raw, err := os.ReadFile(s.overridesPath())
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *AppService) saveOverrides(m map[string]AppOverride) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.overridesPath(), data, 0o644)
}

// ToggleCustomLock 锁定或解锁指定软件的「自定义/非官方来源」状态（锁定后绝不被官版新版覆盖）
func (s *AppService) ToggleCustomLock(appID string, locked bool) (*model.ScanResult, error) {
	ov := s.loadOverrides()
	cur := ov[appID]
	cur.CustomLocked = locked
	ov[appID] = cur
	if err := s.saveOverrides(ov); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.lastScan != nil {
		for i := range s.lastScan.Manifest.Apps {
			if s.lastScan.Manifest.Apps[i].AppID == appID {
				s.lastScan.Manifest.Apps[i].CustomLocked = locked
				break
			}
		}
	}
	s.mu.Unlock()
	return s.GetLastScan()
}

// CheckAllUpdates 批量检测本机软件官方最新版（自动跳过已锁定自定义来源的软件）
func (s *AppService) CheckAllUpdates() (*updater.CheckAllResult, error) {
	scan, err := s.GetLastScan()
	if err != nil {
		return nil, err
	}
	cfg, _ := s.store.Load()
	ghToken := s.store.DecryptGitHubToken(cfg)
	res := updater.CheckUpdates(context.Background(), scan.Manifest.Apps, ghToken)
	return &res, nil
}

// UpgradeLocalApp 针对本机已检测到新版的软件，直接调用安全执行器原地升级
func (s *AppService) UpgradeLocalApp(appID string) (installer.InstallBatchState, error) {
	scan, err := s.GetLastScan()
	if err != nil {
		return installer.InstallBatchState{}, err
	}
	var target *model.AppEntry
	for i := range scan.Manifest.Apps {
		if scan.Manifest.Apps[i].AppID == appID {
			a := scan.Manifest.Apps[i]
			target = &a
			break
		}
	}
	if target == nil {
		return installer.InstallBatchState{}, fmt.Errorf("未找到软件 %s", appID)
	}
	if target.CustomLocked {
		return installer.InstallBatchState{}, errors.New("该软件已锁定为自定义来源，已拦截官版升级以防误覆盖")
	}
	cfg, _ := s.store.Load()
	portableRoot := filepath.Join(s.store.DataDir(), "portable-apps")
	if cfg != nil && len(cfg.PortableDirs) > 0 {
		portableRoot = cfg.PortableDirs[0]
	}
	// 若本机已装的绿色免安装软件有精确原目录，原地覆盖升级而非另建副本
	if meta, mErr := s.getMeta(target.AppID); mErr == nil && meta.RawInstallDir != "" && target.InstallKind == model.InstallKindPortable {
		s.installMgr.SetTargetDir(target.AppID, meta.RawInstallDir)
	}
	ghToken := s.store.DecryptGitHubToken(cfg)
	return s.installMgr.StartBatch([]model.AppEntry{*target}, portableRoot, nil, ghToken, func() {
		_, _ = s.ScanLocalApps()
	})
}

// BackupAppToPrivateVault 将绿色免安装软件目录打包成 ZIP 并上传到用户私有 GitHub 仓库的 vault-binaries Release（≤2GB，不污染 Git 历史）
func (s *AppService) BackupAppToPrivateVault(appID string) (*model.BackupAsset, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	ghToken := s.store.DecryptGitHubToken(cfg)
	if ghToken == "" {
		return nil, errors.New("请先在「设置」中填入 GitHub Personal Access Token（仅本机 DPAPI 加密保存，绝不同步 Git）")
	}
	if strings.TrimSpace(cfg.SyncRepoURL) == "" {
		return nil, errors.New("请先在「设置」中填写你的 GitHub 私有同步仓库地址")
	}
	meta, err := s.getMeta(appID)
	if err != nil {
		return nil, err
	}
	if meta.RawInstallDir == "" {
		return nil, errors.New("未找到该软件的本地安装目录")
	}

	tmpDir := filepath.Join(s.store.DataDir(), "vault-staging")
	assetName := fmt.Sprintf("pkg-%s.zip", strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(appID))
	zipPath := filepath.Join(tmpDir, assetName)
	defer os.Remove(zipPath)

	if _, _, err := vault.PackageDirToZip(meta.RawInstallDir, zipPath); err != nil {
		return nil, fmt.Errorf("打包软件目录失败: %w", err)
	}
	asset, err := vault.UploadAssetToGitHubVault(context.Background(), cfg.SyncRepoURL, ghToken, zipPath, assetName)
	if err != nil {
		return nil, err
	}

	// 保存到 app-overrides.json 与当前内存清单
	ov := s.loadOverrides()
	cur := ov[appID]
	cur.BackupAsset = asset
	ov[appID] = cur
	_ = s.saveOverrides(ov)

	s.mu.Lock()
	if s.lastScan != nil {
		for i := range s.lastScan.Manifest.Apps {
			if s.lastScan.Manifest.Apps[i].AppID == appID {
				s.lastScan.Manifest.Apps[i].BackupAsset = asset
				break
			}
		}
	}
	s.mu.Unlock()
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
