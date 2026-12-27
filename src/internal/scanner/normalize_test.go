package scanner

import (
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestStandaloneNvidiaAppsAreNotDriverRegistrations(t *testing.T) {
	for _, name := range []string{"NVIDIA 图形驱动程序 581.57", "NVIDIA HD 音频驱动程序 1.4.5.0", "NVIDIA Graphics Driver 581.57"} {
		driver := model.AppEntry{DisplayName: name, Publisher: "NVIDIA Corporation", DiscoverySource: "registry"}
		if !IsFilteredInventoryEntry(driver) {
			t.Errorf("driver registration visible: %s", name)
		}
		for _, edit := range []func(*model.AppEntry){
			func(a *model.AppEntry) { a.ExeName = "Manager.exe" },
			func(a *model.AppEntry) { a.DiscoverySource = "shortcut" },
			func(a *model.AppEntry) { a.Publisher = "Other" },
			func(a *model.AppEntry) { a.DisplayName = "NVIDIA App 11.0.5.420" },
			func(a *model.AppEntry) { a.DisplayName = "NVIDIA Control Panel" },
		} {
			app := driver
			edit(&app)
			if IsFilteredInventoryEntry(app) {
				t.Errorf("filtered user product: %+v", app)
			}
		}
	}
}

func TestSignerCommonNameKeepsPublisherSuffix(t *testing.T) {
	for subject, want := range map[string]string{
		`CN="Feitian Technologies Co., Ltd.", O="Feitian Technologies Co., Ltd.", C=CN`: "Feitian Technologies Co., Ltd.",
		`O="A, CN=Fake", cn=Actual\, Inc., C=US`:                                        "Actual, Inc.",
		`CN="The ""App"" Company, Inc.", C=US`:                                          `The "App" Company, Inc.`,
		"CN=Vendor, O=Vendor":                                                           "Vendor",
		"Vendor, Inc.":                                                                  "Vendor, Inc.",
		"CN=Vendor, CN=Other":                                                           "CN=Vendor, CN=Other",
		`CN="broken, Inc.`:                                                              `CN="broken, Inc.`,
	} {
		if got := SignerCommonName(subject); got != want {
			t.Errorf("subject %q: got %q, want %q", subject, got, want)
		}
	}
}

func TestCanonicalAppKey(t *testing.T) {
	pairs := [][2]string{
		{"WinRAR 5.21 (64 位)", "WinRAR 4.10 (64 位)"},
		{"WorkBuddy 5.9.2", "WorkBuddy 5.12.3"},
		{"Antigravity 2.39.0", "Antigravity"},
		{"Autodesk AutoCAD 2024 - 简体中文 (Simplified Chinese)", "AutoCAD"},
		{"CAD快速看图v6.5.4.106", "CAD快速看图"},
	}
	for _, p := range pairs {
		ka, kb := CanonicalAppKey(p[0]), CanonicalAppKey(p[1])
		if ka == "" || ka != kb {
			t.Fatalf("expected %q (%q) == %q (%q)", p[0], ka, p[1], kb)
		}
	}
}

func TestNormalizeVersionAndUpdaterURL(t *testing.T) {
	if got := NormalizeVersion("1, 4, 25, 306"); got != "1.4.25.306" {
		t.Fatalf("got %q, want 1.4.25.306", got)
	}
	if !IsMachineUpdaterURL("https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/") {
		t.Fatal("expected machine updater URL to be detected")
	}
	if IsMachineUpdaterURL("https://github.com/joeseesun/sip") {
		t.Fatal("expected github repo URL to be allowed")
	}
}

func TestApplyKnownOfficialSource(t *testing.T) {
	for _, app := range []model.AppEntry{
		{DisplayName: "Sip", PEProductName: "Sip", ExeName: "Sip.exe", Version: "0.5.4", InstallPath: `D:\Tools\Sip`},
		{DisplayName: "Obsidian", Publisher: "Another Publisher", DiscoverySource: "registry"},
		{DisplayName: "Node.js", PEProductName: "Node.js", SignerSubject: "OpenJS Foundation"},
		{DisplayName: "Notepad", Publisher: "Microsoft Corporation", DiscoverySource: "registry"},
		{DisplayName: "Cursor", Publisher: "Anysphere, Inc.", PEProductName: "Grok Bot", DiscoverySource: "registry"},
	} {
		var src model.SourceInfo
		if ApplyKnownOfficialSource(app, &src) || src != (model.SourceInfo{}) {
			t.Errorf("unverified %q acquired a source: %+v", app.DisplayName, src)
		}
	}
	var rar model.SourceInfo
	registered := model.AppEntry{DisplayName: "WinRAR 5.21 (64 位)", Publisher: "win.rar GmbH", DiscoverySource: "registry"}
	if !ApplyKnownOfficialSource(registered, &rar) || rar.Kind != "official_web" || rar.WingetID != "" {
		t.Fatalf("registered WinRAR did not retain its official website: %+v", rar)
	}
	registered.CustomLocked = true
	manual := model.SourceInfo{Kind: "official_web", HomepageURL: "https://example.com/user-choice", ResolvedBy: "manual"}
	original := manual
	if ApplyKnownOfficialSource(registered, &manual) || manual != original {
		t.Fatalf("manual source changed: %+v", manual)
	}
}

func TestGitHubReleaseEvidenceRequiresRealGitHubReleaseURL(t *testing.T) {
	for _, url := range []string{
		"https://github.com.evil.invalid/owner/repo/releases",
		"https://example.invalid/github.com/owner/repo/releases",
		"https://github.com/owner/repo/issues/5",
		"https://github.com/owner/repo",
		"https://github.com/owner/repo/releases/../../other/releases",
	} {
		if got := extractGitHubReleaseRepo(url); got != "" {
			t.Errorf("%q became GitHub release repository %q", url, got)
		}
	}
	if got := extractGitHubReleaseRepo("https://github.com/obsidianmd/obsidian-releases/releases/download/v1.14.5/Obsidian.exe"); got != "obsidianmd/obsidian-releases" {
		t.Fatalf("release repository = %q", got)
	}
}

func TestSnapshotCleanupUsesExistingEvidence(t *testing.T) {
	for _, tc := range [][2]string{
		{"A安装包", "v2aky_windows_4.1.8.exe"},
		{"DoubaoImeSettings", "DoubaoImeSettings.exe"},
		{"Doubao Link Router", ""},
		{"Git CMD", "git-cmd.exe"},
		{"HP Printer Driver", ""},
		{"打印机驱动", ""},
		{"青岛银行网银UKey管理工具软件(飞天一代UKey) 卸载", ""},
		{"微信电脑版", "wechatwin_4.1.15.53.exe"},
		{"微信开发者工具", "wechat_devtools_2.02.2609250_win32_x64.exe"},
		{"QQ拼音输入法 升级工具", "qqpyliveup.exe"},
	} {
		if !IsFilteredNoiseEntry(tc[0], tc[1]) {
			t.Errorf("old inventory still contains %q", tc[0])
		}
	}
	if IsFilteredNoiseEntry("豆包", "Doubao.exe") || IsFilteredNoiseEntry("Git", "git.exe") || IsFilteredNoiseEntry("豆包输入法", "") {
		t.Fatal("an independently installed app was treated as noise")
	}
	activation := model.AppEntry{DisplayName: "激活", ExeName: "Activation.exe", PEProductName: "Foxit PhantomPDF Activation", Publisher: "Foxit Software Inc."}
	if !IsFilteredInventoryEntry(activation) || IsFilteredInventoryEntry(model.AppEntry{DisplayName: "My Activation Tool", ExeName: "Activation.exe"}) ||
		IsFilteredNoiseEntry("微信", "WeChatWin.exe") || IsFilteredNoiseEntry("微信开发者工具", "微信开发者工具.exe") {
		t.Fatal("helper or installer recognition ignored the product evidence")
	}
	registry := model.AppEntry{
		DisplayName: "看图王 - 2345", PEProductName: "2345看图王", Publisher: "2345移动科技", Version: "v13.7", ExeName: "2345PicViewer.exe",
		InstallPath: `%PROGRAMFILES%\2345Pic`, DiscoverySource: "registry",
	}
	background := registry
	background.DisplayName, background.ExeName, background.Version, background.DiscoverySource = "2345看图王", "2345PdfEditor.exe", "13.7.0.0", "muicache"
	if !IsDuplicateSnapshotEntry(registry, background) {
		t.Fatal("snapshot components at the same install location were retained as duplicate apps")
	}
	background.InstallPath = `D:\Other\2345Pic`
	if IsDuplicateSnapshotEntry(registry, background) {
		t.Fatal("independent install locations were merged")
	}
}

func TestSnapshotLauncherAliasesRequireOwnershipEvidence(t *testing.T) {
	main := model.AppEntry{
		DisplayName: "迅雷", ExeName: "Thunder.exe", SignerSubject: "Xunlei Ltd.",
		Version: "25.1.40.1705", DiscoverySource: "registry", InstallPath: `%PROGRAMFILES%\Thunder`,
	}
	launcher := main
	launcher.ExeName, launcher.Version, launcher.DiscoverySource = "ThunderStart.exe", "25.0.0.1", "shortcut"
	launcher.InstallPath = `%PROGRAMFILES%\Thunder\Program`
	if !IsDuplicateSnapshotEntry(main, launcher) {
		t.Fatal("signed launcher in a corroborated location was kept as a separate product")
	}
	launcher.InstallPath = ""
	if IsDuplicateSnapshotEntry(main, launcher) {
		t.Fatal("names and signer alone collapsed an old inventory")
	}
}

func TestSnapshotSoftwareMarketNeedsMatchingQQPCInstallation(t *testing.T) {
	main := model.AppEntry{
		DisplayName: "腾讯电脑管家", Version: "18.3.31385.210", ExeName: "QQPCTray.exe", PEProductName: "腾讯电脑管家",
		Publisher: "腾讯科技(深圳)有限公司", SignerSubject: "Tencent Technology (Shenzhen) Company Limited",
		DiscoverySource: "registry", InstallPath: `D:\Software\QQPCMgr\18.3.31385.210`,
	}
	launcher := main
	launcher.DisplayName, launcher.ExeName, launcher.PEProductName = "软件市场", "QQPCSoftMgr.exe", "软件市场-启动器"
	launcher.Publisher, launcher.DiscoverySource = "Tencent", "shortcut"
	if !IsDuplicateSnapshotEntry(main, launcher) || !IsDuplicateSnapshotEntry(launcher, main) {
		t.Fatal("the evidenced launcher was not associated with its registered product")
	}
	for _, installPath := range []string{"", `E:\Software\QQPCMgr\18.3.31385.210`} {
		launcher.InstallPath = installPath
		if IsDuplicateSnapshotEntry(main, launcher) {
			t.Fatal("a separate or unknown install location was merged into the registered product")
		}
	}
}

func TestSnapshotIdleRequiresMatchingPythonInstallation(t *testing.T) {
	main := model.AppEntry{
		DisplayName: "Python 3.15.1 (64-bit)", Version: "3.15.1", ExeName: "python.exe", PEProductName: "Python",
		Publisher: "Python Software Foundation", SignerSubject: "Python Software Foundation",
		DiscoverySource: "registry", InstallPath: `D:\Programme\Python315`,
	}
	idle := main
	idle.DisplayName, idle.ExeName, idle.DiscoverySource = "IDLE (Python 3.15 64-bit)", "pythonw.exe", "shortcut"
	if !IsDuplicateSnapshotEntry(main, idle) || !IsDuplicateSnapshotEntry(idle, main) {
		t.Fatal("the bundled IDLE shortcut in the same Python installation was not recognized")
	}
	for _, edit := range []func(*model.AppEntry){
		func(a *model.AppEntry) { a.DisplayName = "IDLE (Python 3.14 64-bit)" },
		func(a *model.AppEntry) { a.DisplayName = "Other Python Tool" },
		func(a *model.AppEntry) { a.InstallPath = `E:\Separate\Python315` },
		func(a *model.AppEntry) { a.InstallPath = "" },
	} {
		other := idle
		edit(&other)
		if IsDuplicateSnapshotEntry(main, other) {
			t.Fatalf("an independent Python-based application was suppressed: %+v", other)
		}
	}
}

func TestFilterCorroboratedWindowsComponents(t *testing.T) {
	for _, tc := range []struct {
		name, exe, publisher, product string
		want                          bool
	}{
		{"Microsoft Visual Studio 2010 Tools for Office Runtime (x64)语言包 - 简体中文", "msiexec.exe", "Microsoft Corporation", "Windows Installer - Unicode", true},
		{"Another App", "msiexec.exe", "Example Vendor", "Windows Installer - Unicode", false},
		{"Internet Explorer", "iexplore.exe", "Microsoft Corporation", "Internet Explorer", true},
		{"Internet Explorer", "installer.exe", "Microsoft Corporation", "Internet Explorer", false},
		{"SageThumbs 2.0.0.23", "repair.exe", "Cherubic Software", "SageThumbs Repair Utility", true},
		{"Repair Manager", "repair.exe", "Example Vendor", "Repair Manager", false},
		{"SageThumbs 2.0.0.23", "SageThumbs.exe", "Cherubic Software", "SageThumbs", false},
		{"Autodesk 保存到 Web 和 Mobile", "AcQMod.exe", "Autodesk", "AutoCAD Activity Insights", true},
		{"AutoCAD Activity Insights", "AcQMod.exe", "Autodesk, Inc.", "AutoCAD Activity Insights", true},
		{"Autodesk AutoCAD 2024 - 简体中文 (Simplified Chinese)", "AcQMod.exe", "Autodesk, Inc.", "AutoCAD Activity Insights", false},
		{"Autodesk AutoCAD 2024 - 简体中文 (Simplified Chinese)", "acad.exe", "Autodesk, Inc.", "AutoCAD", false},
		{"BaiduNetdiskUnite", "BaiduNetdiskUnite.exe", "Baidu.com, Inc.", "BaiduNetdiskUnite", true},
		{"百度网盘", "BaiduNetdisk.exe", "Baidu.com, Inc.", "BaiduYunGuanjia Application", false},
		{"百度网盘AI修图", "NetdiskAIPhoto.exe", "Baidu.com, Inc.", "NetdiskAIPhoto", false},
		{"Rhino 6 安全模式", "Rhino.exe", "Robert McNeel & Associates", "Rhinoceros", false},
		{"Wacom 数位板属性", "Professional_CPL.exe", "Wacom Co. Ltd.", "Wacom Technology, Corp. Control Panel", true},
		{"Wacom Center", "WacomCenterUI.exe", "WacomCenterUI", "WacomCenterUI", false},
	} {
		t.Run(tc.name+"/"+tc.exe, func(t *testing.T) {
			app := model.AppEntry{DisplayName: tc.name, ExeName: tc.exe, Publisher: tc.publisher, PEProductName: tc.product}
			if got := IsFilteredInventoryEntry(app); got != tc.want {
				t.Errorf("IsFilteredInventoryEntry(%+v) = %t, want %t", app, got, tc.want)
			}
		})
	}
}

func TestNormalizeLegacyInventoryEntryPreservesIndependentMainProducts(t *testing.T) {
	autocad := model.AppEntry{
		AppID: "autodesk.autocad", DisplayName: "Autodesk AutoCAD 2024 - 简体中文 (Simplified Chinese)", Version: "24.3.171.0",
		Publisher: "Autodesk, Inc.", ExeName: "AcQMod.exe", PEProductName: "AutoCAD Activity Insights",
		SignerSubject: "Autodesk", InstallKind: model.InstallKindInstaller, DiscoverySource: "registry",
	}
	main := NormalizeLegacyInventoryEntry(autocad)
	if main.ExeName != "" || main.PEProductName != "" || main.SignerSubject != "" ||
		main.AppID != autocad.AppID || main.Version != autocad.Version || main.DisplayName != autocad.DisplayName {
		t.Fatalf("incorrect AutoCAD main record: %+v", main)
	}
	launcher := model.AppEntry{
		DisplayName: "AutoCAD", Version: "24.3.171.0.0", Publisher: "Autodesk", ExeName: "aclauncher.exe",
		PEProductName: "AutoCAD", SignerSubject: "Autodesk", DiscoverySource: "muicache",
	}
	if !IsDuplicateSnapshotEntry(autocad, launcher) || !IsDuplicateSnapshotEntry(launcher, autocad) {
		t.Fatal("the corroborated AutoCAD launcher was kept as an independent product")
	}
	shared, sharedLauncher := autocad, launcher
	shared.DiscoverySource, sharedLauncher.DiscoverySource = "", ""
	if !IsDuplicateSnapshotEntry(shared, sharedLauncher) {
		t.Fatal("the corroborated AutoCAD launcher could not be recognized after sharing")
	}
	launcher.Version = "24.2.171.0"
	if IsDuplicateSnapshotEntry(autocad, launcher) {
		t.Fatal("an independent AutoCAD version was discarded")
	}
	launcher.Version, launcher.ExeName = "24.3.171.0", "acad.exe"
	if IsDuplicateSnapshotEntry(autocad, launcher) {
		t.Fatal("a separate main executable was treated as a shared launcher")
	}
	launcher.ExeName, launcher.SignerSubject = "aclauncher.exe", ""
	if IsDuplicateSnapshotEntry(autocad, launcher) {
		t.Fatal("a launcher without corroborating signer metadata was discarded")
	}

	rhino := model.AppEntry{
		AppID: "rhino.old-shortcut", DisplayName: "Rhino 6 安全模式", Version: "7.1.20299.23101",
		Publisher: "Robert McNeel & Associates", ExeName: "Rhino.exe", PEProductName: "Rhinoceros",
	}
	got := NormalizeLegacyInventoryEntry(rhino)
	if got.DisplayName != "Rhino" || got.ExeName != rhino.ExeName || got.Version != rhino.Version || got.AppID != rhino.AppID {
		t.Fatalf("the valid Rhino entry was lost or assigned a shortcut version: %+v", got)
	}
	rhino.CustomLocked = true
	if got := NormalizeLegacyInventoryEntry(rhino); got.DisplayName != rhino.DisplayName {
		t.Fatalf("locked Rhino entry changed: %+v", got)
	}
}
