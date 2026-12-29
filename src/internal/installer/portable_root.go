//go:build windows || darwin

package installer

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ValidatePortableRoot checks existing ancestors even when AppSync still has to
// create the final directory. A junction must not redirect a reviewed location.
func ValidatePortableRoot(root string) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) == filepath.Dir(root) || runtime.GOOS == "windows" && strings.HasPrefix(root, `\\`) {
		return errors.New("请选择本地磁盘上的具体文件夹")
	}
	for current := filepath.Clean(root); current != filepath.Dir(current); current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return errors.New("安装目录不可用或路径经过链接，请选择本地文件夹")
		}
	}
	return nil
}

// ValidatePortableInstallRoot checks a prospective child, since only app
// folders are eligible for cleanup. The selected root itself is protected.
func ValidatePortableInstallRoot(root string) error {
	return ValidatePortableInstallDirectory(filepath.Join(root, "AppSync-Portable-App"))
}

func ValidatePortableInstallDirectory(dir string) error {
	if err := ValidatePortableRoot(filepath.Dir(dir)); err != nil {
		return err
	}
	return validatePortableManagementPath(dir)
}
