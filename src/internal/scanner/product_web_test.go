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
		{name: "Python 3.15.1 (64-bit)", exe: "python.exe", product: "Python", publisher: "Python Software Foundation", signer: "Python Software Foundation", page: "https://www.python.org/downloads/windows/"},
		{name: "CAD快速看图v6.5.3.105", exe: "CADReader.exe", product: "CAD快速看图", publisher: "北京鸿鹄云图科技股份有限公司", signer: "北京鸿鹄云图科技股份有限公司", page: "https://cad.everdrawing.com/"},
		{name: "剪映专业版", exe: "JianyingPro.exe", product: "剪映专业版", publisher: "Shenzhen Lianmeng Technology", signer: "深圳市脸萌科技有限公司", page: "https://www.capcut.cn/"},
		{name: "看图王 - 2345", exe: "2345PicViewer.exe", product: "2345看图王", publisher: "2345移动科技", signer: "Shanghai 2345 Mobile Technology Co., Ltd.", page: "https://pic.2345.cc/"},
		{name: "腾讯电脑管家", exe: "QQPCTray.exe", product: "腾讯电脑管家", publisher: "腾讯科技(深圳)有限公司", signer: "Tencent Technology (Shenzhen) Company Limited", page: "https://guanjia.qq.com/"},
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
		{"manual website record", func(a *model.AppEntry) {
			a.Source = model.SourceInfo{Kind: MetadataWebsiteKind, ResolvedBy: "manual_user", HomepageURL: "https://example.com/"}
		}},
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

func TestVerifiedProductPagePrefersCorroborationOverRawRegistration(t *testing.T) {
	app := model.AppEntry{
		DisplayName: "Adobe Photoshop 2025", Publisher: "Adobe Inc.", ExeName: "Photoshop.exe",
		PEProductName: "Adobe Photoshop 2025", SignerSubject: "Adobe Inc.",
		DiscoverySource: "registry", InstallKind: model.InstallKindInstaller,
		Source:       model.SourceInfo{Kind: MetadataWebsiteKind, ResolvedBy: "registry_url", HomepageURL: "https://www.adobe.com/go/ps_support"},
		SourceStatus: model.SourceNeedsAI, PedigreeTier: model.Tier2Clues, ClueSignals: []string{"registry_url"},
	}
	unrelated := app
	unrelated.ExeName = "Impostor.exe"
	if ApplyVerifiedProductPage(&unrelated) || unrelated.Source != app.Source {
		t.Fatalf("existing website was changed using incomplete product evidence: %+v", unrelated)
	}
	if !ApplyVerifiedProductPage(&app) || app.Source.HomepageURL != "https://www.adobe.com/products/photoshop.html" ||
		app.Source.ResolvedBy != "builtin_catalog" || app.SourceStatus != model.SourceIdentified || len(app.ExactSignals) != 0 {
		t.Fatalf("the known product page was missed or misreported: %+v", app)
	}
}

func TestVerifiedPortableProductSitesUseFileEvidenceWithoutInferringInstallation(t *testing.T) {
	for _, fixture := range []struct {
		name, exe, publisher, signer, page string
	}{
		{"Rufus", "rufus-4.6p.exe", "Akeo Consulting", "Akeo Consulting", "https://rufus.ie/en/"},
		{"SumatraPDF", "SumatraPDF-3.5.2-64.exe", "Krzysztof Kowalczyk", "Krzysztof Kowalczyk", "https://www.sumatrapdfreader.org/download-free-pdf-viewer"},
		{"Everything", "everything.exe", "voidtools", "voidtools", "https://www.voidtools.com/downloads/"},
		{"Notepad++", "notepad++.exe", "Don HO don.h@free.fr", "Notepad++", "https://github.com/notepad-plus-plus/notepad-plus-plus/releases"},
		{"TcpView", "tcpview64.exe", "Sysinternals - www.sysinternals.com", "Microsoft Corporation", "https://learn.microsoft.com/en-us/sysinternals/downloads/tcpview"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			base := model.AppEntry{
				AppID: "existing.example", DisplayName: fixture.name, PEProductName: fixture.name, Version: "1.0",
				ExeName: fixture.exe, Publisher: fixture.publisher, SignerSubject: fixture.signer,
				Source: model.SourceInfo{Kind: "unknown"}, PedigreeTier: model.Tier2Clues,
			}
			for _, kind := range []model.InstallKind{model.InstallKindUnknown, model.InstallKindPortable, model.InstallKindInstaller, ""} {
				a := base
				a.InstallKind = kind
				if !ApplyVerifiedProductPage(&a) || a.Source != (model.SourceInfo{Kind: "official_web", ResolvedBy: "builtin_catalog", HomepageURL: fixture.page}) ||
					a.SourceStatus != model.SourceIdentified || a.AppID != base.AppID || a.InstallKind != kind || a.Version != base.Version || len(a.ExactSignals) != 0 {
					t.Fatalf("product page changed installation identity or asserted a binary source: %+v", a)
				}
			}
			for _, edit := range []func(*model.AppEntry){
				func(a *model.AppEntry) { a.ExeName = "" },
				func(a *model.AppEntry) { a.ExeName = "OtherApp.exe" },
				func(a *model.AppEntry) { a.PEProductName = "Other Application" },
				func(a *model.AppEntry) { a.Publisher = "Other Publisher" },
				func(a *model.AppEntry) { a.SignerSubject = "" },
				func(a *model.AppEntry) { a.SignerSubject = "Other Signer" },
				func(a *model.AppEntry) { a.InstallKind = model.InstallKindMSIX },
			} {
				a := base
				edit(&a)
				if ApplyVerifiedProductPage(&a) || a.Source != base.Source {
					t.Fatalf("incomplete evidence acquired a product site: %+v", a)
				}
			}
		})
	}
}

func TestDeepSeekHarnessPageRequiresTheDesktopProduct(t *testing.T) {
	const publisher = "Hangzhou DeepSeek Artificial Intelligence Co., Ltd."
	a := model.AppEntry{
		DisplayName: "DeepSeek Harness", PEProductName: "DeepSeek Harness", ExeName: "DeepSeek Harness.exe",
		Publisher: publisher, SignerSubject: publisher, Version: "0.3.0-rc.2", InstallKind: model.InstallKindInstaller,
	}
	other := a
	other.PEProductName = "DeepSeek"
	if ApplyVerifiedProductPage(&other) {
		t.Fatal("a different DeepSeek product received the desktop Harness page")
	}
	if !ApplyVerifiedProductPage(&a) || a.Source.HomepageURL != "https://www.deepseek.com/harness/" ||
		a.Source.Kind != "official_web" || a.Source.GitHubRepo != "" || a.Source.WingetID != "" || len(a.ExactSignals) != 0 {
		t.Fatalf("expected the official desktop webpage as a manual source: %+v", a.Source)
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
		{DisplayName: "腾讯电脑管家", ExeName: "QQPCSoftMgr.exe", PEProductName: "软件市场-启动器", Publisher: "Tencent", SignerSubject: "Tencent Technology (Shenzhen) Company Limited"},
		{DisplayName: "剪映专业版", ExeName: "JianyingPro.exe", PEProductName: "剪映专业版", Publisher: "Shenzhen Lianmeng Technology"},
		{DisplayName: "CAD快速看图", ExeName: "CADReader.exe", PEProductName: "CAD快速看图", Publisher: "北京鸿鹄云图科技股份有限公司", SignerSubject: "Other Company"},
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
