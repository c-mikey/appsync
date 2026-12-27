//go:build windows || darwin

package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

type manualPackageError struct {
	reason string
	page   string
	cause  error
}

const maxDownloadSize = 3 << 30

// Only body read failures can authorize removing a newly created partial
// file. A path error or an unexpected digest must never trigger a retry.
var errInterruptedDownload = errors.New("下载中断，未能取得完整文件")

func (e *manualPackageError) Error() string { return e.reason }
func (e *manualPackageError) Unwrap() error { return e.cause }

func defaultInstallChannel(app model.AppEntry) string {
	src := app.Source
	switch {
	case app.PortableShareAvailable && app.InstallKind == model.InstallKindPortable:
		return "lan_peer"
	case app.BackupAsset != nil && (app.CustomLocked || (src.GitHubRepo == "" && src.WingetID == "")):
		return "private_vault"
	case automaticSource(app):
		if src.GitHubRepo != "" {
			return "github_release"
		}
		if runtime.GOOS == "darwin" && strings.HasPrefix(src.WingetID, "brew:") {
			return "homebrew"
		}
		if runtime.GOOS == "windows" && src.WingetID != "" && !strings.HasPrefix(src.WingetID, "brew:") {
			return "winget"
		}
	}
	return "website"
}

func automaticSource(app model.AppEntry) bool {
	return !app.CustomLocked && !unconfirmedSource(app.Source)
}

func unconfirmedSource(src model.SourceInfo) bool {
	return src.Kind == scanner.MetadataWebsiteKind || strings.HasPrefix(strings.ToLower(strings.TrimSpace(src.ResolvedBy)), "ai")
}

func (j installJob) sourceCanAutoInstall() bool {
	return automaticSource(j.app)
}

func installationIssue(err error) installResult {
	var manual *manualPackageError
	if errors.As(err, &manual) {
		message := manual.reason
		if manual.page != "" {
			message += "。可手动核对发布页：" + manual.page
		}
		return installResult{status: StatusUnverified, message: message}
	}
	return failedInstallation(err)
}

// ManualDownloadPage is shared by the listing, confirmation and launch paths.
func ManualDownloadPage(src model.SourceInfo) string {
	// An unverified registration URL or AI suggestion is a clue for the
	// owner to inspect, not a download instruction for a second computer.
	if unconfirmedSource(src) {
		return ""
	}
	for _, candidate := range []string{src.DownloadPageURL, src.HomepageURL} {
		u, err := url.Parse(strings.TrimSpace(candidate))
		if err != nil || u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
			u.User != nil || scanner.IsMachineUpdaterURL(candidate) {
			continue
		}
		return u.String()
	}
	return ""
}

func (j installJob) openWebsite() installResult {
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	src := j.app.Source
	if page := ManualDownloadPage(src); page != "" {
		if err := openURLInBrowser(j.ctx, page); err != nil {
			return installResult{status: StatusUnverified, message: fmt.Sprintf("无法打开下载页，请手动访问 %s（%v）", page, err)}
		}
		note := "已打开来源页，请手动确认及安装"
		if src.ShareCode != "" {
			note += "（提取码：" + src.ShareCode + "）"
		}
		return installResult{status: StatusOpenedBrowser, message: note}
	}
	return installResult{status: StatusUnverified, message: "无可用的手动下载页，请先核对软件来源"}
}

func sameReleaseVersion(a, b string) bool {
	comparison, known := syncer.CompareAppVersions(a, b)
	return known && comparison == 0
}

func (j installJob) getVaultPackage() (string, func(), error) {
	asset := j.app.BackupAsset
	if asset == nil || asset.APIURL == "" {
		return "", nil, errors.New("缺少私有备份包")
	}
	if j.token == "" {
		return "", nil, errors.New("恢复私有备份包需要配置 GitHub 授权")
	}
	if j.version != "" && !sameReleaseVersion(j.version, asset.Version) {
		return "", nil, &manualPackageError{reason: "私有备份没有记录匹配的版本，无法确认所选版本"}
	}
	want := netutil.SHA256Hex(asset.SHA256)
	if want == "" {
		return "", nil, &manualPackageError{reason: "私有备份未记录有效 SHA-256，请重新备份或手动恢复"}
	}
	if asset.Version != "" {
		j.change(func(task *InstallTask) { task.ExpectedVersion = asset.Version })
	}
	return j.getPackage("private_vault", asset.AssetName, asset.APIURL, want, 0, map[string]string{
		"Authorization": "Bearer " + j.token,
		"Accept":        "application/octet-stream",
	})
}

func (j installJob) getPackage(channel, name, rawURL, want string, expectedSize int64, headers map[string]string) (string, func(), error) {
	if !validPackageName(name) {
		return "", nil, errors.New("发布附件名称无效")
	}
	dir, cleanup, err := j.newDownloadDir()
	if err != nil {
		return "", nil, err
	}
	file := filepath.Join(dir, name)
	j.progress(channel, StatusDownloading, 20, "正在下载 "+name)
	sum, err := j.downloadRelease(channel, file, expectedSize, func() (*http.Response, error) {
		return netutil.DoGitHubAssetRequest(j.ctx, 10*time.Minute, rawURL, headers)
	})
	if err != nil {
		cleanup()
		return "", nil, err
	}
	j.progress(channel, StatusVerifying, 83, "正在比对发布方 SHA-256")
	if err := checkPackageDigest(want, sum); err != nil {
		cleanup()
		return "", nil, err
	}
	j.change(func(task *InstallTask) { task.SHA256 = sum })
	return file, cleanup, nil
}

func (j installJob) downloadRelease(channel, file string, size int64, request func() (*http.Response, error)) (string, error) {
	for attempt := 0; ; attempt++ {
		if err := j.ctx.Err(); err != nil {
			return "", err
		}
		resp, err := request()
		if err != nil {
			return "", err
		}
		sum, err := j.saveResponse(resp, file, size)
		if j.ctx.Err() != nil {
			return "", j.ctx.Err()
		}
		if attempt > 0 || !errors.Is(err, errInterruptedDownload) || os.Remove(file) != nil {
			return sum, err
		}
		j.progress(channel, StatusDownloading, 20, "连接中断，正在重新下载 "+filepath.Base(file))
	}
}

func validPackageName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && name != "." && !strings.ContainsAny(name, "/\\:")
}

func checkPackageDigest(want, actual string) error {
	if want == "" {
		return errors.New("缺少可信 SHA-256")
	}
	if want != actual {
		return errors.New("下载附件的 SHA-256 与发布摘要不一致，已停止")
	}
	return nil
}

// PreflightPeerEntry pins the selected machine's current executable before
// asking the user to confirm. No program files are downloaded here.
func PreflightPeerEntry(ctx context.Context, app model.AppEntry, p *peer.PairedPeerInfo) (string, error) {
	if p == nil || p.MachineID == "" || app.AppID == "" {
		return "", errors.New("缺少直传授权，请在对方开启共享后重新配对")
	}
	j := installJob{ctx: ctx, app: app, version: strings.TrimSpace(app.Version)}
	resp, err := j.requestPeerPackage(p, http.MethodHead, 20*time.Second)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	values := resp.Header.Values("X-AppSync-Entry-SHA256")
	if len(values) != 1 || len(values[0]) != 64 || netutil.SHA256Hex(values[0]) == "" {
		return "", errors.New("对方未返回有效的主程序摘要，请更新对方的 AppSync 后重新核对")
	}
	return netutil.SHA256Hex(values[0]), nil
}

func (j installJob) requestPeerPackage(p *peer.PairedPeerInfo, method string, timeout time.Duration) (*http.Response, error) {
	if !j.app.PortableShareAvailable || j.app.InstallKind != model.InstallKindPortable {
		return nil, &manualPackageError{reason: "该软件尚未确认可在配对设备上直传"}
	}
	if j.version == "" || strings.TrimSpace(j.app.Version) != j.version {
		return nil, &manualPackageError{reason: "直传需要与对方清单相同的确认版本，请刷新后重新确认"}
	}
	if p == nil || !p.Durable || p.BaseURL == "" || p.AuthToken == "" {
		return nil, &manualPackageError{reason: "未找到可用的局域网直传授权，请重新配对"}
	}
	endpoint, err := url.Parse(p.BaseURL)
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil || endpoint.RawQuery != "" ||
		endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") || !isDirectPeerIP(net.ParseIP(endpoint.Hostname())) {
		return nil, errors.New("配对设备的局域网地址无效")
	}
	endpoint.Path = "/api/portable-zip"
	endpoint.RawQuery = url.Values{"appId": {j.app.AppID}, "version": {j.version}}.Encode()
	req, err := http.NewRequestWithContext(j.ctx, method, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-AppSync-Token", p.AuthToken)
	if p.MachineID != "" {
		req.Header.Set("X-AppSync-Machine-ID", p.MachineID)
	}
	client := &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		if j.ctx.Err() != nil {
			return nil, j.ctx.Err()
		}
		return nil, errors.New("无法连接配对电脑，请在对方开启共享后重试")
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		resp.Body.Close()
		return nil, &manualPackageError{reason: "配对设备的直传授权已失效，请重新配对"}
	case http.StatusConflict, http.StatusForbidden:
		resp.Body.Close()
		return nil, &manualPackageError{reason: "对方版本或软件共享范围已变更，请刷新并重新确认"}
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		resp.Body.Close()
		return nil, &manualPackageError{reason: "对方版本不支持直传文件核对，请先更新对方的 AppSync"}
	case http.StatusUnprocessableEntity:
		resp.Body.Close()
		return nil, &manualPackageError{reason: "对方无法提供完整的程序入口，请刷新清单或使用发布者提供的安装包"}
	case http.StatusOK:
	default:
		resp.Body.Close()
		return nil, fmt.Errorf("配对设备直传失败 HTTP %d", resp.StatusCode)
	}
	ids := resp.Header.Values("X-AppSync-Machine-ID")
	if (len(ids) != 0 || method == http.MethodHead || j.peerEntryDigest != "") &&
		(len(ids) != 1 || strings.TrimSpace(ids[0]) != p.MachineID || p.MachineID == "") {
		resp.Body.Close()
		return nil, &manualPackageError{reason: "无法核实配对电脑，请确认两端已更新并重新配对"}
	}
	if versions := resp.Header.Values("X-AppSync-App-Version"); len(versions) != 1 || strings.TrimSpace(versions[0]) != j.version {
		resp.Body.Close()
		return nil, &manualPackageError{reason: "配对设备未确认所选版本，请刷新并重新确认"}
	}
	return resp, nil
}

func (j installJob) getPeerPackage(p *peer.PairedPeerInfo) (string, func(), error) {
	resp, err := j.requestPeerPackage(p, http.MethodGet, 10*time.Minute)
	if err != nil {
		return "", nil, err
	}
	dir, cleanup, err := j.newDownloadDir()
	if err != nil {
		resp.Body.Close()
		return "", nil, err
	}
	file := filepath.Join(dir, "portable.zip")
	j.progress("lan_peer", StatusDownloading, 20, "正在接收对方确认的便携软件版本 "+j.version)
	if _, err := j.saveResponse(resp, file, 0); err != nil {
		cleanup()
		return "", nil, err
	}
	return file, cleanup, nil
}

func isDirectPeerIP(ip net.IP) bool {
	v4 := ip.To4()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
}

func (j installJob) transferPeerPackage(p *peer.PairedPeerInfo) installResult {
	if j.peerEntryDigest == "" || netutil.SHA256Hex(j.peerEntryDigest) != j.peerEntryDigest {
		return installResult{status: StatusUnverified, message: "直传主程序尚未核对，请返回安装确认页重试"}
	}
	j.progress("lan_peer", StatusResolving, 10, "正在向配对设备核对软件版本")
	file, cleanup, err := j.getPeerPackage(p)
	if err != nil {
		return installationIssue(err)
	}
	defer cleanup()
	return j.installPeerArchive(file)
}

func (j installJob) newDownloadDir() (string, func(), error) {
	if err := os.MkdirAll(j.manager.downloadRoot, 0o700); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(j.manager.downloadRoot, "package-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

func (j installJob) saveResponse(resp *http.Response, dest string, expectedSize int64) (string, error) {
	defer resp.Body.Close()
	if resp.ContentLength > maxDownloadSize {
		return "", errors.New("安装附件超过允许大小")
	}
	if expectedSize > 0 && resp.ContentLength >= 0 && resp.ContentLength != expectedSize {
		return "", errors.New("下载附件大小与发布记录不一致")
	}
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	var written int64
	buf := make([]byte, 64<<10)
	lastUpdate := time.Now()
	for {
		if err := j.ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxDownloadSize {
				return "", errors.New("安装附件超过允许大小")
			}
			if expectedSize > 0 && written > expectedSize {
				return "", errors.New("下载附件大小与发布记录不一致")
			}
			if _, err := file.Write(buf[:n]); err != nil {
				return "", err
			}
			_, _ = hash.Write(buf[:n])
			if resp.ContentLength > 0 && time.Since(lastUpdate) >= 250*time.Millisecond {
				j.change(func(task *InstallTask) { task.Progress = 20 + int(60*written/resp.ContentLength) })
				lastUpdate = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if j.ctx.Err() != nil {
				return "", j.ctx.Err()
			}
			return "", errInterruptedDownload
		}
	}
	if written == 0 || (resp.ContentLength >= 0 && written != resp.ContentLength) ||
		(expectedSize > 0 && written < expectedSize && resp.ContentLength < 0) {
		return "", errInterruptedDownload
	}
	if expectedSize > 0 && written != expectedSize {
		return "", errors.New("下载附件大小与发布记录不一致")
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

var unsafeFileName = regexp.MustCompile(`[^a-zA-Z0-9\p{Han}._-]+`)

func safeFileName(s string) string {
	name := strings.Trim(unsafeFileName.ReplaceAllString(strings.TrimSpace(s), "_"), ". ")
	if name == "" || !filepath.IsLocal(name) {
		return "app"
	}
	return name
}

// PortableInstallDirectory returns the destination used for a new portable app.
func PortableInstallDirectory(root, displayName string) string {
	if root == "" {
		return ""
	}
	return filepath.Join(root, safeFileName(displayName))
}

func outputExcerpt(out []byte) string {
	message := []rune(strings.TrimSpace(string(out)))
	if len(message) > 180 {
		return string(message[:180]) + "…"
	}
	return string(message)
}

func hasAny(s string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}
