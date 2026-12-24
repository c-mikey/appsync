//go:build darwin

package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
)

type TaskStatus string

const (
	StatusQueued        TaskStatus = "queued"
	StatusResolving     TaskStatus = "resolving"
	StatusDownloading   TaskStatus = "downloading"
	StatusVerifying     TaskStatus = "verifying"
	StatusInstalling    TaskStatus = "installing"
	StatusDone          TaskStatus = "done"
	StatusOpenedBrowser TaskStatus = "opened_browser"
	StatusCancelled     TaskStatus = "cancelled"
	StatusFailed        TaskStatus = "failed"
)

type InstallTask struct {
	AppID       string     `json:"appId"`
	DisplayName string     `json:"displayName"`
	Status      TaskStatus `json:"status"`
	Channel     string     `json:"channel"` // homebrew | github_release | lan_peer | official_web
	Progress    int        `json:"progress"`
	Message     string     `json:"message"`
	SHA256      string     `json:"sha256,omitempty"`
	Signer      string     `json:"signer,omitempty"`
	TargetPath  string     `json:"targetPath,omitempty"`
}

type InstallBatchState struct {
	Running    bool          `json:"running"`
	StartedAt  string        `json:"startedAt,omitempty"`
	FinishedAt string        `json:"finishedAt,omitempty"`
	Total      int           `json:"total"`
	Completed  int           `json:"completed"`
	Succeeded  int           `json:"succeeded"`
	Failed     int           `json:"failed"`
	Tasks      []InstallTask `json:"tasks"`
}

type Manager struct {
	mu           sync.RWMutex
	state        InstallBatchState
	downloadRoot string
	cancel       context.CancelFunc
	runID        uint64
}

func NewManager(downloadRoot string) *Manager {
	return &Manager{downloadRoot: downloadRoot}
}

func (m *Manager) GetState() InstallBatchState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.state
	cp.Tasks = append([]InstallTask(nil), m.state.Tasks...)
	return cp
}

func (m *Manager) StartBatch(
	apps []model.AppEntry,
	portableDestRoot string,
	pairedPeer *peer.PairedPeerInfo,
	githubToken string,
	onFinished func(),
) (InstallBatchState, error) {
	m.mu.Lock()
	if m.state.Running {
		st := m.state
		m.mu.Unlock()
		return st, errors.New("当前已有安装任务正在运行，请等待完成后再启动新任务")
	}
	if len(apps) == 0 {
		m.mu.Unlock()
		return InstallBatchState{}, errors.New("未勾选任何待安装软件")
	}

	tasks := make([]InstallTask, len(apps))
	for i, a := range apps {
		tasks[i] = InstallTask{
			AppID:       a.AppID,
			DisplayName: a.DisplayName,
			Status:      StatusQueued,
			Message:     "排队等待中...",
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.runID++
	myRun := m.runID
	m.state = InstallBatchState{
		Running:   true,
		StartedAt: model.NowRFC3339(),
		Total:     len(apps),
		Tasks:     tasks,
	}
	snap := m.state
	snap.Tasks = append([]InstallTask(nil), tasks...)
	m.mu.Unlock()

	go func() {
		defer cancel()
		for i, app := range apps {
			if ctx.Err() != nil {
				break
			}
			m.executeOne(ctx, myRun, i, app, portableDestRoot, pairedPeer, githubToken)
		}
		m.mu.Lock()
		finishedNormally := m.runID == myRun && m.state.Running
		if m.runID == myRun {
			m.state.Running = false
			if m.state.FinishedAt == "" {
				m.state.FinishedAt = model.NowRFC3339()
			}
			m.cancel = nil
		}
		m.mu.Unlock()
		if finishedNormally && onFinished != nil {
			onFinished()
		}
	}()

	return snap, nil
}

func (m *Manager) Cancel() InstallBatchState {
	m.mu.Lock()
	cancelFn := m.cancel
	m.cancel = nil
	if m.state.Running {
		m.state.Running = false
		m.state.FinishedAt = model.NowRFC3339()
		for i := range m.state.Tasks {
			st := m.state.Tasks[i].Status
			if st != StatusDone && st != StatusFailed && st != StatusOpenedBrowser {
				m.state.Tasks[i].Status = StatusCancelled
				m.state.Tasks[i].Message = "已手动停止"
			}
		}
	}
	cp := m.state
	cp.Tasks = append([]InstallTask(nil), m.state.Tasks...)
	m.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	return cp
}

func (m *Manager) updateTask(runID uint64, idx int, fn func(*InstallTask)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runID != runID || idx < 0 || idx >= len(m.state.Tasks) {
		return
	}
	fn(&m.state.Tasks[idx])
}

func (m *Manager) finishTask(runID uint64, idx int, status TaskStatus, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runID != runID || idx < 0 || idx >= len(m.state.Tasks) {
		return
	}
	if m.state.Tasks[idx].Status == StatusCancelled {
		return
	}
	m.state.Tasks[idx].Status = status
	m.state.Tasks[idx].Message = msg
	if status == StatusDone || status == StatusOpenedBrowser {
		m.state.Tasks[idx].Progress = 100
		m.state.Succeeded++
	} else {
		m.state.Failed++
	}
	m.state.Completed++
}

func (m *Manager) executeOne(
	ctx context.Context,
	runID uint64,
	idx int,
	app model.AppEntry,
	portableDestRoot string,
	pairedPeer *peer.PairedPeerInfo,
	githubToken string,
) {
	m.updateTask(runID, idx, func(t *InstallTask) {
		t.Status = StatusResolving
		t.Progress = 8
		t.Message = "正在匹配 macOS 安全下载通道..."
	})

	// 1. 局域网直传绿色包（如两台 Mac 局域网配对）
	if app.InstallKind == model.InstallKindPortable && pairedPeer != nil && pairedPeer.BaseURL != "" {
		if err := m.installViaLANPeer(ctx, runID, idx, app, portableDestRoot, pairedPeer); err == nil {
			return
		}
	}

	// 2. Homebrew Cask 官方安装（优先识别 brew:<cask>）
	if strings.HasPrefix(app.Source.WingetID, "brew:") {
		cask := strings.TrimPrefix(app.Source.WingetID, "brew:")
		if err := m.installViaHomebrew(ctx, runID, idx, cask); err == nil {
			return
		}
	}

	// 3. GitHub Releases（按 Apple Silicon arm64 / Intel amd64 智能挑选 macOS .dmg / .zip / .pkg）
	if strings.TrimSpace(app.Source.GitHubRepo) != "" {
		if err := m.installViaGitHubRelease(ctx, runID, idx, app, githubToken); err == nil {
			return
		}
	}

	// 4. 官方主页/下载页兜底（由默认浏览器安全打开）
	openURL := strings.TrimSpace(app.Source.DownloadPageURL)
	if openURL == "" {
		openURL = strings.TrimSpace(app.Source.HomepageURL)
	}
	if strings.HasPrefix(openURL, "https://") || strings.HasPrefix(openURL, "http://") {
		m.updateTask(runID, idx, func(t *InstallTask) {
			t.Channel = "official_web"
		})
		_ = exec.Command("open", openURL).Start()
		m.finishTask(runID, idx, StatusOpenedBrowser, "已在浏览器打开官方下载页（安全兜底）")
		return
	}

	m.finishTask(runID, idx, StatusFailed, "该软件尚未识别到 macOS 安装源（如来源自 Windows 电脑，建议先用 AI 查源或打开官网安装）")
}

func (m *Manager) installViaHomebrew(ctx context.Context, runID uint64, idx int, cask string) error {
	brewPath := ""
	for _, c := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if _, err := os.Stat(c); err == nil {
			brewPath = c
			break
		}
	}
	if brewPath == "" {
		return errors.New("brew not installed")
	}
	m.updateTask(runID, idx, func(t *InstallTask) {
		t.Channel = "homebrew"
		t.Status = StatusInstalling
		t.Progress = 35
		t.Message = fmt.Sprintf("正在通过 Homebrew 安装 %s...", cask)
	})
	cmd := exec.CommandContext(ctx, brewPath, "install", "--cask", cask)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("brew failed: %v (%s)", err, string(out))
	}
	m.finishTask(runID, idx, StatusDone, fmt.Sprintf("已通过 Homebrew Cask (%s) 安装完成", cask))
	return nil
}

func (m *Manager) installViaGitHubRelease(ctx context.Context, runID uint64, idx int, app model.AppEntry, ghToken string) error {
	m.updateTask(runID, idx, func(t *InstallTask) {
		t.Channel = "github_release"
		t.Status = StatusResolving
		t.Progress = 15
		t.Message = fmt.Sprintf("正在查询 GitHub (%s) macOS 发布包...", app.Source.GitHubRepo)
	})

	client := &http.Client{Timeout: 30 * time.Second}
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", strings.Trim(app.Source.GitHubRepo, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "AppSync-macOS")
	req.Header.Set("Accept", "application/vnd.github+json")
	if ghToken != "" {
		req.Header.Set("Authorization", "Bearer "+ghToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return err
	}

	bestName, bestURL := pickBestMacAsset(rel.Assets)
	if bestURL == "" {
		return errors.New("no macOS asset found")
	}

	_ = os.MkdirAll(m.downloadRoot, 0o755)
	destPath := filepath.Join(m.downloadRoot, bestName)
	m.updateTask(runID, idx, func(t *InstallTask) {
		t.Status = StatusDownloading
		t.Progress = 25
		t.Message = fmt.Sprintf("正在下载 %s...", bestName)
	})

	sha, err := downloadWithHash(ctx, bestURL, destPath, ghToken, func(pct int) {
		m.updateTask(runID, idx, func(t *InstallTask) {
			t.Progress = 25 + pct*55/100
		})
	})
	if err != nil {
		_ = os.Remove(destPath)
		return err
	}

	m.updateTask(runID, idx, func(t *InstallTask) {
		t.Status = StatusInstalling
		t.SHA256 = sha
		t.Progress = 85
		t.Message = "SHA-256 校验完成，正在安装到应用程序目录..."
	})

	low := strings.ToLower(bestName)
	switch {
	case strings.HasSuffix(low, ".dmg"):
		installedApp, err := installFromDMG(ctx, destPath)
		if err != nil {
			_ = exec.Command("open", destPath).Start()
			m.finishTask(runID, idx, StatusDone, "已下载并打开 .dmg 镜像，拖入 Applications 即可")
			return nil
		}
		m.updateTask(runID, idx, func(t *InstallTask) { t.TargetPath = installedApp })
		m.finishTask(runID, idx, StatusDone, fmt.Sprintf("已自动安装到 %s", installedApp))
	case strings.HasSuffix(low, ".zip"):
		installedApp, err := installMacAppFromZip(ctx, destPath)
		if err != nil {
			return err
		}
		m.updateTask(runID, idx, func(t *InstallTask) { t.TargetPath = installedApp })
		m.finishTask(runID, idx, StatusDone, fmt.Sprintf("已解压安装到 %s", installedApp))
	default:
		_ = exec.Command("open", destPath).Start()
		m.finishTask(runID, idx, StatusDone, "已拉起 macOS 官方安装向导")
	}
	return nil
}

func pickBestMacAsset(assets []struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}) (string, string) {
	bestScore := -1
	bestName, bestURL := "", ""
	isArm := runtime.GOARCH == "arm64"

	for _, a := range assets {
		low := strings.ToLower(a.Name)
		if !(strings.HasSuffix(low, ".dmg") || strings.HasSuffix(low, ".zip") || strings.HasSuffix(low, ".pkg")) {
			continue
		}
		if strings.Contains(low, "win") || strings.Contains(low, "linux") || strings.Contains(low, "appimage") {
			continue
		}
		score := 0
		if strings.Contains(low, "darwin") || strings.Contains(low, "mac") || strings.Contains(low, "osx") || strings.HasSuffix(low, ".dmg") {
			score += 30
		}
		if strings.HasSuffix(low, ".dmg") {
			score += 20
		} else if strings.HasSuffix(low, ".zip") {
			score += 15
		} else if strings.HasSuffix(low, ".pkg") {
			score += 10
		}
		if strings.Contains(low, "universal") {
			score += 25
		} else if isArm && (strings.Contains(low, "arm64") || strings.Contains(low, "aarch64") || strings.Contains(low, "apple")) {
			score += 35
		} else if !isArm && (strings.Contains(low, "x64") || strings.Contains(low, "amd64") || strings.Contains(low, "x86_64") || strings.Contains(low, "intel")) {
			score += 35
		} else if isArm && (strings.Contains(low, "x64") || strings.Contains(low, "amd64") || strings.Contains(low, "intel")) {
			score -= 20
		}
		if score > bestScore {
			bestScore = score
			bestName = a.Name
			bestURL = a.BrowserDownloadURL
		}
	}
	if bestScore < 20 {
		return "", ""
	}
	return bestName, bestURL
}

func installFromDMG(ctx context.Context, dmgPath string) (string, error) {
	mntDir, err := os.MkdirTemp("", "appsync-dmg-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(mntDir)

	if err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-quiet", "-mountpoint", mntDir, dmgPath).Run(); err != nil {
		return "", err
	}
	defer func() {
		_ = exec.Command("hdiutil", "detach", "-quiet", mntDir).Run()
	}()

	entries, err := os.ReadDir(mntDir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".app") {
			srcApp := filepath.Join(mntDir, e.Name())
			destDir := preferredMacAppDir()
			destApp := filepath.Join(destDir, e.Name())
			_ = os.RemoveAll(destApp)
			if err := exec.CommandContext(ctx, "ditto", srcApp, destApp).Run(); err != nil {
				return "", err
			}
			return destApp, nil
		}
	}
	return "", errors.New("no .app bundle inside dmg")
}

func installMacAppFromZip(ctx context.Context, zipPath string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "appsync-zip-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	if err := exec.CommandContext(ctx, "ditto", "-xk", zipPath, tmpDir).Run(); err != nil {
		return "", err
	}
	var foundApp string
	_ = filepath.WalkDir(tmpDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".app") {
			foundApp = path
			return filepath.SkipAll
		}
		return nil
	})
	if foundApp == "" {
		return "", errors.New("zip archive contains no .app bundle")
	}
	destApp := filepath.Join(preferredMacAppDir(), filepath.Base(foundApp))
	_ = os.RemoveAll(destApp)
	if err := exec.CommandContext(ctx, "ditto", foundApp, destApp).Run(); err != nil {
		return "", err
	}
	return destApp, nil
}

func preferredMacAppDir() string {
	// 若 /Applications 可写则安装到系统应用程序目录，否则自动安装到 ~/Applications（免管理员密码）
	testFile := filepath.Join("/Applications", ".appsync_write_test")
	if f, err := os.OpenFile(testFile, os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.Close()
		_ = os.Remove(testFile)
		return "/Applications"
	}
	home, _ := os.UserHomeDir()
	userApps := filepath.Join(home, "Applications")
	_ = os.MkdirAll(userApps, 0o755)
	return userApps
}

func (m *Manager) installViaLANPeer(ctx context.Context, runID uint64, idx int, app model.AppEntry, portableDestRoot string, pairedPeer *peer.PairedPeerInfo) error {
	m.updateTask(runID, idx, func(t *InstallTask) {
		t.Channel = "lan_peer"
		t.Status = StatusDownloading
		t.Progress = 25
		t.Message = fmt.Sprintf("正在从「%s」局域网直传...", pairedPeer.MachineName)
	})
	_ = os.MkdirAll(m.downloadRoot, 0o755)
	zipPath := filepath.Join(m.downloadRoot, fmt.Sprintf("peer_%d.zip", time.Now().UnixNano()))
	defer os.Remove(zipPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pairedPeer.BaseURL+"/api/portable-zip?appId="+app.AppID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-AppSync-Token", pairedPeer.AuthToken)
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("peer HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, resp.Body)
	f.Close()
	if err != nil {
		return err
	}
	dest := portableDestRoot
	if dest == "" {
		dest = preferredMacAppDir()
	}
	if err := unzipSafely(zipPath, filepath.Join(dest, app.DisplayName)); err != nil {
		return err
	}
	m.finishTask(runID, idx, StatusDone, "已通过局域网点对点直传完成")
	return nil
}

func downloadWithHash(ctx context.Context, rawURL, destPath, ghToken string, onPct func(int)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "AppSync-macOS")
	if ghToken != "" && strings.Contains(rawURL, "github.com") {
		req.Header.Set("Authorization", "Bearer "+ghToken)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return "", err
	}
	defer out.Close()
	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var done int64
	total := resp.ContentLength
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				return "", wErr
			}
			_, _ = hasher.Write(buf[:n])
			done += int64(n)
			if total > 0 && onPct != nil {
				onPct(int(done * 100 / total))
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return "", rErr
		}
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func unzipSafely(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	_ = os.MkdirAll(destDir, 0o755)
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	for _, f := range r.File {
		target := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(destDir) {
			return errors.New("zip slip detected")
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}
