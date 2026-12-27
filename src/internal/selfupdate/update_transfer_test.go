//go:build windows || darwin

package selfupdate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateCanCancelOnlyBeforeReplacement(t *testing.T) {
	for _, phase := range []string{"downloading", "verifying"} {
		t.Run(phase, func(t *testing.T) {
			m := NewManager()
			m.updateCtx, m.updateCancel = context.WithCancel(context.Background())
			ctx := m.updateCtx
			m.state.Stage = phase
			if _, err := m.CancelUpdate(); err != nil {
				t.Fatal(err)
			}
			if err := m.startReplacement(ctx, "must stay unchanged"); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled update could reach application replacement: %v", err)
			}
			m.finishUpdate(ctx)
			if got := m.GetState(); got.Stage != "idle" || got.Error != "" {
				t.Fatalf("unexpected canceled state: %+v", got)
			}
		})
	}
	for _, phase := range []string{"applying", "restarting"} {
		m := NewManager()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		m.updateCtx, m.updateCancel, m.state.Stage = ctx, cancel, phase
		if _, err := m.CancelUpdate(); err == nil || ctx.Err() != nil {
			t.Errorf("allowed cancellation after file replacement began: %s", phase)
		}
	}
}

func TestUpdateDownloadRequiresTheCompleteAsset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/partial":
			w.WriteHeader(http.StatusPartialContent)
		case "/size":
			w.Header().Set("Content-Length", "1")
			_, _ = w.Write([]byte("a"))
		default:
			w.Header().Set("Content-Length", "8")
			_, _ = w.Write([]byte("abc"))
		}
	}))
	defer server.Close()
	m := NewManager()
	for _, path := range []string{"/partial", "/size", "/truncated"} {
		file := filepath.Join(t.TempDir(), "candidate")
		if err := m.downloadUpdateFile(context.Background(), server.Client(), SelfUpdateInfo{DownloadURL: server.URL + path, AssetSize: 8}, "", file); err == nil {
			t.Errorf("incomplete update was accepted: %s", path)
		}
	}
	file := filepath.Join(t.TempDir(), "existing")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.downloadUpdateFile(context.Background(), server.Client(), SelfUpdateInfo{DownloadURL: server.URL + "/size", AssetSize: 1}, "", file); err == nil {
		t.Fatal("update download overwrote an existing file")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("existing file changed: %q %v", data, err)
	}
}
