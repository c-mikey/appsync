//go:build windows

package uninstaller

import (
	"os"
	"path/filepath"
	"regexp"
)

var corporateSuffix = regexp.MustCompile(`(?i)(?:[\s.,]+(?:inc(?:orporated)?|llc|ltd|limited|corp(?:oration)?|co(?:mpany)?|gmbh|plc))+[\s.]*$`)

func windowsPublisherContainer(token string) bool {
	switch token {
	case "google", "adobe", "nvidia", "intel", "amd", "tencent", "bytedance", "alibaba", "baidu", "oracle", "jetbrains", "mozilla":
		return true
	default:
		return len([]rune(token)) >= 3 && !forbiddenGenericTokens[token]
	}
}

func extractSafePublisherNames(publisher string) map[string]bool {
	names := make(map[string]bool)
	for _, name := range []string{publisher, corporateSuffix.ReplaceAllString(publisher, "")} {
		if token := normalizeToken(name); windowsPublisherContainer(token) {
			names[token] = true
		}
	}
	return names
}

func windowsDataLeftovers(appNames, publishers map[string]bool, paths windowsCleanupPaths) []LeftoverItem {
	roots := []struct{ path, label string }{
		{os.Getenv("APPDATA"), "AppData\\Roaming 配置与缓存"},
		{os.Getenv("LOCALAPPDATA"), "AppData\\Local 数据与缓存"},
		{os.Getenv("ProgramData"), "ProgramData 公共数据"},
	}
	var items []LeftoverItem
	add := func(path, reason string) {
		if _, ok := safeExistingItem(path, LeftoverDir, paths); ok {
			items = append(items, LeftoverItem{
				Kind: LeftoverDir, Path: path, Confidence: "medium", Reason: reason + "（可能包含个人配置或资料）",
			})
		}
	}
	for _, root := range roots {
		if !hasPlainExistingPath(root.path) {
			continue
		}
		entries, err := os.ReadDir(root.path)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			token := normalizeToken(entry.Name())
			path := filepath.Join(root.path, entry.Name())
			if publishers[token] {
				if _, ok := safeExistingItem(path, LeftoverDir, paths); !ok {
					continue
				}
				children, err := os.ReadDir(path)
				if err != nil {
					continue
				}
				for _, child := range children {
					if child.IsDir() && appNames[normalizeToken(child.Name())] {
						add(filepath.Join(path, child.Name()), root.label+" · 厂商下的应用目录")
					}
				}
			} else if appNames[token] {
				add(path, root.label+" · 同名目录")
			}
		}
	}
	return items
}
