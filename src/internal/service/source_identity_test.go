//go:build windows || darwin

package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/appsync-project/appsync/internal/ai"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestLookupCannotConfirmItsOwnOrConflictingSuggestion(t *testing.T) {
	for _, origin := range []string{"ai", "ai:cached", "AI_guess", "go_buildinfo", "registry_url", "", "builtin_catalog", "app_updater_meta"} {
		t.Run(origin, func(t *testing.T) {
			app := model.AppEntry{AppID: "x", DisplayName: "Example", Source: model.SourceInfo{Kind: "github_release", GitHubRepo: "vendor/tool", ResolvedBy: origin}}
			if origin == "app_updater_meta" {
				app.ClueSignals = []string{"conflicting_updater_repositories"}
			}
			s := testService(t, app)
			result, err := s.identifyAppWithProvider(t.Context(), app.AppID, identifyStub{result: ai.IdentifyResult{GitHubRepo: app.Source.GitHubRepo, Confidence: .99}})
			if err != nil || result.Adopted || result.SafetyLevel == ai.SafetyGreen {
				t.Fatalf("unconfirmed source saved: %+v %v", result, err)
			}
			if _, err := os.Stat(s.overridesPath()); !os.IsNotExist(err) {
				t.Fatal("a suggestion was persisted")
			}
		})
	}
}

func TestLookupUsesIndependentProductInsteadOfMetadataSite(t *testing.T) {
	a := model.AppEntry{AppID: "cap", DisplayName: "Capwise", ExeName: "Capwise.exe", PEProductName: "Cap", Publisher: "capwise",
		Source: model.SourceInfo{Kind: "metadata_web", HomepageURL: "https://unverified.example", ResolvedBy: "registry_url"}}
	for _, second := range []string{"", "Another.Package"} {
		s := testService(t, a)
		r, err := s.identifyAppWithProvider(t.Context(), a.AppID, identifyStub{result: ai.IdentifyResult{GitHubRepo: "joeseesun/capwise", WingetID: second, Confidence: .95, HomepageURL: "https://suggestion.example"}})
		if err != nil || r.Adopted != (second == "") || r.Adopted && s.lastScan.Manifest.Apps[0].Source.HomepageURL == "https://suggestion.example" {
			t.Fatalf("corroboration: %+v %v", r, err)
		}
	}
}

func TestLookupRespectsRegisteredWebsiteWhenMatchingCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, site string
		adopt      bool
	}{
		{"conflicting site", "https://unrelated.example/", false},
		{"matching site", "https://gitforwindows.org/", true},
		{"no site", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := model.AppEntry{AppID: "git", DisplayName: "Git", PEProductName: "Git", ExeName: "git.exe",
				DiscoverySource: "registry", InstallKind: model.InstallKindInstaller, Publisher: "The Git Development Community"}
			if tc.site != "" {
				app.Source = model.SourceInfo{Kind: scanner.MetadataWebsiteKind, ResolvedBy: "registry_url", HomepageURL: tc.site}
			}
			s := testService(t, app)
			result, err := s.identifyAppWithProvider(t.Context(), app.AppID, identifyStub{result: ai.IdentifyResult{
				GitHubRepo: "git-for-windows/git", Confidence: .99,
			}})
			if err != nil || result.Adopted != tc.adopt {
				t.Fatalf("catalog and AI lookup disagree: %+v %v", result, err)
			}
			if !tc.adopt {
				if result.SafetyLevel == ai.SafetyGreen || s.lastScan.Manifest.Apps[0].Source != app.Source {
					t.Fatal("conflicting suggestion replaced local evidence")
				}
				if _, err := os.Stat(s.overridesPath()); !os.IsNotExist(err) {
					t.Fatal("conflicting suggestion was persisted")
				}
			}
		})
	}
}

func TestLateLookupWithReusedIdentityRejected(t *testing.T) {
	a := model.AppEntry{AppID: "tool", DisplayName: "Product", ExeName: "product.exe", Version: "1", Source: model.SourceInfo{Kind: "github_release", ResolvedBy: "app_updater_meta", GitHubRepo: "vendor/product"}}
	s := testService(t, a)
	p := identifyStub{started: make(chan struct{}), release: make(chan struct{}), result: ai.IdentifyResult{GitHubRepo: "vendor/product", Confidence: .9}}
	done := make(chan error, 1)
	go func() { _, err := s.identifyAppWithProvider(t.Context(), a.AppID, p); done <- err }()
	awaitSignal(t, p.started)
	s.mu.Lock()
	s.lastScan.Manifest.Apps[0].Publisher = "Different Publisher"
	s.mu.Unlock()
	close(p.release)
	if err := <-done; err == nil {
		t.Fatal("stale response changed different application")
	}
}

func TestSourceOwnershipAcrossRescanAndPathReuse(t *testing.T) {
	app := model.AppEntry{AppID: "original", DisplayName: "Product 1.2", ExeName: "tool.exe", Publisher: "Vendor", PEProductName: "Product", SignerSubject: "Vendor",
		Version: "1.2", CustomLocked: true, BackupAsset: &model.BackupAsset{Version: "1.2", APIURL: "https://example.test/backup"}}
	path := filepath.Join(t.TempDir(), "tool.exe")
	s := testService(t, app)
	s.localMeta[app.AppID] = scanner.LocalAppMeta{AppID: app.AppID, RawExePath: path}
	if _, err := s.UpdateAppSource(app.AppID, "vendor/product", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	overrides, err := s.loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	current := app
	current.AppID = "rediscovered"
	current.DisplayName = "Product 2.0"
	current.Version = "2.0"
	current.CustomLocked = false
	current.BackupAsset = nil
	scan := func(a model.AppEntry) model.AppEntry {
		t.Helper()
		res := model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{a}}}
		meta := map[string]scanner.LocalAppMeta{a.AppID: {RawExePath: path}}
		mergeManualRecords(&res, meta, nil, overrides)
		return res.Manifest.Apps[0]
	}
	if actual := scan(current); !actual.CustomLocked || actual.Source.GitHubRepo != "vendor/product" {
		t.Fatal("same program lost its record on upgrade")
	}
	for _, change := range []func(*model.AppEntry){
		func(a *model.AppEntry) { a.SignerSubject = "Someone else" },
		func(a *model.AppEntry) { a.Publisher = "Someone else" },
		func(a *model.AppEntry) { a.PEProductName = "Other" },
		func(a *model.AppEntry) { a.SignerSubject = "" },
		func(a *model.AppEntry) { a.ExeName = "unrelated.exe" },
	} {
		b := current
		change(&b)
		for _, id := range []string{app.AppID, current.AppID} {
			b.AppID = id
			if actual := scan(b); actual.CustomLocked || actual.Source.GitHubRepo != "" || actual.BackupAsset != nil {
				t.Fatalf("stale override inherited: %+v", actual)
			}
		}
	}
	overrides["exe:"+localPathKey(path)] = AppOverride{CustomLocked: true}
	if actual := scan(current); actual.CustomLocked {
		t.Fatal("legacy path alone was trusted")
	}
}

func TestChangedLinkCannotInheritShareCodeOrOverridePackage(t *testing.T) {
	app := model.AppEntry{AppID: "manual", DisplayName: "Example", Source: model.SourceInfo{DownloadPageURL: "https://example.test/a", ShareCode: "ABCD"}}
	s := testService(t, app)
	if _, err := s.UpdateAppSource(app.AppID, "", "", "", "https://example.test/b", "ABCD"); err == nil {
		t.Fatal("carried code over to another address")
	}
	if _, err := s.UpdateAppSource(app.AppID, "", "", "", "https://example.test/b", ""); err != nil {
		t.Fatal(err)
	}
	s.lastScan.Manifest.Apps[0].Source = model.SourceInfo{Kind: "msix", MSIXFamily: "package.id"}
	if _, err := s.UpdateAppSource(app.AppID, "user/repo", "", "", "", ""); err == nil {
		t.Fatal("overwrote a package family")
	}
}

func TestRestrictedUpdateFeedStaysUnresolvedAfterComparison(t *testing.T) {
	app := model.AppEntry{AppID: "cap", DisplayName: "Capwise", ExeName: "Capwise.exe", Publisher: "capwise", PEProductName: "Cap",
		ActuallyUsed: true, Version: "1.1.0", InstallKind: model.InstallKindInstaller, Source: model.SourceInfo{Kind: "unknown", ResolvedBy: "review_required"}}
	s := testService(t)
	result := s.planComparisonLocked(model.MachineManifest{MachineID: "other", OS: "windows", Arch: "amd64", Apps: []model.AppEntry{app}})
	if len(result.Items) != 1 || result.Items[0].InstallChannel != "" || result.Items[0].InstallBlockedReason == "" ||
		result.Items[0].RemoteApp.Source.GitHubRepo != "" {
		t.Fatalf("unconfirmed updater promoted from product name: %+v", result.Items)
	}
}
