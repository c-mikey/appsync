package peer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestPortableTransferRequiresApprovedDirectoryAndFreshVersion(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "Private Folder Label")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "App.exe")
	files := map[string]string{
		"App.exe": "program entry point", "assets/engine.dll": "runtime library",
		"settings.json": "user settings sentinel", "profile/private.dll": "user data sentinel",
		"data/private.exe": "user backup sentinel", ".local.exe": "hidden file sentinel",
		"Profile 1/extension.wasm": "user extension sentinel", "local storage/file.dll": "private data sentinel",
	}
	for name, contents := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	meta := scanner.LocalAppMeta{RawInstallDir: dir, RawExePath: exe, InstallKind: model.InstallKindPortable}
	if _, err := PortableShareDir(meta, []string{dir}); err == nil {
		t.Fatal("the shared root itself must not be archived")
	}
	manual := meta
	manual.Manual = true
	if _, err := PortableShareDir(manual, []string{root}); err == nil {
		t.Fatal("manual executable registration must not authorize the whole folder")
	}
	privateEntry := meta
	privateEntry.RawExePath = filepath.Join(dir, "data", "private.exe")
	if _, err := PortableTransferDir(privateEntry, []string{root}); err == nil {
		t.Fatal("an entry in an excluded directory advertised a transfer")
	}
	var available atomic.Bool
	available.Store(true)
	var freshCalls atomic.Int32
	get := func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "host", OS: "windows", Apps: []model.AppEntry{{
			AppID: "app", Version: "2.0", InstallKind: model.InstallKindPortable, PortableShareAvailable: available.Load(),
		}}}, map[string]scanner.LocalAppMeta{"app": meta}, nil
	}
	host := loopbackManager(get)
	host.SetFreshManifestProvider(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		freshCalls.Add(1)
		return get()
	})
	host.SetPortableRootsProvider(func() []string { return []string{root} })
	status, err := host.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	defer host.StopLANShare()
	guest := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "guest"}, nil, nil
	})
	_, info, err := guest.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, status.Port, status.LANPin)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, version, target, token string) *http.Response {
		t.Helper()
		q := url.Values{"appId": {"app"}, "version": {version}}
		req, err := http.NewRequestWithContext(t.Context(), method, info.BaseURL+"/api/portable-zip?"+q.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-AppSync-Token", token)
		req.Header.Set(machineIDHeader, target)
		resp, err := directPeerClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, invalid := range []struct {
		version, target, token string
		want                   int
	}{{"2.0", "host", "", http.StatusUnauthorized}, {"2.0", "other", info.AuthToken, http.StatusConflict}, {"1.0", "host", info.AuthToken, http.StatusConflict}} {
		resp := request(http.MethodHead, invalid.version, invalid.target, invalid.token)
		resp.Body.Close()
		if resp.StatusCode != invalid.want || resp.Header.Get("X-AppSync-Entry-SHA256") != "" {
			t.Fatalf("unauthorized review returned unexpected HTTP %d", resp.StatusCode)
		}
	}
	for _, contents := range []string{"changed entry bytes", files["App.exe"]} {
		if err := os.WriteFile(exe, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		resp := request(http.MethodHead, "2.0", "host", info.AuthToken)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))
		if resp.StatusCode != http.StatusOK || resp.Header.Get(machineIDHeader) != "host" ||
			resp.Header.Get("X-AppSync-App-Version") != "2.0" || resp.Header.Get("X-AppSync-Entry-SHA256") != want || len(body) != 0 || err != nil {
			t.Fatalf("review did not return the current entry digest without a body: HTTP %d, %v", resp.StatusCode, err)
		}
	}
	if freshCalls.Load() != 0 {
		t.Fatal("entry review triggered a full refresh")
	}
	for _, version := range []string{"", "1.0", "2.0"} {
		resp := request(http.MethodGet, version, "host", info.AuthToken)
		if version != "2.0" {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				t.Fatalf("unconfirmed package was sent for version %q", version)
			}
			continue
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-AppSync-App-Version") != version ||
			resp.Header.Get(machineIDHeader) != "host" || resp.Header.Get("Content-Disposition") != `attachment; filename="portable.zip"` {
			resp.Body.Close()
			t.Fatalf("unexpected response for the approved program folder: HTTP %d", resp.StatusCode)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range archive.File {
			names = append(names, entry.Name)
			f, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(f)
			f.Close()
			if err != nil || string(got) != files[entry.Name] {
				t.Fatalf("archive bytes did not match %s: %v", entry.Name, err)
			}
		}
		if !slices.Equal(names, []string{"App.exe", "assets/engine.dll"}) {
			t.Fatalf("unexpected files in the program-only archive: %v", names)
		}
	}
	if freshCalls.Load() != 2 {
		t.Fatalf("GET did not revalidate the requested versions by scanning: %d scans", freshCalls.Load())
	}
	available.Store(false)
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		resp := request(method, "2.0", "host", info.AuthToken)
		resp.Body.Close()
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("%s accepted an application whose sharing eligibility was withdrawn: HTTP %d", method, resp.StatusCode)
		}
	}
}
