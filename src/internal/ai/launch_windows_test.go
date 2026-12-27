//go:build windows

package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNPMEntryUsesNativeArgumentsAndStaysInPackage(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "node_modules", "@openai", "codex")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file, content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	shim := filepath.Join(dir, "codex.cmd")
	node := filepath.Join(dir, "node.exe")
	target := filepath.Join(root, "bin", "codex.js")
	manifest := filepath.Join(root, "package.json")
	write(node, "")
	write(shim, "")
	write(target, "")
	write(manifest, `{"name":"@openai/codex","bin":{"codex":"./bin/codex.js"}}`)
	path, args, err := launchPath(ProviderCodexCLI, shim)
	if err != nil || path != node || len(args) != 1 || !strings.EqualFold(args[0], target) {
		t.Fatalf("got %s %q %v", path, args, err)
	}
	for _, m := range []string{
		`{"name":"different","bin":{"codex":"bin/codex.js"}}`,
		`{"name":"@openai/codex","bin":{"wrong":"bin/codex.js"}}`,
		`{"name":"@openai/codex","bin":{"codex":"../../../node.exe"}}`,
	} {
		write(manifest, m)
		if _, _, err := launchPath(ProviderCodexCLI, shim); err == nil {
			t.Fatalf("accepted mismatched manifest %s", m)
		}
	}
	if _, _, err := launchPath(ProviderCustomCLI, shim); err == nil {
		t.Fatal("custom batch must not receive prompt through shell")
	}
}

func TestInstallationPlanAndVerification(t *testing.T) {
	for _, s := range BuiltinCLIInstallSpecs() {
		args := strings.Join(installNPMArgs(s.NPMPackage), " ")
		if !strings.Contains(args, "-g "+s.NPMPackage+" ") || !strings.Contains(args, "--registry=https://registry.npmjs.org/") || strings.Contains(args, "mirror") {
			t.Error(args)
		}
	}
	if res := nodeResult("Node.js", ""); res.Success || !strings.Contains(res.Message, "未检测到") {
		t.Fatalf("unverified tool reported success: %+v", res)
	}
}
