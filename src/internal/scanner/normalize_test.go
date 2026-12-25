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
