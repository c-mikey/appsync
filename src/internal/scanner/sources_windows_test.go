//go:build windows

package scanner

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestParallelTrustChecksAreScopedToOneScanAndMatchingEntries(t *testing.T) {
	const good = `C:\Apps\Editor\Everything.exe`
	const bad = `C:\Apps\Other\Everything.exe`
	const other = `C:\Apps\Unsigned\Everything.exe`
	candidates := []candidateApp{
		{ExePath: good, Name: "Everything", DiscoverySource: "shortcut"},
		{ExePath: good, Name: "Different launcher", DiscoverySource: "shortcut"},
		{ExePath: good, Name: "search64", DiscoverySource: "portable_dir"},
		{ExePath: good, Name: "Everything", DiscoverySource: "registry", Publisher: "voidtools"},
		{ExePath: bad, Name: "Everything", DiscoverySource: "shortcut"},
		{ExePath: other, Name: "Everything", DiscoverySource: "shortcut"},
	}
	meta := peMeta{ProductName: "Everything", Signer: "voidtools"}
	pe := map[string]peMeta{windowsPathKey(good): meta, windowsPathKey(bad): meta,
		windowsPathKey(other): {ProductName: "Everything", Signer: "Other"}}
	var mu sync.Mutex
	checks := map[string]int{}
	verify := func(path string) bool {
		mu.Lock()
		defer mu.Unlock()
		checks[path]++
		return path == good && checks[path] == 1
	}
	if got := verifyCatalogSigners(t.Context(), candidates, pe, verify); !slices.Equal(got, []bool{true, false, true, false, false, false}) {
		t.Fatalf("signature propagated to an unrelated launcher: %v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	verifyCatalogSigners(ctx, candidates, pe, verify)
	if len(checks) != 2 || checks[good] != 1 || checks[bad] != 1 {
		t.Fatalf("unnecessary file reads: %v", checks)
	}
	if got := verifyCatalogSigners(t.Context(), candidates, pe, verify); slices.Contains(got, true) {
		t.Fatal("earlier signature result reused in a new scan")
	}
}

func TestVerifyDesktopMetadataIncludesFallbackWithoutSharingTrust(t *testing.T) {
	const nativePath = `C:\Tools\Everything\Everything.exe`
	const localizedPath = `D:\Tools\Everything\Everything.exe`
	const unrelated = `C:\Tools\Other\Everything.exe`
	candidates := []candidateApp{
		{ExePath: nativePath, Name: "Everything", DiscoverySource: "shortcut"},
		{ExePath: localizedPath, Name: "Everything", DiscoverySource: "shortcut"},
		{ExePath: localizedPath, Name: "Other", DiscoverySource: "shortcut"},
		{ExePath: unrelated, Name: "Everything", DiscoverySource: "shortcut"},
		{MSIXFamily: "Other_Family", DiscoverySource: "msix"},
	}
	meta := peMeta{ProductName: "Everything", Signer: "voidtools"}
	native := map[string]peMeta{windowsPathKey(nativePath): meta}
	load := func(ctx context.Context, paths []string) map[string]peMeta {
		if !slices.Equal(paths, []string{localizedPath}) {
			t.Errorf("wrong fallback paths: %v", paths)
		}
		return map[string]peMeta{windowsPathKey(localizedPath): meta}
	}
	var mu sync.Mutex
	checked := map[string]int{}
	verify := func(path string) bool {
		mu.Lock()
		defer mu.Unlock()
		checked[path]++
		return path == localizedPath
	}
	merged, verified := verifyDesktopMetadata(t.Context(), candidates, native, []string{localizedPath}, load, verify)
	if len(merged) != 2 || merged[windowsPathKey(localizedPath)] != meta ||
		!slices.Equal(verified, []bool{false, true, false, false, false}) {
		t.Fatalf("mixed metadata was dropped or trust escaped the matched entry: %v, %v", merged, verified)
	}
	if len(checked) != 2 || checked[nativePath] != 1 || checked[localizedPath] != 1 {
		t.Fatalf("wrong trust checks: %v", checked)
	}
}

func TestWindowsDownloadOptionsAndInstallEvidence(t *testing.T) {
	const arp = `HKCU\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`

	t.Run("Obsidian conventional installer", func(t *testing.T) {
		candidate := candidateApp{DiscoverySource: "registry", RegKeyPath: arp + "bd400747-f0c1-5638-a859-982036102edf", URLInfo: "https://obsidian.md"}
		app := model.AppEntry{DisplayName: "Obsidian", Publisher: "Dynalist Inc.", DiscoverySource: "registry"}
		source, exact, _ := windowsSource(candidate, app, nil, nil, "", "")
		if source.GitHubRepo != "obsidianmd/obsidian-releases" || source.WingetID != "Obsidian.Obsidian" ||
			!slices.Contains(exact, "winget_catalog_match") || slices.Contains(exact, "install_channel:winget") {
			t.Fatalf("catalog match was lost or treated as install provenance: %+v %v", source, exact)
		}
	})

	t.Run("WinGet managed portable", func(t *testing.T) {
		candidate := candidateApp{
			DiscoverySource: "registry", RegKeyPath: arp + "Example.App_" + wingetCommunitySource,
			WinGetPackageID: "Example.App", WinGetSourceID: wingetCommunitySource,
			URLInfo: "https://unverified.example.org/",
		}
		source, exact, _ := windowsSource(candidate, model.AppEntry{}, nil, nil, "", "")
		if source.WingetID != "Example.App" || source.ResolvedBy != "winget_registration" || source.HomepageURL != "" || !slices.Contains(exact, "install_channel:winget") {
			t.Fatalf("portable registration not recognized: %+v %v", source, exact)
		}
		candidate.RegKeyPath = arp + "Other.App_" + wingetCommunitySource
		source, exact, _ = windowsSource(candidate, model.AppEntry{}, nil, nil, "", "")
		if source.Kind != MetadataWebsiteKind || slices.Contains(exact, "install_channel:winget") {
			t.Fatalf("unrelated registration was treated as WinGet-managed: %+v %v", source, exact)
		}
		candidate.WinGetSourceID = "ExamplePrivateSource"
		candidate.RegKeyPath = arp + "Example.App_ExamplePrivateSource"
		source, exact, _ = windowsSource(candidate, model.AppEntry{}, nil, nil, "", "")
		if source.WingetID != "" || !slices.Contains(exact, "install_channel:winget") {
			t.Fatalf("private package was treated as available in the public catalog: %+v %v", source, exact)
		}
	})

	t.Run("registered MSIX", func(t *testing.T) {
		for _, signature := range []string{"Store", "Developer"} {
			candidate := candidateApp{MSIXFamily: "test.package_0123456789abc", MSIXSignature: signature}
			updater := &AppUpdaterPedigree{GitHubRepo: "example/app"}
			source, exact, _ := windowsSource(candidate, model.AppEntry{}, nil, updater, "", "")
			if source.Kind != "msix" || source.GitHubRepo != "" || source.MSIXFamily != candidate.MSIXFamily ||
				slices.Contains(exact, "package_signature:store") != (signature == "Store") ||
				slices.Contains(exact, "install_channel:microsoft_store") {
				t.Fatalf("%s signature conflated package registration and distribution: %+v %v", signature, source, exact)
			}
		}
	})

	t.Run("portable metadata without install provenance", func(t *testing.T) {
		app := model.AppEntry{
			DisplayName: "Node.js", PEProductName: "Node.js", Publisher: "Node.js", SignerSubject: "OpenJS Foundation",
			DiscoverySource: "portable_dir", ClueSignals: []string{"verified_product_signer"},
		}
		source, exact, clues := windowsSource(candidateApp{DiscoverySource: "portable_dir"}, app, nil, nil, "", "https://nodejs.org/dist/node.zip")
		if source.HomepageURL != "https://nodejs.org/en/download" || source.WingetID != "" || source.DownloadPageURL != "" ||
			!slices.Contains(exact, "builtin_catalog") || !slices.Contains(clues, "file_download_origin:zone_identifier") {
			t.Fatalf("Node.js could not be linked without guessing LTS, WinGet or file download: %+v %v %v", source, exact, clues)
		}
	})

	t.Run("source repo and downloaded executable are clues", func(t *testing.T) {
		electron := &ElectronPedigree{Repository: "git+https://github.com/electron/electron.git"}
		source, exact, clues := windowsSource(candidateApp{}, model.AppEntry{}, electron, nil,
			"github.com/vendor/build-helper", "https://example.net/download/tool.exe?token=secret")
		if source.Kind != "unknown" || len(exact) != 0 || len(clues) != 3 {
			t.Fatalf("source code or file download history enabled automatic reinstall: %+v %v %v", source, exact, clues)
		}
	})
}

func TestWindowsRegistrationWebsiteDoesNotProveGrokBotSource(t *testing.T) {
	candidate := candidateApp{DiscoverySource: "registry", URLInfo: "https://cursor.com"}
	app := model.AppEntry{DisplayName: "Grok Bot 1.15.0", Publisher: "SpaceXAI", PEProductName: "Grok Bot",
		DiscoverySource: "registry", SignerSubject: "Anysphere, Inc."}
	source, exact, clues := windowsSource(candidate, app, nil, nil, "", "")
	if source.Kind != MetadataWebsiteKind || source.HomepageURL != candidate.URLInfo || source.Confidence != 0 ||
		len(exact) != 0 || !slices.Contains(clues, "registry_url") {
		t.Fatalf("unverified registration website was accepted as a product source: %+v %v %v", source, exact, clues)
	}
}

func TestDoubaoIMEProductPageOnlyForCorroboratedRegistration(t *testing.T) {
	base := candidateApp{Name: "豆包输入法", Publisher: "Beijing Chuntian Zhiyun Technology Co., Ltd.", DiscoverySource: "registry", InstallKind: model.InstallKindInstaller,
		RegKeyPath:      `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{D9B2B61B-E2A4-473A-9BE5-4081E2FBA1C4}_is1`,
		InstallLocation: `C:\Program Files\DoubaoIME\`, DisplayIcon: `C:\Program Files\DoubaoIME\doubao_logo.ico`}
	lookup := func(c candidateApp) model.SourceInfo {
		source, _, _ := windowsSource(c, model.AppEntry{DisplayName: c.Name, Publisher: c.Publisher, DiscoverySource: c.DiscoverySource}, nil, nil, "", "")
		return source
	}
	if got := lookup(base); got.HomepageURL != "https://shurufa.doubao.com/" || got.Kind != "official_web" || got.WingetID != "" || got.DownloadPageURL != "" {
		t.Fatal(got)
	}
	for _, alter := range []func(*candidateApp){
		func(c *candidateApp) { c.Name = "豆包" },
		func(c *candidateApp) { c.Publisher = "Other vendor" },
		func(c *candidateApp) { c.RegKeyPath += "wrong" },
		func(c *candidateApp) { c.DisplayIcon = "other.ico" },
		func(c *candidateApp) { c.ExePath = "UpdateTaskHost.exe" },
		func(c *candidateApp) { c.URLInfo = "https://example.org" },
		func(c *candidateApp) { c.DiscoverySource = "shortcut" },
	} {
		c := base
		alter(&c)
		if got := lookup(c); got.HomepageURL == "https://shurufa.doubao.com/" {
			t.Fatal("misidentified", c)
		}
	}
}
