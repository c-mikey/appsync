//go:build windows

package selfupdate

import (
	"bufio"
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/appfile"
	"github.com/appsync-project/appsync/internal/model"
	"golang.org/x/sys/windows/registry"
)

// CurrentVersion 由发版 CI 或本地编译通过 -ldflags "-X ...CurrentVersion=v0.2.4" 注入
var CurrentVersion = "0.1.0"

// DefaultRepo AppSync 官方 GitHub Releases 仓库
const DefaultRepo = "c-mikey/appsync"

// SelfUpdateInfo AppSync 本体新版本检测结果
type SelfUpdateInfo struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	ReleaseTitle   string `json:"releaseTitle,omitempty"`
	ReleaseNotes   string `json:"releaseNotes,omitempty"`
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	AssetName      string `json:"assetName,omitempty"`
	DownloadURL    string `json:"downloadUrl,omitempty"`
	AssetSize      int64  `json:"assetSize,omitempty"`
	ExpectedSHA256 string `json:"expectedSha256,omitempty"`
	PublishedAt    string `json:"publishedAt,omitempty"`
	CheckedAt      string `json:"checkedAt"`
	Note           string `json:"note,omitempty"`
}

// SelfUpdateState 自更新执行状态（供前端实时渲染下载进度与重启提示）
type SelfUpdateState struct {
	Stage      string          `json:"stage"` // idle | checking | downloading | verifying | applying | restarting | up_to_date | error
	Progress   int             `json:"progress"`
	Message    string          `json:"message"`
	Downloaded int64           `json:"downloaded"`
	TotalBytes int64           `json:"totalBytes"`
	Info       *SelfUpdateInfo `json:"info,omitempty"`
	Error      string          `json:"error,omitempty"`
}

type Manager struct {
	mu           sync.RWMutex
	checkMu      sync.Mutex
	apiBase      string
	webBase      string
	repo         string
	proxyFn      func() (*url.URL, error) // 测试可注入模拟代理
	state        SelfUpdateState
	last         *SelfUpdateInfo
	updateCtx    context.Context
	updateCancel context.CancelFunc
}

func NewManager() *Manager {
	return &Manager{
		apiBase: "https://api.github.com",
		webBase: "https://github.com",
		repo:    DefaultRepo,
		proxyFn: readWindowsSystemProxy,
		state:   SelfUpdateState{Stage: "idle"},
	}
}

func (m *Manager) GetCurrentVersion() string {
	return normalizeVer(CurrentVersion)
}

func (m *Manager) GetState() SelfUpdateState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.state
	if m.state.Info != nil {
		infoCp := *m.state.Info
		cp.Info = &infoCp
	}
	return cp
}

func CleanupOldBinary() {
	target := runningUpdateTarget()
	if target == "" {
		return
	}
	// The outgoing helper uses the original path until it sees the ready
	// marker. Never rename an unconfirmed replacement or its recovery files.
	h := restartLaunch()
	confirmed := false
	if h.target != "" {
		st, err := os.Lstat(h.ready())
		confirmed = err == nil && st.Mode().IsRegular()
	}
	cleanupPreviousUpdate(target, os.Remove)
	if !confirmed {
		for _, suffix := range []string{".update-pending", ".old"} {
			if _, err := os.Lstat(target + suffix); !os.IsNotExist(err) {
				return
			}
		}
	}
	if err := appfile.NormalizeAfterUpdate(target, CurrentVersion); err != nil {
		log.Printf("AppSync 已启动，未能整理程序文件名：%v", err)
	}
}

func runningUpdateTarget() string {
	exePath, err := appfile.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		return resolved
	}
	return exePath
}

type namedClient struct {
	label     string
	proxyAddr string
	client    *http.Client
}

func (m *Manager) buildAttemptClients(timeout time.Duration) []namedClient {
	m.mu.RLock()
	pfn := m.proxyFn
	m.mu.RUnlock()

	var proxyURL *url.URL
	if pfn != nil {
		if u, err := pfn(); err == nil && u != nil {
			proxyURL = u
		}
	}

	out := make([]namedClient, 0, 2)
	if proxyURL != nil {
		out = append(out, namedClient{
			label:     "proxy",
			proxyAddr: proxyURL.Host,
			client:    newHTTPClientWithProxy(timeout, proxyURL),
		})
	}
	// 始终保留一条纯直连兜底通道：当系统代理已关闭、端口失效或被拒绝时自动切换直连
	out = append(out, namedClient{
		label:  "direct",
		client: newDirectHTTPClient(timeout),
	})
	return out
}

// Check 查询 GitHub Releases 最新版本，自动在「系统代理 → 直连」及「API → 零限流重定向」之间容错切换
func (m *Manager) Check(ctx context.Context, ghToken string) (SelfUpdateInfo, error) {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	now := model.NowRFC3339()
	cur := m.GetCurrentVersion()

	m.mu.Lock()
	if updating(m.state.Stage) {
		info := m.last
		m.mu.Unlock()
		if info != nil {
			return *info, nil
		}
		return SelfUpdateInfo{}, errors.New("客户端正在更新")
	}
	m.state = SelfUpdateState{Stage: "checking", Message: "正在检查 AppSync 新版本..."}
	m.last = nil
	apiBase := m.apiBase
	repo := m.repo
	m.mu.Unlock()

	releasesPage := fmt.Sprintf("https://github.com/%s/releases", repo)
	attempts := m.buildAttemptClients(9 * time.Second)
	var lastErr error
	var detectedProxy string
	for _, att := range attempts {
		if att.proxyAddr != "" {
			detectedProxy = att.proxyAddr
		}
		info, err := m.checkWithClient(ctx, att.client, apiBase, repo, cur, now, ghToken)
		if err == nil {
			return info, nil
		}
		lastErr = err
		if errors.Is(err, errAssetPending) {
			break
		}
	}

	friendly := formatFriendlyNetError(lastErr, detectedProxy)
	if errors.Is(lastErr, errAssetPending) {
		friendly = errAssetPending.Error()
	}
	failInfo := SelfUpdateInfo{
		CurrentVersion: cur,
		ReleaseURL:     releasesPage,
		CheckedAt:      now,
		Note:           friendly,
	}
	m.mu.Lock()
	m.state = SelfUpdateState{
		Stage:   "error",
		Message: friendly,
		Error:   friendly,
		Info:    &failInfo,
	}
	m.mu.Unlock()
	return failInfo, errors.New(friendly)
}

func (m *Manager) checkWithClient(ctx context.Context, client *http.Client, apiBase, repo, cur, now, ghToken string) (SelfUpdateInfo, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(apiBase, "/"), repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SelfUpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "AppSync-SelfUpdater/"+cur)
	req.Header.Set("Accept", "application/vnd.github+json")
	if strings.TrimSpace(ghToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ghToken))
	}

	resp, err := client.Do(req)
	if err != nil {
		// 若 api.github.com 直连超时或被干扰，立即尝试零限流 github.com/releases/latest 通道
		if fb, fbErr := m.checkViaWebRedirect(ctx, client, cur, now, ghToken); fbErr == nil || errors.Is(fbErr, errAssetPending) {
			return fb, fbErr
		}
		return SelfUpdateInfo{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		// 公共代理/无 Token 时 api.github.com 易触发 403/429 限流，无缝切到零限流 releases/latest 重定向通道
		if fb, fbErr := m.checkViaWebRedirect(ctx, client, cur, now, ghToken); fbErr == nil || errors.Is(fbErr, errAssetPending) {
			return fb, fbErr
		}
		return SelfUpdateInfo{}, fmt.Errorf("GitHub API HTTP %d", resp.StatusCode)
	}

	var rel struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		Body        string `json:"body"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return SelfUpdateInfo{}, err
	}

	latest := normalizeVer(rel.TagName)
	if err := validReleaseVersions(latest, cur); err != nil {
		return SelfUpdateInfo{}, err
	}
	var exeName, exeURL, exeDigest, sumsURL string
	var exeSize int64
	for _, a := range rel.Assets {
		low := strings.ToLower(a.Name)
		if strings.EqualFold(a.Name, releaseAssetName(rel.TagName)) {
			exeName = a.Name
			exeURL = a.BrowserDownloadURL
			exeSize = a.Size
			if strings.HasPrefix(strings.ToLower(a.Digest), "sha256:") {
				exeDigest = strings.TrimPrefix(strings.ToLower(a.Digest), "sha256:")
			}
		} else if low == "sha256sums.txt" {
			sumsURL = a.BrowserDownloadURL
		}
	}

	if exeDigest == "" && sumsURL != "" && exeName != "" {
		if sum, err := fetchExpectedSHA256(ctx, client, sumsURL, exeName, ghToken); err == nil {
			exeDigest = sum
		}
	}

	hasUpdate := CompareSemVer(latest, cur) > 0
	note := "当前已是最新版本"
	if hasUpdate {
		note = fmt.Sprintf("发现新版本 v%s，支持一键下载校验并自动重启更新", latest)
	}
	info := SelfUpdateInfo{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		ReleaseTitle:   strings.TrimSpace(rel.Name),
		ReleaseNotes:   strings.TrimSpace(rel.Body),
		ReleaseURL:     rel.HTMLURL,
		AssetName:      exeName,
		DownloadURL:    exeURL,
		AssetSize:      exeSize,
		ExpectedSHA256: exeDigest,
		PublishedAt:    rel.PublishedAt,
		CheckedAt:      now,
		Note:           note,
	}

	if err := validateRelease(info); err != nil {
		return SelfUpdateInfo{}, err
	}
	m.mu.Lock()
	m.last = &info
	if hasUpdate {
		m.state = SelfUpdateState{
			Stage:   "idle",
			Message: info.Note,
			Info:    &info,
		}
	} else {
		m.state = SelfUpdateState{
			Stage:   "up_to_date",
			Message: info.Note,
			Info:    &info,
		}
	}
	m.mu.Unlock()
	return info, nil
}

// checkViaWebRedirect 零限流兜底：通过 github.com/<repo>/releases/latest 的 302 重定向获取最新 tag，
// 再直接读取该 Release 下的 SHA256SUMS.txt 拿到精确的 Windows 安装包文件名与哈希（完全不消耗 GitHub API 额度）。
func (m *Manager) checkViaWebRedirect(ctx context.Context, baseClient *http.Client, cur, now, ghToken string) (SelfUpdateInfo, error) {
	m.mu.RLock()
	webBase := strings.TrimRight(m.webBase, "/")
	repo := m.repo
	m.mu.RUnlock()
	if webBase == "" {
		webBase = "https://github.com"
	}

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
	latestURL := fmt.Sprintf("%s/%s/releases/latest", webBase, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return SelfUpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "AppSync-SelfUpdater/"+cur)
	resp, err := noRedirect.Do(req)
	if err != nil {
		return SelfUpdateInfo{}, err
	}
	resp.Body.Close()

	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || !strings.Contains(loc, "/releases/tag/") {
		return SelfUpdateInfo{}, fmt.Errorf("unexpected redirect HTTP %d", resp.StatusCode)
	}
	tag := strings.TrimSpace(loc[strings.Index(loc, "/releases/tag/")+len("/releases/tag/"):])
	if q := strings.IndexAny(tag, "?#/"); q >= 0 {
		tag = tag[:q]
	}
	if tag == "" {
		return SelfUpdateInfo{}, errors.New("empty release tag")
	}

	latest := normalizeVer(tag)
	if err := validReleaseVersions(latest, cur); err != nil {
		return SelfUpdateInfo{}, err
	}
	releaseURL := loc
	if strings.HasPrefix(releaseURL, "/") {
		releaseURL = webBase + releaseURL
	}

	assetName := releaseAssetName(tag)
	sumsURL := fmt.Sprintf("%s/%s/releases/download/%s/SHA256SUMS.txt", webBase, repo, tag)
	expectedSHA, _ := fetchExpectedSHA256(ctx, baseClient, sumsURL, assetName, "")
	downloadURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", webBase, repo, tag, assetName)
	hasUpdate := CompareSemVer(latest, cur) > 0
	note := "当前已是最新版本"
	if hasUpdate {
		note = fmt.Sprintf("发现新版本 v%s，支持一键下载校验并自动重启更新", latest)
	}
	info := SelfUpdateInfo{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		ReleaseTitle:   "AppSync " + tag,
		ReleaseNotes:   "通过 GitHub 发布页检测到新版本。下载后将核对文件格式和 SHA-256。",
		ReleaseURL:     releaseURL,
		AssetName:      assetName,
		DownloadURL:    downloadURL,
		ExpectedSHA256: expectedSHA,
		CheckedAt:      now,
		Note:           note,
	}

	if err := checkAssetURL(ctx, baseClient, info); err != nil {
		return SelfUpdateInfo{}, err
	}
	m.mu.Lock()
	m.last = &info
	if hasUpdate {
		m.state = SelfUpdateState{Stage: "idle", Message: info.Note, Info: &info}
	} else {
		m.state = SelfUpdateState{Stage: "up_to_date", Message: info.Note, Info: &info}
	}
	m.mu.Unlock()
	return info, nil
}

// StartUpdate 异步下载新版 appsync.exe、校验 PE 与 SHA-256、原子替换当前可执行文件并重启新进程
func (m *Manager) StartUpdate(ghToken string, onReadyToQuit func()) (SelfUpdateState, error) {
	m.mu.Lock()
	if m.state.Stage == "downloading" || m.state.Stage == "verifying" || m.state.Stage == "applying" || m.state.Stage == "restarting" {
		st := m.state
		m.mu.Unlock()
		return st, errors.New("软件更新正在进行中，请稍候")
	}
	info := m.last
	m.mu.Unlock()

	if info == nil || !info.HasUpdate {
		checked, err := m.Check(context.Background(), ghToken)
		if err != nil {
			return m.GetState(), err
		}
		info = &checked
	}
	if !info.HasUpdate {
		return m.GetState(), errors.New("当前已是最新版本，无需更新")
	}
	if strings.TrimSpace(info.DownloadURL) == "" {
		return m.GetState(), errors.New("该版本 Release 未附带 Windows .exe 安装包，请前往 GitHub 发布页手动下载")
	}

	if err := validateRelease(*info); err != nil {
		return m.GetState(), err
	}
	m.mu.Lock()
	if m.updateCtx != nil || updating(m.state.Stage) || m.state.Stage == "checking" || m.last == nil || m.last.AssetName != info.AssetName || m.last.ExpectedSHA256 != info.ExpectedSHA256 {
		st := m.state
		m.mu.Unlock()
		return st, errors.New("更新状态已改变，请重新检查")
	}
	m.state = SelfUpdateState{
		Stage:      "downloading",
		Progress:   2,
		Message:    fmt.Sprintf("正在下载 AppSync v%s...", info.LatestVersion),
		TotalBytes: info.AssetSize,
		Info:       info,
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.updateCtx, m.updateCancel = ctx, cancel
	snap := m.state
	m.mu.Unlock()

	go func() {
		defer m.finishUpdate(ctx)
		m.runUpdatePipeline(ctx, *info, ghToken, onReadyToQuit)
	}()
	return snap, nil
}

func (m *Manager) runUpdatePipeline(updateCtx context.Context, info SelfUpdateInfo, ghToken string, onReadyToQuit func()) {
	exe := runningUpdateTarget()
	if exe == "" {
		m.setError("无法定位当前程序路径")
		return
	}
	stage, err := os.MkdirTemp(filepath.Dir(exe), updateStagePrefix)
	if err != nil {
		m.setError("无法创建更新暂存目录：" + err.Error())
		return
	}
	preserveStage := false
	defer func() {
		if !preserveStage {
			_ = os.RemoveAll(stage)
		}
	}()
	staged := filepath.Join(stage, "candidate.exe")
	ctx, cancel := context.WithTimeout(updateCtx, 6*time.Minute)
	defer cancel()
	var dlErr error
	var detectedProxy string
	for i, attempt := range m.buildAttemptClients(6 * time.Minute) {
		if ctx.Err() != nil {
			dlErr = ctx.Err()
			break
		}
		if attempt.proxyAddr != "" {
			detectedProxy = attempt.proxyAddr
		}
		if i > 0 {
			m.updateStage("downloading", 5, "尝试通过直连通道重新下载 AppSync…")
		}
		dlErr = m.downloadUpdateFile(ctx, attempt.client, info, ghToken, staged)
		if dlErr == nil {
			break
		}
		_ = os.Remove(staged)
	}
	if dlErr != nil {
		m.setError("下载更新包失败：" + formatFriendlyNetError(dlErr, detectedProxy))
		return
	}

	m.updateStage("verifying", 92, "正在校验安装包格式和 SHA-256…")
	nextSHA, err := validateWindowsUpdate(ctx, staged, info.ExpectedSHA256)
	if err != nil {
		m.setError(err.Error())
		return
	}
	priorSHA, err := updateFileSHA256(ctx, exe)
	if err != nil {
		m.setError("无法校验旧版：" + err.Error())
		return
	}
	if err := m.startReplacement(ctx, "校验通过，正在替换程序文件…"); err != nil {
		m.setError(err.Error())
		return
	}
	handoff, err := reserveUpdateHandoff(exe, stage)
	if err != nil {
		m.setError(err.Error())
		return
	}
	if err := applyWindowsReplacement(handoff, staged); err != nil {
		if _, restoreErr := os.Lstat(handoff.backup()); os.IsNotExist(restoreErr) {
			handoff.discardPending()
		} else {
			preserveStage = true
		}
		m.setError(err.Error())
		return
	}
	if err := startWindowsRestart(handoff, priorSHA, nextSHA); err != nil {
		if restoreErr := restoreWindowsReplacement(handoff, staged); restoreErr != nil {
			preserveStage = true
			m.setError("重启安排失败，旧版备份保存在 " + handoff.backup() + "：" + restoreErr.Error())
			return
		}
		handoff.discardPending()
		m.setError("无法安排重启，已恢复旧版：" + err.Error())
		return
	}
	preserveStage = true
	m.updateStage("restarting", 100, fmt.Sprintf("AppSync v%s 已就绪，正在关闭旧版并重启…", info.LatestVersion))
	if onReadyToQuit != nil {
		go onReadyToQuit()
		time.Sleep(1200 * time.Millisecond)
	}
	// Use the same callback-safe Windows exit path as the desktop entrypoint.
	syscall.ExitProcess(0)
}

func validateWindowsUpdate(ctx context.Context, path, expectedSHA string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1<<20 {
		return "", errors.New("下载文件体积或类型异常，已中止更新")
	}
	binary, err := pe.Open(path)
	if err != nil {
		return "", errors.New("下载文件不是有效的 Windows 可执行程序")
	}
	defer binary.Close()
	machines := map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64, "386": pe.IMAGE_FILE_MACHINE_I386}
	if binary.Machine != machines[runtime.GOARCH] || binary.OptionalHeader == nil ||
		binary.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || binary.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return "", errors.New("下载文件的可执行格式或架构与本机版本不符")
	}
	actualSHA, err := updateFileSHA256(ctx, path)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(actualSHA, expectedSHA) {
		return "", errors.New("SHA-256 校验不匹配，已拒绝替换")
	}
	return actualSHA, nil
}

func (m *Manager) setUpToDate(info SelfUpdateInfo) {
	m.mu.Lock()
	m.last = &info
	m.state = SelfUpdateState{
		Stage:   "up_to_date",
		Message: info.Note,
		Info:    &info,
	}
	m.mu.Unlock()
}

func (m *Manager) setError(msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.updateCtx != nil && m.updateCtx.Err() == context.Canceled {
		return
	}
	m.state.Stage = "error"
	m.state.Error = msg
	m.state.Message = msg
}

func (m *Manager) updateStage(stage string, progress int, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.updateCtx != nil && m.updateCtx.Err() == context.Canceled {
		return
	}
	m.state.Stage = stage
	m.state.Progress = progress
	m.state.Message = msg
}

func fetchExpectedSHA256(ctx context.Context, client *http.Client, sumsURL, targetAsset, ghToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "AppSync-SelfUpdater")
	if strings.TrimSpace(ghToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ghToken))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	return parseSHA256Sums(string(raw), targetAsset), nil
}

func parseSHA256Sums(content, targetAsset string) string {
	content = strings.TrimPrefix(content, "\uFEFF")
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		fields := strings.Fields(strings.TrimSpace(sc.Text()))
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if len(hash) == 64 && strings.EqualFold(filepath.Base(name), filepath.Base(targetAsset)) {
			return hash
		}
	}
	return ""
}

func isLoopbackHost(host string) bool {
	h := host
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		h = parsedHost
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func newHTTPClientWithProxy(timeout time.Duration, proxyURL *url.URL) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && isLoopbackHost(req.URL.Host) {
			return nil, nil
		}
		if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
			return u, nil
		}
		return proxyURL, nil
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

func newDirectHTTPClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return &http.Client{Timeout: timeout, Transport: tr}
}

func readWindowsSystemProxy() (*url.URL, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil, nil
	}
	defer k.Close()
	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil, nil
	}
	srv, _, err := k.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(srv) == "" {
		return nil, nil
	}
	return parseWindowsProxyServer(srv)
}

// parseWindowsProxyServer 兼容 Windows 注册表所有 ProxyServer 格式（含单地址、多协议与 socks=）
func parseWindowsProxyServer(raw string) (*url.URL, error) {
	srv := strings.TrimSpace(raw)
	if srv == "" {
		return nil, nil
	}
	if strings.Contains(srv, "=") {
		var httpsVal, httpVal, socksVal string
		for _, part := range strings.Split(srv, ";") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			v := strings.TrimSpace(kv[1])
			if v == "" {
				continue
			}
			switch k {
			case "https":
				httpsVal = v
			case "http":
				httpVal = v
			case "socks", "socks5":
				socksVal = v
			}
		}
		switch {
		case httpsVal != "":
			srv = httpsVal
		case httpVal != "":
			srv = httpVal
		case socksVal != "":
			if !strings.Contains(socksVal, "://") {
				srv = "socks5://" + socksVal
			} else {
				srv = socksVal
			}
		default:
			return nil, nil
		}
	}
	if !strings.Contains(srv, "://") {
		srv = "http://" + srv
	}
	u, err := url.Parse(srv)
	if err != nil || u.Host == "" {
		return nil, err
	}
	return u, nil
}

// formatFriendlyNetError 将 Go 底层网络报错转换为清晰易懂的中文诊断
func formatFriendlyNetError(err error, proxyAddr string) string {
	if err == nil {
		return "无法连接 GitHub Releases，请稍后重试。"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "proxyconnect") || (proxyAddr != "" && (strings.Contains(low, "connection refused") || strings.Contains(low, "actively refused"))):
		return fmt.Sprintf("检测到系统代理（%s）未响应，自动切换直连 GitHub 也未能连通。请确认代理软件已启动，或点击下方「GitHub 发布页」用浏览器下载。", proxyAddr)
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		if proxyAddr != "" {
			return fmt.Sprintf("连接 GitHub 超时（已尝试系统代理 %s 与直连通道）。请检查网络或代理节点，也可点击下方「GitHub 发布页」手动获取。", proxyAddr)
		}
		return "连接 GitHub 超时（当前未检测到系统代理）。国内直连 GitHub 偶发受阻，建议开启代理后重试，或点击下方「GitHub 发布页」用浏览器下载。"
	case strings.Contains(low, "eof") || strings.Contains(low, "reset by peer") || strings.Contains(low, "wsarecv") || strings.Contains(low, "tls"):
		return "与 GitHub 的加密连接被重置（当前网络可能干扰直连 GitHub）。建议开启代理后重试，或点击下方「GitHub 发布页」查看。"
	case strings.Contains(low, "no such host"):
		return "无法解析 GitHub 域名（DNS 异常或设备未联网），请检查网络连接后重试。"
	case strings.Contains(low, "http 403") || strings.Contains(low, "http 429"):
		return "GitHub 访问频率受限（HTTP 403/429），请稍后重试或在「偏好设置」填写可选 GitHub Token。"
	default:
		return "无法连接 GitHub 检查更新，请检查网络或代理设置后重试，也可直接点击下方「GitHub 发布页」查看。"
	}
}
