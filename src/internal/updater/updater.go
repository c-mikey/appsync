package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

// UpdateInfo 单个软件的新版本检测结果
type UpdateInfo struct {
	AppID          string `json:"appId"`
	DisplayName    string `json:"displayName"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	Channel        string `json:"channel,omitempty"`
	SkippedLocked  bool   `json:"skippedLocked"` // 锁定为自定义来源，自动跳过防止官版误覆盖
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	CheckedAt      string `json:"checkedAt"`
	Message        string `json:"message"`
	Failed         bool   `json:"failed,omitempty"`
}

// CheckAllResult 批量检测汇总
type CheckAllResult struct {
	CheckedCount  int                   `json:"checkedCount"`
	UpdatesFound  int                   `json:"updatesFound"`
	SkippedLocked int                   `json:"skippedLocked"`
	CheckedAt     string                `json:"checkedAt"`
	Results       map[string]UpdateInfo `json:"results"` // appId -> UpdateInfo
}

// CheckUpdates checks corroborated GitHub or WinGet sources for installed apps.
func CheckUpdates(ctx context.Context, apps []model.AppEntry, githubToken string, local map[string]scanner.LocalAppMeta) CheckAllResult {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	now := model.NowRFC3339()
	out := CheckAllResult{
		CheckedAt: now,
		Results:   make(map[string]UpdateInfo),
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 5) // 限流 5 并发，避免触发 GitHub 速率限制

	clients := buildUpdaterClients(9 * time.Second)

	for _, app := range apps {
		if app.LocationUnavailable || app.UserState == model.StateIgnored {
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
		channel := localUpdateChannel(app, runtime.GOOS == "windows")
		if channel == "" {
			continue
		}

		// Work that timed out in the queue must not disappear from the
		// summary. That used to make a partial scan look fully up to date.
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			mu.Lock()
			out.CheckedCount++
			out.Results[app.AppID] = UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName,
				CurrentVersion: app.Version, CheckedAt: now, Channel: channel,
				Failed: true, Message: "更新检查未完成，请稍后重试"}
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func(a model.AppEntry, checkedChannel string) {
			defer wg.Done()
			defer func() { <-sem }()

			appCtx, stop := context.WithTimeout(ctx, 25*time.Second)
			defer stop()
			var info UpdateInfo
			if checkedChannel == "github_release" {
				info = checkGitHubLatest(appCtx, clients, a, githubToken, now)
				if strings.EqualFold(a.Source.GitHubRepo, "git-for-windows/git") && info.LatestVersion != "" {
					info.LatestVersion = installer.GitWindowsVersion(info.LatestVersion)
					if info.LatestVersion == "" {
						info.Message = "无法核实 Git for Windows 的发布版本"
					}
				}
				info.Failed = info.LatestVersion == ""
			} else if checkedChannel == "winget_manifest" {
				latest, err := installer.LatestCatalogVersion(appCtx, a, local[a.AppID])
				info = UpdateInfo{AppID: a.AppID, DisplayName: a.DisplayName, CurrentVersion: a.Version, CheckedAt: now, LatestVersion: latest}
				if err != nil {
					info.Message = err.Error()
					info.Failed = true
				}
			} else {
				info = checkWingetLatest(appCtx, a, now)
			}
			info.Channel = checkedChannel
			if appCtx.Err() != nil && info.LatestVersion == "" {
				info.Failed = true
				info.Message = "更新检查未完成，请稍后重试"
			}
			if info.LatestVersion != "" && !info.Failed {
				order, known := syncer.CompareAppVersions(info.LatestVersion, info.CurrentVersion)
				info.HasUpdate = known && order > 0
				switch {
				case !known:
					info.Failed = true
					info.Message = "无法确认本机和新发布的版本顺序"
				case info.HasUpdate:
					info.Message = fmt.Sprintf("发现新版本 %s（当前 %s）", info.LatestVersion, info.CurrentVersion)
				case order < 0:
					info.Message = "本机版本高于当前下载来源提供的版本，无需降级"
				default:
					info.Message = "已是最新版本"
				}
			}
			mu.Lock()
			out.CheckedCount++
			if info.HasUpdate {
				out.UpdatesFound++
			}
			out.Results[a.AppID] = info
			mu.Unlock()
		}(app, channel)
	}

	wg.Wait()
	return out
}

var githubRepoPattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

func localUpdateChannel(app model.AppEntry, windows bool) string {
	if app.LocationUnavailable || app.CustomLocked || app.UserState == model.StateIgnored ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(app.Source.ResolvedBy)), "ai") ||
		app.SourceStatus == model.SourceNeedsAI || app.SourceStatus == model.SourceUnresolved ||
		app.Source.Kind == scanner.MetadataWebsiteKind || scanner.SourceReviewRequired(app) {
		return ""
	}
	switch app.InstallKind {
	case model.InstallKindInstaller, model.InstallKindPortable, model.InstallKindPkgManager:
	default:
		return ""
	}
	if _, known := syncer.CompareAppVersions(app.Version, app.Version); !known {
		return ""
	}
	source := app.Source
	resolved := strings.ToLower(strings.TrimSpace(source.ResolvedBy))
	repo := strings.TrimSpace(source.GitHubRepo)
	if githubRepoPattern.MatchString(repo) && !strings.HasSuffix(repo, "/.") && !strings.HasSuffix(repo, "/..") {
		switch resolved {
		case "electron_meta", "app_updater_meta", "builtin_catalog", "known_source", "manual_user":
			return "github_release"
		}
	}
	if !windows || source.WingetID == "" || app.InstallKind == model.InstallKindPortable {
		return ""
	}
	if resolved == "product_catalog" && app.InstallKind == model.InstallKindInstaller {
		if pkg, ok := scanner.WindowsCatalogProduct(app); ok && pkg.ID == source.WingetID {
			return "winget_manifest"
		}
		return ""
	}
	if resolved == "winget_registration" || resolved == "winget_catalog" || resolved == "manual_user" ||
		slices.Contains(app.ExactSignals, "winget_catalog_match") || slices.Contains(app.ExactSignals, "install_channel:winget") {
		return "winget"
	}
	return ""
}

func checkGitHubLatest(ctx context.Context, clients []*http.Client, app model.AppEntry, token, now string) UpdateInfo {
	info := UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now}
	repo := strings.TrimSpace(app.Source.GitHubRepo)
	token = strings.TrimSpace(token)
	for _, baseClient := range clients {
		client := *baseClient
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		var tag, releaseURL string
		var ok bool
		if token == "" {
			tag, releaseURL, ok = fetchLatestTagViaWebRedirect(ctx, &client, repo)
		}
		if !ok {
			tag, releaseURL, ok = fetchLatestTagViaAPI(ctx, &client, repo, token)
		}
		if !ok && token != "" {
			tag, releaseURL, ok = fetchLatestTagViaWebRedirect(ctx, &client, repo)
		}
		if ok {
			info.LatestVersion, info.ReleaseURL = tag, releaseURL
			return info
		}
	}
	info.Message = "无法读取所选 GitHub 仓库的最新正式发布"
	return info
}

// CompareSemver 语义化版本比较：a > b 返回 1，a < b 返回 -1，相等或无法比较返回 0
func CompareSemver(a, b string) int {
	order, _ := syncer.CompareAppVersions(a, b)
	return order
}

func fetchLatestTagViaAPI(ctx context.Context, client *http.Client, repo, token string) (string, string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AppSync/1.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	var release struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&release) != nil {
		return "", "", false
	}
	page, err := url.Parse(release.HTMLURL)
	if err != nil || !matchesGitHubReleasePage(page, repo, release.TagName) {
		return "", "", false
	}
	return release.TagName, page.String(), true
}

func fetchLatestTagViaWebRedirect(ctx context.Context, client *http.Client, repo string) (string, string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://github.com/%s/releases/latest", strings.Trim(repo, "/")), nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("User-Agent", "AppSync/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", false
	}
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", "", false
	}
	page, err := resp.Location()
	if err != nil {
		return "", "", false
	}
	_, tag, found := strings.Cut(page.Path, "/releases/tag/")
	if !found || !matchesGitHubReleasePage(page, repo, tag) {
		return "", "", false
	}
	return tag, page.String(), true
}

func matchesGitHubReleasePage(page *url.URL, repo, tag string) bool {
	if tag == "" || strings.ContainsAny(tag, "/\\?#") || page.Scheme != "https" ||
		!strings.EqualFold(page.Host, "github.com") || page.User != nil || page.RawQuery != "" || page.Fragment != "" {
		return false
	}
	base, actualTag, found := strings.Cut(page.Path, "/releases/tag/")
	return found && strings.EqualFold(base, "/"+repo) && actualTag == tag
}
