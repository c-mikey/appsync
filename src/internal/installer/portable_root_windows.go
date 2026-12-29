package installer

import (
	"errors"
	"path/filepath"

	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

func validatePortableManagementPath(dir string) error {
	for _, path := range []string{filepath.Dir(dir), dir} {
		if !scanner.ScansPortableDirectory(path) {
			return errors.New("扫描器会跳过此位置。请改选用于存放便携软件的文件夹")
		}
	}
	resolved := uninstaller.PortableDestinationPath(dir)
	if resolved == "" {
		return errors.New("此位置受系统或个人目录保护，无法在 AppSync 中清理软件。请改选专用软件文件夹")
	}
	if !scanner.ScansPortableDirectory(filepath.Dir(resolved)) || !scanner.ScansPortableDirectory(resolved) {
		return errors.New("扫描器会跳过此位置。请改选用于存放便携软件的文件夹")
	}
	if scanner.LooksLikeInstalledApp(filepath.Join(resolved, "app.exe")) {
		return errors.New("此位置用于安装版软件。请改选用于存放便携软件的文件夹")
	}
	return nil
}
