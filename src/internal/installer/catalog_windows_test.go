package installer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/scanner"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (fn catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestCatalogDownloadRetriesInterruptedBodyOnly(t *testing.T) {
	const content = "MZ complete test payload"
	pkg := CatalogPackage{ID: "RARLab.WinRAR", URL: "https://www.rarlab.com/rar/test.exe",
		Name: "test.exe", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(content)))}
	for _, scenario := range []string{"partial", "interrupted-twice", "cancel", "digest", "redirect", "occupied"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			dir := t.TempDir()
			file := filepath.Join(dir, pkg.Name)
			m := NewManager(dir)
			m.state.Tasks = []InstallTask{{}}
			job := installJob{ctx: ctx, manager: m, channel: "winget_manifest"}
			if scenario == "occupied" {
				if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			attempts := 0
			client := &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
				attempts++
				if r.URL.String() != pkg.URL || r.UserAgent() != "AppSync" {
					t.Fatal(r.URL)
				}
				resp := &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(strings.NewReader(content))}
				if attempts == 1 || scenario == "interrupted-twice" {
					switch scenario {
					case "redirect":
						resp.StatusCode = 302
						resp.Header = http.Header{"Location": []string{"https://example.org/wrong.exe"}}
					case "cancel":
						cancel()
					case "digest":
						resp.Body = io.NopCloser(strings.NewReader("wrong file"))
					default:
						resp.Body = io.NopCloser(io.MultiReader(strings.NewReader("MZ partial"), io.LimitReader(brokenCatalogStream{}, 1)))
					}
				}
				return resp, nil
			})}
			err := job.downloadCatalogWithClients(pkg, file, []netutil.NamedClient{{Client: client}})
			want := 1
			if scenario == "partial" || scenario == "interrupted-twice" {
				want = 2
			}
			if attempts != want || (err == nil) != (scenario == "partial") {
				t.Fatal(attempts, err)
			}
			data, _ := os.ReadFile(file)
			if scenario == "partial" && string(data) != content || scenario == "occupied" && string(data) != "original" {
				t.Fatal("wrong file contents")
			}
		})
	}
}

type brokenCatalogStream struct{}

func (brokenCatalogStream) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestCatalogVersionAliasesAndExplicitAlternative(t *testing.T) {
	if v, err := selectCatalogVersion([]string{"26.218.1108.0006", "26.210.1022.0001"}, "26.228.1122.0005", true); v != "" || err != errCatalogOlder {
		t.Fatalf("do not downgrade a newer peer: version %q, error %v", v, err)
	}
	if _, err := selectCatalogVersion(nil, "1.2.3", true); err != errMissingManifest {
		t.Fatalf("missing directory mistaken for an older release: %v", err)
	}
	for _, tc := range []struct {
		versions []string
		want     string
		allow    bool
		result   string
	}{
		{[]string{"1.3", "1.2.3"}, "1.2.3.0", true, "1.2.3"},
		{[]string{"1.2.3.0", "1.3"}, "1.2.3", false, "1.2.3.0"},
		{[]string{"1.2", "1.2.0", "1.3"}, "1.2.0.0", true, ""},
		{[]string{"1.3", "1.21", "1.10"}, "1.2", false, ""},
		{[]string{"1.3", "1.21", "1.10"}, "1.2", true, "1.21"},
		{[]string{"1.2.1", "2.1-rc.1", "../../99.0"}, "2.0", true, ""},
		{[]string{"2.0", "2.0.0"}, "", true, ""},
	} {
		got, err := selectCatalogVersion(tc.versions, tc.want, tc.allow)
		if got != tc.result || (err == nil) != (tc.result != "") {
			t.Errorf("%+v: %q %v", tc, got, err)
		}
	}
}

func TestPythonCatalogRequiresExactBurnFamilyAndNewInstallation(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("x64-only installation route")
	}
	const id = "Python.Python.3.15"
	product, ok := scanner.WindowsCatalogByID(id)
	if !ok || !catalogSignerMatches(id, "Python Software Foundation") {
		t.Fatal("missing verified publisher")
	}
	const manifest = `PackageIdentifier: Python.Python.3.15
PackageVersion: 3.15.3
ManifestType: installer
Installers:
- Architecture: x64
  InstallerType: burn
  Scope: user
  InstallerUrl: https://www.python.org/ftp/python/3.15.3/python-3.15.3-amd64.exe
  InstallerSha256: FE13FF24929B14629D05DF373260205465162C847E940ECD00AFE7A30B182403
  ProductCode: '{6b860fcb-6f76-490d-b2cf-bb6a0bec5aa7}'
  AppsAndFeaturesEntries:
  - UpgradeCode: '{6EA9D647-C064-5462-B172-7CD89592450E}'
`
	reg := CatalogTarget{Entry: "C:/Python/python.exe", Architecture: "amd64", Scope: "user",
		Registration: "HKCU/Uninstall/{282cf187-a021-420e-8c80-5d74141ed8f6}", BundleUpgradeCode: python315UpgradeCode}
	fresh, err := parseCatalog([]byte(manifest), product, "3.15.3", CatalogTarget{})
	if err != nil || fresh.Scope != "" || !fresh.validDownload() || !fresh.MatchesInstallation(reg) {
		t.Fatalf("verified installer was not offered: %+v %v", fresh, err)
	}
	if _, err := parseCatalog([]byte(manifest), product, "3.15.3", reg); err == nil {
		t.Fatal("must not automate an upgrade with user-selectable scope")
	}
	reg.BundleUpgradeCode = tailscaleUpgradeCode
	if fresh.MatchesInstallation(reg) {
		t.Fatal("accepted wrong registration family")
	}
	for _, edit := range [][2]string{{"burn", "exe"}, {"6EA9D647", "9EA9D647"}, {"user", "machine"}, {"python-3.15.3-", "python-3.15.2-"}, {"amd64.exe", "arm64.exe"}, {"www.python.org", "example.com"}} {
		bad := strings.Replace(manifest, edit[0], edit[1], 1)
		if _, err := parseCatalog([]byte(bad), product, "3.15.3", CatalogTarget{}); err == nil {
			t.Fatalf("invalid package accepted after replacing %q", edit[0])
		}
	}
}

func TestVendorPackageScopeAndUpgradeFamily(t *testing.T) {
	const google = "https://storage.googleapis.com/antigravity-public/antigravity-hub/2.42.0-6194469217894400/windows-x64/Antigravity-x64.exe"
	const tailscale = "https://pkgs.tailscale.com/stable/tailscale-setup-full-1.106.6.exe"
	for _, tc := range []struct {
		id, version, typ, scope, url, code, entries, signer string
		target                                              CatalogTarget
		bad                                                 [][2]string
	}{
		{"Google.Antigravity", "2.42.0", "nullsoft", "user", google, antigravityCode, "", "Google LLC",
			CatalogTarget{Entry: "C:/App/Antigravity.exe", Registration: "HKCU/Uninstall/" + antigravityCode, Scope: "user", Architecture: "amd64"},
			[][2]string{{"windows-x64", "windows-arm"}, {"6194469217894400", "untrusted"}, {"2.42.0-", "2.40.0-"}, {"user", "machine"}, {"121a0be4", "12345678"}, {"antigravity-public", "other"}}},
		{"Tailscale.Tailscale", "1.106.6", "burn", "machine", tailscale, "{8F12E4AF-DEB8-4BDA-903A-A650B14BC62D}",
			"  AppsAndFeaturesEntries:\n  - UpgradeCode: '" + tailscaleUpgradeCode + "'\n", "Tailscale Inc.",
			CatalogTarget{Entry: "C:/App/tailscale-ipn.exe", Registration: "HKLM/Uninstall/{AD4872D7-FD95-4DD8-A390-1BE09883198C}", Scope: "machine", Architecture: "amd64", BundleUpgradeCode: tailscaleUpgradeCode},
			[][2]string{{"machine", "user"}, {"97CFFA70", "87CFFA70"}, {"8F12E4AF", "invalid"}, {"stable/", "unstable/"}, {"1.106.6.exe", "1.104.7.exe"}, {"setup-full", "setup"}}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			product, ok := scanner.WindowsCatalogByID(tc.id)
			if !ok || !catalogSignerMatches(tc.id, tc.signer) || catalogSignerMatches(tc.id, tc.signer+" Inc.") {
				t.Fatal("product and signer not bound")
			}
			manifest := fmt.Sprintf("PackageIdentifier: %s\nPackageVersion: %s\nScope: %s\nManifestType: installer\nInstallers:\n- Architecture: x64\n  InstallerType: %s\n  InstallerUrl: %s\n  InstallerSha256: %s\n  ProductCode: '%s'\n%s",
				tc.id, tc.version, tc.scope, tc.typ, tc.url, strings.Repeat("b", 64), tc.code, tc.entries)
			got, err := parseCatalog([]byte(manifest), product, tc.version, tc.target)
			if err != nil || !got.validDownload() || !got.MatchesInstallation(tc.target) || got.URL != tc.url || got.Target != tc.target {
				t.Fatal(got, err)
			}
			if runtime.GOARCH == "amd64" {
				fresh, err := parseCatalog([]byte(manifest), product, tc.version, CatalogTarget{})
				if err != nil || !fresh.validDownload() || !fresh.MatchesInstallation(tc.target) {
					t.Fatal(fresh, err)
				}
			}
			for _, change := range append(tc.bad, [2]string{"Architecture: x64", "Architecture: arm64"}, [2]string{"InstallerType: " + tc.typ, "InstallerType: exe"}, [2]string{"https://", "http://"}) {
				bad := strings.Replace(manifest, change[0], change[1], 1)
				if _, err := parseCatalog([]byte(bad), product, tc.version, tc.target); err == nil {
					t.Errorf("accepted %v", change)
				}
			}
			for _, change := range []func(*CatalogPackage){
				func(p *CatalogPackage) { p.Scope = "" },
				func(p *CatalogPackage) { p.Name = "renamed.exe" },
				func(p *CatalogPackage) { p.Version = "5.0.1" },
				func(p *CatalogPackage) { p.Architecture = "unknown" },
				func(p *CatalogPackage) { p.ID = strings.ToLower(p.ID) },
			} {
				bad := got
				change(&bad)
				if bad.validDownload() {
					t.Error("download allowed after change", bad)
				}
			}
			switched := tc.target
			switched.Registration = filepath.Join(filepath.Dir(switched.Registration), "{8F12E4AF-DEB8-4BDA-903A-A650B14BC62D}")
			if got.MatchesInstallation(switched) != (tc.id == "Tailscale.Tailscale") {
				t.Error("bad upgrade family decision")
			}
			switched.BundleUpgradeCode = "{97CFFA70-7F18-4B2D-A038-285B45D0B4D1}"
			if got.MatchesInstallation(switched) {
				t.Error("accepted a different upgrade family")
			}
			for _, change := range []func(*CatalogTarget){
				func(t *CatalogTarget) { t.Entry = "C:/Other/" + filepath.Base(t.Entry) },
				func(t *CatalogTarget) { t.Scope = "" },
				func(t *CatalogTarget) { t.Architecture = "386" },
				func(t *CatalogTarget) { t.Registration = "another/" + filepath.Base(t.Registration) },
			} {
				other := tc.target
				change(&other)
				if got.MatchesInstallation(other) {
					t.Error("accepted different target", other)
				}
			}
		})
	}
}

func TestOfficialTIMIsPinnedAndOnlyForNewInstalls(t *testing.T) {
	app := model.AppEntry{DisplayName: "TIM", Publisher: "Tencent", PEProductName: "TIM", ExeName: "QQScLauncher.exe", Version: "3.4.3.22064"}
	scanner.ApplyProductCatalog(&app)
	if app.Source.WingetID != "Tencent.TIM" || app.Source.HomepageURL != "https://tim.qq.com/download.html" {
		t.Fatal("missing official download page")
	}
	if runtime.GOARCH != "386" && runtime.GOARCH != "amd64" {
		if _, err := PreflightCatalog(t.Context(), app, app.Version, true, CatalogTarget{}); err == nil {
			t.Fatal("unknown architecture accepted")
		}
		return
	}
	pkg, err := PreflightCatalog(t.Context(), app, app.Version, true, CatalogTarget{})
	if err != nil || pkg != officialTIMPackage() || !pkg.validDownload() {
		t.Fatal("missing pinned alternative", err)
	}
	confirmed, err := PreflightCatalog(t.Context(), app, pkg.Version, false, CatalogTarget{})
	if err != nil || confirmed != pkg {
		t.Fatal("confirmed package could not be revalidated")
	}
	for _, v := range []string{"", "invalid", "4.0.0", "3.4.3.22064"} {
		if _, err := PreflightCatalog(t.Context(), app, v, false, CatalogTarget{}); err == nil {
			t.Fatal("unapproved version", v)
		}
	}
	if _, err := PreflightCatalog(t.Context(), app, "4.0.0", true, CatalogTarget{}); err == nil {
		t.Fatal("offered downgrade")
	}
	if _, err := PreflightCatalog(t.Context(), app, pkg.Version, true, CatalogTarget{Entry: "original"}); err == nil {
		t.Fatal("offered an in-place update")
	}
	for _, change := range []func(*CatalogPackage){
		func(p *CatalogPackage) { p.URL = strings.Replace(p.URL, "TIM3.5.1/", "other/", 1) },
		func(p *CatalogPackage) { p.Digest = strings.Repeat("0", 64) },
		func(p *CatalogPackage) { p.Version = "4.0.0" },
	} {
		bad := pkg
		change(&bad)
		if bad.validDownload() {
			t.Fatal("accepted changes to the pinned package")
		}
	}
}

func TestObservedCatalogSignersStayProductSpecific(t *testing.T) {
	for id, signer := range map[string]string{
		"Alibaba.Quark":      "ALIBABA (CHINA) NETWORK TECHNOLOGY CO.,LTD.",
		"Tencent.DeskGo":     "Tencent Technology (Shenzhen) Company Limited",
		"NetEase.CloudMusic": "NetEase (Hangzhou) Network Co., Ltd",
		"ByteDance.Feishu":   "Beijing Feishu Technology Co.,Ltd.",
		"ByteDance.Douyin":   "Douyin Vision Co., Ltd.",
		"Tencent.TIM":        "Tencent Technology (Shenzhen) Company Limited",
	} {
		if !catalogSignerMatches(id, signer) || catalogSignerMatches(id, signer+" LLC") || catalogSignerMatches("RARLab.WinRAR", signer) {
			t.Fatal("expected exact signed publisher", id)
		}
	}
}

func TestQuarkInstallerRequiresCurrentUserAndExactPackage(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("x64 only")
	}
	product, ok := scanner.WindowsCatalogByID("Alibaba.Quark")
	if !ok {
		t.Fatal("missing product")
	}
	manifest := "PackageIdentifier: Alibaba.Quark\nPackageVersion: 7.5.2.1067\nInstallerType: inno\nManifestType: installer\nInstallers:\n- Architecture: x64\n  Scope: user\n  InstallerUrl: https://umcdn.quark.cn/download/37212/quarkpc/pcquark@homepage_oficial/QuarkPC_V7.5.2.1067_pc_pf30002_(zh-cn)_release_(Build3300784-1000-x64).exe\n  InstallerSha256: " + strings.Repeat("a", 64) + "\n  InstallerSwitches:\n    Custom: /CURRENTUSER\n"
	got, err := parseCatalog([]byte(manifest), product, "7.5.2.1067", CatalogTarget{})
	if err != nil || got.Scope != "user" || !got.validDownload() {
		t.Fatal(got, err)
	}
	for _, change := range [][2]string{{"CURRENTUSER", "ALLUSERS"}, {"Scope: user", "Scope: machine"}, {"QuarkPC_V7", "QuarkPC_V6"}, {"(zh-cn)", "%28zh-cn%29"}, {"homepage_oficial/", "homepage_oficial/other/"}} {
		if _, err := parseCatalog([]byte(strings.ReplaceAll(manifest, change[0], change[1])), product, "7.5.2.1067", CatalogTarget{}); err == nil {
			t.Fatal("invalid manifest accepted", change)
		}
	}
	if catalogSignerMatches("Alibaba.Quark", "ALIBABA (CHINA) NETWORK TECHNOLOGY CO.") {
		t.Fatal("abbreviated name accepted on downloaded package")
	}
}

func TestCatalogInstallScopeArchitectureAndURL(t *testing.T) {
	product, ok := scanner.WindowsCatalogByID("RARLab.WinRAR")
	if !ok {
		t.Fatal("missing product")
	}
	header := "PackageIdentifier: RARLab.WinRAR\nPackageVersion: 7.30.0\nInstallerType: exe\nManifestType: installer\nInstallers:\n"
	pkg := func(arch, scope, name string) string {
		return fmt.Sprintf("- Architecture: %s\n  Scope: %s\n  InstallerUrl: https://www.rarlab.com/rar/%s.exe\n  InstallerSha256: %s\n", arch, scope, name, strings.Repeat("a", 64))
	}
	target := CatalogTarget{Entry: "original", Registration: "machine record", Architecture: "amd64", Scope: "machine"}
	machine := pkg("x64", "machine", "winrar-all")
	other := pkg("x64", "user", "winrar-current") + pkg("x86", "machine", "winrar-legacy")
	got, err := parseCatalog([]byte(header+other+machine), product, "7.30.0", target)
	if err != nil || got.Name != "winrar-all.exe" || got.Target != target || !got.validDownload() {
		t.Fatalf("%+v %v", got, err)
	}
	req, err := catalogDownloadRequest(t.Context(), got)
	if err != nil || req.UserAgent() != "AppSync" || req.URL.String() != got.URL || req.Header.Get("Range") != "" {
		t.Fatal("vendor download must identify AppSync and request the complete verified file", err)
	}
	target32 := target
	target32.Architecture = "386"
	got, err = parseCatalog([]byte(header+other+machine), product, "7.30.0", target32)
	if err != nil || got.Name != "winrar-legacy.exe" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, invalid := range []string{header + other, header + machine + machine, header + pkg("x64", "", "unknown"), header + machine + "---\nextra: document", strings.Replace(header+machine, "7.30.0", "7.31.0", 1), strings.Replace(header+machine, "RARLab.WinRAR", "Other.Id", 1), strings.Replace(header+machine, strings.Repeat("a", 64), "abc", 1)} {
		if _, err = parseCatalog([]byte(invalid), product, "7.30.0", target); err == nil {
			t.Fatal("accepted incompatible or ambiguous manifest", invalid)
		}
	}
	for _, bad := range []string{"http://www.rarlab.com/rar/a.exe", "https://www.rarlab.com.example.org/rar/a.exe", "https://www.rarlab.com/rar/../a.exe", "https://www.rarlab.com/rar/%2e%2e/a.exe", "https://www.rarlab.com/rar/a.exe?redirect=1", "https://user@www.rarlab.com/rar/a.exe", "https://www.rarlab.com/other/a.exe", "https://www.rarlab.com/rar/a.zip"} {
		if _, ok := catalogURL(product, bad); ok {
			t.Error("accepted", bad)
		}
		got.URL = bad
		if _, err := catalogDownloadRequest(t.Context(), got); err == nil {
			t.Fatal("untrusted URL reached download")
		}
		if got.validDownload() {
			t.Fatal("accepted changed address", bad)
		}
	}
}

func TestCatalogLocalInstallationEvidence(t *testing.T) {
	if scopeSpecificInstaller("Microsoft.VisualStudioCode", "inno", "machine", "VSCodeUserSetup-x64-1.exe") ||
		scopeSpecificInstaller("Microsoft.OneDrive", "exe", "machine", "OneDriveSetup.exe") ||
		!scopeSpecificInstaller("Microsoft.VisualStudioCode", "inno", "machine", "VSCodeSetup-x64-1.exe") {
		t.Fatal("accepted installer requiring an unverified scope override")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for hive, scope := range map[string]string{"HKCU": "user", "HKLM": "machine", "HKCR": ""} {
		meta := scanner.LocalAppMeta{InstallKind: model.InstallKindInstaller, RawExePath: exe, RegKeyPath: hive + "\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\Example"}
		target, err := InstalledCatalogTarget(meta)
		if scope == "" {
			if err == nil {
				t.Fatal("accepted unknown hive")
			}
			continue
		}
		if err != nil || target.Architecture != runtime.GOARCH || target.Scope != scope || target.Entry != exe || target.Registration != meta.RegKeyPath {
			t.Fatal(target, err)
		}
		meta.Manual = true
		if _, err = InstalledCatalogTarget(meta); err == nil {
			t.Fatal("manual entry accepted as update target")
		}
	}
}

func TestVerifiedPackageLockedUntilLaunch(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sample.exe")
	body := []byte("only test data")
	if err := os.WriteFile(file, body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := lockVerifiedPackage(t.Context(), file, strings.Repeat("0", 64)); err == nil {
		t.Fatal("accepted modified file")
	}
	f, err := lockVerifiedPackage(t.Context(), file, fmt.Sprintf("%x", sha256.Sum256(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.WriteFile(file, []byte("modified"), 0600); err == nil {
		t.Fatal("file could be overwritten")
	}
	if err := os.Rename(file, file+".other"); err == nil {
		t.Fatal("file could be replaced")
	}
	if _, err := verifiedSigner(t.Context(), file); err == nil {
		t.Fatal("unsigned file verified")
	}
	if !catalogSignerMatches("RARLab.WinRAR", "win.rar GmbH") || catalogSignerMatches("RARLab.WinRAR", "Logitech Inc") || catalogSignerMatches("unknown", "Microsoft Corporation") {
		t.Fatal("signer not bound to product")
	}
	if !catalogSignerMatches("NetEase.CloudMusic", "NetEase (Hangzhou) Network Co., Ltd") || catalogSignerMatches("NetEase.CloudMusic", "NetEase") {
		t.Fatal("expected the exact publisher of the verified Cloud Music Windows installer")
	}
}

func TestGitWindowsRegistrationRoundTrip(t *testing.T) {
	for tag, want := range map[string]string{"v2.56.1.windows.2": "2.56.1.2", "v2.55.0.windows.1": "2.55.0", "v2.56.1.windows.0": "", "v2.56.1-rc.1": "", "v2.56.1.windows.2/other": ""} {
		if got := GitWindowsVersion(tag); got != want {
			t.Errorf("%s: %s", tag, got)
		}
		if want == "" {
			continue
		}
		j := installJob{app: model.AppEntry{Source: model.SourceInfo{GitHubRepo: "git-for-windows/git"}}, version: want, githubPackage: GitHubPackage{Version: tag}}
		if !j.matchesGitHubPackageVersion() {
			t.Fatalf("self-rejected %s", tag)
		}
		j.version = "2.1.1"
		if j.matchesGitHubPackageVersion() {
			t.Fatal("accepted different build")
		}
	}
}

func TestSignedDesktopManifestRequiresExactVendorPackage(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("these installers are only available on Windows x64")
	}
	const tencent = "Tencent Technology (Shenzhen) Company Limited"
	for _, row := range []struct {
		id, v, code, entry, typ, scope, custom, url, change string
		signed                                              signedWindowsFile
	}{
		{"Tencent.WorkBuddy", "5.12.3", workBuddyCode, "WorkBuddy.exe", "nullsoft", "user", "/currentuser", "https://download.codebuddy.cn/workbuddy/saas/win32-x64-user/WorkBuddy-win32-x64-user-5.12.3.45538627-ecf7b820.exe", "ecf7b820",
			signedWindowsFile{Signer: tencent, Company: tencent, Product: "WorkBuddy"}},
		{"Tencent.ima-copilot", "2.7.0.5512", imaCode, "ima.copilot.exe", "exe", "", "", "https://app-dl.ima.qq.com/win_channel/ima.copilot_win_x64_1018_2.7.0_5512.exe", "1018",
			signedWindowsFile{Signer: tencent, Company: "Tencent", Product: "ima installer", Original: "ima_installer.exe"}},
		{"ByteDance.JianyingPro", "11.8.0.14778", jianyingCode, "JianyingPro.exe", "exe", "user", "", "https://lf3-package.vlabstatic.com/obj/faceu-packages/Jianying_11_8_0_14778_jianyingpro_0_creatortool.exe", "_creatortool",
			signedWindowsFile{Signer: "深圳市脸萌科技有限公司", Company: "ByteDance", Original: "JianyingPro"}},
	} {
		t.Run(row.id, func(t *testing.T) {
			product, ok := scanner.WindowsCatalogByID(row.id)
			if !ok || !catalogSignerMatches(row.id, row.signed.Signer) || catalogSignerMatches(row.id, "Unrelated publisher") {
				t.Fatal("unexpected vendor")
			}
			manifest := fmt.Sprintf(`PackageIdentifier: %s
PackageVersion: %s
ManifestType: installer
InstallerType: %s
ProductCode: %s
Installers:
- Architecture: x64
  Scope: '%s'
  InstallerSwitches:
    Custom: '%s'
    Silent: /quiet
  InstallerUrl: %s
  InstallerSha256: %s
`, row.id, row.v, row.typ, row.code, row.scope, row.custom, row.url, strings.Repeat("a", 64))
			pkg, err := parseCatalog([]byte(manifest), product, row.v, CatalogTarget{})
			target := CatalogTarget{Entry: "C:/App/" + row.entry, Registration: "HKCU/Uninstall/" + row.code, Architecture: "amd64", Scope: "user"}
			if err != nil || !pkg.validDownload() || !pkg.MatchesInstallation(target) || pkg.URL != row.url {
				t.Fatalf("installer: %+v %v", pkg, err)
			}
			if (pkg.Scope == "user") != (row.id == "ByteDance.JianyingPro") {
				t.Fatal("wrong interactive scope")
			}
			if _, err := parseCatalog([]byte(manifest), product, row.v, target); (err == nil) != (row.id == "ByteDance.JianyingPro") {
				t.Fatal("wrong upgrade route", err)
			}
			for _, bad := range []string{
				strings.Replace(manifest, "x64", "x86", 1), strings.Replace(manifest, product.Host, "example.com", 1),
				strings.Replace(manifest, "ProductCode: "+row.code, "ProductCode: other", 1),
				strings.Replace(manifest, row.change, "other", 1), strings.Replace(manifest, "Scope: '"+row.scope+"'", "Scope: 'machine'", 1),
				strings.Replace(manifest, row.url, row.url+"?override=1", 1),
			} {
				if _, err := parseCatalog([]byte(bad), product, row.v, CatalogTarget{}); err == nil {
					t.Fatal("accepted mismatched manifest", bad)
				}
			}
			altered := pkg
			altered.Version = row.v + "1"
			target.Registration += ".other"
			if altered.validDownload() || pkg.MatchesInstallation(target) {
				t.Fatal("stale version or wrong product code accepted")
			}
			identity := row.signed
			identity.FileVersion, identity.ProductVersion = row.v, row.v
			if !matchesDesktopInstaller(pkg, identity) {
				t.Fatal("expected installer metadata rejected")
			}
			other := identity
			other.Company = "Another company"
			if matchesDesktopInstaller(pkg, other) {
				t.Fatal("wrong company accepted")
			}
			identity.ProductVersion += "1"
			if matchesDesktopInstaller(pkg, identity) {
				t.Fatal("wrong installer version accepted")
			}
		})
	}
}

func TestLargeInstallerSignatureBudgetAndCancellation(t *testing.T) {
	if signatureTimeout(1<<30) <= signatureTimeout(1<<20) || signatureTimeout(maxDownloadSize*2) != signatureTimeout(maxDownloadSize) {
		t.Fatal("large packages require a bounded, size-aware verification timeout")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := verifiedWindowsFile(ctx, "missing.exe"); err != context.Canceled {
		t.Fatal("cancelled check tried to open a file", err)
	}
}
