//go:build windows

package ai

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindBinaryInDirsSupportsExeAndCmd(t *testing.T) {
	tmp := t.TempDir()
	codexDir := filepath.Join(tmp, "Codex", "bin")
	npmDir := filepath.Join(tmp, "npm")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	codexExe := filepath.Join(codexDir, "codex.exe")
	claudeCmd := filepath.Join(npmDir, "claude.cmd")
	if err := os.WriteFile(codexExe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeCmd, []byte("@echo off"), 0o644); err != nil {
		t.Fatal(err)
	}

	bin, full := findBinaryInDirs([]string{"codex"}, []string{npmDir, codexDir})
	if bin != "codex" || full != codexExe {
		t.Fatalf("expected codex at %s, got bin=%q full=%q", codexExe, bin, full)
	}

	bin2, full2 := findBinaryInDirs([]string{"claude"}, []string{codexDir, npmDir})
	if bin2 != "claude" || full2 != claudeCmd {
		t.Fatalf("expected claude at %s, got bin=%q full=%q", claudeCmd, bin2, full2)
	}
}

func TestAllBuiltinCLIProvidersHaveInstallSpecs(t *testing.T) {
	for _, p := range AllBuiltinCLIProviders() {
		spec, ok := GetCLIInstallSpec(p.kind)
		if !ok {
			t.Fatalf("missing CLIInstallSpec for %s", p.kind)
		}
		if spec.NPMPackage == "" && spec.NativePSURL == "" {
			t.Fatalf("CLIInstallSpec for %s must have NPMPackage or NativePSURL", p.kind)
		}
		if spec.DocsURL == "" {
			t.Fatalf("CLIInstallSpec for %s missing DocsURL", p.kind)
		}
	}
}

func TestExpandWindowsEnvVars(t *testing.T) {
	t.Setenv("APPSYNC_TEST_DIR", `D:\CustomCLI`)
	got := expandWindowsEnvVars(`%APPSYNC_TEST_DIR%\bin`)
	if got != `D:\CustomCLI\bin` {
		t.Fatalf("unexpected expanded path: %q", got)
	}
}
