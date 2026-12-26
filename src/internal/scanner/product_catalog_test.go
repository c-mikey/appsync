package scanner

import (
	"reflect"
	"slices"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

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
