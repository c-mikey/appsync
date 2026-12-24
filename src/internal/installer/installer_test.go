//go:build windows

package installer

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
)

func TestCancelRunningBatch(t *testing.T) {
	// 启动一个慢响应本地测试服务器模拟慢速下载
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir())
	apps := []model.AppEntry{
		{
			AppID:       "slow-app",
			DisplayName: "Slow Portable App",
			InstallKind: model.InstallKindPortable,
		},
	}
	_, err := mgr.StartBatch(apps, t.TempDir(), &peer.PairedPeerInfo{
		MachineName: "Peer",
		BaseURL:     srv.URL,
		AuthToken:   "tok",
	}, "", nil)
	if err != nil {
		t.Fatalf("StartBatch failed: %v", err)
	}

	time.Sleep(120 * time.Millisecond)
	cancelled := mgr.Cancel()
	if cancelled.Running {
		t.Fatalf("expected Running=false immediately after Cancel()")
	}
	if len(cancelled.Tasks) != 1 || cancelled.Tasks[0].Status != StatusCancelled {
		t.Fatalf("expected task status=cancelled, got %+v", cancelled.Tasks)
	}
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
