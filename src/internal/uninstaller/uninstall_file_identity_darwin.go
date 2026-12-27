//go:build darwin

package uninstaller

import (
	"fmt"
	"os"
	"syscall"
)

func cleanupEntryIdentity(_ string, info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (!info.IsDir() && !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0) {
		return "", errChangedTarget
	}
	return fmt.Sprintf("%x:%x:%x:%x", stat.Dev, stat.Ino, stat.Ctimespec.Sec, stat.Ctimespec.Nsec), nil
}
