package peer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/vault"
)

// SupportsPortableArchive reports whether the program-only format preserves the application's structure.
func SupportsPortableArchive(platform string) bool {
	// macOS app bundles need signed resources that the portable ZIP filter omits.
	return !strings.EqualFold(strings.TrimSpace(platform), "darwin")
}

// PortableShareDir identifies a dedicated app directory inside a configured portable root.
func PortableShareDir(meta scanner.LocalAppMeta, roots []string) (string, error) {
	deny := errors.New("仅可分享绿色软件目录中经扫描确认的独立软件文件夹")
	if meta.InstallKind != model.InstallKindPortable || meta.Manual ||
		!filepath.IsAbs(meta.RawInstallDir) || !filepath.IsAbs(meta.RawExePath) {
		return "", deny
	}
	dir, err := filepath.EvalSymlinks(meta.RawInstallDir)
	if err != nil || !scanner.MatchesResolvedEntry(meta.RawInstallDir, dir) {
		return "", deny
	}
	exe, err := filepath.EvalSymlinks(meta.RawExePath)
	if err != nil || !scanner.MatchesResolvedEntry(meta.RawExePath, exe) {
		return "", deny
	}
	inside, err := filepath.Rel(dir, exe)
	if err != nil || inside == "." || !filepath.IsLocal(inside) {
		return "", deny
	}
	// Only the common directory prefix may be abbreviated. Keep names inside
	// the archive exact so the private-directory filters see their full form.
	original, err := filepath.Rel(meta.RawInstallDir, meta.RawExePath)
	if err != nil || !samePath(original, inside) {
		return "", deny
	}
	if info, err := os.Stat(exe); err != nil || !info.Mode().IsRegular() {
		return "", deny
	}
	for _, root := range roots {
		if resolved, err := filepath.EvalSymlinks(root); err == nil && samePath(filepath.Dir(dir), resolved) {
			// Archive planning computes the entry relative to the scanned directory.
			// Keep its original spelling after checking both resolved locations.
			return filepath.Clean(meta.RawInstallDir), nil
		}
	}
	return "", deny
}

// PortableTransferDir also requires an entry the program-only archive can include.
func PortableTransferDir(meta scanner.LocalAppMeta, roots []string) (string, error) {
	dir, err := PortableShareDir(meta, roots)
	if err != nil {
		return "", err
	}
	if !vault.PortableArchiveEntryAllowed(dir, meta.RawExePath) {
		return "", errors.New("主程序不在可分享的程序文件范围内")
	}
	return dir, nil
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}
