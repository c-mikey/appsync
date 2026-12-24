package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// UpdateInfo 单个软件的新版本检测结果
type UpdateInfo struct {
	AppID          string `json:"appId"`
	DisplayName    string `json:"displayName"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	SkippedLocked  bool   `json:"skippedLocked"` // 锁定为自定义来源，自动跳过防止官版误覆盖
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	CheckedAt      string `json:"checkedAt"`
	Message        string `json:"message"`
}

// CheckAllResult 批量检测汇总
type CheckAllResult struct {
	CheckedCount  int                   `json:"checkedCount"`
	UpdatesFound  int                   `json:"updatesFound"`
	SkippedLocked int                   `json:"skippedLocked"`
	CheckedAt     string                `json:"checkedAt"`
	Results       map[string]UpdateInfo `json:"results"` // appId -> UpdateInfo
}

// CheckUpdates 对清单中已识别 GitHub 仓库且未锁定自定义来源的软件并发检测官方最新版本
func CheckUpdates(ctx context.Context, apps []model.AppEntry, githubToken string) CheckAllResult {
	now := model.NowRFC3339()
	out := CheckAllResult{
		CheckedAt: now,
		Results:   make(map[string]UpdateInfo),
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5) // 限流 5 并发，避免触发 GitHub 速率限制

	client := &http.Client{Timeout: 12 * time.Second}

	for _, app := range apps {
		if !app.ActuallyUsed {
			continue
		}
		if app.CustomLocked {
			mu.Lock()
			out.SkippedLocked++
			out.Results[app.AppID] = UpdateInfo{
				AppID:          app.AppID,
				DisplayName:    app.DisplayName,
				CurrentVersion: app.Version,
				SkippedLocked:  true,
				CheckedAt:      now,
				Message:        "已锁定自定义来源，跳过官版更新检查（防误覆盖）",
			}
			mu.Unlock()
			continue
		}
		if app.Source.GitHubRepo == "" {
			continue
		}

		wg.Add(1)
		sem <- struct{}{}
		go func(a model.AppEntry) {
			defer wg.Done()
			defer func() { <-sem }()

			info := checkGitHubLatest(ctx, client, a, githubToken, now)
			mu.Lock()
			out.CheckedCount++
			if info.HasUpdate {
				out.UpdatesFound++
			}
			out.Results[a.AppID] = info
			mu.Unlock()
		}(app)
	}

	wg.Wait()
	return out
}

func checkGitHubLatest(ctx context.Context, client *http.Client, app model.AppEntry, token, now string) UpdateInfo {
	repo := strings.TrimSpace(app.Source.GitHubRepo)
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now, Message: err.Error()}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AppSync-Windows/1.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now, Message: "网络访问失败"}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		// 公共代理/无 Token 时 api.github.com 易触发 403/429 限流，自动回退零限流 releases/latest 重定向
		if tag, relURL, ok := fetchLatestTagViaWebRedirect(ctx, client, repo); ok {
			hasUpd := CompareSemver(tag, app.Version) > 0
			msg := "已是最新版本"
			if hasUpd {
				msg = fmt.Sprintf("发现新版本 %s（当前 %s）", tag, app.Version)
			}
			return UpdateInfo{
				AppID:          app.AppID,
				DisplayName:    app.DisplayName,
				CurrentVersion: app.Version,
				LatestVersion:  tag,
				HasUpdate:      hasUpd,
				ReleaseURL:     relURL,
				CheckedAt:      now,
				Message:        msg,
			}
		}
		return UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now, Message: fmt.Sprintf("GitHub API HTTP %d", resp.StatusCode)}
	}

	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now, Message: "解析失败"}
	}

	hasUpd := CompareSemver(rel.TagName, app.Version) > 0
	msg := "已是最新版本"
	if hasUpd {
		msg = fmt.Sprintf("发现新版本 %s（当前 %s）", rel.TagName, app.Version)
	}
	return UpdateInfo{
		AppID:          app.AppID,
		DisplayName:    app.DisplayName,
		CurrentVersion: app.Version,
		LatestVersion:  rel.TagName,
		HasUpdate:      hasUpd,
		ReleaseURL:     rel.HTMLURL,
		CheckedAt:      now,
		Message:        msg,
	}
}

// CompareSemver 语义化版本比较：a > b 返回 1，a < b 返回 -1，相等或无法比较返回 0
func CompareSemver(a, b string) int {
	clean := func(s string) string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
		if idx := strings.IndexAny(s, " +-"); idx > 0 {
			s = s[:idx]
		}
		return s
	}
	ca, cb := clean(a), clean(b)
	if ca == "" || cb == "" || ca == cb {
		return 0
	}
	pa := strings.Split(ca, ".")
	pb := strings.Split(cb, ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		na, nb := 0, 0
		if i < len(pa) {
			na, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			nb, _ = strconv.Atoi(pb[i])
		}
		if na > nb {
			return 1
		}
		if na < nb {
			return -1
		}
	}
	return 0
}

func fetchLatestTagViaWebRedirect(ctx context.Context, baseClient *http.Client, repo string) (string, string, bool) {
	noRedirect := *baseClient
	noRedirect.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://github.com/%s/releases/latest", strings.Trim(repo, "/")), nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("User-Agent", "AppSync/1.0")
	resp, err := noRedirect.Do(req)
	if err != nil {
		return "", "", false
	}
	resp.Body.Close()
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || !strings.Contains(loc, "/releases/tag/") {
		return "", "", false
	}
	tag := strings.TrimSpace(loc[strings.Index(loc, "/releases/tag/")+len("/releases/tag/"):])
	if q := strings.IndexAny(tag, "?#/"); q >= 0 {
		tag = tag[:q]
	}
	if tag == "" {
		return "", "", false
	}
	return tag, loc, true
}
