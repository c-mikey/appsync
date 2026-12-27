//go:build windows

package installer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
)

func TestWindowsInstallExitStatuses(t *testing.T) {
	if err := winGetExitError(0); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code uint32
		want error
	}{
		{1641, errRestartRequired}, {3010, errRestartRequired},
		{1602, errSetupCancelled}, {1223, errSetupCancelled}, {0x800704C7, errSetupCancelled},
		{0x8A150109, errRestartRequired}, {0x8A15010A, errRestartBeforeInstall},
		{0x8A15010B, errRestartRequired}, {0x8A15010C, errSetupCancelled}, {0x8A150077, errSetupCancelled},
	} {
		err := winGetExitError(tc.code)
		if !errors.Is(err, tc.want) {
			t.Errorf("code 0x%08X: got %v, want %v", tc.code, err, tc.want)
			continue
		}
		result := setupIssue(err)
		if tc.want == errSetupCancelled {
			if result.status != StatusCancelled || result.restartRequired {
				t.Errorf("cancellation reported as %+v", result)
			}
		} else if result.status != StatusUnverified || !result.restartRequired || result.needsVerification {
			t.Errorf("reboot reported as %+v", result)
		}
	}
	if err := winGetExitError(1); err == nil || setupIssue(err).status != StatusFailed {
		t.Fatal("an unrecognized nonzero exit must fail")
	}
}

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
	}, "", BatchOptions{ExpectedVersions: map[string]string{"slow-app": "1.0"}, PeerEntryDigests: map[string]string{"slow-app": strings.Repeat("a", 64)}})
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
		w.Header().Set("X-AppSync-Machine-ID", "peer")
		_, _ = w.Write(data)
	}))
	defer server.Close()
	mgr := NewManager(filepath.Join(dir, "downloads"))
	app := model.AppEntry{AppID: id, DisplayName: "Sip", ExeName: "Sip.exe", Version: version,
		InstallKind: model.InstallKindPortable, PortableShareAvailable: true}
	_, err = mgr.StartBatchWithOptions([]model.AppEntry{app}, "", &peer.PairedPeerInfo{MachineID: "peer", BaseURL: server.URL, AuthToken: "fake-token", Durable: true}, "", BatchOptions{
		Channels: map[string]string{id: "lan_peer"}, TargetDirs: map[string]string{id: target},
		ExpectedVersions: map[string]string{id: version},
		PeerEntryDigests: map[string]string{id: fmt.Sprintf("%x", sha256.Sum256(newExe))},
		Verify: func(_ context.Context, _ model.AppEntry, task *InstallTask) error {
			task.VerifiedAppID = "local.sip"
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
	if result.Succeeded != 1 || result.Tasks[0].Status != StatusDone || result.Tasks[0].VerifiedAppID != "local.sip" {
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

func TestT3DesktopOnlySelectsSignedInstallerEdition(t *testing.T) {
	const repo, tag = "pingdotgg/t3code", "v0.1.18"
	assets := []netutil.GitHubAsset{
		{Name: "t3-0.1.18-win32-x64.zip"}, {Name: "T3-Code-0.1.18-x64.zip"},
		{Name: "T3-Code-0.1.18-x64.exe"}, {Name: "T3-Code-0.1.18-arm64.exe"},
	}
	for arch, want := range map[string]string{"amd64": assets[2].Name, "arm64": assets[3].Name, "386": ""} {
		if got := platformReleaseAsset(repo, tag, assets, arch, false); got.Name != want {
			t.Errorf("unexpected %s asset: %+v", arch, got)
		}
	}
	if platformReleaseAsset(repo, tag, assets[:2], "amd64", false).Name != "" ||
		platformReleaseAsset(repo, tag, assets, "amd64", true).Name != "" ||
		platformReleaseAsset(repo, "v0.1.19", assets, "amd64", false).Name != "" ||
		platformReleaseAsset(repo, tag, append(assets, assets[2]), "amd64", false).Name != "" {
		t.Fatal("the CLI, a portable archive, wrong version or ambiguous executable cannot substitute for the desktop installer")
	}
	app := model.AppEntry{DisplayName: "T3", Source: model.SourceInfo{GitHubRepo: repo}}
	if _, err := preflightGitHubPackage(t.Context(), app, "0.1.18", "", false, nil); err == nil {
		t.Fatal("desktop identity was not required before lookup")
	}
}

func TestObsidianOfficialWindowsPackage(t *testing.T) {
	const repo = "obsidianmd/obsidian-releases"
	const version = "1.16.2"
	const tag = "v" + version
	const name = "Obsidian-" + version + ".exe"
	const digest = "7091e2cbb364120d9a217a63c9eb95e09998d19cd888d1a5dced8b6f461d7f4c"
	release := &netutil.GitHubRelease{
		ID: 493143955, TagName: tag,
		Assets: []netutil.GitHubAsset{{Name: "Obsidian-1.16.2.dmg"}, {Name: "Obsidian-1.16.2.asar.gz"}, {
			ID: 922587412, Name: name, Size: 250394528, Digest: "sha256:" + digest,
			BrowserDownloadURL: "https://github.com/" + repo + "/releases/download/" + tag + "/" + name,
		}},
	}
	for _, arch := range []string{"386", "amd64", "arm64"} {
		if asset := platformReleaseAsset(repo, tag, release.Assets, arch, false); asset.Name != name {
			t.Fatalf("Windows %s did not recognize the official universal installer: %q", arch, asset.Name)
		}
	}
	for _, tc := range []struct {
		name, repo, tag string
		portableOnly    bool
	}{
		{"another repository", "example/obsidian", tag, false},
		{"another version", repo, "v1.16.3", false},
		{"portable replacement", repo, tag, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if asset := platformReleaseAsset(tc.repo, tc.tag, release.Assets, "amd64", tc.portableOnly); asset.Name != "" {
				t.Fatalf("accepted an unconfirmed installer: %q", asset.Name)
			}
		})
	}
	app := model.AppEntry{Source: model.SourceInfo{GitHubRepo: repo}}
	lookup := func(_ context.Context, gotRepo, _, gotTag string) (*netutil.GitHubRelease, error) {
		if gotRepo == repo && gotTag == version {
			return nil, netutil.ErrGitHubReleaseNotFound
		}
		if gotRepo != repo || gotTag != tag {
			t.Fatalf("unexpected release lookup: %s %s", gotRepo, gotTag)
		}
		return release, nil
	}
	pkg, err := preflightGitHubPackage(t.Context(), app, version, "", false, lookup)
	if err != nil || pkg.Name != name || pkg.Digest != digest || pkg.Kind != GitHubPackageInstaller {
		t.Fatalf("preflight did not present the official installer: %+v (%v)", pkg, err)
	}
	job := installJob{app: app, version: version, githubPackage: pkg}
	if !job.matchesConfirmedGitHubPackage() {
		t.Fatalf("execution rejected the preflight package: %+v", pkg)
	}
	if err := recheckGitHubPackage(t.Context(), pkg, "", lookup); err != nil {
		t.Fatalf("execution could not recheck the official package: %v", err)
	}
	job.targetDir = "portable"
	if job.matchesConfirmedGitHubPackage() {
		t.Fatal("installer could overwrite a portable installation")
	}
	release.Assets[2].Digest = ""
	if _, err := preflightGitHubPackage(t.Context(), app, version, "", false, lookup); err == nil || !strings.Contains(err.Error(), "摘要") {
		t.Fatalf("preflight accepted an official installer without a SHA-256: %v", err)
	}
}

func TestWindowsAssetSelection(t *testing.T) {
	assets := []netutil.GitHubAsset{
		{Name: "App-windows-x64.exe"},
		{Name: "App-windows-x64-portable-setup.exe"},
		{Name: "App-linux-x64-setup.exe"},
		{Name: "App-windows-x64-debug-setup.exe"},
		{Name: "App-windows-armv7-setup.exe"},
		{Name: "App-x86_64-setup.exe"},
		{Name: "App-x86-setup.exe"},
		{Name: "App-arm64-setup.msi"},
		{Name: "App-win-x64.zip"},
	}
	for _, tc := range []struct {
		arch, want   string
		portableOnly bool
	}{
		{"amd64", "App-x86_64-setup.exe", false},
		{"arm64", "App-arm64-setup.msi", false},
		{"386", "App-x86-setup.exe", false},
		{"amd64", "App-win-x64.zip", true},
		{"386", "", true},
	} {
		if asset := bestWindowsAsset(assets, tc.arch, tc.portableOnly); asset.Name != tc.want {
			t.Fatalf("Windows %s (portable only: %t) selected %q, want %q", tc.arch, tc.portableOnly, asset.Name, tc.want)
		}
	}
}

func TestInvalidWindowsInstallerStopsBeforeLaunch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "App-setup.exe")
	writeFixture(t, path, []byte("not a PE executable"))
	mgr := NewManager(t.TempDir())
	mgr.state.Tasks = []InstallTask{{}}
	job := installJob{ctx: t.Context(), manager: mgr}
	result := job.runInstaller("github_release", path)
	if result.status != StatusFailed || !strings.Contains(result.message, "安装程序校验失败") {
		t.Fatalf("expected executable validation to stop installation on Windows %s: %+v", runtime.GOARCH, result)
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
	if _, err := wingetInstallArgs("Publisher.Product", "", false); err == nil {
		t.Fatal("accepted WinGet installation without a version")
	}
	args, err := wingetInstallArgs("Publisher.Product", "2.0.1", false)
	want := []string{"install", "--id", "Publisher.Product", "--exact", "--version", "2.0.1", "--source", "winget", "--interactive"}
	if err != nil || !slices.Equal(args, want) {
		t.Fatalf("unexpected WinGet arguments: %v (%v)", args, err)
	}
	args, err = wingetInstallArgs("Publisher.Product", "2.0.1", true)
	want[0] = "upgrade"
	if err != nil || !slices.Equal(args, want) {
		t.Fatalf("unexpected WinGet upgrade arguments: %v (%v)", args, err)
	}
}

func testExecutable(marker string) []byte {
	raw := make([]byte, 1024)
	copy(raw, "MZ")
	binary.LittleEndian.PutUint32(raw[0x3c:], 64)
	copy(raw[64:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(raw[68:], pe.IMAGE_FILE_MACHINE_I386)
	binary.LittleEndian.PutUint16(raw[70:], 1) // one executable section
	binary.LittleEndian.PutUint16(raw[84:], 224)
	binary.LittleEndian.PutUint16(raw[86:], pe.IMAGE_FILE_EXECUTABLE_IMAGE)
	opt := raw[88:]
	binary.LittleEndian.PutUint16(opt, 0x10b)
	binary.LittleEndian.PutUint32(opt[16:], 0x1000)
	binary.LittleEndian.PutUint16(opt[68:], pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
	binary.LittleEndian.PutUint32(opt[92:], 16)
	section := opt[224:]
	copy(section, ".text")
	binary.LittleEndian.PutUint32(section[8:], 512)
	binary.LittleEndian.PutUint32(section[12:], 0x1000)
	binary.LittleEndian.PutUint32(section[16:], 512)
	binary.LittleEndian.PutUint32(section[20:], 512)
	binary.LittleEndian.PutUint32(section[36:], pe.IMAGE_SCN_MEM_EXECUTE|pe.IMAGE_SCN_CNT_CODE)
	copy(raw[512:], marker)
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

func TestPortableZIPBindsTheOriginalEntry(t *testing.T) {
	for _, channel := range []string{"lan_peer", "private_vault", "github_release"} {
		t.Run(channel, func(t *testing.T) {
			job, dest, root := testPortableDeployment(t)
			job.app.ExeName = "ZTool.exe"
			archive := makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("different product")})
			if got := job.installArchive(channel, archive); got.status != StatusFailed {
				t.Fatalf("substitute entry was deployed: %+v", got)
			}
			if _, err := os.Lstat(dest); !os.IsNotExist(err) {
				t.Fatalf("unexpected changes to target after rejection: %v", err)
			}
			archive = makeZIP(t, root, map[string][]byte{
				"Sip.exe": testExecutable("different product"), "ZTool.EXE": testExecutable("right"),
			})
			if got := job.installArchive(channel, archive); !got.needsVerification {
				t.Fatalf("original entry was not found: %+v", got)
			}
			task := job.manager.GetState().Tasks[0]
			if filepath.Base(task.TargetPath) != "ZTool.EXE" || len(task.EntrySHA256) != 64 {
				t.Fatalf("entry was not bound to original bytes: %+v", task)
			}
		})
	}
}

func TestWindowsEntryRequiresRunnableImage(t *testing.T) {
	testEXE, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyWindowsExecutable(testEXE); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func([]byte){
		"object":             func(b []byte) { b[86] = 0 },
		"dll":                func(b []byte) { b[87] = 0x20 },
		"driver":             func(b []byte) { b[88+68] = 1 },
		"wrong arch":         func(b []byte) { binary.LittleEndian.PutUint16(b[68:], pe.IMAGE_FILE_MACHINE_AMD64) },
		"entry outside code": func(b []byte) { binary.LittleEndian.PutUint32(b[88+16:], 0x9000) },
		"missing code":       func(b []byte) { binary.LittleEndian.PutUint32(b[88+224+20:], 4096) },
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "example.exe")
			data := testExecutable("bad")
			mutate(data)
			writeFixture(t, file, data)
			if err := verifyWindowsExecutable(file); err == nil {
				t.Fatal("accepted unusable application")
			}
		})
	}
}
