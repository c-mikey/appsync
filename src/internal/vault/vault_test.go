package vault

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableArchiveIncludesProgramFilesOnly(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"App.exe", "resources/app.asar", "data/archive.exe", "settings.json", "session.db", "profile/private.dll"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(filepath.Join(dir, "session.db"), filepath.Join(dir, "linked.dll"))
	archive, err := PlanPortableArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := archive.WriteZIP(&out); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range zr.File {
		names = append(names, file.Name)
	}
	if got := strings.Join(names, ","); got != "App.exe,resources/app.asar" {
		t.Fatalf("unexpected contents: %s", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestVaultPrivateAndVerifiedBeforeAdoptingBackup(t *testing.T) {
	payload := []byte("synthetic software backup")
	path := filepath.Join(t.TempDir(), "test.zip")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name        string
		private     bool
		validDigest bool
		wantSuccess bool
		wantUpload  bool
	}{
		{name: "public"},
		{name: "wrong digest", private: true, wantUpload: true},
		{name: "verified", private: true, validDigest: true, wantSuccess: true, wantUpload: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uploaded := false
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				status := http.StatusOK
				var body string
				switch {
				case req.Method == http.MethodGet && req.URL.Path == "/repos/example/archive":
					if tc.private {
						body = `{"private":true,"visibility":"private"}`
					} else {
						body = `{"private":false,"visibility":"public"}`
					}
				case req.Method == http.MethodGet && strings.Contains(req.URL.Path, "/releases/tags/"):
					body = `{"id":7,"assets":[{"id":5,"name":"test.zip"}]}`
				case req.Method == http.MethodPost && req.URL.Host == "uploads.github.com":
					uploaded = true
					status = http.StatusCreated
					name := req.URL.Query().Get("name")
					if name == "test.zip" || !strings.HasSuffix(name, ".zip") {
						t.Errorf("upload was not versioned: %s", name)
					}
					data, err := io.ReadAll(req.Body)
					if err != nil || !bytes.Equal(data, payload) {
						t.Errorf("upload content mismatch: %v", err)
					}
					digest := "wrong"
					if tc.validDigest {
						digest = fmt.Sprintf("sha256:%x", sha256.Sum256(payload))
					}
					body = fmt.Sprintf(`{"id":8,"name":%q,"size":%d,"state":"uploaded","digest":%q}`, name, len(payload), digest)
				default:
					t.Errorf("unexpected request: %s %s", req.Method, req.URL)
					status = http.StatusNotFound
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			asset, err := uploadAsset(context.Background(), client, "https://github.com/example/archive", "test-token", path, "test.zip")
			if (err == nil && asset != nil) != tc.wantSuccess || uploaded != tc.wantUpload {
				t.Fatalf("success=%v upload=%v error=%v", asset != nil, uploaded, err)
			}
		})
	}
}
