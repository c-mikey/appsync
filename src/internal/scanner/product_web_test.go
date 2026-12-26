package scanner

import (
	"reflect"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestVerifiedProductPageMatchesIndependentEvidence(t *testing.T) {
	for _, tt := range []struct {
		name, exe, product, publisher, signer, page string
		registry, signed                            bool
	}{
		{name: "Adobe Photoshop", exe: "Photoshop.exe", product: "Adobe Photoshop", publisher: "Adobe Inc.", signer: "Adobe Inc.", page: "https://www.adobe.com/products/photoshop.html"},
		{name: "Adobe Illustrator", exe: "Illustrator.exe", product: "Adobe Illustrator", publisher: "Adobe Inc.", page: "https://www.adobe.com/products/illustrator.html"},
		{name: "Adobe Lightroom Classic", exe: "Lightroom.exe", product: "Adobe Photoshop Lightroom Classic", publisher: "Adobe Systems", page: "https://www.adobe.com/products/photoshop-lightroom-classic.html"},
		{name: "Autodesk AutoCAD - 简体中文", exe: "acad.exe", product: "AutoCAD", publisher: "Autodesk, Inc.", page: "https://www.autodesk.com.cn/products/autocad/overview"},
		{name: "SketchUp Pro", exe: "SketchUp.exe", product: "SketchUp Application", publisher: "Trimble, Inc.", signer: "Trimble Inc.", page: "https://help.sketchup.com/en/downloading-sketchup"},
		{name: "D5 Render", exe: "d5_launcher.exe", product: "D5 Render", publisher: "D5 Inc.", signer: "DIMENSION 5 PTE. LTD.", page: "https://www.d5render.com/download"},
		{name: "D5 Launcher", exe: "D5Launcher.exe", product: "D5Launcher", publisher: "D5 Inc.", signer: "DIMENSION 5 PTE. LTD.", page: "https://www.d5render.cn/download/"},
		{name: "D5 Lite for SketchUp", exe: "D5Lite.exe", publisher: "D5 Inc.", signer: "DIMENSION 5 PTE. LTD.", signed: true, page: "https://www.d5render.com/d5-lite"},
		{name: "PureRef", exe: "PureRef.exe", product: "PureRef", publisher: "Idyllic Pixel", page: "https://www.pureref.com/download.php"},
		{name: "Snipaste", exe: "Snipaste.exe", product: "Snipaste", publisher: "Le Liu", page: "https://www.snipaste.com/"},
		{name: "Rhino 6 安全模式", exe: "Rhino.exe", product: "Rhinoceros", publisher: "Robert McNeel & Associates", signer: "Robert McNeel & Associates (TLM", page: "https://www.rhino3d.com/download/"},
		{name: "微信开发者工具", exe: "微信开发者工具.exe", product: "微信开发者工具", publisher: "腾讯科技(广州)有限公司", page: "https://developers.weixin.qq.com/miniprogram/dev/devtools/download.html"},
		{name: "Microsoft 365 - zh-cn", exe: "OfficeClickToRun.exe", product: "Microsoft 365 and Office", publisher: "Microsoft Corporation", registry: true, page: "https://www.microsoft.com/en-us/microsoft-365/download-office"},
		{name: "Microsoft Office 专业增强版 2021 - zh-cn", exe: "OfficeClickToRun.exe", product: "Microsoft 365 and Office", publisher: "Microsoft Corporation", registry: true, page: "https://support.microsoft.com/en-us/office/lifecycle/officeinstall/download-and-install-or-reinstall-office-2021-office-2019-or-office-2016"},
		{name: "网易邮箱大师", exe: "mailmaster.exe", product: "网易邮箱大师", publisher: "NetEase(Hangzhou) Network Co. Ltd.", signer: "NetEase (Hangzhou) Network Co.", page: "https://dashi.163.com/index.html"},
		{name: "Doubao", exe: "doubao.exe", product: "Doubao", publisher: "Beijing Chuntian Zhiyun Technology Co., Ltd.", signer: "北京春田知韵科技有限公司", page: "https://www.doubao.com/download"},
		{name: "钉钉", exe: "DingtalkLauncher.exe", signer: "DingTalk Technology Co.", signed: true, page: "https://www.dingtalk.com/download"},
		{name: "夸克", exe: "quark.exe", product: "Quark", publisher: "广州市动悦信息技术有限公司", signer: "ALIBABA (CHINA) NETWORK TECHNOLOGY CO.", page: "https://www.quark.cn/"},
		{name: "喜马拉雅听书", exe: "喜马拉雅.exe", product: "喜马拉雅", publisher: "www.ximalaya.com", signer: "上海喜马拉雅科技有限公司", page: "https://www.ximalaya.com/download/"},
		{name: "小黄条", exe: "YYNote.exe", product: "YYNote", publisher: "东莞凯鸿网络科技有限公司", signer: "东莞凯鸿网络科技有限公司", page: "https://www.yynote.cn/#download"},
		{name: "日历清单 3.10.173.6416", exe: "desktopcal.exe", product: "desktopcalx Module", publisher: "Xiaowei Cloud, Inc.", signer: "Beijing Xiaowei Cloud Inc.", page: "https://www.xdiarys.com/windows-download"},
		{name: "腾讯桌面整理", exe: "DesktopMgr.exe", product: "桌面整理", publisher: "Tencent", signer: "Tencent Technology (Shenzhen) Company Limited", page: "https://guanjia.qq.com/product/zmzl/"},
		{name: "Windows Performance Analyzer", exe: "wpa.exe", product: "Microsoft® Windows® Performance Analyzer", publisher: "Microsoft Corporation", signer: "Microsoft Corporation", page: "https://apps.microsoft.com/detail/9n0w1b2bxgnz"},
		{name: "Microsoft Edge", exe: "msedge.exe", product: "Microsoft Edge", publisher: "Microsoft Corporation", signer: "Microsoft Corporation", registry: true, page: "https://www.microsoft.com/zh-cn/edge/download"},
		{name: "NVIDIA App", exe: "NVIDIA App.exe", product: "NVIDIA App", publisher: "NVIDIA Corporation", signer: "NVIDIA Corporation", page: "https://www.nvidia.cn/software/nvidia-app/"},
		{name: "UU远程", exe: "GameViewer.exe", product: "网易UU远程", publisher: "Netease", signer: "NetEase (Hangzhou) Network Co.", page: "https://uuyc.163.com/download/"},
		{name: "ima", exe: "ima.copilot.exe", product: "ima.copilot", publisher: "The ima.copilot Authors", signer: "Tencent Technology (Shenzhen) Company Limited", page: "https://ima.qq.com/download"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := model.AppEntry{
				AppID: "fixture", Version: "0.0.0", InstallKind: model.InstallKindPortable,
				DisplayName: tt.name, ExeName: tt.exe, PEProductName: tt.product, Publisher: tt.publisher, SignerSubject: tt.signer,
				Source: model.SourceInfo{Kind: "unknown"}, SourceStatus: model.SourceNeedsAI, PedigreeTier: model.Tier2Clues,
			}
			if tt.registry {
				a.DiscoverySource, a.InstallKind = "registry", model.InstallKindInstaller
			}
			if tt.signed {
				a.ClueSignals = []string{"valid_signature"}
			}
			want := a
			want.Source = model.SourceInfo{Kind: "official_web", HomepageURL: tt.page, ResolvedBy: "builtin_catalog"}
			want.SourceStatus = model.SourceIdentified
			if !ApplyVerifiedProductPage(&a) || !reflect.DeepEqual(a, want) {
				t.Fatalf("expected a website-only recommendation, got %+v", a.Source)
			}
			if ApplyVerifiedProductPage(&a) || !reflect.DeepEqual(a, want) {
				t.Fatal("existing website recommendation was reapplied or changed")
			}
		})
	}
}

func TestVerifiedProductPageProtectsExistingEvidence(t *testing.T) {
	fixture := model.AppEntry{DisplayName: "PureRef", ExeName: "PureRef.exe", PEProductName: "PureRef", Publisher: "Idyllic Pixel", InstallKind: model.InstallKindPortable}
	for _, tt := range []struct {
		name   string
		change func(*model.AppEntry)
	}{
		{"wrapper", func(a *model.AppEntry) { a.ExeName = "PureRefInstaller.exe" }},
		{"generic executable", func(a *model.AppEntry) { a.ExeName = "setup.exe" }},
		{"wrong PE product", func(a *model.AppEntry) { a.PEProductName = "PureRef Component" }},
		{"absent PE product", func(a *model.AppEntry) { a.PEProductName = "" }},
		{"missing publisher", func(a *model.AppEntry) { a.Publisher = "" }},
		{"publisher lookalike", func(a *model.AppEntry) { a.Publisher = "Idyllic Pixel Download Partner" }},
		{"contradictory signer", func(a *model.AppEntry) { a.SignerSubject = "Unrelated Publisher" }},
		{"locked", func(a *model.AppEntry) { a.CustomLocked = true }},
		{"missing entry", func(a *model.AppEntry) { a.LocationUnavailable = true }},
		{"ignored entry", func(a *model.AppEntry) { a.UserState = model.StateIgnored }},
		{"existing homepage", func(a *model.AppEntry) { a.Source.HomepageURL = "https://example.com/" }},
		{"existing download page", func(a *model.AppEntry) { a.Source.DownloadPageURL = "https://example.com/download" }},
		{"existing package", func(a *model.AppEntry) { a.Source.WingetID = "Vendor.Product" }},
		{"existing repo", func(a *model.AppEntry) { a.Source.GitHubRepo = "vendor/product" }},
		{"existing store family", func(a *model.AppEntry) { a.Source.MSIXFamily = "Vendor.Product_family" }},
		{"store app", func(a *model.AppEntry) { a.InstallKind = model.InstallKindMSIX }},
		{"package manager app", func(a *model.AppEntry) { a.InstallKind = model.InstallKindPkgManager }},
		{"package catalog evidence", func(a *model.AppEntry) { a.ExactSignals = []string{"winget_catalog_match"} }},
		{"package registration", func(a *model.AppEntry) { a.ExactSignals = []string{"install_channel:winget"} }},
		{"existing deployment", func(a *model.AppEntry) { a.ExactSignals = []string{"verified_deployment:lan_peer"} }},
		{"peer portable package", func(a *model.AppEntry) { a.PortableShareAvailable = true }},
		{"share code", func(a *model.AppEntry) { a.Source.ShareCode = "fixture" }},
		{"private backup", func(a *model.AppEntry) { a.BackupAsset = &model.BackupAsset{AssetName: "fixture.zip"} }},
		{"manual source", func(a *model.AppEntry) { a.Source.ResolvedBy = "manual" }},
		{"manual application", func(a *model.AppEntry) { a.DiscoverySource = "manual" }},
		{"AI suggestion", func(a *model.AppEntry) { a.Source.ResolvedBy = "ai:provider" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := fixture
			tt.change(&a)
			want := a
			if ApplyVerifiedProductPage(&a) || !reflect.DeepEqual(a, want) {
				t.Fatalf("retained evidence was overridden: %+v", a.Source)
			}
		})
	}
}

func TestVerifiedProductPageRejectsComponentAndUncorroboratedIdentity(t *testing.T) {
	for _, tt := range []model.AppEntry{
		{DisplayName: "Adobe UXP WebView Support", ExeName: "Photoshop.exe", PEProductName: "Adobe Photoshop", Publisher: "Adobe Inc."},
		{DisplayName: "Autodesk AutoCAD", ExeName: "AcQMod.exe", PEProductName: "AutoCAD Activity Insights", Publisher: "Autodesk, Inc."},
		{DisplayName: "AutoCAD", ExeName: "aclauncher.exe", PEProductName: "AutoCAD", Publisher: "Autodesk"},
		{DisplayName: "D5 Render", ExeName: "iau.exe", PEProductName: "D5 Render", Publisher: "D5 Inc.", SignerSubject: "DIMENSION 5 PTE. LTD."},
		{DisplayName: "D5 Lite for SketchUp", ExeName: "D5Lite.exe", Publisher: "D5 Inc."},
		{DisplayName: "微信开发者工具", ExeName: "wechat_devtools_win32_x64.exe", PEProductName: "微信开发者工具", SignerSubject: "Tencent Technology (Shenzhen) Company Limited", ClueSignals: []string{"valid_signature"}},
		{DisplayName: "钉钉", ExeName: "DingtalkLauncher.exe", SignerSubject: "DingTalk Technology Co.", ClueSignals: []string{"embedded_signer"}},
		{DisplayName: "Microsoft 365 - zh-cn", ExeName: "OfficeClickToRun.exe", PEProductName: "Microsoft 365 and Office", Publisher: "Microsoft Corporation", DiscoverySource: "shortcut"},
		{DisplayName: "Microsoft Visual Studio Tools for Office Runtime", ExeName: "OfficeClickToRun.exe", PEProductName: "Microsoft 365 and Office", Publisher: "Microsoft Corporation", DiscoverySource: "registry"},
		{DisplayName: "Wacom Center", ExeName: "WacomCenterUI.exe", PEProductName: "WacomCenterUI", Publisher: "WacomCenterUI"},
		{DisplayName: "Doubao Link Router", ExeName: "doubaolinkrouter.exe", PEProductName: "Doubao Link Router", Publisher: "Beijing Chuntian Zhiyun Technology Co., Ltd."},
		{DisplayName: "夸克网盘", ExeName: "quark.exe", PEProductName: "Quark", Publisher: "广州市动悦信息技术有限公司", SignerSubject: "ALIBABA (CHINA) NETWORK TECHNOLOGY CO."},
		{DisplayName: "喜马拉雅听书", ExeName: "喜马拉雅.exe", PEProductName: "喜马拉雅", Publisher: "www.ximalaya.com", SignerSubject: "Example Download Partner"},
		{DisplayName: "小黄条", ExeName: "YYNote.exe", PEProductName: "YYNote", Publisher: "东莞凯鸿网络科技有限公司副本"},
		{DisplayName: "桌面日历", ExeName: "desktopcal.exe", PEProductName: "desktopcalx Module", Publisher: "Xiaowei Cloud, Inc.", SignerSubject: "Beijing Xiaowei Cloud Inc."},
		{DisplayName: "腾讯电脑管家", ExeName: "DesktopMgr.exe", PEProductName: "桌面整理", Publisher: "Tencent", SignerSubject: "Tencent Technology (Shenzhen) Company Limited"},
		{DisplayName: "Windows Performance Toolkit", ExeName: "wpa.exe", PEProductName: "Microsoft® Windows® Performance Analyzer", Publisher: "Microsoft Corporation", SignerSubject: "Microsoft Corporation"},
		{DisplayName: "Microsoft Edge WebView2 Runtime", ExeName: "msedgewebview2.exe", PEProductName: "Microsoft Edge", Publisher: "Microsoft Corporation", SignerSubject: "Microsoft Corporation"},
		{DisplayName: "Microsoft Edge Dev", ExeName: "msedge.exe", PEProductName: "Microsoft Edge", Publisher: "Microsoft Corporation", SignerSubject: "Microsoft Corporation"},
		{DisplayName: "NVIDIA App", Publisher: "NVIDIA Corporation", DiscoverySource: "registry"},
		{DisplayName: "NVIDIA App", ExeName: "NVIDIA App.exe", PEProductName: "NVIDIA Graphics Driver", Publisher: "NVIDIA Corporation", SignerSubject: "NVIDIA Corporation"},
		{DisplayName: "UU远程", ExeName: "GameViewer.exe", PEProductName: "Tencent GameViewer", Publisher: "Netease"},
		{DisplayName: "ima", ExeName: "ima.copilot.exe", PEProductName: "ima.copilot", Publisher: "The ima.copilot Authors"},
	} {
		t.Run(tt.DisplayName+"/"+tt.ExeName, func(t *testing.T) {
			tt.InstallKind = model.InstallKindInstaller
			if ApplyVerifiedProductPage(&tt) {
				t.Fatal("added a product page for incomplete or conflicting evidence")
			}
		})
	}
}
