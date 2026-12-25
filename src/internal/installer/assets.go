//go:build windows || darwin

package installer

import (
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/netutil"
)

func bestMacAsset(assets []netutil.GitHubAsset, arch string, replacingBundle bool) netutil.GitHubAsset {
	var best netutil.GitHubAsset
	bestScore := -1
	for _, asset := range assets {
		name := strings.ToLower(asset.Name)
		ext := filepath.Ext(name)
		if ext != ".dmg" && ext != ".zip" && (ext != ".pkg" || replacingBundle) {
			continue
		}
		if hasAny(name, "windows", "win32", "win64", "linux", "appimage", "symbols", "checksums", "debug") || hasPlatformToken(name, "win") {
			continue
		}
		macName := hasAny(name, "darwin", "macos", "osx") || hasPlatformToken(name, "mac")
		if ext == ".zip" && !macName {
			continue
		}
		score := 10
		if macName {
			score += 20
		}
		if ext == ".dmg" || ext == ".zip" {
			score += 10
		}
		switch {
		case strings.Contains(name, "universal"):
			score += 30
		case hasAny(name, "arm64", "aarch64", "apple-silicon"):
			if arch != "arm64" {
				continue
			}
			score += 40
		case hasAny(name, "amd64", "x64", "x86_64", "intel"):
			if arch != "amd64" {
				continue
			}
			score += 40
		}
		if score > bestScore {
			bestScore, best = score, asset
		}
	}
	return best
}

func hasPlatformToken(name, want string) bool {
	for _, token := range strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	}) {
		if token == want {
			return true
		}
	}
	return false
}
