//go:build windows

package scanner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

func discoverWindowsCandidates(ctx context.Context, roots, managedRoots []string, userAssistRuns map[string]int, muiCache map[string]bool) ([]candidateApp, map[string]bool, error) {
	registryApps := scanUninstallRegistry()
	shortcuts := scanShortcuts(ctx)
	packages, err := scanMSIXPackages(ctx, userAssistRuns)
	candidates, shortcutPaths := windowsCandidates(registryApps, shortcuts, packages, muiCache, roots, managedRoots)
	return candidates, shortcutPaths, err
}

func windowsCandidates(registryApps []rawRegApp, shortcuts []shortcutItem, packages []msixPackage, muiCache map[string]bool, roots, managedRoots []string) ([]candidateApp, map[string]bool) {
	byExecutable := make(map[string]candidateApp)
	addExecutable := func(path, nameHint, source string) {
		if !isAppExecutablePath(path) || isUninstallerOrHelper(path, nameHint) {
			return
		}
		key := windowsPathKey(path)
		if prev, exists := byExecutable[key]; exists {
			prev.FromDirectory = prev.FromDirectory || source == "portable_dir"
			byExecutable[key] = prev
			return
		}
		byExecutable[key] = candidateApp{
			Name:            firstNonEmpty(strings.TrimSpace(nameHint), executableStem(path)),
			InstallLocation: filepath.Dir(path),
			ExePath:         path,
			InstallKind:     discoveredInstallKind(path, managedRoots),
			DiscoverySource: source,
			FromDirectory:   source == "portable_dir",
		}
	}

	shortcutExeSet := make(map[string]bool, len(shortcuts))
	shortcutByName := make(map[string]string, len(shortcuts))
	for _, shortcut := range shortcuts {
		if !isAppExecutablePath(shortcut.TargetPath) || isUninstallerOrHelper(shortcut.TargetPath, shortcut.ShortcutName) {
			continue
		}
		addExecutable(shortcut.TargetPath, shortcut.ShortcutName, "shortcut")
		pathKey := windowsPathKey(shortcut.TargetPath)
		shortcutExeSet[pathKey] = true
		if key := CanonicalAppKey(shortcut.ShortcutName); key != "" {
			if previous, exists := shortcutByName[key]; !exists || windowsPathKey(previous) == pathKey {
				shortcutByName[key] = shortcut.TargetPath
			} else {
				shortcutByName[key] = ""
			}
		}
	}
	for path := range muiCache {
		addExecutable(path, "", "muicache")
	}
	allRoots := append(append([]string(nil), roots...), managedRoots...)
	seenRoots := make(map[string]bool, len(allRoots))
	for _, root := range allRoots {
		key := windowsPathKey(root)
		if !filepath.IsAbs(root) || isNonAppDirectory(root) || seenRoots[key] {
			continue
		}
		seenRoots[key] = true
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			sub := filepath.Join(root, entry.Name())
			if entry.Type().IsRegular() {
				addExecutable(sub, "", "portable_dir")
			} else if entry.IsDir() && !isNonAppDirectory(sub) {
				mainExe := declaredPortableEntry(sub)
				if mainExe == "" {
					mainExe = findMainExeInDir(sub, entry.Name())
				}
				if mainExe != "" {
					addExecutable(mainExe, "", "portable_dir")
				}
			}
		}
	}

	registryNames := make(map[string]int, len(registryApps))
	for _, app := range registryApps {
		registryNames[CanonicalAppKey(app.Name)]++
	}
	candidates := make([]candidateApp, 0, len(registryApps)+len(byExecutable)+len(packages))
	for _, app := range registryApps {
		exePath := app.ExePath
		if key := CanonicalAppKey(app.Name); exePath == "" && key != "" && registryNames[key] == 1 {
			if path := shortcutByName[key]; path != "" && (app.InstallLocation == "" || pathInside(path, app.InstallLocation)) {
				exePath = path
			}
		}
		candidates = append(candidates, candidateApp{
			Name:                 app.Name,
			Version:              app.Version,
			Publisher:            app.Publisher,
			URLInfo:              app.URLInfo,
			InstallLocation:      app.InstallLocation,
			ExePath:              exePath,
			DisplayIcon:          app.DisplayIcon,
			UninstallString:      app.UninstallString,
			QuietUninstallString: app.QuietUninstallString,
			RegKeyPath:           app.RegKeyPath,
			WinGetPackageID:      app.WinGetPackageID,
			WinGetSourceID:       app.WinGetSourceID,
			InstallKind:          model.InstallKindInstaller,
			DiscoverySource:      "registry",
		})
	}
	for _, app := range packages {
		candidates = append(candidates, candidateApp{
			Name:            app.Name,
			Version:         app.Version,
			Publisher:       app.Publisher,
			InstallKind:     model.InstallKindMSIX,
			DiscoverySource: "msix",
			MSIXFamily:      app.Family,
			StartID:         app.StartID,
			DisplayIcon:     app.Logo,
			MSIXSignature:   app.SignatureKind,
			UserAssistRuns:  app.UserAssistRuns,
		})
	}
	paths := make([]string, 0, len(byExecutable))
	for path := range byExecutable {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		candidates = append(candidates, byExecutable[path])
	}
	return candidates, shortcutExeSet
}

func windowsPathKey(path string) string {
	if path == "" {
		return ""
	}
	path = strings.ToLower(filepath.Clean(path))
	if strings.HasPrefix(path, `\\?\unc\`) {
		return `\\` + strings.TrimPrefix(path, `\\?\unc\`)
	}
	if strings.HasPrefix(path, `\\?\`) && len(path) >= 7 && path[5] == ':' {
		return strings.TrimPrefix(path, `\\?\`)
	}
	return path
}

func pathInside(path, dir string) bool {
	return path != "" && dir != "" && strings.HasPrefix(windowsPathKey(path), strings.TrimRight(windowsPathKey(dir), `\`)+`\`)
}

func executableStem(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func isApplicationBin(name string) bool {
	switch strings.ToLower(name) {
	case "bin", "cmd", "app", "application", "x64", "x86", "arm64":
		return true
	}
	return versionedAppDir.MatchString(name)
}

var standardUninstaller = regexp.MustCompile(`(?i)(?:^unins\d+|uninstall|uninst)\.exe$`)

func isNonAppDirectory(path string) bool {
	if isSystemPath(path) {
		return true
	}
	// The portable client may itself be running from Downloads. Its dedicated
	// data directory is distinct from loose downloads and temporary installers.
	key := windowsPathKey(path) + `\`
	managedAt := strings.LastIndex(key, `\data\portable-apps\`)
	offset := 0
	for _, segment := range strings.Split(key, `\`) {
		if strings.HasPrefix(segment, ".appsync-stage-") {
			return true
		}
		switch normalizeKey(segment) {
		case "temp", "downloads":
			if offset > managedAt {
				return true
			}
		case "packagecache", "installer", "installers", "setupfiles", "installationmedia", "安装包", "a安装包", "软件安装包":
			return true
		}
		offset += len(segment) + 1
	}
	return false
}

func isAppExecutablePath(path string) bool {
	return filepath.IsAbs(path) && strings.EqualFold(filepath.Ext(path), ".exe") &&
		!isNonAppDirectory(filepath.Dir(path)) && !isUninstallerOrHelper(path, "") && !setupNamePatternRe.MatchString(executableStem(path))
}

func isComponentExecutable(path string, pe peMeta) bool {
	if isUninstallerOrHelper(pe.OriginalFilename, pe.FileDescription) ||
		setupNamePatternRe.MatchString(executableStem(pe.OriginalFilename)) || setupNamePatternRe.MatchString(pe.FileDescription) ||
		noiseNameRe.MatchString(pe.FileDescription) || printingDriverRE.MatchString(pe.FileDescription) {
		return true
	}
	if !strings.EqualFold(pe.FileDescription, "Git for Windows") || !strings.EqualFold(pe.OriginalFilename, "git.exe") {
		return false
	}
	switch strings.ToLower(filepath.Base(path)) {
	case "git-bash.exe", "git-cmd.exe", "git-gui.exe":
		return true
	}
	return false
}

func declaredPortableEntry(dir string) string {
	marker := filepath.Join(dir, ".appsync-portable.json")
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		return ""
	}
	var record struct {
		Entry string `json:"entry"`
	}
	if json.Unmarshal(data, &record) != nil || filepath.Base(record.Entry) != record.Entry || strings.ContainsAny(record.Entry, `:\/`) {
		return ""
	}
	path := filepath.Join(dir, record.Entry)
	if !isAppExecutablePath(path) {
		return ""
	}
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		return path
	}
	return ""
}

func discoveredInstallKind(exe string, managedRoots []string) model.InstallKind {
	if LooksLikeInstalledApp(exe) {
		return model.InstallKindInstaller
	}
	dir := filepath.Dir(exe)
	if marked := declaredPortableEntry(dir); marked != "" {
		if windowsPathKey(marked) == windowsPathKey(exe) {
			return model.InstallKindPortable
		}
		return model.InstallKindUnknown
	}
	for _, root := range managedRoots {
		if pathInside(dir, root) && windowsPathKey(filepath.Dir(dir)) == windowsPathKey(root) {
			if entry := findMainExeInDir(dir, filepath.Base(dir)); windowsPathKey(entry) == windowsPathKey(exe) {
				return model.InstallKindPortable
			}
			break
		}
	}
	return model.InstallKindUnknown
}

func versionedInstallRoot(path string) string {
	path = windowsPathKey(path)
	if versionedAppDir.MatchString(filepath.Base(path)) {
		return filepath.Dir(path)
	}
	if parent := filepath.Dir(path); strings.EqualFold(filepath.Base(parent), "versions") && numericVersion.MatchString(filepath.Base(path)) {
		return filepath.Dir(parent)
	}
	return path
}

func sameDiscoveredApp(a, b model.AppEntry, am, bm LocalAppMeta) bool {
	same := func(x, y string) bool { return x != "" && y != "" && strings.EqualFold(x, y) }
	conflicting := func(x, y string) bool { return x != "" && y != "" && !strings.EqualFold(x, y) }
	if a.InstallKind == model.InstallKindMSIX || b.InstallKind == model.InstallKindMSIX {
		return same(a.Source.MSIXFamily, b.Source.MSIXFamily)
	}
	if same(am.RegKeyPath, bm.RegKeyPath) {
		return true
	}

	nameA, nameB := CanonicalAppKey(a.DisplayName), CanonicalAppKey(b.DisplayName)
	sameName := same(nameA, nameB)
	sameProduct := same(CanonicalAppKey(a.PEProductName), CanonicalAppKey(b.PEProductName))
	versionA, versionB := comparableVersion(a.Version), comparableVersion(b.Version)
	bothRegistry := a.DiscoverySource == "registry" && b.DiscoverySource == "registry"
	if bothRegistry && (conflicting(nameA, nameB) || conflicting(versionA, versionB)) {
		return false
	}
	if same(windowsPathKey(am.RawExePath), windowsPathKey(bm.RawExePath)) {
		return true
	}
	if conflicting(a.Source.GitHubRepo, b.Source.GitHubRepo) || conflicting(a.Source.WingetID, b.Source.WingetID) ||
		conflicting(normalizeKey(a.Publisher), normalizeKey(b.Publisher)) {
		return false
	}
	if sameName && bothRegistry && (same(am.UninstallString, bm.UninstallString) || same(am.QuietUninstallString, bm.QuietUninstallString)) {
		return true
	}

	sameDir := same(windowsPathKey(am.RawInstallDir), windowsPathKey(bm.RawInstallDir))
	if sameName && sameDir && !conflicting(versionA, versionB) && (same(a.ExeName, b.ExeName) ||
		((a.ExeName == "" || b.ExeName == "") && (!bothRegistry || same(versionA, versionB)))) {
		return true
	}
	if am.RawExePath == "" || bm.RawExePath == "" {
		return false
	}
	// Updating launchers can sit next to a versioned payload such as Figma\app-126.9.10.
	dirA, dirB := windowsPathKey(filepath.Dir(am.RawExePath)), windowsPathKey(filepath.Dir(bm.RawExePath))
	rootA, rootB := versionedInstallRoot(dirA), versionedInstallRoot(dirB)
	if dirA != dirB && (rootA != rootB || (dirA != rootA && dirB != rootB)) {
		return false
	}
	peVersionA, peVersionB := comparableVersion(am.ExeVersion), comparableVersion(bm.ExeVersion)
	if conflicting(peVersionA, peVersionB) || (conflicting(versionA, versionB) && !same(peVersionA, peVersionB)) {
		return false
	}
	if (sameName || sameProduct) && same(a.ExeName, b.ExeName) {
		return true
	}
	// Auxiliary executables may advertise the parent product in PE metadata.
	// Preserve independently registered software and specifically named shortcuts.
	if bothRegistry || dirA != dirB || !sameProduct ||
		!same(normalizeKey(a.Publisher), normalizeKey(b.Publisher)) || !same(peVersionA, peVersionB) {
		return false
	}
	return (a.DiscoverySource == "registry" && isBackgroundDiscovery(b)) ||
		(b.DiscoverySource == "registry" && isBackgroundDiscovery(a))
}

func isBackgroundDiscovery(app model.AppEntry) bool {
	return app.DiscoverySource == "muicache" || app.DiscoverySource == "portable_dir" ||
		(app.DiscoverySource == "shortcut" && CanonicalAppKey(app.DisplayName) == CanonicalAppKey(app.PEProductName))
}
