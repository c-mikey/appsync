//go:build windows

package scanner

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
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
	MSIXFamily           string            `json:"msixFamily"`
}

type candidateApp struct {
	Name                 string
	Version              string
	Publisher            string
	URLInfo              string
	InstallLocation      string
	ExePath              string
	UninstallString      string
	QuietUninstallString string
	RegKeyPath           string
	InstallKind          model.InstallKind
	DiscoverySource      string
}

var systemDirPrefixes = []string{
	`c:\windows\`,
	`c:\program files\windowsapps\`,
	`c:\program files\common files\microsoft shared\`,
}

func isSystemPath(p string) bool {
	low := strings.ToLower(p)
	for _, pref := range systemDirPrefixes {
		if strings.HasPrefix(low, pref) {
			return true
		}
	}
	return false
}

// ScanLocalMachine 执行纯本地离线扫描（不阻塞于 winget 联网，实测 < 1.5s）
func ScanLocalMachine(ctx context.Context, machineID, machineName string, portableDirs []string) model.ScanResult {
	res, _ := ScanLocalMachineWithMeta(ctx, machineID, machineName, portableDirs)
	return res
}

// ScanLocalMachineWithMeta 返回脱敏清单与本机内存专用的卸载元数据（用于 Geek 级清理）
func ScanLocalMachineWithMeta(ctx context.Context, machineID, machineName string, portableDirs []string) (model.ScanResult, map[string]LocalAppMeta) {
	start := time.Now()

	regApps := scanUninstallRegistry()
	userAssistRuns, muiCache := scanUserAssistAndMuiCache()
	shortcuts := scanShortcuts(ctx)

	shortcutExeSet := make(map[string]bool, len(shortcuts))
	shortcutByName := make(map[string]string, len(shortcuts))
	for _, sc := range shortcuts {
		lowTgt := strings.ToLower(sc.TargetPath)
		shortcutExeSet[lowTgt] = true
		if key := normalizeKey(sc.ShortcutName); key != "" && sc.TargetPath != "" {
			if previous, exists := shortcutByName[key]; !exists || strings.EqualFold(previous, sc.TargetPath) {
				shortcutByName[key] = sc.TargetPath
			} else {
				shortcutByName[key] = ""
			}
		}
	}

	portableByExe := make(map[string]candidateApp)
	addPortable := func(exePath, nameHint, discoveredVia, installDir string) {
		low := strings.ToLower(exePath)
		if isSystemPath(low) || isUninstallerOrHelper(exePath, nameHint) {
			return
		}
		if strings.Contains(low, `\temp\`) || strings.Contains(low, `\downloads\`) {
			return
		}
		if installDir == "" {
			installDir = filepath.Dir(exePath)
		}
		prev, exists := portableByExe[low]
		if !exists || discoveredVia == "portable_dir" {
			name := strings.TrimSpace(nameHint)
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(exePath), filepath.Ext(exePath))
			}
			kind := model.InstallKindPortable
			if strings.Contains(low, `\microsoft\windowsapps\`) {
				kind = model.InstallKindMSIX
			} else if LooksLikeInstalledApp(exePath) {
				// 位于 Program Files / AppData\Local\Programs 或自带标准卸载器的软件属于官方安装版，绝不能错标为「绿色免安装」
				kind = model.InstallKindInstaller
			}
			if prev.DiscoverySource == "shortcut" {
				name = prev.Name
			}
			portableByExe[low] = candidateApp{
				Name:            name,
				InstallLocation: installDir,
				ExePath:         exePath,
				InstallKind:     kind,
				DiscoverySource: discoveredVia,
			}
		}
	}

	for _, sc := range shortcuts {
		if _, err := os.Stat(sc.TargetPath); err == nil {
			addPortable(sc.TargetPath, sc.ShortcutName, "shortcut", "")
		}
	}
	for exeLow := range muiCache {
		if _, err := os.Stat(exeLow); err == nil {
			addPortable(exeLow, strings.TrimSuffix(filepath.Base(exeLow), ".exe"), "muicache", "")
		}
	}
	for _, pdir := range portableDirs {
		entries, err := os.ReadDir(pdir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				if strings.EqualFold(filepath.Ext(e.Name()), ".exe") {
					addPortable(filepath.Join(pdir, e.Name()), "", "portable_dir", pdir)
				}
				continue
			}
			sub := filepath.Join(pdir, e.Name())
			if mainExe := findMainExeInDir(sub, e.Name()); mainExe != "" {
				addPortable(mainExe, e.Name(), "portable_dir", sub)
			}
		}
	}

	candidates := make([]candidateApp, 0, len(regApps)+len(portableByExe))
	for _, ra := range regApps {
		exePath := ra.ExePath
		installLoc := ra.InstallLocation
		// 修复 WiX Burn 安装包（如 Tailscale / Python / Node.js）：注册表 DisplayIcon 指向 Package Cache 里的 setup.exe 且 InstallLocation 为空，
		// 用开始菜单/桌面同名快捷方式纠正回真实主程序 exe 与真实安装目录！
		if key := normalizeKey(ra.Name); key != "" {
			if scExe, ok := shortcutByName[key]; ok && scExe != "" {
				exeLowTmp := strings.ToLower(exePath)
				if exePath == "" || strings.Contains(exeLowTmp, `\package cache\`) || strings.Contains(exeLowTmp, `\installer\`) {
					exePath = scExe
					if installLoc == "" {
						installLoc = filepath.Dir(scExe)
					}
				}
			}
		}
		candidates = append(candidates, candidateApp{
			Name:                 ra.Name,
			Version:              ra.Version,
			Publisher:            ra.Publisher,
			URLInfo:              ra.URLInfo,
			InstallLocation:      installLoc,
			ExePath:              exePath,
			UninstallString:      ra.UninstallString,
			QuietUninstallString: ra.QuietUninstallString,
			RegKeyPath:           ra.RegKeyPath,
			InstallKind:          model.InstallKindInstaller,
			DiscoverySource:      "registry",
		})
	}
	paths := make([]string, 0, len(portableByExe))
	for path := range portableByExe {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		candidates = append(candidates, portableByExe[path])
	}

	exeList := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if c.ExePath != "" {
			exeList = append(exeList, c.ExePath)
		}
	}
	peMap := batchOfflinePEAndCertInfo(ctx, exeList)

	now := model.NowRFC3339()
	// 跨源去重（避免同一软件启动器与版本子目录重复收录，如 飞书 与 feishu）
	dedupApps := make(map[string]model.AppEntry)
	localMetaMap := make(map[string]LocalAppMeta)

	for _, c := range candidates {
		exeLow := strings.ToLower(c.ExePath)
		pe := peMap[exeLow]

		// 过滤 AppSync 自身（避免出现在被管理的第三方软件清单中）
		if isSelfApp(c.Name, c.ExePath, pe.ProductName) {
			continue
		}
		// 无论注册表项还是便携项，一律过滤软件自带卸载器、更新助手与驱动安装器（解决「(仅用做移除) / uninst.exe」漏网）
		if isUninstallerOrHelper(c.ExePath, c.Name) || isUninstallerOrHelper(c.ExePath, pe.ProductName) {
			continue
		}
		if c.InstallKind == model.InstallKindPortable && isOSBuiltin(c.Name, pe.ProductName) {
			continue
		}
		if noiseNameRe.MatchString(pe.ProductName) || noiseNameRe.MatchString(c.Name) {
			continue
		}

		// 使用痕迹判断
		hasShortcut := exeLow != "" && shortcutExeSet[exeLow]
		if !hasShortcut && c.InstallLocation != "" {
			iloc := strings.ToLower(strings.TrimRight(c.InstallLocation, `\/`)) + `\`
			for scExe := range shortcutExeSet {
				if strings.HasPrefix(scExe, iloc) {
					hasShortcut = true
					break
				}
			}
		}
		uaRuns := 0
		if exeLow != "" {
			uaRuns = userAssistRuns[exeLow]
			if uaRuns == 0 {
				suffix := `\` + strings.ToLower(filepath.Base(exeLow))
				for k, v := range userAssistRuns {
					if strings.HasSuffix(k, suffix) && v > uaRuns {
						uaRuns = v
					}
				}
			}
		}
		inMui := exeLow != "" && muiCache[exeLow]
		actuallyUsed := hasShortcut || uaRuns > 0 || inMui || c.DiscoverySource == "portable_dir"

		// 身世信息提取
		var electron *ElectronPedigree
		var updaterMeta *AppUpdaterPedigree
		goMod := ""
		zoneURL := ""
		msixFamily := ""
		if c.ExePath != "" {
			electron = DetectElectronPedigree(c.ExePath)
			updaterMeta = DetectAppUpdaterPedigree(c.ExePath)
			goMod = DetectGoBuildInfo(c.ExePath)
			zoneURL = ReadZoneIdentifierURL(c.ExePath)
			msixFamily = ExtractMSIXFamily(c.ExePath)
		}

		exactSignals := []string{}
		clueSignals := []string{}
		source := model.SourceInfo{Kind: "unknown"}

		if msixFamily != "" {
			exactSignals = append(exactSignals, "msix:"+msixFamily)
			source.Kind = "msix"
			source.MSIXFamily = msixFamily
			source.Confidence = 0.98
			source.ResolvedBy = "msix"
		}
		if gh := electron.GitHubRepo(); gh != "" {
			exactSignals = append(exactSignals, "electron_github:"+gh)
			source.Kind = "github_release"
			source.GitHubRepo = gh
			source.Confidence = 0.98
			source.ResolvedBy = "electron_meta"
		} else if electron != nil && (electron.Homepage != "" || electron.URL != "") {
			u := firstNonEmpty(electron.Homepage, electron.URL)
			if !IsMachineUpdaterURL(u) {
				exactSignals = append(exactSignals, "electron_url")
				if source.Kind == "unknown" {
					source.Kind = "official_web"
					source.HomepageURL = u
					source.Confidence = 0.90
					source.ResolvedBy = "electron_meta"
				}
			}
		}
		if updaterMeta != nil {
			if updaterMeta.GitHubRepo != "" {
				exactSignals = append(exactSignals, "app_updater_github:"+updaterMeta.GitHubRepo)
				if source.Kind == "unknown" || source.GitHubRepo == "" {
					source.Kind = "github_release"
					source.GitHubRepo = updaterMeta.GitHubRepo
					source.Confidence = 0.98
					source.ResolvedBy = "app_updater_meta"
				}
			} else if updaterMeta.HomepageURL != "" {
				exactSignals = append(exactSignals, "app_updater_url")
				if source.Kind == "unknown" {
					source.Kind = "official_web"
					source.HomepageURL = updaterMeta.HomepageURL
					source.Confidence = 0.92
					source.ResolvedBy = "app_updater_meta"
				}
			}
		}
		if goMod != "" && strings.Contains(goMod, "/") {
			exactSignals = append(exactSignals, "go_buildinfo:"+goMod)
			if gh := extractGitHubRepoFromURL("https://" + goMod); gh != "" {
				source.Kind = "github_release"
				source.GitHubRepo = gh
				source.Confidence = 0.96
				source.ResolvedBy = "go_buildinfo"
			} else if source.Kind == "unknown" {
				source.Kind = "official_web"
				source.HomepageURL = "https://" + goMod
				source.Confidence = 0.92
				source.ResolvedBy = "go_buildinfo"
			}
		}
		if strings.HasPrefix(c.URLInfo, "http://") || strings.HasPrefix(c.URLInfo, "https://") {
			if !IsMachineUpdaterURL(c.URLInfo) {
				exactSignals = append(exactSignals, "registry_url")
				if source.HomepageURL == "" {
					source.HomepageURL = c.URLInfo
				}
				if gh := extractGitHubRepoFromURL(c.URLInfo); gh != "" && source.GitHubRepo == "" {
					source.Kind = "github_release"
					source.GitHubRepo = gh
					source.Confidence = 0.95
					source.ResolvedBy = "registry_url"
				} else if source.Kind == "unknown" {
					source.Kind = "official_web"
					source.Confidence = 0.85
					source.ResolvedBy = "registry_url"
				}
			}
		}
		if zoneURL != "" {
			exactSignals = append(exactSignals, "zone_identifier")
			if source.DownloadPageURL == "" {
				source.DownloadPageURL = zoneURL
			}
			if source.Kind == "unknown" {
				source.Kind = "official_web"
				source.Confidence = 0.80
				source.ResolvedBy = "zone_id"
			}
		}

		if pe.SigStatus == "SignedOffline" && pe.Signer != "" {
			clueSignals = append(clueSignals, "valid_signature")
		}
		if pe.ProductName != "" || pe.CompanyName != "" {
			clueSignals = append(clueSignals, "pe_version_info")
		}
		if c.Publisher != "" {
			clueSignals = append(clueSignals, "registry_publisher")
		}

		version := NormalizeVersion(firstNonEmpty(c.Version, pe.ProductVersion))
		publisher := firstNonEmpty(c.Publisher, pe.CompanyName)
		displayName := c.Name
		if c.DiscoverySource == "muicache" && pe.ProductName != "" && !strings.Contains(strings.ToLower(pe.ProductName), "operating system") {
			displayName = pe.ProductName
		}

		// 若仍未识别出官方下载源，尝试命中内置常见官方软件权威目录（Node.js / WinRAR / Tailscale / VS Code / Sip 等）
		if ApplyKnownOfficialSource(displayName, &source) {
			exactSignals = append(exactSignals, "builtin_catalog")
		}

		tier := model.Tier3Unknown
		srcStatus := model.SourceUnresolved
		if len(exactSignals) > 0 {
			tier = model.Tier1Exact
			srcStatus = model.SourceIdentified
		} else if len(clueSignals) > 0 {
			tier = model.Tier2Clues
			srcStatus = model.SourceNeedsAI
		}

		appID := buildAppID(displayName, publisher, source)
		installPath := c.InstallLocation
		if installPath == "" && c.ExePath != "" {
			installPath = filepath.Dir(c.ExePath)
		}

		entry := model.AppEntry{
			AppID:           appID,
			DisplayName:     displayName,
			Version:         strings.TrimSpace(version),
			Publisher:       strings.TrimSpace(publisher),
			PEProductName:   strings.TrimSpace(pe.ProductName),
			SignerSubject:   extractSignerCN(pe.Signer),
			InstallKind:     c.InstallKind,
			DiscoverySource: c.DiscoverySource,
			ActuallyUsed:    actuallyUsed,
			Usage: model.UsageSignals{
				HasShortcut:    hasShortcut,
				UserAssistRuns: uaRuns,
				InMuiCache:     inMui,
			},
			InstallPath:  SanitizePath(installPath),
			ExeName:      filepath.Base(c.ExePath),
			PedigreeTier: tier,
			SourceStatus: srcStatus,
			ExactSignals: exactSignals,
			ClueSignals:  clueSignals,
			Source:       source,
			UserState:    model.StateTracked,
			LastSeenAt:   now,
		}
		if entry.ExeName == "." {
			entry.ExeName = ""
		}

		meta := LocalAppMeta{
			AppID: appID, DisplayName: displayName, Publisher: strings.TrimSpace(publisher),
			InstallKind: c.InstallKind, RawInstallDir: installPath, RawExePath: c.ExePath, ExeVersion: NormalizeVersion(pe.ProductVersion),
			UninstallString: c.UninstallString, QuietUninstallString: c.QuietUninstallString,
			RegKeyPath: c.RegKeyPath, MSIXFamily: msixFamily,
		}
		dedupKey := ""
		for existingKey, existing := range dedupApps {
			if sameDiscoveredApp(existing, entry, localMetaMap[existingKey], meta) && (dedupKey == "" || existingKey < dedupKey) {
				dedupKey = existingKey
			}
		}
		if dedupKey == "" {
			if _, exists := dedupApps[appID]; exists {
				hash := fnv.New64a()
				_, _ = hash.Write([]byte(strings.ToLower(meta.RawExePath + "|" + meta.RawInstallDir + "|" + meta.RegKeyPath)))
				appID = fmt.Sprintf("%s.variant-%x", appID, hash.Sum64())
			}
			entry.AppID, meta.AppID = appID, appID
			dedupApps[appID], localMetaMap[appID] = entry, meta
			continue
		}
		prev, prevMeta := dedupApps[dedupKey], localMetaMap[dedupKey]
		winner, other := prev, entry
		winnerMeta, otherMeta := prevMeta, meta
		if prefersCandidate(entry, prev) {
			winner, other = entry, prev
			winnerMeta, otherMeta = meta, prevMeta
		}
		winner.AppID, winnerMeta.AppID = dedupKey, dedupKey
		if winnerMeta.RawExePath == "" {
			winnerMeta.RawExePath = otherMeta.RawExePath
			winnerMeta.ExeVersion = otherMeta.ExeVersion
		}
		if winnerMeta.RawInstallDir == "" {
			winnerMeta.RawInstallDir = otherMeta.RawInstallDir
		}
		dedupApps[dedupKey], localMetaMap[dedupKey] = mergeDuplicateEntry(winner, other), winnerMeta
	}

	allEntries := make([]model.AppEntry, 0, len(dedupApps))
	summary := model.ScanSummary{
		ScannedAt:  now,
		DurationMs: time.Since(start).Milliseconds(),
	}
	for _, e := range dedupApps {
		allEntries = append(allEntries, e)
		summary.TotalFound++
		if e.ActuallyUsed {
			summary.ActuallyUsed++
			if e.InstallKind == model.InstallKindInstaller {
				summary.RegistryCount++
			} else {
				summary.PortableCount++
			}
			switch e.PedigreeTier {
			case model.Tier1Exact:
				summary.Tier1ExactCount++
			case model.Tier2Clues:
				summary.Tier2CluesCount++
			default:
				summary.Tier3Count++
			}
		}
	}

	// 排序：已使用优先 -> Tier1 -> Tier2 -> 名称字母序
	sort.Slice(allEntries, func(i, j int) bool {
		if allEntries[i].ActuallyUsed != allEntries[j].ActuallyUsed {
			return allEntries[i].ActuallyUsed
		}
		if allEntries[i].PedigreeTier != allEntries[j].PedigreeTier {
			return allEntries[i].PedigreeTier < allEntries[j].PedigreeTier
		}
		return strings.ToLower(allEntries[i].DisplayName) < strings.ToLower(allEntries[j].DisplayName)
	})

	return model.ScanResult{
		Summary: summary,
		Manifest: model.MachineManifest{
			SchemaVersion: model.CurrentSchemaVersion,
			MachineID:     machineID,
			MachineName:   machineName,
			OS:            runtime.GOOS,
			Arch:          runtime.GOARCH,
			UpdatedAt:     now,
			Apps:          allEntries,
		},
	}, localMetaMap
}

func isSelfApp(name, exePath, peProduct string) bool {
	if selfExe, err := os.Executable(); err == nil && selfExe != "" && exePath != "" {
		if strings.EqualFold(filepath.Clean(selfExe), filepath.Clean(exePath)) {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(exePath)))
	if base == "appsync.exe" || strings.HasPrefix(base, "appsync-v") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(name), "appsync") || strings.EqualFold(strings.TrimSpace(peProduct), "appsync") {
		return true
	}
	return false
}

func isOSBuiltin(name, peProduct string) bool {
	prodLow := strings.ToLower(peProduct)
	if strings.Contains(prodLow, "windows") && strings.Contains(prodLow, "operating system") {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "internet explorer", "wordpad", "windows media player":
		return true
	}
	return false
}

// LooksLikeInstalledApp 判断非注册表直接命中的可执行程序是否实际属于官方安装版（而非绿色免安装版）
func LooksLikeInstalledApp(exePath string) bool {
	low := strings.ToLower(filepath.Clean(exePath))
	installerPathMarkers := []string{
		`\program files\`,
		`\program files (x86)\`,
		`\appdata\local\programs\`,
		`\programdata\`,
		`\adobe\`,
		`\autodesk\`,
		`\microsoft office\`,
		`\jetbrains\`,
	}
	for _, m := range installerPathMarkers {
		if strings.Contains(low, m) {
			return true
		}
	}
	// 检查同目录或上一级目录是否存在标准卸载器（unins000.exe / uninstall.exe / maintenancetool.exe 等）
	dir := filepath.Dir(exePath)
	for _, checkDir := range []string{dir, filepath.Dir(dir)} {
		entries, err := os.ReadDir(checkDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := strings.ToLower(e.Name())
			if strings.HasPrefix(n, "unins") && strings.HasSuffix(n, ".exe") {
				return true
			}
			if n == "uninstall.exe" || n == "uninst.exe" || n == "maintenancetool.exe" {
				return true
			}
		}
	}
	return false
}

func buildAppID(displayName, publisher string, src model.SourceInfo) string {
	if src.WingetID != "" {
		return strings.ToLower(src.WingetID)
	}
	if src.GitHubRepo != "" {
		return "gh." + strings.ToLower(strings.ReplaceAll(src.GitHubRepo, "/", "."))
	}
	if src.MSIXFamily != "" {
		return "msix." + strings.ToLower(src.MSIXFamily)
	}
	pub := normalizeKey(publisher)
	if runes := []rune(pub); len(runes) > 16 {
		pub = string(runes[:16])
	}
	name := CanonicalAppKey(displayName)
	if name == "" {
		name = normalizeKey(displayName)
	}
	if name == "" {
		name = "unknown"
	}
	if pub != "" && !strings.HasPrefix(name, pub) {
		return pub + "." + name
	}
	return "app." + name
}

func extractSignerCN(subject string) string {
	for _, part := range strings.Split(subject, ",") {
		p := strings.TrimSpace(part)
		if strings.HasPrefix(p, "CN=") {
			return strings.Trim(strings.TrimPrefix(p, "CN="), `"`)
		}
	}
	return subject
}

func prefersCandidate(candidate, current model.AppEntry) bool {
	if candidate.DiscoverySource == "registry" || current.DiscoverySource == "registry" {
		if candidate.DiscoverySource != current.DiscoverySource {
			return candidate.DiscoverySource == "registry"
		}
	}
	if candidate.InstallKind != current.InstallKind {
		return candidate.InstallKind == model.InstallKindInstaller
	}
	return candidate.PedigreeTier < current.PedigreeTier
}

func sameDiscoveredApp(a, b model.AppEntry, am, bm LocalAppMeta) bool {
	same := func(x, y string) bool { return x != "" && y != "" && strings.EqualFold(x, y) }
	conflicting := func(x, y string) bool { return x != "" && y != "" && !strings.EqualFold(x, y) }
	if same(am.RawExePath, bm.RawExePath) {
		return true
	}
	if conflicting(a.Source.GitHubRepo, b.Source.GitHubRepo) || conflicting(a.Source.WingetID, b.Source.WingetID) || conflicting(a.Source.MSIXFamily, b.Source.MSIXFamily) {
		return false
	}
	sameName := same(CanonicalAppKey(a.DisplayName), CanonicalAppKey(b.DisplayName))
	if !conflicting(a.Publisher, b.Publisher) && sameName {
		if same(am.RawInstallDir, bm.RawInstallDir) && (a.ExeName == "" || b.ExeName == "" || same(a.ExeName, b.ExeName)) {
			return true
		}
		if same(a.Version, b.Version) && (same(a.Source.GitHubRepo, b.Source.GitHubRepo) ||
			same(a.Source.WingetID, b.Source.WingetID) || same(a.Source.MSIXFamily, b.Source.MSIXFamily)) {
			return true
		}
	}
	return a.DiscoverySource == "registry" && b.DiscoverySource == "registry" &&
		sameName && same(a.Publisher, b.Publisher) && same(a.Version, b.Version) &&
		am.RawExePath == "" && bm.RawExePath == ""
}

func mergeDuplicateEntry(winner, other model.AppEntry) model.AppEntry {
	winner.ActuallyUsed = winner.ActuallyUsed || other.ActuallyUsed
	winner.Usage.HasShortcut = winner.Usage.HasShortcut || other.Usage.HasShortcut
	winner.Usage.InMuiCache = winner.Usage.InMuiCache || other.Usage.InMuiCache
	if other.Usage.UserAssistRuns > winner.Usage.UserAssistRuns {
		winner.Usage.UserAssistRuns = other.Usage.UserAssistRuns
	}
	if winner.Version == "" {
		winner.Version = other.Version
	}
	if winner.SignerSubject == "" {
		winner.SignerSubject = other.SignerSubject
	}
	return winner
}
