package netutil

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// SHA256Hex returns a normalized SHA-256 digest, or an empty string for
// missing and malformed values.
func SHA256Hex(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(value, "sha256:")
	if len(value) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(value); err != nil {
		return ""
	}
	return value
}

// GitHubReleaseAssetSHA256 accepts a digest from GitHub's API or the
// publisher's checksum attachment for the exact file in the same release.
func GitHubReleaseAssetSHA256(ctx context.Context, release *GitHubRelease, asset GitHubAsset) (string, error) {
	assetURL, ok := githubReleaseDownloadURL(asset.BrowserDownloadURL)
	if !ok || path.Base(assetURL.Path) != asset.Name {
		return "", errors.New("附件不是 GitHub Release 下载地址")
	}
	if asset.Digest != "" {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(asset.Digest)), "sha256:") {
			return "", errors.New("GitHub 提供了不支持的附件摘要")
		}
		if digest := SHA256Hex(asset.Digest); digest != "" {
			return digest, nil
		}
		return "", errors.New("GitHub 提供的 SHA-256 无效")
	}
	var expected string
	for _, candidate := range release.Assets {
		name := strings.ToLower(candidate.Name)
		assetName := strings.ToLower(asset.Name)
		detached := name == assetName+".sha256" || name == assetName+".sha256sum"
		manifest := name == "sha256sums" || name == "sha256sums.txt" || name == "sha256sum.txt" ||
			name == "checksums.txt" || name == "checksum.sha256"
		if !detached && !manifest {
			continue
		}
		sourceURL, ok := githubReleaseDownloadURL(candidate.BrowserDownloadURL)
		if !ok || path.Dir(sourceURL.Path) != path.Dir(assetURL.Path) || path.Base(sourceURL.Path) != candidate.Name {
			continue
		}
		digest, err := fetchPublishedSHA256(ctx, sourceURL.String(), asset.Name, detached)
		if err != nil {
			return "", fmt.Errorf("读取发布方校验附件失败: %w", err)
		}
		if digest == "" {
			continue
		}
		if expected != "" && expected != digest {
			return "", errors.New("发布方校验附件给出了冲突的 SHA-256")
		}
		expected = digest
	}
	if expected == "" {
		return "", errors.New("找不到该附件的 GitHub 摘要或发布方 SHA-256")
	}
	return expected, nil
}

func fetchPublishedSHA256(ctx context.Context, rawURL, assetName string, detached bool) (string, error) {
	resp, err := DoGitHubAssetRequest(ctx, 15*time.Second, rawURL, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	const maxSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return "", err
	}
	if len(body) > maxSize {
		return "", errors.New("校验附件过大")
	}
	return parsePublishedSHA256(string(body), assetName, detached)
}

func parsePublishedSHA256(body, assetName string, detached bool) (string, error) {
	body = strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	if detached && !strings.ContainsAny(body, "\r\n") {
		if digest := SHA256Hex(body); digest != "" {
			return digest, nil
		}
	}
	var found string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		var name, digest string
		if lineName, rest, ok := strings.Cut(line, ")"); ok && strings.HasPrefix(lineName, "SHA256 (") {
			name = strings.TrimPrefix(lineName, "SHA256 (")
			digest = SHA256Hex(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), "=")))
		} else if index := strings.IndexAny(line, " \t"); index != -1 {
			name = strings.TrimPrefix(strings.TrimSpace(line[index:]), "*")
			digest = SHA256Hex(line[:index])
		}
		if strings.TrimPrefix(name, "./") != assetName || digest == "" {
			continue
		}
		if found != "" && found != digest {
			return "", errors.New("校验文件包含互相矛盾的摘要")
		}
		found = digest
	}
	return found, nil
}

var githubAssetAPIPath = regexp.MustCompile(`^/repos/[A-Za-z0-9-]+/[A-Za-z0-9._-]+/releases/assets/[0-9]+$`)

func githubReleaseDownloadURL(rawURL string) (*url.URL, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Host, "github.com") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	return u, len(parts) == 6 && u.Path == path.Clean(u.Path) && parts[2] == "releases" && parts[3] == "download" && parts[4] != "" &&
		githubRepoRe.MatchString(parts[0]+"/"+parts[1])
}

// GitHubReleaseAssetMatches binds a download URL to the repository, tag and exact asset name.
func GitHubReleaseAssetMatches(repo, tag string, asset GitHubAsset) bool {
	u, ok := githubReleaseDownloadURL(asset.BrowserDownloadURL)
	if !ok {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	return strings.EqualFold(parts[0]+"/"+parts[1], repo) &&
		parts[4] == tag && parts[5] == asset.Name
}

// DoGitHubAssetRequest keeps release and vault authentication on GitHub's
// API and allows downloads to redirect only to GitHub's asset storage.
func DoGitHubAssetRequest(ctx context.Context, timeout time.Duration, rawURL string, headers map[string]string) (*http.Response, error) {
	_, releaseURL := githubReleaseDownloadURL(rawURL)
	u, err := url.Parse(rawURL)
	vaultURL := err == nil && u.Scheme == "https" && u.User == nil && strings.EqualFold(u.Host, "api.github.com") &&
		u.RawQuery == "" && u.Fragment == "" && githubAssetAPIPath.MatchString(u.Path)
	if !releaseURL && !vaultURL {
		return nil, errors.New("附件地址不属于 GitHub Release")
	}
	if !vaultURL && headers["Authorization"] != "" {
		return nil, errors.New("GitHub 凭据仅可用于附件 API")
	}
	var lastErr error
	for _, candidate := range AttemptClients(timeout) {
		client := *candidate.Client
		client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if len(via) >= 5 || next.URL.Scheme != "https" || next.URL.User != nil || next.URL.Port() != "" {
				return errors.New("GitHub 附件重定向无效")
			}
			host := strings.ToLower(next.URL.Hostname())
			if host == "api.github.com" && githubAssetAPIPath.MatchString(next.URL.Path) {
				return nil
			}
			next.Header.Del("Authorization")
			if host == "github.com" || host == "release-assets.githubusercontent.com" || host == "objects.githubusercontent.com" || host == "github-releases.githubusercontent.com" {
				return nil
			}
			return errors.New("GitHub 附件指向非 GitHub 存储")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "AppSync/1.0")
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		resp, err := client.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				return resp, nil
			}
			resp.Body.Close()
			err = fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}
