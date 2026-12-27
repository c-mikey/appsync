package installer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/netutil"
	"golang.org/x/sys/windows/registry"
)

func (j installJob) getCatalogPackage() (string, func(), error) {
	pkg := j.catalogPackage
	if !j.sourceCanAutoInstall() || j.targetDir != "" || j.version == "" || j.version != pkg.Version || pkg.ID != j.app.Source.WingetID {
		return "", nil, errors.New("安装信息已变更，请重新核对")
	}
	j.progress(j.channel, StatusResolving, 10, "正在复核厂商、版本和安装包摘要")
	ctx, cancel := context.WithTimeout(j.ctx, 22*time.Second)
	defer cancel()
	again, err := PreflightCatalog(ctx, j.app, pkg.Version, false, pkg.Target)
	if err != nil {
		return "", nil, err
	}
	if again != pkg {
		return "", nil, errors.New("厂商安装包已变更，请重新核对")
	}
	dir, cleanup, err := j.newDownloadDir()
	if err != nil {
		return "", nil, err
	}
	file := filepath.Join(dir, pkg.Name)
	if err = j.downloadCatalogFile(pkg, file); err != nil {
		cleanup()
		return "", nil, err
	}
	locked, err := lockVerifiedPackage(j.ctx, file, pkg.Digest)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	j.progress(j.channel, StatusVerifying, 84, "文件摘要已核对，正在验证 Windows 数字签名。大型安装包可能需要几分钟")
	signer, err := verifyCatalogFile(j.ctx, file, pkg)
	if err != nil {
		locked.Close()
		cleanup()
		return "", nil, err
	}
	j.change(func(t *InstallTask) { t.Signer = signer })
	return file, func() { locked.Close(); cleanup() }, nil
}

func verifyCatalogFile(ctx context.Context, file string, pkg CatalogPackage) (string, error) {
	info, err := verifiedWindowsFile(ctx, file)
	if err != nil {
		return "", err
	}
	if !catalogSignerMatches(pkg.ID, info.Signer) {
		return "", errors.New("安装包签名与预期厂商不符，已停止")
	}
	if desktopCatalogID(pkg.ID) && !matchesDesktopInstaller(pkg, info) {
		return "", errors.New("安装包的产品信息或版本与所选软件不符，已停止")
	}
	return info.Signer, nil
}

func matchesDesktopInstaller(pkg CatalogPackage, info signedWindowsFile) bool {
	if !pkg.validDownload() || info.FileVersion != pkg.Version || info.ProductVersion != pkg.Version {
		return false
	}
	switch pkg.ID {
	case "Tencent.WorkBuddy":
		return info.Product == "WorkBuddy" && info.Company == info.Signer
	case "Tencent.ima-copilot":
		return info.Product == "ima installer" && info.Company == "Tencent" && info.Original == "ima_installer.exe"
	case "ByteDance.JianyingPro":
		// Localized product names vary by the resource translation. The
		// original executable name is invariant across these editions.
		return info.Company == "ByteDance" && info.Original == "JianyingPro"
	}
	return false
}

// Some launchers report an engine or bootstrap version, not the product
// version. Confirm both the registered launcher and its signed companion.
func (pkg CatalogPackage) VerifyLauncherVersion(ctx context.Context, t CatalogTarget, binary string) bool {
	if !pkg.MatchesInstallation(t) || !pkg.validDownload() || !filepath.IsAbs(t.Entry) ||
		len(filepath.VolumeName(t.Entry)) != 2 || !numericCatalogVersion.MatchString(binary) {
		return false
	}
	dir := filepath.Dir(t.Entry)
	var companion string
	switch pkg.ID {
	case "Tencent.ima-copilot":
		if !strings.EqualFold(t.Registration, `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\ima.copilot`) {
			return false
		}
		key, err := registry.OpenKey(registry.CURRENT_USER, strings.TrimPrefix(t.Registration, `HKCU\`), registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		engine, _, err := key.GetStringValue("Version")
		location, _, locErr := key.GetStringValue("InstallLocation")
		key.Close()
		if err != nil || locErr != nil || engine != binary || !strings.EqualFold(filepath.Clean(location), dir) {
			return false
		}
		companion = filepath.Join(dir, "uninstall", "ImaUninstall.exe")
	case "ByteDance.JianyingPro":
		companion = filepath.Join(dir, pkg.Version, "JianyingPro.exe")
	default:
		return false
	}
	for _, file := range []string{t.Entry, companion} {
		real, err := filepath.EvalSymlinks(file)
		if err != nil || !strings.EqualFold(real, file) {
			return false
		}
		info, err := verifiedWindowsFile(ctx, file)
		if err != nil || !catalogSignerMatches(pkg.ID, info.Signer) {
			return false
		}
		if file == t.Entry {
			if info.ProductVersion != binary {
				return false
			}
			continue
		}
		if info.FileVersion != pkg.Version || !strings.EqualFold(info.Original, filepath.Base(file)) {
			return false
		}
		if pkg.ID == "Tencent.ima-copilot" {
			return info.Company == "Tencent" && info.ProductVersion == pkg.Version
		}
		return info.Company == "ByteDance" && info.Product == "JianyingPro"
	}
	return false
}

func (j installJob) downloadCatalogFile(pkg CatalogPackage, file string) error {
	return j.downloadCatalogWithClients(pkg, file, netutil.AttemptClients(10*time.Minute))
}

func (j installJob) downloadCatalogWithClients(pkg CatalogPackage, file string, clients []netutil.NamedClient) error {
	req, err := catalogDownloadRequest(j.ctx, pkg)
	if err != nil {
		return err
	}
	j.progress(j.channel, StatusDownloading, 20, "正在从厂商网站下载 "+pkg.Name)
	if len(clients) == 1 {
		clients = append(clients, clients[0])
	}
	for i, candidate := range clients {
		if err := j.ctx.Err(); err != nil {
			return err
		}
		if i > 0 {
			j.progress(j.channel, StatusDownloading, 20, "连接中断，正在重新下载 "+pkg.Name)
		}
		client := *candidate.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("厂商下载地址不可用 (HTTP %d)，请从官网核对", resp.StatusCode)
		}
		sum, err := j.saveResponse(resp, file, 0)
		if err != nil {
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			// saveResponse creates this file exclusively in an isolated job
			// directory. Never append to a partial file or retry a bad digest.
			if errors.Is(err, errInterruptedDownload) {
				if i+1 == len(clients) || os.Remove(file) != nil {
					return errors.New("下载中断，未能取得完整安装包，请稍后重试")
				}
				continue
			}
			return err
		}
		j.progress(j.channel, StatusVerifying, 83, "正在核验安装包摘要与 Windows 数字签名")
		if err := checkPackageDigest(pkg.Digest, sum); err != nil {
			return err
		}
		j.change(func(t *InstallTask) { t.SHA256 = sum })
		return nil
	}
	return errors.New("无法连接厂商下载网站，请稍后重试")
}
