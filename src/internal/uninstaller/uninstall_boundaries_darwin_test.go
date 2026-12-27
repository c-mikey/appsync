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

func TestMacBundleRemovalKeepsPersonalAndSharedDirectories(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	const plist = `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.fixture</string><key>CFBundleExecutable</key><string>Example</string></dict></plist>`
	for _, c := range []struct {
		subdir string
		want   bool
	}{
		{"Documents/Apps", false}, {"Library/Application Support/Other Product", false},
		{"Library/Application Support/AppSync/portable-apps", true}, {"Applications", true},
	} {
		root := filepath.Join(home, filepath.FromSlash(c.subdir))
		bundle := filepath.Join(root, "Example.app")
		exe := filepath.Join(bundle, "Contents", "MacOS", "Example")
		if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0600); err != nil {
			t.Fatal(err)
		}
		meta := scanner.LocalAppMeta{InstallKind: model.InstallKindInstaller, MSIXFamily: "org.example.fixture", RawInstallDir: bundle, RawExePath: exe}
		if got := BuildPlan(meta, root).HasUninstaller; got != c.want {
			t.Errorf("%s: expected uninstall availability %v, got %v", c.subdir, c.want, got)
		}
	}
}

func TestMacCleanupRequiresBundleIdentityAndLeavesSharedData(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	bundle := filepath.Join(home, "Applications", "Google.app")
	meta := scanner.LocalAppMeta{DisplayName: "Google", InstallKind: model.InstallKindInstaller, MSIXFamily: "org.example.fixture", RawInstallDir: bundle,
		RawExePath: filepath.Join(bundle, "Contents", "MacOS", "Example")}
	lib := filepath.Join(home, "Library")
	for _, relative := range []string{"Application Support/Google", "Containers/Google", "Containers/org.example.fixture"} {
		if err := os.MkdirAll(filepath.Join(lib, filepath.FromSlash(relative)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	result := ScanLeftovers(context.Background(), meta, nil)
	if len(result.Items) != 1 || result.Items[0].Path != filepath.Join(lib, "Containers", meta.MSIXFamily) || result.Items[0].PreSelected {
		t.Fatalf("matched a vendor-wide folder or a name-only sandbox: %+v", result.Items)
	}
}

func TestMacLaunchAgentRequiresAnExecutableInTheOriginalBundle(t *testing.T) {
	const bundle = "/Applications/Example.app"
	for _, c := range []struct {
		data string
		want bool
	}{
		{`{"Program":"/Applications/Example.app/Contents/MacOS/helper"}`, true},
		{`{"ProgramArguments":["/Applications/Example.app/Contents/MacOS/helper", "--background"]}`, true},
		{`{"Program":"/Applications/Other.app/helper", "ProgramArguments":["/Applications/Example.app/helper"]}`, false},
		{`{"Program":"/Applications/Example.app/../Other.app/helper"}`, false},
		{`{"Program":"/Applications/Example.app.extension/helper"}`, false},
		{`{"ProgramArguments":["/usr/bin/open", "/Applications/Example.app"]}`, false},
	} {
		if got := macLaunchAgentTargetsBundle([]byte(c.data), bundle); got != c.want {
			t.Errorf("%s: expected %v, got %v", c.data, c.want, got)
		}
	}
}
