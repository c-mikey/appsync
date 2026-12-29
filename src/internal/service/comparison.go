package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

func (s *AppService) peerCacheDir() string {
	return filepath.Join(s.store.DataDir(), "peer-cache")
}

func (s *AppService) cloudSyncDir(repoURL string) string {
	key := sha256.Sum256([]byte(strings.TrimSpace(repoURL)))
	return filepath.Join(s.store.DataDir(), "cloud-sync", fmt.Sprintf("%x", key))
}

func (s *AppService) manifestDirs(repoURL string) []string {
	return []string{s.peerCacheDir(), s.cloudSyncDir(repoURL), s.store.SyncRepoDir()}
}

func manifestNewer(a, b string) bool {
	newTime, newErr := time.Parse(time.RFC3339, a)
	oldTime, oldErr := time.Parse(time.RFC3339, b)
	return newErr == nil && (oldErr != nil || newTime.After(oldTime))
}

func (s *AppService) readRemoteManifest(machineID string) (*model.MachineManifest, error) {
	if !syncer.ValidMachineID(machineID) {
		return nil, errors.New("目标设备标识无效")
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	var result *model.MachineManifest
	var readErr error
	for _, dir := range s.manifestDirs(cfg.SyncRepoURL) {
		manifest, err := syncer.LoadMachineByID(dir, machineID)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				readErr = err
			}
			continue
		}
		if dir == s.peerCacheDir() && s.hasDirectPair(machineID) {
			// Review and commit must use the same device snapshot as LAN refresh,
			// even when a cloud copy carries a later wall-clock time.
			return manifest, nil
		}
		if result == nil || manifestNewer(manifest.UpdatedAt, result.UpdatedAt) {
			result = manifest
		}
	}
	if result != nil {
		return result, nil
	}
	if readErr == nil {
		readErr = errors.New("尚未收到该设备的清单")
	}
	return nil, readErr
}

var errOlderPeerSnapshot = errors.New("对方清单的扫描时间早于已有快照")

func (s *AppService) savePairedBundle(bundle peer.PeerBundle) error {
	if err := s.savePeerBundle(bundle); !errors.Is(err, errOlderPeerSnapshot) {
		return err
	}
	// Renewing authorization should leave a newer inventory intact.
	return nil
}

func (s *AppService) savePeerBundle(bundle peer.PeerBundle) error {
	cfg, err := s.store.Load()
	if err != nil {
		return err
	}
	if bundle.Manifest.MachineID == cfg.MachineID {
		return errors.New("无法把本机当作配对设备")
	}
	s.peerCacheMu.Lock()
	defer s.peerCacheMu.Unlock()
	previous, err := syncer.LoadMachineByID(s.peerCacheDir(), bundle.Manifest.MachineID)
	if err == nil && manifestNewer(previous.UpdatedAt, bundle.Manifest.UpdatedAt) {
		return errOlderPeerSnapshot
	}
	shared := syncer.ShareableManifest(bundle.Manifest)
	if _, err := syncer.SaveLocalManifest(s.peerCacheDir(), shared); err != nil {
		return fmt.Errorf("保存设备快照失败: %w", err)
	}
	s.savePeerIcons(shared.MachineID, peer.ManifestIcons(shared, bundle.Icons))
	return nil
}

func usedManifest(manifest model.MachineManifest) model.MachineManifest {
	shared := manifest
	shared.Apps = make([]model.AppEntry, 0, len(manifest.Apps))
	for _, app := range manifest.Apps {
		if app.ActuallyUsed && !app.LocationUnavailable && app.UserState != model.StateIgnored {
			shared.Apps = append(shared.Apps, app)
		}
	}
	return syncer.ShareableManifest(shared)
}

// Discovery and UI polling need no filesystem probes or transfer planning.
func (s *AppService) shareSummary() (machineID, machineName string, appCount int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastScan == nil {
		return "", "", 0
	}
	return s.lastScan.Manifest.MachineID, s.lastScan.Manifest.MachineName, len(s.lastScan.SharedAppIDs)
}

func (s *AppService) sharedScan(fresh bool) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
	return s.sharedScanWithContext(context.Background(), fresh)
}

func (s *AppService) sharedScanWithContext(ctx context.Context, fresh bool) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
	var err error
	if fresh {
		_, err = s.scanLocalApps(ctx)
		if err == nil {
			// A request from another computer can replace the local inventory
			// while this window is idle. Let it read the result without rescanning.
			s.mu.Lock()
			s.peerScanRevision++
			s.mu.Unlock()
		}
	} else {
		_, err = s.GetLastScan()
	}
	if err != nil {
		return model.MachineManifest{}, nil, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return model.MachineManifest{}, nil, err
	}
	roots := s.portableRoots(cfg.PortableDirs)
	// Scans publish immutable snapshots. Release the lock before touching
	// portable folders, which can be on a disconnected or slow drive.
	s.mu.RLock()
	scan, metadata := s.lastScan, s.localMeta
	s.mu.RUnlock()
	manifest := usedManifest(scan.Manifest)
	local := make(map[string]scanner.LocalAppMeta, len(manifest.Apps))
	for i := range manifest.Apps {
		if err := ctx.Err(); err != nil {
			return model.MachineManifest{}, nil, err
		}
		app := &manifest.Apps[i]
		app.PortableShareAvailable = false
		if meta, ok := metadata[app.AppID]; ok {
			local[app.AppID] = meta
			_, versionKnown := syncer.CompareAppVersions(app.Version, app.Version)
			if app.InstallKind == model.InstallKindPortable && !app.CustomLocked && versionKnown && peer.SupportsPortableArchive(manifest.OS) {
				_, folderErr := peer.PortableTransferDir(meta, roots)
				app.PortableShareAvailable = folderErr == nil
			}
		}
	}
	return manifest, local, nil
}

func (s *AppService) SyncNow(confirmedRemoteURL string) (*syncer.GitSyncStatus, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.SyncRepoURL) != strings.TrimSpace(confirmedRemoteURL) {
		return nil, errors.New("同步仓库已变更，请核对目标地址后重新确认")
	}
	scan, err := s.GetLastScan()
	if err != nil {
		return nil, err
	}
	status := syncer.SyncWithGitHub(context.Background(), s.cloudSyncDir(cfg.SyncRepoURL), cfg.SyncRepoURL, usedManifest(scan.Manifest))
	return &status, nil
}

// A saved manifest is not necessarily a live route. Describe how to
// renew the selected copy without exposing pairing tokens or endpoints.
func (s *AppService) machineRefreshMode(machineID, dir, repo string) string {
	if s.hasDirectPair(machineID) {
		return "direct"
	}
	if dir != s.peerCacheDir() && strings.TrimSpace(repo) != "" {
		return "cloud"
	}
	if s.peerMgr != nil {
		if info, ok := s.peerMgr.GetPairedPeer(machineID); ok {
			if info.Mode == "public_relay" && !info.Durable {
				return "relay"
			}
			if info.Durable && info.InboundToken != "" {
				return "incoming"
			}
		}
	}
	return "saved"
}

func (s *AppService) ListSyncedMachines() ([]syncer.MachineSummary, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	devices := make(map[string]syncer.MachineSummary)
	direct := make(map[string]bool)
	for _, dir := range s.manifestDirs(cfg.SyncRepoURL) {
		list, err := syncer.ListMachines(dir, cfg.MachineID)
		if err != nil {
			return nil, err
		}
		for _, device := range list {
			if direct[device.MachineID] {
				continue
			}
			if dir == s.peerCacheDir() && s.hasDirectPair(device.MachineID) {
				direct[device.MachineID] = true
			}
			old, exists := devices[device.MachineID]
			if !exists || manifestNewer(device.UpdatedAt, old.UpdatedAt) {
				if !device.IsCurrent {
					device.RefreshMode = s.machineRefreshMode(device.MachineID, dir, cfg.SyncRepoURL)
				}
				devices[device.MachineID] = device
			}
		}
	}
	s.mu.RLock()
	if s.lastScan != nil {
		manifest := s.lastScan.Manifest
		devices[cfg.MachineID] = syncer.MachineSummary{
			MachineID: cfg.MachineID, MachineName: cfg.MachineName, UpdatedAt: manifest.UpdatedAt,
			AppCount: len(s.lastScan.SharedAppIDs), IsCurrent: true,
		}
	}
	s.mu.RUnlock()
	list := make([]syncer.MachineSummary, 0, len(devices))
	for _, device := range devices {
		list = append(list, device)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsCurrent != list[j].IsCurrent {
			return list[i].IsCurrent
		}
		if list[i].MachineName != list[j].MachineName {
			return list[i].MachineName < list[j].MachineName
		}
		return list[i].MachineID < list[j].MachineID
	})
	return list, nil
}

func (s *AppService) CreateDemoMachine() ([]syncer.MachineSummary, error) {
	if err := syncer.CreateDemoRemoteManifest(s.peerCacheDir()); err != nil {
		return nil, err
	}
	return s.ListSyncedMachines()
}

func (s *AppService) CompareWithMachine(machineID string) (*model.DiffResult, error) {
	return s.compareWithMachine(machineID, false)
}

func (s *AppService) RefreshComparison(machineID string) (*model.DiffResult, error) {
	return s.compareWithMachine(machineID, true)
}

func (s *AppService) compareWithMachine(machineID string, refresh bool) (*model.DiffResult, error) {
	if !syncer.ValidMachineID(machineID) {
		return nil, errors.New("目标设备标识无效")
	}
	var refreshErr error
	var remote *model.MachineManifest
	if refresh {
		// Both inventories are independent. Do not make the other computer
		// wait for our scan, or publish its response if our own scan failed.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var wg sync.WaitGroup
		var bundle *peer.PeerBundle
		var err error
		wg.Go(func() { bundle, err = s.peerMgr.RefreshLANPeer(ctx, machineID) })
		_, localErr := s.ScanLocalApps()
		if localErr != nil {
			cancel()
		}
		wg.Wait()
		if localErr != nil {
			return nil, fmt.Errorf("刷新本机清单失败: %w", localErr)
		}
		switch {
		case err != nil:
			refreshErr = err
		case bundle == nil || !bundle.Fresh || bundle.Manifest.MachineID != machineID:
			refreshErr = errors.New("未收到指定设备的实时清单")
		default:
			if refreshErr = s.savePeerBundle(*bundle); refreshErr == nil {
				shared := syncer.ShareableManifest(bundle.Manifest)
				remote = &shared
			}
		}
	} else if _, err := s.GetLastScan(); err != nil {
		return nil, err
	}
	if remote == nil {
		var err error
		remote, err = s.readRemoteManifest(machineID)
		if err != nil {
			return nil, fmt.Errorf("读取目标设备清单失败: %w", errors.Join(refreshErr, err))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if machineID == s.lastScan.Manifest.MachineID {
		return nil, errors.New("不能与本机进行跨机对比")
	}
	diff := s.planComparisonLocked(*remote)
	if refresh && refreshErr == nil {
		diff.Freshness = "live"
	} else if refreshErr != nil {
		diff.RefreshError = refreshErr.Error()
	}
	if s.confirmedDiffs == nil {
		s.confirmedDiffs = make(map[string]model.DiffResult)
	}
	s.confirmedDiffs[machineID] = diff
	return &diff, nil
}

func sourceIsUnconfirmedAI(src model.SourceInfo) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(src.ResolvedBy)), "ai")
}

// Peer-supplied provenance, including a manual edit on the other PC, is
// never the receiver's approval to execute an arbitrary repository's files.
func confirmedGitHubSource(app model.AppEntry) bool {
	repo := app.Source.GitHubRepo
	if app.CustomLocked || sourceIsUnconfirmedAI(app.Source) || !gitHubRepoPattern.MatchString(repo) || strings.Contains(repo, "..") {
		return false
	}
	if trustedLatest(app) {
		return true
	}
	// Rebuild the binding using local rules, without the peer's source.
	candidate := app
	candidate.Source = model.SourceInfo{}
	applyVerifiedSource(&candidate)
	scanner.ApplyProductCatalog(&candidate)
	if candidate.Source.GitHubRepo != "" {
		return strings.EqualFold(candidate.Source.GitHubRepo, repo)
	}
	switch strings.ToLower(repo) {
	case "pingdotgg/t3code":
		return runtime.GOOS == "windows" && scanner.IsT3CodeWindowsBeta(app)
	case "joeseesun/sip":
		return strings.EqualFold(app.DisplayName, "Sip") && strings.EqualFold(app.ExeName, "Sip.exe") && strings.EqualFold(app.PEProductName, "Sip")
	case "git-for-windows/git":
		return scanner.CanonicalAppKey(app.DisplayName) == "git" && strings.EqualFold(app.ExeName, "git.exe") &&
			(app.Publisher == "The Git Development Community" || app.SignerSubject == "Johannes Schindelin")
	case "obsidianmd/obsidian-releases":
		return scanner.CanonicalAppKey(app.DisplayName) == "obsidian" && strings.EqualFold(app.ExeName, "Obsidian.exe") &&
			(app.Publisher == "Obsidian" || app.Publisher == "Dynalist Inc." || app.SignerSubject == "Dynalist Inc.")
	}
	return false
}

// Resolve the product independently. A registration on another device cannot
// by itself prove that a package ID belongs to the displayed application.
func confirmedPeerWinGetSource(app model.AppEntry) bool {
	src := app.Source
	if app.CustomLocked || src.MSIXFamily != "" || src.GitHubRepo != "" ||
		(src.ResolvedBy != "winget_registration" && src.ResolvedBy != "winget_catalog") {
		return false
	}
	identity := app
	identity.Source = model.SourceInfo{}
	identity.ExactSignals = nil
	if product, ok := scanner.WindowsCatalogProduct(identity); ok {
		return strings.EqualFold(product.ID, src.WingetID)
	}
	switch strings.ToLower(src.WingetID) {
	case "tailscale.tailscale":
		return scanner.CanonicalAppKey(app.DisplayName) == "tailscale" && strings.EqualFold(app.ExeName, "tailscale-ipn.exe") &&
			strings.EqualFold(strings.TrimSuffix(app.Publisher, "."), "Tailscale Inc")
	case "obsidian.obsidian":
		return scanner.CanonicalAppKey(app.DisplayName) == "obsidian" && strings.EqualFold(app.ExeName, "Obsidian.exe") &&
			(app.Publisher == "Obsidian" || app.Publisher == "Dynalist Inc.")
	}
	return false
}

func installChannel(app model.AppEntry, crossMachine bool) string {
	if scanner.SourceReviewRequired(app) {
		if backupMatchesVersion(app) {
			return "private_vault"
		}
		return ""
	}
	src := app.Source
	if app.InstallKind == model.InstallKindMSIX || src.MSIXFamily != "" {
		if runtime.GOOS == "windows" && scanner.StoreListingURI(app) != "" {
			return "microsoft_store"
		}
		return ""
	}
	if src.ResolvedBy == "product_catalog" {
		if product, ok := scanner.WindowsCatalogProduct(app); runtime.GOOS == "windows" && ok && product.ID == src.WingetID {
			return "winget_manifest"
		}
		return ""
	}
	if confirmedGitHubSource(app) {
		return "github_release"
	}
	if src.WingetID != "" && !sourceIsUnconfirmedAI(src) && (!crossMachine || confirmedPeerWinGetSource(app)) {
		brew := strings.HasPrefix(strings.ToLower(src.WingetID), "brew:")
		if runtime.GOOS == "windows" && !brew {
			return "winget"
		}
		if runtime.GOOS == "darwin" && brew && !crossMachine {
			return "homebrew"
		}
	}
	if backupMatchesVersion(app) {
		return "private_vault"
	}
	if !metadataWebsiteOnly(src) && installer.ManualDownloadPage(src) != "" {
		return "website"
	}
	return ""
}

func (s *AppService) hasDirectPair(machineID string) bool {
	if s.peerMgr == nil {
		return false
	}
	info, ok := s.peerMgr.GetPairedPeer(machineID)
	return ok && info.Durable && info.BaseURL != "" && info.AuthToken != ""
}

func metadataWebsiteOnly(src model.SourceInfo) bool {
	return src.Kind == scanner.MetadataWebsiteKind && src.GitHubRepo == "" && src.WingetID == "" && src.MSIXFamily == ""
}

// Match legacy snapshots by multiple signals. Never override a user-specified source.
func applyVerifiedSource(app *model.AppEntry) {
	if scanner.SourceReviewRequired(*app) || app.CustomLocked || sourceIsManual(app.Source) || (hasSource(app.Source) && !metadataWebsiteOnly(app.Source)) || sourceIsUnconfirmedAI(app.Source) {
		return
	}
	eq := strings.EqualFold
	var repo string
	switch {
	case eq(app.DisplayName, "Capwise") && eq(app.ExeName, "Capwise.exe") && eq(app.Publisher, "capwise") && (eq(app.PEProductName, "Cap") || eq(app.PEProductName, "Capwise")):
		repo = "joeseesun/capwise"
	case eq(app.DisplayName, "SubCast") && eq(app.ExeName, "subcast.exe") && eq(app.Publisher, "qiaomu") && eq(app.PEProductName, "SubCast"):
		repo = "joeseesun/subcast"
	default:
		return
	}
	app.Source = model.SourceInfo{Kind: "github_release", GitHubRepo: repo, HomepageURL: "https://github.com/" + repo, ResolvedBy: "known_source", Confidence: 1}
	app.SourceStatus = model.SourceIdentified
}

// Older manifests may include several launchers from one physical installation.
// Use directory evidence before ShareableManifest removes private paths.
func compactSnapshot(remote model.MachineManifest) model.MachineManifest {
	return syncer.CompactSnapshot(remote)
}

func (s *AppService) planComparisonLocked(remote model.MachineManifest) model.DiffResult {
	remote = compactSnapshot(remote)
	legacyPortable := make(map[string]bool)
	for i := range remote.Apps {
		app := &remote.Apps[i]
		if app.InstallKind == model.InstallKindPortable && (app.DiscoverySource == "muicache" || app.DiscoverySource == "shortcut") && !app.CustomLocked && !sourceIsManual(app.Source) {
			legacyPortable[app.AppID] = true
		}
		scanner.NormalizeLegacyWebsiteSource(app)
		discardStaleCatalogSource(app)
		applyVerifiedSource(app)
		if runtime.GOOS == "windows" && remote.OS == "windows" {
			scanner.ApplyProductCatalog(app)
			scanner.ApplyVerifiedProductPage(app)
		}
		if !app.CustomLocked && !sourceIsManual(app.Source) && (!hasSource(app.Source) || metadataWebsiteOnly(app.Source)) && scanner.ApplyKnownOfficialSource(*app, &app.Source) {
			app.SourceStatus = model.SourceIdentified
		}
	}
	if runtime.GOOS == "windows" && remote.OS == "windows" {
		remote.Apps = compactLegacyFeishuRecommendation(remote.Apps)
	}
	remote = syncer.ShareableManifest(remote)
	if remote.OS == "windows" {
		for i, app := range remote.Apps {
			// Sharing strips non-HTTPS and private URLs, including updater
			// feeds in older inventories. Rebuild only a public, locally
			// corroborated product page. Do not reuse the stripped address.
			if !hasSource(app.Source) && (app.Source.ResolvedBy == "electron_meta" || app.Source.ResolvedBy == "registry_url" || app.Source.ResolvedBy == "builtin_catalog") {
				candidate := app
				candidate.Source = model.SourceInfo{}
				if scanner.ApplyVerifiedProductPage(&candidate) {
					app = candidate
				}
			}
			remote.Apps[i] = scanner.NormalizeLegacyInventoryEntry(app)
			// An old shortcut or usage trace alone cannot prove that this
			// software runs without installation. Keep the download evidence.
			if app.InstallKind == model.InstallKindPortable && !app.PortableShareAvailable &&
				app.BackupAsset == nil && legacyPortable[app.AppID] {
				remote.Apps[i].InstallKind = model.InstallKindUnknown
			}
		}
	}
	diff := syncer.CompareManifests(s.lastScan.Manifest, remote)
	remoteOS := strings.ToLower(strings.TrimSpace(remote.OS))
	// This view has a single direction. Version ordering never makes a local
	// application eligible for remote installation, even with a forged selection.
	missing := make([]model.DiffItem, 0, diff.MissingCount)
	for _, item := range diff.Items {
		if item.Status == model.DiffMissingOnLocal && item.RemoteApp != nil && item.LocalApp == nil {
			if (remoteOS == "windows" || remoteOS == "") && item.RemoteApp.InstallKind == model.InstallKindMSIX &&
				item.RemoteApp.Source.Kind != "app_store" && s.lastScan.Summary.StoreScanError != "" {
				diff.AmbiguousCount++
				continue
			}
			missing = append(missing, item)
		}
	}
	diff.Items, diff.MissingCount = missing, len(missing)
	diff.OutdatedCount, diff.LocalNewerCount, diff.LocalOnlyCount, diff.SyncedCount, diff.VersionUnknownCount = 0, 0, 0, 0, 0
	matchingPlatform := remote.OS == runtime.GOOS && remote.Arch == runtime.GOARCH
	archiveSupported := peer.SupportsPortableArchive(remote.OS)
	paired := s.hasDirectPair(remote.MachineID)
	unavailable := paired && s.peerMgr.LANRouteUnavailable(remote.MachineID)
	direct := matchingPlatform && archiveSupported && paired && !unavailable
	for i := range diff.Items {
		item := &diff.Items[i]
		if item.InstallBlockedReason != "" {
			continue
		}
		if remote.MachineID == "demo-office-pc" {
			item.InstallBlockedReason = "演示清单不能执行安装"
			continue
		}
		app := *item.RemoteApp
		// A project name in an old build record is a clue, not approval to
		// download and execute its releases.
		if app.Source.GitHubRepo != "" && !confirmedGitHubSource(app) && !sourceIsUnconfirmedAI(app.Source) && !app.CustomLocked && gitHubRepoPattern.MatchString(app.Source.GitHubRepo) && !strings.Contains(app.Source.GitHubRepo, "..") {
			app.Source.DownloadPageURL = "https://github.com/" + app.Source.GitHubRepo + "/releases"
			app.Source.WingetID = ""
			item.RemoteApp = &app
		}
		item.InstallChannel = installChannel(app, true)
		if item.InstallChannel == "microsoft_store" && remoteOS != "windows" {
			item.InstallChannel = ""
		}
		if direct && app.InstallKind == model.InstallKindPortable && app.PortableShareAvailable {
			item.InstallChannel = "lan_peer"
		}
		switch {
		case item.InstallChannel == "" && scanner.SourceReviewRequired(app):
			item.InstallBlockedReason = "更新配置无法确认公开下载来源。请在对方电脑的软件详情中核对来源后，再刷新清单。"
		case item.InstallChannel == "" && app.Source.WingetID != "" && !strings.HasPrefix(strings.ToLower(app.Source.WingetID), "brew:"):
			item.InstallBlockedReason = "无法核实 WinGet 包名与软件的对应关系，请核对产品网站"
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindMSIX && (remoteOS == "darwin" || app.Source.Kind == "app_store"):
			item.InstallBlockedReason = "仅识别到 Mac App Store 应用，请在 Mac App Store 或发布者网站查找"
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindMSIX:
			item.InstallBlockedReason = scanner.RetiredStoreReason(app)
			if item.InstallBlockedReason == "" {
				item.InstallBlockedReason = "仅识别到 Windows 包名，请在 Microsoft Store 或发布者网站查找"
			}
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindPortable && !archiveSupported:
			item.InstallBlockedReason = "当前的目录直传无法保留 macOS 应用签名，请获取发布者提供的完整安装包"
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindPortable && app.PortableShareAvailable && !matchingPlatform:
			item.InstallBlockedReason = "两台电脑的系统或架构不一致，无法直传"
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindPortable && app.PortableShareAvailable && unavailable:
			item.InstallBlockedReason = "当前无法直传，请在对方电脑开启共享后刷新清单"
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindPortable && app.PortableShareAvailable && !paired:
			item.InstallBlockedReason = "对方尚无可用的直传地址，请在对方开启共享并刷新，或两端开启共享后重新配对"
		case item.InstallChannel == "" && metadataWebsiteOnly(app.Source):
			item.InstallBlockedReason = "应用登记的网站尚未核验，请核对发布者提供的下载来源"
		case item.InstallChannel == "" && app.InstallKind == model.InstallKindPortable:
			item.InstallBlockedReason = "清单中没有可直传的程序目录或下载来源"
		case item.InstallChannel == "":
			item.InstallBlockedReason = "缺少可用的下载来源，请在对方电脑补充后刷新"
		case item.InstallChannel == "microsoft_store":
			item.InstallTargetPath = "打开 Microsoft Store 产品页，由你决定是否获取"
		case item.InstallChannel != "website" && !versionMatches(app.Version, app.Version):
			if item.InstallChannel == "github_release" && app.Version == "" && trustedLatest(app) {
				item.InstallChannel = "github_latest"
			} else if item.InstallChannel == "github_release" && gitHubRepoPattern.MatchString(app.Source.GitHubRepo) {
				item.RemoteApp.Source.DownloadPageURL = "https://github.com/" + app.Source.GitHubRepo + "/releases"
				item.InstallChannel = "website"
			} else if installer.ManualDownloadPage(app.Source) != "" {
				item.InstallChannel = "website"
			} else {
				item.InstallBlockedReason = "对方清单没有可核实的版本，暂时无法自动安装"
			}
		case item.InstallChannel == "private_vault" && (remote.OS != runtime.GOOS || remote.Arch != runtime.GOARCH):
			item.InstallBlockedReason = "私有备份仅支持相同系统与架构"
		}
		if item.InstallChannel == "website" {
			item.InstallTargetPath = "浏览器打开来源页面，由你确认并安装"
		}
	}
	blockConflictingWinGetTargets(diff.Items)
	return diff
}

// A missing version requires an independently recognized product.
func trustedLatest(app model.AppEntry) bool {
	if app.CustomLocked || sourceIsUnconfirmedAI(app.Source) || !gitHubRepoPattern.MatchString(app.Source.GitHubRepo) || strings.Contains(app.Source.GitHubRepo, "..") {
		return false
	}
	return strings.EqualFold(app.Source.GitHubRepo, "cloudflare/cloudflared") &&
		strings.EqualFold(app.DisplayName, "cloudflared") && strings.EqualFold(app.ExeName, "cloudflared.exe") &&
		strings.EqualFold(app.SignerSubject, "Cloudflare")
}
