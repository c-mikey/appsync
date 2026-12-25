//go:build windows

package scanner

import (
	"slices"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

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
		}
		source, exact, _ := windowsSource(candidate, model.AppEntry{}, nil, nil, "", "")
		if source.WingetID != "Example.App" || source.ResolvedBy != "winget_registration" || !slices.Contains(exact, "install_channel:winget") {
			t.Fatalf("portable registration not recognized: %+v %v", source, exact)
		}
		candidate.RegKeyPath = arp + "Other.App_" + wingetCommunitySource
		source, exact, _ = windowsSource(candidate, model.AppEntry{}, nil, nil, "", "")
		if source.Kind != "unknown" || slices.Contains(exact, "install_channel:winget") {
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
