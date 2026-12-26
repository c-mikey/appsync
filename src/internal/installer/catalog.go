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
	return target, nil
}

var numericCatalogVersion = regexp.MustCompile(`^[0-9]{1,10}(?:\.[0-9]{1,10}){1,4}$`)
var errMissingManifest = errors.New("WinGet 目录中没有该版本")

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
	ambiguous := false
	for _, v := range versions {
		if !numericCatalogVersion.MatchString(v) {
			continue
		}
		if want != "" {
			order, known := syncer.CompareAppVersions(v, want)
			if !known || order < 0 {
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
	Type   string `yaml:"InstallerType"`
	Scope  string `yaml:"Scope"`
	Locale string `yaml:"InstallerLocale"`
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
		Switches       struct {
			Custom string `yaml:"Custom"`
		} `yaml:"InstallerSwitches"`
	} `yaml:"Installers"`
}

func parseCatalog(data []byte, product scanner.WindowsProduct, version string, target CatalogTarget) (CatalogPackage, error) {
	arch := runtime.GOARCH
	if target != (CatalogTarget{}) {
		if target.Entry == "" || target.Registration == "" || (target.Scope != "machine" && target.Scope != "user") {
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

// Only update with packages whose scope is intrinsic to the selected
// artifact. Manifest command lines are never executed, including /ALLUSERS.
func scopeSpecificInstaller(id, typ, scope, name string) bool {
	switch id {
	case "Microsoft.VisualStudioCode":
		return typ == "inno" && (scope == "machine" && strings.HasPrefix(name, "VSCodeSetup-") ||
			scope == "user" && strings.HasPrefix(name, "VSCodeUserSetup-"))
	case "RARLab.WinRAR":
		return typ == "exe" && scope == "machine" && strings.HasPrefix(name, "winrar-")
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
	if !ok || netutil.SHA256Hex(pkg.Digest) == "" {
		return false
	}
	u, ok := catalogURL(product, pkg.URL)
	return ok && pkg.Name == path.Base(u.Path)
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
