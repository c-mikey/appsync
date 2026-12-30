//go:build windows

package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const fixtureTrailer = "\r\nAppSync isolated replacement fixture\r\n"
const fixtureName = "AppSync no-op fixture.exe"
const legacyFixtureName = "AppSync-v0.4.0-windows-amd64.exe"

func TestMain(m *testing.M) {
	switch os.Getenv("APPSYNC_SELFUPDATE_TEST_ROLE") {
	case "outgoing", "replacement":
		code := runRestartFixture()
		if code != 0 {
			if exe, err := os.Executable(); err == nil && strings.EqualFold(filepath.Dir(exe), os.Getenv("APPSYNC_SELFUPDATE_TEST_DIR")) {
				_ = os.WriteFile(filepath.Join(filepath.Dir(exe), "fixture-exit"), []byte(strconv.Itoa(code)), 0600)
			}
		}
		os.Exit(code)
	default:
		os.Exit(m.Run())
	}
}

func runRestartFixture() int {
	path := runningUpdateTarget()
	root := filepath.Dir(path)
	if (filepath.Base(path) != fixtureName && filepath.Base(path) != legacyFixtureName) || !strings.EqualFold(root, os.Getenv("APPSYNC_SELFUPDATE_TEST_DIR")) {
		return 90
	}
	if os.Getenv("APPSYNC_SELFUPDATE_TEST_ROLE") == "replacement" {
		data, err := os.ReadFile(path)
		if err != nil {
			return 91
		}
		if !bytes.HasSuffix(data, []byte(fixtureTrailer)) {
			if IsRestartLaunch() {
				return 92
			}
			_ = os.WriteFile(filepath.Join(root, "restored"), []byte(strconv.Itoa(os.Getpid())), 0600)
			return 0
		}
		if !IsRestartLaunch() {
			return 93
		}
		oldPID, err := strconv.ParseUint(os.Getenv("APPSYNC_UPDATE_OLD_PID"), 10, 32)
		if err != nil || oldPID == uint64(os.Getpid()) {
			return 86
		}
		old, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(oldPID))
		if err == nil {
			wait, waitErr := windows.WaitForSingleObject(old, 0)
			windows.CloseHandle(old)
			if waitErr != nil || wait != windows.WAIT_OBJECT_0 {
				return 85
			}
		} else if err != windows.ERROR_INVALID_PARAMETER {
			return 84
		}
		if _, err := os.Stat(path + ".old"); err != nil {
			return 94
		}
		if os.Getenv("APPSYNC_SELFUPDATE_TEST_CRASH") == "true" {
			return 23
		}
		if os.Getenv("APPSYNC_SELFUPDATE_TEST_CRASH") == "unconfirmed" {
			_ = os.WriteFile(filepath.Join(root, "unconfirmed"), []byte(strconv.Itoa(os.Getpid())), 0600)
			return 0
		}
		CurrentVersion = "v0.5.9"
		MarkRestartReady()
		CleanupOldBinary()
		if err := os.WriteFile(filepath.Join(root, "next-target"), []byte(filepath.Base(runningUpdateTarget())), 0600); err != nil {
			return 83
		}
		_ = os.WriteFile(filepath.Join(root, "started"), []byte(strconv.Itoa(os.Getpid())), 0600)
		return 0
	}
	payload, err := os.ReadFile(filepath.Join(root, "candidate"))
	if err != nil {
		return 96
	}
	cancelAfterDownloadStarts := os.Getenv("APPSYNC_SELFUPDATE_TEST_CANCEL") == "true"
	downloading := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if cancelAfterDownloadStarts {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload[:1024])
			w.(http.Flusher).Flush()
			downloading <- struct{}{}
			<-req.Context().Done()
			return
		}
		http.ServeContent(w, req, "candidate.exe", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	if err := os.Setenv("APPSYNC_SELFUPDATE_TEST_ROLE", "replacement"); err != nil {
		return 97
	}
	manager := NewManager()
	manager.proxyFn = func() (*url.URL, error) { return nil, nil }
	sum := sha256.Sum256(payload)
	manager.last = &SelfUpdateInfo{CurrentVersion: "0.0.1", LatestVersion: "0.0.2", HasUpdate: true,
		AssetName: releaseAssetName("v0.0.2"), DownloadURL: server.URL + "/fixture", AssetSize: int64(len(payload)), ExpectedSHA256: hex.EncodeToString(sum[:])}
	if _, err := manager.StartUpdate("", func() {}); err != nil {
		_ = os.WriteFile(filepath.Join(root, "failure"), []byte(err.Error()), 0600)
		return 98
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if cancelAfterDownloadStarts {
		select {
		case <-downloading:
			if _, err := manager.CancelUpdate(); err != nil {
				return 89
			}
		case <-ctx.Done():
			return 88
		}
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		s := manager.GetState()
		if cancelAfterDownloadStarts && s.Stage == "idle" {
			if err := os.WriteFile(filepath.Join(root, "canceled"), []byte("download canceled"), 0600); err != nil {
				return 87
			}
			return 0
		}
		if s.Stage == "error" {
			_ = os.WriteFile(filepath.Join(root, "failure"), []byte(s.Message), 0600)
			return 99
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return 95
		}
	}
}

func TestWindowsRestartFromLoopbackKeepsOrRestoresTheCorrectBinary(t *testing.T) {
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	previous, err := os.ReadFile(testBinary)
	if err != nil {
		t.Fatal(err)
	}
	replacement := append(bytes.Clone(previous), []byte(fixtureTrailer)...)
	for _, tc := range []struct {
		name, marker, crash, cancel, initial, final string
		want                                        []byte
	}{
		{"ready", "started", "false", "false", fixtureName, fixtureName, replacement},
		{"stale release filename", "started", "false", "false", legacyFixtureName, "AppSync.exe", replacement},
		{"launch failure", "restored", "true", "false", legacyFixtureName, legacyFixtureName, previous},
		{"canceled download", "canceled", "false", "true", legacyFixtureName, legacyFixtureName, previous},
		{"exit without readiness", "unconfirmed", "unconfirmed", "false", legacyFixtureName, legacyFixtureName, replacement},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// runningUpdateTarget resolves the executable, including DOS short names.
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// The detached helper can hold its working directory briefly after
			// removing the staging files. Wait for its handle before TempDir cleans up.
			t.Cleanup(func() {
				path, err := windows.UTF16PtrFromString(root)
				if err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(5 * time.Second)
				for {
					h, err := windows.CreateFile(path, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
						nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
					if err == nil {
						windows.CloseHandle(h)
						return
					}
					if err != windows.ERROR_SHARING_VIOLATION || time.Now().After(deadline) {
						t.Fatalf("restart helper did not release its working directory: %v", err)
					}
					time.Sleep(50 * time.Millisecond)
				}
			})
			active := filepath.Join(root, tc.initial)
			if err := os.WriteFile(active, previous, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "candidate"), replacement, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, active)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "APPSYNC_SELFUPDATE_TEST_ROLE=outgoing", "APPSYNC_SELFUPDATE_TEST_DIR="+root,
				"APPSYNC_SELFUPDATE_TEST_CRASH="+tc.crash, "APPSYNC_SELFUPDATE_TEST_CANCEL="+tc.cancel)
			if err := cmd.Run(); err != nil {
				message, _ := os.ReadFile(filepath.Join(root, "failure"))
				t.Fatalf("outgoing fixture: %v %s", err, message)
			}
			var diagnostic error
			for ctx.Err() == nil {
				pid, markerErr := os.ReadFile(filepath.Join(root, tc.marker))
				if markerErr == nil && tc.crash == "unconfirmed" {
					time.Sleep(time.Second)
					got, gotErr := os.ReadFile(active)
					old, oldErr := os.ReadFile(active + ".old")
					if gotErr != nil || oldErr != nil || !bytes.Equal(got, tc.want) || !bytes.Equal(old, previous) {
						t.Fatalf("a normal exit changed the verified active image or discarded recovery: %v, %v", gotErr, oldErr)
					}
					return
				}
				_, pending := os.Stat(active + ".update-pending")
				_, backup := os.Stat(active + ".old")
				if markerErr == nil && os.IsNotExist(pending) && os.IsNotExist(backup) {
					if bytes.Equal(pid, []byte(strconv.Itoa(cmd.Process.Pid))) {
						t.Fatal("the outgoing process wrote the startup marker")
					}
					target := filepath.Join(root, tc.final)
					if tc.marker == "started" {
						next, err := os.ReadFile(filepath.Join(root, "next-target"))
						if err != nil || string(next) != tc.final {
							t.Fatalf("next update targets %q, want %q", next, tc.final)
						}
					}
					if active != target {
						if _, err := os.Lstat(active); !os.IsNotExist(err) {
							t.Fatal("the old release filename remains")
						}
					}
					got, err := os.ReadFile(target)
					if err != nil || !bytes.Equal(got, tc.want) {
						t.Fatalf("active fixture differs from the expected image: %v", err)
					}
					if leftover, err := filepath.Glob(filepath.Join(root, updateStagePrefix+"*")); err != nil || len(leftover) > 0 {
						diagnostic = fmt.Errorf("stage remains: %v %v", leftover, err)
					} else {
						return
					}
				} else {
					diagnostic = fmt.Errorf("marker=%v pending=%v backup=%v", markerErr, pending, backup)
				}
				time.Sleep(50 * time.Millisecond)
			}
			code, _ := os.ReadFile(filepath.Join(root, "fixture-exit"))
			t.Fatalf("%v, fixture exit %s", diagnostic, code)
		})
	}
}

func TestValidateWindowsUpdateRejectsAMZPrefixWithoutAnExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-pe.exe")
	data := make([]byte, 1<<20)
	copy(data, "MZ")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if _, err := validateWindowsUpdate(context.Background(), path, hex.EncodeToString(sum[:])); err == nil {
		t.Fatal("accepted a non-executable MZ file with a matching checksum")
	}
}
