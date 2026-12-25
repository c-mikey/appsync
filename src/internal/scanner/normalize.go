package scanner

import (
	"path"
	"regexp"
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
	numericVersion                 = regexp.MustCompile(`(?i)^v?\d+(?:\.\d+)*$`)
	versionedAppDir                = regexp.MustCompile(`(?i)^app-v?\d+(?:\.\d+)+[a-z0-9.+-]*$`)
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
	if isDoubaoComponent(CanonicalAppKey(name)) || isDoubaoComponent(CanonicalAppKey(strings.TrimSuffix(exe, ".exe"))) {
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

// IsDuplicateSnapshotEntry recognizes aliases of an installation in a desensitized manifest.
func IsDuplicateSnapshotEntry(a, b model.AppEntry) bool {
	if a.InstallKind == model.InstallKindMSIX || b.InstallKind == model.InstallKindMSIX {
		return a.Source.MSIXFamily != "" && !strings.EqualFold(a.Source.MSIXFamily, "msix_alias") &&
			strings.EqualFold(a.Source.MSIXFamily, b.Source.MSIXFamily)
	}
	if a.InstallPath == "" || b.InstallPath == "" || a.Version == "" || b.Version == "" ||
		comparableVersion(a.Version) != comparableVersion(b.Version) {
		return false
	}
	if a.Publisher != "" && b.Publisher != "" && !strings.EqualFold(a.Publisher, b.Publisher) {
		return false
	}
	nameA, nameB := CanonicalAppKey(a.DisplayName), CanonicalAppKey(b.DisplayName)
	productA, productB := CanonicalAppKey(a.PEProductName), CanonicalAppKey(b.PEProductName)
	sameProduct := productA != "" && productA == productB
	dirA := path.Clean(strings.ToLower(strings.ReplaceAll(a.InstallPath, `\`, `/`)))
	dirB := path.Clean(strings.ToLower(strings.ReplaceAll(b.InstallPath, `\`, `/`)))
	root := func(dir string) string {
		if versionedAppDir.MatchString(path.Base(dir)) {
			return path.Dir(dir)
		}
		if parent := path.Dir(dir); path.Base(parent) == "versions" && numericVersion.MatchString(path.Base(dir)) {
			return path.Dir(parent)
		}
		return dir
	}
	rootA, rootB := root(dirA), root(dirB)
	linkedLocation := dirA == dirB || (rootA == rootB && (dirA == rootA || dirB == rootB))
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
