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

func TestMacBundleReplacementKeepsOriginalUntilVerification(t *testing.T) {
	const relativeExecutable = "Contents/MacOS/Fixture"
	for _, scenario := range []struct {
		name       string
		verifyErr  error
		cancel     bool
		wantStatus TaskStatus
	}{
		{name: "verified", wantStatus: StatusDone},
		{name: "unverified", verifyErr: errors.New("版本尚未核验"), wantStatus: StatusUnverified},
		{name: "cancelled during verification", cancel: true, wantStatus: StatusUnverified},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			dest := filepath.Join(root, "Fixture.app")
			writeMacBundleFixture(t, filepath.Join(source, "Fixture.app"), "new")
			writeMacBundleFixture(t, dest, "original")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mgr := NewManager(root)
			mgr.state.Tasks = []InstallTask{{}}
			job := installJob{ctx: ctx, manager: mgr, targetDir: dest, app: model.AppEntry{ExeName: "Fixture.app"}}
			staged := job.installMacBundle(source, false)
			if !staged.needsVerification {
				t.Fatalf("replacement did not reach verification: %+v", staged)
			}
			backups, err := filepath.Glob(filepath.Join(root, ".appsync-stage-backup-*", "Fixture.app"))
			if err != nil || len(backups) != 1 {
				t.Fatalf("original must still be available before verification: %v (%v)", backups, err)
			}
			oldEntry := filepath.Join(backups[0], relativeExecutable)
			if data, err := os.ReadFile(oldEntry); err != nil || string(data) != "original" {
				t.Fatalf("original content missing from backup: %q (%v)", data, err)
			}
			final := job.verifyInstallation(staged, func(context.Context, model.AppEntry, *InstallTask) error {
				if scenario.cancel {
					cancel()
				}
				return scenario.verifyErr
			})
			if final.status != scenario.wantStatus {
				t.Fatalf("unexpected status: %+v", final)
			}
			if data, err := os.ReadFile(filepath.Join(dest, relativeExecutable)); err != nil || string(data) != "new" {
				t.Fatalf("new content missing from destination: %q (%v)", data, err)
			}
			if scenario.wantStatus == StatusDone {
				if _, err := os.Stat(backups[0]); !os.IsNotExist(err) {
					t.Fatalf("verified original should be cleaned up: %v", err)
				}
				return
			}
			if data, err := os.ReadFile(oldEntry); err != nil || string(data) != "original" || !strings.Contains(final.message, backups[0]) {
				t.Fatalf("unverified result lost original or recovery path: %q (%v), %+v", data, err, final)
			}
		})
	}
}

func writeMacBundleFixture(t *testing.T, bundle, executable string) {
	t.Helper()
	const plist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>test.appsync.fixture</string>
  <key>CFBundleExecutable</key><string>Fixture</string>
</dict></plist>`
	bin := filepath.Join(bundle, "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "Fixture"), []byte(executable), 0o700); err != nil {
		t.Fatal(err)
	}
}
