//go:build windows || darwin

package service

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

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
		if _, err := s.PrepareInstall("peer", []string{a.AppID}, ""); err == nil {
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

func TestReceiptBoundToVerifiedEntry(t *testing.T) {
	s := testService(t)
	path := filepath.Join(t.TempDir(), "entry.exe")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	a := model.AppEntry{AppID: "app.example", Version: "1.2"}
	s.localMeta[a.AppID] = scanner.LocalAppMeta{RawExePath: path}
	s.recordDeployment(a, path, "github_release")
	apps := []model.AppEntry{a}
	s.applyDeployments(apps, s.localMeta)
	if !slices.Contains(apps[0].ExactSignals, "verified_deployment:github_release") {
		t.Fatal("lost installation record")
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
