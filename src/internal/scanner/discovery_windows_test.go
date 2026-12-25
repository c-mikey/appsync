//go:build windows

package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestWindowsDiscoveryUsesPortableEvidence(t *testing.T) {
	// Model a regular software directory, not the system's excluded Temp tree.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMP", cwd)
	t.Setenv("TEMP", cwd)
	root := t.TempDir()
	configured, managed := filepath.Join(root, "Software"), filepath.Join(root, "portable-apps")
	artifact := filepath.Join(configured, "A安装包", "v2aky_windows_4.1.8.exe")
	unknown := filepath.Join(configured, "PureRef", "PureRef.exe")
	installed := filepath.Join(configured, "TIM", "Bin", "TIM.exe")
	marked := filepath.Join(configured, "ReleasedTools", "Sip.exe")
	other := filepath.Join(configured, "ReleasedTools", "Other.exe")
	managedEntry := filepath.Join(managed, "Known", "Known.exe")
	loose := filepath.Join(managed, "Loose.exe")
	for _, path := range []string{artifact, unknown, installed, marked, other, managedEntry, loose} {
		writeDiscoveryFixture(t, path, "fixture")
	}
	writeDiscoveryFixture(t, filepath.Join(configured, "TIM", "TIMUninst.exe"), "fixture")
	writeDiscoveryFixture(t, filepath.Join(filepath.Dir(marked), ".appsync-portable.json"), `{"entry":"Sip.exe"}`)
	shortcuts := []shortcutItem{{ShortcutName: "PureRef", TargetPath: unknown}, {ShortcutName: "艾可云", TargetPath: artifact}}
	candidates, links := windowsCandidates(nil, shortcuts, nil, map[string]bool{other: true}, []string{configured}, []string{managed})
	byPath := make(map[string]candidateApp)
	for _, c := range candidates {
		byPath[windowsPathKey(c.ExePath)] = c
	}
	for path, want := range map[string]model.InstallKind{
		unknown: model.InstallKindUnknown, installed: model.InstallKindInstaller,
		marked: model.InstallKindPortable, other: model.InstallKindUnknown,
		managedEntry: model.InstallKindPortable, loose: model.InstallKindUnknown,
	} {
		if got := byPath[windowsPathKey(path)].InstallKind; got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	if links[windowsPathKey(artifact)] || byPath[windowsPathKey(artifact)].ExePath != "" {
		t.Fatalf("installation media leaked into the inventory: %+v", byPath[windowsPathKey(artifact)])
	}
	if app := byPath[windowsPathKey(unknown)]; app.DiscoverySource != "shortcut" || !app.FromDirectory {
		t.Fatalf("discovery lost shortcut or directory evidence: %+v", app)
	}
}

func TestManagedInventoryUnderDownloads(t *testing.T) {
	for _, parent := range []string{"Downloads", "Temp"} {
		base := filepath.Join(t.TempDir(), parent)
		managed := filepath.Join(base, "AppSync", "data", "portable-apps")
		app := filepath.Join(managed, "Sip", "Sip.exe")
		loose := filepath.Join(base, "loose.exe")
		for _, path := range []string{app, loose, filepath.Join(managed, "Temp", "unpacked.exe"), filepath.Join(managed, "A安装包", "other.exe")} {
			writeDiscoveryFixture(t, path, "fixture")
		}
		writeDiscoveryFixture(t, filepath.Join(filepath.Dir(app), ".appsync-portable.json"), `{"entry":"Sip.exe"}`)
		got, _ := windowsCandidates(nil, nil, nil, map[string]bool{loose: true}, []string{base}, []string{managed})
		if len(got) != 1 || got[0].ExePath != app || got[0].InstallKind != model.InstallKindPortable {
			t.Fatalf("unexpected inventory under %s: %+v", parent, got)
		}
	}
}

func TestDiscoveryIdentityCollapsesOnlyCorroboratedAliases(t *testing.T) {
	main := model.AppEntry{DisplayName: "看图王 - 2345", PEProductName: "2345看图王", Publisher: "2345移动科技", Version: "v13.7", ExeName: "2345PicViewer.exe", DiscoverySource: "registry"}
	mainMeta := LocalAppMeta{RawInstallDir: `D:\Tools\2345Pic`, RawExePath: `D:\Tools\2345Pic\2345PicViewer.exe`, ExeVersion: "13.7"}
	for _, name := range []string{"2345PdfEditor.exe", "2345Pic.exe"} {
		component := model.AppEntry{DisplayName: "2345看图王", PEProductName: "2345看图王", Publisher: "2345移动科技", Version: "13.7", ExeName: name, DiscoverySource: "muicache"}
		meta := LocalAppMeta{RawInstallDir: mainMeta.RawInstallDir, RawExePath: filepath.Join(mainMeta.RawInstallDir, name), ExeVersion: "13.7.0.0"}
		if !sameDiscoveredApp(main, component, mainMeta, meta) || prefersCandidate(component, main) {
			t.Errorf("expected %s to enrich the same registry entry", name)
		}
		component.DisplayName, component.DiscoverySource = "2345PDF", "shortcut"
		if sameDiscoveredApp(main, component, mainMeta, meta) {
			t.Errorf("explicitly named shortcut %s was merged", name)
		}
	}

	figma := model.AppEntry{DisplayName: "Figma", PEProductName: "Figma", Publisher: "Figma", Version: "126.9.10", ExeName: "Figma.exe", DiscoverySource: "registry"}
	launched := figma
	launched.DiscoverySource = "muicache"
	figmaMeta := LocalAppMeta{RawInstallDir: `D:\Figma`, RawExePath: `D:\Figma\Figma.exe`, ExeVersion: "126.9.10"}
	launchedMeta := LocalAppMeta{RawInstallDir: `D:\Figma\app-126.9.10`, RawExePath: `D:\Figma\app-126.9.10\Figma.exe`, ExeVersion: "126.9.10.0"}
	if !sameDiscoveredApp(figma, launched, figmaMeta, launchedMeta) {
		t.Fatal("Figma launcher and version payload were not reconciled")
	}
	launchedMeta.RawInstallDir, launchedMeta.RawExePath = `E:\Figma`, `E:\Figma\Figma.exe`
	if sameDiscoveredApp(figma, launched, figmaMeta, launchedMeta) {
		t.Fatal("independent Figma installation was merged by product and version")
	}

	launched.DisplayName, launched.PEProductName, launched.ExeName = "Doubao", "Doubao", "Doubao.exe"
	figma.DisplayName, figma.PEProductName, figma.ExeName = "豆包", "Doubao", "Doubao.exe"
	figmaMeta.RawExePath = `D:\Doubao\Doubao.exe`
	launchedMeta.RawExePath = `D:\Doubao\versions\126.9.10\Doubao.exe`
	if !sameDiscoveredApp(figma, launched, figmaMeta, launchedMeta) {
		t.Fatal("Doubao localized display name and version payload were not reconciled")
	}
}

func TestDistinctRegistryEditionsAreNotMergedBySharedLauncher(t *testing.T) {
	edition9 := model.AppEntry{DisplayName: "T20 V9", Publisher: "Tangent", Version: "9.0", DiscoverySource: "registry"}
	edition10 := model.AppEntry{DisplayName: "T20 V10", Publisher: "Tangent", Version: "10.0", DiscoverySource: "registry"}
	meta := LocalAppMeta{RawInstallDir: `D:\Tangent`, RawExePath: `D:\Tangent\T20Launcher.exe`}
	if sameDiscoveredApp(edition9, edition10, meta, meta) {
		t.Fatal("distinct registered editions were merged through a shared launcher")
	}
}

func TestWindowsDiscoverySkipsAliasesAndPreservesStoreIdentity(t *testing.T) {
	family := "Figma.Figma_0123456789abc"
	alias := `C:\Users\example\AppData\Local\Microsoft\WindowsApps\figma.exe`
	candidates, links := windowsCandidates(nil, []shortcutItem{{ShortcutName: "Figma", TargetPath: alias}},
		[]msixPackage{{Name: "Figma", Family: family, UserAssistRuns: 4}}, nil, nil, nil)
	if len(candidates) != 1 || len(links) != 0 || candidates[0].MSIXFamily != family || candidates[0].ExePath != "" || candidates[0].UserAssistRuns != 4 {
		t.Fatalf("bad package discovery: %+v", candidates)
	}
	if id := buildAppID("Figma", "Publisher", model.SourceInfo{MSIXFamily: family, WingetID: "Figma.Figma"}); id != "msix.figma.figma_0123456789abc" {
		t.Fatalf("unexpected package ID %q", id)
	}
}

func TestWindowsDiscoveryFiltersAuxiliaryPEMetadata(t *testing.T) {
	git := peMeta{ProductName: "Git", CompanyName: "The Git Development Community", FileDescription: "Git for Windows", OriginalFilename: "git.exe"}
	for _, name := range []string{"git-cmd.exe", "git-gui.exe", "git-bash.exe"} {
		if !isComponentExecutable(name, git) {
			t.Errorf("missed Git launcher %s", name)
		}
	}
	if isComponentExecutable("git.exe", git) || isUninstallerOrHelper("Doubao.exe", "豆包") || isUninstallerOrHelper("geek.exe", "Geek Uninstaller") {
		t.Fatal("a real application was filtered")
	}
	if !isComponentExecutable("T30天正建筑.exe", peMeta{FileDescription: "InstallScript Setup Launcher Unicode", OriginalFilename: "InstallShield Setup.exe"}) {
		t.Fatal("installer PE was treated as an application")
	}
}

func writeDiscoveryFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
