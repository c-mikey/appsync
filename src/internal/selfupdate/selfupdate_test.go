//go:build windows

package selfupdate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestIncompleteReleaseDoesNotOfferUpdate(t *testing.T) {
	for _, digest := range []string{"", "not-a-hash"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"tag_name":"v0.4.0","assets":[{"name":"AppSync-v0.4.0-windows-amd64.exe","browser_download_url":"https://example.org/x","digest":"sha256:%s"}]}`, digest)
		}))
		m := NewManager()
		m.apiBase = srv.URL
		info, err := m.Check(context.Background(), "")
		srv.Close()
		if err == nil || info.HasUpdate || m.last != nil {
			t.Fatal("offered unverified update")
		}
	}
}
func TestCompareSemVer(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.2.0", "0.1.0", 1},
		{"v0.4.1", "v0.4.1-preview", 1},
		{"v0.4.1-preview", "0.4.1", -1},
		{"v0.5.3-preview.3", "0.5.3-preview.2", 1},
		{"0.5.3-preview.2", "0.5.3-preview.10", -1},
		{"0.5.3-preview.2+darwin", "v0.5.3-preview.2+win", 0},
		{"v0.5.3", "v0.5.3-rc.9", 1},
		{"0.4.1+win-x64", "v0.4.1", 0},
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

func TestInvalidTagDoesNotReportLatestOrAllowUpdate(t *testing.T) {
	for _, tag := range []string{"", "nightly", "v0.bad.2", "v0.5.3-preview.03", "vv0.5.3"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"tag_name":%q}`, tag)
		}))
		m := NewManager()
		m.apiBase, m.webBase, m.proxyFn = server.URL, server.URL, nil
		_, err := m.Check(t.Context(), "")
		server.Close()
		if err == nil || m.GetState().Stage != "error" || m.last != nil {
			t.Fatalf("bad version %q was accepted: %v", tag, err)
		}
	}
}

func TestCheckReleaseWithSHA256Sums(t *testing.T) {
	wantHash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/c-mikey/appsync/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{
				"tag_name": "v0.2.0",
				"name": "AppSync v0.2.0",
				"body": "新增自动更新与双向图标同步",
				"html_url": "https://github.com/c-mikey/appsync/releases/tag/v0.2.0",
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
		case "/repos/c-mikey/appsync/releases/latest":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "/c-mikey/appsync/releases/latest":
			w.Header().Set("Location", srv.URL+"/c-mikey/appsync/releases/tag/v0.2.0")
			w.WriteHeader(http.StatusFound)
		case "/c-mikey/appsync/releases/download/v0.2.0/AppSync-v0.2.0-windows-amd64.exe":
			if r.Method != http.MethodHead {
				t.Errorf("unexpected download request")
			}
			w.Header().Set("Content-Length", "123")
		case "/c-mikey/appsync/releases/download/v0.2.0/SHA256SUMS.txt":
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
	wantDL := srv.URL + "/c-mikey/appsync/releases/download/v0.2.0/AppSync-v0.2.0-windows-amd64.exe"
	if info.DownloadURL != wantDL {
		t.Fatalf("expected download URL %s, got %s", wantDL, info.DownloadURL)
	}
}

func TestWebReleaseRequiresAvailableAsset(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	info := SelfUpdateInfo{HasUpdate: true, LatestVersion: "0.4.0", AssetName: releaseAssetName("v0.4.0"), DownloadURL: srv.URL, ExpectedSHA256: "f5ef30b96ba6883afb32352d67b0186dbf95d41699e1faa6b7b66cccea9d4dcc"}
	if err := checkAssetURL(context.Background(), srv.Client(), info); err != errAssetPending {
		t.Fatalf("missing asset did not block update: %v", err)
	}
}

func TestParseWindowsProxyServer(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"127.0.0.1:10808", "http://127.0.0.1:10808"},
		{"http=127.0.0.1:7890;https=127.0.0.1:7891", "http://127.0.0.1:7891"},
		{"socks=127.0.0.1:10808", "socks5://127.0.0.1:10808"},
		{"https://proxy.example.com:8443", "https://proxy.example.com:8443"},
	}
	for _, c := range cases {
		u, err := parseWindowsProxyServer(c.raw)
		if err != nil || u == nil {
			t.Fatalf("parseWindowsProxyServer(%q) failed: %v", c.raw, err)
		}
		if u.String() != c.want {
			t.Fatalf("parseWindowsProxyServer(%q) = %q, want %q", c.raw, u.String(), c.want)
		}
	}
}

func TestFriendlyNetError(t *testing.T) {
	msg := formatFriendlyNetError(fmt.Errorf("proxyconnect tcp: dial tcp 127.0.0.1:10808: connectex: connection refused"), "127.0.0.1:10808")
	if msg == "" || msg == "无法连接 GitHub Releases，请稍后重试。" {
		t.Fatalf("expected specific proxy diagnosis, got %q", msg)
	}
}

func TestCheckFallsBackToDirectWhenProxyDead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/c-mikey/appsync/releases/latest" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v0.2.4","name":"AppSync v0.2.4","html_url":"https://github.com/c-mikey/appsync/releases/tag/v0.2.4","assets":[{"name":"AppSync-v0.2.4-windows-amd64.exe","browser_download_url":"https://example.org/file.exe","digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	mgr := NewManager()
	mgr.apiBase = srv.URL
	mgr.webBase = srv.URL
	// 注入一个不可达的死代理端口，验证 Check 不会卡死并能自动回退直连成功
	mgr.proxyFn = func() (*url.URL, error) {
		return url.Parse("http://127.0.0.1:1")
	}

	info, err := mgr.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("expected direct fallback to succeed, got error: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "0.2.4" {
		t.Fatalf("expected v0.2.4, got %+v", info)
	}
}
