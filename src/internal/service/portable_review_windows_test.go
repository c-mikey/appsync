package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/model"
)

func TestPortableInstallChecksScanningAndCleanupBeforeAddingDestination(t *testing.T) {
	s := testService(t)
	base := filepath.Join(t.TempDir(), "data", "portable-apps")
	profile := filepath.Join(base, "Profile")
	t.Setenv("USERPROFILE", profile)
	store, err := config.NewStore(filepath.Join(base, "Temp", "AppSync", "data"))
	if err != nil {
		t.Fatal(err)
	}
	s.store = store
	fixtures := []struct {
		root, app, reason, flow string
	}{
		{filepath.Join(profile, "Downloads", "Portable"), "LifecycleQADownload", "扫描器会跳过", ""},
		{filepath.Join(profile, "Documents", "Portable"), "LifecycleQADocument", "个人目录保护", "unavailable"},
		{filepath.Join(base, "Software"), "LifecycleQAPortable", "", "portable_direct_scan"},
		{s.defaultPortableRoot(), "LifecycleQAManaged", "", "portable_direct_scan"},
		{filepath.Join(base, "Software"), "Temp", "扫描器会跳过", ""},
	}
	var roots []string
	for _, fixture := range fixtures {
		if err := os.MkdirAll(fixture.root, 0700); err != nil {
			t.Fatal(err)
		}
		if fixture.app != "Temp" {
			_, err := s.AddPortableDirectory(fixture.root)
			if (err == nil) != (fixture.reason == "") || err != nil && !strings.Contains(err.Error(), fixture.reason) {
				t.Fatalf("folder addition for %s: %v", fixture.root, err)
			}
			roots = append(roots, fixture.root)
		}
		entry := model.AppEntry{DisplayName: fixture.app, ExeName: fixture.app + ".exe", InstallKind: model.InstallKindPortable}
		row := InstallReviewItem{Channel: "lan_peer"}
		preparePackage(t.Context(), &row, model.DiffItem{RemoteApp: &entry}, fixture.root, "")
		if !row.ChooseRoot || (row.Reason != "") != (fixture.reason != "") || !strings.Contains(row.Reason, fixture.reason) {
			t.Fatalf("install review for %s: %+v", fixture.root, row)
		}
		if fixture.app != "Temp" {
			writeManagedLifecycleFixture(t, row.Target, entry.ExeName)
		}
	}
	cfg, err := s.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range roots[:2] {
		for _, saved := range cfg.PortableDirs {
			if saved == forbidden {
				t.Fatalf("unsupported root was saved: %s", forbidden)
			}
		}
	}
	// Existing configurations remain readable, with the same deletion protection.
	cfg.PortableDirs = roots
	if err := s.store.SaveRaw(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanLocalApps(); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range fixtures {
		var appID string
		for id, meta := range s.localMeta {
			if filepath.Base(meta.RawExePath) == fixture.app+".exe" {
				appID = id
				break
			}
		}
		if (appID != "") != (fixture.flow != "") {
			t.Fatalf("unexpected discovery for %s: %q", fixture.app, appID)
		}
		if appID != "" {
			plan, err := s.GetUninstallPlan(appID)
			if err != nil || plan.RecommendedFlow != fixture.flow || (plan.ConfirmationID != "") != (fixture.flow == "portable_direct_scan") {
				t.Fatalf("uninstall plan for %s: %+v, %v", fixture.app, plan, err)
			}
		}
	}
}

func writeManagedLifecycleFixture(t *testing.T, dir, entry string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, entry), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".appsync-portable.json"), fmt.Appendf(nil, `{"entry":%q}`, entry), 0600); err != nil {
		t.Fatal(err)
	}
}
