package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/appsync-project/appsync/internal/selfupdate"
)

func TestReleaseDataDirIndependentOfWorkingDirectory(t *testing.T) {
	project := t.TempDir()
	src := filepath.Join(project, "src")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "go.mod"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	original := selfupdate.CurrentVersion
	t.Cleanup(func() { selfupdate.CurrentVersion = original })
	selfupdate.CurrentVersion = "v0.5.2"
	t.Chdir(t.TempDir())
	want := resolveLocalDataDir()
	if runtime.GOOS == "windows" {
		exe, err := os.Executable()
		if err != nil || want != filepath.Join(filepath.Dir(exe), "data") {
			t.Fatalf("unexpected portable location %q: %v", want, err)
		}
	}
	for _, cwd := range []string{src, project} {
		t.Chdir(cwd)
		selfupdate.CurrentVersion = "v0.5.2"
		if got := resolveLocalDataDir(); got != want {
			t.Errorf("packaged app switched data directories: %s", got)
		}
		selfupdate.CurrentVersion = "0.1.0"
		if got := resolveLocalDataDir(); got != filepath.Join(project, ".localdata") {
			t.Errorf("lost development data directory: %s", got)
		}
	}
}

func TestUpdateWebviewProfileOnlyForPendingCleanup(t *testing.T) {
	root := t.TempDir()
	exe, data := filepath.Join(root, "AppSync.exe"), filepath.Join(root, "data")
	roaming := filepath.Join(root, "roaming")
	t.Setenv("APPDATA", roaming)
	if got := updateWebviewPath(exe, data, "v0.5.2"); got != filepath.Join(data, "webview") {
		t.Fatalf("new portable profile outside data: %s", got)
	}
	if err := os.MkdirAll(filepath.Join(roaming, filepath.Base(exe), "EBWebView"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := updateWebviewPath(exe, data, "v0.4.3"); got != "" {
		t.Fatalf("normal launch lost default profile: %s", got)
	}
	if err := os.WriteFile(exe+".old", []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	got := updateWebviewPath(exe, data, "v0.4.3")
	if got != filepath.Join(data, "update-webview", "v0.4.3") || got == updateWebviewPath(exe, data, "v0.4.4") {
		t.Fatalf("expected a distinct recovery profile under the application data directory, got %q", got)
	}
	if err := os.Remove(exe + ".old"); err != nil {
		t.Fatal(err)
	}
	if got := updateWebviewPath(exe, data, "v0.4.3"); got != "" {
		t.Fatalf("normal startup should return to the original profile: %q", got)
	}
	if err := os.MkdirAll(filepath.Join(data, "webview"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := updateWebviewPath(exe, data, "v0.5.2"); got != filepath.Join(data, "webview") {
		t.Fatalf("existing portable profile lost preference to unrelated roaming data: %s", got)
	}
}

func TestRenamedReleaseReopensItsExistingWebViewProfile(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	exe := filepath.Join(root, "AppSync.exe")
	roaming := filepath.Join(root, "roaming")
	t.Setenv("APPDATA", roaming)
	const original = "AppSync-v0.4.0-windows-amd64.exe"
	profile := filepath.Join(roaming, original)
	for _, dir := range []string{data, filepath.Join(profile, "EBWebView"), filepath.Join(root, "other", "EBWebView")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(data, "webview-origin.txt")
	for _, tc := range []struct{ value, want string }{
		{original, profile},
		{"../other", filepath.Join(data, "webview")},
	} {
		if err := os.WriteFile(marker, []byte(tc.value), 0600); err != nil {
			t.Fatal(err)
		}
		if got := updateWebviewPath(exe, data, "v0.5.9"); got != tc.want {
			t.Errorf("profile for %q = %q, want %q", tc.value, got, tc.want)
		}
	}
}
