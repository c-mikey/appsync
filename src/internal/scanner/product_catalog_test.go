package scanner

import (
	"reflect"
	"slices"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestPythonInstallerRequiresSameSeriesAndEdition(t *testing.T) {
	app := model.AppEntry{DisplayName: "Python 3.15.1 (64-bit)", Version: "3.15.1",
		ExeName: "python.exe", Publisher: "Python Software Foundation", PEProductName: "Python",
		SignerSubject: "Python Software Foundation", DiscoverySource: "registry", InstallKind: model.InstallKindInstaller}
	ApplyProductCatalog(&app)
	if app.Source.WingetID != "Python.Python.3.15" || app.Source.ResolvedBy != "product_catalog" {
		t.Fatalf("missing compatible catalog: %+v", app.Source)
	}
	for _, edit := range []func(*model.AppEntry){
		func(a *model.AppEntry) { a.DisplayName = "Python 3.15.1 (32-bit)" },
		func(a *model.AppEntry) { a.DisplayName = "Python 3.14.1 (64-bit)"; a.Version = "3.14.1" },
		func(a *model.AppEntry) { a.DisplayName = "Python 3.15.1rc2 (64-bit)"; a.Version = "3.15.1rc2" },
		func(a *model.AppEntry) { a.SignerSubject = "" },
		func(a *model.AppEntry) { a.ExeName = "pythonw.exe" },
		func(a *model.AppEntry) { a.DiscoverySource = "shortcut" },
	} {
		copy := app
		edit(&copy)
		if _, ok := WindowsCatalogProduct(copy); ok {
			t.Fatalf("incorrect Python installer: %+v", copy)
		}
	}
}

func TestApplyProductCatalogRequiresCorroboratedIdentity(t *testing.T) {
	base := model.AppEntry{
		AppID: "existing.winrar", DisplayName: "WinRAR 4.10 (64 位)", Version: "4.10.0", Publisher: "win.rar GmbH",
		PEProductName: "WinRAR", ExeName: "WinRAR.exe", InstallKind: model.InstallKindInstaller,
		Source: model.SourceInfo{Kind: "winget", ResolvedBy: "winget_catalog", WingetID: "rarlab.winrar"},
	}
	for _, tc := range []struct {
		name string
		edit func(*model.AppEntry)
		want bool
	}{
		{"legacy catalog", nil, true},
		{"unknown source", func(a *model.AppEntry) { a.Source = model.SourceInfo{Kind: "unknown"} }, true},
		{"registry home and catalog evidence", func(a *model.AppEntry) {
			a.Source.HomepageURL, a.Source.ResolvedBy = "https://www.rarlab.com/", "registry_url"
			a.ExactSignals = []string{"winget_catalog_match"}
		}, true},
		{"confirmed registration marker", func(a *model.AppEntry) { a.Source.ResolvedBy = "winget_registration" }, false},
		{"confirmed installation even with another source label", func(a *model.AppEntry) {
			a.Source.ResolvedBy, a.ExactSignals = "registry_url", []string{"install_channel:winget", "winget_catalog_match"}
		}, false},
		{"wrong package", func(a *model.AppEntry) { a.Source.WingetID = "Other.Product" }, false},
		{"wrong publisher", func(a *model.AppEntry) { a.Publisher = "Example Publisher" }, false},
		{"wrong executable", func(a *model.AppEntry) { a.ExeName = "rar.exe" }, false},
		{"missing PE product", func(a *model.AppEntry) { a.PEProductName = "" }, false},
		{"user choice", func(a *model.AppEntry) { a.Source.ResolvedBy = "manual_user" }, false},
		{"legacy user choice", func(a *model.AppEntry) { a.Source.ResolvedBy = "manual" }, false},
		{"unconfirmed AI", func(a *model.AppEntry) { a.Source.ResolvedBy = " AI:codex_cli " }, false},
		{"locked", func(a *model.AppEntry) { a.CustomLocked = true }, false},
		{"unavailable", func(a *model.AppEntry) { a.LocationUnavailable = true }, false},
		{"package identity", func(a *model.AppEntry) { a.Source.MSIXFamily = "Example.Product_0123456789abc" }, false},
		{"existing GitHub source", func(a *model.AppEntry) { a.Source.GitHubRepo = "example/product" }, false},
		{"existing download page", func(a *model.AppEntry) { a.Source.DownloadPageURL = "https://example.org/download" }, false},
		{"private share", func(a *model.AppEntry) { a.Source.ShareCode = "secret" }, false},
		{"redacted private provenance", func(a *model.AppEntry) { a.Source.ResolvedBy = "watcher_event" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := base
			if tc.edit != nil {
				tc.edit(&app)
			}
			before := app
			product, matched := WindowsCatalogProduct(app)
			if matched != tc.want {
				t.Fatalf("catalog match for %+v = %v", app, matched)
			}
			ApplyProductCatalog(&app)
			if !tc.want {
				if !reflect.DeepEqual(app, before) {
					t.Fatalf("protected or uncorroborated record changed: %+v", app)
				}
				return
			}
			canonical, ok := WindowsCatalogByID("rarlab.winrar")
			if !ok || canonical != product || app.Source.WingetID != product.ID || app.Source.HomepageURL != product.Homepage ||
				app.Source.ResolvedBy != "product_catalog" || app.SourceStatus != model.SourceIdentified {
				t.Fatalf("verified package rule was lost: %+v", app.Source)
			}
			if app.AppID != before.AppID || app.Version != before.Version || !slices.Equal(app.ExactSignals, before.ExactSignals) {
				t.Fatalf("catalog enrichment changed identity, version or original installation evidence: %+v", app)
			}
		})
	}
	if _, ok := WindowsCatalogByID("Other.WinRAR"); ok {
		t.Fatal("an unknown package received a download rule")
	}
}

func TestVerifiedVendorCatalogIdentity(t *testing.T) {
	for _, spec := range []struct {
		id, name, exe, publisher, product, signer string
	}{
		{"Google.Antigravity", "Antigravity 2.42.0", "Antigravity.exe", "Google", "Antigravity", "Google LLC"},
		{"Tailscale.Tailscale", "Tailscale", "tailscale-ipn.exe", "Tailscale Inc.", "Tailscale", "Tailscale Inc."},
	} {
		a := model.AppEntry{DisplayName: spec.name, ExeName: spec.exe, Publisher: spec.publisher, PEProductName: spec.product, SignerSubject: spec.signer, InstallKind: model.InstallKindInstaller, DiscoverySource: "registry"}
		ApplyProductCatalog(&a)
		if a.Source.WingetID != spec.id || a.Source.ResolvedBy != "product_catalog" || a.Source.HomepageURL == "" || len(a.ExactSignals) != 0 {
			t.Fatalf("incorrect candidate: %+v", a.Source)
		}
		for _, change := range []func(*model.AppEntry){
			func(a *model.AppEntry) { a.InstallKind = model.InstallKindPortable },
			func(a *model.AppEntry) { a.DisplayName += " Preview" },
			func(a *model.AppEntry) { a.ExeName = "setup.exe" },
			func(a *model.AppEntry) { a.Publisher = "" },
			func(a *model.AppEntry) { a.SignerSubject = "Other" },
			func(a *model.AppEntry) { a.PEProductName = "Other" },
			func(a *model.AppEntry) { a.Source.GitHubRepo = "another/project" },
		} {
			b := a
			change(&b)
			if _, ok := WindowsCatalogProduct(b); ok {
				t.Errorf("conflicting evidence accepted for %+v", b)
			}
		}
	}
}

func TestDesktopCandidatesRequireSignedRegistryIdentity(t *testing.T) {
	for _, row := range []struct{ id, name, version, exe, publisher, pe, signer string }{
		{"Tencent.WorkBuddy", "WorkBuddy 5.12.3", "5.12.3", "WorkBuddy.exe", tencentDesktopSigner, "WorkBuddy", tencentDesktopSigner},
		{"Tencent.ima-copilot", "ima", "2.7.0.5512", "ima.copilot.exe", "The ima.copilot Authors", "ima.copilot", tencentDesktopSigner},
		{"ByteDance.JianyingPro", "剪映专业版", "11.8.0.14778", "JianyingPro.exe", "Shenzhen Lianmeng Technology", "剪映专业版", "深圳市脸萌科技有限公司"},
	} {
		t.Run(row.id, func(t *testing.T) {
			app := model.AppEntry{DisplayName: row.name, Version: row.version, ExeName: row.exe, Publisher: row.publisher, PEProductName: row.pe,
				SignerSubject: row.signer, InstallKind: model.InstallKindInstaller, DiscoverySource: "registry"}
			ApplyProductCatalog(&app)
			if app.Source.WingetID != row.id || app.Source.ResolvedBy != "product_catalog" || app.Source.HomepageURL == "" || len(app.ExactSignals) != 0 {
				t.Fatalf("missing candidate or fabricated provenance: %+v", app)
			}
			for _, edit := range []func(*model.AppEntry){
				func(a *model.AppEntry) { a.DisplayName += " (Beta)" },
				func(a *model.AppEntry) { a.ExeName = "launcher.exe" },
				func(a *model.AppEntry) { a.Version += "rc1" },
				func(a *model.AppEntry) { a.Publisher = "" },
				func(a *model.AppEntry) { a.PEProductName = "Unrelated" },
				func(a *model.AppEntry) { a.SignerSubject = "" },
				func(a *model.AppEntry) { a.DiscoverySource = "shortcut" },
				func(a *model.AppEntry) { a.Source.ResolvedBy = "review_required" },
				func(a *model.AppEntry) { a.InstallKind = model.InstallKindPortable },
				func(a *model.AppEntry) { a.Source.ResolvedBy = "manual_user" },
				func(a *model.AppEntry) { a.Source.WingetID = "Other.Package" },
			} {
				changed := app
				edit(&changed)
				if _, ok := WindowsCatalogProduct(changed); ok {
					t.Errorf("accepted mismatched evidence: %+v", changed)
				}
			}
		})
	}
}
