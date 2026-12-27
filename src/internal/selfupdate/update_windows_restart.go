//go:build windows

package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

const windowsRestartScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$old = [Diagnostics.Process]::GetProcessById([int]$env:APPSYNC_UPDATE_OLD_PID)
$null = $old.Handle
if ($old.StartTime.ToFileTimeUtc() -ne [long]$env:APPSYNC_UPDATE_OLD_TIME) { exit 10 }
[Console]::Out.WriteLine('APPSYNC_RESTART_BOUND')
[Console]::Out.Flush()
if (!$old.WaitForExit(30000)) { exit 11 }

$active = $env:APPSYNC_UPDATE_TARGET
$backup = $active + '.old'
$pending = $active + '.update-pending'
$stage = $env:APPSYNC_UPDATE_STAGE
$ready = $env:APPSYNC_UPDATE_READY
$dir = [IO.Path]::GetDirectoryName($active)

function Confirm-Hash($path, $expected) {
  if (![IO.File]::Exists($path)) { return $false }
  $sha = [Security.Cryptography.SHA256]::Create()
  try {
    $file = [IO.File]::OpenRead($path)
    try { return [BitConverter]::ToString($sha.ComputeHash($file)).Replace('-', '') -ieq $expected }
    finally { $file.Dispose() }
  } finally { $sha.Dispose() }
}

# Avoid module autoload and shell association handlers after the parent exits.
function Start-AppSync {
  $info = [Diagnostics.ProcessStartInfo]::new()
  $info.FileName = $active
  $info.WorkingDirectory = $dir
  $info.UseShellExecute = $false
  $info.CreateNoWindow = $true
  return [Diagnostics.Process]::Start($info)
}

function Restore-Backup {
  if (!(Confirm-Hash $active $env:APPSYNC_UPDATE_NEW_SHA) -or !(Confirm-Hash $backup $env:APPSYNC_UPDATE_OLD_SHA)) { exit 12 }
  $failed = [IO.Path]::Combine($stage, 'failed.exe')
  [IO.File]::Move($active, $failed)
  try { [IO.File]::Move($backup, $active) } catch {
    [IO.File]::Move($failed, $active)
    throw
  }
  $env:APPSYNC_UPDATE_READY = $null
  [void](Start-AppSync)
  [IO.File]::Delete($failed)
  [IO.File]::Delete($pending)
  [IO.Directory]::Delete($stage)
}

if (!(Confirm-Hash $active $env:APPSYNC_UPDATE_NEW_SHA)) { exit 13 }
try { $next = Start-AppSync } catch {
  Restore-Backup
  exit 14
}
$deadline = [DateTime]::UtcNow.AddSeconds(60)
while ([DateTime]::UtcNow -lt $deadline) {
  if ([IO.File]::Exists($ready)) {
    if (Confirm-Hash $backup $env:APPSYNC_UPDATE_OLD_SHA) {
      [IO.File]::Delete($backup)
      [IO.File]::Delete($pending)
      [IO.File]::Delete($ready)
      [IO.Directory]::Delete($stage)
    }
    exit 0
  }
  if ($next.HasExited) {
    if ($next.ExitCode -ne 0) { Restore-Backup }
    exit 15
  }
  [Threading.Thread]::Sleep(150)
}
exit 16
`

func startWindowsRestart(h updateHandoff, priorSHA, nextSHA string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &creation, &exit, &kernel, &user); err != nil {
		return err
	}
	oldTime := uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime)
	ps := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", windowsRestartScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	cmd.Env = append(os.Environ(),
		"APPSYNC_UPDATE_TARGET="+h.target, "APPSYNC_UPDATE_STAGE="+h.stage, "APPSYNC_UPDATE_READY="+h.ready(),
		"APPSYNC_UPDATE_OLD_PID="+strconv.Itoa(os.Getpid()), "APPSYNC_UPDATE_OLD_TIME="+strconv.FormatUint(oldTime, 10),
		"APPSYNC_UPDATE_OLD_SHA="+priorSHA, "APPSYNC_UPDATE_NEW_SHA="+nextSHA,
	)
	return startRestartHelper(cmd)
}

func moveUpdateFile(source, target string) error {
	from, err := windows.UTF16PtrFromString(`\\?\` + source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(`\\?\` + target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func applyWindowsReplacement(h updateHandoff, staged string) error {
	if err := moveUpdateFile(h.target, h.backup()); err != nil {
		return fmt.Errorf("无法保留旧版：%w", err)
	}
	if err := moveUpdateFile(staged, h.target); err != nil {
		if restoreErr := moveUpdateFile(h.backup(), h.target); restoreErr != nil {
			return fmt.Errorf("替换和恢复均未完成，旧版保存在 %s：%w", h.backup(), restoreErr)
		}
		return fmt.Errorf("替换未完成，已恢复旧版：%w", err)
	}
	return nil
}

func restoreWindowsReplacement(h updateHandoff, staged string) error {
	if err := moveUpdateFile(h.target, staged); err != nil {
		return err
	}
	if err := moveUpdateFile(h.backup(), h.target); err != nil {
		if resumeErr := moveUpdateFile(staged, h.target); resumeErr != nil {
			return fmt.Errorf("新版暂存在 %s，无法恢复启动路径：%w", staged, errors.Join(err, resumeErr))
		}
		return err
	}
	return nil
}
