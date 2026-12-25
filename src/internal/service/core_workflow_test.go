//go:build windows || darwin

package service

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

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
	m := scanner.LocalAppMeta{AppID: "old", InstallKind: model.InstallKindInstaller, RawExePath: filepath.Join(t.TempDir(), "old.exe")}
	s.cleanup = cleanupSession{id: m.AppID, meta: m, expires: time.Now().Add(time.Minute)}
	if got, err := s.cleanupMeta("old"); err != nil || got != m {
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
	s.cleanup.expires = time.Now()
	if _, err := s.cleanupMeta("old"); err == nil {
		t.Fatal("session did not expire")
	}
}

func TestCleanupExcludesSharedDirectoriesAndOtherRegistrations(t *testing.T) {
	s := testService(t)
	root := t.TempDir()
	dir := filepath.Join(root, "Vendor")
	own := filepath.Join(root, "VendorPro")
	s.localMeta["other"] = scanner.LocalAppMeta{RawExePath: filepath.Join(dir, "tool", "other.exe"), RegKeyPath: `HKCU\Software\Vendor\Other`}
	res := uninstaller.LeftoverScanResult{Items: []uninstaller.LeftoverItem{
		{Kind: uninstaller.LeftoverDir, Path: dir, SizeBytes: 400},
		{Kind: uninstaller.LeftoverDir, Path: own, SizeBytes: 12},
		{Kind: uninstaller.LeftoverDir, Path: s.store.DataDir()},
		{Kind: uninstaller.LeftoverRegKey, Path: `HKCU\Software\Vendor`},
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
