//go:build darwin

package selfupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

var CurrentVersion = "0.1.0"

const DefaultRepo = "c-mikey/appsync"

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

type SelfUpdateState struct {
	Stage      string          `json:"stage"`
	Progress   int             `json:"progress"`
	Message    string          `json:"message"`
	Downloaded int64           `json:"downloaded"`
	TotalBytes int64           `json:"totalBytes"`
	Info       *SelfUpdateInfo `json:"info,omitempty"`
	Error      string          `json:"error,omitempty"`
}

type Manager struct {
	mu      sync.RWMutex
	checkMu sync.Mutex
	apiBase string
	webBase string
	repo    string
	proxyFn func() (*url.URL, error)
	state   SelfUpdateState
	last    *SelfUpdateInfo
}

func NewManager() *Manager {
	return &Manager{
		apiBase: "https://api.github.com",
		webBase: "https://github.com",
		repo:    DefaultRepo,
		proxyFn: readMacSystemProxy,
		state:   SelfUpdateState{Stage: "idle"},
	}
}

func (m *Manager) GetCurrentVersion() string { return normalizeVer(CurrentVersion) }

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
	if bundle := findRunningAppBundle(); bundle != "" {
		_ = os.RemoveAll(bundle + ".old")
	}
}

func findRunningAppBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	for i := 0; i < 4; i++ {
		if strings.HasSuffix(strings.ToLower(dir), ".app") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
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
	out = append(out, namedClient{
		label:  "direct",
		client: newDirectHTTPClient(timeout),
	})
	return out
}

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
	m.state = SelfUpdateState{Stage: "error", Message: friendly, Error: friendly, Info: &failInfo}
	m.mu.Unlock()
	return failInfo, errors.New(friendly)
}

func (m *Manager) checkWithClient(ctx context.Context, client *http.Client, apiBase, repo, cur, now, ghToken string) (SelfUpdateInfo, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(apiBase, "/"), repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SelfUpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "AppSync-macOS-SelfUpdater/"+cur)
	req.Header.Set("Accept", "application/vnd.github+json")
	if strings.TrimSpace(ghToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ghToken))
	}

	resp, err := client.Do(req)
	if err != nil {
		if fb, fbErr := m.checkViaWebRedirect(ctx, client, cur, now); fbErr == nil || errors.Is(fbErr, errAssetPending) {
			return fb, fbErr
		}
		return SelfUpdateInfo{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		if fb, fbErr := m.checkViaWebRedirect(ctx, client, cur, now); fbErr == nil || errors.Is(fbErr, errAssetPending) {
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
	var assetName, assetURL, assetDigest, sumsURL string
	var assetSize int64
	for _, a := range rel.Assets {
		low := strings.ToLower(a.Name)
		if strings.EqualFold(a.Name, releaseAssetName(rel.TagName)) {
			assetName, assetURL, assetSize = a.Name, a.BrowserDownloadURL, a.Size
			if strings.HasPrefix(strings.ToLower(a.Digest), "sha256:") {
				assetDigest = strings.TrimPrefix(strings.ToLower(a.Digest), "sha256:")
			}
		} else if low == "sha256sums.txt" {
			sumsURL = a.BrowserDownloadURL
		}
	}
	if assetDigest == "" && sumsURL != "" && assetName != "" {
		if sum, err := fetchSums(ctx, client, sumsURL, assetName, ghToken); err == nil {
			assetDigest = sum
		}
	}

	hasUpdate := latest != "" && CompareSemVer(latest, cur) > 0
	note := "当前已是最新版本"
	if hasUpdate {
		note = fmt.Sprintf("发现 macOS 新版本 v%s，支持一键下载校验并重启更新", latest)
	}
	info := SelfUpdateInfo{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		ReleaseTitle:   strings.TrimSpace(rel.Name),
		ReleaseNotes:   strings.TrimSpace(rel.Body),
		ReleaseURL:     rel.HTMLURL,
		AssetName:      assetName,
		DownloadURL:    assetURL,
		AssetSize:      assetSize,
		ExpectedSHA256: assetDigest,
		PublishedAt:    rel.PublishedAt,
		CheckedAt:      now,
		Note:           note,
	}
	if err := validateRelease(info); err != nil {
		return SelfUpdateInfo{}, err
	}
	m.mu.Lock()
	m.last = &info
	stage := "up_to_date"
	if hasUpdate {
		stage = "idle"
	}
	m.state = SelfUpdateState{Stage: stage, Message: note, Info: &info}
	m.mu.Unlock()
	return info, nil
}

func (m *Manager) checkViaWebRedirect(ctx context.Context, baseClient *http.Client, cur, now string) (SelfUpdateInfo, error) {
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%s/releases/latest", webBase, repo), nil)
	if err != nil {
		return SelfUpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "AppSync-macOS-SelfUpdater/"+cur)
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
	assetName := releaseAssetName(tag)
	expectedSHA := ""
	sumsURL := fmt.Sprintf("%s/%s/releases/download/%s/SHA256SUMS.txt", webBase, repo, tag)
	if sum, err := fetchSums(ctx, baseClient, sumsURL, assetName, ""); err == nil {
		expectedSHA = sum
	}
	releaseURL := loc
	if strings.HasPrefix(releaseURL, "/") {
		releaseURL = webBase + releaseURL
	}
	downloadURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", webBase, repo, tag, assetName)
	hasUpdate := latest != "" && CompareSemVer(latest, cur) > 0
	note := "当前已是最新版本"
	if hasUpdate {
		note = fmt.Sprintf("发现 macOS 新版本 v%s，支持一键下载校验并重启更新", latest)
	}
	info := SelfUpdateInfo{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		ReleaseTitle:   "AppSync " + tag,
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
	stage := "up_to_date"
	if hasUpdate {
		stage = "idle"
	}
	m.state = SelfUpdateState{Stage: stage, Message: note, Info: &info}
	m.mu.Unlock()
	return info, nil
}

func (m *Manager) StartUpdate(ghToken string, onReadyToQuit func()) (SelfUpdateState, error) {
	m.mu.RLock()
	info := m.last
	m.mu.RUnlock()
	if info == nil || !info.HasUpdate {
		checked, err := m.Check(context.Background(), ghToken)
		if err != nil {
			return m.GetState(), err
		}
		info = &checked
	}
	if !info.HasUpdate {
		return m.GetState(), errors.New("当前已是最新版本")
	}
	if info.DownloadURL == "" {
		return m.GetState(), errors.New("当前 Release 暂未包含匹配的 macOS 架构安装包，请前往 GitHub 发布页查看")
	}

	if err := validateRelease(*info); err != nil {
		return m.GetState(), err
	}
	m.mu.Lock()
	if updating(m.state.Stage) || m.state.Stage == "checking" || m.last == nil || m.last.AssetName != info.AssetName || m.last.ExpectedSHA256 != info.ExpectedSHA256 {
		st := m.state
		m.mu.Unlock()
		return st, errors.New("更新状态已改变，请重新检查")
	}
	m.state = SelfUpdateState{
		Stage:      "downloading",
		Progress:   5,
		Message:    fmt.Sprintf("正在下载 AppSync v%s (macOS %s)...", info.LatestVersion, runtime.GOARCH),
		TotalBytes: info.AssetSize,
		Info:       info,
	}
	snap := m.state
	m.mu.Unlock()

	go m.applyMacUpdate(*info, ghToken, onReadyToQuit)
	return snap, nil
}

func (m *Manager) applyMacUpdate(info SelfUpdateInfo, ghToken string, onReadyToQuit func()) {
	appBundle := findRunningAppBundle()
	if appBundle == "" {
		m.setError("当前非 .app 打包模式运行，请前往 GitHub 发布页下载最新 macOS 安装包")
		return
	}

	tmpDir, err := os.MkdirTemp("", "appsync-selfupd-*")
	if err != nil {
		m.setError(err.Error())
		return
	}
	defer os.RemoveAll(tmpDir)

	zipPath := filepath.Join(tmpDir, info.AssetName)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	var resp *http.Response
	var dlErr error
	var detectedProxy string
	for idx, att := range m.buildAttemptClients(6 * time.Minute) {
		if att.proxyAddr != "" {
			detectedProxy = att.proxyAddr
		}
		if idx > 0 {
			m.setStage("downloading", 5, fmt.Sprintf("切换直连通道重试下载 AppSync v%s...", info.LatestVersion))
		}
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, info.DownloadURL, nil)
		if rErr != nil {
			dlErr = rErr
			break
		}
		req.Header.Set("User-Agent", "AppSync-macOS-SelfUpdater")
		if ghToken != "" {
			req.Header.Set("Authorization", "Bearer "+ghToken)
		}
		resp, dlErr = att.client.Do(req)
		if dlErr == nil {
			break
		}
	}
	if dlErr != nil {
		m.setError("下载更新包失败：" + formatFriendlyNetError(dlErr, detectedProxy))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		m.setError(fmt.Sprintf("下载失败：HTTP %d", resp.StatusCode))
		return
	}

	out, err := os.Create(zipPath)
	if err != nil {
		m.setError(err.Error())
		return
	}
	hasher := sha256.New()
	total := resp.ContentLength
	if total <= 0 {
		total = info.AssetSize
	}
	buf := make([]byte, 64*1024)
	var downloaded int64
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			_, _ = out.Write(buf[:n])
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if total > 0 {
				pct := int(downloaded * 80 / total)
				if pct > 82 {
					pct = 82
				}
				m.mu.Lock()
				m.state.Progress = pct
				m.state.Downloaded = downloaded
				m.state.TotalBytes = total
				m.mu.Unlock()
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			out.Close()
			m.setError("下载中断：" + rErr.Error())
			return
		}
	}
	out.Close()

	m.setStage("verifying", 88, "正在校验 SHA-256 并解压新版应用...")
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualSHA, info.ExpectedSHA256) {
		m.setError("SHA-256 校验不匹配，已中止更新")
		return
	}

	extractDir := filepath.Join(tmpDir, "unpacked")
	if err := exec.Command("ditto", "-xk", zipPath, extractDir).Run(); err != nil {
		m.setError("解压新版 .app 失败：" + err.Error())
		return
	}
	var newApp string
	_ = filepath.WalkDir(extractDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".app") {
			newApp = path
			return filepath.SkipAll
		}
		return nil
	})
	if newApp == "" {
		m.setError("更新包中未找到 AppSync.app")
		return
	}

	m.setStage("applying", 95, "正在原地替换 AppSync.app...")
	stageDir, err := os.MkdirTemp(filepath.Dir(appBundle), ".appsync-update-*")
	if err != nil {
		m.setError("无法准备临时目录：" + err.Error())
		return
	}
	defer os.RemoveAll(stageDir)
	staged := filepath.Join(stageDir, "AppSync.app")
	if err := exec.Command("ditto", newApp, staged).Run(); err != nil {
		m.setError("复制更新包失败，保留现有版本：" + err.Error())
		return
	}
	if err := exec.Command("codesign", "--verify", "--deep", "--strict", staged).Run(); err != nil {
		m.setError("新版应用签名校验失败，保留现有版本")
		return
	}
	oldBundle := appBundle + ".old"
	_ = os.RemoveAll(oldBundle)
	if err := os.Rename(appBundle, oldBundle); err != nil {
		m.setError("替换旧版 AppSync.app 失败（请检查目录写权限）：" + err.Error())
		return
	}
	if err := os.Rename(staged, appBundle); err != nil {
		if restoreErr := os.Rename(oldBundle, appBundle); restoreErr != nil {
			m.setError("替换失败，原应用保留在 " + oldBundle)
			return
		}
		m.setError("替换失败，已恢复旧版：" + err.Error())
		return
	}
	_ = os.Remove(stageDir)
	m.setStage("restarting", 100, fmt.Sprintf("AppSync v%s 已就绪，正在关闭旧版并重启...", info.LatestVersion))
	if err := exec.Command("/bin/sh", "-c", `pid="$1"; app="$2"; i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 50 ]; do sleep 0.15; i=$((i+1)); done; sleep 0.2; open -n "$app"`, "_", strconv.Itoa(os.Getpid()), appBundle).Start(); err != nil {
		m.setError("已写入新版本，请退出后重新打开 AppSync")
		return
	}
	time.Sleep(250 * time.Millisecond)
	if onReadyToQuit != nil {
		go onReadyToQuit()
		time.Sleep(1200 * time.Millisecond)
		os.Exit(0)
	} else {
		os.Exit(0)
	}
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

func readMacSystemProxy() (*url.URL, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
	if err != nil {
		return nil, nil
	}
	kv := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
		if len(parts) == 2 {
			kv[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	if kv["HTTPSEnable"] == "1" && kv["HTTPSProxy"] != "" && kv["HTTPSPort"] != "" {
		return url.Parse(fmt.Sprintf("http://%s:%s", kv["HTTPSProxy"], kv["HTTPSPort"]))
	}
	if kv["HTTPEnable"] == "1" && kv["HTTPProxy"] != "" && kv["HTTPPort"] != "" {
		return url.Parse(fmt.Sprintf("http://%s:%s", kv["HTTPProxy"], kv["HTTPPort"]))
	}
	if kv["SOCKSEnable"] == "1" && kv["SOCKSProxy"] != "" && kv["SOCKSPort"] != "" {
		return url.Parse(fmt.Sprintf("socks5://%s:%s", kv["SOCKSProxy"], kv["SOCKSPort"]))
	}
	return nil, nil
}

func formatFriendlyNetError(err error, proxyAddr string) string {
	if err == nil {
		return "无法连接 GitHub Releases，请稍后重试。"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "proxyconnect") || (proxyAddr != "" && strings.Contains(low, "connection refused")):
		return fmt.Sprintf("检测到系统代理（%s）未响应，自动切换直连 GitHub 也未能连通。请确认代理已启动，或点击下方「GitHub 发布页」用浏览器下载。", proxyAddr)
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return "连接 GitHub 超时，建议开启代理后重试，或点击下方「GitHub 发布页」手动下载。"
	case strings.Contains(low, "eof") || strings.Contains(low, "reset by peer") || strings.Contains(low, "tls"):
		return "与 GitHub 的加密连接被重置，建议开启代理后重试，或点击下方「GitHub 发布页」查看。"
	default:
		return "无法连接 GitHub 检查更新，请检查网络或代理设置后重试。"
	}
}

func (m *Manager) setStage(stage string, pct int, msg string) {
	m.mu.Lock()
	m.state.Stage = stage
	m.state.Progress = pct
	m.state.Message = msg
	m.mu.Unlock()
}

func (m *Manager) setError(msg string) {
	m.mu.Lock()
	m.state.Stage = "error"
	m.state.Error = msg
	m.state.Message = msg
	m.mu.Unlock()
}

func fetchSums(ctx context.Context, client *http.Client, sumsURL, targetAsset, ghToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", err
	}
	if ghToken != "" {
		req.Header.Set("Authorization", "Bearer "+ghToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("校验清单 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	content := strings.TrimPrefix(string(raw), "\uFEFF")
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		fields := strings.Fields(strings.TrimSpace(sc.Text()))
		if len(fields) >= 2 && len(fields[0]) == 64 && strings.EqualFold(filepath.Base(strings.TrimPrefix(fields[1], "*")), filepath.Base(targetAsset)) {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", nil
}

func normalizeVer(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

func CompareSemVer(a, b string) int {
	pa, pb := parseVer(a), parseVer(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va > vb {
			return 1
		}
		if va < vb {
			return -1
		}
	}
	// The stable release supersedes a preview of the same numeric version.
	coreA, _, _ := strings.Cut(a, "+")
	coreB, _, _ := strings.Cut(b, "+")
	preA, preB := strings.Contains(coreA, "-"), strings.Contains(coreB, "-")
	if preA != preB {
		if preA {
			return -1
		}
		return 1
	}
	return 0
}

func parseVer(v string) []int {
	v = normalizeVer(v)
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, _ := strconv.Atoi(strings.TrimSpace(p))
		out = append(out, n)
	}
	return out
}
