package appfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const oldRelease = "AppSync-v0.4.0-windows-amd64.exe"

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("unexpected contents at %s: %q, %v", path, data, err)
	}
}

func TestKeepUserNamesAndCurrentDownloads(t *testing.T) {
	for _, name := range []string{"AppSync.exe", "我的软件.exe", "AppSync-v0.4.0-windows-amd64 (1).exe",
		"AppSync-v0.4.0-custom-windows-amd64.exe", "AppSync-v0.5.9-windows-amd64.exe", "AppSync-v0.6.0-windows-amd64.exe"} {
		path := filepath.Join(t.TempDir(), name)
		writeFixture(t, path, "mine")
		if err := NormalizeAfterUpdate(path, "v0.5.9"); err != nil {
			t.Fatal(err)
		}
		checkFile(t, path, "mine")
	}
}

func TestMigrationProtectsOtherCopiesAndRecoveryFiles(t *testing.T) {
	for _, name := range []string{"AppSync.exe", "AppSync.exe.old", "AppSync.exe.update-pending"} {
		dir := t.TempDir()
		old, other := filepath.Join(dir, oldRelease), filepath.Join(dir, name)
		writeFixture(t, old, "active")
		writeFixture(t, other, "other")
		got, err := migrate(old, func(string, string) error { t.Fatal("touched references"); return nil })
		if got != old || !errors.Is(err, os.ErrExist) {
			t.Fatalf("unexpected rename %s: %v", got, err)
		}
		checkFile(t, old, "active")
		checkFile(t, other, "other")
	}
}

func TestRenameKeepsWebViewAndRestoresOnReferenceFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "软件 & 同步")
		data, roaming := filepath.Join(dir, "data"), filepath.Join(dir, "roaming")
		old, next := filepath.Join(dir, oldRelease), filepath.Join(dir, "AppSync.exe")
		profile := filepath.Join(roaming, oldRelease)
		t.Setenv("APPDATA", roaming)
		writeFixture(t, old, "verified")
		writeFixture(t, filepath.Join(data, "config.json"), "settings")
		writeFixture(t, filepath.Join(profile, "EBWebView", "prefs"), "theme")
		fault := errors.New("registration failed")
		got, err := migrate(old, func(from, to string) error {
			if from != old || to != next {
				t.Fatal(from, to)
			}
			checkFile(t, to, "verified")
			if fail {
				return fault
			}
			return nil
		})
		if fail {
			if got != old || !errors.Is(err, fault) || LegacyProfile(data) != "" {
				t.Fatalf("failed rollback: %s %v", got, err)
			}
			if _, err := os.Lstat(next); !os.IsNotExist(err) {
				t.Fatal("second copy left behind")
			}
		} else if err != nil || got != next || LegacyProfile(data) != profile {
			t.Fatalf("failed migration: %s %v", got, err)
		}
		checkFile(t, got, "verified")
		checkFile(t, filepath.Join(data, "config.json"), "settings")
		checkFile(t, filepath.Join(profile, "EBWebView", "prefs"), "theme")
	}
}
