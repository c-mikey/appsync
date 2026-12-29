package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestWindowsPortableInstallRefusesUnsupportedDestination(t *testing.T) {
	job, _, root := testPortableDeployment(t)
	profile := filepath.Join(root, "Profile")
	t.Setenv("USERPROFILE", profile)
	archive := makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("new")})
	for _, fixture := range []struct{ folder, reason string }{
		{"Downloads", "扫描器会跳过"},
		{"Documents", "个人目录保护"},
		{"Program Files", "用于安装版软件"},
	} {
		t.Run(fixture.folder, func(t *testing.T) {
			job.root = filepath.Join(profile, fixture.folder, "Portable")
			result := job.installArchive("lan_peer", archive)
			if result.status != StatusFailed || !strings.Contains(result.message, fixture.reason) {
				t.Fatalf("unexpected deployment outcome: %+v", result)
			}
			if _, err := os.Lstat(job.root); !os.IsNotExist(err) {
				t.Fatalf("installation touched the rejected directory: %v", err)
			}
		})
	}
}

func TestWindowsPortableUpdateStopsAfterLocalChange(t *testing.T) {
	job, dest, root := testPortableDeployment(t)
	archive := makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("new")})
	changed := false
	job.refreshBeforeApply = func(context.Context) error {
		changed = true
		return nil
	}
	job.authorize = func(context.Context, model.AppEntry) error {
		if changed {
			return errors.New("version changed")
		}
		return nil
	}
	result := job.installArchive("lan_peer", archive)
	if result.status != StatusUnverified || !strings.Contains(result.message, "version changed") {
		t.Fatalf("stale installation accepted: %+v", result)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("target written before validation: %v", err)
	}
}

func TestWindowsPortableBackupRetainsNamedStreams(t *testing.T) {
	job, dest, root := testPortableDeployment(t)
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dest, "Sip.exe"), testExecutable("old"))
	writeFixture(t, filepath.Join(dest, "settings.json"), []byte("{}"))
	if err := os.WriteFile(filepath.Join(dest, "settings.json:annotations"), []byte("private note"), 0o600); err != nil {
		t.Skipf("filesystem does not support named streams: %v", err)
	}
	job.targetDir = dest
	archive := makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("new")})
	pending := job.installArchive("lan_peer", archive)
	backup := testPortableBackup(t, root)
	done := job.verifyInstallation(pending, func(context.Context, model.AppEntry, *InstallTask) error { return nil })
	if done.status != StatusDone || !strings.Contains(done.message, backup) {
		t.Fatalf("recovery path missing: %+v", done)
	}
	assertPortableContents(t, filepath.Join(backup, "settings.json:annotations"), "private note")
}

func TestWindowsPortableUpgradePreservesKnownAndUnknownUserData(t *testing.T) {
	job, dest, root := testPortableDeployment(t)
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dest, "Sip.exe"), testExecutable("old"))
	writeFixture(t, filepath.Join(dest, "bookmarks.json"), []byte("my bookmarks"))
	writeFixture(t, filepath.Join(dest, "notes.json"), []byte("my notes"))
	writeFixture(t, filepath.Join(dest, "unchanged"), []byte("same"))
	archive := makeZIP(t, root, map[string][]byte{
		"Sip.exe":        testExecutable("new"),
		"bookmarks.json": []byte("default bookmarks"),
		"notes.json":     []byte("default notes"),
		"unchanged":      []byte("same"),
	})
	job.targetDir = dest
	pending := job.installArchive("lan_peer", archive)
	backup := testPortableBackup(t, root)
	done := job.verifyInstallation(pending, func(context.Context, model.AppEntry, *InstallTask) error {
		assertPortableContents(t, filepath.Join(backup, "notes.json"), "my notes")
		assertPortableContents(t, filepath.Join(dest, "bookmarks.json"), "my bookmarks")
		return nil
	})
	if done.status != StatusDone || !strings.Contains(done.message, backup) {
		t.Fatalf("expected a verified upgrade with a recovery location: %+v", done)
	}
	assertPortableContents(t, filepath.Join(dest, "notes.json"), "default notes")
	assertPortableContents(t, filepath.Join(backup, "notes.json"), "my notes")
}

func TestWindowsPortableBackupSurvivesUnverifiedDeployment(t *testing.T) {
	for _, state := range []string{"verified", "failed", "unavailable", "cancelled before", "cancelled during", "late user data"} {
		t.Run(state, func(t *testing.T) {
			job, dest, root := testPortableDeployment(t)
			if err := os.Mkdir(dest, 0o700); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(dest, "Sip.exe"), testExecutable("old"))
			writeFixture(t, filepath.Join(dest, "settings.json"), []byte("saved settings"))
			archive := makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("new")})
			job.targetDir = dest
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			job.ctx = ctx
			pending := job.installArchive("lan_peer", archive)
			backup := testPortableBackup(t, root)
			verify := func(context.Context, model.AppEntry, *InstallTask) error {
				assertPortableContents(t, filepath.Join(backup, "settings.json"), "saved settings")
				if state == "failed" {
					return errors.New("verification failed")
				}
				if state == "cancelled during" {
					cancel()
				}
				if state == "late user data" {
					writeFixture(t, filepath.Join(backup, "settings.json"), []byte("newly saved settings"))
				}
				return nil
			}
			if state == "unavailable" {
				verify = nil
			}
			if state == "cancelled before" {
				cancel()
			}
			result := job.verifyInstallation(pending, verify)
			if state == "verified" {
				if result.status != StatusDone {
					t.Fatalf("expected verified success: %+v", result)
				}
				if _, err := os.Stat(backup); !os.IsNotExist(err) {
					t.Fatalf("unnecessary backup left after verification: %v", err)
				}
			} else if state == "late user data" {
				if result.status != StatusDone || !strings.Contains(result.message, backup) {
					t.Fatalf("changes discovered after the swap lost their recovery location: %+v", result)
				}
				assertPortableContents(t, filepath.Join(backup, "settings.json"), "newly saved settings")
			} else {
				if result.status != StatusUnverified || !strings.Contains(result.message, backup) {
					t.Fatalf("unverified upgrade lost its recovery location: %+v", result)
				}
				assertPortableContents(t, filepath.Join(backup, "settings.json"), "saved settings")
			}
			assertPortableContents(t, filepath.Join(dest, "settings.json"), "saved settings")
		})
	}
}

func TestWindowsPortableReceiptDistinguishesReleasedAndModifiedFiles(t *testing.T) {
	for _, modified := range []bool{false, true} {
		name := "released file"
		if modified {
			name = "modified file"
		}
		t.Run(name, func(t *testing.T) {
			job, dest, root := testPortableDeployment(t)
			archive := makeZIP(t, root, map[string][]byte{
				"Sip.exe":                testExecutable("old"),
				"theme.css":              []byte("released"),
				".appsync-portable.json": []byte("untrusted archive marker"),
				"original-only.dat":      []byte("original"),
			})
			const repo = "qa/sip"
			job.version = "1.0"
			job.githubPackage.Repository = repo
			verify := func(context.Context, model.AppEntry, *InstallTask) error { return nil }
			installed := job.verifyInstallation(job.installArchive("github_release", archive), verify)
			if installed.status != StatusDone {
				t.Fatalf("test portable install failed: %+v", installed)
			}
			assertPortableContents(t, filepath.Join(dest, ".appsync-portable.json"), "{\"entry\":\"Sip.exe\"}\n")
			if path := portableReceiptPath(dest, dest); path != "" {
				t.Fatalf("receipt would be saved inside the portable application: %s", path)
			}
			path := portableReceiptPath(job.manager.downloadRoot, dest)
			if receipt := readPortableReceipt(path, repo, "1.0"); receipt == nil {
				t.Fatal("verified installation did not record its original package files")
			}
			if modified {
				writeFixture(t, filepath.Join(dest, "theme.css"), []byte("my theme"))
			}
			next := makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("new"), "theme.css": []byte("new default")})
			job.app.Version = "1.0"
			job.version = "2.0"
			job.targetDir = dest
			pending := job.installArchive("github_release", next)
			backup := testPortableBackup(t, root)
			done := job.verifyInstallation(pending, verify)
			if done.status != StatusDone {
				t.Fatalf("test portable upgrade failed: %+v", done)
			}
			if modified {
				if !strings.Contains(done.message, backup) {
					t.Fatalf("modified file has no recovery location: %+v", done)
				}
				assertPortableContents(t, filepath.Join(backup, "theme.css"), "my theme")
			} else if _, err := os.Stat(backup); !os.IsNotExist(err) {
				t.Fatalf("known package file forced an unnecessary backup: %v", err)
			}
			assertPortableContents(t, filepath.Join(dest, "theme.css"), "new default")
			assertPortableContents(t, filepath.Join(dest, "original-only.dat"), "original")
		})
	}
}

func testPortableDeployment(t *testing.T) (installJob, string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data", "portable-apps")
	dest := filepath.Join(root, "Sip")
	downloads := filepath.Join(root, "downloads")
	if err := os.MkdirAll(downloads, 0o700); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(downloads)
	manager.state.Tasks = make([]InstallTask, 1)
	return installJob{ctx: t.Context(), manager: manager, root: root, app: model.AppEntry{
		DisplayName: "Sip", ExeName: "Sip.exe",
	}}, dest, root
}

func testPortableBackup(t *testing.T, root string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, ".appsync-stage-backup-*", "Sip"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("expected one old directory before verification: %v (%v)", paths, err)
	}
	return paths[0]
}

func assertPortableContents(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("unexpected file contents at %s: %q (%v)", filepath.Base(path), got, err)
	}
}
