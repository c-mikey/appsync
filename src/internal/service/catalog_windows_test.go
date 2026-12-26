package service

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

func TestWindowsVerifiedVersionRequiresExecutableEvidence(t *testing.T) {
	for _, tt := range []struct {
		repo, exe, reg, binary, want string
		ok                           bool
	}{
		{"a/b", "b.exe", "2.0", "2.0.0", "v2.0", true},
		{"a/b", "b.exe", "2.0", "1.0", "v2.0", false},
		{"a/b", "b.exe", "2.0", "", "v2.0", false},
		{"a/b", "b.exe", "1.0", "2.0", "v2.0", false},
		{"git-for-windows/git", "git.exe", "2.56.1", "2.56.1.windows.1", "2.56.1", true},
		{"git-for-windows/git", "git.exe", "2.56.1.2", "2.56.1.windows.1", "2.56.1.2", false},
		{"git-for-windows/git", "git.exe", "2.56.1.2", "2.56.1.windows.2", "2.56.1.2", true},
		{"PowerShell/PowerShell", "pwsh.exe", "7.6.9", "7.6.9 SHA: " + strings.Repeat("d", 40), "7.6.9", true},
	} {
		app := model.AppEntry{ExeName: tt.exe, Version: tt.reg, Source: model.SourceInfo{GitHubRepo: tt.repo}}
		if verifiedWindowsVersion(app, scanner.LocalAppMeta{ExeVersion: tt.binary}, tt.want) != tt.ok {
			t.Errorf("unexpected verification result: %+v", tt)
		}
	}
}

func TestCatalogReviewRejectsIdentityAndVersionDrift(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := scanner.LocalAppMeta{RawExePath: exe, InstallKind: model.InstallKindInstaller, RegKeyPath: "HKLM\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\Product", ExeVersion: "1.3.0"}
	target, err := installer.InstalledCatalogTarget(m)
	if err != nil {
		t.Fatal(err)
	}
	p := installer.CatalogPackage{ID: "RARLab.WinRAR", Scope: "machine", Version: "1.3", Architecture: map[string]string{"amd64": "x64", "arm64": "arm64", "386": "x86"}[runtime.GOARCH], Target: target}
	a := model.AppEntry{Version: "1.3", Source: model.SourceInfo{WingetID: p.ID}}
	if !verifiedCatalogDeployment(p, m, a, "1.3") {
		t.Fatal("matching binary and registration rejected")
	}
	m.ExeVersion = "1.2"
	if verifiedCatalogDeployment(p, m, a, "1.3") {
		t.Fatal("registry version confirmed an outdated binary")
	}
	m.ExeVersion = "1.3"
	m.RegKeyPath = strings.Replace(m.RegKeyPath, "HKLM", "HKCU", 1)
	if verifiedCatalogDeployment(p, m, a, "1.3") {
		t.Fatal("per-user install reported as original machine-wide upgrade")
	}
}

func TestPeerCannotAssignRepositoryToUnrelatedProduct(t *testing.T) {
	s := testService(t)
	a := model.AppEntry{AppID: "app.sip", DisplayName: "Sip", PEProductName: "Sip", ExeName: "Sip.exe", Version: "0.4.7", Source: model.SourceInfo{Kind: "github_release", ResolvedBy: "manual_user", GitHubRepo: "someone/other"}}
	for _, provenance := range []string{"manual_user", "electron_meta", "known_source", "builtin_catalog", "registry_url"} {
		a.Source.ResolvedBy = provenance
		diff := s.planComparisonLocked(model.MachineManifest{MachineID: "peer", OS: "windows", Apps: []model.AppEntry{a}})
		if len(diff.Items) != 1 || diff.Items[0].InstallChannel != "website" {
			t.Fatal(provenance, diff.Items)
		}
	}
	a.Source.GitHubRepo = "joeseesun/sip"
	if !confirmedGitHubSource(a) {
		t.Fatal("known binding rejected")
	}
	a.Source.ResolvedBy = "ai_unconfirmed"
	if confirmedGitHubSource(a) {
		t.Fatal("AI suggestion was accepted")
	}
}

func TestComparedCatalogIsNotAnOriginalWinGetInstall(t *testing.T) {
	s := testService(t)
	app := model.AppEntry{AppID: "rar", DisplayName: "WinRAR", Publisher: "win.rar GmbH", PEProductName: "WinRAR", ExeName: "WinRAR.exe", Version: "7.30", InstallKind: model.InstallKindInstaller, Source: model.SourceInfo{Kind: "winget", ResolvedBy: "winget_catalog", WingetID: "RARLab.WinRAR"}, ExactSignals: []string{"winget_catalog_match"}}
	remote := model.MachineManifest{OS: "windows", MachineID: "remote", Apps: []model.AppEntry{app}}
	diff := s.planComparisonLocked(syncer.ShareableManifest(syncer.ShareableManifest(remote)))
	if len(diff.Items) != 1 || diff.Items[0].InstallChannel != "winget_manifest" || !eligibleItem(diff.Items[0]) {
		t.Fatal(diff.Items)
	}
	before := diff.Items[0]
	for _, change := range []func(*model.AppEntry){func(a *model.AppEntry) { a.SignerSubject = "Other" }, func(a *model.AppEntry) { a.Publisher = "Other" }, func(a *model.AppEntry) { a.PEProductName = "Other" }} {
		a := *before.RemoteApp
		after := before
		after.RemoteApp = &a
		change(&a)
		if samePlan(before, after) {
			t.Fatal("identity changed after confirmation")
		}
	}
	remote.Apps[0].ExactSignals = []string{"install_channel:winget"}
	d := s.planComparisonLocked(remote)
	if len(d.Items) != 1 || d.Items[0].InstallChannel != "winget" {
		t.Fatal("registered channel changed", d.Items)
	}
}

func TestPeerWinGetRequiresLocalProductBinding(t *testing.T) {
	s := testService(t)
	app := model.AppEntry{AppID: "rar", DisplayName: "WinRAR", Publisher: "win.rar GmbH", PEProductName: "WinRAR", ExeName: "WinRAR.exe", Version: "7.30", InstallKind: model.InstallKindInstaller,
		Source: model.SourceInfo{Kind: "winget", ResolvedBy: "winget_registration", WingetID: "Other.Product"}}
	for _, id := range []string{"Other.Product", "Tencent.QQ.NT", "Obsidian.Obsidian"} {
		app.Source.WingetID = id
		diff := s.planComparisonLocked(model.MachineManifest{OS: "windows", MachineID: "peer", Apps: []model.AppEntry{app}})
		if len(diff.Items) != 1 || eligibleItem(diff.Items[0]) || !strings.Contains(diff.Items[0].InstallBlockedReason, "WinGet") {
			t.Fatal(id, diff.Items)
		}
		row := InstallReviewItem{Channel: "winget", Version: app.Version}
		preparePackage(t.Context(), &row, model.DiffItem{RemoteApp: &app}, "", "")
		if !strings.Contains(row.Reason, "对应关系") {
			t.Fatal("review did not recheck the package identity", row)
		}
	}
	app.Source.HomepageURL = "https://www.win-rar.com/"
	if channel := installChannel(app, true); channel != "website" {
		t.Fatal("expected website fallback", channel)
	}
	app.Source.WingetID = "RARLab.WinRAR"
	app.PEProductName = "Rar helper"
	if confirmedPeerWinGetSource(app) {
		t.Fatal("conflicting PE identity")
	}
}

func TestUnknownRemoteEvidenceDoesNotAuthorizeBinary(t *testing.T) {
	s := testService(t)
	remote := model.MachineManifest{OS: "windows", MachineID: "remote", Apps: []model.AppEntry{
		{AppID: "clue", DisplayName: "Cli", ExeName: "Cli.exe", Version: "1.2.3", Source: model.SourceInfo{Kind: "github_release", ResolvedBy: "go_buildinfo", GitHubRepo: "sample/cli"}},
		{AppID: "noarchive", DisplayName: "Editor", ExeName: "Editor.exe", Version: "3.4.5", InstallKind: model.InstallKindPortable},
	}}
	d := s.planComparisonLocked(remote)
	if len(d.Items) != 2 {
		t.Fatal(d.Items)
	}
	for _, it := range d.Items {
		if it.AppID == "clue" && (it.InstallChannel != "website" || it.RemoteApp.Source.DownloadPageURL != "https://github.com/sample/cli/releases") {
			t.Fatal(it)
		}
		if it.AppID == "noarchive" && (eligibleItem(it) || strings.Contains(it.InstallBlockedReason, "重新配对")) {
			t.Fatal(it)
		}
	}
}

func TestLegacyWebsiteRebuiltAfterPrivateURLStripped(t *testing.T) {
	s := testService(t)
	for _, tt := range []struct{ name, exe, product, publisher, signer, original, expected string }{
		{"日历清单 3.10.173.6416", "desktopcal.exe", "desktopcalx Module", "Xiaowei Cloud, Inc.", "Beijing Xiaowei Cloud Inc.", "https://service.xdiarys.com/api/jump?id=private", "https://www.xdiarys.com/windows-download"},
		{"喜马拉雅听书", "喜马拉雅.exe", "喜马拉雅", "www.ximalaya.com", "上海喜马拉雅科技有限公司", "http://s1.xmcdn.com/last/download/", "https://www.ximalaya.com/download/"},
		{"小黄条", "YYNote.exe", "YYNote", "东莞凯鸿网络科技有限公司", "东莞凯鸿网络科技有限公司", "", "https://www.yynote.cn/#download"},
	} {
		a := model.AppEntry{AppID: "product", DisplayName: tt.name, ExeName: tt.exe, PEProductName: tt.product, Publisher: tt.publisher, SignerSubject: tt.signer, DiscoverySource: "shortcut", InstallKind: model.InstallKindPortable}
		if tt.original != "" {
			a.Source = model.SourceInfo{Kind: "official_web", ResolvedBy: "registry_url", HomepageURL: tt.original}
		}
		d := s.planComparisonLocked(model.MachineManifest{MachineID: "other", OS: "windows", Apps: []model.AppEntry{a}})
		if len(d.Items) != 1 || d.Items[0].InstallChannel != "website" || d.Items[0].RemoteApp.Source.HomepageURL != tt.expected || d.Items[0].RemoteApp.InstallKind != model.InstallKindUnknown {
			t.Errorf("unexpected website or legacy classification for %s: %+v", tt.name, d.Items)
		}
	}
}

func TestCatalogQQRequiresMatchingNTMetadata(t *testing.T) {
	a := model.AppEntry{DisplayName: "QQ", ExeName: "QQ.exe", PEProductName: "QQ", Publisher: "腾讯科技(深圳)有限公司", SignerSubject: "Tencent Technology (Shenzhen) Company Limited", Version: "9.9.20.37625"}
	if p, ok := scanner.WindowsCatalogProduct(a); !ok || p.ID != "Tencent.QQ.NT" {
		t.Fatal(p)
	}
	a.Version = "9.5.3.28008"
	if _, ok := scanner.WindowsCatalogProduct(a); ok {
		t.Fatal("legacy QQ is not QQ NT")
	}
}
