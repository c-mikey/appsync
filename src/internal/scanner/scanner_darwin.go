//go:build darwin

package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// LocalAppMeta 仅存于本机内存的卸载元数据（绝不同步至 GitHub 清单）
type LocalAppMeta struct {
	Manual               bool              `json:"manual,omitempty"`
	ExeVersion           string            `json:"exeVersion,omitempty"`
	AppID                string            `json:"appId"`
	DisplayName          string            `json:"displayName"`
	Publisher            string            `json:"publisher"`
	InstallKind          model.InstallKind `json:"installKind"`
	RawInstallDir        string            `json:"rawInstallDir"`
	RawExePath           string            `json:"rawExePath"`
	UninstallString      string            `json:"uninstallString"`
	QuietUninstallString string            `json:"quietUninstallString"`
	RegKeyPath           string            `json:"regKeyPath"`
	MSIXFamily           string            `json:"msixFamily"` // 在 macOS 上用于保存 CFBundleIdentifier
}

// ScanLocalMachine 执行纯本地离线扫描（/Applications + ~/Applications + Homebrew Cask + Mac App Store）
func ScanLocalMachine(ctx context.Context, machineID, machineName string, portableDirs []string, managedPortableRoots ...string) model.ScanResult {
	res, _ := ScanLocalMachineWithMeta(ctx, machineID, machineName, portableDirs, managedPortableRoots...)
	return res
}

// ScanLocalMachineWithMeta 扫描本机 macOS 应用并生成脱敏清单与卸载元数据
func ScanLocalMachineWithMeta(ctx context.Context, machineID, machineName string, portableDirs []string, managedPortableRoots ...string) (model.ScanResult, map[string]LocalAppMeta) {
	start := time.Now()
	now := model.NowRFC3339()

	searchDirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		searchDirs = append(searchDirs, filepath.Join(home, "Applications"))
	}
	searchDirs = append(searchDirs, portableDirs...)
	searchDirs = append(searchDirs, managedPortableRoots...)

	caskByAppName := scanHomebrewCasks()
	seenBundle := make(map[string]bool)
	entries := make([]model.AppEntry, 0, 64)
	metaMap := make(map[string]LocalAppMeta, 64)

	var registryCount, portableCount, tier1, tier2, tier3 int

	for _, root := range searchDirs {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		items, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, item := range items {
			if !item.IsDir() || !strings.HasSuffix(strings.ToLower(item.Name()), ".app") {
				continue
			}
			if strings.EqualFold(item.Name(), "AppSync.app") {
				continue
			}
			appPath := filepath.Join(root, item.Name())
			lowPath := strings.ToLower(appPath)
			if seenBundle[lowPath] {
				continue
			}
			seenBundle[lowPath] = true

			entry, meta := inspectMacAppBundle(ctx, appPath, caskByAppName, now)
			if entry.DisplayName == "" || meta.RawExePath == "" {
				continue
			}
			if _, exists := metaMap[entry.AppID]; exists {
				if meta.MSIXFamily != "" {
					continue
				}
				hash := fnv.New64a()
				_, _ = hash.Write([]byte(appPath))
				entry.AppID = fmt.Sprintf("%s.variant-%x", entry.AppID, hash.Sum64())
				meta.AppID = entry.AppID
			}
			entries = append(entries, entry)
			metaMap[entry.AppID] = meta

			if entry.InstallKind == model.InstallKindPortable {
				portableCount++
			} else {
				registryCount++
			}
			switch entry.PedigreeTier {
			case model.Tier1Exact:
				tier1++
			case model.Tier2Clues:
				tier2++
			default:
				tier3++
			}
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].DisplayName) < strings.ToLower(entries[j].DisplayName)
	})

	manifest := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     machineID,
		MachineName:   machineName,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		UpdatedAt:     now,
		Apps:          entries,
	}
	summary := model.ScanSummary{
		ScannedAt:       now,
		DurationMs:      time.Since(start).Milliseconds(),
		TotalFound:      len(entries),
		ActuallyUsed:    len(entries),
		RegistryCount:   registryCount,
		PortableCount:   portableCount,
		Tier1ExactCount: tier1,
		Tier2CluesCount: tier2,
		Tier3Count:      tier3,
	}
	return model.ScanResult{Summary: summary, Manifest: manifest}, metaMap
}

func LooksLikeInstalledApp(string) bool { return true }

func inspectMacAppBundle(ctx context.Context, appPath string, caskByAppName map[string]string, now string) (model.AppEntry, LocalAppMeta) {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	plist := readMacInfoPlist(plistPath)

	baseName := strings.TrimSuffix(filepath.Base(appPath), ".app")
	displayName := firstString(plist, "CFBundleDisplayName", "CFBundleName")
	if displayName == "" {
		displayName = baseName
	}
	version := firstString(plist, "CFBundleShortVersionString", "CFBundleVersion")
	bundleID := firstString(plist, "CFBundleIdentifier")
	exeName := firstString(plist, "CFBundleExecutable")
	sparkleURL := firstString(plist, "SUFeedURL")
	copyright := firstString(plist, "NSHumanReadableCopyright")

	rawExe := ""
	if exeName != "" {
		cand := filepath.Join(appPath, "Contents", "MacOS", exeName)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			rawExe = cand
		}
	}

	// 判断安装类型：Mac App Store / Homebrew Cask / 标准 .app 安装包
	kind := model.InstallKindInstaller
	discovery := "applications"
	if _, err := os.Stat(filepath.Join(appPath, "Contents", "_MASReceipt", "receipt")); err == nil {
		kind = model.InstallKindMSIX // 在 UI 中对应 Store / App Store 分类
		discovery = "app_store"
	}

	var exactSignals []string
	var clueSignals []string
	src := model.SourceInfo{Kind: "unknown"}

	// 1. Electron app-update.yml 血统（macOS 位于 Contents/Resources/app-update.yml）
	if rawExe != "" {
		electron := DetectElectronPedigree(rawExe)
		if gh := electron.GitHubRepo(); gh != "" {
			exactSignals = append(exactSignals, "electron_github:"+gh)
			src.Kind = "github_release"
			src.GitHubRepo = gh
			src.Confidence = 0.98
			src.ResolvedBy = "electron_meta"
		} else if electron.URL != "" {
			exactSignals = append(exactSignals, "electron_url")
			src.Kind = "official_web"
			src.HomepageURL = electron.URL
			src.Confidence = 0.90
			src.ResolvedBy = "electron_meta"
		}
		// 1.5 现代框架更新清单（如 nsh-updater.json / updater.json）
		if updMeta := DetectAppUpdaterPedigree(rawExe); updMeta != nil {
			if updMeta.GitHubRepo != "" {
				exactSignals = append(exactSignals, "app_updater_github:"+updMeta.GitHubRepo)
				if src.Kind == "unknown" || src.GitHubRepo == "" {
					src.Kind = "github_release"
					src.GitHubRepo = updMeta.GitHubRepo
					src.Confidence = 0.98
					src.ResolvedBy = "app_updater_meta"
				}
			} else if updMeta.HomepageURL != "" {
				exactSignals = append(exactSignals, "app_updater_url")
				if src.Kind == "unknown" {
					src.Kind = "official_web"
					src.HomepageURL = updMeta.HomepageURL
					src.Confidence = 0.92
					src.ResolvedBy = "app_updater_meta"
				}
			}
		}
		// 2. Go buildinfo 血统
		if goMod := DetectGoBuildInfo(rawExe); goMod != "" && strings.Contains(goMod, "/") {
			exactSignals = append(exactSignals, "go_buildinfo:"+goMod)
			if src.Kind == "unknown" {
				if strings.Contains(strings.ToLower(goMod), "github.com/") {
					parts := strings.Split(goMod, "/")
					if len(parts) >= 3 {
						src.Kind = "github_release"
						src.GitHubRepo = parts[1] + "/" + parts[2]
						src.Confidence = 0.96
						src.ResolvedBy = "go_buildinfo"
					}
				} else {
					src.Kind = "official_web"
					src.HomepageURL = "https://" + goMod
					src.Confidence = 0.90
					src.ResolvedBy = "go_buildinfo"
				}
			}
		}
	}

	// 3. Homebrew Cask 精确命中
	if cask, ok := caskByAppName[strings.ToLower(filepath.Base(appPath))]; ok && cask != "" {
		kind = model.InstallKindPkgManager
		discovery = "homebrew_cask"
		exactSignals = append(exactSignals, "homebrew_cask:"+cask)
		if src.Kind == "unknown" {
			src.Kind = "homebrew_cask"
			src.WingetID = "brew:" + cask // 复用跨平台包管理器 ID 槽位
			src.Confidence = 0.98
			src.ResolvedBy = "homebrew_cask"
		} else if src.WingetID == "" {
			src.WingetID = "brew:" + cask
		}
	}

	// 4. Sparkle 自动更新源（SUFeedURL）——仅记录非机器 feed 的真实主页
	if sparkleURL != "" && (strings.HasPrefix(sparkleURL, "http://") || strings.HasPrefix(sparkleURL, "https://")) && !IsMachineUpdaterURL(sparkleURL) {
		exactSignals = append(exactSignals, "sparkle_feed")
		if src.Kind == "unknown" {
			src.Kind = "official_web"
			src.HomepageURL = sparkleURL
			src.Confidence = 0.86
			src.ResolvedBy = "sparkle_feed"
		}
	}

	// 5. macOS 下载来源扩展属性 (kMDItemWhereFroms)
	if dlURL := readMacWhereFromURL(ctx, appPath); dlURL != "" {
		exactSignals = append(exactSignals, "mac_wherefrom")
		src.DownloadPageURL = dlURL
		if src.Kind == "unknown" {
			src.Kind = "official_web"
			src.Confidence = 0.85
			src.ResolvedBy = "mac_wherefrom"
		}
	}

	if discovery == "app_store" {
		exactSignals = append(exactSignals, "mac_app_store")
		src.MSIXFamily = bundleID
		if src.Kind == "unknown" {
			src.Kind = "app_store"
			src.Confidence = 0.95
			src.ResolvedBy = "mas_receipt"
		}
	}

	if ApplyKnownOfficialSource(displayName, &src) {
		exactSignals = append(exactSignals, "builtin_catalog")
	}

	publisher := inferPublisherFromBundleID(bundleID, copyright)
	if bundleID != "" {
		clueSignals = append(clueSignals, "bundle_id:"+bundleID)
	}
	if publisher != "" {
		clueSignals = append(clueSignals, "publisher")
	}

	tier := model.Tier3Unknown
	status := model.SourceUnresolved
	if len(exactSignals) > 0 {
		tier = model.Tier1Exact
		status = model.SourceIdentified
	} else if len(clueSignals) > 0 {
		tier = model.Tier2Clues
		status = model.SourceNeedsAI
	}

	appID := buildMacAppID(bundleID, displayName)
	entry := model.AppEntry{
		AppID:           appID,
		DisplayName:     displayName,
		Version:         version,
		Publisher:       publisher,
		PEProductName:   displayName,
		InstallKind:     kind,
		DiscoverySource: discovery,
		ActuallyUsed:    true,
		Usage:           model.UsageSignals{HasShortcut: true},
		InstallPath:     SanitizePath(appPath),
		ExeName:         filepath.Base(appPath),
		PedigreeTier:    tier,
		SourceStatus:    status,
		ExactSignals:    exactSignals,
		ClueSignals:     clueSignals,
		Source:          src,
		UserState:       model.StateTracked,
		LastSeenAt:      now,
	}
	meta := LocalAppMeta{
		AppID:         appID,
		DisplayName:   displayName,
		Publisher:     publisher,
		InstallKind:   kind,
		RawInstallDir: appPath,
		RawExePath:    rawExe,
		ExeVersion:    version,
		MSIXFamily:    bundleID,
	}
	return entry, meta
}

func readMacInfoPlist(plistPath string) map[string]any {
	out := make(map[string]any)
	if _, err := os.Stat(plistPath); err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", plistPath).Output()
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func scanHomebrewCasks() map[string]string {
	out := make(map[string]string)
	for _, root := range []string{"/opt/homebrew/Caskroom", "/usr/local/Caskroom"} {
		casks, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, c := range casks {
			if !c.IsDir() || strings.HasPrefix(c.Name(), ".") {
				continue
			}
			caskName := c.Name()
			vers, err := os.ReadDir(filepath.Join(root, caskName))
			if err != nil {
				continue
			}
			for _, v := range vers {
				if !v.IsDir() || strings.HasPrefix(v.Name(), ".") {
					continue
				}
				items, err := os.ReadDir(filepath.Join(root, caskName, v.Name()))
				if err != nil {
					continue
				}
				for _, it := range items {
					if strings.HasSuffix(strings.ToLower(it.Name()), ".app") {
						out[strings.ToLower(it.Name())] = caskName
					}
				}
			}
		}
	}
	return out
}

func readMacWhereFromURL(ctx context.Context, path string) string {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(cctx, "mdls", "-raw", "-name", "kMDItemWhereFroms", path).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		l := strings.TrimSpace(strings.Trim(line, `",()`))
		if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
			return l
		}
	}
	return ""
}

func inferPublisherFromBundleID(bundleID, copyright string) string {
	if bundleID != "" {
		parts := strings.Split(bundleID, ".")
		if len(parts) >= 2 && (parts[0] == "com" || parts[0] == "org" || parts[0] == "io" || parts[0] == "net" || parts[0] == "cn") {
			vendor := parts[1]
			if len(vendor) > 1 {
				return strings.ToUpper(vendor[:1]) + vendor[1:]
			}
		}
	}
	if copyright != "" {
		runes := []rune(copyright)
		if len(runes) > 48 {
			return string(runes[:48])
		}
		return copyright
	}
	return ""
}

func buildMacAppID(bundleID, displayName string) string {
	if strings.TrimSpace(bundleID) != "" {
		return strings.ToLower(strings.TrimSpace(bundleID))
	}
	var b strings.Builder
	for _, r := range strings.ToLower(displayName) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r >= 0x4e00 {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "mac.app"
	}
	return "mac." + b.String()
}
