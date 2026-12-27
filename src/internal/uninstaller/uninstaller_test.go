//go:build windows

package uninstaller

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
)

func TestInstalledAndAuxiliaryEntriesHaveNoCleanupPlan(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Example")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "Example.exe")
	if err := os.WriteFile(exe, []byte("still installed"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{InstallKind: model.InstallKindInstaller, DisplayName: "Example", RawInstallDir: dir, RawExePath: exe}
	if plan := BuildPlan(meta); plan.RecommendedFlow != "unavailable" {
		t.Fatalf("auxiliary entry without its own registration has an uninstall plan: %+v", plan)
	}
	if scan := ScanLeftovers(context.Background(), meta, nil); len(scan.Items) != 0 {
		t.Fatalf("still installed program has cleanup candidates: %+v", scan.Items)
	}
}

func TestManagedPortableCleanupRequiresDedicatedFolder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Example")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "Example.exe")
	if err := os.WriteFile(exe, []byte("portable"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{InstallKind: model.InstallKindPortable, RawInstallDir: dir, RawExePath: exe}
	if plan := BuildPlan(meta, root); plan.RecommendedFlow != "portable_direct_scan" {
		t.Fatalf("AppSync-managed portable app unavailable: %+v", plan)
	}
	res := ScanManagedPortable(meta, root, []string{root})
	if len(res.Items) != 1 || res.Items[0].Path != dir || res.Items[0].PreSelected {
		t.Fatalf("expected only the managed program directory: %+v", res.Items)
	}
	if err := VerifyPortableReady(meta, root, []string{root}); err != nil {
		t.Fatal(err)
	}
	managed := t.TempDir()
	if got := ManagedPortableDir(meta, managed, []string{root}); got != "" {
		t.Fatalf("unmarked custom folder authorized: %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".appsync-portable.json"), []byte(`{"entry":"Example.exe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := ManagedPortableDir(meta, managed, []string{root}); got != dir {
		t.Fatalf("dedicated marked folder unavailable: %s", got)
	}
	meta.Manual = true
	if got := ManagedPortableDir(meta, root, []string{root}); got != "" {
		t.Fatalf("manual shortcut accepted: %s", got)
	}
	meta.Manual = false
	meta.RawInstallDir = root
	if got := ManagedPortableDir(meta, root, []string{root}); got != "" {
		t.Fatalf("portable root accepted as a program directory: %s", got)
	}
}

func TestCleanupDetectsReplacementAtTheSamePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Example.exe")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	item := LeftoverItem{ID: "fixture", Path: path, Kind: LeftoverFile}
	before, ok := captureCleanupTarget(item, cleanupPathPolicy(nil))
	if !ok {
		t.Fatal("original target was not captured")
	}
	if err := os.Rename(path, filepath.Join(dir, "original.exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := before.file.ModTime()
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	after, ok := captureCleanupTarget(item, cleanupPathPolicy(nil))
	if !ok || before.matches(after) {
		t.Fatal("replacement executable reused the old target identity")
	}
}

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
		`D:\Windows\System32`,
		`E:\$Recycle.Bin\Example`,
		`C:\Windows.\System32`,
		`C:\Example.exe:alternate-stream`,
		`\\server\share\Example`,
		`\\?\C:\Windows\System32`,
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

func TestCleanupDirectoryNeedsAppOwnershipEvidence(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "VendorCollection")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(shared, "Example.exe")
	if err := os.WriteFile(exe, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	protected := cleanupPathPolicy([]string{root})
	meta := scanner.LocalAppMeta{DisplayName: "Example", RawInstallDir: shared, RawExePath: exe, InstallKind: model.InstallKindInstaller}
	if dir := leftoverInstallDir(meta, protected); dir != "" {
		t.Fatalf("shared location accepted as owned: %s", dir)
	}
	meta.InstallKind = model.InstallKindPortable
	if dir := leftoverInstallDir(meta, protected); dir != shared {
		t.Fatalf("portable location not found: %s", dir)
	}
	meta.Manual = true
	if dir := leftoverInstallDir(meta, protected); dir != "" {
		t.Fatalf("manual entry claimed an entire directory: %s", dir)
	}
	if _, ok := safeExistingItem(exe, LeftoverFile, protected); !ok {
		t.Fatal("standalone executable was not eligible for explicit selection")
	}
}

func TestCleanupRejectsLinkedAncestors(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "Example.exe"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(systemDir, "cmd.exe"), "/d", "/c", "mklink", "/J", link, realDir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("creating fixture directory junction: %v: %s", err, output)
	}
	if _, ok := safeExistingItem(filepath.Join(link, "Example.exe"), LeftoverFile, cleanupPathPolicy(nil)); ok {
		t.Fatal("executable accessed through a link was accepted")
	}
}

func TestStartupMatchesOnlyRegisteredExecutableTarget(t *testing.T) {
	dir := `E:\Software\Example`
	exe := filepath.Join(dir, "Example.exe")
	for _, command := range []string{`"E:\Software\Example\Example.exe" --start`, `E:\Software\Example\helper.exe --start`} {
		if !startupMatchesApp(command, dir, exe) {
			t.Errorf("missed a direct startup executable: %s", command)
		}
	}
	for _, command := range []string{`E:\Software\ExampleElse\Other.exe`, `E:\Tools\Other.exe "E:\Software\Example\data"`, `"E:\Software\Example\helper.exe" --start`} {
		if startupMatchesApp(command, "", exe) {
			t.Errorf("accepted startup by name or argument alone: %s", command)
		}
	}
	if startupMatchesApp(`E:\Software\ExampleElse\Other.exe`, dir, exe) {
		t.Fatal("directory prefix incorrectly matched its sibling")
	}
}

func TestRunRegistryValueDoesNotAllowDeletingEntireRunKey(t *testing.T) {
	const run = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	if isSafeRegistryItem(LeftoverItem{Kind: LeftoverRegKey, Path: run}) ||
		isSafeRegistryItem(LeftoverItem{Kind: LeftoverRegValue, Path: run}) ||
		!isSafeRegistryItem(LeftoverItem{Kind: LeftoverRegValue, Path: run, ValueName: "Example"}) {
		t.Fatal("startup cleanup must target only a named value")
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
