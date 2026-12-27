package syncer

import (
	"reflect"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestShareableManifestPreservesSourceEvidenceAcrossPasses(t *testing.T) {
	base := model.AppEntry{
		AppID: "winrar", DisplayName: "WinRAR 4.10 (64 位)", ExeName: "WinRAR.exe",
		Publisher: "win.rar GmbH", PEProductName: "WinRAR", InstallKind: model.InstallKindInstaller,
		Source:       model.SourceInfo{Kind: "winget", WingetID: "RARLab.WinRAR", ResolvedBy: "winget_catalog"},
		SourceStatus: model.SourceIdentified, PedigreeTier: model.Tier1Exact,
		ExactSignals: []string{"winget_catalog_match"}, InstallPath: `C:\Users\test\RAR`,
	}
	for _, tc := range []struct {
		name                       string
		edit                       func(*model.AppEntry)
		provenance, id, kind, home string
		status                     model.SourceStatus
	}{
		{"matched product catalog with raw catalog signal", func(a *model.AppEntry) { scanner.ApplyProductCatalog(a) },
			"product_catalog", "RARLab.WinRAR", "winget", "https://www.win-rar.com/", model.SourceIdentified},
		{"conflicting source stays blocked when shared twice", func(a *model.AppEntry) {
			a.ClueSignals = []string{"conflicting_updater_repositories"}
		}, "review_required", "", "unknown", "", model.SourceUnresolved},
		{"legacy corroborated WinGet package", nil,
			"winget_catalog", "RARLab.WinRAR", "winget", "", model.SourceIdentified},
		{"legacy catalog lacks strict product evidence", func(a *model.AppEntry) { a.PEProductName = "" },
			"", "", "unknown", "", model.SourceUnresolved},
		{"legacy catalog claims a conflicting package", func(a *model.AppEntry) { a.Source.WingetID = "Other.Product" },
			"", "", "unknown", "", model.SourceUnresolved},
		{"unverified product catalog claim", func(a *model.AppEntry) {
			a.Source.ResolvedBy, a.Publisher = "product_catalog", "Other Publisher"
		}, "", "", "unknown", "", model.SourceUnresolved},
		{"actual WinGet installation evidence", func(a *model.AppEntry) {
			a.Source.ResolvedBy = "registry_url"
			a.ExactSignals = []string{"winget_catalog_match", "install_channel:winget"}
		}, "winget_registration", "RARLab.WinRAR", "winget", "", model.SourceIdentified},
		{"existing WinGet registration", func(a *model.AppEntry) { a.Source.ResolvedBy = "winget_registration" },
			"winget_registration", "RARLab.WinRAR", "winget", "", model.SourceIdentified},
		{"uncurated corroborated package", func(a *model.AppEntry) {
			a.DisplayName, a.Source.WingetID = "Another Product", "Another.Product"
		}, "winget_catalog", "Another.Product", "winget", "", model.SourceIdentified},
		{"manual source", func(a *model.AppEntry) { a.Source.ResolvedBy, a.Source.WingetID = "manual_user", "Other.Product" },
			"manual_user", "Other.Product", "winget", "", model.SourceIdentified},
		{"unconfirmed AI source", func(a *model.AppEntry) {
			a.Source.ResolvedBy, a.Source.WingetID = "ai:example", "Other.Product"
		}, "ai_unconfirmed", "Other.Product", "winget", "", model.SourceNeedsAI},
		{"locked catalog choice", func(a *model.AppEntry) {
			a.CustomLocked, a.Source.ResolvedBy = true, "product_catalog"
		}, "product_catalog", "RARLab.WinRAR", "winget", "", model.SourceIdentified},
		{"stale guess without a public source", func(a *model.AppEntry) {
			a.Source.ResolvedBy, a.ExactSignals = "builtin_catalog", nil
		}, "builtin_catalog", "", "unknown", "", model.SourceUnresolved},
		{"stale guess with a registered website", func(a *model.AppEntry) {
			a.Source.ResolvedBy, a.Source.HomepageURL, a.ExactSignals = "registry_url", "https://example.org/downloads", nil
		}, "registry_url", "", scanner.MetadataWebsiteKind, "https://example.org/downloads", model.SourceNeedsAI},
		{"private cloud link", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "cloud_share", HomepageURL: "https://pan.baidu.com/s/private", ShareCode: "secret"}
		}, "watcher_event", "", "unknown", "", model.SourceUnresolved},
		{"public application page on a cloud host", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "official_web", ResolvedBy: "registry_url", HomepageURL: "https://pan.baidu.com/download"}
		}, "registry_url", "", scanner.MetadataWebsiteKind, "https://pan.baidu.com/download", model.SourceNeedsAI},
		{"known Chrome page on Google host", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "official_web", ResolvedBy: "builtin_catalog", HomepageURL: "https://www.google.com/chrome/"}
		}, "builtin_catalog", "", "official_web", "https://www.google.com/chrome/", model.SourceIdentified},
		{"private address on Google host", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "official_web", ResolvedBy: "registry_url", HomepageURL: "https://drive.google.com/file/d/private"}
		}, "registry_url", "", "unknown", "", model.SourceUnresolved},
		{"static public hash route", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "official_web", ResolvedBy: "registry_url", HomepageURL: "https://music.163.com/#/download"}
		}, "registry_url", "", scanner.MetadataWebsiteKind, "https://music.163.com/#/download", model.SourceNeedsAI},
		{"registered GitHub route", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "github_release", ResolvedBy: "registry_url", GitHubRepo: "example/repo"}
		}, "registry_url", "", scanner.MetadataWebsiteKind, "https://github.com/example/repo/releases", model.SourceNeedsAI},
		{"homepage from updater metadata", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: "official_web", ResolvedBy: "electron_meta", HomepageURL: "https://vendor.example.com/"}
		}, "electron_meta", "", scanner.MetadataWebsiteKind, "https://vendor.example.com/", model.SourceNeedsAI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := base
			if tc.edit != nil {
				tc.edit(&a)
			}
			manifest := model.MachineManifest{OS: "windows", Apps: []model.AppEntry{a}}
			once := ShareableManifest(manifest)
			twice := ShareableManifest(once)
			if len(once.Apps) != 1 || !reflect.DeepEqual(once, twice) {
				t.Fatalf("sharing changed the source on a second pass: %+v / %+v", once.Apps, twice.Apps)
			}
			got := twice.Apps[0]
			src := got.Source
			if src.ResolvedBy != tc.provenance || src.WingetID != tc.id || src.Kind != tc.kind ||
				src.HomepageURL != tc.home || got.SourceStatus != tc.status {
				t.Fatalf("unexpected shared source %q %+v", got.SourceStatus, src)
			}
			if src.ShareCode != "" || src.DownloadPageURL != "" || got.InstallPath != "" || len(got.ExactSignals) != 0 ||
				got.CustomLocked != a.CustomLocked || !reflect.DeepEqual(manifest.Apps[0], a) {
				t.Fatalf("sharing exposed private data or changed local state: %+v", got)
			}
			if got.SourceStatus == model.SourceUnresolved && got.PedigreeTier != model.Tier3Unknown {
				t.Fatalf("a redacted source kept its exact pedigree: %+v", got)
			}
		})
	}
}

func TestSharedLegacyCatalogCanBeRematchedBeforeResharing(t *testing.T) {
	app := model.AppEntry{
		AppID: "winrar", DisplayName: "WinRAR", Publisher: "win.rar GmbH", ExeName: "WinRAR.exe", PEProductName: "WinRAR",
		Source: model.SourceInfo{Kind: "winget", ResolvedBy: "winget_catalog", WingetID: "RARLab.WinRAR"},
	}
	manifest := ShareableManifest(model.MachineManifest{OS: "windows", Apps: []model.AppEntry{app}})
	scanner.ApplyProductCatalog(&manifest.Apps[0])
	got := ShareableManifest(manifest).Apps[0]
	if got.Source.ResolvedBy != "product_catalog" || got.Source.WingetID != "RARLab.WinRAR" || got.AppID != app.AppID {
		t.Fatalf("legacy catalog could not be rematched after sharing: %+v", got)
	}
}

func TestShareableManifestCompactsLegacyAliasesBeforeRemovingEvidence(t *testing.T) {
	main := model.AppEntry{
		AppID: "tencent.security", DisplayName: "腾讯电脑管家", Version: "18.3.31385.210", DiscoverySource: "registry",
		InstallKind: model.InstallKindInstaller, InstallPath: `D:\QQPCMgr\18.3.31385.210`, Publisher: "腾讯科技(深圳)有限公司",
		PEProductName: "腾讯电脑管家", ExeName: "QQPCTray.exe", SignerSubject: "Tencent Technology (Shenzhen) Company Limited",
	}
	menu := main
	menu.AppID, menu.DisplayName, menu.PEProductName = "tencent.market", "软件市场", "软件市场-启动器"
	menu.ExeName, menu.Publisher, menu.DiscoverySource = "QQPCSoftMgr.exe", "Tencent", "shortcut"
	independent := menu
	independent.AppID, independent.InstallPath = "tencent.separate", `E:\SoftwareMarket`
	manifest := model.MachineManifest{OS: "windows", Apps: []model.AppEntry{menu, main, independent}}
	shared := ShareableManifest(manifest)
	if len(shared.Apps) != 2 || shared.Apps[0].AppID != main.AppID || shared.Apps[1].AppID != independent.AppID ||
		shared.Apps[0].InstallPath != "" || shared.Apps[0].DiscoverySource != "" || !reflect.DeepEqual(manifest.Apps[0], menu) {
		t.Fatalf("physical aliases were lost or the registered entry was replaced: %+v", shared.Apps)
	}
	if again := ShareableManifest(shared); !reflect.DeepEqual(shared, again) {
		t.Fatal("resharing changed the deduplicated inventory")
	}
	for _, edit := range []func(*model.AppEntry){
		func(a *model.AppEntry) { a.CustomLocked = true },
		func(a *model.AppEntry) { a.Source.ResolvedBy = "manual_user" },
		func(a *model.AppEntry) { a.InstallPath = "" },
	} {
		other := menu
		edit(&other)
		manifest.Apps[0] = other
		shared = ShareableManifest(manifest)
		if len(shared.Apps) != 3 || shared.Apps[0].AppID != other.AppID {
			t.Fatalf("a deliberate or uncorroborated entry was discarded: %+v", shared.Apps)
		}
	}
}

func TestCompactSnapshotGroupsVersionDirectoriesAndPathlessLegacyAliases(t *testing.T) {
	figma := model.AppEntry{
		AppID: "example.figma", DisplayName: "Figma", InstallKind: model.InstallKindInstaller,
		ExeName: "Figma.exe", PEProductName: "Figma", Version: "126.9.10", Publisher: "Figma",
		DiscoverySource: "registry", InstallPath: `D:\Apps\Figma`,
	}
	figmaVariant := figma
	figmaVariant.AppID, figmaVariant.InstallPath = "cache.figma", `D:\Apps\Figma\app-126.9.10`
	figmaVariant.InstallKind, figmaVariant.DiscoverySource = model.InstallKindUnknown, "muicache"
	otherFigma := figmaVariant
	otherFigma.AppID, otherFigma.InstallPath = "other.figma", `D:\Other\Figma\app-126.9.10`
	autoCAD := model.AppEntry{
		AppID: "autodesk.autocad", InstallKind: model.InstallKindInstaller,
		DisplayName: "Autodesk AutoCAD 2024", ExeName: "acad.exe", PEProductName: "AutoCAD",
		Version: "24.3.171.0", Publisher: "Autodesk", SignerSubject: "Autodesk",
	}
	launcher := autoCAD
	launcher.AppID, launcher.ExeName, launcher.InstallKind = "alias.autocad", "aclauncher.exe", model.InstallKindUnknown
	manifest := model.MachineManifest{OS: "windows", Apps: []model.AppEntry{launcher, figmaVariant, otherFigma, autoCAD, figma}}
	got := CompactSnapshot(manifest).Apps
	if len(got) != 3 || got[0].AppID != autoCAD.AppID || got[1].AppID != figma.AppID || got[2].AppID != otherFigma.AppID {
		t.Fatalf("path groups changed supported legacy identity matching: %+v", got)
	}
}
