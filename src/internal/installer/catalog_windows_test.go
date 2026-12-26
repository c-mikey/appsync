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
	if _, err := lockVerifiedPackage(file, strings.Repeat("0", 64)); err == nil {
		t.Fatal("accepted modified file")
	}
	f, err := lockVerifiedPackage(file, fmt.Sprintf("%x", sha256.Sum256(body)))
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
