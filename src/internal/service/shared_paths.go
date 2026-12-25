//go:build windows || darwin

package service

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/uninstaller"
)

// A program's uninstaller may leave a folder used by another application.
// Run the same ownership check both when listing and when committing cleanup.
func (s *AppService) excludeSharedLeftovers(id string, res *uninstaller.LeftoverScanResult) {
	if len(res.Items) == 0 {
		return
	}
	exe, _ := os.Executable()
	paths := []string{exe, s.store.DataDir()}
	var keys []string
	s.mu.RLock()
	for other, meta := range s.localMeta {
		if other == id {
			continue
		}
		paths = append(paths, meta.RawExePath, meta.RawInstallDir)
		if meta.RegKeyPath != "" {
			keys = append(keys, strings.ToLower(meta.RegKeyPath))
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
			for _, other := range paths {
				if other == path || strings.HasPrefix(other, path+string(filepath.Separator)) {
					continue outer
				}
			}
		case uninstaller.LeftoverRegKey:
			key := strings.ToLower(strings.TrimRight(item.Path, `\`))
			for _, other := range keys {
				if other == key || strings.HasPrefix(other, key+`\`) {
					continue outer
				}
			}
		}
		kept = append(kept, item)
		res.TotalSizeBytes += item.SizeBytes
	}
	res.Items, res.TotalItems = kept, len(kept)
}
