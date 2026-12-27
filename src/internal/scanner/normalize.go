package scanner

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/appsync-project/appsync/internal/model"
)

var (
	// 去除括号里的位数、语言、安装范围、卸载标记（如 (64 位) / (64-bit) / (x64) / (Simplified Chinese) / (User)）
	parenNoiseRe = regexp.MustCompile(`(?i)[\(（][^\)）]*(64\s*位|32\s*位|64-?bit|32-?bit|x64|x86|arm64|simplified\s*chinese|traditional\s*chinese|zh-cn|en-us|user|machine|msi|仅用做移除|卸载)[^\)）]*[\)）]`)
	// 去除末尾或中间的语义化版本号（如 v6.5.4.106、2.39.0、5.12.3、4.10、2.11.1.1232）
	dottedVerRe = regexp.MustCompile(`(?i)(^|[\s_-])v?\d+\.\d+(?:\.\d+)*(?:-[a-z0-9.]+)?(\s|$|[\)_（(\-])`)
	// 紧贴在中文或字母后的 v6.5.4.106 形态（如 CAD快速看图v6.5.4.106）
	attachedVerRe = regexp.MustCompile(`(?i)v\d+\.\d+(?:\.\d+)*`)
	// 去除常见语言横杠后缀（如 " - 简体中文"）
	langSuffixRe = regexp.MustCompile(`(?i)\s*[-–—]\s*(简体中文|繁体中文|中文版|english|simplified\s*chinese).*$`)
	// 去除常见孤立架构词（如末尾的 x64 / 64bit / 64位）
	archWordRe = regexp.MustCompile(`(?i)(^|[\s_-])(x64|x86_64|amd64|64-?bit|32-?bit|64\s*位|32\s*位)($|[\s_-])`)
	// 去除匹配键中的年份后缀（仅用于比对/去重键，不改变界面展示名，如 AutoCAD 2024 与 AutoCAD 合并）
	yearSuffixRe = regexp.MustCompile(`(^|\s)(20[12]\d)($|\s)`)
	// 常见前缀厂商名剥离（仅用于比对/去重键，解决 "Autodesk AutoCAD 2024" 与 "AutoCAD" 重复）
	vendorPrefixRe = regexp.MustCompile(`(?i)^(autodesk|adobe|microsoft|google|tencent|baidu|jetbrains)\s+`)
)

// CleanDisplayName 保留用户可读的品牌与主名，去除尾部噪音标记（但不破坏原展示名语义）
func CleanDisplayName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	return s
}

// CanonicalAppKey 将同一软件的不同版本/位数/语言写法归一化为稳定比对键：
// 例如："WinRAR 5.21 (64 位)" 和 "WinRAR 4.10 (64 位)" -> "winrar"
// "WorkBuddy 5.9.2" 和 "WorkBuddy 5.12.3" -> "workbuddy"
// "Antigravity 2.39.0" 和 "Antigravity" -> "antigravity"
// "Autodesk AutoCAD 2024 - 简体中文 (Simplified Chinese)" 和 "AutoCAD" -> "autocad"
func CanonicalAppKey(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	s = parenNoiseRe.ReplaceAllString(s, " ")
	s = langSuffixRe.ReplaceAllString(s, "")
	s = attachedVerRe.ReplaceAllString(s, " ")
	s = dottedVerRe.ReplaceAllString(s, " ")
	s = archWordRe.ReplaceAllString(s, " ")
	s = yearSuffixRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)

	// 若去掉常见厂商前缀后仍有明确产品名（长度>=3，如 "Autodesk AutoCAD" -> "AutoCAD"），则统一用产品名作比对键
	if stripped := strings.TrimSpace(vendorPrefixRe.ReplaceAllString(s, "")); len([]rune(stripped)) >= 3 {
		// 避免把 "Adobe Photoshop" 变成 "photoshop" 与 "Photoshop" 冲突以外的误伤：其实统一成 photoshop 反而能让 Photoshop 2025 与 Photoshop 对齐！
		// 但避免 "Microsoft 365" 变成 "365"（纯数字不可剥离）
		hasLetter := false
		for _, r := range stripped {
			if unicode.IsLetter(r) {
				hasLetter = true
				break
			}
		}
		if hasLetter {
			s = stripped
		}
	}

	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NormalizeVersion 规范化版本号（兼容 Windows PE 逗号分隔格式如 "1, 4, 25, 306" -> "1.4.25.306"）
func NormalizeVersion(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		clean := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				clean = append(clean, p)
			}
		}
		if len(clean) > 0 {
			s = strings.Join(clean, ".")
		}
	}
	return strings.TrimSpace(s)
}

// IsMachineUpdaterURL 判断某 URL 是否为机器自动更新接口（如 Electron app-update.yml 的 manifest/feed 地址），不应展示为官网主页
func IsMachineUpdaterURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "" {
		return false
	}
	if strings.Contains(low, "github.com/") && !strings.Contains(low, "/releases/download/") {
		return false
	}
	machineMarkers := []string{
		"auto-updater",
		"autoupdater",
		"/manifest",
		"/releases/win",
		"/releases/mac",
		"/releases/darwin",
		"/update/",
		"/updates/",
		".yml",
		".yaml",
		".json",
		".run.app/",
		"update.code.visualstudio.com",
	}
	for _, m := range machineMarkers {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

var (
	crossPlatformUninstallerNameRe = regexp.MustCompile(`(?i)^(卸载|移除|删除|修复|uninstall\s+|remove\s+|repair\s+)|(卸载程序|仅用做移除|仅用于移除|driver\s*package\s*installer|\bdpinst\b)`)
	printingDriverRE               = regexp.MustCompile(`(?i)\b(?:printer|printing|print|scanner)\s+drivers?\b|打印(?:机)?驱动|扫描仪驱动`)
	nvidiaDriverRE                 = regexp.MustCompile(`(?i)^NVIDIA\s+(?:图形驱动程序|HD\s*音频驱动程序|Graphics Driver|HD Audio Driver)\s+\d+(?:\.\d+)+$`)
	numericVersion                 = regexp.MustCompile(`(?i)^v?\d+(?:\.\d+)*$`)
	versionedAppDir                = regexp.MustCompile(`(?i)^app-v?\d+(?:\.\d+)+[a-z0-9.+-]*$`)
	wechatInstallerExe             = regexp.MustCompile(`(?i)^wechat(?:win[_-]\d+(?:\.\d+){2,3}|[_-]devtools[_-]\d+(?:\.\d+){2,4}[_-]win(?:32|64)[_-](?:x64|arm64|ia32))\.exe$`)
	rhinoSafeModeName              = regexp.MustCompile(`^(?:rhino|rhinoceros)[0-9]*(?:safemode|安全模式)$`)
	pythonIdleShortcutName         = regexp.MustCompile(`(?i)^idle \(python (\d+\.\d+) (?:32|64)-bit\)$`)
)

// IsFilteredNoiseEntry 跨平台判断某条目是否为卸载控件、驱动安装器或 AppSync 自身（用于在对比旧版远端快照时过滤脏条目）
func IsFilteredNoiseEntry(displayName, exeName string) bool {
	name := strings.TrimSpace(displayName)
	exe := strings.ToLower(strings.TrimSpace(exeName))
	if strings.EqualFold(name, "appsync") || exe == "appsync.exe" {
		return true
	}
	if exe == "uninst.exe" || exe == "uninstall.exe" || strings.HasPrefix(exe, "unins0") || strings.HasPrefix(exe, "dpinst") {
		return true
	}
	if wechatInstallerExe.MatchString(exe) || exe == "qqpyliveup.exe" {
		return true
	}
	if isDoubaoComponent(CanonicalAppKey(name)) || isDoubaoComponent(CanonicalAppKey(strings.TrimSuffix(exe, ".exe"))) {
		return true
	}
	if (exe == "" || exe == ".") && strings.HasSuffix(name, "卸载") {
		return true
	}
	switch CanonicalAppKey(name) {
	case "a安装包", "安装包", "软件安装包":
		return true
	case "gitcmd", "gitgui", "gitbash":
		return exe == "" || exe == "git-cmd.exe" || exe == "git-gui.exe" || exe == "git-bash.exe"
	}
	return crossPlatformUninstallerNameRe.MatchString(name) || printingDriverRE.MatchString(name)
}

// IsFilteredInventoryEntry identifies helper products even in old snapshots
// that no longer have local file metadata or a usable path.
func IsFilteredInventoryEntry(app model.AppEntry) bool {
	if isKnownSupportRegistration(app) {
		return true
	}
	publisher, product := normalizeKey(app.Publisher), normalizeKey(app.PEProductName)
	exe := strings.ToLower(strings.TrimSpace(app.ExeName))
	if exe == "repair.exe" {
		name := strings.ToLower(strings.TrimSpace(app.DisplayName))
		if (strings.HasPrefix(name, "repair ") || strings.HasPrefix(name, "修复")) &&
			publisher != "" && product == normalizeKey(app.DisplayName) {
			// A complete product name can identify a standalone repair tool.
			return false
		}
	}
	if IsFilteredNoiseEntry(app.DisplayName, app.ExeName) {
		return true
	}
	switch exe {
	case "setlang.exe":
		return publisher == "microsoftcorporation" && product == "microsoftoffice"
	case "activation.exe":
		return publisher == "foxitsoftwareinc" && product == "foxitphantompdfactivation"
	case "msiexec.exe":
		name := normalizeKey(app.DisplayName)
		return publisher == "microsoftcorporation" && product == "windowsinstallerunicode" &&
			strings.HasPrefix(name, "microsoftvisualstudio2010toolsforofficeruntime") &&
			(strings.Contains(name, "语言包") || strings.Contains(name, "languagepack"))
	case "iexplore.exe":
		name := normalizeKey(app.DisplayName)
		return publisher == "microsoftcorporation" && product == "internetexplorer" &&
			(name == "internetexplorer" || name == "windowsinternetexplorer")
	case "repair.exe":
		return publisher == "cherubicsoftware" && product == "sagethumbsrepairutility" &&
			CanonicalAppKey(app.DisplayName) == "sagethumbs"
	case "acqmod.exe":
		name := CanonicalAppKey(app.DisplayName)
		return isAutodeskActivityInsights(app) && (name == "autocadactivityinsights" || name == "保存到web和mobile" || name == "savetowebandmobile")
	case "baidunetdiskunite.exe":
		return product == "baidunetdiskunite" && (publisher == "baiducominc" || publisher == "北京度友科技有限公司")
	case "professional_cpl.exe":
		return publisher == "wacomcoltd" && product == "wacomtechnologycorpcontrolpanel"
	}
	return false
}

// NormalizeLegacyInventoryEntry corrects two known shortcut/reporting artifacts
// without replacing the product or version in the old inventory.
func NormalizeLegacyInventoryEntry(app model.AppEntry) model.AppEntry {
	if isAutodeskActivityInsights(app) && CanonicalAppKey(app.DisplayName) == "autocad" {
		app.ExeName, app.PEProductName, app.SignerSubject = "", "", ""
	}
	if !app.CustomLocked && !strings.HasPrefix(strings.ToLower(app.Source.ResolvedBy), "manual") &&
		rhinoSafeModeName.MatchString(normalizeKey(app.DisplayName)) &&
		strings.EqualFold(app.ExeName, "Rhino.exe") && normalizeKey(app.PEProductName) == "rhinoceros" &&
		normalizeKey(app.Publisher) == "robertmcneelassociates" {
		app.DisplayName = "Rhino"
	}
	return app
}

func isAutodeskActivityInsights(app model.AppEntry) bool {
	publisher := normalizeKey(app.Publisher)
	return strings.EqualFold(app.ExeName, "AcQMod.exe") && normalizeKey(app.PEProductName) == "autocadactivityinsights" &&
		(publisher == "autodesk" || publisher == "autodeskinc")
}

func isAutodeskLauncherAlias(registered, launcher model.AppEntry) bool {
	return registered.InstallKind == model.InstallKindInstaller && (registered.DiscoverySource == "registry" || registered.DiscoverySource == "") &&
		launcher.InstallKind != model.InstallKindInstaller && (launcher.DiscoverySource == "muicache" || launcher.DiscoverySource == "") &&
		strings.EqualFold(launcher.ExeName, "aclauncher.exe") &&
		CanonicalAppKey(registered.DisplayName) == "autocad" && CanonicalAppKey(launcher.DisplayName) == "autocad" &&
		normalizeKey(launcher.PEProductName) == "autocad" && normalizeKey(launcher.Publisher) == "autodesk" &&
		normalizeKey(registered.SignerSubject) == "autodesk" && normalizeKey(launcher.SignerSubject) == "autodesk" &&
		(isAutodeskActivityInsights(registered) || (strings.EqualFold(registered.ExeName, "acad.exe") && normalizeKey(registered.PEProductName) == "autocad")) &&
		sameIdentityValue(comparableVersion(registered.Version), comparableVersion(launcher.Version))
}

// IsRegistrationOnly reports an uninstall record with no application entry point.
func IsRegistrationOnly(app model.AppEntry) bool {
	exe := strings.TrimSpace(app.ExeName)
	return app.DiscoverySource == "registry" && (exe == "" || exe == ".")
}

func isKnownSupportRegistration(app model.AppEntry) bool {
	if !IsRegistrationOnly(app) {
		return false
	}
	switch normalizeKey(app.Publisher) {
	case "adobeinc", "adobesystemsincorporated":
		return normalizeKey(app.DisplayName) == "uxpwebviewsupport"
	case "nvidiacorporation":
		return nvidiaDriverRE.MatchString(strings.TrimSpace(app.DisplayName))
	}
	return false
}

func sameIdentityValue(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(a, b)
}

func conflictingIdentityValues(a, b string) bool {
	return a != "" && b != "" && !strings.EqualFold(a, b)
}

// SignerCommonName handles the quoted commas in Windows publisher names.
// Preserve ambiguous or incomplete subjects instead of adopting a partial name.
func SignerCommonName(subject string) string {
	if !strings.Contains(strings.ToUpper(subject), "CN=") {
		return subject
	}
	start, quoted := 0, false
	common := ""
	for i := 0; i <= len(subject); i++ {
		if i < len(subject) {
			switch subject[i] {
			case '\\':
				i++
				if i == len(subject) {
					return subject
				}
				continue
			case '"':
				quoted = !quoted
				continue
			case ',':
				if quoted {
					continue
				}
			default:
				continue
			}
		}
		key, value, found := strings.Cut(strings.TrimSpace(subject[start:i]), "=")
		if !found || quoted {
			return subject
		}
		start = i + 1
		if !strings.EqualFold(strings.TrimSpace(key), "CN") {
			continue
		}
		value = strings.TrimSpace(value)
		if common != "" || value == "" {
			return subject
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = strings.ReplaceAll(value[1:len(value)-1], `""`, `"`)
		}
		common = strings.ReplaceAll(value, `\,`, ",")
	}
	if common == "" {
		return subject
	}
	return common
}

// NormalizePublisherKey accounts for punctuation differences in publisher metadata.
func NormalizePublisherKey(publisher string) string {
	return normalizeKey(publisher)
}

// launcherPair recognizes an installed application's payload and its signed
// launcher. Callers must also corroborate that the files belong together.
func launcherPair(registered, other model.AppEntry) bool {
	if !sameIdentityValue(normalizeKey(registered.SignerSubject), normalizeKey(other.SignerSubject)) {
		return false
	}
	regExe := strings.TrimSuffix(strings.ToLower(registered.ExeName), ".exe")
	otherExe := strings.TrimSuffix(strings.ToLower(other.ExeName), ".exe")
	regProduct, otherProduct := CanonicalAppKey(registered.PEProductName), CanonicalAppKey(other.PEProductName)
	if regExe != "" && regExe == otherExe && otherProduct == normalizeKey(otherExe) && regProduct == otherProduct+"launcher" {
		return other.DiscoverySource == "muicache" || other.DiscoverySource == "portable_dir"
	}
	regName, otherName := CanonicalAppKey(registered.DisplayName), CanonicalAppKey(other.DisplayName)
	base, launcher := normalizeKey(regExe), normalizeKey(otherExe)
	return other.DiscoverySource == "shortcut" && sameIdentityValue(regName, otherName) && base != "" &&
		(launcher == base+"start" || launcher == base+"launcher")
}

func isDoubaoComponent(key string) bool {
	switch key {
	case "doubaoimesettings", "doubaoimeassist", "doubaolinkrouter":
		return true
	}
	return false
}

func comparableVersion(version string) string {
	version = strings.ToLower(NormalizeVersion(version))
	if numericVersion.MatchString(version) {
		version = strings.TrimPrefix(version, "v")
		for strings.HasSuffix(version, ".0") {
			version = strings.TrimSuffix(version, ".0")
		}
	}
	return version
}

func snapshotInstallDir(installPath string) string {
	return path.Clean(strings.ToLower(strings.ReplaceAll(installPath, `\`, `/`)))
}

func snapshotInstallRoot(dir string) string {
	if versionedAppDir.MatchString(path.Base(dir)) {
		return path.Dir(dir)
	}
	if parent := path.Dir(dir); path.Base(parent) == "versions" && numericVersion.MatchString(path.Base(dir)) {
		return path.Dir(parent)
	}
	return dir
}

// SnapshotDuplicateKeys finds records that could share installation evidence.
// Only IsDuplicateSnapshotEntry decides whether the records actually match.
func SnapshotDuplicateKeys(app model.AppEntry) []string {
	var keys []string
	if family := strings.ToLower(app.Source.MSIXFamily); family != "" && family != "msix_alias" {
		keys = append(keys, "package:"+family)
	}
	if app.InstallKind == model.InstallKindMSIX {
		return keys
	}
	if app.InstallPath != "" {
		dir := snapshotInstallDir(app.InstallPath)
		keys = append(keys, "dir:"+dir)
		if root := snapshotInstallRoot(dir); root != dir {
			keys = append(keys, "dir:"+root)
		}
		if parent := "dir:" + path.Dir(dir); isApplicationBin(path.Base(dir)) && !slices.Contains(keys, parent) {
			keys = append(keys, parent)
		}
	}
	// The two evidenced legacy aliases can survive even when an old sender
	// stripped the directory. Keep their candidate groups separate per product.
	switch strings.ToLower(app.ExeName) {
	case "acad.exe", "acqmod.exe", "aclauncher.exe":
		keys = append(keys, "launcher:autocad")
	case "d5_launcher.exe", "iau.exe":
		keys = append(keys, "launcher:d5render")
	}
	return keys
}

// IsDuplicateSnapshotEntry recognizes aliases of an installation in a desensitized manifest.
func IsDuplicateSnapshotEntry(a, b model.AppEntry) bool {
	if a.InstallKind == model.InstallKindMSIX || b.InstallKind == model.InstallKindMSIX {
		return a.Source.MSIXFamily != "" && !strings.EqualFold(a.Source.MSIXFamily, "msix_alias") &&
			strings.EqualFold(a.Source.MSIXFamily, b.Source.MSIXFamily)
	}
	if conflictingIdentityValues(a.Source.GitHubRepo, b.Source.GitHubRepo) || conflictingIdentityValues(a.Source.WingetID, b.Source.WingetID) {
		return false
	}
	if isAutodeskLauncherAlias(a, b) || isAutodeskLauncherAlias(b, a) {
		return true
	}
	if d5RenderHelper(a, b) || d5RenderHelper(b, a) {
		return true
	}
	if a.InstallPath == "" || b.InstallPath == "" {
		return false
	}
	if a.DiscoverySource == "registry" && b.DiscoverySource == "registry" && !strings.EqualFold(a.ExeName, b.ExeName) {
		return false
	}
	if b.DiscoverySource == "registry" && a.DiscoverySource != "registry" {
		a, b = b, a
	}
	dirA, dirB := snapshotInstallDir(a.InstallPath), snapshotInstallDir(b.InstallPath)
	rootA, rootB := snapshotInstallRoot(dirA), snapshotInstallRoot(dirB)
	linkedLocation := dirA == dirB || (rootA == rootB && (dirA == rootA || dirB == rootB))
	if a.DiscoverySource == "registry" && b.DiscoverySource != "registry" && launcherPair(a, b) {
		return linkedLocation || (path.Dir(dirB) == dirA && isApplicationBin(path.Base(dirB)))
	}
	if !sameIdentityValue(comparableVersion(a.Version), comparableVersion(b.Version)) {
		return false
	}
	if dirA == dirB && (qqpcAccessoryPair(a, b) || pythonIdlePair(a, b)) {
		return true
	}
	nameA, nameB := CanonicalAppKey(a.DisplayName), CanonicalAppKey(b.DisplayName)
	productA, productB := CanonicalAppKey(a.PEProductName), CanonicalAppKey(b.PEProductName)
	sameProduct := productA != "" && productA == productB
	publisherA, publisherB := normalizeKey(a.Publisher), normalizeKey(b.Publisher)
	if conflictingIdentityValues(publisherA, publisherB) {
		// Legacy snapshots only recorded one publisher. WinRAR's registration
		// and bundled command-line tool report two specific publisher names.
		return dirA == dirB && sameProduct && productA == "winrar" &&
			a.DiscoverySource == "registry" && (b.DiscoverySource == "portable_dir" || b.DiscoverySource == "muicache") &&
			strings.EqualFold(a.ExeName, "WinRAR.exe") && strings.EqualFold(b.ExeName, "Rar.exe") &&
			publisherA == "winrargmbh" && publisherB == "alexanderroshal"
	}
	if a.ExeName != "" && strings.EqualFold(a.ExeName, b.ExeName) && linkedLocation && (sameProduct || (nameA != "" && nameA == nameB)) {
		return true
	}
	if !sameProduct || dirA != dirB || a.Publisher == "" || b.Publisher == "" {
		return false
	}
	background := func(app model.AppEntry, name, product string) bool {
		return app.DiscoverySource == "muicache" || app.DiscoverySource == "portable_dir" ||
			(app.DiscoverySource == "shortcut" && name == product)
	}
	return (a.DiscoverySource == "registry" && background(b, nameB, productB)) ||
		(b.DiscoverySource == "registry" && background(a, nameA, productA))
}

func pythonIdlePair(main, shortcut model.AppEntry) bool {
	const psf = "pythonsoftwarefoundation"
	if main.DiscoverySource != "registry" || shortcut.DiscoverySource != "shortcut" ||
		!strings.EqualFold(main.ExeName, "python.exe") || !strings.EqualFold(shortcut.ExeName, "pythonw.exe") ||
		CanonicalAppKey(main.DisplayName) != "python" || normalizeKey(main.PEProductName) != "python" || normalizeKey(shortcut.PEProductName) != "python" ||
		normalizeKey(main.Publisher) != psf || normalizeKey(shortcut.Publisher) != psf ||
		normalizeKey(main.SignerSubject) != psf || normalizeKey(shortcut.SignerSubject) != psf {
		return false
	}
	parts := pythonIdleShortcutName.FindStringSubmatch(strings.TrimSpace(shortcut.DisplayName))
	if parts == nil {
		return false
	}
	version := strings.TrimPrefix(strings.ToLower(NormalizeVersion(main.Version)), "v")
	return version == parts[1] || strings.HasPrefix(version, parts[1]+".")
}

// The QQ PC Manager bundle includes a separate Software Market launcher.
// Callers must also confirm matching versions and physical install locations.
func qqpcAccessoryPair(main, accessory model.AppEntry) bool {
	const tencent = "tencenttechnologyshenzhencompanylimited"
	return main.DiscoverySource == "registry" && accessory.DiscoverySource == "shortcut" &&
		strings.EqualFold(main.ExeName, "QQPCTray.exe") && strings.EqualFold(accessory.ExeName, "QQPCSoftMgr.exe") &&
		normalizeKey(main.DisplayName) == "腾讯电脑管家" && normalizeKey(accessory.DisplayName) == "软件市场" &&
		normalizeKey(main.PEProductName) == "腾讯电脑管家" && normalizeKey(accessory.PEProductName) == "软件市场启动器" &&
		normalizeKey(main.Publisher) == "腾讯科技深圳有限公司" && normalizeKey(accessory.Publisher) == "tencent" &&
		normalizeKey(main.SignerSubject) == tencent && normalizeKey(accessory.SignerSubject) == tencent
}

// Old inventories could list the D5 background updater as a second
// portable installation. Require the registered parent in the same list.
func d5RenderHelper(parent, helper model.AppEntry) bool {
	return parent.DiscoverySource == "registry" && helper.DiscoverySource == "muicache" &&
		parent.InstallKind == model.InstallKindInstaller && !helper.PortableShareAvailable && helper.BackupAsset == nil &&
		strings.EqualFold(parent.ExeName, "d5_launcher.exe") && strings.EqualFold(helper.ExeName, "iau.exe") &&
		normalizeKey(parent.Publisher) == "d5inc" && normalizeKey(helper.Publisher) == "d5inc" &&
		normalizeKey(parent.PEProductName) == "d5render" && normalizeKey(helper.PEProductName) == "d5render" &&
		normalizeKey(parent.SignerSubject) == "dimension5pteltd" && normalizeKey(helper.SignerSubject) == "dimension5pteltd"
}

func isApplicationBin(name string) bool {
	switch strings.ToLower(name) {
	case "bin", "cmd", "app", "application", "program", "x64", "x86", "arm64":
		return true
	}
	return versionedAppDir.MatchString(name)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func normalizeKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
