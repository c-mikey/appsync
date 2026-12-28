//go:build windows || darwin

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/ai"
	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

func TestPortableBatchReusesOnlyVerifiedCurrentFiles(t *testing.T) {
	app := model.AppEntry{AppID: "portable.tool", Version: "1.2", InstallKind: model.InstallKindPortable,
		ExactSignals: []string{"product", "verified_deployment:private_vault"}}
	s := testService(t, app)
	previous := s.lastScan
	path := filepath.Join(t.TempDir(), "tool.exe")
	if err := os.WriteFile(path, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	s.localMeta[app.AppID] = scanner.LocalAppMeta{RawExePath: path, InstallKind: app.InstallKind}
	state := installer.InstallBatchState{Total: 1, Succeeded: 1, Completed: 1, Tasks: []installer.InstallTask{{
		Status: installer.StatusDone, Channel: "lan_peer", VerifiedAppID: app.AppID, ExpectedVersion: app.Version, TargetPath: path,
	}}}
	if s.reuseVerifiedPortableScan(state) {
		t.Fatal("skipped rescan despite missing receipt")
	}
	if err := s.recordDeployment(app, path, deploymentEvidence{Channel: "lan_peer"}, ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.lastScan.Manifest.Apps[0].ExactSignals, "verified_deployment:lan_peer") || s.sourceRevision[app.AppID] != 0 {
		t.Fatal("receipt was delayed or invalidated the source revision")
	}
	if !s.reuseVerifiedPortableScan(state) || !slices.Equal(s.lastScan.Manifest.Apps[0].ExactSignals, []string{"product", "verified_deployment:lan_peer"}) ||
		!slices.Equal(previous.Manifest.Apps[0].ExactSignals, []string{"product", "verified_deployment:private_vault"}) {
		t.Fatal("receipts were not published in a separate current snapshot")
	}
	state.Tasks[0].Status = installer.StatusUnverified
	if s.reuseVerifiedPortableScan(state) {
		t.Fatal("unverified batch bypassed final scan")
	}
	state.Tasks[0].Status = installer.StatusDone
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.reuseVerifiedPortableScan(state) {
		t.Fatal("a changed file bypassed final scan")
	}
}

func TestShareSummaryReadsOnlyPublishedInventory(t *testing.T) {
	s := testService(t)
	s.lastScan = nil
	if id, _, count := s.shareSummary(); id != "" || count != 0 || s.lastScan != nil {
		t.Fatal("status polling started an inventory scan")
	}
	s.lastScan = &model.ScanResult{Manifest: model.MachineManifest{MachineID: "local", MachineName: "Desk",
		Apps: []model.AppEntry{{AppID: "hidden"}, {AppID: "shared"}}}, SharedAppIDs: []string{"shared"}}
	if id, name, count := s.shareSummary(); id != "local" || name != "Desk" || count != 1 {
		t.Fatalf("incorrect discovery data: %s %s %d", id, name, count)
	}
}

func TestLegacyPeerInboxAppDoesNotReturnThroughCache(t *testing.T) {
	s := testService(t)
	const inboxID = "msix.microsoft.windowscalculator_8wekyb3d8bbwe"
	const portableID = "portable.calculator"
	manifest := model.MachineManifest{OS: "windows", MachineID: "peer-legacy", Apps: []model.AppEntry{
		{AppID: inboxID, DisplayName: "Calculator", Version: "2.0", InstallKind: model.InstallKindMSIX,
			Source: model.SourceInfo{MSIXFamily: "Microsoft.WindowsCalculator_8wekyb3d8bbwe", HomepageURL: "https://example.org/inbox"}},
		{AppID: portableID, DisplayName: "Calculator", Version: "2.0", InstallKind: model.InstallKindPortable,
			Source: model.SourceInfo{HomepageURL: "https://example.org/portable"}},
	}}
	path, err := syncer.SaveLocalManifest(s.peerCacheDir(), manifest)
	if err != nil {
		t.Fatal(err)
	}
	rawIcon, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "assets", "appicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	icon := "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawIcon)
	s.savePeerIcons(manifest.MachineID, map[string]string{inboxID: icon, portableID: icon})
	s.peerIcons = make(map[string]map[string]string)
	s.loadAllPeerIconsFromDisk()
	icons := s.GetAppIcons()
	if icons[peerIconKey(manifest.MachineID, inboxID)] != "" || icons[peerIconKey(manifest.MachineID, portableID)] != icon {
		t.Fatalf("legacy cache returned unexpected icons: %d entries", len(icons))
	}
	devices, err := s.ListSyncedMachines()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(devices, func(device syncer.MachineSummary) bool {
		return device.MachineID == manifest.MachineID && device.AppCount == 1
	}) {
		t.Fatalf("legacy app count includes inbox apps: %+v", devices)
	}
	diff, err := s.CompareWithMachine(manifest.MachineID)
	if err != nil || diff == nil || diff.MissingCount != 1 || len(diff.Items) != 1 || diff.Items[0].AppID != portableID {
		t.Fatalf("unexpected legacy comparison: %+v, %v", diff, err)
	}
	if review, err := s.PrepareInstall(t.Context(), manifest.MachineID, []string{inboxID}, ""); err == nil || review != nil {
		t.Fatal("excluded inbox app reached install review")
	}
	review, err := s.PrepareInstall(t.Context(), manifest.MachineID, []string{portableID}, "")
	if err != nil || review == nil || len(review.Items) != 1 || review.Items[0].Channel != "website" || review.Items[0].Reason != "" {
		t.Fatalf("portable app could not reach install review: %+v, %v", review, err)
	}
	// Reading the old cache does not rewrite or delete the original manifest.
	if raw, err := os.ReadFile(path); err != nil || !bytes.Contains(raw, []byte(inboxID)) {
		t.Fatalf("legacy manifest was modified: %v", err)
	}
}

func TestPeerIconIsolationReplacementAndDiskValidation(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "assets", "appicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	icon := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	const id = "same.app"
	s := testService(t)
	s.savePeerIcons("first", map[string]string{id: icon, "corrupt": "data:image/png;base64,AA=="})
	s.savePeerIcons("second", map[string]string{id: icon})
	check := func(service *AppService, expectedFirst string) {
		t.Helper()
		got := service.GetAppIcons()
		if got[id] != "" || got[peerIconKey("first", id)] != expectedFirst || got[peerIconKey("second", id)] != icon ||
			got[peerIconKey("first", "corrupt")] != "" || got[peerIconKey("third", id)] != "" {
			t.Fatal("peer icons missing, stale, invalid or incorrectly shared")
		}
	}
	check(s, icon)
	s.savePeerIcons("first", nil)
	check(s, "")
	if err := os.WriteFile(filepath.Join(s.peerIconsDir(), "third.json"), []byte(`{"same.app":"data:image/png;base64,AA=="}`), 0600); err != nil {
		t.Fatal(err)
	}
	restarted := &AppService{store: s.store, lastScan: s.lastScan, peerIcons: map[string]map[string]string{}}
	restarted.loadAllPeerIconsFromDisk()
	check(restarted, "")
}

func TestSharedIconsBeyondSmallInventory(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "assets", "appicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	icon := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	compact := scanner.CompactIconsForTransfer(map[string]string{"app": icon}, 48, 0)["app"]
	if !scanner.IsUsableAppIcon(compact) {
		t.Fatal("cannot compact an app icon")
	}
	icons := map[string]string{"000-bad": "invalid"}
	for i := range 300 {
		icons[fmt.Sprintf("app-%03d", i)] = compact
	}
	if got := scanner.CompactIconsForTransfer(icons, 48, 0); len(got) != 300 {
		t.Fatalf("expected every valid icon within the transfer budget, got %d", len(got))
	}
	if got := scanner.CompactIconsForTransfer(icons, 48, 2); len(got) != 2 || got["app-000"] == "" || got["app-001"] == "" {
		t.Fatal("bounded icon transfer must be deterministic")
	}
}

func TestSharedPreviewMatchesOutgoingInventory(t *testing.T) {
	scan := model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{
		{AppID: "visible", ActuallyUsed: true, ExeName: "Visible.exe"},
		{AppID: "unavailable", ActuallyUsed: true, LocationUnavailable: true},
		{AppID: "ignored", ActuallyUsed: true, UserState: model.StateIgnored},
		{AppID: "registration", ActuallyUsed: true, DiscoverySource: "registry"},
		{AppID: "no-entry"},
	}}}
	recomputeSummary(&scan)
	if !slices.Equal(scan.SharedAppIDs, []string{"visible"}) || len(scan.Manifest.Apps) != 5 {
		t.Fatalf("unexpected sharing preview: %+v", scan)
	}
	previous := scan.SharedAppIDs
	scan.Manifest.Apps[0].UserState = model.StateIgnored
	scan.Manifest.Apps[4].ActuallyUsed = true
	recomputeSummary(&scan)
	if !slices.Equal(scan.SharedAppIDs, []string{"no-entry"}) || previous[0] != "visible" {
		t.Fatalf("stale preview or mutated prior result: %v %v", scan.SharedAppIDs, previous)
	}
}

func TestMissingListExcludesEveryInstalledVersion(t *testing.T) {
	remote := model.AppEntry{AppID: "remote.obsidian", DisplayName: "Obsidian", ExeName: "Obsidian.exe", Version: "1.14.5", Source: model.SourceInfo{GitHubRepo: "obsidianmd/obsidian-releases"}}
	absent := model.AppEntry{AppID: "app.other", DisplayName: "Different Product", Source: model.SourceInfo{HomepageURL: "https://example.org/"}}
	peer := model.MachineManifest{MachineID: "peer", Apps: []model.AppEntry{remote, absent}}
	for _, ver := range []string{"1.13.7", "1.14.5", "1.16.2", "", "unknown"} {
		local := model.AppEntry{AppID: "app.obsidian", DisplayName: "Obsidian", ExeName: "Obsidian.exe", Version: ver, ActuallyUsed: false}
		for _, locked := range []bool{false, true} {
			local.CustomLocked = locked
			s := testService(t, local, model.AppEntry{AppID: "only.local", ActuallyUsed: true})
			d := s.planComparisonLocked(peer)
			if len(d.Items) != 1 || d.MissingCount != 1 || d.OutdatedCount != 0 || d.Items[0].AppID != absent.AppID || d.Items[0].InstallChannel != "website" {
				t.Fatalf("version %q locked %v: %+v", ver, locked, d)
			}
		}
	}
	s := testService(t, remote, remote)
	d := s.planComparisonLocked(peer)
	if d.AmbiguousCount != 1 || len(d.Items) != 1 || d.Items[0].AppID != absent.AppID {
		t.Fatal(d)
	}
}

func TestIncompleteInventoryAndMissingVersion(t *testing.T) {
	s := testService(t)
	s.lastScan.Summary.StoreScanError = "unavailable"
	remote := model.MachineManifest{MachineID: "peer", Apps: []model.AppEntry{
		{AppID: "store.app", DisplayName: "Store app", InstallKind: model.InstallKindMSIX},
		{AppID: "github.app", DisplayName: "Sample", Source: model.SourceInfo{GitHubRepo: "example/product"}},
	}}
	diff := s.planComparisonLocked(remote)
	if diff.MissingCount != 1 || diff.AmbiguousCount != 1 || len(diff.Items) != 1 || diff.Items[0].InstallChannel != "website" || diff.Items[0].RemoteApp.Source.DownloadPageURL != "https://github.com/example/product/releases" {
		t.Fatal(diff)
	}
	if remote.Apps[1].Source.DownloadPageURL != "" {
		t.Fatal("comparison changed saved snapshot")
	}
}

func TestCrossDeviceReviewRejectsExistingSoftware(t *testing.T) {
	a := model.AppEntry{AppID: "app.already", DisplayName: "Already here", Source: model.SourceInfo{HomepageURL: "https://example.org/"}}
	s := testService(t, a)
	for _, status := range []model.DiffStatus{model.DiffOutdatedLocal, model.DiffSynced, model.DiffMissingOnLocal} {
		stale := model.DiffItem{AppID: a.AppID, Status: status, LocalApp: &a, RemoteApp: &a, InstallChannel: "website"}
		s.confirmedDiffs = map[string]model.DiffResult{"peer": {Items: []model.DiffItem{stale}}}
		if _, err := s.PrepareInstall(t.Context(), "peer", []string{a.AppID}, ""); err == nil {
			t.Fatalf("accepted %s", status)
		}
	}
}

func TestCleanupSurvivesRescanWithoutAuthorizingNewUninstaller(t *testing.T) {
	s := testService(t)
	path := filepath.Join(t.TempDir(), "Old.app")
	m := scanner.LocalAppMeta{AppID: "old", InstallKind: model.InstallKindInstaller, RawInstallDir: path,
		RawExePath: filepath.Join(path, "Contents", "MacOS", "old.exe")}
	s.cleanup = cleanupSession{id: m.AppID, meta: m, expires: time.Now().Add(time.Minute)}
	if got, err := s.cleanupMeta("old"); err != nil || !sameCleanupContext(got, m) {
		t.Fatal(got, err)
	}
	if _, err := s.getMeta("old"); err == nil {
		t.Fatal("uninstalled app was actionable")
	}
	s.localMeta["old"] = scanner.LocalAppMeta{AppID: "old", RawExePath: "other.exe"}
	if _, err := s.cleanupMeta("old"); err == nil {
		t.Fatal("accepted replacement")
	}
	delete(s.localMeta, "old")
	s.localMeta["replacement"] = scanner.LocalAppMeta{DisplayName: "Existing app"}
	s.cleanup.meta.DisplayName = "Existing app"
	if _, err := s.cleanupMeta("old"); err == nil {
		t.Fatal("accepted a replacement with a new inventory ID")
	}
	delete(s.localMeta, "replacement")
	if err := os.MkdirAll(filepath.Dir(m.RawExePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.RawExePath, []byte("new entry"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.cleanupMeta("old"); err == nil {
		t.Fatal("accepted the original application path after reinstall")
	}
	s.cleanup.expires = time.Now()
	if _, err := s.cleanupMeta("old"); err == nil {
		t.Fatal("session did not expire")
	}
}

func TestCleanupDistinguishesActiveWorkFromFinishingABatch(t *testing.T) {
	s := testService(t)
	s.installMgr = installer.NewManager(t.TempDir())
	preflight, finishing := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	_, err := s.installMgr.StartBatchWithOptions([]model.AppEntry{{AppID: "fixture"}}, "", nil, "", installer.BatchOptions{
		BeforeBatch: func(ctx context.Context) error {
			close(preflight)
			<-ctx.Done()
			return ctx.Err()
		},
		OnFinished: func() { close(finishing); <-release },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.installMgr.Cancel()
	assertBlocked := func(reason string) {
		t.Helper()
		if err := s.lockCleanup(); err == nil {
			s.cleanupMu.Unlock()
			t.Fatal("cleanup overlapped an active batch")
		} else if !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q, got %v", reason, err)
		}
	}
	awaitSignal(t, preflight)
	assertBlocked("正在安装软件")
	s.installMgr.Cancel()
	awaitSignal(t, finishing)
	assertBlocked("正在结束安装任务")
}

func TestCleanupRequiresAnActiveSessionAndPreview(t *testing.T) {
	s := testService(t)
	path := filepath.Join(t.TempDir(), "Example.app")
	meta := scanner.LocalAppMeta{AppID: "example", InstallKind: model.InstallKindInstaller, RawInstallDir: path,
		RawExePath: filepath.Join(path, "Contents", "MacOS", "Example.exe")}
	s.localMeta[meta.AppID] = meta
	selected := []uninstaller.LeftoverItem{{ID: "forged", Path: path, Kind: uninstaller.LeftoverDir}}
	if _, err := s.ScanAppLeftovers(meta.AppID, ""); err == nil {
		t.Fatal("offered cleanup without uninstall authorization")
	}
	if _, err := s.CleanAppLeftovers(meta.AppID, selected); err == nil {
		t.Fatal("accepted a direct cleanup call")
	}
	s.cleanup = cleanupSession{id: meta.AppID, meta: meta, expires: time.Now().Add(time.Minute)}
	if _, err := s.CleanAppLeftovers(meta.AppID, selected); err == nil {
		t.Fatal("accepted a selection before any cleanup preview")
	}
	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()
	if _, err := s.CleanAppLeftovers(meta.AppID, selected); err == nil || !strings.Contains(err.Error(), "正在执行") {
		t.Fatalf("concurrent cleanup was not blocked: %v", err)
	}
}

func TestCleanupExcludesSharedDirectoriesAndOtherRegistrations(t *testing.T) {
	s := testService(t)
	root := t.TempDir()
	dir := filepath.Join(root, "Vendor")
	own := filepath.Join(root, "VendorPro")
	s.localMeta["other"] = scanner.LocalAppMeta{RawInstallDir: filepath.Join(dir, "tool"), RawExePath: filepath.Join(dir, "tool", "other.exe"), RegKeyPath: `HKCU\Software\Vendor\Other`}
	res := uninstaller.LeftoverScanResult{Items: []uninstaller.LeftoverItem{
		{Kind: uninstaller.LeftoverDir, Path: dir, SizeBytes: 400},
		{Kind: uninstaller.LeftoverDir, Path: own, SizeBytes: 12},
		{Kind: uninstaller.LeftoverDir, Path: s.store.DataDir()},
		{Kind: uninstaller.LeftoverDir, Path: filepath.Join(dir, "tool", "settings")},
		{Kind: uninstaller.LeftoverRegKey, Path: `HKCU\Software\Vendor`},
		{Kind: uninstaller.LeftoverRegKey, Path: `HKCU\Software\Vendor\Other\Settings`},
	}}
	s.excludeSharedLeftovers("own", &res)
	if res.TotalItems != 1 || len(res.Items) != 1 || res.Items[0].Path != own || res.TotalSizeBytes != 12 {
		t.Fatal(res)
	}
}

func TestDeploymentRecordsOnlyTheChannelUsedAndStaysLocal(t *testing.T) {
	request := model.SourceInfo{GitHubRepo: "prior/actual", WingetID: "Prior.Product",
		DownloadPageURL: "https://example.test/download?key=private", ShareCode: "secret"}
	digest := strings.Repeat("ab", 32)
	for channel, id := range map[string]string{
		"github_release": "prior/actual", "winget_manifest": "Prior.Product", "winget": "Prior.Product",
		"private_vault": "", "lan_peer": "",
	} {
		t.Run(channel, func(t *testing.T) {
			task := &installer.InstallTask{Channel: channel, SHA256: digest}
			evidence := reviewedDeployment("update", request, task)
			if evidence.PackageID != id || evidence.PackageSHA256 != digest || evidence.Channel != channel {
				t.Fatalf("unexpected receipt: %+v", evidence)
			}
			app := model.AppEntry{AppID: "tool", DisplayName: "Example", ActuallyUsed: true, Version: "2",
				Source: model.SourceInfo{Kind: "github_release", GitHubRepo: "current/candidate", ResolvedBy: "app_updater_meta"}}
			setDeploymentSignal(&app, evidence)
			if app.Source.GitHubRepo != "current/candidate" || !slices.Contains(app.ExactSignals, "deployment_operation:update") ||
				slices.Contains(app.ExactSignals, "install_channel:winget") {
				t.Fatalf("receipt changed current source or historical evidence: %+v", app)
			}
			shared := usedManifest(model.MachineManifest{Apps: []model.AppEntry{app}})
			if len(shared.Apps) != 1 {
				t.Fatal("deployment prevented sharing")
			}
			for _, payload := range []any{shared, ai.ToIdentifyRequest(app)} {
				raw, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				for _, private := range []string{"deployment", "prior/actual", "Prior.Product", digest, "secret", "key=private"} {
					if bytes.Contains(raw, []byte(private)) {
						t.Fatalf("local evidence disclosed: %s", private)
					}
				}
			}
		})
	}
	invalid := reviewedDeployment("install", model.SourceInfo{GitHubRepo: "https://example.test/key?private"},
		&installer.InstallTask{Channel: "github_release", SHA256: strings.Repeat("x", 64)})
	if invalid.PackageID != "" || invalid.PackageSHA256 != "" {
		t.Fatal("invalid values retained")
	}
}

func TestLegacyReceiptDoesNotInventAnOperation(t *testing.T) {
	var receipt deploymentReceipt
	if err := json.Unmarshal([]byte(`{"channel":"lan_peer","sha256":"old"}`), &receipt); err != nil {
		t.Fatal(err)
	}
	app := model.AppEntry{ExactSignals: []string{"deployment_package:old/id", "deployment_operation:update"}}
	setDeploymentSignal(&app, receipt.deploymentEvidence)
	if !slices.Equal(app.ExactSignals, []string{"verified_deployment:lan_peer"}) {
		t.Fatalf("legacy receipt inferred historical details: %v", app.ExactSignals)
	}
}

func TestReceiptBoundToVerifiedEntry(t *testing.T) {
	s := testService(t)
	path := filepath.Join(t.TempDir(), "entry.exe")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	a := model.AppEntry{AppID: "app.example", Version: "1.2"}
	s.localMeta[a.AppID] = scanner.LocalAppMeta{RawExePath: path}
	evidence := deploymentEvidence{Channel: "github_release", Operation: "update", PackageID: "vendor/example"}
	if err := s.recordDeployment(a, path, evidence, strings.Repeat("0", 64)); err == nil {
		t.Fatal("accepted a replacement between staging and deployment")
	}
	if rows, err := s.readDeployments(); err != nil || len(rows) != 0 {
		t.Fatal("unexpected receipt", rows, err)
	}
	if err := s.recordDeployment(a, path, evidence, ""); err != nil {
		t.Fatal(err)
	}
	apps := []model.AppEntry{a}
	s.applyDeployments(apps, s.localMeta)
	if !slices.Equal(apps[0].ExactSignals, []string{"verified_deployment:github_release", "deployment_operation:update", "deployment_package:vendor/example"}) {
		t.Fatal("lost installation record")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	apps[0] = a
	s.applyDeployments(apps, s.localMeta)
	if len(apps[0].ExactSignals) > 0 {
		t.Fatal("same size and timestamp did not identify the replacement")
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	apps[0] = a
	s.applyDeployments(apps, s.localMeta)
	if len(apps[0].ExactSignals) > 0 {
		t.Fatal("receipt carried over to replacement")
	}
}

func TestOldCatalogGuessCannotAuthorizeUpgrade(t *testing.T) {
	app := model.AppEntry{Source: model.SourceInfo{Kind: "winget", WingetID: "Vendor.Product", ResolvedBy: "builtin_catalog"}}
	for _, signal := range []string{"winget_catalog_match", "install_channel:winget", "builtin_catalog"} {
		a := app
		a.ExactSignals = []string{signal}
		discardStaleCatalogSource(&a)
		if (a.Source.WingetID == "") != (signal == "builtin_catalog") {
			t.Fatal(signal, a.Source)
		}
	}
	current := model.AppEntry{Source: model.SourceInfo{GitHubRepo: "vendor/actual", ResolvedBy: "app_updater_meta"}}
	applyOverride(&current, AppOverride{Source: &app.Source})
	if current.Source.GitHubRepo != "vendor/actual" || current.Source.WingetID != "" {
		t.Fatal("old override replaced fresh source")
	}
	app.Source.ResolvedBy = "manual_user"
	app.ExactSignals = []string{"builtin_catalog"}
	discardStaleCatalogSource(&app)
	if app.Source.WingetID == "" {
		t.Fatal("user choice lost")
	}
}

func TestDeploymentRequiresProductEvidence(t *testing.T) {
	want := model.AppEntry{AppID: "portable.a", DisplayName: "Editor", ExeName: "Editor.exe", PEProductName: "My Editor", Version: "2.0.0", Publisher: "Company", SignerSubject: "Publisher LLC", InstallKind: model.InstallKindPortable}
	got := want
	got.AppID, got.DisplayName = "portable.b", "My Editor"
	if !matchesDeployedProduct(want, got, true) {
		t.Fatal("product moved to a new folder")
	}
	for name, change := range map[string]func(*model.AppEntry){
		"product":        func(a *model.AppEntry) { a.PEProductName = "Other Suite" },
		"entry":          func(a *model.AppEntry) { a.ExeName = "Helper.exe" },
		"publisher":      func(a *model.AppEntry) { a.Publisher = "Someone Else" },
		"signer":         func(a *model.AppEntry) { a.SignerSubject = "Someone Else" },
		"missing signer": func(a *model.AppEntry) { a.SignerSubject = "" },
	} {
		t.Run(name, func(t *testing.T) {
			other := want
			change(&other)
			if matchesDeployedProduct(want, other, true) {
				t.Fatal("same ID and version accepted a different product")
			}
		})
	}
	plain := model.AppEntry{AppID: "portable.unknown", DisplayName: "Editor", ExeName: "Editor.exe", Version: "2.0.0"}
	if matchesDeployedProduct(plain, plain, true) {
		t.Fatal("weak ID and identical filename proved product identity")
	}
}

func TestFindDeployedEntryRejectsConflictingObservations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Editor.exe")
	if err := os.WriteFile(path, []byte("application"), 0600); err != nil {
		t.Fatal(err)
	}
	app := model.AppEntry{AppID: "Editor.Id", DisplayName: "Editor", ExeName: "Editor.exe", Publisher: "Example", PEProductName: "Editor", Version: "3.0", InstallKind: model.InstallKindPortable}
	task := installer.InstallTask{TargetPath: path, Channel: "lan_peer", ExpectedVersion: "3.0.0"}
	metadata := map[string]scanner.LocalAppMeta{app.AppID: {RawExePath: path, ExeVersion: "3.0.0.0"}}
	lookup := func(rows ...model.AppEntry) error {
		_, _, err := findDeployedEntry(t.Context(), rows, metadata, app, &task, "", installer.CatalogPackage{})
		return err
	}
	if err := lookup(app); err != nil {
		t.Fatal(err)
	}
	if err := lookup(app, app); err == nil {
		t.Fatal("multiple entries accepted")
	}
	wrong := app
	wrong.Version = "2.9"
	if err := lookup(wrong); err == nil {
		t.Fatal("scanned version mismatch")
	}
	metadata[app.AppID] = scanner.LocalAppMeta{RawExePath: path, ExeVersion: "2.9"}
	if err := lookup(app); err == nil {
		t.Fatal("entry version mismatch")
	}
	metadata[app.AppID] = scanner.LocalAppMeta{RawExePath: path, ExeVersion: "3.0", Manual: true}
	if err := lookup(app); err == nil {
		t.Fatal("manual record substituted for live scan")
	}
}
