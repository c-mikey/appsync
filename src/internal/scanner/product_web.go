package scanner

import (
	"regexp"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

type productPageRule struct {
	names, products, publishers, signers []string
	exe, url                             string
	exePattern                           *regexp.Regexp
	allowMissingProduct, registryOnly    bool
	requireSigner, allowUnknownInstall   bool
}

var (
	adobeCompanies    = []string{"adobeinc", "adobesystems", "adobesystemsincorporated"}
	autodeskCompanies = []string{"autodesk", "autodeskinc"}
	d5Publishers      = []string{"d5inc", "dimension5pteltd"}
	d5Signers         = []string{"dimension5pteltd"}
	microsoftCompany  = []string{"microsoftcorporation"}
	nvidiaCompany     = []string{"nvidiacorporation"}
	tencentSigners    = []string{"tencenttechnologyshenzhencompanylimited"}
	trimbleCompanies  = []string{"trimbleinc", "trimblenavigationlimited"}
)

// Product pages are curated independently of package manifests and deployment
// receipts. Keys are normalized spellings of known application metadata.
var verifiedProductPages = []productPageRule{
	{names: []string{"rufus"}, products: []string{"rufus"}, publishers: []string{"akeoconsulting"}, signers: []string{"akeoconsulting"},
		exePattern: regexp.MustCompile(`^rufus(?:-\d+(?:\.\d+){1,2}(?:p|_x86|_arm64)?)?\.exe$`),
		url:        "https://rufus.ie/en/", requireSigner: true, allowUnknownInstall: true},
	{names: []string{"sumatrapdf"}, products: []string{"sumatrapdf"}, publishers: []string{"krzysztofkowalczyk"}, signers: []string{"krzysztofkowalczyk"},
		exePattern: regexp.MustCompile(`^sumatrapdf(?:-\d+(?:\.\d+){1,2}(?:-(?:32|64|arm64))?)?\.exe$`),
		url:        "https://www.sumatrapdfreader.org/download-free-pdf-viewer", requireSigner: true, allowUnknownInstall: true},
	{names: []string{"everything"}, products: []string{"everything"}, publishers: []string{"voidtools"}, signers: []string{"voidtools", "davidcarpenter"},
		exe: "everything.exe", url: "https://www.voidtools.com/downloads/", requireSigner: true, allowUnknownInstall: true},
	{names: []string{"notepadplusplus"}, products: []string{"notepadplusplus"}, publishers: []string{"donhodonhfreefr", "donho", "notepadteam"}, signers: []string{"notepadplusplus"},
		exe: "notepad++.exe", url: "https://github.com/notepad-plus-plus/notepad-plus-plus/releases", requireSigner: true, allowUnknownInstall: true},
	{names: []string{"tcpview"}, products: []string{"tcpview"}, publishers: []string{"sysinternalswwwsysinternalscom"}, signers: microsoftCompany,
		exePattern: regexp.MustCompile(`^tcpview(?:64)?\.exe$`),
		url:        "https://learn.microsoft.com/en-us/sysinternals/downloads/tcpview", requireSigner: true, allowUnknownInstall: true},
	{names: []string{"deepseekharness"}, products: []string{"deepseekharness"}, publishers: []string{"hangzhoudeepseekartificialintelligencecoltd"},
		signers: []string{"hangzhoudeepseekartificialintelligencecoltd"}, exe: "deepseek harness.exe", url: "https://www.deepseek.com/harness/", requireSigner: true},
	{names: []string{"photoshop"}, products: []string{"photoshop"}, publishers: adobeCompanies, signers: adobeCompanies,
		exe: "photoshop.exe", url: "https://www.adobe.com/products/photoshop.html"},
	{names: []string{"illustrator"}, products: []string{"illustrator"}, publishers: adobeCompanies, signers: adobeCompanies,
		exe: "illustrator.exe", url: "https://www.adobe.com/products/illustrator.html"},
	{names: []string{"lightroomclassic"}, products: []string{"lightroomclassic", "photoshoplightroomclassic"}, publishers: adobeCompanies, signers: adobeCompanies,
		exe: "lightroom.exe", url: "https://www.adobe.com/products/photoshop-lightroom-classic.html"},
	{names: []string{"autocad"}, products: []string{"autocad"}, publishers: autodeskCompanies, signers: autodeskCompanies,
		exe: "acad.exe", url: "https://www.autodesk.com.cn/products/autocad/overview"},
	{names: []string{"sketchup", "sketchuppro"}, products: []string{"sketchup", "sketchupapplication"}, publishers: trimbleCompanies, signers: trimbleCompanies,
		exe: "sketchup.exe", url: "https://help.sketchup.com/en/downloading-sketchup"},
	{names: []string{"d5render"}, products: []string{"d5render"}, publishers: d5Publishers, signers: d5Signers,
		exe: "d5_launcher.exe", url: "https://www.d5render.com/download"},
	{names: []string{"d5launcher"}, products: []string{"d5launcher"}, publishers: d5Publishers, signers: d5Signers,
		exe: "d5launcher.exe", url: "https://www.d5render.cn/download/"},
	{names: []string{"d5liteforsketchup"}, products: []string{"d5lite", "d5liteforsketchup"}, publishers: d5Publishers, signers: d5Signers,
		exe: "d5lite.exe", url: "https://www.d5render.com/d5-lite", allowMissingProduct: true},
	{names: []string{"pureref"}, products: []string{"pureref"}, publishers: []string{"idyllicpixel"}, signers: []string{"idyllicpixel"},
		exe: "pureref.exe", url: "https://www.pureref.com/download.php"},
	{names: []string{"python"}, products: []string{"python"}, publishers: []string{"pythonsoftwarefoundation"}, signers: []string{"pythonsoftwarefoundation"},
		exe: "python.exe", url: "https://www.python.org/downloads/windows/"},
	{names: []string{"cad快速看图"}, products: []string{"cad快速看图"}, publishers: []string{"北京鸿鹄云图科技股份有限公司"},
		signers: []string{"北京鸿鹄云图科技股份有限公司"}, exe: "cadreader.exe", url: "https://cad.everdrawing.com/", requireSigner: true},
	{names: []string{"剪映专业版"}, products: []string{"剪映专业版"}, publishers: []string{"shenzhenlianmengtechnology"},
		signers: []string{"深圳市脸萌科技有限公司"}, exe: "jianyingpro.exe", url: "https://www.capcut.cn/", requireSigner: true},
	{names: []string{"看图王2345", "2345看图王"}, products: []string{"2345看图王"}, publishers: []string{"2345移动科技"},
		signers: []string{"shanghai2345mobiletechnologycoltd"}, exe: "2345picviewer.exe", url: "https://pic.2345.cc/", requireSigner: true},
	{names: []string{"腾讯电脑管家"}, products: []string{"腾讯电脑管家"}, publishers: []string{"腾讯科技深圳有限公司"},
		signers: tencentSigners, exe: "qqpctray.exe", url: "https://guanjia.qq.com/", requireSigner: true},
	{names: []string{"snipaste"}, products: []string{"snipaste"}, publishers: []string{"leliu"}, signers: []string{"leliu"},
		exe: "snipaste.exe", url: "https://www.snipaste.com/"},
	{names: []string{"rhino", "rhino6", "rhino7", "rhino8", "rhinoceros"}, products: []string{"rhinoceros"},
		publishers: []string{"robertmcneelassociates"}, signers: []string{"robertmcneelassociates", "robertmcneelassociatestlm"},
		exe: "rhino.exe", url: "https://www.rhino3d.com/download/"},
	{names: []string{"微信开发者工具"}, products: []string{"微信开发者工具"}, publishers: []string{"腾讯科技广州有限公司"},
		signers: []string{"tencenttechnologyshenzhencompanylimited", "腾讯科技深圳有限公司"},
		exe:     "微信开发者工具.exe", url: "https://developers.weixin.qq.com/miniprogram/dev/devtools/download.html"},
	{names: []string{"microsoft365"}, products: []string{"microsoft365andoffice"}, publishers: microsoftCompany, signers: microsoftCompany,
		exe: "officeclicktorun.exe", url: "https://www.microsoft.com/en-us/microsoft-365/download-office", registryOnly: true},
	{names: []string{"microsoftoffice专业增强版2021", "microsoftofficeprofessionalplus2021"}, products: []string{"microsoft365andoffice"}, publishers: microsoftCompany, signers: microsoftCompany,
		exe: "officeclicktorun.exe", url: "https://support.microsoft.com/en-us/office/lifecycle/officeinstall/download-and-install-or-reinstall-office-2021-office-2019-or-office-2016", registryOnly: true},
	{names: []string{"网易邮箱大师"}, products: []string{"网易邮箱大师"}, publishers: []string{"neteasehangzhounetworkcoltd"},
		signers: []string{"neteasehangzhounetworkco", "neteasehangzhounetworkcoltd"},
		exe:     "mailmaster.exe", url: "https://dashi.163.com/index.html"},
	{names: []string{"doubao", "豆包"}, products: []string{"doubao"}, publishers: []string{"beijingchuntianzhiyuntechnologycoltd"},
		signers: []string{"beijingchuntianzhiyuntechnologycoltd", "北京春田知韵科技有限公司"},
		exe:     "doubao.exe", url: "https://www.doubao.com/download"},
	{names: []string{"钉钉"}, products: []string{"dingtalk", "钉钉"}, publishers: []string{"dingtalktechnologycoltd"},
		signers: []string{"dingtalktechnologyco", "dingtalktechnologycoltd"},
		exe:     "dingtalklauncher.exe", url: "https://www.dingtalk.com/download", allowMissingProduct: true},
	{names: []string{"夸克"}, products: []string{"quark"}, publishers: []string{"广州市动悦信息技术有限公司"},
		signers: []string{"alibabachinanetworktechnologyco", "alibabachinanetworktechnologycoltd"},
		exe:     "quark.exe", url: "https://www.quark.cn/"},
	{names: []string{"喜马拉雅", "喜马拉雅听书"}, products: []string{"喜马拉雅"}, publishers: []string{"wwwximalayacom"},
		signers: []string{"上海喜马拉雅科技有限公司"},
		exe:     "喜马拉雅.exe", url: "https://www.ximalaya.com/download/"},
	{names: []string{"小黄条"}, products: []string{"yynote"}, publishers: []string{"东莞凯鸿网络科技有限公司"},
		signers: []string{"东莞凯鸿网络科技有限公司"},
		exe:     "yynote.exe", url: "https://www.yynote.cn/#download"},
	{names: []string{"日历清单"}, products: []string{"desktopcalxmodule"}, publishers: []string{"xiaoweicloudinc"},
		signers: []string{"beijingxiaoweicloudinc"},
		exe:     "desktopcal.exe", url: "https://www.xdiarys.com/windows-download"},
	{names: []string{"腾讯桌面整理"}, products: []string{"桌面整理"}, publishers: []string{"tencent"}, signers: tencentSigners,
		exe: "desktopmgr.exe", url: "https://guanjia.qq.com/product/zmzl/"},
	{names: []string{"windowsperformanceanalyzer"}, products: []string{"windowsperformanceanalyzer", "microsoftwindowsperformanceanalyzer"},
		publishers: microsoftCompany, signers: microsoftCompany,
		exe: "wpa.exe", url: "https://apps.microsoft.com/detail/9n0w1b2bxgnz"},
	{names: []string{"edge"}, products: []string{"edge"}, publishers: microsoftCompany, signers: microsoftCompany,
		exe: "msedge.exe", url: "https://www.microsoft.com/zh-cn/edge/download"},
	{names: []string{"nvidiaapp"}, products: []string{"nvidiaapp"}, publishers: nvidiaCompany, signers: nvidiaCompany,
		exe: "nvidia app.exe", url: "https://www.nvidia.cn/software/nvidia-app/"},
	{names: []string{"uu远程", "网易uu远程"}, products: []string{"网易uu远程"}, publishers: []string{"netease"},
		signers: []string{"neteasehangzhounetworkco", "neteasehangzhounetworkcoltd"},
		exe:     "gameviewer.exe", url: "https://uuyc.163.com/download/"},
	// The author label is specific to ima, while its signer identifies Tencent.
	{names: []string{"ima"}, products: []string{"imacopilot"}, publishers: []string{"theimacopilotauthors"}, signers: tencentSigners,
		exe: "ima.copilot.exe", url: "https://ima.qq.com/download", requireSigner: true},
}

// ApplyVerifiedProductPage offers an official website for a corroborated
// Windows product when no other source evidence is available.
func ApplyVerifiedProductPage(a *model.AppEntry) bool {
	if a == nil || !canOfferProductPageForInstallKind(*a, true) {
		return false
	}
	exe := strings.ToLower(strings.TrimSpace(a.ExeName))
	name := strings.ToLower(strings.TrimSpace(a.DisplayName))
	product := officialProductKey(a.PEProductName)
	if exe == "officeclicktorun.exe" {
		// Preserve Office release years and accept only known locale suffixes.
		name = normalizeKey(strings.TrimSuffix(strings.TrimSuffix(name, " - zh-cn"), " - en-us"))
		product = normalizeKey(a.PEProductName)
	} else {
		if exe == "rhino.exe" {
			name = strings.TrimSuffix(name, " 安全模式")
		}
		name = officialProductKey(name)
	}
	publisher, signer := normalizeKey(a.Publisher), normalizeKey(a.SignerSubject)
	if strings.EqualFold(strings.TrimSpace(a.SignerSubject), "Notepad++") {
		signer = "notepadplusplus"
	}
	unknownInstall := a.InstallKind == model.InstallKindUnknown || a.InstallKind == ""
	verifiedSigner := slices.Contains(a.ClueSignals, "valid_signature") || slices.Contains(a.ClueSignals, "verified_product_signer")
	for _, rule := range verifiedProductPages {
		exeMatches := (rule.exe != "" && exe == rule.exe) || (rule.exePattern != nil && rule.exePattern.MatchString(exe))
		if !exeMatches || !slices.Contains(rule.names, name) || (unknownInstall && !rule.allowUnknownInstall) || (rule.registryOnly && a.DiscoverySource != "registry") {
			continue
		}
		if product == "" {
			if !rule.allowMissingProduct || !verifiedSigner || !slices.Contains(rule.signers, signer) {
				continue
			}
		} else if !slices.Contains(rule.products, product) {
			continue
		}
		publisherMatches := slices.Contains(rule.publishers, publisher)
		signerMatches := slices.Contains(rule.signers, signer)
		if (publisher != "" && !publisherMatches) ||
			((rule.requireSigner || signer != "") && !signerMatches) ||
			(!publisherMatches && !(verifiedSigner && signerMatches)) {
			continue
		}
		a.Source = model.SourceInfo{Kind: "official_web", HomepageURL: rule.url, ResolvedBy: "builtin_catalog"}
		a.SourceStatus = model.SourceIdentified
		return true
	}
	return false
}

func canOfferProductPage(a model.AppEntry) bool {
	return canOfferProductPageForInstallKind(a, false)
}

func canOfferProductPageForInstallKind(a model.AppEntry, allowUnknownInstall bool) bool {
	knownInstall := a.InstallKind == model.InstallKindInstaller || a.InstallKind == model.InstallKindPortable
	unknownInstall := a.InstallKind == model.InstallKindUnknown || a.InstallKind == ""
	if SourceReviewRequired(a) || a.CustomLocked || a.LocationUnavailable || a.BackupAsset != nil || a.PortableShareAvailable ||
		a.UserState == model.StateIgnored || strings.HasPrefix(a.DiscoverySource, "manual") ||
		(!knownInstall && !(allowUnknownInstall && unknownInstall)) {
		return false
	}
	source := a.Source
	if source.Kind == "unknown" {
		source.Kind = ""
	}
	if source.Kind == MetadataWebsiteKind && isWebsiteMetadataProvenance(source.ResolvedBy) {
		source.Kind, source.HomepageURL, source.DownloadPageURL, source.ResolvedBy = "", "", "", ""
	}
	if source != (model.SourceInfo{}) {
		return false
	}
	for _, signal := range a.ExactSignals {
		if strings.HasPrefix(signal, "install_channel:") || strings.HasPrefix(signal, "verified_deployment:") ||
			strings.HasPrefix(signal, "msix:") || strings.HasPrefix(signal, "winget_") {
			return false
		}
	}
	return true
}
