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
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// LocalAppMeta 仅存于本机内存的卸载元数据（绝不同步至 GitHub 清单）
type LocalAppMeta struct {
	ShortcutIconSources  []string          `json:"-"`
	PEPublisher          string            `json:"-"`
	RegisteredLauncher   string            `json:"-"`
	InactiveEntry        string            `json:"-"`
	PythonIdleShortcut   bool              `json:"-"`
	DisplayIcon          string            `json:"-"`
	StartID              string            `json:"-"`
	PackageVersion       string            `json:"-"`
	BundleUpgradeCode    string            `json:"-"`
	SuiteName            string            `json:"-"`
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
	DisplayIcon          string
	StartID              string
	Name                 string
	Version              string
	Publisher            string
	URLInfo              string
	InstallLocation      string
	ExePath              string
	UninstallString      string
	QuietUninstallString string
	RegKeyPath           string
	BundleUpgradeCode    string
	WinGetPackageID      string
	WinGetSourceID       string
	InstallKind          model.InstallKind
	DiscoverySource      string
	FromDirectory        bool
	MSIXFamily           string
	MSIXSignature        string
	UserAssistRuns       int
	RegisteredLauncher   string
	InactiveEntry        string
	PythonIdleShortcut   bool
	InferredEntry        bool
}

func inWindowsDirectory(key string) bool {
	systemRoot := firstNonEmpty(os.Getenv("SystemRoot"), `C:\Windows`)
	return key == windowsPathKey(systemRoot) || pathInside(key, systemRoot)
}

func isSystemPath(p string) bool {
	key := windowsPathKey(p)
	return inWindowsDirectory(key) ||
		strings.Contains(key+`\`, `\windowsapps\`) ||
		strings.Contains(key+`\`, `\program files\common files\microsoft shared\`)
}

// IsWindowsInboxPath checks manual entries, which may bypass Start app discovery.
// WindowsApps also contains third-party software, so require the package identity.
func IsWindowsInboxPath(path string) bool {
	key := windowsPathKey(path)
	if inWindowsDirectory(key) {
		return true
	}
	_, rest, ok := strings.Cut(key, `\windowsapps\`)
	if !ok {
		return false
	}
	dir, _, _ := strings.Cut(rest, `\`)
	parts := strings.Split(dir, "_")
	return len(parts) == 5 && IsWindowsInboxFamily(parts[0]+"_"+parts[4])
}

// ScanLocalMachine 执行纯本地离线扫描。
func ScanLocalMachine(ctx context.Context, machineID, machineName string, portableDirs []string, managedPortableRoots ...string) model.ScanResult {
	res, _ := ScanLocalMachineWithMeta(ctx, machineID, machineName, portableDirs, managedPortableRoots...)
	return res
}

// ScanLocalMachineWithMeta 返回脱敏清单与本机内存专用的卸载元数据（用于 Geek 级清理）
func ScanLocalMachineWithMeta(ctx context.Context, machineID, machineName string, portableDirs []string, managedPortableRoots ...string) (model.ScanResult, map[string]LocalAppMeta) {
	start := time.Now()

	userAssistRuns, muiCache := scanUserAssistAndMuiCache()
	// Packaged apps need no desktop PE lookup. Enumerate them while reading
	// shortcuts and executable metadata, then merge in deterministic order.
	var wg sync.WaitGroup
	var packages []msixPackage
	var storeScanErr error
	wg.Go(func() { packages, storeScanErr = scanMSIXPackages(ctx, userAssistRuns) })
	candidates, shortcutExeSet, shortcutIcons := discoverDesktopCandidates(ctx, portableDirs, managedPortableRoots, muiCache)
	exeList := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if c.ExePath != "" {
			exeList = append(exeList, c.ExePath)
		}
	}
	native, fallback := nativePEBatch(ctx, exeList)
	peMap, verifiedSigners := verifyDesktopMetadata(ctx, candidates, native, fallback, readPowerShellPEMetadata, TrustedWindowsFile)
	wg.Wait()
	candidates = appendWindowsPackages(candidates, packages)

	now := model.NowRFC3339()
	dedupApps := make(map[string]model.AppEntry)
	localMetaMap := make(map[string]LocalAppMeta)

	for i, c := range candidates {
		exeLow := windowsPathKey(c.ExePath)
		pe := peMap[exeLow]
		if c.InferredEntry && !matchesRegisteredProduct(c, pe) {
			c.ExePath, exeLow, pe = "", "", peMeta{}
		}
		if c.RegisteredLauncher != "" && (CanonicalAppKey(pe.ProductName) != "qoder" ||
			!sameIdentityValue(comparableVersion(c.Version), comparableVersion(pe.ProductVersion))) {
			c.ExePath, exeLow, pe = "", "", peMeta{}
			c.RegisteredLauncher, c.InactiveEntry = "", ""
		}

		// 过滤 AppSync 自身（避免出现在被管理的第三方软件清单中）
		if isSelfApp(c.Name, c.ExePath, pe.ProductName) {
			continue
		}
		windowsTool := isWindowsComponent(firstNonEmpty(pe.CompanyName, c.Publisher), pe.ProductName, filepath.Base(c.ExePath))
		if windowsTool && (c.DiscoverySource != "registry" || normalizeKey(c.Publisher) == "microsoftcorporation") {
			continue
		}
		// A third-party registration can point to a Windows executable for its icon.
		if c.DiscoverySource == "registry" && c.ExePath != "" && (isComponentExecutable(c.ExePath, pe) || windowsTool) {
			c.ExePath, exeLow, pe = "", "", peMeta{}
		}
		if IsFilteredInventoryEntry(model.AppEntry{
			DisplayName: c.Name, Publisher: firstNonEmpty(c.Publisher, pe.CompanyName),
			PEProductName: pe.ProductName, ExeName: filepath.Base(c.ExePath), DiscoverySource: c.DiscoverySource,
			SignerSubject: pe.Signer,
		}) {
			continue
		}
		// 无论注册表项还是便携项，一律过滤软件自带卸载器、更新助手与驱动安装器（解决「(仅用做移除) / uninst.exe」漏网）
		if isUninstallerOrHelper(c.ExePath, c.Name) || isUninstallerOrHelper(c.ExePath, pe.ProductName) {
			continue
		}
		if c.DiscoverySource != "registry" && c.DiscoverySource != "msix" && isComponentExecutable(c.ExePath, pe) {
			continue
		}
		if noiseNameRe.MatchString(pe.ProductName) || noiseNameRe.MatchString(c.Name) {
			continue
		}

		// 使用痕迹判断
		hasShortcut := c.DiscoverySource == "msix" || shortcutExeSet[exeLow]
		uaRuns := c.UserAssistRuns
		if exeLow != "" {
			uaRuns = userAssistRuns[exeLow]
		}
		inMui := exeLow != "" && muiCache[exeLow]
		actuallyUsed := hasShortcut || uaRuns > 0 || inMui || c.FromDirectory

		// 身世信息提取
		var electron *ElectronPedigree
		var updaterMeta *AppUpdaterPedigree
		goMod := ""
		zoneURL := ""
		msixFamily := c.MSIXFamily
		if c.ExePath != "" {
			electron = DetectElectronPedigree(c.ExePath)
			updaterMeta = DetectAppUpdaterPedigree(c.ExePath)
			goMod = DetectGoBuildInfo(c.ExePath)
			zoneURL = ReadZoneIdentifierURL(c.ExePath)
		}

		version := NormalizeVersion(firstNonEmpty(c.Version, pe.ProductVersion))
		publisher := firstNonEmpty(c.Publisher, pe.CompanyName)
		displayName := c.displayName(pe)
		app := model.AppEntry{
			DisplayName: displayName, Publisher: publisher, PEProductName: pe.ProductName,
			DiscoverySource: c.DiscoverySource, SignerSubject: pe.Signer,
		}
		if c.DiscoverySource == "registry" {
			app.Publisher = c.Publisher
		}
		if c.ExePath != "" && i < len(verifiedSigners) && verifiedSigners[i] {
			app.ClueSignals = []string{"verified_product_signer"}
		}
		source, exactSignals, clueSignals := windowsSource(c, app, electron, updaterMeta, goMod, zoneURL)
		clueSignals = append(clueSignals, app.ClueSignals...)
		if len(app.ClueSignals) == 0 && pe.SigStatus == "SignedOffline" && pe.Signer != "" {
			clueSignals = append(clueSignals, "embedded_signer")
		}
		if pe.ProductName != "" || pe.CompanyName != "" {
			clueSignals = append(clueSignals, "pe_version_info")
		}
		if c.Publisher != "" {
			clueSignals = append(clueSignals, "registry_publisher")
		}

		tier := model.Tier3Unknown
		srcStatus := model.SourceUnresolved
		if source.Kind != "unknown" && source.Kind != MetadataWebsiteKind {
			tier = model.Tier1Exact
			srcStatus = model.SourceIdentified
		} else if len(clueSignals) > 0 {
			tier = model.Tier2Clues
			srcStatus = model.SourceNeedsAI
		}

		appID := buildAppID(displayName, publisher, source)
		// Keep existing app IDs and source overrides stable when enriching
		// an otherwise generic device shortcut with a signed product label.
		if label := signedDeviceManagerLabel(c, pe, candidates); label != "" {
			displayName = label
		}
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
			SignerSubject:   app.SignerSubject,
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
			DisplayIcon: c.DisplayIcon, StartID: c.StartID, PackageVersion: c.Version, PEPublisher: pe.CompanyName,
			RegisteredLauncher: c.RegisteredLauncher, InactiveEntry: c.InactiveEntry, PythonIdleShortcut: c.PythonIdleShortcut,
			AppID: appID, DisplayName: displayName, Publisher: strings.TrimSpace(publisher),
			InstallKind: c.InstallKind, RawInstallDir: installPath, RawExePath: c.ExePath, ExeVersion: NormalizeVersion(pe.ProductVersion),
			UninstallString: c.UninstallString, QuietUninstallString: c.QuietUninstallString,
			RegKeyPath: c.RegKeyPath, MSIXFamily: msixFamily,
			BundleUpgradeCode: c.BundleUpgradeCode,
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
				_, _ = hash.Write([]byte(strings.ToLower(strings.Join([]string{meta.RawExePath, meta.RawInstallDir, meta.RegKeyPath, entry.Version}, "|"))))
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
		if winnerMeta.DisplayIcon == "" && sameIdentityValue(windowsPathKey(winnerMeta.RawExePath), windowsPathKey(otherMeta.RawExePath)) {
			winnerMeta.DisplayIcon = otherMeta.DisplayIcon
		}
		if winnerMeta.RawExePath == "" {
			winnerMeta.RawExePath = otherMeta.RawExePath
			winnerMeta.ExeVersion = otherMeta.ExeVersion
		}
		if winnerMeta.RawInstallDir == "" {
			winnerMeta.RawInstallDir = otherMeta.RawInstallDir
		}
		if winnerMeta.RegKeyPath == otherMeta.RegKeyPath {
			winnerMeta.UninstallString = firstNonEmpty(winnerMeta.UninstallString, otherMeta.UninstallString)
			winnerMeta.QuietUninstallString = firstNonEmpty(winnerMeta.QuietUninstallString, otherMeta.QuietUninstallString)
		}
		dedupApps[dedupKey], localMetaMap[dedupKey] = mergeDuplicateEntry(winner, other), winnerMeta
	}

	allEntries := make([]model.AppEntry, 0, len(dedupApps))
	summary := model.ScanSummary{
		ScannedAt:  now,
		DurationMs: time.Since(start).Milliseconds(),
	}
	if storeScanErr != nil {
		summary.StoreScanError = storeScanErr.Error()
	}
	for id, e := range dedupApps {
		meta := localMetaMap[id]
		meta.ShortcutIconSources = shortcutIcons[windowsPathKey(meta.RawExePath)]
		localMetaMap[id] = meta
		allEntries = append(allEntries, e)
		summary.TotalFound++
		if e.ActuallyUsed {
			summary.ActuallyUsed++
			switch e.InstallKind {
			case model.InstallKindInstaller:
				summary.RegistryCount++
			case model.InstallKindPortable:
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

	applyMicrosoft365Pages(allEntries, localMetaMap)
	// 排序：已使用优先 -> Tier1 -> Tier2 -> 名称字母序
	sort.Slice(allEntries, func(i, j int) bool {
		if allEntries[i].ActuallyUsed != allEntries[j].ActuallyUsed {
			return allEntries[i].ActuallyUsed
		}
		if allEntries[i].PedigreeTier != allEntries[j].PedigreeTier {
			return allEntries[i].PedigreeTier < allEntries[j].PedigreeTier
		}
		left, right := strings.ToLower(allEntries[i].DisplayName), strings.ToLower(allEntries[j].DisplayName)
		if left == right {
			return allEntries[i].AppID < allEntries[j].AppID
		}
		return left < right
	})

	return model.ScanResult{
		Summary: summary,
		Manifest: model.MachineManifest{
			SchemaVersion:       model.CurrentSchemaVersion,
			MachineID:           machineID,
			MachineName:         machineName,
			OS:                  runtime.GOOS,
			Arch:                runtime.GOARCH,
			UpdatedAt:           now,
			StoreScanIncomplete: storeScanErr != nil,
			Apps:                allEntries,
		},
	}, localMetaMap
}

func matchesRegisteredProduct(c candidateApp, pe peMeta) bool {
	if !sameIdentityValue(CanonicalAppKey(c.Name), CanonicalAppKey(pe.ProductName)) {
		return false
	}
	// The application's PE and installer publisher may use different legal
	// names. A matching filename or explicit shortcut was resolved earlier.
	return pe.CompanyName != "" && (sameIdentityValue(normalizeKey(c.Publisher), normalizeKey(pe.CompanyName)) ||
		sameIdentityValue(comparableVersion(c.Version), comparableVersion(pe.ProductVersion)))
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

// LooksLikeInstalledApp 判断非注册表直接命中的可执行程序是否实际属于官方安装版（而非绿色免安装版）
func LooksLikeInstalledApp(exePath string) bool {
	if !filepath.IsAbs(exePath) {
		return false
	}
	low := windowsPathKey(exePath)
	installerPathMarkers := []string{
		`\program files\`,
		`\program files (x86)\`,
		`\appdata\local\programs\`,
	}
	for _, m := range installerPathMarkers {
		if strings.Contains(low, m) {
			return true
		}
	}
	// 安装程序常把入口放在 bin 或 app-<version>，卸载器留在安装根目录。
	dir := filepath.Dir(exePath)
	dirs := []string{dir}
	if isApplicationBin(filepath.Base(dir)) {
		dirs = append(dirs, filepath.Dir(dir))
	}
	for _, checkDir := range dirs {
		entries, err := os.ReadDir(checkDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := strings.ToLower(e.Name())
			if standardUninstaller.MatchString(n) || n == "maintenancetool.exe" {
				return true
			}
		}
	}
	return false
}

func buildAppID(displayName, publisher string, src model.SourceInfo) string {
	if src.MSIXFamily != "" {
		return "msix." + strings.ToLower(src.MSIXFamily)
	}
	if src.WingetID != "" {
		return strings.ToLower(src.WingetID)
	}
	if src.GitHubRepo != "" {
		return "gh." + strings.ToLower(strings.ReplaceAll(src.GitHubRepo, "/", "."))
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

func prefersCandidate(candidate, current model.AppEntry) bool {
	if candidate.DiscoverySource == "registry" || current.DiscoverySource == "registry" {
		if candidate.DiscoverySource != current.DiscoverySource {
			return candidate.DiscoverySource == "registry"
		}
	}
	if candidate.InstallKind != current.InstallKind {
		return candidate.InstallKind == model.InstallKindInstaller ||
			(candidate.InstallKind == model.InstallKindPortable && current.InstallKind == model.InstallKindUnknown)
	}
	if (candidate.DiscoverySource == "shortcut") != (current.DiscoverySource == "shortcut") {
		return candidate.DiscoverySource == "shortcut"
	}
	return candidate.PedigreeTier < current.PedigreeTier
}

func mergeDuplicateEntry(winner, other model.AppEntry) model.AppEntry {
	winner.ActuallyUsed = winner.ActuallyUsed || other.ActuallyUsed
	winner.Usage.HasShortcut = winner.Usage.HasShortcut || other.Usage.HasShortcut
	winner.Usage.InMuiCache = winner.Usage.InMuiCache || other.Usage.InMuiCache
	if other.Usage.UserAssistRuns > winner.Usage.UserAssistRuns {
		winner.Usage.UserAssistRuns = other.Usage.UserAssistRuns
	}
	winner.Version = firstNonEmpty(winner.Version, other.Version)
	winner.Publisher = firstNonEmpty(winner.Publisher, other.Publisher)
	winner.ExeName = firstNonEmpty(winner.ExeName, other.ExeName)
	winner.InstallPath = firstNonEmpty(winner.InstallPath, other.InstallPath)
	winner.PEProductName = firstNonEmpty(winner.PEProductName, other.PEProductName)
	winner.SignerSubject = firstNonEmpty(winner.SignerSubject, other.SignerSubject)
	return winner
}
