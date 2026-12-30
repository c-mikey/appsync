//go:build windows || darwin

package service

import (
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/appfile"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

func sameCleanupContext(a, b scanner.LocalAppMeta) bool {
	return a.AppID == b.AppID && a.DisplayName == b.DisplayName && a.Publisher == b.Publisher &&
		a.Manual == b.Manual && a.InstallKind == b.InstallKind && a.ExeVersion == b.ExeVersion &&
		a.RawInstallDir == b.RawInstallDir && a.RawExePath == b.RawExePath && a.RegKeyPath == b.RegKeyPath && a.BundleUpgradeCode == b.BundleUpgradeCode &&
		a.UninstallString == b.UninstallString && a.QuietUninstallString == b.QuietUninstallString && a.MSIXFamily == b.MSIXFamily
}

func (s *AppService) hasCleanupReplacementLocked(session cleanupSession) bool {
	if session.portable {
		return false
	}
	name := scanner.CanonicalAppKey(session.meta.DisplayName)
	bundle := session.meta.MSIXFamily
	for id, m := range s.localMeta {
		if id == session.id {
			continue
		}
		if bundle != "" && strings.EqualFold(bundle, m.MSIXFamily) ||
			name != "" && name == scanner.CanonicalAppKey(m.DisplayName) {
			return true
		}
	}
	return false
}

// A program's uninstaller may leave a folder used by another application.
// Run the same ownership check both when listing and when committing cleanup.
func (s *AppService) excludeSharedLeftovers(id string, res *uninstaller.LeftoverScanResult) {
	if len(res.Items) == 0 {
		return
	}
	exe, _ := appfile.Executable()
	selfExe, dataDir := localPathKey(exe), localPathKey(s.store.DataDir())
	managedRoot := localPathKey(s.defaultPortableRoot())
	var paths []string
	var keys []string
	s.mu.RLock()
	for other, meta := range s.localMeta {
		if other == id {
			continue
		}
		paths = append(paths, meta.RawExePath, meta.RawInstallDir)
		if meta.RegKeyPath != "" {
			keys = append(keys, strings.ToLower(strings.TrimRight(meta.RegKeyPath, `\`)))
		}
	}
	s.mu.RUnlock()
	for i, path := range paths {
		paths[i] = localPathKey(path)
	}
	kept := res.Items[:0]
	res.TotalSizeBytes = 0
outer:
	for _, item := range res.Items {
		switch item.Kind {
		case uninstaller.LeftoverDir, uninstaller.LeftoverFile, uninstaller.LeftoverShortcut:
			path := localPathKey(item.Path)
			if path == "" || !filepath.IsAbs(path) {
				continue
			}
			if pathContains(path, selfExe) || pathContains(path, dataDir) ||
				(pathContains(dataDir, path) && !(s.cleanup.portable && pathContains(managedRoot, path))) {
				continue outer
			}
			for _, other := range paths {
				if pathContains(path, other) || pathContains(other, path) {
					continue outer
				}
			}
		case uninstaller.LeftoverRegKey:
			key := strings.ToLower(strings.TrimRight(item.Path, `\`))
			for _, other := range keys {
				if other == key || strings.HasPrefix(other, key+`\`) || strings.HasPrefix(key, other+`\`) {
					continue outer
				}
			}
		}
		kept = append(kept, item)
		res.TotalSizeBytes += item.SizeBytes
	}
	res.Items, res.TotalItems = kept, len(kept)
}

func pathContains(parent, path string) bool {
	if parent == "" || path == "" {
		return false
	}
	return strings.EqualFold(parent, path) || strings.HasPrefix(strings.ToLower(path), strings.ToLower(strings.TrimRight(parent, string(filepath.Separator))+string(filepath.Separator)))
}
