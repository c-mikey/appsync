//go:build windows

package watcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSameNameNeverPromotesDownloadOrClipboardToSoftwareSource(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	const url = "https://pan.baidu.com/s/1abcDEF234"
	e.RecordEvent(CapturedEvent{Kind: EventCloudLinkCaptured, ID: "a", AppName: "Snipaste", SourceURL: url, ShareCode: "ab12"})
	e.RecordEvent(CapturedEvent{Kind: EventDownloadDetected, ID: "b", AppName: "Snipaste", FileName: "Snipaste-2.8.9-x64.zip", SourceURL: url + "?pwd=ab12", ShareCode: "ab12"})
	for _, kind := range []EventKind{EventPortableExtracted, EventRegistryInstalled, EventManualEnrolled} {
		e.RecordEvent(CapturedEvent{Kind: kind, AppName: "Snipaste", SourceURL: url, LinkedArchive: "Snipaste-2.8.9-x64.zip", ShareCode: "ab12"})
	}
	saved := NewEngine(dir).GetStatus().RecentEvents
	if len(saved) != 5 || saved[4].ShareCode != "ab12" || saved[3].ShareCode != "" || saved[3].SourceURL != url {
		t.Fatalf("unexpected isolated records: %+v", saved)
	}
	for _, ev := range saved[:3] {
		if ev.SourceURL != "" || ev.ShareCode != "" || ev.LinkedArchive != "" {
			t.Fatalf("a file or directory name was treated as proof: %+v", ev)
		}
	}
	if _, err := e.DismissEvent("a"); err != nil {
		t.Fatal(err)
	}
	if got := NewEngine(dir).GetStatus(); len(got.RecentEvents) != 4 {
		t.Fatal("deleted record returned after restart")
	}
}

func TestDownloadHistoryReappearanceAndMissingDrive(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Setup.exe")
	paths := []string{dir, dir}
	downloads := watchPaths(paths, false, nil, nil)
	calls := 0
	scan := func() {
		downloads = watchPaths(paths, false, downloads, func(path string) {
			if path != file {
				t.Fatalf("unexpected file %q", path)
			}
			calls++
		})
	}
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	scan()
	if calls != 0 {
		t.Fatal("tracked empty file")
	}
	if err := os.WriteFile(file, []byte("download"), 0600); err != nil {
		t.Fatal(err)
	}
	scan()
	scan()
	if calls != 1 {
		t.Fatalf("duplicate downloads: %d", calls)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	scan()
	if err := os.WriteFile(file, []byte("again"), 0600); err != nil {
		t.Fatal(err)
	}
	scan()
	if calls != 2 {
		t.Fatal("second download was missed")
	}
	missing := filepath.Join(dir, "offline")
	remembered := filepath.Join(missing, "a.exe")
	if !watchPaths([]string{missing}, false, map[string]bool{remembered: true}, nil)[remembered] {
		t.Fatal("lost missing directory baseline")
	}
}

func TestRecordDeletionFailsWithoutChangingVisibleList(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	e.RecordEvent(CapturedEvent{Kind: EventDownloadDetected, ID: "first"})
	e.RecordEvent(CapturedEvent{Kind: EventDownloadDetected, ID: "last"})
	e.eventsFile = dir // a directory cannot be replaced by the record file
	st, err := e.DismissEvent("last")
	if err == nil || st.StorageError == "" || st.TotalCaptured != 2 || st.RecentEvents[0].ID != "last" {
		t.Fatalf("bad failed deletion: %+v", st)
	}
	if got := NewEngine(dir).GetStatus().TotalCaptured; got != 2 {
		t.Fatal("lost previous history")
	}
}

func TestUnreadableHistoryIsPreserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "captured-events.json")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(dir)
	e.RecordEvent(CapturedEvent{Kind: EventDownloadDetected, ID: "pending"})
	if st := e.GetStatus(); st.StorageError == "" || st.TotalCaptured != 1 {
		t.Fatalf("no indication of volatile events: %+v", st)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "invalid" {
		t.Fatal("overwrote broken history")
	}
}

func TestCloudLinksDoNotCaptureOtherSecrets(t *testing.T) {
	const link = "https://pan.quark.cn/s/sample"
	if got := ParseCloudShareFromText(link + "?token=private&pwd=abcd"); got == nil || got.URL != link || got.ShareCode != "abcd" {
		t.Fatalf("wrong record: %+v", got)
	}
	for _, text := range []string{"密码: ab12 " + link, link + " 登录密码: ab12", link + "?pwd=anothersecret", link + " 提取码: ab12longerpwd"} {
		if got := ParseCloudShareFromText(text); got == nil || got.ShareCode != "" {
			t.Fatalf("saved unrelated data: %+v", got)
		}
	}
	for _, text := range []string{link + " https://another.test/?code=1234", "https://fakelanzouhost.com/example"} {
		if got := ParseCloudShareFromText(text); got != nil {
			t.Fatalf("saved ambiguous data: %+v", got)
		}
	}
}

func TestCloudShareParser(t *testing.T) {
	cases := []struct {
		text     string
		provider string
		code     string
	}{
		{"通过网盘分享的文件：链接: https://pan.baidu.com/s/1XyZ12345 提取码: k9m2 复制这段内容", "baidu", "k9m2"},
		{"https://pan.quark.cn/s/abcdef123456?pwd=8899", "quark", "8899"},
		{"123云盘：https://www.123pan.com/s/test-code 提取码：7a8b", "123pan", "7a8b"},
	}
	for _, tc := range cases {
		got := ParseCloudShareFromText(tc.text)
		if got == nil || got.Provider != tc.provider || got.ShareCode != tc.code {
			t.Fatalf("ParseCloudShareFromText(%q) got %+v, want provider=%s code=%s", tc.text, got, tc.provider, tc.code)
		}
	}

	// 普通非网盘文本必须被完全忽略（保护隐私）
	if got := ParseCloudShareFromText("普通聊天内容 mySecretPassword123 https://github.com/foo/bar"); got != nil {
		t.Fatalf("expected non-cloud text to be ignored, got %+v", got)
	}
}
