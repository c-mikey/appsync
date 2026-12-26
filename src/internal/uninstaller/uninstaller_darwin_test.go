//go:build darwin

package uninstaller

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestMacBundleCleanupRequiresVerifiedRemoval(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(root, "Example.app")
	exe := filepath.Join(bundle, "Contents", "MacOS", "Example")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{DisplayName: "Example", MSIXFamily: "org.example.testing", InstallKind: model.InstallKindInstaller,
		RawInstallDir: bundle, RawExePath: exe}
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	writeInfo := func(id, entry string) {
		data := "<?xml version=\"1.0\"?><plist version=\"1.0\"><dict><key>CFBundleIdentifier</key><string>" + id + "</string><key>CFBundleExecutable</key><string>" + entry + "</string></dict></plist>"
		if err := os.WriteFile(plist, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeInfo("org.example.replacement", "Example")
	if BuildPlan(meta, root).HasUninstaller {
		t.Fatal("accepted replacement bundle at old path")
	}
	writeInfo(meta.MSIXFamily, "Other")
	if BuildPlan(meta, root).HasUninstaller {
		t.Fatal("accepted another application executable")
	}
	writeInfo(meta.MSIXFamily, "Example")
	if plan := BuildPlan(meta, root); !plan.HasUninstaller || plan.RecommendedFlow != "standard_then_scan" {
		t.Fatalf("fixture app bundle unavailable: %+v", plan)
	}
	if VerifyRemoved(meta) == nil || len(ScanLeftovers(context.Background(), meta, nil).Items) != 0 {
		t.Fatal("existing bundle authorized cleanup")
	}
	if err := os.Rename(bundle, filepath.Join(root, "Moved.app")); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRemoved(meta); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "Moved.app"), bundle); err != nil {
		t.Fatal(err)
	}
	if BuildPlan(meta, root).HasUninstaller || VerifyRemoved(meta) == nil {
		t.Fatal("linked bundle was accepted as removable or verified absent")
	}
}
