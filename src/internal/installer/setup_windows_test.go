package installer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

func TestWindowsInstallerWait(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "测试 & App.exe")
	build := exec.Command("go", "build", "-ldflags=-H=windowsgui", "-o", exe, "./testdata/setup_windows.go")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build installer fixture: %v %s", err, out)
	}
	for _, id := range []string{"ByteDance.Feishu", "Tencent.DeskGo"} {
		t.Run(id, func(t *testing.T) {
			dir := t.TempDir()
			setup := filepath.Join(dir, filepath.Base(exe))
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, setup, data)
			job, _, _ := testPortableDeployment(t)
			job.catalogPackage = CatalogPackage{ID: id, Scope: "user"}
			done := make(chan installResult, 1)
			go func() { done <- job.runInstaller("winget_manifest", setup) }()
			release := func(role string) { writeFixture(t, filepath.Join(dir, role+".release"), nil) }
			wait := func(marker string) {
				t.Helper()
				for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
					if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
						return
					}
				}
				t.Fatalf("missing %s", marker)
			}
			defer func() {
				release("setup")
				release("client")
				wait("client.exiting")
			}()
			stillWaiting := func() {
				t.Helper()
				select {
				case r := <-done:
					t.Fatalf("installer returned too early: %+v", r)
				case <-time.After(300 * time.Millisecond):
				}
			}
			wait("client.ready")
			stillWaiting()
			release("setup")
			wait("setup.exiting")
			if id != "ByteDance.Feishu" {
				stillWaiting()
				release("client")
			}
			select {
			case r := <-done:
				if !r.needsVerification || r.status != StatusUnverified {
					t.Fatalf("expected post-install verification: %+v", r)
				}
				r = job.verifyInstallation(r, func(context.Context, model.AppEntry, *InstallTask) error {
					return errors.New("version mismatch")
				})
				if r.status != StatusUnverified || !strings.Contains(r.message, "version mismatch") {
					t.Fatalf("unverified install accepted: %+v", r)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("still waiting for the running client after setup exited")
			}
		})
	}
	for _, tc := range []struct {
		id   string
		code int
		args string
		want TaskStatus
	}{
		{"ByteDance.Feishu", 1602, "", StatusCancelled},
		{"ByteDance.Feishu", 3010, "", StatusUnverified},
		{"ByteDance.Feishu", 42, "", StatusFailed},
		{"Alibaba.Quark", 0, "/CURRENTUSER", StatusUnverified},
	} {
		t.Setenv("APPSYNC_TEST_SETUP_CODE", strconv.Itoa(tc.code))
		t.Setenv("APPSYNC_TEST_SETUP_ARGS", tc.args)
		job, _, _ := testPortableDeployment(t)
		job.catalogPackage = CatalogPackage{ID: tc.id, Scope: "user"}
		r := job.runInstaller("winget_manifest", exe)
		if r.status != tc.want || r.needsVerification != (tc.code == 0) || r.restartRequired != (tc.code == 3010) ||
			tc.code == 42 && !strings.Contains(r.message, "42") {
			t.Errorf("%s exit %d: %+v", tc.id, tc.code, r)
		}
	}
}
