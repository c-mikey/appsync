//go:build windows

package watcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows/registry"
)

const contextMenuKeyPath = `Software\Classes\exefile\shell\AppSyncEnroll`

// PickExeDialog 调用 Windows 原生文件选择框让用户点选要收录的软件 .exe
func PickExeDialog(ctx context.Context) (string, error) {
	const ps = `
Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.OpenFileDialog
$dlg.Title = "选择软件主程序 (.exe)，请勿选择安装包"
$dlg.Filter = "可执行程序 (*.exe)|*.exe"
$dlg.CheckFileExists = $true
if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
  [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
  Write-Output $dlg.FileName
}
`
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-STA", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// InspectExeForEnroll 自动读取程序身份和来源线索
func InspectExeForEnroll(ctx context.Context, exePath string) (*InspectExeResult, error) {
	exePath = strings.TrimSpace(strings.Trim(exePath, `"`))
	if !filepath.IsAbs(exePath) || strings.HasPrefix(exePath, `\\`) || !strings.EqualFold(filepath.Ext(exePath), ".exe") {
		return nil, errors.New("请选择本地 .exe 程序文件")
	}
	st, err := os.Stat(exePath)
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("文件不存在或不是有效的 .exe: %s", exePath)
	}

	const systemTool = "Windows 自带工具不纳入软件清单。请选择已安装的软件或便携程序。"
	resolved, err := filepath.EvalSymlinks(exePath)
	if err != nil {
		resolved = exePath
	}
	if scanner.IsWindowsInboxPath(exePath) || scanner.IsWindowsInboxPath(resolved) {
		return nil, errors.New(systemTool)
	}
	return inspectEntry(ctx, exePath)
}

// --- Windows 资源管理器右键菜单「收录到 AppSync 清单」（当前用户） ---

func IsContextMenuInstalled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, contextMenuKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

func InstallContextMenu(exePath string) error {
	if exePath == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return err
		}
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, contextMenuKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	_ = k.SetStringValue("", "收录到 AppSync 软件清单")
	_ = k.SetStringValue("Icon", exePath)
	k.Close()

	ck, _, err := registry.CreateKey(registry.CURRENT_USER, contextMenuKeyPath+`\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer ck.Close()
	return ck.SetStringValue("", fmt.Sprintf(`"%s" --enroll "%%1"`, exePath))
}

func UninstallContextMenu() error {
	_ = registry.DeleteKey(registry.CURRENT_USER, contextMenuKeyPath+`\command`)
	err := registry.DeleteKey(registry.CURRENT_USER, contextMenuKeyPath)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
