//go:build windows || darwin

package installer

import (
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
	"slices"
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
}

func (e *manualPackageError) Error() string { return e.reason }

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
	return !app.CustomLocked && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(app.Source.ResolvedBy)), "ai")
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

func (j installJob) openWebsite() installResult {
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	src := j.app.Source
	for _, candidate := range []string{src.DownloadPageURL, src.HomepageURL} {
		u, err := url.Parse(strings.TrimSpace(candidate))
		if err != nil || u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
			u.User != nil || scanner.IsMachineUpdaterURL(candidate) {
			continue
		}
		if err := openURLInBrowser(j.ctx, u.String()); err != nil {
			return installResult{status: StatusUnverified, message: fmt.Sprintf("无法打开下载页，请手动访问 %s（%v）", u.String(), err)}
		}
		note := "已打开来源页，请手动确认及安装"
		if src.ShareCode != "" {
			note += "（提取码：" + src.ShareCode + "）"
		}
		return installResult{status: StatusOpenedBrowser, message: note}
	}
	return installResult{status: StatusUnverified, message: "无可用的手动下载页，请先核对软件来源"}
}

func (j installJob) resolveRelease() (*netutil.GitHubRelease, error) {
	repo := j.app.Source.GitHubRepo
	j.progress("github_release", StatusResolving, 10, "正在确认 GitHub 发布版本与附件")
	var release *netutil.GitHubRelease
	var err error
	if j.version == "" {
		release, err = netutil.ResolveGitHubLatestRelease(j.ctx, repo, j.token)
		if err == nil {
			return release, nil
		}
		return nil, fmt.Errorf("访问 GitHub Releases 失败: %w", err)
	}
	release, err = netutil.ResolveGitHubLatestRelease(j.ctx, repo, j.token)
	if err == nil && sameReleaseVersion(release.TagName, j.version) {
		return release, nil
	}
	if j.ctx.Err() != nil {
		return nil, j.ctx.Err()
	}
	for _, tag := range githubTagCandidates(j.version) {
		if release, err := netutil.ResolveGitHubTaggedRelease(j.ctx, repo, j.token, tag); err == nil && sameReleaseVersion(release.TagName, j.version) {
			return release, nil
		}
		if j.ctx.Err() != nil {
			return nil, j.ctx.Err()
		}
	}
	return nil, &manualPackageError{reason: fmt.Sprintf("无法在 GitHub 确认所选版本 %s，请重新确认发布版本", j.version)}
}

func sameReleaseVersion(a, b string) bool {
	comparison, known := syncer.CompareAppVersions(a, b)
	return known && comparison == 0
}

func githubTagCandidates(version string) []string {
	normalized := strings.TrimLeft(scanner.NormalizeVersion(version), "vV")
	if !sameReleaseVersion(normalized, normalized) {
		return nil
	}
	tags := []string{"v" + normalized, normalized}
	short := strings.SplitN(normalized, "+", 2)[0]
	if !strings.Contains(short, "-") {
		parts := strings.Split(short, ".")
		for len(parts) > 3 && strings.Trim(parts[len(parts)-1], "0") == "" {
			parts = parts[:len(parts)-1]
			short = strings.Join(parts, ".")
		}
	}
	if !slices.Contains(tags, short) {
		tags = append(tags, "v"+short, short)
	}
	return tags
}

func (j installJob) getReleasePackage(release *netutil.GitHubRelease, asset netutil.GitHubAsset) (string, func(), error) {
	want, err := netutil.GitHubReleaseAssetSHA256(j.ctx, release, asset)
	if err != nil {
		return "", nil, &manualPackageError{reason: "无法确认 GitHub 附件的发布摘要：" + err.Error(), page: release.HTMLURL}
	}
	j.change(func(task *InstallTask) { task.ExpectedVersion = release.TagName })
	return j.getPackage("github_release", asset.Name, asset.BrowserDownloadURL, want, nil)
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
	return j.getPackage("private_vault", asset.AssetName, asset.APIURL, want, map[string]string{
		"Authorization": "Bearer " + j.token,
		"Accept":        "application/octet-stream",
	})
}

func (j installJob) getPackage(channel, name, rawURL, want string, headers map[string]string) (string, func(), error) {
	if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, "/\\:") {
		return "", nil, errors.New("发布附件名称无效")
	}
	dir, cleanup, err := j.newDownloadDir()
	if err != nil {
		return "", nil, err
	}
	file := filepath.Join(dir, name)
	j.progress(channel, StatusDownloading, 20, "正在下载 "+name)
	resp, err := netutil.DoGitHubAssetRequest(j.ctx, 10*time.Minute, rawURL, headers)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	sum, err := j.saveResponse(resp, file)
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

func checkPackageDigest(want, actual string) error {
	if want == "" {
		return errors.New("缺少可信 SHA-256")
	}
	if want != actual {
		return errors.New("下载附件的 SHA-256 与发布摘要不一致，已停止")
	}
	return nil
}

func (j installJob) getPeerPackage(p *peer.PairedPeerInfo) (string, func(), error) {
	if !j.app.PortableShareAvailable || j.app.InstallKind != model.InstallKindPortable {
		return "", nil, &manualPackageError{reason: "该软件尚未确认可在配对设备上直传"}
	}
	if j.version == "" || strings.TrimSpace(j.app.Version) != j.version {
		return "", nil, &manualPackageError{reason: "直传需要与对方清单相同的确认版本，请刷新后重新确认"}
	}
	if p == nil || !p.Durable || p.BaseURL == "" || p.AuthToken == "" {
		return "", nil, &manualPackageError{reason: "未找到可用的局域网直传授权，请重新配对"}
	}
	endpoint, err := url.Parse(p.BaseURL)
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil || endpoint.RawQuery != "" ||
		endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") || !isDirectPeerIP(net.ParseIP(endpoint.Hostname())) {
		return "", nil, errors.New("配对设备的局域网地址无效")
	}
	endpoint.Path = "/api/portable-zip"
	endpoint.RawQuery = url.Values{"appId": {j.app.AppID}, "version": {j.version}}.Encode()
	req, err := http.NewRequestWithContext(j.ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("X-AppSync-Token", p.AuthToken)
	client := &http.Client{
		Timeout:   10 * time.Minute,
		Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("无法连接配对设备，请检查共享状态：%w", err)
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		resp.Body.Close()
		return "", nil, &manualPackageError{reason: "配对设备的直传授权已失效，请重新配对"}
	case http.StatusConflict, http.StatusForbidden:
		resp.Body.Close()
		return "", nil, &manualPackageError{reason: "对方版本或软件共享范围已变更，请刷新并重新确认"}
	case http.StatusOK:
	default:
		resp.Body.Close()
		return "", nil, fmt.Errorf("配对设备直传失败 HTTP %d", resp.StatusCode)
	}
	if versions := resp.Header.Values("X-AppSync-App-Version"); len(versions) != 1 || strings.TrimSpace(versions[0]) != j.version {
		resp.Body.Close()
		return "", nil, &manualPackageError{reason: "配对设备未确认所选版本，请刷新并重新确认"}
	}
	dir, cleanup, err := j.newDownloadDir()
	if err != nil {
		resp.Body.Close()
		return "", nil, err
	}
	file := filepath.Join(dir, "portable.zip")
	j.progress("lan_peer", StatusDownloading, 20, "正在接收对方确认的绿色软件版本 "+j.version)
	if _, err := j.saveResponse(resp, file); err != nil {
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

func (j installJob) saveResponse(resp *http.Response, dest string) (string, error) {
	defer resp.Body.Close()
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	const maxBytes = 3 << 30
	if resp.ContentLength > maxBytes {
		return "", errors.New("安装附件超过允许大小")
	}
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
			if written > maxBytes {
				return "", errors.New("安装附件超过允许大小")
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
			return "", readErr
		}
	}
	if written == 0 || (resp.ContentLength >= 0 && written != resp.ContentLength) {
		return "", errors.New("下载附件不完整")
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
