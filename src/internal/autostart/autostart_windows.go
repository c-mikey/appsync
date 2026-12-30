//go:build windows

package autostart

import (
	"errors"
	"fmt"

	"github.com/appsync-project/appsync/internal/appfile"
	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath = appfile.RunKeyPath
	valueName  = appfile.RunValueName
)

// IsEnabled 检查是否已开启当前用户的 Windows 开机静默自启（免管理员权限）
func IsEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(valueName)
	return err == nil && val != ""
}

// SetEnabled 写入或移除 HKCU Run 开机自启项（带 --minimized 参数静默启动到系统托盘）
func SetEnabled(enable bool) error {
	if !enable {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return err
		}
		defer k.Close()
		err = k.DeleteValue(valueName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}

	return appfile.WithExecutable(enableAt)
}

func enableAt(exePath string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(valueName, fmt.Sprintf(`"%s" --minimized`, exePath))
}
