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

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func preferredUninstallCommand(meta scanner.LocalAppMeta) (command string, quiet bool) {
	if interactive := strings.TrimSpace(meta.UninstallString); interactive != "" {
		_, args := splitWindowsCommand(interactive)
		return interactive, quietUninstallArguments(args) || interactive == strings.TrimSpace(meta.QuietUninstallString)
	}
	quietCommand := strings.TrimSpace(meta.QuietUninstallString)
	return quietCommand, quietCommand != ""
}

// Publishers sometimes put unattended switches in the ordinary uninstall
// command. Warn before launch without editing the vendor's arguments.
func quietUninstallArguments(args string) bool {
	parts, err := windows.DecomposeCommandLine("uninstall.exe " + args)
	if err != nil || len(parts) == 0 {
		return true
	}
	for _, arg := range parts[1:] {
		switch strings.ToLower(arg) {
		case "/s", "/silent", "/verysilent", "/quiet", "/passive", "/q", "/qn", "/qn+", "/qb", "/qb!", "/qb-", "/qb!-", "/qb-!", "/qr",
			"-s", "-silent", "-verysilent", "-quiet", "-q", "--silent", "--quiet", "--silent=true", "--force-uninstall":
			return true
		}
	}
	return false
}

// RunStandardUninstall runs the registered uninstaller, waits for its result,
// then checks the recorded installation before offering post-uninstall cleanup.
func (target UninstallTarget) RunStandardUninstall(ctx context.Context, meta scanner.LocalAppMeta, _ ...string) StandardUninstallResult {
	if meta.Manual {
		return StandardUninstallResult{ExitCode: -1, Message: "手动添加的入口没有独立卸载方案"}
	}
	if meta.InstallKind == model.InstallKindMSIX {
		return runMSIXUninstall(ctx, meta.MSIXFamily, target.msix)
	}
	if meta.InstallKind != model.InstallKindInstaller && meta.InstallKind != model.InstallKindPortable {
		return StandardUninstallResult{ExitCode: -1, Message: "尚未确认软件的安装方式，无法执行卸载"}
	}
	if !CanScanLeftovers(meta) {
		return StandardUninstallResult{ExitCode: -1, Message: "此软件的卸载受 Windows 保护"}
	}
	raw, _ := preferredUninstallCommand(meta)
	if raw == "" {
		return StandardUninstallResult{Skipped: true, ExitCode: -1, Message: "此软件没有登记标准卸载程序"}
	}
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return StandardUninstallResult{ExitCode: -1, Message: "无法定位 Windows 系统目录"}
	}
	current, err := captureWin32Target(meta, systemDir)
	if err != nil || !target.sameWin32(current) {
		return StandardUninstallResult{ExitCode: -1, Message: errChangedInstallation.Error()}
	}

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	launch, err := executeRegisteredUninstaller(runCtx, systemDir, target.exe, target.args)
	if runCtx.Err() != nil {
		return StandardUninstallResult{ExitCode: -1, Message: "等待卸载程序结束时已中断，程序可能仍在运行，请检查后刷新清单"}
	}
	if err != nil {
		return StandardUninstallResult{ExitCode: -1, Message: "未能获取卸载程序结果，请检查卸载程序和 Windows 提示"}
	}
	return assessStandardUninstall(launch, func() string { return verifyWin32Removal(ctx, meta) })
}

var (
	unquotedUninstaller = regexp.MustCompile(`(?i)^([^"\r\n]+?\.exe)([ \t]+|$)`)
	msiProductCode      = regexp.MustCompile(`(?i)^\{[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\}$`)
)

func splitWindowsCommand(cmdLine string) (string, string) {
	s := strings.TrimSpace(cmdLine)
	if strings.ContainsAny(s, "\x00\r\n") || s == "" {
		return "", ""
	}
	if strings.HasPrefix(s, `"`) {
		end := strings.IndexByte(s[1:], '"') + 1
		if end <= 1 || (end+1 < len(s) && s[end+1] != ' ' && s[end+1] != '\t') {
			return "", ""
		}
		return s[1:end], strings.TrimSpace(s[end+1:])
	}
	if filepath.IsAbs(s) {
		if match := unquotedUninstaller.FindStringSubmatch(s); len(match) == 3 {
			return match[1], strings.TrimSpace(s[len(match[0]):])
		}
	}
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimSpace(s[i:])
	}
	return s, ""
}

func resolveUninstallCommand(raw, installDir, systemDir string) (string, string, error) {
	raw, err := registry.ExpandString(raw)
	if err != nil {
		return "", "", errors.New("无法展开卸载命令中的 Windows 路径")
	}
	exe, args := splitWindowsCommand(raw)
	switch strings.ToLower(exe) {
	case "msiexec", "msiexec.exe", "rundll32", "rundll32.exe", "cmd", "cmd.exe",
		"wscript", "wscript.exe", "cscript", "cscript.exe":
		if filepath.Ext(exe) == "" {
			exe += ".exe"
		}
		exe = filepath.Join(systemDir, exe)
	default:
		if !filepath.IsAbs(exe) && filepath.IsLocal(exe) && filepath.Base(exe) == exe && localWindowsPath(installDir) {
			exe = filepath.Join(installDir, exe)
		}
	}
	if !localWindowsPath(exe) || !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return "", "", errors.New("无法确认卸载程序的本机可执行文件路径")
	}
	exe = filepath.Clean(exe)
	info, err := os.Stat(exe)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", ErrMissingUninstaller
	}
	if strings.EqualFold(filepath.Base(exe), "msiexec.exe") {
		windowsDir := filepath.Dir(systemDir)
		exeDir := filepath.Dir(exe)
		if !strings.EqualFold(exeDir, systemDir) && !strings.EqualFold(exeDir, filepath.Join(windowsDir, "SysWOW64")) {
			return "", "", errors.New("无法确认 Windows Installer 的系统路径")
		}
		args, err = normalizeMSIUninstallArgs(args)
		if err != nil {
			return "", "", err
		}
	}
	return exe, args, nil
}

func normalizeMSIUninstallArgs(args string) (string, error) {
	parts, err := windows.DecomposeCommandLine("msiexec.exe " + args)
	if err != nil || len(parts) < 2 {
		return "", errors.New("Windows Installer 缺少卸载产品标识")
	}
	var normalized []string
	var product string
	for i := 1; i < len(parts); i++ {
		arg := parts[i]
		lower := strings.ToLower(arg)
		switch {
		case lower == "/forcerestart", lower == "/promptrestart", lower == "/norestart",
			strings.HasPrefix(lower, "reboot="), strings.HasPrefix(lower, "rebootprompt="):
			continue
		case lower == "/uninstall", lower == "/i", lower == "/x",
			strings.HasPrefix(lower, "/i{"), strings.HasPrefix(lower, "/x{"):
			var value string
			if lower == "/uninstall" || len(arg) == 2 {
				i++
				if i < len(parts) {
					value = parts[i]
				}
			} else {
				value = arg[2:]
			}
			msiPath := lower != "/i" && strings.EqualFold(filepath.Ext(value), ".msi") && localWindowsPath(value)
			if product != "" || (!msiProductCode.MatchString(value) && !msiPath) {
				return "", errors.New("无法确认唯一的 Windows Installer 卸载产品标识")
			}
			product = value
		case lower == "/a", lower == "/admin", lower == "/package", lower == "/update", lower == "/p",
			strings.HasPrefix(lower, "/f"), strings.HasPrefix(lower, "/j"):
			return "", errors.New("Windows Installer 命令包含冲突的安装或修复操作")
		default:
			normalized = append(normalized, arg)
		}
	}
	if product == "" {
		return "", errors.New("Windows Installer 缺少卸载产品标识")
	}
	normalized = append([]string{"/X", product, "/norestart"}, normalized...)
	return windows.ComposeCommandLine(normalized), nil
}

func verifyMSIRegistrationTarget(registration, exe, args string) error {
	if !strings.EqualFold(filepath.Base(exe), "msiexec.exe") {
		return nil
	}
	product := registration[strings.LastIndexByte(registration, '\\')+1:]
	if !msiProductCode.MatchString(product) {
		return nil
	}
	parts, err := windows.DecomposeCommandLine("msiexec.exe " + args)
	if err != nil || len(parts) < 3 || parts[1] != "/X" || !strings.EqualFold(parts[2], product) {
		return errors.New("Windows Installer 的卸载目标与软件登记不一致")
	}
	return nil
}

func uninstallRegistrationParts(path string) (registry.Key, string, bool) {
	const normal = `software\microsoft\windows\currentversion\uninstall\`
	const wow = `software\wow6432node\microsoft\windows\currentversion\uninstall\`
	hive, name, ok := strings.Cut(path, `\`)
	if !ok {
		return 0, "", false
	}
	var root registry.Key
	switch strings.ToUpper(hive) {
	case "HKCU":
		root = registry.CURRENT_USER
	case "HKLM":
		root = registry.LOCAL_MACHINE
	default:
		return 0, "", false
	}
	lower := strings.ToLower(name)
	entry := strings.TrimPrefix(strings.TrimPrefix(lower, normal), wow)
	if entry == lower || entry == "" || strings.ContainsRune(entry, '\\') {
		return 0, "", false
	}
	return root, name, true
}

func openUninstallRegistration(path string) (registry.Key, error) {
	root, name, ok := uninstallRegistrationParts(path)
	if !ok {
		return 0, errors.New("无效的卸载登记位置")
	}
	return registry.OpenKey(root, name, registry.QUERY_VALUE)
}

func protectedUninstallRegistration(key registry.Key) bool {
	for _, name := range []string{"NoRemove", "SystemComponent"} {
		if value, _, err := key.GetIntegerValue(name); err == nil && value != 0 {
			return true
		}
	}
	parent, _, _ := key.GetStringValue("ParentKeyName")
	if strings.TrimSpace(parent) != "" {
		return true
	}
	releaseType, _, _ := key.GetStringValue("ReleaseType")
	switch strings.ToLower(strings.TrimSpace(releaseType)) {
	case "update", "security update", "hotfix":
		return true
	}
	return false
}

const standardUninstallScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
try {
  $options = @{
    FilePath = $env:APPSYNC_UNINST_EXE
    WorkingDirectory = $env:APPSYNC_UNINST_DIR
    Wait = $true
    PassThru = $true
  }
  if ($env:APPSYNC_UNINST_ARGS) { $options.ArgumentList = $env:APPSYNC_UNINST_ARGS }
  $process = Microsoft.PowerShell.Management\Start-Process @options
  if (!$process -or !$process.HasExited -or $null -eq $process.ExitCode) { throw 'No process exit code' }
  @{ state = 'exited'; code = $process.ExitCode } | ConvertTo-Json -Compress
} catch {
  $nativeCode = -1
  for ($exception = $_.Exception; $exception; $exception = $exception.InnerException) {
    if ($exception -is [ComponentModel.Win32Exception]) { $nativeCode = $exception.NativeErrorCode; break }
  }
  @{ state = 'launch_failed'; code = $nativeCode } | ConvertTo-Json -Compress
}
`

type standardLaunchResult struct {
	State string `json:"state"`
	Code  int    `json:"code"`
}

func executeRegisteredUninstaller(ctx context.Context, systemDir, exe, args string) (standardLaunchResult, error) {
	powershell := filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", standardUninstallScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(),
		"APPSYNC_UNINST_EXE="+exe,
		"APPSYNC_UNINST_DIR="+filepath.Dir(exe),
		"APPSYNC_UNINST_ARGS="+args,
	)
	out, err := cmd.Output()
	if err != nil {
		return standardLaunchResult{}, err
	}
	return readStandardLaunchResult(out)
}

func readStandardLaunchResult(out []byte) (standardLaunchResult, error) {
	var result struct {
		State string `json:"state"`
		Code  *int   `json:"code"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return standardLaunchResult{}, err
	}
	if result.Code == nil || (result.State != "exited" && result.State != "launch_failed") {
		return standardLaunchResult{}, errors.New("missing process result")
	}
	return standardLaunchResult{State: result.State, Code: *result.Code}, nil
}

func assessStandardUninstall(launch standardLaunchResult, checkRemoval func() string) StandardUninstallResult {
	result := StandardUninstallResult{ExitCode: launch.Code}
	switch {
	case launch.Code == 1223, launch.State == "exited" && launch.Code == 1602:
		result.Skipped = true
		result.Message = "卸载已取消，可以重新启动卸载程序"
	case launch.State != "exited":
		result.Message = fmt.Sprintf("无法启动卸载程序（错误码 %d）", launch.Code)
	case launch.Code == 1641 || launch.Code == 3010:
		result.Message = "卸载程序要求重启 Windows。重启后请刷新软件清单，确认当前安装状态。"
	case launch.Code != 0:
		result.Message = fmt.Sprintf("卸载程序报告未完成（退出码 %d）", launch.Code)
	default:
		result.Message = checkRemoval()
		if result.Message == "" {
			result.Success = true
			result.Message = "已复核标准卸载结果"
		} else {
			result.ReviewPending = true
		}
	}
	return result
}

func verifyWin32Removal(ctx context.Context, meta scanner.LocalAppMeta) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		remaining := win32RemovalEvidence(meta)
		if remaining == "" {
			return ""
		}
		select {
		case <-ctx.Done():
			return remaining
		case <-ticker.C:
		}
	}
}

func win32RemovalEvidence(meta scanner.LocalAppMeta) string {
	var remaining []string
	if meta.RegKeyPath != "" {
		key, err := openUninstallRegistration(meta.RegKeyPath)
		switch {
		case err == nil:
			key.Close()
			remaining = append(remaining, "卸载登记仍存在")
		case !errors.Is(err, registry.ErrNotExist):
			remaining = append(remaining, "无法复核卸载登记")
		}
	}
	if meta.RawExePath != "" {
		if !localWindowsPath(meta.RawExePath) {
			remaining = append(remaining, "无法复核主程序路径")
		} else if _, err := os.Lstat(meta.RawExePath); !os.IsNotExist(err) {
			if err == nil {
				remaining = append(remaining, "主程序仍存在")
			} else {
				remaining = append(remaining, "无法复核主程序")
			}
		}
	}
	if len(remaining) > 0 {
		return "卸载程序已退出，" + strings.Join(remaining, "、") + "。请检查软件状态后再清理。"
	}
	if meta.RegKeyPath == "" && meta.RawExePath == "" {
		return "卸载程序已退出，缺少可用于复核的卸载登记和主程序路径"
	}
	return ""
}
