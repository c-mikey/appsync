package peer

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestPortableTransferRequiresApprovedDirectoryAndFreshVersion(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "App")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "App.exe")
	if err := os.WriteFile(exe, []byte("program files"), 0o600); err != nil {
		t.Fatal(err)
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
	get := func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "host", Apps: []model.AppEntry{{
			AppID: "app", Version: "2.0", InstallKind: model.InstallKindPortable,
		}}}, map[string]scanner.LocalAppMeta{"app": meta}, nil
	}
	host := loopbackManager(get)
	host.SetFreshManifestProvider(get)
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
	for _, version := range []string{"", "1.0", "2.0"} {
		q := url.Values{"appId": {"app"}, "version": {version}}
		req, err := http.NewRequest(http.MethodGet, info.BaseURL+"/api/portable-zip?"+q.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-AppSync-Token", info.AuthToken)
		resp, err := directPeerClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if version == "2.0" && (resp.StatusCode != http.StatusOK || resp.Header.Get("X-AppSync-App-Version") != version) {
			t.Fatalf("safe package refused: HTTP %d", resp.StatusCode)
		}
		if version != "2.0" && resp.StatusCode == http.StatusOK {
			t.Fatalf("unconfirmed package was sent for version %q", version)
		}
	}
}
