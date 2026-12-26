//go:build windows

package uninstaller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

var msixFamilyPattern = regexp.MustCompile(`(?i)^[a-z0-9.-]{3,50}_[a-z0-9]{13}$`)
var msixFullNamePattern = regexp.MustCompile(`(?i)^[a-z0-9.-]{3,50}_[0-9.]+_[a-z0-9]+_[a-z0-9.~\-]*_[a-z0-9]{13}$`)

type msixRemovalTarget struct {
	Main, Removal string
}

func isRemovableMSIXFamily(family string) bool {
	if !msixFamilyPattern.MatchString(family) {
		return false
	}
	switch strings.ToLower(family) {
	case "microsoft.windowsstore_8wekyb3d8bbwe", "microsoft.storepurchaseapp_8wekyb3d8bbwe",
		"microsoft.desktopappinstaller_8wekyb3d8bbwe", "microsoft.sechealthui_8wekyb3d8bbwe":
		return false
	}
	return true
}

const loadSystemAppxModule = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Import-Module (Join-Path $PSHOME 'Modules\Appx\Appx.psd1') -ErrorAction Stop
`

const msixUninstallScript = `
$family = $env:APPSYNC_MSIX_FAMILY
$name = ($family -split '_', 2)[0]
$windowsDir = [IO.Path]::GetFullPath($env:APPSYNC_MSIX_WINDOWS_DIR).TrimEnd('\')

function Find-TargetPackages {
  Appx\Get-AppxPackage -Name $name -PackageTypeFilter Main,Bundle -ErrorAction Stop | Where-Object {
    $_.PackageFamilyName -ieq $family
  }
}

$packages = @(Find-TargetPackages)
if ($packages.Count -eq 0) { exit 10 }
$main = @($packages | Where-Object { !$_.IsBundle })
$bundles = @($packages | Where-Object { $_.IsBundle })
if ($main.Count -ne 1 -or $bundles.Count -gt 1) { exit 11 }

foreach ($pkg in $packages) {
  if ($pkg.Name -ine $name -or !$pkg.PackageFullName -or !$pkg.InstallLocation -or
      $pkg.NonRemovable -or $pkg.IsFramework -or $pkg.IsResourcePackage -or $pkg.IsPartiallyStaged -or
      $pkg.IsDevelopmentMode -or $pkg.SignatureKind -eq 'System' -or $pkg.Status -ne 'Ok' -or
      ![IO.Path]::IsPathRooted($pkg.InstallLocation)) { exit 12 }
  $location = [IO.Path]::GetFullPath($pkg.InstallLocation).TrimEnd('\')
  if ($location -ieq $windowsDir -or $location.StartsWith($windowsDir + '\', [StringComparison]::OrdinalIgnoreCase)) { exit 12 }
}

# Windows services the main package through its parent when it belongs to a bundle.
$target = $main[0]
if ($bundles.Count -eq 1) { $target = $bundles[0] }
if ($env:APPSYNC_MSIX_PREVIEW -eq '1') {
  [PSCustomObject]@{ Main = $main[0].PackageFullName; Removal = $target.PackageFullName } | ConvertTo-Json -Compress
  exit 0
}
if ($main[0].PackageFullName -ine $env:APPSYNC_MSIX_EXPECTED_MAIN -or
    $target.PackageFullName -ine $env:APPSYNC_MSIX_EXPECTED_REMOVAL) { exit 14 }
Appx\Remove-AppxPackage -Package $target.PackageFullName -Confirm:$false -ErrorAction Stop | Out-Null
if (@(Find-TargetPackages).Count -gt 0) { exit 13 }
Write-Output 'APPSYNC_MSIX_REMOVED'
exit 0
`

func captureMSIXTarget(ctx context.Context, family, version string) (msixRemovalTarget, error) {
	if !isRemovableMSIXFamily(family) || version == "" {
		return msixRemovalTarget{}, errChangedInstallation
	}
	windowsDir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return msixRemovalTarget{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := msixRemovalCommand(ctx, family, windowsDir, loadSystemAppxModule+msixUninstallScript)
	cmd.Env = append(cmd.Env, "APPSYNC_MSIX_PREVIEW=1")
	out, err := cmd.Output()
	var target msixRemovalTarget
	name, _, _ := strings.Cut(family, "_")
	if err != nil || json.Unmarshal(out, &target) != nil || !target.valid() ||
		!strings.HasPrefix(strings.ToLower(target.Main), strings.ToLower(name+"_"+version+"_")) {
		return msixRemovalTarget{}, errChangedInstallation
	}
	return target, nil
}

func (target msixRemovalTarget) valid() bool {
	return msixFullNamePattern.MatchString(target.Main) && msixFullNamePattern.MatchString(target.Removal)
}

func runMSIXUninstall(ctx context.Context, family string, target msixRemovalTarget) StandardUninstallResult {
	if !isRemovableMSIXFamily(family) || !target.valid() {
		return StandardUninstallResult{ExitCode: -1, Message: "未能确认可卸载的 Store 应用包"}
	}
	windowsDir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return StandardUninstallResult{ExitCode: -1, Message: "无法定位 Windows 系统目录"}
	}
	return executeMSIXUninstall(ctx, family, windowsDir, loadSystemAppxModule+msixUninstallScript, target)
}

func msixRemovalCommand(ctx context.Context, family, windowsDir, script string) *exec.Cmd {
	powershell := filepath.Join(windowsDir, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "APPSYNC_MSIX_FAMILY="+family, "APPSYNC_MSIX_WINDOWS_DIR="+windowsDir)
	return cmd
}

func executeMSIXUninstall(ctx context.Context, family, windowsDir, script string, target msixRemovalTarget) StandardUninstallResult {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := msixRemovalCommand(ctx, family, windowsDir, script)
	cmd.Env = append(cmd.Env, "APPSYNC_MSIX_PREVIEW=0", "APPSYNC_MSIX_EXPECTED_MAIN="+target.Main, "APPSYNC_MSIX_EXPECTED_REMOVAL="+target.Removal)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return StandardUninstallResult{ExitCode: -1, Message: "卸载已中断，当前状态无法确认，请刷新软件清单"}
	}
	if err == nil && strings.TrimSpace(string(out)) == "APPSYNC_MSIX_REMOVED" {
		return StandardUninstallResult{Success: true, Message: "Store 应用已从当前 Windows 账户卸载"}
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return StandardUninstallResult{ExitCode: -1, Message: "无法确认 Windows 已卸载此应用"}
	}
	result := StandardUninstallResult{ExitCode: exitErr.ExitCode()}
	switch result.ExitCode {
	case 10:
		result.Skipped = true
		result.Message = "当前 Windows 账户中未找到此应用，请刷新软件清单"
	case 11:
		result.Message = "无法确定唯一的应用包，卸载已停止"
	case 12:
		result.Message = "此应用包由系统保护或当前状态无法卸载"
	case 13:
		result.Message = "Windows 仍检测到此应用包，卸载尚未完成"
	case 14:
		result.Message = errChangedInstallation.Error()
	default:
		result.Message = fmt.Sprintf("Windows 未完成应用卸载（退出码 %d）", result.ExitCode)
	}
	return result
}
