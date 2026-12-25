package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateWebviewProfileOnlyForPendingCleanup(t *testing.T) {
	root := t.TempDir()
	exe, data := filepath.Join(root, "AppSync.exe"), filepath.Join(root, "data")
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
}
