//go:build windows

package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"golang.org/x/sys/windows"
)

func TestOfficePageRequiresMatchingSuiteLayoutAndEdition(t *testing.T) {
	suite := model.AppEntry{AppID: "office", DisplayName: "Microsoft 365 - zh-cn", Publisher: "Microsoft Corporation", DiscoverySource: "registry", InstallKind: model.InstallKindInstaller, Version: "16.0.123.4"}
	word := model.AppEntry{AppID: "word", DisplayName: "Word", Publisher: suite.Publisher, SignerSubject: suite.Publisher, ExeName: "WINWORD.EXE", PEProductName: "Microsoft Office", InstallKind: model.InstallKindInstaller, DiscoverySource: "shortcut"}
	meta := map[string]LocalAppMeta{
		"office": {RawInstallDir: "C:/Microsoft Office", RegKeyPath: "HKLM/Uninstall/O365HomePremRetail - zh-cn"},
		"word":   {RawExePath: "C:/Microsoft Office/root/Office16/WINWORD.EXE", ExeVersion: suite.Version},
	}
	apps := []model.AppEntry{suite, word}
	applyMicrosoft365Pages(apps, meta)
	if apps[1].Source.HomepageURL == "" || apps[0].Source != apps[1].Source || apps[1].Source.WingetID != "" {
		t.Fatal("missing manual suite page")
	}
	for _, field := range []string{"edition", "version", "path", "signer"} {
		apps = []model.AppEntry{suite, word}
		m := meta["word"]
		switch field {
		case "edition":
			apps[0].DisplayName = "Office Pro 2021"
		case "version":
			m.ExeVersion = "16.1"
		case "path":
			m.RawExePath = "D:/Office/WINWORD.EXE"
		case "signer":
			apps[1].SignerSubject = "Unrelated"
		}
		applyMicrosoft365Pages(apps, map[string]LocalAppMeta{"office": meta["office"], "word": m})
		if apps[0].Source.HomepageURL != "" || apps[1].Source.HomepageURL != "" {
			t.Fatal("false suite attribution", field)
		}
	}
}

func TestVersionedShortcutAndNvidiaDisplayCache(t *testing.T) {
	edge := model.AppEntry{DisplayName: "Microsoft Edge", PEProductName: "Microsoft Edge", Publisher: "Microsoft Corporation", SignerSubject: "Microsoft Corporation", Version: "159.0.1.2", ExeName: "msedge.exe", DiscoverySource: "registry"}
	shortcut := edge
	shortcut.DiscoverySource = "shortcut"
	m := LocalAppMeta{RawInstallDir: "C:/Edge/Application", RawExePath: "C:/Edge/Application/159.0.1.2/msedge.exe", ExeVersion: edge.Version}
	s := LocalAppMeta{RawExePath: "C:/Edge/Application/msedge.exe", ExeVersion: edge.Version}
	if !sameDiscoveredApp(edge, shortcut, m, s) {
		t.Fatal("did not recognize versioned launcher")
	}
	s.ExeVersion = "158.0"
	if sameDiscoveredApp(edge, shortcut, m, s) {
		t.Fatal("merged a separate build")
	}
	reg := model.AppEntry{DisplayName: "NVIDIA App 11.0.5.420", Publisher: "NVIDIA Corporation", Version: "11.0.5.420", DiscoverySource: "registry"}
	link := model.AppEntry{DisplayName: "NVIDIA App", PEProductName: "NVIDIA App", Publisher: reg.Publisher, SignerSubject: reg.Publisher, Version: reg.Version, ExeName: "NVIDIA App.exe", DiscoverySource: "shortcut"}
	nv := LocalAppMeta{RegKeyPath: "HKLM/Uninstall/{ID}_Display.NvApp", RawInstallDir: "C:/NVIDIA Corporation/Installer2/Display.NvApp.{ID}"}
	nv.RegKeyPath = filepath.Clean(nv.RegKeyPath)
	nl := LocalAppMeta{RawExePath: "C:/NVIDIA Corporation/NVIDIA App/CEF/NVIDIA App.exe", ExeVersion: reg.Version}
	if !sameDiscoveredApp(reg, link, nv, nl) {
		t.Fatal("display component did not join its shortcut")
	}
	nl.RawExePath = "D:/NVIDIA Corporation/NVIDIA App/CEF/NVIDIA App.exe"
	if sameDiscoveredApp(reg, link, nv, nl) {
		t.Fatal("attached an unrelated shortcut")
	}
}

func TestWindowsDiscoveryUsesPortableEvidence(t *testing.T) {
	root := discoveryFixtureDir(t)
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

func TestDiscoveryCorroboratesLauncherAndAuxiliaryOwnership(t *testing.T) {
	for _, tc := range []struct {
		name                string
		main, alias         model.AppEntry
		mainMeta, aliasMeta LocalAppMeta
	}{
		{
			name:      "WinRAR auxiliary PE publisher",
			main:      model.AppEntry{DisplayName: "WinRAR 4.10 (64 位)", PEProductName: "WinRAR", Publisher: "win.rar GmbH", Version: "4.10", ExeName: "WinRAR.exe", DiscoverySource: "registry"},
			alias:     model.AppEntry{DisplayName: "WinRAR", PEProductName: "WinRAR", Publisher: "Alexander Roshal", Version: "4.10", ExeName: "Rar.exe", DiscoverySource: "portable_dir"},
			mainMeta:  LocalAppMeta{RawInstallDir: `D:\RAR`, RawExePath: `D:\RAR\WinRAR.exe`, ExeVersion: "4.10", PEPublisher: "Alexander Roshal"},
			aliasMeta: LocalAppMeta{RawExePath: `D:\RAR\Rar.exe`, ExeVersion: "4.10.0", PEPublisher: "Alexander Roshal"},
		},
		{
			name:      "Feishu payload with its own version",
			main:      model.AppEntry{DisplayName: "飞书", PEProductName: "Feishu Launcher", SignerSubject: "Feishu Ltd.", Version: "8.11.11", ExeName: "Feishu.exe", DiscoverySource: "registry"},
			alias:     model.AppEntry{DisplayName: "Feishu", PEProductName: "Feishu", SignerSubject: "Feishu Ltd.", Version: "8.11.0.42", ExeName: "feishu.exe", DiscoverySource: "muicache"},
			mainMeta:  LocalAppMeta{RawInstallDir: `D:\Feishu`, RawExePath: `D:\Feishu\Feishu.exe`, ExeVersion: "8.11.11"},
			aliasMeta: LocalAppMeta{RawExePath: `D:\Feishu\app\feishu.exe`, ExeVersion: "8.11.0.42"},
		},
		{
			name:      "Thunder launcher beside the main program",
			main:      model.AppEntry{DisplayName: "迅雷", PEProductName: "迅雷", SignerSubject: "Xunlei Ltd.", Version: "25.1.40.1705", ExeName: "Thunder.exe", DiscoverySource: "registry"},
			alias:     model.AppEntry{DisplayName: "迅雷", PEProductName: "ThunderStart(x64)", SignerSubject: "Xunlei Ltd.", Version: "25.0.0.1", ExeName: "ThunderStart.exe", DiscoverySource: "shortcut"},
			mainMeta:  LocalAppMeta{RawInstallDir: `D:\Thunder`, RawExePath: `D:\Thunder\Program\Thunder.exe`, ExeVersion: "25.1.40.1705"},
			aliasMeta: LocalAppMeta{RawExePath: `D:\Thunder\Program\ThunderStart.exe`, ExeVersion: "25.0.0.1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !sameDiscoveredApp(tc.main, tc.alias, tc.mainMeta, tc.aliasMeta) || prefersCandidate(tc.alias, tc.main) {
				t.Fatal("corroborated alias did not preserve the registered entry")
			}
			tc.aliasMeta.RawExePath = filepath.Join(`E:\Independent`, tc.alias.ExeName)
			if sameDiscoveredApp(tc.main, tc.alias, tc.mainMeta, tc.aliasMeta) {
				t.Fatal("independent installation was merged")
			}
		})
	}
}

func TestRegistryEntryRequiresShortcutOwnership(t *testing.T) {
	root := discoveryFixtureDir(t)
	appDir := filepath.Join(root, "Registered")
	uninstaller := filepath.Join(appDir, "uninstall.exe")
	genuine := filepath.Join(appDir, "Localized.exe")
	unrelated := filepath.Join(root, "Unrelated", "Other.exe")
	for _, path := range []string{uninstaller, genuine, unrelated} {
		writeDiscoveryFixture(t, path, "fixture")
	}
	app := rawRegApp{Name: "显示名", UninstallString: `"` + uninstaller + `"`}
	testShortcut := func(target string) candidateApp {
		t.Helper()
		candidates, _ := windowsCandidates([]rawRegApp{app}, []shortcutItem{{ShortcutName: app.Name, TargetPath: target}}, nil, nil, nil, nil)
		return candidates[0]
	}
	if got := testShortcut(unrelated); got.ExePath != "" {
		t.Fatalf("same-named shortcut was attached to an unrelated registration: %+v", got)
	}
	if got := testShortcut(genuine); got.ExePath != genuine || got.InstallLocation != appDir {
		t.Fatalf("shortcut in the uninstaller's directory lost its ownership: %+v", got)
	}
}

func discoveryFixtureDir(t *testing.T) string {
	t.Helper()
	// Model a software directory outside Windows' excluded temporary directories.
	if isNonAppDirectory(os.TempDir()) {
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMP", cwd)
		t.Setenv("TEMP", cwd)
	}
	return t.TempDir()
}

func TestQoderLauncherStateSelectsRegisteredVersion(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "Qoder")
	shortcut := filepath.Join(root, "Launcher", "Qoder Launcher.exe")
	active := filepath.Join(appDir, ".qoder-versions", "0.5.13", "Qoder.exe")
	for _, p := range []string{shortcut, active, filepath.Join(appDir, "Qoder.exe")} {
		writeDiscoveryFixture(t, p, "fixture")
	}
	state := "[launcher]\nschemaVersion=3\nstatus=healthy\ninstallDir=" + appDir + "\nappExecutable=.qoder-versions/0.5.13/Qoder.exe\ntargetVersion=0.5.13\n"
	writeDiscoveryFixture(t, filepath.Join(filepath.Dir(shortcut), "state.ini"), state)
	if got := qoderActiveEntry(shortcut, appDir, "0.5.13"); windowsPathKey(got) != windowsPathKey(active) {
		t.Fatalf("resolved %q, want %q", got, active)
	}
	if qoderActiveEntry(shortcut, appDir, "0.4.11") != "" || qoderActiveEntry(shortcut, filepath.Join(root, "Other", "Qoder"), "0.5.13") != "" {
		t.Fatal("launcher state escaped the registered install root or disagreed with the registered version")
	}
}

func TestResolvedEntryAcceptsOnlyTheOriginalLongPath(t *testing.T) {
	target := filepath.Join(t.TempDir(), "Long application directory", "Qoder.exe")
	writeDiscoveryFixture(t, target, "fixture")
	long, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if !matchesResolvedEntry(target, long) || matchesResolvedEntry(target, filepath.Join(filepath.Dir(long), "Other.exe")) {
		t.Fatal("a resolved entry must preserve the path and filename")
	}
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Skip("short names unavailable on this volume")
	}
	short := windows.UTF16ToString(buf[:n])
	if !matchesResolvedEntry(short, long) || matchesResolvedEntry(short, filepath.Join(filepath.Dir(long), "Other.exe")) {
		t.Fatal("8.3 expansion changed the expected entry")
	}
}

func TestResolvedEntryRejectsDirectoryLink(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "other", "Qoder.exe")
	writeDiscoveryFixture(t, entry, "fixture")
	dir := filepath.Join(root, "redirect")
	if err := os.Symlink(filepath.Dir(entry), dir); err != nil {
		t.Skipf("directory symlink not available: %v", err)
	}
	target := filepath.Join(dir, "Qoder.exe")
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || matchesResolvedEntry(target, resolved) {
		t.Fatalf("redirected entry was not rejected: %q %v", resolved, err)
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
