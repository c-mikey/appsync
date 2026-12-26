package scanner

import (
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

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
