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
	"time"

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
		return errors.New("对方清单的扫描时间早于已有快照")
	}
	if _, err := syncer.SaveLocalManifest(s.peerCacheDir(), syncer.ShareableManifest(bundle.Manifest)); err != nil {
		return fmt.Errorf("保存设备快照失败: %w", err)
	}
	if len(bundle.Icons) != 0 {
		s.savePeerIcons(bundle.Manifest.MachineID, bundle.Icons)
	}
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

func (s *AppService) sharedScan(fresh bool) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
	var err error
	if fresh {
		_, err = s.ScanLocalApps()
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
	s.mu.RLock()
	defer s.mu.RUnlock()
	manifest := usedManifest(s.lastScan.Manifest)
	local := make(map[string]scanner.LocalAppMeta, len(manifest.Apps))
	for i := range manifest.Apps {
		app := &manifest.Apps[i]
		if meta, ok := s.localMeta[app.AppID]; ok {
			local[app.AppID] = meta
			_, versionKnown := syncer.CompareAppVersions(app.Version, app.Version)
			if !app.CustomLocked && versionKnown {
				_, folderErr := peer.PortableShareDir(meta, roots)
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

func (s *AppService) ListSyncedMachines() ([]syncer.MachineSummary, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	devices := make(map[string]syncer.MachineSummary)
	for _, dir := range s.manifestDirs(cfg.SyncRepoURL) {
		list, err := syncer.ListMachines(dir, cfg.MachineID)
		if err != nil {
			return nil, err
		}
		for _, device := range list {
			old, exists := devices[device.MachineID]
			if !exists || manifestNewer(device.UpdatedAt, old.UpdatedAt) {
				devices[device.MachineID] = device
			}
		}
	}
	s.mu.RLock()
	if s.lastScan != nil {
		manifest := s.lastScan.Manifest
		devices[cfg.MachineID] = syncer.MachineSummary{
			MachineID: cfg.MachineID, MachineName: cfg.MachineName, UpdatedAt: manifest.UpdatedAt,
			AppCount: s.lastScan.Summary.ActuallyUsed, IsCurrent: true,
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
		if _, err := s.ScanLocalApps(); err != nil {
			return nil, fmt.Errorf("刷新本机清单失败: %w", err)
		}
		bundle, err := s.peerMgr.RefreshLANPeer(context.Background(), machineID)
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
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if machineID == s.lastScan.Manifest.MachineID {
		return nil, errors.New("不能与本机进行跨机对比")
	}
	diff := s.planComparisonLocked(*remote, s.portableRoots(cfg.PortableDirs), s.installRoot(cfg))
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
	return strings.HasPrefix(src.ResolvedBy, "ai:") || strings.HasPrefix(src.ResolvedBy, "ai_")
}

func installChannel(app model.AppEntry, crossMachine bool) string {
	src := app.Source
	if src.GitHubRepo != "" && !sourceIsUnconfirmedAI(src) {
		return "github_release"
	}
	if src.WingetID != "" && !sourceIsUnconfirmedAI(src) {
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
	if sourceURL(src.DownloadPageURL) || sourceURL(src.HomepageURL) {
		return "website"
	}
	return ""
}

func (s *AppService) canPullPortable(remote model.MachineManifest) bool {
	if s.peerMgr == nil || remote.OS != runtime.GOOS || remote.Arch != runtime.GOARCH {
		return false
	}
	info, ok := s.peerMgr.GetPairedPeer(remote.MachineID)
	return ok && info.Durable && info.BaseURL != "" && info.AuthToken != ""
}

func (s *AppService) planComparisonLocked(remote model.MachineManifest, roots []string, installRoot string) model.DiffResult {
	remote = syncer.ShareableManifest(remote)
	for i := range remote.Apps {
		app := &remote.Apps[i]
		if !app.CustomLocked && !sourceIsManual(app.Source) && !hasSource(app.Source) && scanner.ApplyKnownOfficialSource(app.DisplayName, &app.Source) {
			app.SourceStatus = model.SourceIdentified
		}
	}
	diff := syncer.CompareManifests(s.lastScan.Manifest, remote)
	direct := s.canPullPortable(remote)
	for i := range diff.Items {
		item := &diff.Items[i]
		if item.InstallBlockedReason != "" || (item.Status != model.DiffMissingOnLocal && item.Status != model.DiffOutdatedLocal) {
			continue
		}
		if remote.MachineID == "demo-office-pc" {
			item.InstallBlockedReason = "演示清单不能执行安装"
			continue
		}
		app := *item.RemoteApp
		item.InstallChannel = installChannel(app, true)
		if direct && app.InstallKind == model.InstallKindPortable && app.PortableShareAvailable {
			item.InstallChannel = "lan_peer"
		}
		switch {
		case item.InstallChannel == "":
			item.InstallBlockedReason = "当前平台没有可执行的来源，请先核对来源"
		case item.InstallChannel == "private_vault" && (remote.OS != runtime.GOOS || remote.Arch != runtime.GOARCH):
			item.InstallBlockedReason = "私有备份仅支持相同系统与架构"
		case item.InstallChannel == "website":
			item.InstallTargetPath = "浏览器打开来源页面，由你确认并安装"
		case item.LocalApp != nil && item.LocalApp.InstallKind != app.InstallKind:
			item.InstallBlockedReason = "本机与对方安装方式不同，请在本机详情核对更新"
		case item.LocalApp != nil && item.LocalApp.InstallKind == model.InstallKindPortable:
			local := s.localMeta[item.LocalApp.AppID]
			dir, err := peer.PortableShareDir(local, roots)
			if err != nil {
				item.InstallBlockedReason = "未找到已确认的独立软件目录，无法原地升级"
				continue
			}
			item.InstallTargetPath = scanner.SanitizePath(dir)
		case app.InstallKind == model.InstallKindPortable && runtime.GOOS == "windows":
			item.InstallTargetPath = scanner.SanitizePath(installRoot)
		default:
			item.InstallTargetPath = "由安装包或系统软件包管理器选择"
		}
	}
	return diff
}
