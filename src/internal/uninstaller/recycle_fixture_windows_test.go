//go:build windows

package uninstaller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsRecycleBinIsolatedFixture(t *testing.T) {
	if os.Getenv("APPSYNC_TEST_RECYCLE_FIXTURE") != "1" {
		t.Skip("requires an explicit isolated Recycle Bin check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	name := "AppSync-Recycle-Test-" + time.Now().Format("20060102150405.000000000")
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("temporary AppSync test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := moveToRecycleBin(ctx, path); err != nil {
		t.Fatal(err)
	}
	powershell, err := systemPowerShell(ctx, `
$ErrorActionPreference = 'Stop'
$shell = New-Object -ComObject Shell.Application
$matches = @($shell.Namespace(10).Items() | Where-Object {
  $_.Name -eq $env:APPSYNC_RECYCLE_FIXTURE -and $_.ExtendedProperty('System.Recycle.DeletedFrom') -eq $env:APPSYNC_RECYCLE_FIXTURE_DIR
})
if ($matches.Count -ne 1) { exit 1 }
Write-Output 'APPSYNC_FIXTURE_FOUND'
$matches[0].InvokeVerb('undelete')
`)
	if err != nil {
		t.Fatal(err)
	}
	powershell.Env = append(os.Environ(), "APPSYNC_RECYCLE_FIXTURE="+name, "APPSYNC_RECYCLE_FIXTURE_DIR="+dir)
	output, err := powershell.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "APPSYNC_FIXTURE_FOUND" {
		t.Fatalf("isolated file was not found in the Recycle Bin: %q, %v", output, err)
	}
	for attempts := 0; attempts < 20; attempts++ {
		if _, err := os.Lstat(path); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("isolated file was sent to the Recycle Bin but could not be restored automatically")
}
