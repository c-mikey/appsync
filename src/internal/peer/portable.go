package peer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// PortableShareDir identifies a dedicated app directory inside a configured portable root.
func PortableShareDir(meta scanner.LocalAppMeta, roots []string) (string, error) {
	deny := errors.New("仅可分享绿色软件目录中经扫描确认的独立软件文件夹")
	if meta.InstallKind != model.InstallKindPortable || meta.Manual ||
		!filepath.IsAbs(meta.RawInstallDir) || !filepath.IsAbs(meta.RawExePath) {
		return "", deny
	}
	dir, err := filepath.EvalSymlinks(meta.RawInstallDir)
	if err != nil || !samePath(dir, meta.RawInstallDir) {
		return "", deny
	}
	exe, err := filepath.EvalSymlinks(meta.RawExePath)
	if err != nil || !samePath(exe, meta.RawExePath) {
		return "", deny
	}
	if inside, err := filepath.Rel(dir, exe); err != nil || inside == "." || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", deny
	}
	if info, err := os.Stat(exe); err != nil || !info.Mode().IsRegular() {
		return "", deny
	}
	for _, root := range roots {
		if resolved, err := filepath.EvalSymlinks(root); err == nil && samePath(filepath.Dir(dir), resolved) {
			return dir, nil
		}
	}
	return "", deny
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}
