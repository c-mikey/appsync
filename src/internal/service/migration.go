package service

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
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
		!item.RemoteApp.CustomLocked && !item.RemoteApp.LocationUnavailable && item.RemoteApp.UserState != model.StateIgnored &&
		item.Status == model.DiffMissingOnLocal && item.LocalApp == nil && item.InstallChannel != ""
}

type appPlanIdentity struct {
	ID, name, version, path, exe string
	publisher, signer, product   string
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
		publisher: app.Publisher, signer: app.SignerSubject, product: app.PEProductName,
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

func (s *AppService) refreshBeforeApply(ctx context.Context) error {
	_, err := s.scanLocalApps(ctx)
	return err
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
	selection := make(map[string]model.DiffItem)
	versions := make(map[string]string)
	channels := make(map[string]string)
	apps := make([]model.AppEntry, 0, len(appIDs))
	var planErr error

	s.mu.Lock()
	latestDiff := s.planComparisonLocked(*remote)
	current := actionableItems(latestDiff)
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
			planErr = errors.New("安装计划已变更，请刷新差异清单并重新确认")
		}
		if planErr != nil {
			break
		}
		entry := *item.RemoteApp
		entry.PortableShareAvailable = item.InstallChannel == "lan_peer"
		versions[id] = p.versions[id]
		channels[id] = p.channels[id]
		if !backupMatchesVersion(entry) || item.InstallChannel != "private_vault" {
			entry.BackupAsset = nil
		}
		if item.InstallChannel == "website" || item.InstallChannel == "private_vault" || item.InstallChannel == "lan_peer" {
			entry.Source.GitHubRepo, entry.Source.WingetID = "", ""
		}
		if item.InstallChannel == "lan_peer" {
			entry.Source.HomepageURL, entry.Source.DownloadPageURL = "", ""
		}
		selection[id] = item
		apps = append(apps, entry)
	}
	if planErr != nil {
		// A retry must never reconstruct the rejected selection from a stale diff.
		delete(s.confirmedDiffs, machineID)
	}
	s.mu.Unlock()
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
		item := actionableItems(s.planComparisonLocked(*latest))[app.AppID]
		if !eligibleItem(item) || !samePlan(selection[app.AppID], item) {
			return errors.New("软件或来源已变更，请刷新并重新确认安装")
		}
		return nil
	}
	verify := func(ctx context.Context, app model.AppEntry, task *installer.InstallTask) error {
		return s.verifyDeployment(ctx, app, task, "", p.catalog[app.AppID])
	}
	var pairedPeer *peer.PairedPeerInfo
	if s.peerMgr != nil {
		if info, ok := s.peerMgr.GetPairedPeer(machineID); ok {
			pairedPeer = &info
		}
	}
	if err := s.lockCleanup(); err != nil {
		return installer.InstallBatchState{}, err
	}
	defer s.cleanupMu.Unlock()
	return s.installMgr.StartBatchWithOptions(apps, p.root, pairedPeer, s.store.DecryptGitHubToken(cfg), installer.BatchOptions{
		GitHubPackages: p.packages, CatalogPackages: p.catalog, ExpectedVersions: versions, Channels: channels, Authorize: authorize, Verify: verify,
		RefreshBeforeApply: s.refreshBeforeApply,
		OnFinished:         func() { _, _ = s.ScanLocalApps() },
	})
}

type checkedUpdate struct {
	before  appPlanIdentity
	version string
	channel string
}

func (s *AppService) CheckAllUpdates() (*updater.CheckAllResult, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if _, err := s.GetLastScan(); err != nil {
		return nil, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	var candidates []model.AppEntry
	metadata := make(map[string]scanner.LocalAppMeta)
	s.mu.RLock()
	for _, app := range s.lastScan.Manifest.Apps {
		if app.InstallKind != model.InstallKindUnknown && app.InstallKind != model.InstallKindMSIX && app.UserState != model.StateIgnored && !app.LocationUnavailable && !s.localMeta[app.AppID].Manual && !sourceIsUnconfirmedAI(app.Source) {
			candidates = append(candidates, app)
			metadata[app.AppID] = s.localMeta[app.AppID]
		}
	}
	s.mu.RUnlock()
	result := updater.CheckUpdates(context.Background(), candidates, s.store.DecryptGitHubToken(cfg), metadata)
	plans := make(map[string]checkedUpdate)
	for _, app := range candidates {
		update := result.Results[app.AppID]
		order, known := syncer.CompareAppVersions(app.Version, update.LatestVersion)
		if update.HasUpdate && known && order < 0 {
			plans[app.AppID] = checkedUpdate{before: appIdentity(&app), version: update.LatestVersion, channel: update.Channel}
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
	if update != p.update || !sameCleanupContext(p.updateMeta, local) || update.version == "" || update.before != appIdentity(&app) {
		return installer.InstallBatchState{}, errors.New("软件或来源已变更，请重新检查更新后确认新版")
	}
	validateTarget := func(meta scanner.LocalAppMeta) error {
		if update.channel == "winget_manifest" {
			target, err := installer.InstalledCatalogTarget(meta)
			if err != nil || target != p.catalog[appID].Target {
				return errors.New("原安装的入口、登记范围或架构已变更，请重新核对更新")
			}
		}
		return nil
	}
	if err = validateTarget(local); err != nil {
		return installer.InstallBatchState{}, err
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
			s.lastScan.Manifest.Apps[idx].UserState == model.StateIgnored || s.lastScan.Manifest.Apps[idx].LocationUnavailable ||
			!sameCleanupContext(local, s.localMeta[appID]) {
			return errors.New("软件或来源已变更，请重新检查更新")
		}
		return validateTarget(s.localMeta[appID])
	}
	verify := func(ctx context.Context, app model.AppEntry, task *installer.InstallTask) error {
		return s.verifyDeployment(ctx, app, task, local.RawExePath, p.catalog[appID])
	}
	app.BackupAsset = nil
	if err := s.lockCleanup(); err != nil {
		return installer.InstallBatchState{}, err
	}
	defer s.cleanupMu.Unlock()
	return s.installMgr.StartBatchWithOptions([]model.AppEntry{app}, s.installRoot(cfg), nil, s.store.DecryptGitHubToken(cfg), installer.BatchOptions{
		GitHubPackages: p.packages, CatalogPackages: p.catalog, TargetDirs: map[string]string{appID: targetDir}, ExpectedVersions: p.versions,
		WingetUpgrades:     map[string]bool{appID: p.channels[appID] == "winget"},
		Channels:           map[string]string{appID: p.channels[appID]},
		RefreshBeforeApply: s.refreshBeforeApply,
		Authorize:          authorize, Verify: verify, OnFinished: func() { _, _ = s.ScanLocalApps() },
	})
}

func verifiedCatalogDeployment(pkg installer.CatalogPackage, meta scanner.LocalAppMeta, app model.AppEntry, wantVersion string) bool {
	if pkg.ID == "" || pkg.ID != app.Source.WingetID || !versionMatches(meta.ExeVersion, wantVersion) ||
		!versionMatches(app.Version, wantVersion) || !versionMatches(pkg.Version, wantVersion) {
		return false
	}
	target, err := installer.InstalledCatalogTarget(meta)
	if err != nil || (pkg.Target.Entry != "" && target != pkg.Target) || (pkg.Scope != "" && target.Scope != pkg.Scope) {
		return false
	}
	return map[string]string{"amd64": "x64", "386": "x86", "arm64": "arm64"}[target.Architecture] == pkg.Architecture
}

func verifiedWindowsVersion(app model.AppEntry, meta scanner.LocalAppMeta, expected string) bool {
	if !versionMatches(app.Version, expected) {
		return false
	}
	binary := meta.ExeVersion
	if strings.EqualFold(app.Source.GitHubRepo, "git-for-windows/git") && strings.EqualFold(app.ExeName, "git.exe") {
		if version := installer.GitWindowsVersion("v" + strings.TrimPrefix(binary, "v")); version != "" {
			binary = version
		}
	}
	if strings.EqualFold(app.Source.GitHubRepo, "PowerShell/PowerShell") && strings.EqualFold(app.ExeName, "pwsh.exe") {
		binary = scanner.PowerShellVersion(binary)
	}
	return versionMatches(binary, expected)
}

func (s *AppService) verifyDeployment(ctx context.Context, want model.AppEntry, task *installer.InstallTask, originalEntry string, pkg installer.CatalogPackage) error {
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
	var verified model.AppEntry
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
		if task.Channel == "winget_manifest" && !verifiedCatalogDeployment(pkg, meta, app, task.ExpectedVersion) {
			continue
		}
		if runtime.GOOS == "windows" && entry == "" && (task.Channel == "winget" || task.Channel == "github_release") &&
			!verifiedWindowsVersion(app, meta, task.ExpectedVersion) {
			continue
		}
		version := app.Version
		if entry != "" && meta.ExeVersion != "" {
			version = meta.ExeVersion
		}
		if versionMatches(version, task.ExpectedVersion) {
			confirmed++
			verified = app
		}
	}
	if confirmed != 1 {
		return fmt.Errorf("复扫未能唯一确认版本 %s 和可用程序入口", task.ExpectedVersion)
	}
	task.VerifiedAppID, task.TargetPath = verified.AppID, s.localMeta[verified.AppID].RawExePath
	s.recordDeployment(verified, task.TargetPath, task.Channel)
	return nil
}
