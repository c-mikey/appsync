//go:build windows

package uninstaller

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestUnavailablePlansDoNotAuthorizeSuiteOrMissingTargets(t *testing.T) {
	meta := scanner.LocalAppMeta{
		AppID: "word", DisplayName: "Word", SuiteName: "Microsoft 365 - zh-cn",
		InstallKind: model.InstallKindInstaller, ExeVersion: "16.0.123.4",
		RegKeyPath: `HKCU\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\AppSyncFixture`, UninstallString: "uninstall.exe",
	}
	plan := BuildPlan(meta)
	if plan.RecommendedFlow != "unavailable" || plan.HasUninstaller || plan.UninstallCmd != "" || plan.CanOpenInstalledApps ||
		!strings.Contains(plan.UnavailableReason, meta.SuiteName) || CanScanLeftovers(meta) || plan.Version != meta.ExeVersion {
		t.Fatalf("unsafe suite plan: %+v", plan)
	}
	plain := meta
	plain.SuiteName, plain.UninstallString = "", ""
	if SameUninstallMetadata(meta, plain) {
		t.Fatal("suite membership changes must invalidate the preview")
	}
	if p := BuildPlan(plain); p.HasUninstaller || !p.CanOpenInstalledApps || p.UnavailableReason == "" {
		t.Fatalf("no recovery path: %+v", p)
	}
	dir := t.TempDir()
	if _, _, err := resolveUninstallCommand("missing.exe", dir, dir); err != ErrMissingUninstaller {
		t.Fatalf("missing program not distinguished: %v", err)
	}
	if _, _, err := resolveUninstallCommand("invalid.dll", dir, dir); err == nil || err == ErrMissingUninstaller {
		t.Fatalf("bad target must remain a hard error: %v", err)
	}
}

func TestSplitRegisteredCommand(t *testing.T) {
	for _, tt := range []struct{ command, exe, args string }{
		{`"C:\Program Files\Example\uninstall.exe" /uninstall "quoted value"`, `C:\Program Files\Example\uninstall.exe`, `/uninstall "quoted value"`},
		{`C:\Program Files\Example\uninstall.exe /uninstall`, `C:\Program Files\Example\uninstall.exe`, `/uninstall`},
		{`MsiExec /X{12345678-1234-1234-1234-123456789ABC}`, "MsiExec", `/X{12345678-1234-1234-1234-123456789ABC}`},
		{`cmd /d /c example.exe`, "cmd", "/d /c example.exe"},
		{`"C:\Program Files\Example\uninstall.exe /uninstall`, "", ""},
	} {
		exe, args := splitWindowsCommand(tt.command)
		if exe != tt.exe || args != tt.args {
			t.Errorf("%q split into %q and %q", tt.command, exe, args)
		}
	}
}

func TestNormalizeMSIToUninstall(t *testing.T) {
	const id = "{12345678-1234-1234-1234-123456789ABC}"
	for _, args := range []string{"/I" + id, "/x " + id, "/qb /uninstall " + id + " REBOOT=Force /forcerestart"} {
		got, err := normalizeMSIUninstallArgs(args)
		if err != nil || !strings.HasPrefix(got, "/X "+id+" /norestart") || strings.Contains(got, "Force") || strings.Contains(got, "/forcerestart") {
			t.Errorf("normalize %q = %q, %v", args, got, err)
		}
	}
	for _, args := range []string{`/i example.msi`, "/qb", "/i" + id + " /x" + id, "/f " + id + " /x" + id} {
		if _, err := normalizeMSIUninstallArgs(args); err == nil {
			t.Errorf("accepted invalid MSI target %q", args)
		}
	}
}

func TestUninstallPlanQuietFallback(t *testing.T) {
	meta := scanner.LocalAppMeta{InstallKind: model.InstallKindInstaller, QuietUninstallString: "quiet.exe /quiet",
		RegKeyPath: `HKCU\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\AppSync.Uninstall.Test`}
	plan := BuildPlan(meta)
	if !plan.HasUninstaller || !plan.QuietUninstaller || plan.UninstallCmd != meta.QuietUninstallString {
		t.Fatalf("missing quiet-only plan: %+v", plan)
	}
	meta.UninstallString = "interactive.exe"
	plan = BuildPlan(meta)
	if !plan.HasUninstaller || plan.QuietUninstaller || plan.UninstallCmd != meta.UninstallString {
		t.Fatalf("interactive command did not take priority: %+v", plan)
	}
}

func TestOrdinaryUninstallCommandCanStillBeUnattended(t *testing.T) {
	const exe = `"C:\Program Files\Editor\unins000.exe"`
	for _, tail := range []string{"/VERYSILENT", "/silent /norestart", "/S", "--uninstall --silent", "--force-uninstall", `"/quiet"`, "/X{12345678-1234-1234-1234-123456789ABC} /qn", "/passive"} {
		m := scanner.LocalAppMeta{UninstallString: exe + " " + tail, QuietUninstallString: "another.exe /q"}
		if cmd, quiet := preferredUninstallCommand(m); !quiet || cmd != m.UninstallString {
			t.Errorf("did not warn before %q", tail)
		}
	}
	for _, cmd := range []string{exe, exe + " --uninstall", exe + ` /log="C:\App Data\silent.log"`, exe + " --silent=false", `C:\Program Files\Quiet\uninstall.exe /standard`} {
		if _, quiet := preferredUninstallCommand(scanner.LocalAppMeta{UninstallString: cmd}); quiet {
			t.Errorf("unexpected warning: %q", cmd)
		}
	}
}

func TestRegisteredLauncherReportsActualChildExitAndLaunchFailure(t *testing.T) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Run a Windows shell that only returns a code. No uninstall command runs.
	powershell := filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	exited, err := executeRegisteredUninstaller(ctx, systemDir, powershell, "-NoProfile -WindowStyle Hidden -Command exit 1602")
	if err != nil || exited != (standardLaunchResult{State: "exited", Code: 1602}) {
		t.Fatalf("child exit: %+v, %v", exited, err)
	}
	missing := filepath.Join(t.TempDir(), "missing-uninstaller.exe")
	failed, err := executeRegisteredUninstaller(ctx, systemDir, missing, "")
	if err != nil || failed.State != "launch_failed" || failed.Code == 0 {
		t.Fatalf("missing executable: %+v, %v", failed, err)
	}
}

func TestStandardUninstallOnlyScansAfterVerifiedExit(t *testing.T) {
	for _, tt := range []struct {
		launch      standardLaunchResult
		remaining   string
		check       bool
		ok, skipped bool
	}{
		{standardLaunchResult{"launch_failed", 2}, "", false, false, false},
		{standardLaunchResult{"launch_failed", 1223}, "", false, false, true},
		{standardLaunchResult{"exited", 1602}, "", false, false, true},
		{standardLaunchResult{"exited", 3010}, "", false, false, false},
		{standardLaunchResult{"exited", 1641}, "", false, false, false},
		{standardLaunchResult{"exited", 1618}, "", false, false, false},
		{standardLaunchResult{"exited", 0}, "主程序仍存在", true, false, false},
		{standardLaunchResult{"exited", 0}, "", true, true, false},
	} {
		called := false
		got := assessStandardUninstall(tt.launch, func() string { called = true; return tt.remaining })
		pending := tt.launch.State == "exited" && tt.launch.Code == 0 && tt.remaining != ""
		if called != tt.check || got.Success != tt.ok || got.Skipped != tt.skipped || got.ExitCode != tt.launch.Code || got.ReviewPending != pending {
			t.Errorf("%+v: check = %v, result = %+v", tt, called, got)
		}
	}
}

func TestWin32RemovalEvidenceChecksExistingProgram(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "example.exe")
	if err := os.WriteFile(exe, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{RawExePath: exe}
	if message := win32RemovalEvidence(meta); !strings.Contains(message, "主程序仍存在") {
		t.Fatalf("present executable was not detected: %q", message)
	}
	meta.RawExePath = filepath.Join(filepath.Dir(exe), "gone.exe")
	if message := win32RemovalEvidence(meta); message != "" {
		t.Fatalf("absent executable was not recognized: %q", message)
	}
	meta.RawExePath = ""
	if win32RemovalEvidence(meta) == "" {
		t.Fatal("uninstall confirmed without evidence")
	}
}

func TestWin32UninstallIsolatedRegistration(t *testing.T) {
	if os.Getenv("APPSYNC_TEST_WIN32_FIXTURE") != "1" {
		t.Skip("requires an explicit isolated Windows uninstall check")
	}
	const parent = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`
	dir := t.TempDir()
	exe := filepath.Join(dir, "AppSyncTestEntry.exe")
	if err := os.WriteFile(exe, []byte("temporary AppSync test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	name := parent + "AppSync.IsolatedTest." + time.Now().Format("20060102150405.000000000")
	key, existing, err := registry.CreateKey(registry.CURRENT_USER, name, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	if existing {
		key.Close()
		t.Fatal("fixture registry key unexpectedly already exists")
	}
	t.Cleanup(func() {
		if key != 0 {
			key.Close()
		}
		if err := registry.DeleteKey(registry.CURRENT_USER, name); err != nil && err != registry.ErrNotExist {
			t.Errorf("removing isolated fixture registration: %v", err)
		}
	})
	if err := key.SetStringValue("DisplayName", "AppSync isolated uninstall fixture"); err != nil {
		t.Fatal(err)
	}
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	launcher := `"` + filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe") + `" -NoProfile -WindowStyle Hidden -EncodedCommand `
	t.Setenv("APPSYNC_ISOLATED_TEST_EXE", exe)
	t.Setenv("APPSYNC_ISOLATED_TEST_REGKEY", `HKCU:\`+name)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	meta := scanner.LocalAppMeta{
		DisplayName: "AppSync isolated uninstall fixture",
		InstallKind: model.InstallKindInstaller,
		RawExePath:  exe,
		RegKeyPath:  `HKCU\` + name,
	}
	runFixture := func() StandardUninstallResult {
		target, _ := captureWin32Target(meta, systemDir)
		return target.RunStandardUninstall(ctx, meta)
	}
	meta.UninstallString = launcher + encodedFixturePowerShell("exit 1602")
	if err := key.SetStringValue("UninstallString", meta.UninstallString); err != nil {
		t.Fatal(err)
	}
	if err := key.SetDWordValue("NoRemove", 1); err != nil {
		t.Fatal(err)
	}
	blocked := runFixture()
	if blocked.Success || blocked.Skipped || BuildPlan(meta).RecommendedFlow != "unavailable" {
		t.Fatalf("Windows-protected fixture was offered for uninstall: %+v", blocked)
	}
	if err := key.DeleteValue("NoRemove"); err != nil {
		t.Fatal(err)
	}
	canceled := runFixture()
	if canceled.Success || !canceled.Skipped || canceled.ExitCode != 1602 {
		t.Fatalf("fixture cancellation: %+v", canceled)
	}

	meta.UninstallString = launcher + encodedFixturePowerShell("exit 0")
	if err := key.SetStringValue("UninstallString", meta.UninstallString); err != nil {
		t.Fatal(err)
	}
	unverified := runFixture()
	if unverified.Success || unverified.ExitCode != 0 ||
		!strings.Contains(unverified.Message, "卸载登记仍存在") || !strings.Contains(unverified.Message, "主程序仍存在") {
		t.Fatalf("fixture unverified exit: %+v", unverified)
	}

	meta.UninstallString = launcher + encodedFixturePowerShell(`
$ErrorActionPreference = 'Stop'
Remove-Item -LiteralPath $env:APPSYNC_ISOLATED_TEST_EXE
Remove-Item -LiteralPath $env:APPSYNC_ISOLATED_TEST_REGKEY
exit 0
`)
	if err := key.SetStringValue("UninstallString", meta.UninstallString); err != nil {
		t.Fatal(err)
	}
	key.Close()
	key = 0
	removed := runFixture()
	if !removed.Success || removed.Skipped || removed.ExitCode != 0 {
		t.Fatalf("fixture verified removal: %+v", removed)
	}
}

func encodedFixturePowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for index, unit := range units {
		binary.LittleEndian.PutUint16(buf[index*2:], unit)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
