package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/syncer"
	"github.com/appsync-project/appsync/internal/updater"
)

func (s *AppService) GetInstallBatchState() installer.InstallBatchState {
	return s.installMgr.GetState()
}

func (s *AppService) CancelInstallBatch() installer.InstallBatchState {
	return s.installMgr.Cancel()
}

func actionableItems(diff model.DiffResult) map[string]model.DiffItem {
	items := make(map[string]model.DiffItem)
	for _, item := range diff.Items {
		if item.RemoteApp != nil {
			items[item.AppID] = item
		}
	}
	return items
}

func eligibleItem(item model.DiffItem) bool {
	return item.RemoteApp != nil && item.InstallBlockedReason == "" &&
		(item.Status == model.DiffMissingOnLocal || item.Status == model.DiffOutdatedLocal)
}

type appPlanIdentity struct {
	ID, name, version, path, exe string
	kind                         model.InstallKind
	source                       model.SourceInfo
	backup                       model.BackupAsset
	locked                       bool
}

func appIdentity(app *model.AppEntry) appPlanIdentity {
	if app == nil {
		return appPlanIdentity{}
	}
	identity := appPlanIdentity{
		ID: app.AppID, name: app.DisplayName, version: app.Version, path: app.InstallPath, exe: app.ExeName,
		kind: app.InstallKind, source: app.Source, locked: app.CustomLocked,
	}
	if app.BackupAsset != nil {
		identity.backup = *app.BackupAsset
	}
	return identity
}

func samePlan(a, b model.DiffItem) bool {
	return a.Status == b.Status && a.InstallChannel == b.InstallChannel && a.InstallTargetPath == b.InstallTargetPath &&
		appIdentity(a.LocalApp) == appIdentity(b.LocalApp) && appIdentity(a.RemoteApp) == appIdentity(b.RemoteApp)
}

func versionMatches(a, b string) bool {
	comparison, known := syncer.CompareAppVersions(a, b)
	return known && comparison == 0
}

func backupMatchesVersion(app model.AppEntry) bool {
	return app.BackupAsset != nil && app.BackupAsset.APIURL != "" && versionMatches(app.BackupAsset.Version, app.Version)
}

func (s *AppService) startReviewedBatch(p *installPlan, appIDs []string) (installer.InstallBatchState, error) {
	machineID := p.machine
	if len(appIDs) == 0 {
		return installer.InstallBatchState{}, errors.New("请先选择要安装的软件")
	}
	if s.installMgr.GetState().Running {
		return installer.InstallBatchState{}, errors.New("当前已有安装任务正在运行")
	}
	remote, err := s.readRemoteManifest(machineID)
	if err != nil {
		return installer.InstallBatchState{}, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return installer.InstallBatchState{}, err
	}
	if _, err := s.ScanLocalApps(); err != nil {
		return installer.InstallBatchState{}, err
	}
	root, roots := s.installRoot(cfg), s.portableRoots(cfg.PortableDirs)
	selection := make(map[string]model.DiffItem)
	versions := make(map[string]string)
	channels := make(map[string]string)
	targets, originalEntries := make(map[string]string), make(map[string]string)
	apps := make([]model.AppEntry, 0, len(appIDs))
	var planErr error

	s.mu.RLock()
	current := actionableItems(s.planComparisonLocked(*remote, roots, root))
	previous := p.items
	for _, id := range appIDs {
		if _, included := selection[id]; included {
			continue
		}
		item := current[id]
		switch {
		case item.InstallBlockedReason != "":
			planErr = fmt.Errorf("%s · %s", item.DisplayName, item.InstallBlockedReason)
		case !eligibleItem(item) || !samePlan(previous[id], item):
			planErr = errors.New("安装计划已变更，请刷新对比并重新确认")
		}
		if planErr != nil {
			break
		}
		entry := *item.RemoteApp
		entry.PortableShareAvailable = item.InstallChannel == "lan_peer"
		versions[id] = item.RemoteVersion
		channels[id] = item.InstallChannel
		if !backupMatchesVersion(entry) || item.InstallChannel != "private_vault" {
			entry.BackupAsset = nil
		}
		if item.InstallChannel == "website" || item.InstallChannel == "private_vault" || item.InstallChannel == "lan_peer" {
			entry.Source.GitHubRepo, entry.Source.WingetID = "", ""
		}
		if item.InstallChannel == "lan_peer" {
			entry.Source.HomepageURL, entry.Source.DownloadPageURL = "", ""
		}
		if item.LocalApp != nil {
			local := s.localMeta[item.LocalApp.AppID]
			if localPathKey(p.entries[id]) != localPathKey(local.RawExePath) {
				planErr = errors.New("原程序入口已变更，请重新确认")
				break
			}
			if item.LocalApp.InstallKind == model.InstallKindPortable && item.InstallChannel != "website" {
				dir, err := peer.PortableShareDir(local, roots)
				if err != nil {
					planErr = err
					break
				}
				targets[id] = dir
				entry.ExeName = item.LocalApp.ExeName
			}
			originalEntries[id] = local.RawExePath
		}
		selection[id] = item
		apps = append(apps, entry)
	}
	s.mu.RUnlock()
	if planErr != nil {
		return installer.InstallBatchState{}, planErr
	}

	authorize := func(_ context.Context, app model.AppEntry) error {
		latest, err := s.readRemoteManifest(machineID)
		if err != nil {
			return err
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		item := actionableItems(s.planComparisonLocked(*latest, roots, root))[app.AppID]
		if !eligibleItem(item) || !samePlan(selection[app.AppID], item) {
			return errors.New("软件或来源已变更，请刷新并重新确认安装")
		}
		if item.LocalApp != nil && localPathKey(originalEntries[app.AppID]) != localPathKey(s.localMeta[item.LocalApp.AppID].RawExePath) {
			return errors.New("本机原程序入口已变更，请重新确认")
		}
		return nil
	}
	verify := func(ctx context.Context, app model.AppEntry, task installer.InstallTask) error {
		return s.verifyInstalled(ctx, app, task, originalEntries[app.AppID])
	}
	var pairedPeer *peer.PairedPeerInfo
	if s.peerMgr != nil {
		if info, ok := s.peerMgr.GetPairedPeer(machineID); ok {
			pairedPeer = &info
		}
	}
	return s.installMgr.StartBatchWithOptions(apps, p.root, pairedPeer, s.store.DecryptGitHubToken(cfg), installer.BatchOptions{
		GitHubPackages: p.packages, TargetDirs: targets, ExpectedVersions: versions, Channels: channels, Authorize: authorize, Verify: verify,
		OnFinished: func() { _, _ = s.ScanLocalApps() },
	})
}

type checkedUpdate struct {
	before  appPlanIdentity
	version string
}

func (s *AppService) CheckAllUpdates() (*updater.CheckAllResult, error) {
	if _, err := s.GetLastScan(); err != nil {
		return nil, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	var candidates []model.AppEntry
	s.mu.RLock()
	for _, app := range s.lastScan.Manifest.Apps {
		if app.InstallKind != model.InstallKindUnknown && app.InstallKind != model.InstallKindMSIX && !app.LocationUnavailable && !s.localMeta[app.AppID].Manual && !sourceIsUnconfirmedAI(app.Source) {
			candidates = append(candidates, app)
		}
	}
	s.mu.RUnlock()
	result := updater.CheckUpdates(context.Background(), candidates, s.store.DecryptGitHubToken(cfg))
	plans := make(map[string]checkedUpdate)
	for _, app := range candidates {
		update := result.Results[app.AppID]
		order, known := syncer.CompareAppVersions(app.Version, update.LatestVersion)
		if update.HasUpdate && known && order < 0 {
			plans[app.AppID] = checkedUpdate{before: appIdentity(&app), version: update.LatestVersion}
		} else if update.HasUpdate {
			update.HasUpdate = false
			update.Message = "无法确认本机和新发布的版本顺序"
			result.Results[app.AppID] = update
			result.UpdatesFound--
		}
	}
	s.mu.Lock()
	s.checkedUpdates = plans
	s.mu.Unlock()
	return &result, nil
}

func (s *AppService) upgradeLocalApp(appID string, p *installPlan) (installer.InstallBatchState, error) {
	if s.installMgr.GetState().Running {
		return installer.InstallBatchState{}, errors.New("当前已有安装任务正在运行")
	}
	cfg, err := s.store.Load()
	if err != nil {
		return installer.InstallBatchState{}, err
	}
	if _, err := s.ScanLocalApps(); err != nil {
		return installer.InstallBatchState{}, err
	}
	var targetDir string
	s.mu.RLock()
	idx := s.appIndexLocked(appID)
	if idx < 0 {
		s.mu.RUnlock()
		return installer.InstallBatchState{}, errors.New("重新扫描后找不到该软件")
	}
	app := s.lastScan.Manifest.Apps[idx]
	update := s.checkedUpdates[appID]
	local := s.localMeta[appID]
	s.mu.RUnlock()
	if app.CustomLocked || app.LocationUnavailable || app.UserState == model.StateIgnored || local.Manual {
		return installer.InstallBatchState{}, errors.New("软件已锁定、忽略或缺少可确认的自动升级入口")
	}
	if update != p.update || localPathKey(p.entries[appID]) != localPathKey(local.RawExePath) || update.version == "" || update.before != appIdentity(&app) {
		return installer.InstallBatchState{}, errors.New("软件或来源已变更，请重新检查更新后确认新版")
	}
	if app.InstallKind == model.InstallKindPortable {
		targetDir, err = peer.PortableShareDir(local, s.portableRoots(cfg.PortableDirs))
		if err != nil {
			return installer.InstallBatchState{}, err
		}
	}
	authorize := func(_ context.Context, _ model.AppEntry) error {
		s.mu.RLock()
		defer s.mu.RUnlock()
		idx := s.appIndexLocked(appID)
		if idx < 0 || update.before != appIdentity(&s.lastScan.Manifest.Apps[idx]) ||
			localPathKey(s.localMeta[appID].RawExePath) != localPathKey(local.RawExePath) {
			return errors.New("软件或来源已变更，请重新检查更新")
		}
		return nil
	}
	verify := func(ctx context.Context, app model.AppEntry, task installer.InstallTask) error {
		return s.verifyInstalled(ctx, app, task, local.RawExePath)
	}
	app.BackupAsset = nil
	return s.installMgr.StartBatchWithOptions([]model.AppEntry{app}, s.installRoot(cfg), nil, s.store.DecryptGitHubToken(cfg), installer.BatchOptions{
		GitHubPackages: p.packages, TargetDirs: map[string]string{appID: targetDir}, ExpectedVersions: map[string]string{appID: update.version},
		Channels:  map[string]string{appID: "github_release"},
		Authorize: authorize, Verify: verify, OnFinished: func() { _, _ = s.ScanLocalApps() },
	})
}

func (s *AppService) verifyInstalled(ctx context.Context, want model.AppEntry, task installer.InstallTask, originalEntry string) error {
	if task.ExpectedVersion == "" {
		return errors.New("没有可核对的目标版本")
	}
	if _, err := s.scanLocalApps(ctx); err != nil {
		return err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, original := localPathKey(task.TargetPath), localPathKey(originalEntry)
	confirmed := 0
	for _, app := range s.lastScan.Manifest.Apps {
		meta := s.localMeta[app.AppID]
		path := localPathKey(meta.RawExePath)
		if app.LocationUnavailable || !entryAvailable(meta.RawExePath) {
			continue
		}
		if entry != "" {
			if path != entry && localPathKey(meta.RawInstallDir) != entry {
				continue
			}
		} else if !syncer.SameStrongIdentity(app, want) {
			continue
		}
		if original != "" && original != path {
			continue
		}
		version := app.Version
		if entry != "" && meta.ExeVersion != "" {
			version = meta.ExeVersion
		}
		if versionMatches(version, task.ExpectedVersion) {
			confirmed++
		}
	}
	if confirmed != 1 {
		return fmt.Errorf("复扫未能唯一确认版本 %s 和可用程序入口", task.ExpectedVersion)
	}
	return nil
}
