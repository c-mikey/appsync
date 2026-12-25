//go:build windows

package uninstaller

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func TestVerifyRegExport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.reg")
	key := "HKCU\\Software\\Example"
	data := utf16.Encode([]rune("\ufeffWindows Registry Editor Version 5.00\r\n\r\n[HKEY_CURRENT_USER\\Software\\Example]\r\n"))
	write := func(n int) {
		b := make([]byte, n*2)
		for i, r := range data[:n] {
			binary.LittleEndian.PutUint16(b[2*i:], r)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(20)
	if verifyRegExport(path, key) == nil {
		t.Fatal("incomplete data accepted")
	}
	write(len(data))
	if err := verifyRegExport(path, key); err != nil {
		t.Fatal(err)
	}
	if verifyRegExport(path, key+"Else") == nil {
		t.Fatal("wrong registry backup accepted")
	}
}
func TestProtectedPathsGuardrail(t *testing.T) {
	protected := buildProtectedRoots([]string{`E:\Software`, `D:\Tools`})

	dangerous := []string{
		`C:\`,
		`E:\`,
		`C:\Windows`,
		`C:\Windows\System32`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`E:\Software`,
		`D:\Tools`,
		os.Getenv("USERPROFILE"),
		os.Getenv("APPDATA"),
		os.Getenv("LOCALAPPDATA"),
		os.Getenv("ProgramData"),
	}
	for _, p := range dangerous {
		if p == "" {
			continue
		}
		if IsSafeDeletablePath(p, protected) {
			t.Fatalf("SECURITY FAILURE: dangerous path allowed for deletion: %s", p)
		}
	}

	safe := []string{
		`E:\Software\Snipaste`,
		filepath.Join(os.Getenv("APPDATA"), "Snipaste"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "MyDemoApp"),
	}
	for _, p := range safe {
		if !IsSafeDeletablePath(p, protected) {
			t.Fatalf("expected valid app subfolder to be allowed: %s", p)
		}
	}
}

func TestProtectedRegKeysGuardrail(t *testing.T) {
	blocked := []string{
		`HKCU\Software`,
		`HKLM\Software`,
		`HKCU\Software\Microsoft`,
		`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`,
	}
	for _, k := range blocked {
		if IsSafeDeletableRegKey(k) {
			t.Fatalf("SECURITY FAILURE: dangerous registry key allowed: %s", k)
		}
	}

	allowed := []string{
		`HKCU\Software\Snipaste`,
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Snipaste`,
	}
	for _, k := range allowed {
		if !IsSafeDeletableRegKey(k) {
			t.Fatalf("expected valid app registry key to be allowed: %s", k)
		}
	}
}

func TestGenericTokenFiltering(t *testing.T) {
	tokens := extractSafeMatchNames("Microsoft", "")
	if len(tokens) != 0 {
		t.Fatalf("expected generic vendor token 'Microsoft' to be filtered out, got %v", tokens)
	}
	tokens2 := extractSafeMatchNames("Snipaste 2.8.9 x64", `E:\Software\Snipaste\Snipaste.exe`)
	if !tokens2["snipaste"] {
		t.Fatalf("expected 'snipaste' token to be extracted, got %v", tokens2)
	}
}
