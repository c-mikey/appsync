//go:build windows

package uninstaller

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func localWindowsPath(path string) bool {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || !filepath.IsAbs(path) || strings.ContainsAny(path[2:], ":*?\"<>|\x00\r\n") {
		return false
	}
	for _, part := range strings.FieldsFunc(path[2:], func(r rune) bool { return r == '\\' || r == '/' }) {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || !filepath.IsLocal(part) {
			return false
		}
	}
	return true
}

func sameWindowsPath(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func pathUnderWindowsDir(path, dir string) bool {
	if !localWindowsPath(path) || !localWindowsPath(dir) {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func IsSafeDeletablePath(target string, protectedRoots []string) bool {
	if !localWindowsPath(target) {
		return false
	}
	cleaned := filepath.Clean(target)
	volumeRoot := filepath.VolumeName(cleaned) + `\`
	if sameWindowsPath(cleaned, volumeRoot) {
		return false
	}
	for _, name := range []string{"Windows", "$Recycle.Bin", "System Volume Information", "Recovery", "Boot", "EFI"} {
		root := filepath.Join(volumeRoot, name)
		if sameWindowsPath(cleaned, root) || pathUnderWindowsDir(cleaned, root) {
			return false
		}
	}
	systemRoot, _ := windows.GetSystemWindowsDirectory()
	for _, root := range []string{
		systemRoot, os.Getenv("SystemRoot"), os.Getenv("CommonProgramFiles"), os.Getenv("CommonProgramFiles(x86)"),
		windowsSubdir(os.Getenv("ProgramFiles"), "WindowsApps"),
		windowsSubdir(os.Getenv("ProgramW6432"), "WindowsApps"),
		windowsSubdir(os.Getenv("LOCALAPPDATA"), "Packages"),
		windowsSubdir(os.Getenv("ProgramData"), "Package Cache"),
	} {
		if sameWindowsPath(cleaned, root) || pathUnderWindowsDir(cleaned, root) {
			return false
		}
	}
	for _, root := range protectedRoots {
		if sameWindowsPath(cleaned, root) || pathUnderWindowsDir(root, cleaned) {
			return false
		}
	}
	return true
}

func windowsSubdir(parent string, parts ...string) string {
	if parent == "" {
		return ""
	}
	return filepath.Join(append([]string{parent}, parts...)...)
}

func hasPlainExistingPath(path string) bool {
	if !localWindowsPath(path) {
		return false
	}
	for path = filepath.Clean(path); ; path = filepath.Dir(path) {
		ptr, err := windows.UTF16PtrFromString(`\\?\` + path)
		if err != nil {
			return false
		}
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		if parent := filepath.Dir(path); parent == path {
			return true
		}
	}
}

func safeExistingItem(path string, kind LeftoverKind, protected []string) (os.FileInfo, bool) {
	if !IsSafeDeletablePath(path, protected) || !hasPlainExistingPath(path) {
		return nil, false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, false
	}
	switch kind {
	case LeftoverDir:
		return info, info.IsDir()
	case LeftoverFile:
		return info, info.Mode().IsRegular()
	case LeftoverShortcut:
		return info, info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".lnk")
	}
	return nil, false
}
