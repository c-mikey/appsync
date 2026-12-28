package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
	"github.com/appsync-project/appsync/internal/updater"
	"github.com/appsync-project/appsync/internal/vault"
)

func (s *AppService) GetInstallBatchState() installer.InstallBatchState {
	state, requests := s.installMgr.SnapshotForReview()
	if len(requests) == 0 || len(state.Tasks) != len(requests) {
		return state
	}
	s.mu.RLock()
	scan, metadata := s.lastScan, s.localMeta
	s.mu.RUnlock()
	if scan != nil {
		for i := range state.Tasks {
			observeInstallResult(&state.Tasks[i], requests[i], scan, metadata)
		}
	}
	return state
}

// A manual installation may have a different version than the paired
// computer. Require a unique product and a usable local entry. Never change
// a terminal outcome, award a receipt, or use disappearance from a diff.
func observeInstallResult(task *installer.InstallTask, want model.AppEntry, scan *model.ScanResult, metadata map[string]scanner.LocalAppMeta) {
	if task.AppID != want.AppID || (task.Status != installer.StatusOpenedBrowser &&
		task.Status != installer.StatusOpenedStore && task.Status != installer.StatusUnverified) {
		return
	}
	var match *model.AppEntry
	for i := range scan.Manifest.Apps {
		app := &scan.Manifest.Apps[i]
		if !syncer.SameStrongIdentity(want, *app) {
			continue
		}
		meta, ok := metadata[app.AppID]
		if !ok || meta.Manual || app.AppID == "" {
			continue
		}
		if task.Status == installer.StatusOpenedStore {
			family := scanner.WindowsPackageFamily(want)
			if scan.Summary.StoreScanError != "" || family == "" || scanner.WindowsPackageFamily(*app) != family ||
				app.InstallKind != model.InstallKindMSIX || !strings.EqualFold(meta.MSIXFamily, family) ||
				!slices.Contains(app.ExactSignals, "package_signature:store") {
				continue
			}
		} else if !entryAvailable(meta.RawExePath) {
			continue
		}
		if task.Status == installer.StatusUnverified && (!versionMatches(app.Version, task.ExpectedVersion) ||
			(task.TargetPath != "" && localPathKey(task.TargetPath) != localPathKey(meta.RawExePath) &&
				(runtime.GOOS != "darwin" || localPathKey(task.TargetPath) != localPathKey(meta.RawInstallDir)))) {
			continue
		}
		if match != nil {
			return
		}
		match = app
	}
	if match != nil {
		task.DetectedAppID, task.DetectedVersion = match.AppID, match.Version
	}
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
	return vault.SharedReference(app.BackupAsset) != nil && versionMatches(app.BackupAsset.Version, app.Version)
}

func (s *AppService) refreshBeforeApply(ctx context.Context) error {
	_, err := s.scanLocalApps(ctx)
	return err
}

func (s *AppService) finishInstallBatch() error {
	if s.reuseVerifiedPortableScan(s.installMgr.GetState()) {
		return nil
	}
	_, err := s.ScanLocalApps()
	return err
}

// Each successful deployment has already completed a full post-install scan.
// For managed portable installs the only new information is the receipt written
// after verification. Recheck those files and publish the receipts together.
func (s *AppService) reuseVerifiedPortableScan(state installer.InstallBatchState) bool {
	if state.Total == 0 || state.Succeeded != state.Total || len(state.Tasks) != state.Total {
		return false
	}
	s.mu.RLock()
	current, metadata := s.lastScan, s.localMeta
	s.mu.RUnlock()
	if current == nil {
		return false
	}
	rows, err := s.readDeployments()
	if err != nil || len(rows) == 0 {
		return false
	}
	next := *current
	next.Manifest.Apps = slices.Clone(current.Manifest.Apps)
	for _, task := range state.Tasks {
		id := task.VerifiedAppID
		meta := metadata[id]
		if task.Status != installer.StatusDone || id == "" || meta.InstallKind != model.InstallKindPortable ||
			task.TargetPath == "" || task.TargetPath != meta.RawExePath {
			return false
		}
		idx := slices.IndexFunc(next.Manifest.Apps, func(app model.AppEntry) bool { return app.AppID == id })
		if idx < 0 || !versionMatches(next.Manifest.Apps[idx].Version, task.ExpectedVersion) {
			return false
		}
		app := &next.Manifest.Apps[idx]
		evidence := verifiedDeployment(rows, *app, task.TargetPath)
		if task.Channel == "" || evidence.Channel != task.Channel {
			return false
		}
		setDeploymentSignal(app, evidence)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastScan != current {
		return false
	}
	s.lastScan = &next
	return true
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
	// Use the reviewed snapshot to reject stale requests immediately. The
	// worker performs a fresh cancellable scan before even the first download.
	selection := make(map[string]model.DiffItem)
	versions := make(map[string]string)
	channels := make(map[string]string)
	apps := make([]model.AppEntry, 0, len(appIDs))
	var planErr error

	s.mu.Lock()
	if s.lastScan == nil {
		s.mu.Unlock()
		return installer.InstallBatchState{}, errors.New("请先扫描本机")
	}
	latestDiff := s.planComparisonLocked(*remote)
	current := actionableItems(latestDiff)
	previous := p.items
	for _, id := range appIDs {
		if _, included := selection[id]; included {
			continue
		}
		item := current[id]
		switch {
		case item.InstallChannel == "private_vault" && p.vaultRepo != cfg.SyncRepoURL:
			planErr = errors.New("私有备份仓库已更改，请重新核对安装")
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
		if item.InstallChannel == "private_vault" {
			entry.BackupAsset = vault.ResolveReference(entry.BackupAsset, cfg.SyncRepoURL)
			if entry.BackupAsset == nil || !versionMatches(entry.BackupAsset.Version, entry.Version) {
				planErr = errors.New("私有备份已变更，请重新核对")
				break
			}
		} else {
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

	authorize := func(ctx context.Context, app model.AppEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := s.store.Load()
		if err != nil {
			return err
		}
		if !slices.Contains(s.portableRoots(current.PortableDirs), p.root) {
			return errors.New("安装目录已变更")
		}
		if selection[app.AppID].InstallChannel == "private_vault" && (p.vaultRepo != current.SyncRepoURL || current.EncryptedGitHubToken != cfg.EncryptedGitHubToken) {
			return errors.New("私有备份仓库或授权已变更")
		}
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
		return s.verifyDeployment(ctx, app, task, "install", "", p.catalog[app.AppID])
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
		GitHubPackages: p.packages, CatalogPackages: p.catalog, PeerEntryDigests: p.peerDigests,
		ExpectedVersions: versions, Channels: channels, Authorize: authorize, Verify: verify,
		BeforeBatch: s.refreshBeforeApply, RefreshBeforeApply: s.refreshBeforeApply,
		Reconcile: s.finishInstallBatch,
	})
}

type checkedUpdate struct {
	before  appPlanIdentity
	version string
	channel string
}

func (s *AppService) CheckAllUpdates(request context.Context) (*updater.CheckAllResult, error) {
	if err := request.Err(); err != nil {
		return nil, err
	}
	s.updateMu.Lock()
	if s.updateCancel != nil {
		s.updateCancel()
	}
	ctx, cancel := context.WithCancel(request)
	s.updateCancel = cancel
	s.updateGeneration++
	generation := s.updateGeneration
	s.updateMu.Unlock()
	defer func() {
		cancel()
		s.updateMu.Lock()
		if s.updateGeneration == generation {
			s.updateCancel = nil
		}
		s.updateMu.Unlock()
	}()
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
	result := updater.CheckUpdates(ctx, candidates, s.store.DecryptGitHubToken(cfg), metadata)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if generation != s.updateGeneration || ctx.Err() != nil {
		return nil, context.Canceled
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, app := range candidates {
		idx := s.appIndexLocked(app.AppID)
		if idx >= 0 && appIdentity(&app) == appIdentity(&s.lastScan.Manifest.Apps[idx]) {
			continue
		}
		if item, ok := result.Results[app.AppID]; ok {
			if item.HasUpdate {
				result.UpdatesFound--
			}
			if item.SkippedLocked {
				result.SkippedLocked--
			} else {
				result.CheckedCount--
			}
			delete(result.Results, app.AppID)
		}
		delete(plans, app.AppID)
	}
	s.checkedUpdates = plans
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
	// Use the reviewed snapshot to reject stale requests immediately. The
	// worker performs a fresh cancellable scan before even the first download.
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
	authorize := func(ctx context.Context, _ model.AppEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := s.store.Load()
		if err != nil {
			return err
		}
		if targetDir != "" {
			if target, err := peer.PortableShareDir(local, s.portableRoots(current.PortableDirs)); err != nil || target != targetDir {
				return errors.New("便携软件的目标位置已变更")
			}
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		idx := s.appIndexLocked(appID)
		if idx < 0 || s.checkedUpdates[appID] != update || update.before != appIdentity(&s.lastScan.Manifest.Apps[idx]) ||
			s.lastScan.Manifest.Apps[idx].UserState == model.StateIgnored || s.lastScan.Manifest.Apps[idx].LocationUnavailable ||
			!sameCleanupContext(local, s.localMeta[appID]) {
			return errors.New("软件或来源已变更，请重新检查更新")
		}
		return validateTarget(s.localMeta[appID])
	}
	verify := func(ctx context.Context, app model.AppEntry, task *installer.InstallTask) error {
		return s.verifyDeployment(ctx, app, task, "update", local.RawExePath, p.catalog[appID])
	}
	app.BackupAsset = nil
	if err := s.lockCleanup(); err != nil {
		return installer.InstallBatchState{}, err
	}
	defer s.cleanupMu.Unlock()
	return s.installMgr.StartBatchWithOptions([]model.AppEntry{app}, s.installRoot(cfg), nil, s.store.DecryptGitHubToken(cfg), installer.BatchOptions{
		GitHubPackages: p.packages, CatalogPackages: p.catalog, TargetDirs: map[string]string{appID: targetDir}, ExpectedVersions: p.versions,
		WingetUpgrades: map[string]bool{appID: p.channels[appID] == "winget"},
		Channels:       map[string]string{appID: p.channels[appID]},
		BeforeBatch:    s.refreshBeforeApply, RefreshBeforeApply: s.refreshBeforeApply,
		Authorize: authorize, Verify: verify, Reconcile: s.finishInstallBatch,
	})
}

// Tailscale's signed Windows builds can include a numeric revision before
// the two build IDs. Never strip arbitrary pre-release labels or apply this
// rule outside a matching Tailscale product and Burn registration.
var tailscaleBuildVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+)(?:-[1-9][0-9]*)?-t[0-9a-f]{9}-g[0-9a-f]{9}$`)

func verifyCatalogDeployment(ctx context.Context, pkg installer.CatalogPackage, meta scanner.LocalAppMeta, app model.AppEntry, wantVersion string) error {
	if pkg.ID == "" || pkg.ID != app.Source.WingetID || !versionMatches(pkg.Version, wantVersion) {
		return errors.New("本机软件与已确认的厂商安装包不匹配")
	}
	if !versionMatches(app.Version, wantVersion) {
		return fmt.Errorf("系统登记的版本与目标版本 %s 不符，请刷新本机软件后再核对", wantVersion)
	}
	target, err := installer.InstalledCatalogTarget(meta)
	if err != nil || !pkg.MatchesInstallation(target) {
		return errors.New("已找到程序入口，但安装登记、安装范围或架构未通过核对")
	}
	binary := meta.ExeVersion
	switch pkg.ID {
	case "Tailscale.Tailscale", "Google.Antigravity", "Python.Python.3.15", "Tencent.WorkBuddy", "Tencent.ima-copilot", "ByteDance.JianyingPro":
		if product, ok := scanner.WindowsCatalogProduct(app); !ok || product.ID != pkg.ID {
			return errors.New("主程序的产品信息或发布者未通过核对")
		}
		if pkg.ID == "Tencent.ima-copilot" || pkg.ID == "ByteDance.JianyingPro" {
			if !pkg.VerifyLauncherVersion(ctx, target, binary) {
				return errors.New("启动器与主程序的版本或签名未通过核对")
			}
			return nil
		}
		if pkg.ID == "Tailscale.Tailscale" {
			if m := tailscaleBuildVersion.FindStringSubmatch(binary); m != nil {
				binary = m[1]
			}
		}
	}
	if binary == "" {
		return fmt.Errorf("系统已登记版本 %s，但未读到主程序版本", wantVersion)
	}
	if !versionMatches(binary, wantVersion) {
		return fmt.Errorf("系统已登记版本 %s，主程序版本 %s 未通过核对", wantVersion, meta.ExeVersion)
	}
	return nil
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

// Installing to an expected path is not proof of product identity. A portable
// deployment can legitimately receive a new ID when its directory changes.
func matchesDeployedProduct(want, got model.AppEntry, portableEntry bool) bool {
	if !portableEntry {
		return syncer.SameStrongIdentity(got, want)
	}
	expected, current := savedIdentity(want), savedIdentity(got)
	if expected.Entry == "" || expected.Entry != current.Entry ||
		expected.Product != "" && current.Product != expected.Product ||
		expected.Publisher != "" && current.Publisher != expected.Publisher ||
		expected.Signer != "" && current.Signer != expected.Signer ||
		expected.Family != current.Family {
		return false
	}
	if syncer.SameStrongIdentity(got, want) {
		return true
	}
	// A product without an assigned package ID must still have independent
	// evidence. Matching only on a filename and version is insufficient.
	return expected.matches(got) && (expected.Product != "" || expected.Publisher != "" || expected.Signer != "")
}

func findDeployedEntry(ctx context.Context, apps []model.AppEntry, metadata map[string]scanner.LocalAppMeta, want model.AppEntry,
	task *installer.InstallTask, originalEntry string, pkg installer.CatalogPackage) (model.AppEntry, string, error) {
	entry, original := localPathKey(task.TargetPath), localPathKey(originalEntry)
	confirmed := 0
	candidates := 0
	var catalogErr error
	var verified model.AppEntry
	var verifiedPath string
	for _, app := range apps {
		if err := ctx.Err(); err != nil {
			return model.AppEntry{}, "", err
		}
		meta := metadata[app.AppID]
		if app.LocationUnavailable || meta.Manual || !matchesDeployedProduct(want, app, runtime.GOOS == "windows" && entry != "") {
			continue
		}
		path := localPathKey(meta.RawExePath)
		if entry != "" && path != entry && (runtime.GOOS != "darwin" || localPathKey(meta.RawInstallDir) != entry) {
			continue
		}
		if original != "" && original != path || !entryAvailable(meta.RawExePath) {
			continue
		}
		candidates++
		if task.Channel == "winget_manifest" {
			if err := verifyCatalogDeployment(ctx, pkg, meta, app, task.ExpectedVersion); err != nil {
				catalogErr = err
				continue
			}
		}
		if runtime.GOOS == "windows" && entry == "" && (task.Channel == "winget" || task.Channel == "github_release") &&
			!verifiedWindowsVersion(app, meta, task.ExpectedVersion) {
			continue
		}
		if !versionMatches(app.Version, task.ExpectedVersion) || entry != "" && meta.ExeVersion != "" && !versionMatches(meta.ExeVersion, task.ExpectedVersion) {
			continue
		}
		confirmed++
		verified, verifiedPath = app, meta.RawExePath
	}
	if confirmed == 0 && candidates == 1 && catalogErr != nil {
		return model.AppEntry{}, "", catalogErr
	}
	if confirmed != 1 {
		return model.AppEntry{}, "", fmt.Errorf("复扫未能唯一确认软件身份、版本 %s 和可用程序入口", task.ExpectedVersion)
	}
	return verified, verifiedPath, nil
}

func (s *AppService) verifyDeployment(ctx context.Context, want model.AppEntry, task *installer.InstallTask, operation, originalEntry string, pkg installer.CatalogPackage) error {
	if task.ExpectedVersion == "" {
		return errors.New("没有可核对的目标版本")
	}
	if runtime.GOOS == "windows" && task.TargetPath != "" && task.EntrySHA256 == "" {
		return errors.New("缺少暂存程序的校验信息，请重新核对安装包")
	}
	if err := s.scanMu.lockContext(ctx); err != nil {
		return err
	}
	defer s.scanMu.Unlock()
	if _, err := s.scanLocalAppsLocked(ctx); err != nil {
		return err
	}
	// Snapshots are immutable after publication. No disk access while holding
	// the UI/peer lock, including path resolution, hashing and receipt writes.
	s.mu.RLock()
	current, metadata := s.lastScan, s.localMeta
	s.mu.RUnlock()
	verified, path, err := findDeployedEntry(ctx, current.Manifest.Apps, metadata, want, task, originalEntry, pkg)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	evidence := reviewedDeployment(operation, want.Source, task)
	if err := s.recordDeployment(verified, path, evidence, task.EntrySHA256); err != nil {
		return err
	}
	task.VerifiedAppID, task.TargetPath = verified.AppID, path
	return nil
}
