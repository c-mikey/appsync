//go:build darwin

package scanner

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ExtractAppIconsBatch 批量提取 macOS .app 应用包中的高清 .icns 图标（使用系统内置 sips 转 PNG，并统一满幅裁切为 96x96 缓存）
func ExtractAppIconsBatch(ctx context.Context, cacheDir string, metaMap map[string]LocalAppMeta) map[string]string {
	result := make(map[string]string, len(metaMap))
	if len(metaMap) == 0 {
		return result
	}
	_ = os.MkdirAll(cacheDir, 0o755)

	for appID, meta := range metaMap {
		bundleDir := strings.TrimSpace(meta.RawInstallDir)
		if bundleDir == "" || !strings.HasSuffix(strings.ToLower(bundleDir), ".app") {
			continue
		}
		icnsPath := findMacAppIconFile(bundleDir)
		info, err := os.Stat(icnsPath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		key := fmt.Sprintf("%s|%s|%s|%d|%d", icnsPath, meta.MSIXFamily, meta.ExeVersion, info.Size(), info.ModTime().UnixNano())
		sum := sha1.Sum([]byte(key))
		iconFile := filepath.Join(cacheDir, "v3_mac_"+hex.EncodeToString(sum[:8])+".png")
		if raw, err := os.ReadFile(iconFile); err == nil && usableIconPNG(raw) {
			result[appID] = iconDataPrefix + base64.StdEncoding.EncodeToString(raw)
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		cmd := exec.CommandContext(cctx, "sips", "-s", "format", "png", "-z", "128", "128", icnsPath, "--out", iconFile)
		err = cmd.Run()
		cancel()
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(iconFile)
		if err != nil || !usableIconPNG(raw) {
			continue
		}
		if normalized, err := normalizeAppIconPNG(raw); err == nil && usableIconPNG(normalized) {
			_ = os.WriteFile(iconFile, normalized, 0o644)
			raw = normalized
		}
		result[appID] = iconDataPrefix + base64.StdEncoding.EncodeToString(raw)
	}
	return result
}

func findMacAppIconFile(appBundle string) string {
	resDir := filepath.Join(appBundle, "Contents", "Resources")
	// 1. 优先读取 Info.plist 指定的 CFBundleIconFile / CFBundleIconName
	plist := readMacInfoPlist(filepath.Join(appBundle, "Contents", "Info.plist"))
	for _, key := range []string{"CFBundleIconFile", "CFBundleIconName"} {
		if name, ok := plist[key].(string); ok && strings.TrimSpace(name) != "" {
			name = strings.TrimSpace(name)
			if !filepath.IsLocal(name) {
				continue
			}
			cands := []string{filepath.Join(resDir, name)}
			if !strings.HasSuffix(strings.ToLower(name), ".icns") {
				cands = append(cands, filepath.Join(resDir, name+".icns"))
			}
			for _, c := range cands {
				if st, err := os.Stat(c); err == nil && !st.IsDir() {
					return c
				}
			}
		}
	}
	// Multiple unlabelled resources often include document icons. Do not
	// substitute the alphabetically first one for the application's icon.
	entries, err := os.ReadDir(resDir)
	if err != nil {
		return ""
	}
	var only string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".icns") {
			if only != "" {
				return ""
			}
			only = filepath.Join(resDir, e.Name())
		}
	}
	return only
}
