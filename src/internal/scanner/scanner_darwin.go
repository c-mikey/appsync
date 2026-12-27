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
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// LocalAppMeta 仅存于本机内存的卸载元数据（绝不同步至 GitHub 清单）
type LocalAppMeta struct {
	BundleUpgradeCode    string            `json:"-"`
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

// Local macOS paths never refer to Windows system tools.
func IsWindowsInboxPath(string) bool { return false }

// MatchesResolvedEntry keeps the original case-sensitive path boundary on macOS.
func MatchesResolvedEntry(target, resolved string) bool {
	return filepath.Clean(target) == filepath.Clean(resolved)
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

	caskByInstallPath := scanHomebrewCasks("/opt/homebrew/Caskroom", "/usr/local/Caskroom")
	entries, metaMap := scanMacBundles(ctx, searchDirs, caskByInstallPath, now)

	var registryCount, portableCount, tier1, tier2, tier3 int
	for _, entry := range entries {
		switch entry.InstallKind {
		case model.InstallKindPortable:
			portableCount++
		case model.InstallKindInstaller:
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

func scanMacBundles(ctx context.Context, dirs []string, caskByInstallPath map[string]string, now string) ([]model.AppEntry, map[string]LocalAppMeta) {
	type physicalBundle struct {
		device int32
		inode  uint64
	}
	seenBundle := make(map[physicalBundle]bool)
	entries := make([]model.AppEntry, 0, 64)
	metaMap := make(map[string]LocalAppMeta, 64)

	for _, root := range dirs {
		root = strings.TrimSpace(root)
		if !filepath.IsAbs(root) {
			continue
		}
		items, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, item := range items {
			if ctx.Err() != nil {
				return entries, metaMap
			}
			if !strings.EqualFold(filepath.Ext(item.Name()), ".app") || (!item.IsDir() && item.Type()&os.ModeSymlink == 0) {
				continue
			}
			if strings.EqualFold(item.Name(), "AppSync.app") {
				continue
			}
			appPath := filepath.Join(root, item.Name())
			resolvedPath, err := filepath.EvalSymlinks(appPath)
			if err != nil || isMacSystemBundlePath(resolvedPath) || strings.EqualFold(filepath.Base(resolvedPath), "AppSync.app") {
				continue
			}
			cask := caskByInstallPath[resolvedPath]
			if !item.IsDir() && cask == "" {
				continue
			}
			info, err := os.Stat(resolvedPath)
			if err != nil || !info.IsDir() {
				continue
			}
			stat := info.Sys().(*syscall.Stat_t)
			identity := physicalBundle{device: stat.Dev, inode: stat.Ino}
			if seenBundle[identity] {
				continue
			}

			entry, meta := inspectMacAppBundle(ctx, appPath, resolvedPath, cask, now)
			if entry.DisplayName == "" || meta.RawExePath == "" {
				continue
			}
			seenBundle[identity] = true
			if _, exists := metaMap[entry.AppID]; exists {
				// The same bundle ID can have separate installed copies.
				hash := fnv.New64a()
				_, _ = hash.Write([]byte(resolvedPath))
				entry.AppID = fmt.Sprintf("%s.variant-%x", entry.AppID, hash.Sum64())
				meta.AppID = entry.AppID
			}
			entries = append(entries, entry)
			metaMap[entry.AppID] = meta
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		left, right := strings.ToLower(entries[i].DisplayName), strings.ToLower(entries[j].DisplayName)
		if left != right {
			return left < right
		}
		return entries[i].AppID < entries[j].AppID
	})
	return entries, metaMap
}

func LooksLikeInstalledApp(string) bool { return true }

func isMacSystemBundlePath(path string) bool {
	path = strings.ToLower(filepath.Clean(path))
	for _, systemRoot := range []string{
		"/system/applications",
		"/system/library/coreservices",
		"/system/cryptexes/app/system/applications",
		"/system/volumes/preboot/cryptexes/app/system/applications",
	} {
		if path == systemRoot || strings.HasPrefix(path, systemRoot+"/") {
			return true
		}
	}
	return false
}

func withinMacBundle(resolvedBundle, file string) bool {
	resolvedFile, err := filepath.EvalSymlinks(file)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(resolvedBundle, resolvedFile)
	return err == nil && relative != "." && filepath.IsLocal(relative)
}

func inspectMacAppBundle(ctx context.Context, appPath, resolvedPath, cask, now string) (model.AppEntry, LocalAppMeta) {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	if !withinMacBundle(resolvedPath, plistPath) {
		return model.AppEntry{}, LocalAppMeta{}
	}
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
	if exeName == "" || exeName == "." || !filepath.IsLocal(exeName) || filepath.Base(exeName) != exeName {
		return model.AppEntry{}, LocalAppMeta{}
	}
	rawExe := filepath.Join(appPath, "Contents", "MacOS", exeName)
	if st, err := os.Stat(rawExe); err != nil || !st.Mode().IsRegular() || !withinMacBundle(resolvedPath, rawExe) {
		return model.AppEntry{}, LocalAppMeta{}
	}

	// 判断安装类型：Mac App Store / Homebrew Cask / 标准 .app 安装包
	kind := model.InstallKindInstaller
	discovery := "applications"
	receipt := filepath.Join(appPath, "Contents", "_MASReceipt", "receipt")
	if info, err := os.Lstat(receipt); bundleID != "" && err == nil && info.Mode().IsRegular() && info.Size() > 0 && withinMacBundle(resolvedPath, receipt) {
		kind = model.InstallKindMSIX // 在 UI 中对应 Store / App Store 分类
		discovery = "app_store"
	}

	src, exactSignals, clueSignals := sourceFromLocalMetadata(DetectElectronPedigree(rawExe), DetectAppUpdaterPedigree(rawExe), "", DetectGoBuildInfo(rawExe))

	if dlURL := readMacWhereFromURL(ctx, appPath); publicMetadataURL(dlURL) != nil {
		clueSignals = append(clueSignals, "file_download_origin:mac_wherefrom")
	}
	if publicMetadataURL(sparkleURL) != nil {
		clueSignals = append(clueSignals, "sparkle_feed")
	}
	if discovery == "app_store" {
		exactSignals = []string{"package_receipt:app_store"}
		src = model.SourceInfo{Kind: "app_store", MSIXFamily: bundleID, ResolvedBy: "mas_receipt"}
	} else if cask != "" {
		kind = model.InstallKindPkgManager
		discovery = "homebrew_cask"
		exactSignals = append(exactSignals, "manager_registration:homebrew_cask")
		src.WingetID = "brew:" + cask
		if src.Kind == "unknown" || src.Kind == MetadataWebsiteKind {
			src = model.SourceInfo{Kind: "homebrew_cask", WingetID: src.WingetID, Confidence: 0.98, ResolvedBy: "homebrew_cask"}
		}
	}

	publisher := firstString(plist, "CFBundlePublisher")
	app := model.AppEntry{DisplayName: displayName, Publisher: publisher, DiscoverySource: discovery, ClueSignals: clueSignals}
	if discovery != "app_store" && ApplyKnownOfficialSource(app, &src) {
		exactSignals = append(exactSignals, "builtin_catalog")
	}
	if bundleID != "" {
		clueSignals = append(clueSignals, "bundle_id:"+bundleID)
	}
	if publisher != "" {
		clueSignals = append(clueSignals, "publisher")
	}

	tier := model.Tier3Unknown
	status := model.SourceUnresolved
	if src.Kind != "unknown" && src.Kind != MetadataWebsiteKind {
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
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// Verify the current bundle, even if an older scan used the same path.
func MatchesMacBundle(meta LocalAppMeta) bool {
	p := readMacInfoPlist(filepath.Join(meta.RawInstallDir, "Contents", "Info.plist"))
	exe := firstString(p, "CFBundleExecutable")
	return meta.MSIXFamily != "" && firstString(p, "CFBundleIdentifier") == meta.MSIXFamily &&
		exe != "" && exe == filepath.Base(meta.RawExePath) &&
		firstString(p, "CFBundleShortVersionString", "CFBundleVersion") == meta.ExeVersion
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

var macCaskName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@-]*$`)

func scanHomebrewCasks(roots ...string) map[string]string {
	out := make(map[string]string)
	ambiguous := make(map[string]bool)
	for _, root := range roots {
		casks, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, c := range casks {
			if !c.IsDir() || !macCaskName.MatchString(c.Name()) {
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
					if !strings.EqualFold(filepath.Ext(it.Name()), ".app") || it.Type()&os.ModeSymlink == 0 {
						continue
					}
					// Homebrew links its staged artifact to the installed bundle.
					// An unpacked bundle in Caskroom may never have been installed.
					installedPath, err := filepath.EvalSymlinks(filepath.Join(root, caskName, v.Name(), it.Name()))
					if err != nil || ambiguous[installedPath] {
						continue
					}
					if prior := out[installedPath]; prior != "" && prior != caskName {
						delete(out, installedPath)
						ambiguous[installedPath] = true
						continue
					}
					out[installedPath] = caskName
				}
			}
		}
	}
	return out
}

func readMacWhereFromURL(ctx context.Context, path string) string {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(cctx, "/usr/bin/mdls", "-raw", "-name", "kMDItemWhereFroms", path).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		l := strings.Trim(strings.TrimSpace(line), `",()`)
		if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
			return l
		}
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
