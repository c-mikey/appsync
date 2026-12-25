//go:build windows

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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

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
	mu          sync.RWMutex
	apiBase     string
	webBase     string
	repo        string
	proxyFn     func() (*url.URL, error) // 测试可注入模拟代理
	state       SelfUpdateState
	last        *SelfUpdateInfo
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

// CleanupOldBinary 在每次启动时静默清理上一次自更新遗留的 .old / .new 临时可执行文件
func CleanupOldBinary() {
	exePath, err := os.Executable()
	if err != nil || exePath == "" {
		return
	}
	_ = os.Remove(exePath + ".old")
	_ = os.Remove(exePath + ".new")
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
	now := model.NowRFC3339()
	cur := m.GetCurrentVersion()

	m.mu.Lock()
	if m.state.Stage != "downloading" && m.state.Stage != "verifying" && m.state.Stage != "applying" {
		m.state = SelfUpdateState{Stage: "checking", Message: "正在检查 AppSync 新版本..."}
	}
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
	}

	friendly := formatFriendlyNetError(lastErr, detectedProxy)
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
		if fb, fbErr := m.checkViaWebRedirect(ctx, client, cur, now, ghToken); fbErr == nil {
			return fb, nil
		}
		return SelfUpdateInfo{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		info := SelfUpdateInfo{
			CurrentVersion: cur,
			LatestVersion:  cur,
			HasUpdate:      false,
			ReleaseURL:     fmt.Sprintf("https://github.com/%s/releases", repo),
			CheckedAt:      now,
			Note:           "当前已是最新版本（尚未发布更新的 Release）",
		}
		m.setUpToDate(info)
		return info, nil
	}
	if resp.StatusCode >= 400 {
		// 公共代理/无 Token 时 api.github.com 易触发 403/429 限流，无缝切到零限流 releases/latest 重定向通道
		if fb, fbErr := m.checkViaWebRedirect(ctx, client, cur, now, ghToken); fbErr == nil {
			return fb, nil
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
	var exeName, exeURL, exeDigest, sumsURL string
	var exeSize int64
	for _, a := range rel.Assets {
		low := strings.ToLower(a.Name)
		if strings.HasSuffix(low, ".exe") {
			if exeURL == "" || strings.Contains(low, "amd64") || strings.Contains(low, "appsync") {
				exeName = a.Name
				exeURL = a.BrowserDownloadURL
				exeSize = a.Size
				if strings.HasPrefix(strings.ToLower(a.Digest), "sha256:") {
					exeDigest = strings.TrimPrefix(strings.ToLower(a.Digest), "sha256:")
				}
			}
		} else if low == "sha256sums.txt" || strings.Contains(low, "sha256") {
			sumsURL = a.BrowserDownloadURL
		}
	}

	if exeDigest == "" && sumsURL != "" && exeName != "" {
		if sum, err := fetchExpectedSHA256(ctx, client, sumsURL, exeName, ghToken); err == nil {
			exeDigest = sum
		}
	}

	hasUpdate := latest != "" && CompareSemVer(latest, cur) > 0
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
	releaseURL := loc
	if strings.HasPrefix(releaseURL, "/") {
		releaseURL = webBase + releaseURL
	}

	assetName := fmt.Sprintf("AppSync-%s-windows-amd64.exe", tag)
	expectedSHA := ""
	sumsURL := fmt.Sprintf("%s/%s/releases/download/%s/SHA256SUMS.txt", webBase, repo, tag)
	if sumsReq, sErr := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil); sErr == nil {
		sumsReq.Header.Set("User-Agent", "AppSync-SelfUpdater/"+cur)
		if sumsResp, dErr := baseClient.Do(sumsReq); dErr == nil {
			if sumsResp.StatusCode < 400 {
				if raw, rErr := io.ReadAll(io.LimitReader(sumsResp.Body, 256*1024)); rErr == nil {
					if name, hash := findAssetInSHA256Sums(string(raw), ".exe", "windows"); name != "" {
						assetName = name
						expectedSHA = hash
					}
				}
			}
			sumsResp.Body.Close()
		}
	}

	downloadURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", webBase, repo, tag, assetName)
	hasUpdate := latest != "" && CompareSemVer(latest, cur) > 0
	note := "当前已是最新版本"
	if hasUpdate {
		note = fmt.Sprintf("发现新版本 v%s，支持一键下载校验并自动重启更新", latest)
	}
	info := SelfUpdateInfo{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		ReleaseTitle:   "AppSync " + tag,
		ReleaseNotes:   "通过零限流直连通道检测到官方新版本（支持 PE + SHA-256 完整校验与原地自动重启更新）。",
		ReleaseURL:     releaseURL,
		AssetName:      assetName,
		DownloadURL:    downloadURL,
		ExpectedSHA256: expectedSHA,
		CheckedAt:      now,
		Note:           note,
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

func findAssetInSHA256Sums(content, extSuffix, keyword string) (string, string) {
	content = strings.TrimPrefix(content, "\uFEFF")
	sc := bufio.NewScanner(strings.NewReader(content))
	var fallbackName, fallbackHash string
	for sc.Scan() {
		fields := strings.Fields(strings.TrimSpace(sc.Text()))
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		name := filepath.Base(strings.TrimPrefix(strings.TrimSpace(fields[1]), "*"))
		low := strings.ToLower(name)
		if len(hash) != 64 || !strings.HasSuffix(low, extSuffix) {
			continue
		}
		if keyword != "" && strings.Contains(low, strings.ToLower(keyword)) {
			return name, hash
		}
		if fallbackName == "" {
			fallbackName = name
			fallbackHash = hash
		}
	}
	return fallbackName, fallbackHash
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

	m.mu.Lock()
	m.state = SelfUpdateState{
		Stage:      "downloading",
		Progress:   2,
		Message:    fmt.Sprintf("正在下载 AppSync v%s...", info.LatestVersion),
		TotalBytes: info.AssetSize,
		Info:       info,
	}
	snap := m.state
	m.mu.Unlock()

	go m.runUpdatePipeline(*info, ghToken, onReadyToQuit)
	return snap, nil
}

func (m *Manager) runUpdatePipeline(info SelfUpdateInfo, ghToken string, onReadyToQuit func()) {
	exePath, err := os.Executable()
	if err != nil {
		m.setError("无法定位当前程序路径：" + err.Error())
		return
	}
	if resolved, rErr := filepath.EvalSymlinks(exePath); rErr == nil {
		exePath = resolved
	}
	newPath := exePath + ".new"
	oldPath := exePath + ".old"
	_ = os.Remove(newPath)

	// 1. 流式下载新版本可执行文件（自动在系统代理与直连之间回退重试）
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	attempts := m.buildAttemptClients(6 * time.Minute)
	var downloaded int64
	var actualSHA string
	var dlErr error
	var detectedProxy string
	for idx, att := range attempts {
		if att.proxyAddr != "" {
			detectedProxy = att.proxyAddr
		}
		if idx > 0 {
			m.updateStage("downloading", 5, fmt.Sprintf("切换直连通道重试下载 AppSync v%s...", info.LatestVersion))
			time.Sleep(800 * time.Millisecond)
		}
		downloaded, actualSHA, dlErr = m.downloadUpdateFile(ctx, att.client, info, ghToken, newPath)
		if dlErr == nil {
			break
		}
		_ = os.Remove(newPath)
	}
	if dlErr != nil {
		m.setError("下载更新包失败：" + formatFriendlyNetError(dlErr, detectedProxy))
		return
	}

	// 2. 完整性校验（PE MZ 文件头 + 合理体积 + SHA-256）
	m.updateStage("verifying", 92, "正在校验安装包完整性和 SHA-256 哈希...")
	if downloaded < 1<<20 {
		_ = os.Remove(newPath)
		m.setError("下载文件体积异常（不足 1MB），已出于安全中止更新")
		return
	}
	if !hasPEHeader(newPath) {
		_ = os.Remove(newPath)
		m.setError("下载文件不是有效的 Windows 可执行程序，已中止更新")
		return
	}
	if info.ExpectedSHA256 != "" && !strings.EqualFold(actualSHA, info.ExpectedSHA256) {
		_ = os.Remove(newPath)
		m.setError("SHA-256 校验不匹配，下载包可能损坏，已拒绝替换")
		return
	}

	// 3. Windows 运行中 .exe 原子替换（先将自身重命名为 .old，再将 .new 移入原路径）
	m.updateStage("applying", 96, "校验通过，正在原地替换程序文件...")
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		_ = os.Remove(newPath)
		m.setError("替换旧程序失败（请检查杀软拦截或目录权限）：" + err.Error())
		return
	}
	if err := os.Rename(newPath, exePath); err != nil {
		_ = os.Rename(oldPath, exePath)
		_ = os.Remove(newPath)
		m.setError("写入新程序失败，已自动回滚旧版：" + err.Error())
		return
	}

	// 4. 分离式等待旧进程完全退出后再拉起新版 AppSync（传入旧 PID，确保旧窗口彻底关闭、单实例锁彻底释放后再打开新版，绝不出现新旧双窗口并存）
	m.updateStage("restarting", 100, fmt.Sprintf("AppSync v%s 已就绪，正在关闭旧版并重启...", info.LatestVersion))
	if err := scheduleDetachedRelaunch(exePath, os.Getpid()); err != nil {
		cmd := exec.Command(exePath)
		cmd.Dir = filepath.Dir(exePath)
		if err2 := cmd.Start(); err2 != nil {
			m.setError("新版本已替换成功，但自动拉起失败，请手动双击打开 appsync.exe：" + err2.Error())
			return
		}
	}
	time.Sleep(250 * time.Millisecond)
	if onReadyToQuit != nil {
		go onReadyToQuit()
		// 兜底硬退出：防止 Wails/WebView2 退出消息在托盘或弹窗阻塞导致旧窗口僵死不关
		time.Sleep(1200 * time.Millisecond)
		os.Exit(0)
	} else {
		os.Exit(0)
	}
}

func (m *Manager) downloadUpdateFile(ctx context.Context, client *http.Client, info SelfUpdateInfo, ghToken, newPath string) (int64, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.DownloadURL, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", "AppSync-SelfUpdater/"+info.CurrentVersion)
	req.Header.Set("Accept", "application/octet-stream")
	if strings.TrimSpace(ghToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ghToken))
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = info.AssetSize
	}

	outFile, err := os.OpenFile(newPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, "", fmt.Errorf("写入更新文件失败（请确认所在目录有写权限）: %w", err)
	}

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var downloaded int64
	lastTick := time.Now()
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				outFile.Close()
				return 0, "", wErr
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if time.Since(lastTick) >= 120*time.Millisecond {
				lastTick = time.Now()
				pct := 15
				if total > 0 {
					pct = int(downloaded * 85 / total)
					if pct < 2 {
						pct = 2
					}
					if pct > 88 {
						pct = 88
					}
				}
				m.mu.Lock()
				m.state.Stage = "downloading"
				m.state.Progress = pct
				m.state.Downloaded = downloaded
				m.state.TotalBytes = total
				m.state.Message = fmt.Sprintf("正在下载 AppSync v%s（%.1f / %.1f MB）",
					info.LatestVersion, float64(downloaded)/(1024*1024), float64(max64(total, downloaded))/(1024*1024))
				m.mu.Unlock()
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			outFile.Close()
			return 0, "", rErr
		}
	}
	if err := outFile.Close(); err != nil {
		return 0, "", err
	}
	return downloaded, hex.EncodeToString(hasher.Sum(nil)), nil
}

func scheduleDetachedRelaunch(exePath string, oldPID int) error {
	safeExe := strings.ReplaceAll(exePath, "'", "''")
	safeDir := strings.ReplaceAll(filepath.Dir(exePath), "'", "''")
	// 轮询等待旧进程彻底退出（最多 8 秒），确保旧窗口、托盘图标与单实例互斥锁完全释放后再拉起新版
	ps := fmt.Sprintf(
		"$deadline=(Get-Date).AddSeconds(8); while((Get-Date) -lt $deadline){ if(-not (Get-Process -Id %d -ErrorAction SilentlyContinue)){ break }; Start-Sleep -Milliseconds 150 }; Start-Sleep -Milliseconds 200; Start-Process -FilePath '%s' -WorkingDirectory '%s'",
		oldPID, safeExe, safeDir,
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd.Start()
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
	m.state.Stage = "error"
	m.state.Error = msg
	m.state.Message = msg
	m.mu.Unlock()
}

func (m *Manager) updateStage(stage string, progress int, msg string) {
	m.mu.Lock()
	m.state.Stage = stage
	m.state.Progress = progress
	m.state.Message = msg
	m.mu.Unlock()
}

func hasPEHeader(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [2]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return hdr[0] == 'M' && hdr[1] == 'Z'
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

func normalizeVer(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// CompareSemVer 比较语义化版本号：a > b 返回 1，a < b 返回 -1，相等返回 0
func CompareSemVer(a, b string) int {
	pa := parseVerParts(a)
	pb := parseVerParts(b)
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
	return 0
}

func parseVerParts(v string) []int {
	v = normalizeVer(v)
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	raw := strings.Split(v, ".")
	out := make([]int, 0, len(raw))
	for _, p := range raw {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			n = 0
		}
		out = append(out, n)
	}
	return out
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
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
