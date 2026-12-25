//go:build windows

package scanner

import (
	"context"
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

	regExeSet := make(map[string]bool, len(regApps))
	regDirSet := make([]string, 0, len(regApps))
	regNameKeys := make(map[string]bool, len(regApps))
	regCanonicalKeys := make(map[string]bool, len(regApps))
	for _, ra := range regApps {
		if ra.ExePath != "" {
			regExeSet[strings.ToLower(ra.ExePath)] = true
		}
		if uExe := cleanExeFromIconOrCmd(ra.UninstallString); uExe != "" {
			regExeSet[strings.ToLower(uExe)] = true
		}
		if ra.InstallLocation != "" {
			regDirSet = append(regDirSet, strings.ToLower(strings.TrimRight(ra.InstallLocation, `\/`)))
		}
		regNameKeys[normalizeKey(ra.Name)] = true
		if ck := CanonicalAppKey(ra.Name); ck != "" {
			regCanonicalKeys[ck] = true
		}
	}

	belongsToReg := func(exeLow, nameHint string) bool {
		if regExeSet[exeLow] {
			return true
		}
		for _, d := range regDirSet {
			if d != "" && strings.HasPrefix(exeLow, d+`\`) {
				return true
			}
		}
		if ck := CanonicalAppKey(nameHint); ck != "" && regCanonicalKeys[ck] {
			return true
		}
		return false
	}

	shortcutExeSet := make(map[string]bool, len(shortcuts))
	shortcutByCanon := make(map[string]string, len(shortcuts))
	for _, sc := range shortcuts {
		lowTgt := strings.ToLower(sc.TargetPath)
		shortcutExeSet[lowTgt] = true
		if ck := CanonicalAppKey(sc.ShortcutName); ck != "" && sc.TargetPath != "" {
			if _, exists := shortcutByCanon[ck]; !exists {
				shortcutByCanon[ck] = sc.TargetPath
			}
		}
	}

	portableByDir := make(map[string]candidateApp)
	addPortable := func(exePath, nameHint, discoveredVia string) {
		low := strings.ToLower(exePath)
		if isSystemPath(low) || isUninstallerOrHelper(exePath, nameHint) || belongsToReg(low, nameHint) {
			return
		}
		if strings.Contains(low, `\temp\`) || strings.Contains(low, `\downloads\`) {
			return
		}
		parent := strings.ToLower(filepath.Dir(exePath))
		if _, exists := portableByDir[parent]; !exists {
			name := strings.TrimSpace(nameHint)
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(exePath), filepath.Ext(exePath))
			}
			kind := model.InstallKindPortable
			if strings.Contains(low, `\microsoft\windowsapps\`) {
				kind = model.InstallKindMSIX
			} else if discoveredVia != "portable_dir" && looksLikeInstalledApp(exePath) {
				// 位于 Program Files / AppData\Local\Programs 或自带标准卸载器的软件属于官方安装版，绝不能错标为「绿色免安装」
				kind = model.InstallKindInstaller
			}
			portableByDir[parent] = candidateApp{
				Name:            name,
				InstallLocation: filepath.Dir(exePath),
				ExePath:         exePath,
				InstallKind:     kind,
				DiscoverySource: discoveredVia,
			}
		}
	}

	for _, sc := range shortcuts {
		if _, err := os.Stat(sc.TargetPath); err == nil {
			addPortable(sc.TargetPath, sc.ShortcutName, "shortcut")
		}
	}
	for exeLow := range muiCache {
		if _, err := os.Stat(exeLow); err == nil {
			addPortable(exeLow, strings.TrimSuffix(filepath.Base(exeLow), ".exe"), "muicache")
		}
	}
	for _, pdir := range portableDirs {
		entries, err := os.ReadDir(pdir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sub := filepath.Join(pdir, e.Name())
			if mainExe := findMainExeInDir(sub, e.Name()); mainExe != "" {
				addPortable(mainExe, e.Name(), "portable_dir")
			}
		}
	}

	candidates := make([]candidateApp, 0, len(regApps)+len(portableByDir))
	for _, ra := range regApps {
		exePath := ra.ExePath
		installLoc := ra.InstallLocation
		// 修复 WiX Burn 安装包（如 Tailscale / Python / Node.js）：注册表 DisplayIcon 指向 Package Cache 里的 setup.exe 且 InstallLocation 为空，
		// 用开始菜单/桌面同名快捷方式纠正回真实主程序 exe 与真实安装目录！
		if ck := CanonicalAppKey(ra.Name); ck != "" {
			if scExe, ok := shortcutByCanon[ck]; ok && scExe != "" {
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
	for _, pa := range portableByDir {
		candidates = append(candidates, pa)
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

		// 使用痕迹判断（含按规范化名命中开始菜单/桌面快捷方式，确保 Tailscale 等托盘/服务类软件被正确计入常用）
		hasShortcut := exeLow != "" && shortcutExeSet[exeLow]
		if !hasShortcut {
			if ck := CanonicalAppKey(c.Name); ck != "" && shortcutByCanon[ck] != "" {
				hasShortcut = true
			}
		}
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
		actuallyUsed := hasShortcut || uaRuns > 0 || inMui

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

		// 去重键：优先按 appID，若便携版/快捷方式项撞了已登记软件的规范化名（已剥离版本号与位数）则跳过/合并
		canonKey := CanonicalAppKey(displayName)
		if c.DiscoverySource != "registry" && (regNameKeys[normalizeKey(displayName)] || (canonKey != "" && regCanonicalKeys[canonKey])) {
			continue
		}
		dedupKey := appID
		if canonKey != "" {
			for existingKey, existingApp := range dedupApps {
				if CanonicalAppKey(existingApp.DisplayName) == canonKey {
					dedupKey = existingKey
					break
				}
			}
		}
		if prev, exists := dedupApps[dedupKey]; exists {
			dedupApps[dedupKey] = mergeDuplicateEntry(prev, entry)
			if prevMeta, ok := localMetaMap[dedupKey]; ok {
				if prevMeta.UninstallString == "" && c.UninstallString != "" {
					prevMeta.UninstallString = c.UninstallString
					prevMeta.QuietUninstallString = c.QuietUninstallString
					prevMeta.RegKeyPath = c.RegKeyPath
				}
				if prevMeta.RawInstallDir == "" && installPath != "" {
					prevMeta.RawInstallDir = installPath
				}
				localMetaMap[dedupKey] = prevMeta
			}
		} else {
			dedupApps[dedupKey] = entry
			localMetaMap[dedupKey] = LocalAppMeta{
				AppID:                appID,
				DisplayName:          displayName,
				Publisher:            strings.TrimSpace(publisher),
				InstallKind:          c.InstallKind,
				RawInstallDir:        installPath,
				RawExePath:           c.ExePath,
				UninstallString:      c.UninstallString,
				QuietUninstallString: c.QuietUninstallString,
				RegKeyPath:           c.RegKeyPath,
				MSIXFamily:           msixFamily,
			}
		}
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

// looksLikeInstalledApp 判断非注册表直接命中的可执行程序是否实际属于官方安装版（而非绿色免安装版）
func looksLikeInstalledApp(exePath string) bool {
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

func mergeDuplicateEntry(a, b model.AppEntry) model.AppEntry {
	// 优先保留 registry 登记项或更高置信分层
	winner, other := a, b
	if b.InstallKind == model.InstallKindInstaller && a.InstallKind != model.InstallKindInstaller {
		winner, other = b, a
	} else if b.PedigreeTier < a.PedigreeTier {
		winner, other = b, a
	}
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
