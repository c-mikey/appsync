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
	policy := cleanupPathPolicy(protectedRoots)
	if !policy.allows(target, LeftoverFile) {
		return false
	}
	resolved := longWindowsPath(target)
	return resolved == "" || policy.allows(resolved, LeftoverFile)
}

// PortableDestinationPath checks the cleanup boundary before the new app
// folder exists. Expand existing ancestors so aliases cannot bypass protection.
func PortableDestinationPath(target string) string {
	policy := cleanupPathPolicy(nil)
	if !policy.allows(target, LeftoverDir) {
		return ""
	}
	for parent := filepath.Dir(target); ; parent = filepath.Dir(parent) {
		info, err := os.Lstat(parent)
		if os.IsNotExist(err) && parent != filepath.Dir(parent) {
			continue
		}
		if err != nil || !info.IsDir() || !hasPlainExistingPath(parent) {
			return ""
		}
		resolved := longWindowsPath(parent)
		relative, err := filepath.Rel(parent, target)
		if err != nil || resolved == "" {
			return ""
		}
		resolved = filepath.Join(resolved, relative)
		if !policy.allows(resolved, LeftoverDir) {
			return ""
		}
		return resolved
	}
}

type windowsCleanupPaths struct {
	protected     []string
	system        []string
	profiles      []string
	ownProfile    []string
	restricted    []string
	shortcutRoots []string
}

func cleanupPathPolicy(protectedRoots []string) windowsCleanupPaths {
	paths := windowsCleanupPaths{protected: buildProtectedRoots(protectedRoots)}
	systemRoot, _ := windows.GetSystemWindowsDirectory()
	paths.system = []string{
		systemRoot, os.Getenv("SystemRoot"), os.Getenv("CommonProgramFiles"), os.Getenv("CommonProgramFiles(x86)"),
		windowsSubdir(os.Getenv("ProgramFiles"), "WindowsApps"),
		windowsSubdir(os.Getenv("ProgramFiles(x86)"), "WindowsApps"),
		windowsSubdir(os.Getenv("ProgramW6432"), "WindowsApps"),
		windowsSubdir(os.Getenv("LOCALAPPDATA"), "Packages"),
		windowsSubdir(os.Getenv("ProgramData"), "Package Cache"),
	}
	profile := os.Getenv("USERPROFILE")
	profileRoot, _ := windows.KnownFolderPath(windows.FOLDERID_UserProfiles, windows.KF_FLAG_DONT_VERIFY)
	ownProfile, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		ownProfile = profile
	}
	paths.profiles = normalizeCleanupRoots([]string{`C:\Users`, profileRoot})
	paths.ownProfile = normalizeCleanupRoots([]string{ownProfile})
	// TEMP can contain a DOS alias for the current user. Authorize only an
	// alias which expands back to this profile. The full target must still
	// pass both policy checks and the no-reparse-point walk.
	if short := windowsPathSpelling(ownProfile, windows.GetShortPathName); short != "" &&
		!sameWindowsPath(short, ownProfile) && sameWindowsPath(longWindowsPath(short), ownProfile) {
		paths.ownProfile = append(paths.ownProfile, short)
	}
	for _, name := range []string{"Documents", "Downloads", "Pictures", "Videos", "Music", "Favorites", "Contacts", "Links", "Saved Games", "OneDrive"} {
		paths.restricted = append(paths.restricted, windowsSubdir(profile, name))
	}
	paths.restricted = append(paths.restricted,
		os.Getenv("OneDrive"), os.Getenv("OneDriveConsumer"), os.Getenv("OneDriveCommercial"),
		os.Getenv("PUBLIC"),
		windowsSubdir(os.Getenv("APPDATA"), "Microsoft"),
		windowsSubdir(os.Getenv("LOCALAPPDATA"), "Microsoft"),
		windowsSubdir(os.Getenv("ProgramData"), "Microsoft"),
	)
	paths.shortcutRoots = []string{
		windowsSubdir(profile, "Desktop"),
		windowsSubdir(os.Getenv("PUBLIC"), "Desktop"),
		windowsSubdir(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`),
		windowsSubdir(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`),
		windowsSubdir(os.Getenv("APPDATA"), `Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar`),
	}
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Documents, windows.FOLDERID_Downloads, windows.FOLDERID_Pictures,
		windows.FOLDERID_Videos, windows.FOLDERID_Music, windows.FOLDERID_Favorites,
		windows.FOLDERID_Contacts, windows.FOLDERID_Links, windows.FOLDERID_SavedGames,
		windows.FOLDERID_Public, windows.FOLDERID_OneDrive,
	} {
		if path, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil {
			paths.restricted = append(paths.restricted, path)
		}
	}
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Desktop, windows.FOLDERID_PublicDesktop, windows.FOLDERID_Programs, windows.FOLDERID_CommonPrograms,
	} {
		if path, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil {
			paths.shortcutRoots = append(paths.shortcutRoots, path)
		}
	}
	paths.protected = normalizeCleanupRoots(paths.protected)
	paths.system = normalizeCleanupRoots(paths.system)
	paths.restricted = normalizeCleanupRoots(paths.restricted)
	paths.shortcutRoots = normalizeCleanupRoots(paths.shortcutRoots)
	return paths
}

func normalizeCleanupRoots(roots []string) []string {
	normalized := make([]string, 0, len(roots))
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		if !localWindowsPath(root) {
			continue
		}
		root = filepath.Clean(root)
		if seen[strings.ToLower(root)] {
			continue
		}
		aliases := []string{root, longWindowsPath(root)}
		if _, err := os.Lstat(root); err == nil && !hasPlainExistingPath(root) {
			aliases = append(aliases, finalCleanupPath(root))
		}
		for _, path := range aliases {
			if key := strings.ToLower(path); localWindowsPath(path) && !seen[key] {
				seen[key] = true
				normalized = append(normalized, path)
			}
		}
	}
	return normalized
}

func finalCleanupPath(path string) string {
	wide, err := windows.UTF16PtrFromString(`\\?\` + filepath.Clean(path))
	if err != nil {
		return ""
	}
	handle, err := windows.CreateFile(wide, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, 260)
	for {
		length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil || length == 0 || length > 32768 {
			return ""
		}
		if length < uint32(len(buffer)) {
			return strings.TrimPrefix(windows.UTF16ToString(buffer[:length]), `\\?\`)
		}
		buffer = make([]uint16, length+1)
	}
}

func (paths windowsCleanupPaths) allows(target string, kind LeftoverKind) bool {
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
	for _, root := range paths.system {
		if sameWindowsPath(cleaned, root) || pathUnderWindowsDir(cleaned, root) || pathUnderWindowsDir(root, cleaned) {
			return false
		}
	}
	for _, root := range paths.protected {
		if sameWindowsPath(cleaned, root) || pathUnderWindowsDir(root, cleaned) {
			return false
		}
	}
	if kind == LeftoverShortcut {
		for _, root := range paths.shortcutRoots {
			if len(root) > 3 && pathUnderWindowsDir(cleaned, root) {
				return true
			}
		}
		return false
	}
	for _, parent := range paths.profiles {
		if sameWindowsPath(cleaned, parent) || pathUnderWindowsDir(parent, cleaned) {
			return false
		}
		if pathUnderWindowsDir(cleaned, parent) {
			withinOwnProfile := false
			for _, root := range paths.ownProfile {
				if pathUnderWindowsDir(cleaned, root) {
					withinOwnProfile = true
					break
				}
			}
			if !withinOwnProfile {
				return false
			}
		}
	}
	for _, roots := range [][]string{paths.restricted, paths.shortcutRoots} {
		for _, root := range roots {
			if sameWindowsPath(cleaned, root) || pathUnderWindowsDir(cleaned, root) || pathUnderWindowsDir(root, cleaned) {
				return false
			}
		}
	}
	return true
}

func longWindowsPath(path string) string {
	return windowsPathSpelling(path, windows.GetLongPathName)
}

func windowsPathSpelling(path string, convert func(*uint16, *uint16, uint32) (uint32, error)) string {
	if !localWindowsPath(path) {
		return ""
	}
	wide, err := windows.UTF16PtrFromString(`\\?\` + filepath.Clean(path))
	if err != nil {
		return ""
	}
	size, err := convert(wide, nil, 0)
	if err != nil || size == 0 {
		return ""
	}
	buffer := make([]uint16, size)
	length, err := convert(wide, &buffer[0], size)
	if err != nil || length == 0 || length >= size {
		return ""
	}
	return strings.TrimPrefix(windows.UTF16ToString(buffer[:length]), `\\?\`)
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

func safeExistingItem(path string, kind LeftoverKind, policy windowsCleanupPaths) (os.FileInfo, bool) {
	if !policy.allows(path, kind) || !hasPlainExistingPath(path) || !policy.allows(longWindowsPath(path), kind) {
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
