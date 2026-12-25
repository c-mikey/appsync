//go:build windows

package installer

import (
	"archive/zip"
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
)

func TestCancelRunningBatch(t *testing.T) {
	arrived := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir())
	apps := []model.AppEntry{
		{
			AppID:                  "slow-app",
			DisplayName:            "Slow Portable App",
			InstallKind:            model.InstallKindPortable,
			PortableShareAvailable: true,
			Version:                "1.0",
		},
	}
	_, err := mgr.StartBatchWithOptions(apps, t.TempDir(), &peer.PairedPeerInfo{
		MachineName: "Peer",
		BaseURL:     srv.URL,
		AuthToken:   "tok",
		Durable:     true,
	}, "", BatchOptions{ExpectedVersions: map[string]string{"slow-app": "1.0"}})
	if err != nil {
		t.Fatalf("StartBatch failed: %v", err)
	}

	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}
	mgr.Cancel()
	cancelled := waitForBatch(t, mgr)
	if len(cancelled.Tasks) != 1 || cancelled.Tasks[0].Status != StatusCancelled {
		t.Fatalf("expected task status=cancelled, got %+v", cancelled.Tasks)
	}
	_, err = mgr.StartBatchWithOptions(apps, t.TempDir(), nil, "", BatchOptions{
		Authorize: func(context.Context, model.AppEntry) error { return errors.New("changed") },
	})
	if err != nil {
		t.Fatal(err)
	}
	next := waitForBatch(t, mgr)
	if next.Succeeded != 0 || next.Failed != 0 || next.Completed != 1 || next.Tasks[0].Status != StatusUnverified {
		t.Fatalf("unexpected second batch: %+v", next)
	}
}

func TestWindowsPeerUpgradePreservesEntryAndUsesConfirmedChannel(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Portable")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	const id = "app+sip"
	const version = "0.5.4.0"
	newExe := testExecutable("new")
	wantEntry := filepath.Join(target, "Sip.exe")
	writeFixture(t, wantEntry, testExecutable("old"))
	archive := makeZIP(t, dir, map[string][]byte{"Sip.exe": newExe})
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/portable-zip" || r.URL.Query().Get("appId") != id || r.URL.Query().Get("version") != version ||
			r.Header.Get("X-AppSync-Token") != "fake-token" {
			t.Error("receiver did not request the confirmed version and channel")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("X-AppSync-App-Version", version)
		_, _ = w.Write(data)
	}))
	defer server.Close()
	mgr := NewManager(filepath.Join(dir, "downloads"))
	app := model.AppEntry{AppID: id, DisplayName: "Sip", ExeName: "Sip.exe", Version: version,
		InstallKind: model.InstallKindPortable, PortableShareAvailable: true}
	_, err = mgr.StartBatchWithOptions([]model.AppEntry{app}, "", &peer.PairedPeerInfo{BaseURL: server.URL, AuthToken: "fake-token", Durable: true}, "", BatchOptions{
		Channels: map[string]string{id: "lan_peer"}, TargetDirs: map[string]string{id: target},
		ExpectedVersions: map[string]string{id: version},
		Verify: func(_ context.Context, _ model.AppEntry, task InstallTask) error {
			if task.Channel != "lan_peer" || task.ExpectedVersion != version || task.TargetPath != wantEntry {
				return errors.New("deployed task departed from confirmed plan")
			}
			actual, err := os.ReadFile(wantEntry)
			if err != nil || !bytes.Equal(actual, newExe) {
				return errors.New("deployed executable did not replace the original entry")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := waitForBatch(t, mgr)
	if result.Succeeded != 1 || result.Tasks[0].Status != StatusDone {
		t.Fatalf("direct transfer not verified: %+v", result)
	}
}

func waitForBatch(t *testing.T, mgr *Manager) InstallBatchState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := mgr.GetState()
		if !state.Running {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("batch did not finish")
	return InstallBatchState{}
}

func TestPickBestWindowsAsset(t *testing.T) {
	rel := ghRelease{
		TagName: "v1.8.4",
		Assets: []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
		}{
			{Name: "Obsidian-1.8.4.dmg", BrowserDownloadURL: "https://example.com/mac.dmg"},
			{Name: "Obsidian-1.8.4.AppImage", BrowserDownloadURL: "https://example.com/linux.AppImage"},
			{Name: "Obsidian-1.8.4-arm64.exe", BrowserDownloadURL: "https://example.com/arm.exe"},
			{Name: "Obsidian-1.8.4-win-x64-setup.exe", BrowserDownloadURL: "https://example.com/win64.exe"},
			{Name: "Obsidian-1.8.4-win-x64.zip", BrowserDownloadURL: "https://example.com/win64.zip"},
		},
	}

	name, url := PickBestWindowsAsset(rel)
	if name != "Obsidian-1.8.4-win-x64-setup.exe" || url != "https://example.com/win64.exe" {
		t.Fatalf("expected win64 setup exe, got %s (%s)", name, url)
	}
}

func TestPortableZIPPreservesSipEntry(t *testing.T) {
	for _, archiveRoot := range []string{"Sip/", ""} {
		t.Run(archiveRoot+"payload", func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "Sip")
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			oldExe, newExe := testExecutable("old"), testExecutable("new")
			writeFixture(t, filepath.Join(target, "Sip.exe"), oldExe)
			writeFixture(t, filepath.Join(target, "settings.json"), []byte("user settings"))
			archive := makeZIP(t, dir, map[string][]byte{
				archiveRoot + "Sip.exe":       newExe,
				archiveRoot + "settings.json": []byte("default settings"),
			})
			mgr := NewManager(dir)
			mgr.state.Tasks = []InstallTask{{}}
			job := installJob{ctx: t.Context(), manager: mgr, targetDir: target, app: model.AppEntry{ExeName: "Sip.exe", DisplayName: "Sip"}}
			result := job.installArchive("github_release", archive)
			if !result.needsVerification {
				t.Fatalf("upgrade failed: %+v", result)
			}
			wantEntry := filepath.Join(target, "Sip.exe")
			if mgr.state.Tasks[0].TargetPath != wantEntry {
				t.Fatalf("wrong entry: %q", mgr.state.Tasks[0].TargetPath)
			}
			if got, err := os.ReadFile(wantEntry); err != nil || !bytes.Equal(got, newExe) {
				t.Fatalf("original entry not updated: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(target, "settings.json")); err != nil || string(got) != "user settings" {
				t.Fatalf("settings not preserved: %q, %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(target, "Sip", "Sip.exe")); !os.IsNotExist(err) {
				t.Fatalf("unexpected nested entry: %v", err)
			}
			assertPortableMarker(t, target, "Sip.exe")
		})
	}
}

func TestPortableZIPLeavesOldEntryOnConflict(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Sip")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	old := testExecutable("old")
	entry := filepath.Join(target, "Sip.exe")
	writeFixture(t, entry, old)
	writeFixture(t, filepath.Join(target, "nsh"), []byte("user file"))
	archive := makeZIP(t, dir, map[string][]byte{"Sip/Sip.exe": testExecutable("new"), "Sip/nsh/settings.json": []byte("default")})
	mgr := NewManager(dir)
	mgr.state.Tasks = []InstallTask{{}}
	result := (installJob{ctx: t.Context(), manager: mgr, targetDir: target, app: model.AppEntry{ExeName: "Sip.exe", DisplayName: "Sip"}}).installArchive("github_release", archive)
	if result.status != StatusFailed {
		t.Fatalf("expected conflict failure: %+v", result)
	}
	if got, err := os.ReadFile(entry); err != nil || !bytes.Equal(got, old) {
		t.Fatalf("installed app changed after conflict: %v", err)
	}
}

func TestGitHubZIPOnlyDeploysConfirmedPortableEntry(t *testing.T) {
	for _, name := range []string{"SipSetup.exe", "installer.exe", "Sip.msi", "Sip.exe"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			mgr := NewManager(root)
			mgr.state.Tasks = []InstallTask{{}}
			job := installJob{ctx: t.Context(), manager: mgr, root: root, app: model.AppEntry{ExeName: "Sip.exe", DisplayName: "Sip"}}
			result := job.installArchive("github_release", makeZIP(t, root, map[string][]byte{name: testExecutable("synthetic test file")}))
			dest := PortableInstallDirectory(root, "Sip")
			if name == "Sip.exe" {
				if !result.needsVerification {
					t.Fatalf("portable deployment failed: %+v", result)
				}
				assertPortableMarker(t, dest, name)
				return
			}
			if _, err := os.Stat(dest); result.status != StatusFailed || !os.IsNotExist(err) {
				t.Fatalf("expected ZIP with unknown entry to stop before deployment: %+v", result)
			}
		})
	}
}

func assertPortableMarker(t *testing.T, dir, name string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, ".appsync-portable.json"))
	if err != nil {
		t.Fatal(err)
	}
	var marker map[string]string
	if err := json.Unmarshal(raw, &marker); err != nil || len(marker) != 1 || marker["entry"] != name {
		t.Fatalf("unexpected portable marker: %s (%v)", raw, err)
	}
}

func TestWinGetRequiresAConfirmedVersionAndRequestsInteractiveInstall(t *testing.T) {
	if _, err := wingetInstallArgs("Publisher.Product", ""); err == nil {
		t.Fatal("accepted WinGet installation without a version")
	}
	args, err := wingetInstallArgs("Publisher.Product", "2.0.1")
	want := []string{"install", "--id", "Publisher.Product", "--exact", "--version", "2.0.1", "--interactive"}
	if err != nil || !slices.Equal(args, want) {
		t.Fatalf("unexpected WinGet arguments: %v (%v)", args, err)
	}
}

func testExecutable(marker string) []byte {
	raw := make([]byte, 512)
	copy(raw, "MZ")
	binary.LittleEndian.PutUint32(raw[0x3c:], 64)
	copy(raw[64:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(raw[68:], pe.IMAGE_FILE_MACHINE_I386)
	copy(raw[256:], marker)
	return raw
}

func makeZIP(t *testing.T, dir string, files map[string][]byte) string {
	t.Helper()
	path := filepath.Join(dir, "package.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(file)
	for name, contents := range files {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeFixture(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o644); err != nil {
		t.Fatal(err)
	}
}
