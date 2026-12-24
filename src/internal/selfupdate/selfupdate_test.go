//go:build windows

package selfupdate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompareSemVer(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.2.0", "0.1.0", 1},
		{"v0.1.10", "v0.1.2", 1},
		{"0.1.0", "v0.1.0", 0},
		{"v0.1.0", "v0.1.1", -1},
		{"v1.0.0", "v0.9.9", 1},
	}
	for _, c := range cases {
		if got := CompareSemVer(c.a, c.b); got != c.want {
			t.Fatalf("CompareSemVer(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseSHA256Sums(t *testing.T) {
	want := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	content := "\uFEFF" + want + "  AppSync-v0.2.0-windows-amd64.exe\n"
	got := parseSHA256Sums(content, "AppSync-v0.2.0-windows-amd64.exe")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCheckReleaseWithSHA256Sums(t *testing.T) {
	wantHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/chengmignqi6-dot/appsync/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{
				"tag_name": "v0.2.0",
				"name": "AppSync v0.2.0",
				"body": "新增自动更新与双向图标同步",
				"html_url": "https://github.com/chengmignqi6-dot/appsync/releases/tag/v0.2.0",
				"published_at": "2026-12-24T12:00:00Z",
				"assets": [
					{"name":"AppSync-v0.2.0-windows-amd64.exe","size":15260160,"browser_download_url":"%s/dl/appsync.exe"},
					{"name":"SHA256SUMS.txt","size":128,"browser_download_url":"%s/dl/SHA256SUMS.txt"}
				]
			}`, srv.URL, srv.URL)
		case "/dl/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  AppSync-v0.2.0-windows-amd64.exe\n", wantHash)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager()
	mgr.apiBase = srv.URL

	info, err := mgr.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "0.2.0" {
		t.Fatalf("expected update to 0.2.0, got %+v", info)
	}
	if info.ExpectedSHA256 != wantHash {
		t.Fatalf("expected sha256 %s, got %s", wantHash, info.ExpectedSHA256)
	}
}

func TestCheckFallsBackToWebRedirectOnRateLimit403(t *testing.T) {
	wantHash := "f5ef30b96ba6883afb32352d67b0186dbf95d41699e1faa6b7b66cccea9d4dcc"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/chengmignqi6-dot/appsync/releases/latest":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "/chengmignqi6-dot/appsync/releases/latest":
			w.Header().Set("Location", srv.URL+"/chengmignqi6-dot/appsync/releases/tag/v0.2.0")
			w.WriteHeader(http.StatusFound)
		case "/chengmignqi6-dot/appsync/releases/download/v0.2.0/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  AppSync-v0.2.0-windows-amd64.exe\n", wantHash)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager()
	mgr.apiBase = srv.URL
	mgr.webBase = srv.URL

	info, err := mgr.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("expected 403 fallback to succeed, got error: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "0.2.0" {
		t.Fatalf("expected v0.2.0 update via fallback, got %+v", info)
	}
	if info.ExpectedSHA256 != wantHash {
		t.Fatalf("expected sha256 %s, got %s", wantHash, info.ExpectedSHA256)
	}
	wantDL := srv.URL + "/chengmignqi6-dot/appsync/releases/download/v0.2.0/AppSync-v0.2.0-windows-amd64.exe"
	if info.DownloadURL != wantDL {
		t.Fatalf("expected download URL %s, got %s", wantDL, info.DownloadURL)
	}
}
