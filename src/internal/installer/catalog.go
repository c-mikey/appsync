//go:build windows || darwin

package installer

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
	"gopkg.in/yaml.v3"
)

// CatalogPackage is bound to the confirmation, not supplied by a peer or
// webview. Never interpret switches, commands, scripts or URLs from the peer.
type CatalogPackage struct {
	ID, Version, Name, URL, Digest, Architecture, Scope, Locale string
	Target                                                      CatalogTarget
}

// Only local metadata may determine the target of an in-place update.
// Empty Target denotes a new installation. Never send this struct to peers.
type CatalogTarget struct {
	Entry, Registration, Scope, Architecture string
	BundleUpgradeCode                        string
}

// The community manifest for TIM 3.4.8 points to a removed installer. This
// exact replacement was checked against https://tim.qq.com/download.html,
// its Windows release metadata, PE version and Tencent's Authenticode signer.
// Never substitute a URL or hash sent by a peer or fetched from the live page.
func officialTIMPackage() CatalogPackage {
	return CatalogPackage{
		ID: "Tencent.TIM", Version: "3.5.1.22172", Name: "TIM3.5.1.22172.exe",
		URL:          "https://qqdl.gtimg.cn/qqfile/qq/TIM/TIM3.5.1/TIM3.5.1.22172.exe",
		Digest:       "ec92e21b4b7bdb78979409d21df9aafe4cebf976b27961cc456b6dfd31908567",
		Architecture: "x86", Locale: "zh-CN",
	}
}

func InstalledCatalogTarget(local scanner.LocalAppMeta) (CatalogTarget, error) {
	var target CatalogTarget
	if !filepath.IsAbs(local.RawExePath) || local.InstallKind != model.InstallKindInstaller || local.Manual {
		return target, errors.New("无法核实原安装的程序入口，请从官网更新")
	}
	hive, sub, _ := strings.Cut(local.RegKeyPath, "\\")
	switch strings.ToUpper(hive) {
	case "HKCU":
		target.Scope = "user"
	case "HKLM":
		target.Scope = "machine"
	}
	if target.Scope == "" || !strings.Contains(strings.ToLower(sub), "\\currentversion\\uninstall\\") {
		return CatalogTarget{}, errors.New("无法核实原安装的用户范围，请从官网更新")
	}
	f, err := pe.Open(local.RawExePath)
	if err == nil {
		defer f.Close()
		switch f.Machine {
		case pe.IMAGE_FILE_MACHINE_I386:
			target.Architecture = "386"
		case pe.IMAGE_FILE_MACHINE_AMD64:
			target.Architecture = "amd64"
		case pe.IMAGE_FILE_MACHINE_ARM64:
			target.Architecture = "arm64"
		}
	}
	if target.Architecture == "" {
		return CatalogTarget{}, errors.New("无法核实原程序架构，请从官网更新")
	}
	target.Entry, target.Registration = local.RawExePath, local.RegKeyPath
	target.BundleUpgradeCode = local.BundleUpgradeCode
	return target, nil
}

const workBuddyCode = "BFD312E9-1019-4F57-9F44-F86246833B50"
const imaCode = "ima.copilot"
const jianyingCode = "JianyingPro"
const antigravityCode = "121a0be4-63bd-531e-acf8-fc3924c7e984"
const tailscaleUpgradeCode = "{97CFFA70-7F18-4B2D-A038-285B45D0B4D0}"
const python315UpgradeCode = "{6EA9D647-C064-5462-B172-7CD89592450E}"

var bundleID = regexp.MustCompile(`(?i)^\{[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\}$`)

func matchesRegistration(id string, t CatalogTarget) bool {
	switch id {
	case "Tencent.WorkBuddy", "Tencent.ima-copilot", "ByteDance.JianyingPro":
		if t.Architecture != "amd64" || (t.Scope != "user" && t.Scope != "machine") {
			return false
		}
		name, key := filepath.Base(t.Entry), filepath.Base(t.Registration)
		switch id {
		case "Tencent.WorkBuddy":
			return strings.EqualFold(name, "WorkBuddy.exe") && strings.EqualFold(key, workBuddyCode)
		case "Tencent.ima-copilot":
			return t.Scope == "user" && strings.EqualFold(name, "ima.copilot.exe") && strings.EqualFold(key, imaCode)
		default:
			return t.Scope == "user" && strings.EqualFold(name, "JianyingPro.exe") && strings.EqualFold(key, jianyingCode)
		}
	case "Python.Python.3.15":
		return (t.Scope == "user" || t.Scope == "machine") && t.Architecture == "amd64" && strings.EqualFold(filepath.Base(t.Entry), "python.exe") &&
			bundleID.MatchString(filepath.Base(t.Registration)) && strings.EqualFold(t.BundleUpgradeCode, python315UpgradeCode)
	case "Google.Antigravity":
		return t.Scope == "user" && strings.EqualFold(filepath.Base(t.Entry), "Antigravity.exe") &&
			strings.EqualFold(filepath.Base(t.Registration), antigravityCode)
	case "Tailscale.Tailscale":
		return t.Scope == "machine" && strings.EqualFold(filepath.Base(t.Entry), "tailscale-ipn.exe") &&
			bundleID.MatchString(filepath.Base(t.Registration)) && strings.EqualFold(t.BundleUpgradeCode, tailscaleUpgradeCode)
	}
	return true
}

// MatchesInstallation is only for post-install verification. A Burn bundle
// registers a fresh GUID on upgrade. Before launch the original registration
// must still match the reviewed target exactly, even for Burn.
func (pkg CatalogPackage) MatchesInstallation(t CatalogTarget) bool {
	if !matchesRegistration(pkg.ID, t) || (pkg.Scope != "" && pkg.Scope != t.Scope) ||
		map[string]string{"amd64": "x64", "386": "x86", "arm64": "arm64"}[t.Architecture] != pkg.Architecture {
		return false
	}
	if pkg.Target == (CatalogTarget{}) {
		return true
	}
	if pkg.ID == "Tailscale.Tailscale" && matchesRegistration(pkg.ID, pkg.Target) &&
		strings.EqualFold(filepath.Dir(pkg.Target.Registration), filepath.Dir(t.Registration)) {
		t.Registration = pkg.Target.Registration
	}
	return t == pkg.Target
}

var numericCatalogVersion = regexp.MustCompile(`^[0-9]{1,10}(?:\.[0-9]{1,10}){1,4}$`)
var errMissingManifest = errors.New("WinGet 目录中没有该版本")
var errCatalogOlder = errors.New("下载目录里只有更早的版本。为避免降级，已停止安装。请到官网核对可用版本。")

func catalogPath(product scanner.WindowsProduct) string {
	return "manifests/" + strings.ToLower(product.ID[:1]) + "/" + strings.ReplaceAll(product.ID, ".", "/")
}

const catalogAPI = "https://api.github.com/repos/microsoft/winget-pkgs/contents/"
const catalogRaw = "https://raw.githubusercontent.com/microsoft/winget-pkgs/master/"

// Both endpoints return content from exactly the same repository and ref.
// A network failure never authorizes a different version or download host.
func readCatalog(ctx context.Context, name string, manifest bool) ([]byte, error) {
	addresses := []string{catalogAPI + name + "?ref=master"}
	if manifest {
		addresses = append([]string{catalogRaw + name}, addresses...)
	}
	var status int
	for _, candidate := range netutil.AttemptClients(5 * time.Second) {
		client := *candidate.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		for _, address := range addresses {
			if ctx.Err() != nil {
				return nil, errors.New("查询 WinGet 公开目录超时，请重试")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", "AppSync")
			if manifest && strings.HasPrefix(address, catalogAPI) {
				req.Header.Set("Accept", "application/vnd.github.raw+json")
			}
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				if resp.StatusCode == http.StatusNotFound {
					return nil, errMissingManifest
				}
				status = resp.StatusCode
				continue
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			resp.Body.Close()
			if err != nil {
				continue
			}
			if len(data) >= 2<<20 {
				return nil, errors.New("目录响应过大")
			}
			return data, nil
		}
	}
	if status != 0 {
		return nil, fmt.Errorf("WinGet 目录查询失败 (HTTP %d)", status)
	}
	return nil, errors.New("无法连接 WinGet 公开目录，请稍后重试")
}

func catalogVersions(ctx context.Context, product scanner.WindowsProduct) ([]string, error) {
	data, err := readCatalog(ctx, catalogPath(product), false)
	if err != nil {
		return nil, err
	}
	var entries []struct{ Name, Type string }
	if json.Unmarshal(data, &entries) != nil || len(entries) >= 1000 {
		return nil, errors.New("无法确认完整版本列表")
	}
	var versions []string
	for _, entry := range entries {
		if product.ID == "Python.Python.3.15" && !scanner.Python315Release(entry.Name) ||
			desktopCatalogID(product.ID) && !scanner.DesktopCatalogRelease(product.ID, entry.Name) {
			continue
		}
		if entry.Type == "dir" && numericCatalogVersion.MatchString(entry.Name) {
			versions = append(versions, entry.Name)
		}
	}
	if len(versions) == 0 {
		return nil, errMissingManifest
	}
	return versions, nil
}

func selectCatalogVersion(versions []string, want string, allowNewer bool) (string, error) {
	var alias, latest string
	ambiguous, older, uncertain := false, false, false
	for _, v := range versions {
		if !numericCatalogVersion.MatchString(v) {
			continue
		}
		if want != "" {
			order, known := syncer.CompareAppVersions(v, want)
			if !known {
				uncertain = true
				continue
			}
			if order < 0 {
				older = true
				continue
			}
			if order == 0 {
				if alias != "" && v != alias {
					return "", errors.New("目录包含多个等价版本，请从官网核对")
				}
				alias = v
				continue
			}
		}
		if n, ok := syncer.CompareAppVersions(v, latest); latest == "" || ok && n > 0 {
			latest, ambiguous = v, false
		} else if ok && n == 0 && v != latest {
			ambiguous = true
		}
	}
	if alias != "" {
		return alias, nil
	}
	if latest == "" && older && !uncertain && allowNewer {
		return "", errCatalogOlder
	}
	if latest == "" || !allowNewer {
		return "", errMissingManifest
	}
	if ambiguous {
		return "", errors.New("目录的最新版本不唯一，请从官网核对")
	}
	return latest, nil
}

func LatestCatalogVersion(ctx context.Context, app model.AppEntry, local scanner.LocalAppMeta) (string, error) {
	product, ok := scanner.WindowsCatalogProduct(app)
	if !ok || product.ID != app.Source.WingetID || app.Source.ResolvedBy != "product_catalog" {
		return "", errors.New("无法核实软件和目录包的对应关系")
	}
	if product.ID == "Tencent.TIM" {
		return "", errors.New("TIM 仅支持新装，请在软件内检查更新")
	}
	versions, err := catalogVersions(ctx, product)
	if err != nil {
		return "", err
	}
	latest, err := selectCatalogVersion(versions, "", true)
	if err != nil {
		return "", err
	}
	if n, ok := syncer.CompareAppVersions(latest, app.Version); ok && n > 0 {
		target, err := InstalledCatalogTarget(local)
		if err != nil {
			return "", err
		}
		// Some interactive installers choose the scope at runtime. They
		// support checking for releases, but not a forced in-place update.
		if product.ID == "Python.Python.3.15" || product.ID == "Tencent.WorkBuddy" || product.ID == "Tencent.ima-copilot" {
			if !matchesRegistration(product.ID, target) {
				return "", errors.New("无法核对原安装，请在软件内或官网查看更新")
			}
			target = CatalogTarget{}
		}
		pkg, err := resolveCatalog(ctx, product, latest, target)
		if err != nil {
			return "", err
		}
		if err = CheckCatalogDownload(ctx, pkg); err != nil {
			return "", err
		}
	}
	return latest, nil
}

type manifestFields struct {
	Type        string `yaml:"InstallerType"`
	Scope       string `yaml:"Scope"`
	Locale      string `yaml:"InstallerLocale"`
	ProductCode string `yaml:"ProductCode"`
}
type catalogManifest struct {
	manifestFields `yaml:",inline"`
	ID             string `yaml:"PackageIdentifier"`
	Version        string `yaml:"PackageVersion"`
	TypeOfManifest string `yaml:"ManifestType"`
	Installers     []struct {
		manifestFields `yaml:",inline"`
		Arch           string `yaml:"Architecture"`
		URL            string `yaml:"InstallerUrl"`
		SHA            string `yaml:"InstallerSha256"`
		Entries        []struct {
			UpgradeCode string `yaml:"UpgradeCode"`
		} `yaml:"AppsAndFeaturesEntries"`
		Switches struct {
			Custom string `yaml:"Custom"`
		} `yaml:"InstallerSwitches"`
	} `yaml:"Installers"`
}

func parseCatalog(data []byte, product scanner.WindowsProduct, version string, target CatalogTarget) (CatalogPackage, error) {
	arch := runtime.GOARCH
	if target != (CatalogTarget{}) {
		if target.Entry == "" || target.Registration == "" || (target.Scope != "machine" && target.Scope != "user") || !matchesRegistration(product.ID, target) {
			return CatalogPackage{}, errors.New("更新目标信息不完整")
		}
		arch = target.Architecture
	}
	var manifest catalogManifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if len(data) > 256<<10 || dec.Decode(&manifest) != nil || dec.Decode(new(any)) != io.EOF || manifest.ID != product.ID || manifest.Version != version || manifest.TypeOfManifest != "installer" {
		return CatalogPackage{}, errors.New("安装清单与核对的软件或版本不符")
	}
	bestScore, ambiguous := -1, false
	var best CatalogPackage
	for _, it := range manifest.Installers {
		score := 0
		switch {
		case (arch == "amd64" && it.Arch == "x64") || (arch == "arm64" && it.Arch == "arm64") || (arch == "386" && it.Arch == "x86"):
			score = 100
		case target.Entry == "" && arch == "amd64" && it.Arch == "x86":
			score = 10
		default:
			continue
		}
		typ, scope, locale := it.Type, it.Scope, it.Locale
		if typ == "" {
			typ = manifest.Type
		}
		if scope == "" {
			scope = manifest.Scope
		}
		if locale == "" {
			locale = manifest.Locale
		}
		switch typ {
		case "exe", "inno", "nullsoft":
		case "burn":
			if product.ID != "Tailscale.Tailscale" && product.ID != "Python.Python.3.15" {
				continue
			}
		default:
			continue
		}
		if target.Entry != "" && scope != target.Scope {
			continue
		}
		switch scope {
		case "user":
			score += 2
		case "machine", "":
		default:
			continue
		}
		switch locale {
		case "zh-CN", "zh-Hans":
			score += 4
		case "":
			score += 3
		case "en", "en-US":
		default:
			continue
		}
		u, ok := catalogURL(product, it.URL)
		if !ok || netutil.SHA256Hex(it.SHA) == "" {
			continue
		}
		code := it.ProductCode
		if code == "" {
			code = manifest.ProductCode
		}
		switch product.ID {
		case "Tencent.WorkBuddy", "Tencent.ima-copilot", "ByteDance.JianyingPro":
			if arch != "amd64" || it.Arch != "x64" || !desktopCatalogAsset(product, u.Path, version) {
				continue
			}
			switch product.ID {
			case "Tencent.WorkBuddy":
				// Both manifest rows use one installer. Do not pass its
				// unattended flags or promise a scope it may not use.
				if target.Entry != "" || typ != "nullsoft" || scope != "user" || it.Switches.Custom != "/currentuser" || !strings.EqualFold(code, workBuddyCode) {
					continue
				}
				scope = ""
			case "Tencent.ima-copilot":
				if target.Entry != "" || typ != "exe" || scope != "" || code != imaCode {
					continue
				}
			case "ByteDance.JianyingPro":
				if typ != "exe" || scope != "user" || code != jianyingCode {
					continue
				}
			}
		case "Python.Python.3.15":
			// Use the x64 user row to identify the interactive setup only.
			// Do not inherit PATH, scope or silent options from WinGet.
			if target.Entry != "" || typ != "burn" || scope != "user" || arch != "amd64" || it.Arch != "x64" ||
				!bundleID.MatchString(code) || len(it.Entries) != 1 || !strings.EqualFold(it.Entries[0].UpgradeCode, python315UpgradeCode) ||
				!python315Asset(product, u.Path, version) {
				continue
			}
			scope = ""
		case "Google.Antigravity":
			if typ != "nullsoft" || scope != "user" || !strings.EqualFold(code, antigravityCode) ||
				!antigravityAsset(product, u.Path, version, it.Arch) {
				continue
			}
		case "Tailscale.Tailscale":
			if typ != "burn" || scope != "machine" || !bundleID.MatchString(code) || len(it.Entries) != 1 ||
				!strings.EqualFold(it.Entries[0].UpgradeCode, tailscaleUpgradeCode) || score < 100 ||
				u.Path != product.PathPrefix+"tailscale-setup-full-"+version+".exe" {
				continue
			}
		}
		// The same Quark installer serves both scopes. Only its interactive,
		// current-user install is supported. Never execute manifest switches.
		if product.ID == "Alibaba.Quark" && (target.Entry != "" || typ != "inno" || scope != "user" ||
			it.Arch != "x64" || it.Switches.Custom != "/CURRENTUSER" ||
			!strings.HasPrefix(path.Base(u.Path), "QuarkPC_V"+version+"_")) {
			continue
		}
		if product.ID == "Tencent.DeskGo" && (target.Entry != "" || typ != "exe" || scope != "machine" ||
			it.Arch != "x64" || !strings.HasPrefix(path.Base(u.Path), "DeskGo_"+strings.ReplaceAll(version, ".", "_")+"_full_")) {
			continue
		}
		if target.Entry != "" && !scopeSpecificInstaller(product.ID, typ, scope, path.Base(u.Path)) {
			continue
		}
		if score == bestScore {
			ambiguous = true
		}
		if score > bestScore {
			ambiguous = false
			bestScore = score
			best = CatalogPackage{product.ID, version, path.Base(u.Path), it.URL, netutil.SHA256Hex(it.SHA), it.Arch, scope, locale, target}
		}
	}
	if bestScore < 0 && target.Entry != "" {
		return CatalogPackage{}, errors.New("没有与原安装范围和架构匹配的安装包，请从官网更新")
	}
	if bestScore < 0 || ambiguous {
		return CatalogPackage{}, errors.New("目录没有唯一匹配的厂商安装包，请核对官网")
	}
	return best, nil
}

func desktopCatalogID(id string) bool {
	return id == "Tencent.WorkBuddy" || id == "Tencent.ima-copilot" || id == "ByteDance.JianyingPro"
}

var workBuddyBuild = regexp.MustCompile(`^[0-9]{8}-[0-9a-f]{8}\.exe$`)

func desktopCatalogAsset(product scanner.WindowsProduct, file, version string) bool {
	if !scanner.DesktopCatalogRelease(product.ID, version) {
		return false
	}
	switch product.ID {
	case "Tencent.WorkBuddy":
		build, ok := strings.CutPrefix(file, product.PathPrefix+"WorkBuddy-win32-x64-user-"+version+".")
		return ok && workBuddyBuild.MatchString(build)
	case "Tencent.ima-copilot":
		i := strings.LastIndexByte(version, '.')
		return file == product.PathPrefix+"ima.copilot_win_x64_1018_"+version[:i]+"_"+version[i+1:]+".exe"
	case "ByteDance.JianyingPro":
		return file == product.PathPrefix+"Jianying_"+strings.ReplaceAll(version, ".", "_")+"_jianyingpro_0_creatortool.exe"
	}
	return false
}

func python315Asset(product scanner.WindowsProduct, file, version string) bool {
	return scanner.Python315Release(version) && file == product.PathPrefix+version+"/python-"+version+"-amd64.exe"
}

var antigravityBuild = regexp.MustCompile(`^[0-9]{8,24}$`)

func antigravityAsset(product scanner.WindowsProduct, file, version, architecture string) bool {
	var suffix string
	switch architecture {
	case "x64":
		suffix = "/windows-x64/Antigravity-x64.exe"
	case "arm64":
		suffix = "/windows-arm/Antigravity-arm64.exe"
	default:
		return false
	}
	rest, ok := strings.CutPrefix(file, product.PathPrefix+version+"-")
	build, found := strings.CutSuffix(rest, suffix)
	return ok && found && antigravityBuild.MatchString(build)
}

// Only update with packages whose scope is intrinsic to the selected
// artifact. Manifest command lines are never executed, including /ALLUSERS.
func scopeSpecificInstaller(id, typ, scope, name string) bool {
	switch id {
	case "Google.Antigravity":
		return typ == "nullsoft" && scope == "user" && (name == "Antigravity-x64.exe" || name == "Antigravity-arm64.exe")
	case "Tailscale.Tailscale":
		return typ == "burn" && scope == "machine" && strings.HasPrefix(name, "tailscale-setup-full-")
	case "Microsoft.VisualStudioCode":
		return typ == "inno" && (scope == "machine" && strings.HasPrefix(name, "VSCodeSetup-") ||
			scope == "user" && strings.HasPrefix(name, "VSCodeUserSetup-"))
	case "RARLab.WinRAR":
		return typ == "exe" && scope == "machine" && strings.HasPrefix(name, "winrar-")
	case "ByteDance.JianyingPro":
		return typ == "exe" && scope == "user" && strings.HasPrefix(name, "Jianying_")
	case "ByteDance.Feishu":
		return typ == "exe" && scope == "user" && strings.HasPrefix(name, "Feishu-win32_")
	}
	return false
}

func catalogURL(product scanner.WindowsProduct, raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != product.Host || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "#%") ||
		(u.RawPath != "" && (product.ID != "Alibaba.Quark" || u.RawPath != u.Path)) ||
		!strings.HasPrefix(u.Path, product.PathPrefix) || path.Clean(u.Path) != u.Path || strings.Contains(u.Path, "\\") || !strings.EqualFold(path.Ext(u.Path), ".exe") || !validPackageName(path.Base(u.Path)) {
		return nil, false
	}
	if product.ID == "Alibaba.Quark" && (u.Path != product.PathPrefix+path.Base(u.Path) || !quarkPackageName.MatchString(path.Base(u.Path))) {
		return nil, false
	}
	return u, true
}

var quarkPackageName = regexp.MustCompile(`^QuarkPC_V[0-9.]+_pc_pf[0-9]+_\(zh-cn\)_release_\(Build[0-9]+-[0-9]+-x64\)\.exe$`)

func (pkg CatalogPackage) validDownload() bool {
	if pkg.ID == "Tencent.TIM" {
		return pkg == officialTIMPackage()
	}
	product, ok := scanner.WindowsCatalogByID(pkg.ID)
	if !ok || product.ID != pkg.ID || netutil.SHA256Hex(pkg.Digest) == "" {
		return false
	}
	u, ok := catalogURL(product, pkg.URL)
	if !ok || pkg.Name != path.Base(u.Path) {
		return false
	}
	switch pkg.ID {
	case "Tencent.WorkBuddy", "Tencent.ima-copilot", "ByteDance.JianyingPro":
		if pkg.Architecture != "x64" || !desktopCatalogAsset(product, u.Path, pkg.Version) {
			return false
		}
		if pkg.ID == "ByteDance.JianyingPro" {
			return pkg.Scope == "user" && (pkg.Target == (CatalogTarget{}) || matchesRegistration(pkg.ID, pkg.Target))
		}
		return pkg.Target == (CatalogTarget{}) && pkg.Scope == ""
	case "Python.Python.3.15":
		return pkg.Target == (CatalogTarget{}) && pkg.Scope == "" && pkg.Architecture == "x64" && python315Asset(product, u.Path, pkg.Version)
	case "Google.Antigravity":
		return pkg.Scope == "user" && numericCatalogVersion.MatchString(pkg.Version) && antigravityAsset(product, u.Path, pkg.Version, pkg.Architecture)
	case "Tailscale.Tailscale":
		return pkg.Scope == "machine" && (pkg.Architecture == "x64" || pkg.Architecture == "x86" || pkg.Architecture == "arm64") &&
			numericCatalogVersion.MatchString(pkg.Version) && u.Path == product.PathPrefix+"tailscale-setup-full-"+pkg.Version+".exe"
	}
	return true
}

func resolveCatalog(ctx context.Context, product scanner.WindowsProduct, version string, target CatalogTarget) (CatalogPackage, error) {
	if !numericCatalogVersion.MatchString(version) {
		return CatalogPackage{}, errors.New("版本格式无法核实")
	}
	data, err := readCatalog(ctx, catalogPath(product)+"/"+version+"/"+product.ID+".installer.yaml", true)
	if err != nil {
		return CatalogPackage{}, err
	}
	return parseCatalog(data, product, version, target)
}

// A missing exact version can use a unique equivalent spelling. Only fresh
// installs may offer a higher version for separate, explicit consent.
func PreflightCatalog(ctx context.Context, app model.AppEntry, version string, allowNewer bool, target CatalogTarget) (CatalogPackage, error) {
	product, ok := scanner.WindowsCatalogProduct(app)
	if runtime.GOOS != "windows" || !ok || app.Source.WingetID != product.ID || app.Source.ResolvedBy != "product_catalog" {
		return CatalogPackage{}, errors.New("无法核实软件和目录包的对应关系")
	}
	version = strings.TrimPrefix(scanner.NormalizeVersion(version), "v")
	if desktopCatalogID(product.ID) {
		if target != (CatalogTarget{}) && product.ID != "ByteDance.JianyingPro" {
			return CatalogPackage{}, errors.New("安装程序可能改变原安装范围。请在软件内检查更新，或从官网获取新版。")
		}
		if runtime.GOARCH != "amd64" || !scanner.DesktopCatalogRelease(product.ID, version) {
			return CatalogPackage{}, errors.New("仅能核对 Windows x64 正式版，请在官网选择合适的版本")
		}
	}
	if product.ID == "Python.Python.3.15" {
		if target != (CatalogTarget{}) {
			return CatalogPackage{}, errors.New("Python 的安装向导可改变安装范围。为保护现有环境，请从官网获取相同系列的 64 位安装包，选择升级原安装。")
		}
		if runtime.GOARCH != "amd64" || !scanner.Python315Release(version) {
			return CatalogPackage{}, errors.New("仅能核对 Python 3.15 系列的 Windows x64 正式版，请在官网选择合适的版本")
		}
	}
	if product.ID == "Tencent.TIM" {
		pkg := officialTIMPackage()
		order, known := syncer.CompareAppVersions(pkg.Version, version)
		if target != (CatalogTarget{}) || (runtime.GOARCH != "amd64" && runtime.GOARCH != "386") ||
			!numericCatalogVersion.MatchString(version) || !known || order < 0 || (order > 0 && !allowNewer) {
			return CatalogPackage{}, errors.New("无法确认兼容的 TIM 安装包，请到腾讯官网下载")
		}
		return pkg, nil
	}
	pkg, err := resolveCatalog(ctx, product, version, target)
	if !errors.Is(err, errMissingManifest) {
		return pkg, err
	}
	versions, err := catalogVersions(ctx, product)
	if err != nil {
		return CatalogPackage{}, err
	}
	chosen, err := selectCatalogVersion(versions, version, allowNewer && target == (CatalogTarget{}))
	if err != nil {
		return CatalogPackage{}, err
	}
	if chosen == version {
		return CatalogPackage{}, errMissingManifest
	}
	return resolveCatalog(ctx, product, chosen, target)
}

// Use the same client identity for the probe and the actual file. Some
// vendor CDNs reject Go's default user agent even for public downloads.
func catalogDownloadRequest(ctx context.Context, pkg CatalogPackage) (*http.Request, error) {
	if !pkg.validDownload() {
		return nil, errors.New("厂商下载地址与所选产品不符")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pkg.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AppSync")
	return req, nil
}

// Check a small byte range because some CDNs return 200 for an HTML error
// page or reject HEAD. Never follow a redirect to a different download.
func CheckCatalogDownload(ctx context.Context, pkg CatalogPackage) error {
	req, err := catalogDownloadRequest(ctx, pkg)
	if err != nil {
		return err
	}
	req.Header.Set("Range", "bytes=0-1")
	var status int
	for _, candidate := range netutil.AttemptClients(8 * time.Second) {
		client := *candidate.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var header [2]byte
		_, readErr := io.ReadFull(resp.Body, header[:])
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			status = resp.StatusCode
			if status == http.StatusNotFound {
				break
			}
			continue
		}
		if readErr != nil || string(header[:]) != "MZ" {
			return errors.New("厂商地址未返回 Windows 程序，已停止")
		}
		return nil
	}
	if status != 0 {
		if status == http.StatusNotFound || status == http.StatusGone {
			return fmt.Errorf("厂商已不再提供这个下载地址 (HTTP %d)，请到官网选择可用版本", status)
		}
		return fmt.Errorf("厂商下载地址暂不可用 (HTTP %d)，请从官网核对", status)
	}
	return errors.New("暂时无法连接厂商下载地址，请重试或访问官网")
}
