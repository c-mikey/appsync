//go:build windows

package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBatchPEMetadataPreservesPowerShellFields(t *testing.T) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	unsignedExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmdExe := filepath.Join(systemDir, "cmd.exe")
	paths := []string{cmdExe, unsignedExe, filepath.Join(t.TempDir(), "absent.exe")}
	legacy := readPowerShellPEMetadata(t.Context(), paths)
	if len(legacy) != 2 {
		t.Fatalf("expected two version and signer records from the existing reader, got %d", len(legacy))
	}
	native := batchOfflinePEAndCertInfo(t.Context(), append(paths, cmdExe))
	if len(native) != len(legacy) {
		t.Fatalf("native metadata changed the number of recognized inputs: %d != %d", len(native), len(legacy))
	}
	for name, expected := range legacy {
		if found := native[name]; found != expected {
			t.Fatalf("%s metadata mismatch: got %+v want %+v", filepath.Base(name), found, expected)
		}
	}
}
