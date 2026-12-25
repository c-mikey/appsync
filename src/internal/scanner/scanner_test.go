//go:build windows

package scanner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/appsync-project/appsync/internal/model"
)

func TestDiscoveryIdentityDoesNotDeduplicateByNameAlone(t *testing.T) {
	first := model.AppEntry{AppID: "owner.editor", DisplayName: "Editor 1.1", Publisher: "Example Publisher", Version: "1.1", ExeName: "editor.exe", DiscoverySource: "registry"}
	second := model.AppEntry{AppID: "owner.editor", DisplayName: "Editor 2.0", Publisher: "Example Publisher", Version: "2.0", ExeName: "editor.exe", DiscoverySource: "registry"}
	firstMeta := LocalAppMeta{RawInstallDir: `D:\Programs\Editor1`, RawExePath: `D:\Programs\Editor1\editor.exe`}
	secondMeta := LocalAppMeta{RawInstallDir: `D:\Programs\Editor2`, RawExePath: `D:\Programs\Editor2\editor.exe`}
	if sameDiscoveredApp(first, second, firstMeta, secondMeta) {
		t.Fatal("two installed editions fell into the same inventory entry")
	}
	second.DiscoverySource = "shortcut"
	if !sameDiscoveredApp(first, second, firstMeta, firstMeta) || prefersCandidate(second, first) {
		t.Fatal("the same executable should merge while retaining registry metadata")
	}
}

func TestDetectAppUpdaterPedigreeNSH(t *testing.T) {
	tmp := t.TempDir()
	exe := filepath.Join(tmp, "Sip.exe")
	_ = os.WriteFile(exe, []byte("stub"), 0o644)
	nshDir := filepath.Join(tmp, "nsh", "assets")
	if err := os.MkdirAll(nshDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"id":"ai.qiaomu.sip","version":"0.4.7","name":"Sip","github":"joeseesun/sip","channels":{"beta":"https://github.com/joeseesun/sip/releases/download/beta/latest.json"}}`
	if err := os.WriteFile(filepath.Join(nshDir, "nsh-updater.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got := DetectAppUpdaterPedigree(exe)
	if got == nil || got.GitHubRepo != "joeseesun/sip" {
		t.Fatalf("expected github repo joeseesun/sip, got %+v", got)
	}
}

func TestUninstallerAndHelperFiltering(t *testing.T) {
	shouldFilter := [][2]string{
		{`C:\Program Files (x86)\Tencent\TIM\TIMUninst.exe`, "卸载TIM"},
		{`D:\Dev\微信web开发者工具\Uninstall.exe`, "卸载微信开发者工具"},
		{`C:\Program Files\Tencent\WeChat\WeChatUpdate.exe`, "WeChatUpdate"},
		{`C:\Users\u\AppData\Roaming\Tencent\WeChat\XPlugin\WeChatAppEx.exe`, "WeChatAppEx x64"},
		{`C:\Program Files\Foo\CrashReporter.exe`, "CrashReporter"},
		{`C:\Program Files\Foo\foo.exe`, "Uninstall Foo"},
	}
	for _, tc := range shouldFilter {
		if !isUninstallerOrHelper(tc[0], tc[1]) {
			t.Errorf("expected helper/uninstaller to be filtered: exe=%q name=%q", tc[0], tc[1])
		}
	}

	shouldKeep := [][2]string{
		{`C:\Program Files (x86)\Tencent\TIM\Bin\TIM.exe`, "TIM"},
		{`C:\Program Files\Tencent\WeChat\WeChat.exe`, "微信"},
		{`D:\Tools\Geek\geek.exe`, "Geek Uninstaller"},
		{`C:\Program Files\WinRAR\WinRAR.exe`, "WinRAR 5.21 (64 位)"},
		{`D:\Tools\Obsidian\Obsidian.exe`, "Obsidian"},
	}
	for _, tc := range shouldKeep {
		if isUninstallerOrHelper(tc[0], tc[1]) {
			t.Errorf("expected real app NOT to be filtered: exe=%q name=%q", tc[0], tc[1])
		}
	}
}

func TestBuildAppIDChineseUTF8(t *testing.T) {
	id := buildAppID("爱思助手8 (32位)", "深圳市为爱普信息技术有限公司", model.SourceInfo{})
	if !utf8.ValidString(id) {
		t.Fatalf("buildAppID produced invalid UTF-8: %x", id)
	}
	if strings.ContainsRune(id, '\uFFFD') {
		t.Fatalf("buildAppID contains replacement char: %q", id)
	}
	raw, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip string
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip != id {
		t.Fatalf("JSON round-trip altered appId: %q != %q", roundTrip, id)
	}
}

func TestSanitizePath(t *testing.T) {
	got := SanitizePath(`C:\Program Files\Git`)
	if !strings.Contains(got, "Git") {
		t.Fatalf("unexpected sanitized path: %s", got)
	}
}

func TestExtractAppIconsBatch(t *testing.T) {
	notepad := filepath.Join(os.Getenv("SystemRoot"), "notepad.exe")
	if _, err := os.Stat(notepad); err != nil {
		t.Skip("notepad.exe not present")
	}
	cacheDir := t.TempDir()
	metaMap := map[string]LocalAppMeta{
		"test-notepad": {
			RawExePath: notepad,
		},
	}
	got := ExtractAppIconsBatch(context.Background(), cacheDir, metaMap)
	dataURL, ok := got["test-notepad"]
	if !ok || !strings.HasPrefix(dataURL, "data:image/png;base64,") {
		t.Fatalf("expected PNG data URL for notepad.exe, got: %q", dataURL)
	}
	// 第二次调用应直接命中磁盘缓存
	gotCached := ExtractAppIconsBatch(context.Background(), cacheDir, metaMap)
	if gotCached["test-notepad"] != dataURL {
		t.Fatalf("expected cached icon to match extracted icon")
	}
}

func TestScanLocalMachineLiveReadOnly(t *testing.T) {
	res := ScanLocalMachine(context.Background(), "test-pc", "Test PC", nil)
	if res.Summary.TotalFound == 0 {
		t.Fatalf("expected at least 1 app discovered on Windows machine")
	}
	t.Logf("Live Go scan finished in %dms: total=%d, used=%d, tier1=%d, tier2=%d, tier3=%d",
		res.Summary.DurationMs,
		res.Summary.TotalFound,
		res.Summary.ActuallyUsed,
		res.Summary.Tier1ExactCount,
		res.Summary.Tier2CluesCount,
		res.Summary.Tier3Count,
	)
}
