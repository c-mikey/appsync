package watcher

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Avoid starting a process every five seconds while the clipboard is unchanged.
// Reading via a short-lived process also bounds delays from hung clipboard owners.
var clipboardSequence = windows.NewLazySystemDLL("user32.dll").NewProc("GetClipboardSequenceNumber")

func changedClipboard(ctx context.Context, last *uintptr) string {
	seq, _, _ := clipboardSequence.Call()
	if seq != 0 && *last == seq {
		return ""
	}
	*last = seq
	return ReadClipboardTextSafely(ctx)
}

// ReadClipboardTextSafely 低开销读取当前 Windows 剪贴板文本（供白名单网盘正则检测，不匹配立即丢弃）
func ReadClipboardTextSafely(ctx context.Context) string {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"powershell", "-NoProfile", "-NonInteractive", "-Command",
		"[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $text = Get-Clipboard -Raw -ErrorAction SilentlyContinue; if ($text -is [string] -and $text.Length -le 2000) { $text }",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
