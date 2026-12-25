package netutil

import (
	"context"
	"encoding/json"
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

// GitHubAsset 表示 GitHub Release 下的单个可下载附件
type GitHubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// GitHubRelease 表示解析得到的 GitHub 最新正式版信息
type GitHubRelease struct {
	TagName string        `json:"tag_name"`
	HTMLURL string        `json:"html_url"`
	Assets  []GitHubAsset `json:"assets"`
}

var expandedAssetHrefRe = regexp.MustCompile(`href="(/[^"]+/releases/download/[^"]+)"`)

// ResolveGitHubLatestRelease 解析任意 GitHub 仓库的最新正式版及全部附件列表：
// 1. 优先尝试 api.github.com（若携带 Token 或未限流，信息最全）；
// 2. 若遇 403/429 限流或 API 超时，无缝切到零限流 github.com/<repo>/releases/latest 重定向 + expanded_assets 页面解析；
// 3. 全程自动在「系统代理 → 直连」双通道之间回退。
func ResolveGitHubLatestRelease(ctx context.Context, repo, ghToken string) (*GitHubRelease, error) {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if !strings.Contains(repo, "/") {
		return nil, fmt.Errorf("无效的 GitHub 仓库格式: %q", repo)
	}

	clients := AttemptClients(15 * time.Second)
	var lastErr error
	for _, nc := range clients {
		// 有 Token 时先走 API，无 Token 时先尝试 API，若 403/失败立刻回退零限流 expanded_assets
		rel, err := resolveViaGitHubAPI(ctx, nc.Client, repo, ghToken)
		if err == nil && rel != nil && len(rel.Assets) > 0 {
			return rel, nil
		}
		if err != nil {
			lastErr = err
		}
		if ctx.Err() != nil {
			break
		}
		webRel, webErr := resolveViaExpandedAssets(ctx, nc.Client, repo)
		if webErr == nil && webRel != nil {
			return webRel, nil
		}
		if webErr != nil {
			lastErr = webErr
		}
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("无法解析 GitHub Release 列表")
	}
	return nil, lastErr
}

func resolveViaGitHubAPI(ctx context.Context, client *http.Client, repo, ghToken string) (*GitHubRelease, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AppSync/1.0")
	if strings.TrimSpace(ghToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ghToken))
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("GitHub API HTTP %d", resp.StatusCode)
	}

	var rel GitHubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func resolveViaExpandedAssets(ctx context.Context, baseClient *http.Client, repo string) (*GitHubRelease, error) {
	noRedirect := *baseClient
	noRedirect.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
		if nextReq != nil && strings.Contains(nextReq.URL.Path, "/releases/tag/") {
			return http.ErrUseLastResponse
		}
		if len(via) >= 4 {
			return http.ErrUseLastResponse
		}
		return nil
	}

	latestURL := fmt.Sprintf("https://github.com/%s/releases/latest", repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AppSync/1.0")
	resp, err := noRedirect.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()

	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || !strings.Contains(loc, "/releases/tag/") {
		return nil, fmt.Errorf("未找到 GitHub 最新 Release（HTTP %d）", resp.StatusCode)
	}
	// 处理仓库改名后的最终 owner/repo 路径
	finalRepo := repo
	if u, uErr := url.Parse(loc); uErr == nil {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 4 && parts[2] == "releases" && parts[3] == "tag" {
			finalRepo = parts[0] + "/" + parts[1]
		}
	}
	tag := strings.TrimSpace(loc[strings.Index(loc, "/releases/tag/")+len("/releases/tag/"):])
	if q := strings.IndexAny(tag, "?#/"); q >= 0 {
		tag = tag[:q]
	}
	if tag == "" {
		return nil, errors.New("Release tag 为空")
	}

	// 读取零限流 expanded_assets 片段获取该 Release 的全部附件直链
	expURL := fmt.Sprintf("https://github.com/%s/releases/expanded_assets/%s", finalRepo, url.PathEscape(tag))
	expReq, err := http.NewRequestWithContext(ctx, http.MethodGet, expURL, nil)
	if err != nil {
		return nil, err
	}
	expReq.Header.Set("User-Agent", "AppSync/1.0")
	expReq.Header.Set("Accept", "text/html")
	expResp, err := baseClient.Do(expReq)
	if err != nil {
		return nil, err
	}
	defer expResp.Body.Close()
	if expResp.StatusCode >= 400 {
		return nil, fmt.Errorf("读取 Release 附件列表失败（HTTP %d）", expResp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(expResp.Body, 2<<20))
	if err != nil {
		return nil, err
	}

	matches := expandedAssetHrefRe.FindAllStringSubmatch(string(raw), -1)
	seen := make(map[string]bool, len(matches))
	assets := make([]GitHubAsset, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		href := strings.TrimSpace(m[1])
		if seen[href] {
			continue
		}
		seen[href] = true
		name := path.Base(href)
		if unesc, uErr := url.PathUnescape(name); uErr == nil && unesc != "" {
			name = unesc
		}
		assets = append(assets, GitHubAsset{
			Name:               name,
			BrowserDownloadURL: "https://github.com" + href,
		})
	}

	releaseURL := loc
	if strings.HasPrefix(releaseURL, "/") {
		releaseURL = "https://github.com" + releaseURL
	}
	return &GitHubRelease{
		TagName: tag,
		HTMLURL: releaseURL,
		Assets:  assets,
	}, nil
}
