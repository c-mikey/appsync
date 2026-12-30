// Package appfile tracks the portable program's path after an in-place update.
package appfile

import (
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var (
	programMu   sync.RWMutex
	renamed     string
	releaseName = regexp.MustCompile(`(?i)^AppSync-v([0-9]+\.[0-9]+\.[0-9]+)-windows-amd64\.exe$`)
)

// On Windows os.Executable keeps returning the launch name after a rename.
func Executable() (string, error) {
	programMu.RLock()
	defer programMu.RUnlock()
	return executable()
}

func executable() (string, error) {
	if renamed != "" {
		return renamed, nil
	}
	return os.Executable()
}

// Older WebView2 profiles use the original executable basename under APPDATA.
// Keep the profile in place. Never accept an arbitrary directory from the marker.
func LegacyProfile(dataDir string) string {
	marker := filepath.Join(dataDir, "webview-origin.txt")
	if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() || info.Size() > 255 {
		return ""
	}
	name, err := os.ReadFile(marker)
	if err != nil || !releaseName.Match(name) {
		return ""
	}
	return profileFor(string(name))
}

func profileFor(name string) string {
	base := os.Getenv("APPDATA")
	if !filepath.IsAbs(base) {
		return ""
	}
	profile := filepath.Join(base, name)
	if st, err := os.Stat(filepath.Join(profile, "EBWebView")); err == nil && st.IsDir() {
		return profile
	}
	return ""
}
