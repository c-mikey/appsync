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
	var src model.SourceInfo
	if !ApplyKnownOfficialSource("Sip", &src) || src.GitHubRepo != "joeseesun/sip" {
		t.Fatalf("expected Sip -> joeseesun/sip, got %+v", src)
	}
	var rar model.SourceInfo
	if !ApplyKnownOfficialSource("WinRAR 5.21 (64 位)", &rar) || rar.WingetID != "RARLab.WinRAR" {
		t.Fatalf("expected WinRAR -> RARLab.WinRAR, got %+v", rar)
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
	} {
		if !IsFilteredNoiseEntry(tc[0], tc[1]) {
			t.Errorf("old inventory still contains %q", tc[0])
		}
	}
	if IsFilteredNoiseEntry("豆包", "Doubao.exe") || IsFilteredNoiseEntry("Git", "git.exe") || IsFilteredNoiseEntry("豆包输入法", "") {
		t.Fatal("an independently installed app was treated as noise")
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
