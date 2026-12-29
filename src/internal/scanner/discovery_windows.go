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
	"sync"

	"github.com/appsync-project/appsync/internal/model"
	"golang.org/x/sys/windows"
)

func discoverDesktopCandidates(ctx context.Context, roots, managedRoots []string, muiCache map[string]bool) ([]candidateApp, map[string]bool, map[string][]string) {
	var registryApps []rawRegApp
	var wg sync.WaitGroup
	wg.Go(func() { registryApps = scanUninstallRegistry() })
	shortcuts := discoverShortcuts(ctx)
	wg.Wait()
	candidates, shortcutPaths := desktopCandidates(registryApps, shortcuts, muiCache, roots, managedRoots)
	return candidates, shortcutPaths, shortcutIconSources(shortcuts, shortcutPaths)
}

func shortcutIconSources(shortcuts []shortcutItem, shortcutPaths map[string]bool) map[string][]string {
	icons := make(map[string][]string)
	for _, shortcut := range shortcuts {
		key, icon := windowsPathKey(shortcut.TargetPath), strings.TrimSpace(shortcut.IconLocation)
		if icon != "" && shortcutPaths[key] && !isUninstallerOrHelper(shortcut.TargetPath, shortcut.ShortcutName) {
			icons[key] = append(icons[key], icon)
		}
	}
	return icons
}

func desktopCandidates(registryApps []rawRegApp, shortcuts []shortcutItem, muiCache map[string]bool, roots, managedRoots []string) ([]candidateApp, map[string]bool) {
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
		if shortcut.PythonIdle {
			app := byExecutable[pathKey]
			if app.Name == shortcut.ShortcutName {
				app.PythonIdleShortcut = true
				byExecutable[pathKey] = app
			}
		}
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
		if !ScansPortableDirectory(root) || seenRoots[key] {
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
			} else if entry.IsDir() && ScansPortableDirectory(sub) {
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
		if !IsFilteredNoiseEntry(app.Name, filepath.Base(app.ExePath)) {
			registryNames[CanonicalAppKey(app.Name)]++
		}
	}
	candidates := make([]candidateApp, 0, len(registryApps)+len(byExecutable))
	for _, app := range registryApps {
		exePath := app.ExePath
		inferredEntry := app.InferredEntry
		installLocation := app.InstallLocation
		if installLocation == "" {
			installLocation = registeredUninstallDir(app.UninstallString, app.QuietUninstallString)
			if exePath == "" && installLocation != "" {
				exePath = findRegisteredExeInDir(installLocation, app.Name)
			}
		}
		if key := CanonicalAppKey(app.Name); (exePath == "" || inferredEntry) && key != "" && registryNames[key] == 1 {
			if path := shortcutByName[key]; pathInside(path, installLocation) &&
				(exePath == "" || sameIdentityValue(windowsPathKey(exePath), windowsPathKey(path))) {
				exePath = path
				inferredEntry = false
			}
		}
		launcher, inactiveEntry := "", ""
		if CanonicalAppKey(app.Name) == "qoder" && normalizeKey(app.Publisher) == "qoder" &&
			registryNames["qoder"] == 1 && installLocation != "" {
			if path := shortcutByName["qoder"]; path != "" {
				if active := qoderActiveEntry(path, installLocation, app.Version); active != "" {
					launcher, inactiveEntry, exePath = path, exePath, active
				}
			}
		}
		if exePath == "" && app.InstallLocation == "" {
			installLocation = ""
		}
		candidates = append(candidates, candidateApp{
			Name:                 app.Name,
			Version:              app.Version,
			Publisher:            app.Publisher,
			URLInfo:              app.URLInfo,
			InstallLocation:      installLocation,
			ExePath:              exePath,
			DisplayIcon:          app.DisplayIcon,
			UninstallString:      app.UninstallString,
			QuietUninstallString: app.QuietUninstallString,
			RegKeyPath:           app.RegKeyPath,
			BundleUpgradeCode:    app.BundleUpgradeCode,
			WinGetPackageID:      app.WinGetPackageID,
			WinGetSourceID:       app.WinGetSourceID,
			InstallKind:          model.InstallKindInstaller,
			DiscoverySource:      "registry",
			InferredEntry:        inferredEntry && launcher == "",
			RegisteredLauncher:   launcher,
			InactiveEntry:        inactiveEntry,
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

func appendWindowsPackages(candidates []candidateApp, packages []msixPackage) []candidateApp {
	for _, app := range packages {
		if IsWindowsInboxFamily(app.Family) {
			continue
		}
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
	return candidates
}

// Qoder keeps its launcher outside the registered directory and records the
// active payload separately from the older root executable.
func qoderActiveEntry(launcher, installDir, version string) string {
	if !strings.EqualFold(filepath.Base(launcher), "Qoder Launcher.exe") || !numericVersion.MatchString(version) {
		return ""
	}
	statePath := filepath.Join(filepath.Dir(launcher), "state.ini")
	data, err := readSourceMetadata(statePath, 4096)
	if err != nil {
		return ""
	}
	state := make(map[string]string)
	inLauncher := false
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inLauncher = line == "[launcher]"
			continue
		}
		if key, value, ok := strings.Cut(line, "="); inLauncher && ok {
			if _, duplicate := state[key]; duplicate {
				return ""
			}
			state[key] = strings.TrimSpace(value)
		}
	}
	targetVersion := state["targetVersion"]
	if state["schemaVersion"] != "3" || state["status"] != "healthy" ||
		windowsPathKey(state["installDir"]) != windowsPathKey(installDir) ||
		!numericVersion.MatchString(targetVersion) || comparableVersion(targetVersion) != comparableVersion(version) {
		return ""
	}
	expected := filepath.Join(".qoder-versions", targetVersion, "Qoder.exe")
	if windowsPathKey(state["appExecutable"]) != windowsPathKey(expected) {
		return ""
	}
	target := filepath.Join(installDir, expected)
	if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
		if realTarget, err := filepath.EvalSymlinks(target); err == nil && MatchesResolvedEntry(target, realTarget) {
			return target
		}
	}
	return ""
}

// MatchesResolvedEntry permits DOS name expansion by EvalSymlinks, but not
// redirects through junctions or symbolic links to different locations.
func MatchesResolvedEntry(target, resolved string) bool {
	if windowsPathKey(target) == windowsPathKey(resolved) {
		return true
	}
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return false
	}
	n, err := windows.GetLongPathName(p, nil, 0)
	if err != nil || n == 0 || n > 32768 {
		return false
	}
	buf := make([]uint16, n)
	written, err := windows.GetLongPathName(p, &buf[0], n)
	return err == nil && written > 0 && written < n &&
		windowsPathKey(windows.UTF16ToString(buf[:written])) == windowsPathKey(resolved)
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

var standardUninstaller = regexp.MustCompile(`(?i)(?:^unins\d+|uninstall|uninst)\.exe$`)

var registeredUninstaller = regexp.MustCompile(`(?i)(?:^uninstall.*|^uninst.*|^unins\d+|.*(?:uninstall|uninst)|maintenancetool)\.exe$`)

func registeredUninstallDir(commands ...string) string {
	for _, command := range commands {
		exe := cleanExeFromIconOrCmd(command)
		if !registeredUninstaller.MatchString(filepath.Base(exe)) {
			continue
		}
		dir := filepath.Dir(exe)
		if isScopedInstallDir(dir) {
			return dir
		}
	}
	return ""
}

// Some device vendors name every shortcut simply “管理工具”. Use the device
// name only if the signed companion, registration and shortcut all agree.
// This is a display hint, never a source, executable or uninstall permission.
func signedDeviceManagerLabel(c candidateApp, pe peMeta, candidates []candidateApp) string {
	if c.DiscoverySource != "shortcut" || c.Name != "管理工具" || c.InstallKind != model.InstallKindInstaller ||
		c.ExePath == "" || pe.Signer == "" || !isScopedInstallDir(filepath.Dir(c.ExePath)) || len(filepath.VolumeName(c.ExePath)) != 2 {
		return ""
	}
	dir := filepath.Dir(c.ExePath)
	companion := filepath.Join(dir, "uninst.exe")
	record := ""
	for _, reg := range candidates {
		if reg.DiscoverySource != "registry" || !strings.EqualFold(reg.UninstallString, `"`+companion+`"`) {
			continue
		}
		if record != "" || reg.QuietUninstallString != "" || !strings.HasSuffix(reg.Name, " 卸载") {
			return ""
		}
		record = reg.Name
	}
	if record == "" {
		return ""
	}
	for _, path := range []string{c.ExePath, companion} {
		if resolved, err := filepath.EvalSymlinks(path); err != nil || !MatchesResolvedEntry(path, resolved) {
			return ""
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, f := range files {
		if strings.EqualFold(filepath.Ext(f.Name()), ".exe") && !strings.EqualFold(f.Name(), "uninst.exe") &&
			!strings.EqualFold(f.Name(), filepath.Base(c.ExePath)) {
			return ""
		}
	}
	info, ok := readNativePEMetadata(companion)
	if !ok || !TrustedWindowsFile(companion) || !TrustedWindowsFile(c.ExePath) {
		return ""
	}
	return deviceManagerLabel(record, c.Name, pe.Signer, info)
}

func deviceManagerLabel(registration, shortcut, signer string, companion peMeta) string {
	prefix, ok := strings.CutSuffix(companion.FileDescription, "驱动")
	if !ok || !strings.HasSuffix(strings.ToLower(prefix), "ukey") || !strings.HasPrefix(registration, prefix+shortcut) ||
		signer == "" || !strings.EqualFold(signer, companion.Signer) {
		return ""
	}
	return prefix + shortcut
}

func isScopedInstallDir(dir string) bool {
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || isNonAppDirectory(dir) {
		return false
	}
	key := windowsPathKey(dir)
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "LOCALAPPDATA", "APPDATA", "USERPROFILE"} {
		if key == windowsPathKey(os.Getenv(env)) {
			return false
		}
	}
	return key != windowsPathKey(filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"))
}

func ScansPortableDirectory(path string) bool {
	return filepath.IsAbs(path) && !isNonAppDirectory(path)
}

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
		!isNonAppDirectory(filepath.Dir(path)) && !IsFilteredNoiseEntry("", filepath.Base(path)) &&
		!isUninstallerOrHelper(path, "") && !setupNamePatternRe.MatchString(executableStem(path))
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
	data, err := readSourceMetadata(marker, 4096)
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
	same, conflicting := sameIdentityValue, conflictingIdentityValues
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
	publisherConflict := conflicting(normalizeKey(a.Publisher), normalizeKey(b.Publisher))
	if bothRegistry && (conflicting(nameA, nameB) || conflicting(versionA, versionB) || publisherConflict) {
		return false
	}
	if same(windowsPathKey(am.RawExePath), windowsPathKey(bm.RawExePath)) {
		return !bothRegistry ||
			(!conflicting(windowsPathKey(am.RawInstallDir), windowsPathKey(bm.RawInstallDir)) &&
				!conflicting(am.UninstallString, bm.UninstallString))
	}
	if conflicting(a.Source.GitHubRepo, b.Source.GitHubRepo) || conflicting(a.Source.WingetID, b.Source.WingetID) {
		return false
	}
	if bothRegistry {
		sameUninstaller := same(am.UninstallString, bm.UninstallString) || same(am.QuietUninstallString, bm.QuietUninstallString)
		return sameName && same(versionA, versionB) && sameUninstaller &&
			same(windowsPathKey(am.RawInstallDir), windowsPathKey(bm.RawInstallDir)) &&
			(am.RawExePath == "" || bm.RawExePath == "")
	}
	if b.DiscoverySource == "registry" {
		a, b, am, bm = b, a, bm, am
	}
	hasRegistration := a.DiscoverySource == "registry"
	if am.RawExePath == "" || bm.RawExePath == "" {
		// NVIDIA records its installer cache as InstallLocation. Only join
		// its matching display package and signed shortcut under the same
		// NVIDIA root. Never attach an unrelated shortcut by name alone.
		return hasRegistration && am.RawExePath == "" && b.DiscoverySource == "shortcut" &&
			sameName && nameA == "nvidiaapp" && same(versionA, versionB) &&
			same(comparableVersion(bm.ExeVersion), versionA) && nvidiaDisplayEntry(a, b, am, bm)
	}
	sameSigner := same(normalizeKey(a.SignerSubject), normalizeKey(b.SignerSubject))
	if hasRegistration && sameSigner && am.RegisteredLauncher != "" {
		if b.DiscoverySource == "shortcut" && same(windowsPathKey(am.RegisteredLauncher), windowsPathKey(bm.RawExePath)) {
			return true
		}
		if isBackgroundDiscovery(b) && sameProduct && same(windowsPathKey(am.InactiveEntry), windowsPathKey(bm.RawExePath)) {
			return true
		}
	}
	dirA, dirB := windowsPathKey(filepath.Dir(am.RawExePath)), windowsPathKey(filepath.Dir(bm.RawExePath))
	rootA, rootB := versionedInstallRoot(dirA), versionedInstallRoot(dirB)
	sameLayout := dirA == dirB || (rootA == rootB && (dirA == rootA || dirB == rootB))
	if hasRegistration && dirA == dirB && same(comparableVersion(am.ExeVersion), comparableVersion(bm.ExeVersion)) {
		if qqpcAccessoryPair(a, b) || (bm.PythonIdleShortcut && pythonIdlePair(a, b)) {
			return true
		}
	}
	if hasRegistration && b.DiscoverySource == "shortcut" && sameSigner && sameName && sameProduct &&
		!publisherConflict && same(a.ExeName, b.ExeName) && same(versionA, versionB) &&
		same(comparableVersion(am.ExeVersion), versionA) && same(comparableVersion(bm.ExeVersion), versionA) &&
		windowsPathKey(am.RawInstallDir) == dirB && filepath.Dir(dirA) == dirB &&
		same(comparableVersion(filepath.Base(dirA)), versionA) {
		// Chromium-style layout: shortcut at application root, registered
		// copy immediately below it in the *current* version directory.
		return true
	}
	if hasRegistration && launcherPair(a, b) {
		// Signed launchers can report their own version. The installation
		// folder and the specific payload layout corroborate this relationship.
		return sameLayout || (pathInside(bm.RawExePath, am.RawInstallDir) &&
			(pathInside(dirB, dirA) && isApplicationBin(filepath.Base(dirB)) && filepath.Dir(dirB) == dirA ||
				dirA != dirB && filepath.Dir(dirA) == filepath.Dir(dirB) && filepath.Dir(dirA) == windowsPathKey(am.RawInstallDir)))
	}

	if !sameLayout {
		return false
	}
	sameExecutablePublisher := same(normalizeKey(am.PEPublisher), normalizeKey(bm.PEPublisher))
	if publisherConflict && !(hasRegistration && sameProduct && (sameExecutablePublisher || sameSigner)) {
		return false
	}
	peVersionA, peVersionB := comparableVersion(am.ExeVersion), comparableVersion(bm.ExeVersion)
	if conflicting(peVersionA, peVersionB) || (conflicting(versionA, versionB) && !same(peVersionA, peVersionB)) {
		return false
	}
	if (sameName || sameProduct) && same(a.ExeName, b.ExeName) {
		return true
	}
	return hasRegistration && dirA == dirB && sameProduct && isBackgroundDiscovery(b) &&
		(same(normalizeKey(a.Publisher), normalizeKey(b.Publisher)) || sameExecutablePublisher || sameSigner) &&
		same(peVersionA, peVersionB)
}

func nvidiaDisplayEntry(reg, link model.AppEntry, am, bm LocalAppMeta) bool {
	const company = "nvidiacorporation"
	if normalizeKey(reg.Publisher) != company || normalizeKey(link.Publisher) != company ||
		normalizeKey(link.SignerSubject) != company || normalizeKey(link.PEProductName) != "nvidiaapp" ||
		!strings.HasSuffix(strings.ToLower(am.RegKeyPath), "_display.nvapp") ||
		!strings.HasPrefix(strings.ToLower(am.RegKeyPath), "hklm\\") {
		return false
	}
	cache := windowsPathKey(am.RawInstallDir)
	parent := filepath.Dir(cache)
	root := filepath.Dir(parent)
	return filepath.IsAbs(cache) && filepath.Base(root) == "nvidia corporation" && filepath.Base(parent) == "installer2" &&
		strings.HasPrefix(filepath.Base(cache), "display.nvapp.{") &&
		windowsPathKey(bm.RawExePath) == filepath.Join(root, "nvidia app", "cef", "nvidia app.exe")
}

func isBackgroundDiscovery(app model.AppEntry) bool {
	return app.DiscoverySource == "muicache" || app.DiscoverySource == "portable_dir" ||
		(app.DiscoverySource == "shortcut" && CanonicalAppKey(app.DisplayName) == CanonicalAppKey(app.PEProductName))
}
