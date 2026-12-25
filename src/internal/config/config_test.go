package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyConfigDefaultsMinimizeToTray(t *testing.T) {
	dir := t.TempDir()
	// 模拟老版本不含 minimizeToTrayOnClose 字段的 config.json
	legacy := `{"machineId":"old-pc","machineName":"OldPC","portableDirs":["E:\\Software"]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.MinimizeToTrayOnClose {
		t.Fatalf("expected legacy config to default MinimizeToTrayOnClose=true")
	}
	if cfg.EnableCloudLinkClip {
		t.Fatalf("expected legacy config to default EnableCloudLinkClip=false")
	}

	if err := store.SetWatcherPaused(true); err != nil {
		t.Fatal(err)
	}
	// 验证用户显式关闭后应保持 false
	if _, err := store.Update(SaveConfigRequest{
		MachineName:           "OldPC",
		MinimizeToTrayOnClose: false,
		EnableCloudLinkClip:   false,
	}); err != nil {
		t.Fatal(err)
	}
	cfg2, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg2.WatcherPaused {
		t.Fatal("watcher pause lost")
	}
	if cfg2.MinimizeToTrayOnClose {
		t.Fatalf("expected explicit MinimizeToTrayOnClose=false to persist")
	}
}
