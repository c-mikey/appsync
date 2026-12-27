//go:build windows

package uninstaller

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestCleanupChecksOriginalAndExpandedProfilePaths(t *testing.T) {
	base := t.TempDir()
	full, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "Application data")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	policy := cleanupPathPolicy(nil)
	if _, ok := safeExistingItem(dir, LeftoverDir, policy); !ok {
		t.Fatalf("could not review a normal folder under the current profile: %q", dir)
	}
	policy.restricted = append(policy.restricted, full)
	if _, ok := safeExistingItem(dir, LeftoverDir, policy); ok {
		t.Fatal("short profile name bypassed a protected long path")
	}
	other := filepath.Join(filepath.Dir(os.Getenv("USERPROFILE")), "UnrelatedProfile", "Application data")
	if policy.allows(other, LeftoverDir) {
		t.Fatal("a different user profile was permitted")
	}
}

func TestCleanupKeepsPersonalSubdirectories(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	protected := buildProtectedRoots(nil)
	for _, folder := range []string{"Documents", "Downloads", "Pictures", "Videos", "Music", "Desktop", "Saved Games"} {
		path := filepath.Join(profile, folder, "Example")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if IsSafeDeletablePath(path, protected) {
			t.Errorf("personal data could be selected for cleanup: %s", path)
		}
	}
}

func TestManagedPortableUnmarkedFolderDoesNotClaimAnotherProgram(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Shared Programs")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, "Example.exe")
	for _, name := range []string{main, filepath.Join(dir, "Other Product.exe")} {
		if err := os.WriteFile(name, []byte("portable fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	meta := scanner.LocalAppMeta{InstallKind: model.InstallKindPortable, RawInstallDir: dir, RawExePath: main}
	if ManagedPortableDir(meta, root, []string{root}) != "" {
		t.Fatal("a legacy folder with multiple standalone programs was treated as an owned app directory")
	}
}

func TestCleanupKeepsTheBackingDirectoryOfRedirectedPersonalData(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profile")
	backing := filepath.Join(root, "backing")
	app := filepath.Join(backing, "Example")
	for _, dir := range []string{profile, app} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(system, "cmd.exe"), "/d", "/c", "mklink", "/J", filepath.Join(profile, "Documents"), backing)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("could not create fixture junction: %v: %s", err, out)
	}
	t.Setenv("USERPROFILE", profile)
	if IsSafeDeletablePath(app, nil) {
		t.Fatal("cleanup could reach personal data through the folder's backing path")
	}
}

func TestCleanupDetectsNestedReplacementWithIdenticalMetadata(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(work, "Example")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "preferences.json")
	if err := os.WriteFile(path, []byte(`{"theme":"light"}`), 0600); err != nil {
		t.Fatal(err)
	}
	item := LeftoverItem{Path: dir, Kind: LeftoverDir}
	policy := cleanupPathPolicy(nil)
	before, ok := captureCleanupTarget(item, policy)
	if !ok {
		t.Fatal("could not capture the original tree")
	}
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(work, "original.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"theme":"other"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, before.file.ModTime(), before.file.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, ok := captureCleanupTarget(item, policy)
	if !ok {
		t.Fatal("could not capture the replacement tree")
	}
	if before.matches(after) {
		t.Fatal("cleanup accepted a replaced descendant with the same name, size and timestamps")
	}
}

func TestCleanupDataScanLimitsVendorDirectoryToMatchingProduct(t *testing.T) {
	data := t.TempDir()
	t.Setenv("APPDATA", data)
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ProgramData", "")
	for _, name := range []string{`Google\Chrome`, `Google\Drive`, `Acme\Acme`, `Acme\Shared`} {
		if err := os.MkdirAll(filepath.Join(data, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	policy := cleanupPathPolicy(nil)
	for _, c := range []struct{ app, publisher, want string }{
		{"Chrome", "Google LLC", `Google\Chrome`},
		{"Acme", "Acme, Inc.", `Acme\Acme`},
	} {
		items := windowsDataLeftovers(extractSafeMatchNames(c.app, ""), extractSafePublisherNames(c.publisher), policy)
		if len(items) != 1 || items[0].Path != filepath.Join(data, c.want) || items[0].PreSelected {
			t.Fatalf("%s matched a vendor parent, a sibling or no app: %+v", c.app, items)
		}
	}
	if IsSafeDeletableRegKey(`HKCU\Software\Google`) || !IsSafeDeletableRegKey(`HKCU\Software\Google\Chrome`) {
		t.Fatal("registry cleanup did not separate an application key from its shared vendor parent")
	}
}

func TestCleanupRunBackupContainsOnlyTheSelectedValue(t *testing.T) {
	const run = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	const command = `"%LOCALAPPDATA%\Example\Example.exe" --once`
	value := []byte{registry.EXPAND_SZ}
	for _, unit := range utf16.Encode([]rune(command + "\x00")) {
		value = binary.LittleEndian.AppendUint16(value, unit)
	}
	item := LeftoverItem{Kind: LeftoverRegValue, Path: run, ValueName: `Example "Autostart"`, snapshot: targetSnapshot{metadata: string(value)}}
	if got := runValueCommand(item.snapshot); got != command {
		t.Fatalf("stored startup path changed: %q", got)
	}
	file := filepath.Join(t.TempDir(), "single-value.reg")
	if err := backupWindowsRegistryItem(context.Background(), item, file); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(file)
	if err != nil || len(encoded) < 2 || encoded[0] != 0xff || encoded[1] != 0xfe {
		t.Fatalf("missing UTF-16 registry backup: %v", err)
	}
	units := make([]uint16, (len(encoded)-2)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(encoded[2+i*2:])
	}
	text := string(utf16.Decode(units))
	if !strings.Contains(text, `"Example \"Autostart\""=hex(2):`) || strings.Count(text, "=hex(") != 1 {
		t.Fatalf("backup did not contain exactly the selected expandable value: %s", text)
	}
	item.ValueName = "Example\nInjected"
	if _, err := runValueExport(item); err == nil {
		t.Fatal("accepted an unsafe registry value name")
	}
}

func TestUninstallRejectsDifferentMSIProductAndIncompleteExitReport(t *testing.T) {
	const match = "{11111111-2222-3333-4444-555555555555}"
	const other = "{11111111-2222-3333-4444-555555555556}"
	const registration = `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\` + match
	const msi = `C:\Windows\System32\msiexec.exe`
	if err := verifyMSIRegistrationTarget(registration, msi, "/X "+match); err != nil {
		t.Fatal(err)
	}
	if err := verifyMSIRegistrationTarget(registration, msi, "/X "+other); err == nil {
		t.Fatal("registered MSI entry could remove a different product")
	}
	if _, err := readStandardLaunchResult([]byte(`{"state":"exited"}`)); err == nil {
		t.Fatal("an incomplete process result was accepted as a successful exit")
	}
	if result, err := readStandardLaunchResult([]byte(`{"state":"exited","code":0}`)); err != nil || result.Code != 0 {
		t.Fatalf("genuine zero exit code was lost: %+v, %v", result, err)
	}
}

func TestStoreUninstallTargetRequiresTheSameFamilyForTheMainPackageAndBundle(t *testing.T) {
	const family = "Example.App_abcdefghijklm"
	target := msixRemovalTarget{Main: "Example.App_1.0.0.0_x64__abcdefghijklm", Removal: "Example.App_1.0.0.0_neutral_~_abcdefghijklm"}
	if !target.validForFamily(family) {
		t.Fatal("valid main and bundle were rejected")
	}
	target.Removal = "Example.App_1.0.0.0_neutral_~_zyxwvutsrqpon"
	if target.validForFamily(family) {
		t.Fatal("validated a bundle from another publisher")
	}
}

func TestCleanupDoesNotCommitWithoutAnUnchangedBackupTarget(t *testing.T) {
	const run = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	item := LeftoverItem{Kind: LeftoverRegValue, Path: run, ValueName: "Example", snapshot: targetSnapshot{metadata: "original"}}
	for _, mode := range []string{"backup error", "replaced after backup", "ready"} {
		t.Run(mode, func(t *testing.T) {
			var backup, remove bool
			ops := windowsCleanupOperations{
				capture: func(it LeftoverItem, _ windowsCleanupPaths) (targetSnapshot, bool) {
					if backup && mode == "replaced after backup" {
						return targetSnapshot{metadata: "replacement"}, true
					}
					return it.snapshot, true
				},
				export: func(_ context.Context, it LeftoverItem, file string) error {
					backup = true
					if mode == "backup error" {
						return errors.New("fixture backup failure")
					}
					return os.WriteFile(file, []byte(it.ValueName), 0600)
				},
				remove: func(_ context.Context, it LeftoverItem) error {
					remove = true
					if !backup || it.ValueName != item.ValueName {
						t.Fatalf("unsafe registry removal: %+v", it)
					}
					return nil
				},
			}
			result := cleanWindowsLeftovers(context.Background(), t.TempDir(), "example", []LeftoverItem{item}, nil, func(LeftoverItem) error { return nil }, ops)
			if !backup || remove != (mode == "ready") || len(result.Details) != 1 || result.Details[0].ValueName != item.ValueName || result.Details[0].Success != remove {
				t.Fatalf("unexpected cleanup result: %+v, backup=%v, remove=%v", result, backup, remove)
			}
		})
	}
}

func TestCleanupUsesTheFinalFileCheckBeforeMovingToQuarantine(t *testing.T) {
	for _, change := range []bool{false, true} {
		name := "approved file"
		if change {
			name = "changed after review"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "preferences.json")
			quarantine := filepath.Join(root, "quarantine.json")
			if err := os.WriteFile(file, []byte(`{"theme":"light"}`), 0600); err != nil {
				t.Fatal(err)
			}
			item := LeftoverItem{Kind: LeftoverFile, Path: file}
			snapshot, ok := captureCleanupTarget(item, cleanupPathPolicy(nil))
			if !ok {
				t.Fatal("could not review the fixture file")
			}
			item.snapshot = snapshot
			ops := windowsCleanupOperations{
				capture: captureCleanupTarget,
				recycle: func(_ context.Context, path string, checks ...func() error) error {
					if change {
						if err := os.WriteFile(path, []byte(`{"theme":"other"}`), 0600); err != nil {
							t.Fatal(err)
						}
						stamp := snapshot.file.ModTime()
						if err := os.Chtimes(path, stamp, stamp); err != nil {
							t.Fatal(err)
						}
					}
					for _, check := range checks {
						if err := check(); err != nil {
							return err
						}
					}
					return os.Rename(path, quarantine)
				},
			}
			result := cleanWindowsLeftovers(context.Background(), root, "example", []LeftoverItem{item}, nil, func(LeftoverItem) error { return nil }, ops)
			if change {
				if data, err := os.ReadFile(file); err != nil || string(data) != `{"theme":"other"}` || result.FailedCount != 1 {
					t.Fatalf("changed file was not left in place: %+v, %q, %v", result, data, err)
				}
			} else if data, err := os.ReadFile(quarantine); err != nil || string(data) != `{"theme":"light"}` || result.DeletedCount != 1 {
				t.Fatalf("approved file could not be recovered: %+v, %q, %v", result, data, err)
			}
		})
	}
}
