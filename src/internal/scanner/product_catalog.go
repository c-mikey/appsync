package scanner

import (
	"regexp"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

// Catalog candidates are download options, never original-install evidence.
// Recheck the package against product, publisher and executable metadata on
// the receiving machine, even for historical snapshots. No path is shared.
type WindowsProduct struct {
	ID, Host, PathPrefix, Homepage string
}

// Sharing strips discovery evidence. Rebuild the product match only for a
// known source class, never by accepting a shortcut or a bare display name.
func registeredOrSharedInstaller(a model.AppEntry, provenance string) bool {
	return a.InstallKind == model.InstallKindInstaller && (a.DiscoverySource == "registry" ||
		(a.DiscoverySource == "" && a.Source.ResolvedBy == provenance))
}

// IsT3CodeWindowsBeta distinguishes the signed Electron desktop product
// from the CLI published in the same repository.
func IsT3CodeWindowsBeta(a model.AppEntry) bool {
	const name = "T3 Code (Beta)"
	return registeredOrSharedInstaller(a, "electron_meta") &&
		(a.DisplayName == name || a.DisplayName == name+" "+a.Version) && a.PEProductName == name &&
		strings.EqualFold(a.ExeName, name+".exe") && a.Publisher == "T3 Tools" && a.SignerSubject == "T3 Tools Inc" &&
		a.Source.Kind == "github_release" && strings.EqualFold(a.Source.GitHubRepo, "pingdotgg/t3code") &&
		a.Source.WingetID == "" && a.Source.MSIXFamily == "" && !a.CustomLocked && !a.LocationUnavailable && !SourceReviewRequired(a)
}

type productMatch struct {
	name, exe, publisher, product, signer string
	pkg                                   WindowsProduct
}

const tencentDesktopSigner = "Tencent Technology (Shenzhen) Company Limited"

var windowsProducts = []productMatch{
	{"workbuddy", "WorkBuddy.exe", tencentDesktopSigner, "WorkBuddy", tencentDesktopSigner, WindowsProduct{"Tencent.WorkBuddy", "download.codebuddy.cn", "/workbuddy/saas/win32-x64-user/", "https://www.workbuddy.cn/"}},
	{"ima", "ima.copilot.exe", "The ima.copilot Authors", "ima.copilot", tencentDesktopSigner, WindowsProduct{"Tencent.ima-copilot", "app-dl.ima.qq.com", "/win_channel/", "https://ima.qq.com/download"}},
	{"剪映专业版", "JianyingPro.exe", "Shenzhen Lianmeng Technology", "剪映专业版", "深圳市脸萌科技有限公司", WindowsProduct{"ByteDance.JianyingPro", "lf3-package.vlabstatic.com", "/obj/faceu-packages/", "https://www.capcut.cn/"}},
	{"python", "python.exe", "Python Software Foundation", "Python", "Python Software Foundation", WindowsProduct{"Python.Python.3.15", "www.python.org", "/ftp/python/", "https://www.python.org/downloads/windows/"}},
	{"antigravity", "Antigravity.exe", "Google", "Antigravity", "Google LLC", WindowsProduct{"Google.Antigravity", "storage.googleapis.com", "/antigravity-public/antigravity-hub/", "https://antigravity.google/"}},
	{"tailscale", "tailscale-ipn.exe", "Tailscale Inc.", "Tailscale", "Tailscale Inc.", WindowsProduct{"Tailscale.Tailscale", "pkgs.tailscale.com", "/stable/", "https://tailscale.com/download/windows"}},
	{"腾讯桌面整理", "DesktopMgr.exe", "Tencent", "桌面整理", "Tencent Technology (Shenzhen) Company Limited", WindowsProduct{"Tencent.DeskGo", "webcdn.m.qq.com", "/spcmgr/download/DeskGo_", "https://guanjia.qq.com/product/zmzl/"}},
	{"夸克", "quark.exe", "广州市动悦信息技术有限公司", "Quark", "ALIBABA (CHINA) NETWORK TECHNOLOGY CO.,LTD.", WindowsProduct{"Alibaba.Quark", "umcdn.quark.cn", "/download/37212/quarkpc/pcquark@homepage_oficial/", "https://www.quark.cn/"}},
	{"qq", "QQ.exe", "腾讯科技(深圳)有限公司", "QQ", "Tencent Technology (Shenzhen) Company Limited", WindowsProduct{"Tencent.QQ.NT", "qqdl.gtimg.cn", "/qqfile/QQNT/", "https://im.qq.com/pcqq/index.shtml"}},
	{"figma", "Figma.exe", "Figma, Inc.", "Figma", "", WindowsProduct{"Figma.Figma", "desktop.figma.com", "/win/", "https://www.figma.com/downloads/"}},
	{"腾讯会议", "WeMeetApp.exe", "腾讯科技(深圳)有限公司", "腾讯会议", "", WindowsProduct{"Tencent.TencentMeeting", "updatecdn.meeting.qq.com", "/cos/", "https://meeting.tencent.com/download/"}},
	{"网易云音乐", "cloudmusic.exe", "网易公司", "NetEase Cloud Music", "", WindowsProduct{"NetEase.CloudMusic", "d8.music.126.net", "/dmusic2/", "https://music.163.com/#/download"}},
	{"抖音", "douyin.exe", "Beijing Microlive Vision Technology Co., Ltd.", "douyin", "", WindowsProduct{"ByteDance.Douyin", "lf-douyin-pc-web.douyinstatic.com", "/obj/douyin-pc-web/", "https://www.douyin.com/downloadpage/pc"}},
	{"tim", "QQScLauncher.exe", "Tencent", "TIM", "", WindowsProduct{"Tencent.TIM", "qqdl.gtimg.cn", "/qqfile/qq/TIM/", "https://tim.qq.com/download.html"}},
	{"tim", "TIM.exe", "Tencent", "TIM", "", WindowsProduct{"Tencent.TIM", "qqdl.gtimg.cn", "/qqfile/qq/TIM/", "https://tim.qq.com/download.html"}},
	{"logibolt", "LogiBolt.exe", "Logi", "", "Logitech Inc", WindowsProduct{"Logitech.LogiBolt", "download01.logi.com", "/web/ftp/pub/techsupport/logibolt/", "https://www.logitech.com/"}},
	{"logitechoptions", "LogiOptions.exe", "Logitech", "Logitech Options", "", WindowsProduct{"Logitech.Options", "download01.logi.com", "/web/ftp/pub/techsupport/options/", "https://www.logitech.com/"}},
	{"百度网盘", "BaiduNetdisk.exe", "Baidu.com, Inc.", "BaiduYunGuanjia Application", "", WindowsProduct{"Baidu.BaiduNetdisk", "issuepcdn.baidupcs.com", "/issue/netdisk/yunguanjia/", "https://pan.baidu.com/download"}},
	{"feishu", "Feishu.exe", "Beijing Feishu Technology Co., Ltd.", "Feishu", "", WindowsProduct{"ByteDance.Feishu", "sf3-cn.feishucdn.com", "/obj/ee-appcenter/", "https://www.feishu.cn/download"}},
	{"飞书", "Feishu.exe", "Beijing Feishu Technology Co., Ltd.", "Feishu Launcher", "", WindowsProduct{"ByteDance.Feishu", "sf3-cn.feishucdn.com", "/obj/ee-appcenter/", "https://www.feishu.cn/download"}},
	{"visualstudiocode", "Code.exe", "Microsoft Corporation", "Visual Studio Code", "", WindowsProduct{"Microsoft.VisualStudioCode", "vscode.download.prss.microsoft.com", "/dbazure/download/stable/", "https://code.visualstudio.com/download"}},
	{"onedrive", "OneDrive.exe", "Microsoft Corporation", "Microsoft OneDrive", "", WindowsProduct{"Microsoft.OneDrive", "oneclient.sfx.ms", "/Win/Installers/", "https://www.microsoft.com/microsoft-365/onedrive/download"}},
	{"winrar", "WinRAR.exe", "win.rar GmbH", "WinRAR", "", WindowsProduct{"RARLab.WinRAR", "www.rarlab.com", "/rar/", "https://www.win-rar.com/"}},
}

// WindowsCatalogByID returns the local download rule for a catalog package ID.
func WindowsCatalogByID(id string) (WindowsProduct, bool) {
	for _, spec := range windowsProducts {
		if strings.EqualFold(spec.pkg.ID, id) {
			return spec.pkg, true
		}
	}
	return WindowsProduct{}, false
}

var desktopRelease = regexp.MustCompile(`^[1-9][0-9]{0,3}(?:\.(?:0|[1-9][0-9]{0,8})){2,3}$`)

// DesktopCatalogRelease excludes preview suffixes and incomplete build numbers.
func DesktopCatalogRelease(id, version string) bool {
	switch id {
	case "Tencent.WorkBuddy":
		return desktopRelease.MatchString(version) && strings.Count(version, ".") == 2
	case "Tencent.ima-copilot", "ByteDance.JianyingPro":
		return desktopRelease.MatchString(version) && strings.Count(version, ".") == 3
	}
	return false
}

func WindowsCatalogProduct(a model.AppEntry) (WindowsProduct, bool) {
	if productCatalogProtected(a) || a.Source.GitHubRepo != "" {
		return WindowsProduct{}, false
	}
	name := officialProductKey(a.DisplayName)
	for _, spec := range windowsProducts {
		if name != spec.name {
			continue
		}
		switch spec.pkg.ID {
		case "Tencent.WorkBuddy", "Tencent.ima-copilot", "ByteDance.JianyingPro":
			if !registeredOrSharedInstaller(a, "product_catalog") || !DesktopCatalogRelease(spec.pkg.ID, a.Version) ||
				(a.DisplayName != spec.product && !(spec.pkg.ID == "Tencent.WorkBuddy" && a.DisplayName == "WorkBuddy "+a.Version) &&
					!(spec.pkg.ID == "Tencent.ima-copilot" && a.DisplayName == "ima")) {
				continue
			}
		}
		if spec.pkg.ID == "Python.Python.3.15" && (!registeredOrSharedInstaller(a, "product_catalog") ||
			!Python315Release(a.Version) || a.DisplayName != "Python "+a.Version+" (64-bit)") {
			continue
		}
		if (spec.pkg.ID == "Google.Antigravity" || spec.pkg.ID == "Tailscale.Tailscale") && a.InstallKind != model.InstallKindInstaller {
			continue
		}
		if spec.pkg.ID == "Tencent.QQ.NT" && !strings.HasPrefix(a.Version, "9.9.") {
			continue
		}
		// Older scans stopped at the first comma in the certificate CN.
		// This exception identifies a download candidate only. The installer
		// always requires the complete, validated certificate name.
		legacyQuark := spec.pkg.ID == "Alibaba.Quark" && strings.EqualFold(a.SignerSubject, "ALIBABA (CHINA) NETWORK TECHNOLOGY CO.")
		if !strings.EqualFold(spec.exe, a.ExeName) || !strings.EqualFold(spec.publisher, a.Publisher) ||
			(spec.product != "" && !strings.EqualFold(spec.product, a.PEProductName)) ||
			(spec.signer != "" && !legacyQuark && !strings.EqualFold(spec.signer, a.SignerSubject)) ||
			(a.Source.WingetID != "" && !strings.EqualFold(a.Source.WingetID, spec.pkg.ID)) {
			continue
		}
		return spec.pkg, true
	}
	return WindowsProduct{}, false
}

func productCatalogProtected(a model.AppEntry) bool {
	src := a.Source
	resolved := strings.ToLower(strings.TrimSpace(src.ResolvedBy))
	return SourceReviewRequired(a) || a.CustomLocked || a.LocationUnavailable || src.MSIXFamily != "" || a.InstallKind == model.InstallKindMSIX ||
		strings.HasPrefix(resolved, "manual") || strings.HasPrefix(resolved, "ai") ||
		resolved == "winget_registration" || slices.Contains(a.ExactSignals, "install_channel:winget") ||
		src.Kind == "cloud_share" || src.ShareCode != "" || resolved == "watcher_event" || src.DownloadPageURL != ""
}

var python315Stable = regexp.MustCompile(`^3\.15\.(?:0|[1-9][0-9]{0,2})$`)

// Python315Release excludes prereleases and side-by-side interpreter series.
func Python315Release(version string) bool { return python315Stable.MatchString(version) }

var psBuildVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+) SHA: [0-9a-fA-F]{40}(?:\+[0-9a-fA-F]{40})?$`)

// PowerShellVersion accepts the build metadata emitted by the official pwsh executable.
func PowerShellVersion(version string) string {
	if m := psBuildVersion.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return version
}

// ApplyProductCatalog enriches a scan after merging local evidence. Keep the
// original app ID so that overrides, manual records and receipts stay bound.
func ApplyProductCatalog(a *model.AppEntry) {
	src := &a.Source
	if productCatalogProtected(*a) {
		return
	}
	if strings.EqualFold(a.DisplayName, "PowerShell") && strings.EqualFold(a.ExeName, "pwsh.exe") &&
		a.Publisher == "Microsoft Corporation" && strings.EqualFold(a.PEProductName, "PowerShell") &&
		(src.GitHubRepo == "" || strings.EqualFold(src.GitHubRepo, "PowerShell/PowerShell")) && src.WingetID == "" {
		a.Version = PowerShellVersion(a.Version)
		src.Kind, src.GitHubRepo, src.ResolvedBy = "github_release", "PowerShell/PowerShell", "known_source"
		a.SourceStatus = model.SourceIdentified
		return
	}
	if pkg, ok := WindowsCatalogProduct(*a); ok {
		src.Kind, src.WingetID, src.ResolvedBy = "winget", pkg.ID, "product_catalog"
		src.HomepageURL = pkg.Homepage
		a.SourceStatus = model.SourceIdentified
	}
}
