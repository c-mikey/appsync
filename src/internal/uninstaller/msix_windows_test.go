//go:build windows

package uninstaller

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
)

func TestMSIXAndUnknownPlansExcludeDirectoryCleanup(t *testing.T) {
	for _, test := range []struct {
		name, family, flow string
		kind               model.InstallKind
	}{
		{"MSIX", "Example.App_abcdefghijklm", "msix_only", model.InstallKindMSIX},
		{"MSIX without publisher identity", "Example.App", "unavailable", model.InstallKindMSIX},
		{"system store", "Microsoft.WindowsStore_8wekyb3d8bbwe", "unavailable", model.InstallKindMSIX},
		{"removable Windows tool", "Microsoft.WindowsCalculator_8wekyb3d8bbwe", "unavailable", model.InstallKindMSIX},
		{"independent Microsoft app", "Microsoft.Office.OneNote_8wekyb3d8bbwe", "msix_only", model.InstallKindMSIX},
		{"unclassified executable", "", "unavailable", model.InstallKindUnknown},
		{"legacy empty kind", "", "unavailable", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			meta := scanner.LocalAppMeta{
				InstallKind: test.kind, MSIXFamily: test.family,
				RawInstallDir: t.TempDir(), UninstallString: "unregistered-installer.exe",
			}
			plan := BuildPlan(meta)
			if plan.RecommendedFlow != test.flow || plan.HasUninstaller != (test.flow == "msix_only") ||
				plan.InstallDir != "" || plan.UninstallCmd != "" {
				t.Fatalf("unsafe uninstall plan: %+v", plan)
			}
			if CanScanLeftovers(meta) || len(ScanLeftovers(context.Background(), meta, nil).Items) != 0 {
				t.Fatal("directory cleanup allowed")
			}
		})
	}
}

func TestMSIXRemovalUsesVerifiedSingleCurrentUserTarget(t *testing.T) {
	const family = "Example.App_abcdefghijklm"
	const main = "Example.App_1.0.0.0_x64__abcdefghijklm"
	const bundle = "Example.App_1.0.0.0_neutral_~_abcdefghijklm"
	const wrongPublisher = "Example.App_1.0.0.0_x64__zyxwvutsrqpon"
	windowsDir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		t.Fatal(err)
	}
	type packageFixture struct {
		Name, PackageFamilyName, PackageFullName, InstallLocation, SignatureKind, Status string
		IsBundle, NonRemovable                                                           bool
	}
	fixture := func(family, fullName string, isBundle bool) packageFixture {
		return packageFixture{
			Name: "Example.App", PackageFamilyName: family, PackageFullName: fullName, IsBundle: isBundle,
			InstallLocation: `C:\Program Files\WindowsApps\` + fullName, SignatureKind: "Store", Status: "Ok",
		}
	}
	target := fixture(family, main, false)
	parent := fixture(family, bundle, true)
	other := fixture("Example.App_zyxwvutsrqpon", wrongPublisher, false)
	updated := fixture(family, "Example.App_2.0.0.0_x64__abcdefghijklm", false)
	protected := target
	protected.NonRemovable = true
	system := target
	system.InstallLocation = windowsDir + `\SystemApps\Example.App`
	const mockModule = `
$ErrorActionPreference = 'Stop'
New-Module -Name Appx -ScriptBlock {
  $script:removed = $false
  function Get-AppxPackage {
    [CmdletBinding()]
    param([string]$Name, [string[]]$PackageTypeFilter)
    if ($Name -ne 'Example.App' -or $PackageTypeFilter.Count -ne 2) { throw 'unexpected enumeration' }
    foreach ($pkg in (ConvertFrom-Json $env:APPSYNC_TEST_MSIX_PACKAGES)) {
      if (!$script:removed -or $env:APPSYNC_TEST_MSIX_STILL_PRESENT -eq 'true' -or $pkg.PackageFamilyName -ine $env:APPSYNC_MSIX_FAMILY) {
        $pkg
      }
    }
  }
  function Remove-AppxPackage {
    [CmdletBinding(SupportsShouldProcess)]
    param([string]$Package)
    if ($script:removed -or $Package -cne $env:APPSYNC_TEST_MSIX_TARGET) { throw 'unsafe removal was attempted' }
    $script:removed = $true
  }
} | Import-Module
if ((Get-Command Appx\Remove-AppxPackage).CommandType -ne 'Function') { throw 'mock package manager unavailable' }
`
	for _, test := range []struct {
		name         string
		packages     []packageFixture
		target       string
		stillPresent bool
		exitCode     int
	}{
		{"same name and different publisher", []packageFixture{other}, "", false, 10},
		{"standalone package", []packageFixture{other, target}, main, false, 0},
		{"bundle parent", []packageFixture{other, target, parent}, bundle, false, 0},
		{"ambiguous main packages", []packageFixture{target, updated}, "", false, 11},
		{"non-removable package", []packageFixture{protected}, "", false, 12},
		{"system directory", []packageFixture{system}, "", false, 12},
		{"registered after removal", []packageFixture{target}, main, true, 13},
		{"replaced main package", []packageFixture{updated}, main, false, 14},
		{"replaced bundle", []packageFixture{target}, bundle, false, 14},
	} {
		t.Run(test.name, func(t *testing.T) {
			data, err := json.Marshal(test.packages)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("APPSYNC_TEST_MSIX_PACKAGES", string(data))
			t.Setenv("APPSYNC_TEST_MSIX_TARGET", test.target)
			t.Setenv("APPSYNC_TEST_MSIX_STILL_PRESENT", "false")
			if test.stillPresent {
				t.Setenv("APPSYNC_TEST_MSIX_STILL_PRESENT", "true")
			}
			got := executeMSIXUninstall(context.Background(), family, windowsDir, mockModule+msixUninstallScript,
				msixRemovalTarget{Main: main, Removal: test.target})
			if got.ExitCode != test.exitCode || got.Success != (test.exitCode == 0) || got.Skipped != (test.exitCode == 10) {
				t.Fatalf("expected exit %d, got %+v", test.exitCode, got)
			}
		})
	}
}
