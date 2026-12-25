//go:build windows

package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
)

// TaskStatus 单个安装任务实时状态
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

// InstallTask 单个软件的安装进度快照
type InstallTask struct {
	AppID       string     `json:"appId"`
	DisplayName string     `json:"displayName"`
	Status      TaskStatus `json:"status"`
	Channel     string     `json:"channel"` // winget | github_release | lan_peer | official_web
	Progress    int        `json:"progress"`
	Message     string     `json:"message"`
	SHA256      string     `json:"sha256,omitempty"`
	Signer      string     `json:"signer,omitempty"`
	TargetPath  string     `json:"targetPath,omitempty"`
}

// InstallBatchState 一批同步安装任务的整体进度
type InstallBatchState struct {
	Running     bool          `json:"running"`
	StartedAt   string        `json:"startedAt,omitempty"`
	FinishedAt  string        `json:"finishedAt,omitempty"`
	Total       int           `json:"total"`
	Completed   int           `json:"completed"`
	Succeeded   int           `json:"succeeded"`
	Failed      int           `json:"failed"`
	Tasks       []InstallTask `json:"tasks"`
}

// Manager 管理异步安装队列与进度查询
type Manager struct {
	mu           sync.RWMutex
	state        InstallBatchState
	downloadRoot string
	targetDirs   map[string]string // appId -> 原地升级目标目录（避免绿色版升级解压到错误目录）
	cancel       context.CancelFunc
	runID        uint64
}

func NewManager(downloadRoot string) *Manager {
	return &Manager{downloadRoot: downloadRoot, targetDirs: make(map[string]string)}
}

// SetTargetDir 为指定软件登记原地升级安装目录（仅本机内存，用于绿色版覆盖升级）
func (m *Manager) SetTargetDir(appID, rawDir string) {
	if appID == "" || strings.TrimSpace(rawDir) == "" {
		return
	}
	m.mu.Lock()
	if m.targetDirs == nil {
		m.targetDirs = make(map[string]string)
	}
	m.targetDirs[appID] = rawDir
	m.mu.Unlock()
}

func (m *Manager) getTargetDir(appID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.targetDirs == nil {
		return ""
	}
	return m.targetDirs[appID]
}

func (m *Manager) GetState() InstallBatchState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.state
	cp.Tasks = append([]InstallTask(nil), m.state.Tasks...)
	return cp
}

// StartBatch 启动一批勾选软件的安全下载、核验与安装流程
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

// Cancel 手动停止当前正在进行的升级/安装任务（立刻中断下载、释放锁并清理未完成状态）
func (m *Manager) Cancel() InstallBatchState {
	m.mu.Lock()
	cancelFn := m.cancel
	m.cancel = nil
	if m.state.Running {
		m.state.Running = false
		m.state.FinishedAt = model.NowRFC3339()
		for i := range m.state.Tasks {
			st := m.state.Tasks[i].Status
			if st != StatusDone && st != StatusOpenedBrowser && st != StatusFailed && st != StatusCancelled {
				m.state.Tasks[i].Status = StatusCancelled
				m.state.Tasks[i].Message = "已由用户手动停止"
				m.state.Completed++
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

func (m *Manager) updateTaskForRun(runID uint64, idx int, fn func(t *InstallTask)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runID != runID || !m.state.Running {
		return
	}
	if idx >= 0 && idx < len(m.state.Tasks) {
		fn(&m.state.Tasks[idx])
	}
}

func (m *Manager) updateTask(idx int, fn func(t *InstallTask)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.state.Running {
		return
	}
	if idx >= 0 && idx < len(m.state.Tasks) {
		fn(&m.state.Tasks[idx])
	}
}

func (m *Manager) markFinished(idx int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.state.Running {
		return
	}
	m.state.Completed++
	if ok {
		m.state.Succeeded++
	} else {
		m.state.Failed++
	}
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
	_ = runID
	if ctx.Err() != nil {
		return
	}
	src := app.Source

	// 通道 0：若软件已锁定自定义来源或带有私有云兜底包（GitHub Releases Assets），优先从用户私有备份库还原
	if app.BackupAsset != nil && app.BackupAsset.APIURL != "" && (app.CustomLocked || (src.WingetID == "" && src.GitHubRepo == "")) {
		if err := m.installFromPrivateVault(ctx, idx, app, portableDestRoot, githubToken); err == nil {
			m.markFinished(idx, true)
			return
		} else if ctx.Err() != nil {
			return
		}
	}

	// 通道 1：若为绿色免安装版且对方电脑已通过局域网/Tailscale 配对直连，优先点对点极速直传
	if app.InstallKind == model.InstallKindPortable && pairedPeer != nil && pairedPeer.BaseURL != "" && pairedPeer.AuthToken != "" {
		if err := m.installFromLANPeer(ctx, idx, app, portableDestRoot, *pairedPeer); err == nil {
			m.markFinished(idx, true)
			return
		} else if ctx.Err() != nil {
			return
		}
	}

	// 通道 2：官方 GitHub Releases（若已识别 GitHub 仓库，优先于可能残缺的 Winget 直接拉取官方正式版并校验 SHA-256）
	if !app.CustomLocked && src.GitHubRepo != "" {
		if err := m.installFromGitHubRelease(ctx, idx, app, portableDestRoot, githubToken); err == nil {
			m.markFinished(idx, true)
			return
		} else if ctx.Err() != nil {
			return
		} else if src.WingetID == "" && src.HomepageURL == "" && src.DownloadPageURL == "" && app.BackupAsset == nil {
			m.updateTask(idx, func(t *InstallTask) {
				t.Status = StatusFailed
				t.Message = "GitHub Releases 安装失败：" + err.Error()
			})
			m.markFinished(idx, false)
			return
		}
	}

	// 通道 3：官方 Winget 源（若锁定自定义来源则跳过官版）
	if !app.CustomLocked && src.WingetID != "" {
		if err := m.installViaWinget(ctx, idx, src.WingetID); err == nil {
			m.markFinished(idx, true)
			return
		} else if ctx.Err() != nil {
			return
		} else if src.HomepageURL == "" && src.DownloadPageURL == "" && app.BackupAsset == nil {
			m.updateTask(idx, func(t *InstallTask) {
				t.Status = StatusFailed
				t.Message = "Winget 安装失败：" + err.Error()
			})
			m.markFinished(idx, false)
			return
		}
	}

	// 通道 3B：私有云兜底包作为最终二进制兜底
	if app.BackupAsset != nil && app.BackupAsset.APIURL != "" {
		if err := m.installFromPrivateVault(ctx, idx, app, portableDestRoot, githubToken); err == nil {
			m.markFinished(idx, true)
			return
		} else if ctx.Err() != nil {
			return
		}
	}

	if ctx.Err() != nil {
		return
	}

	// 通道 4：官网或已记清的网盘/下载页兜底（自动跳过机器 manifest 接口，打开浏览器供用户确认）
	openURL := strings.TrimSpace(src.DownloadPageURL)
	if openURL == "" || scanner.IsMachineUpdaterURL(openURL) {
		openURL = strings.TrimSpace(src.HomepageURL)
	}
	if scanner.IsMachineUpdaterURL(openURL) {
		openURL = ""
	}
	if strings.HasPrefix(openURL, "http://") || strings.HasPrefix(openURL, "https://") {
		note := "已在浏览器打开官方/来源下载页：" + openURL
		if src.ShareCode != "" {
			note += "（提取码：" + src.ShareCode + "）"
		}
		m.updateTask(idx, func(t *InstallTask) {
			t.Channel = "official_web"
			t.Status = StatusOpenedBrowser
			t.Progress = 100
			t.Message = note
		})
		_ = openURLInBrowser(openURL)
		m.markFinished(idx, true)
		return
	}

	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusFailed
		t.Message = "缺少可用下载源（请先在源电脑执行「AI 查源」/「备份兜底包」，或通过局域网配对直传）"
	})
	m.markFinished(idx, false)
}

func (m *Manager) installFromPrivateVault(
	ctx context.Context,
	idx int,
	app model.AppEntry,
	portableDestRoot string,
	githubToken string,
) error {
	if strings.TrimSpace(githubToken) == "" {
		return errors.New("下载私有兜底包需要在「设置」中填入 GitHub Token")
	}
	asset := app.BackupAsset
	m.updateTask(idx, func(t *InstallTask) {
		t.Channel = "private_vault"
		t.Status = StatusDownloading
		t.Progress = 15
		t.Message = fmt.Sprintf("正在从你的私有仓库兜底包拉取 %s...", asset.AssetName)
	})

	dlDir := filepath.Join(m.downloadRoot, "vault-restore")
	_ = os.MkdirAll(dlDir, 0o755)
	localFile := filepath.Join(dlDir, asset.AssetName)

	headers := map[string]string{
		"Authorization": "Bearer " + githubToken,
		"Accept":        "application/octet-stream",
	}
	if err := m.downloadFileWithProgress(ctx, idx, asset.APIURL, headers, localFile); err != nil {
		return err
	}

	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusVerifying
		t.Progress = 85
		t.Message = "正在核验私有兜底包 SHA-256 完整性..."
	})
	sum, _ := fileSHA256(localFile)
	if asset.SHA256 != "" && !strings.EqualFold(sum, asset.SHA256) {
		return errors.New("私有兜底包 SHA-256 校验不一致，已中止安装")
	}

	ext := strings.ToLower(filepath.Ext(localFile))
	if ext == ".zip" {
		destDir := filepath.Join(portableDestRoot, safeFileName(app.DisplayName))
		if err := extractZipSafely(localFile, destDir); err != nil {
			return err
		}
		m.updateTask(idx, func(t *InstallTask) {
			t.Status = StatusDone
			t.Progress = 100
			t.SHA256 = sum
			t.TargetPath = destDir
			t.Message = fmt.Sprintf("已从私有云兜底包还原并解压至 %s", destDir)
		})
		return nil
	}

	if err := launchInstallerAndWait(ctx, localFile); err != nil {
		return err
	}
	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusDone
		t.Progress = 100
		t.SHA256 = sum
		t.TargetPath = localFile
		t.Message = "已通过私有云兜底安装包完成安装"
	})
	return nil
}

func (m *Manager) installViaWinget(ctx context.Context, idx int, wingetID string) error {
	m.updateTask(idx, func(t *InstallTask) {
		t.Channel = "winget"
		t.Status = StatusInstalling
		t.Progress = 30
		t.Message = fmt.Sprintf("正在通过 Winget 安装 %s...", wingetID)
	})

	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(
		cctx, "winget", "install",
		"--id", wingetID,
		"-e",
		"--accept-package-agreements",
		"--accept-source-agreements",
		"--disable-interactivity",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if runes := []rune(msg); len(runes) > 160 {
			msg = string(runes[:160]) + "..."
		}
		return fmt.Errorf("%v (%s)", err, msg)
	}

	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusDone
		t.Progress = 100
		t.Message = fmt.Sprintf("Winget 安装成功（%s）", wingetID)
	})
	return nil
}

type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

func (m *Manager) installFromGitHubRelease(ctx context.Context, idx int, app model.AppEntry, portableDestRoot, githubToken string) error {
	repo := strings.TrimSpace(app.Source.GitHubRepo)
	m.updateTask(idx, func(t *InstallTask) {
		t.Channel = "github_release"
		t.Status = StatusResolving
		t.Progress = 10
		t.Message = fmt.Sprintf("正在查询 GitHub %s 最新正式版...", repo)
	})

	rel, err := netutil.ResolveGitHubLatestRelease(ctx, repo, githubToken)
	if err != nil {
		return fmt.Errorf("访问 GitHub Releases 失败（请检查网络/代理）: %w", err)
	}
	bestName, bestURL := PickBestWindowsAsset(ghReleaseFromNetutil(rel))
	if bestURL == "" {
		return errors.New("最新 Release 中未找到适配 Windows x64 的安装包或压缩包")
	}

	dlDir := filepath.Join(m.downloadRoot, safeFileName(app.AppID))
	_ = os.MkdirAll(dlDir, 0o755)
	localFile := filepath.Join(dlDir, bestName)

	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusDownloading
		t.Progress = 20
		t.Message = fmt.Sprintf("正在下载 %s (%s)...", bestName, rel.TagName)
	})
	if err := m.downloadFileWithProgress(ctx, idx, bestURL, nil, localFile); err != nil {
		return err
	}

	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusVerifying
		t.Progress = 82
		t.Message = "正在计算 SHA-256 并校验离线数字签名..."
	})
	sum, _ := fileSHA256(localFile)
	signer := readOfflineSigner(ctx, localFile)
	m.updateTask(idx, func(t *InstallTask) {
		t.SHA256 = sum
		t.Signer = signer
	})

	ext := strings.ToLower(filepath.Ext(localFile))
	if ext == ".zip" {
		// 先检查压缩包内是否其实装了一个标准安装程序（如 Setup.exe / *.msi），若是则解压到临时目录后直接拉起安装向导
		if embeddedInstaller := detectInstallerInsideZip(localFile); embeddedInstaller != "" {
			stageDir := filepath.Join(dlDir, "unpacked-installer")
			_ = os.RemoveAll(stageDir)
			if err := extractZipSafely(localFile, stageDir); err != nil {
				return err
			}
			instPath := filepath.Join(stageDir, filepath.FromSlash(embeddedInstaller))
			m.updateTask(idx, func(t *InstallTask) {
				t.Status = StatusInstalling
				t.Progress = 90
				t.Message = fmt.Sprintf("检测到压缩包内置安装程序 %s，正在拉起安装...", filepath.Base(instPath))
			})
			if err := launchInstallerAndWait(ctx, instPath); err != nil {
				return err
			}
			m.updateTask(idx, func(t *InstallTask) {
				t.Status = StatusDone
				t.Progress = 100
				t.TargetPath = instPath
				t.Message = fmt.Sprintf("安装完成（%s %s）", app.DisplayName, rel.TagName)
			})
			return nil
		}

		// 若为本机已有绿色软件原地升级，优先覆盖原安装目录；否则解压到便携根目录
		destDir := m.getTargetDir(app.AppID)
		if destDir == "" {
			destDir = filepath.Join(portableDestRoot, safeFileName(app.DisplayName))
		}
		m.updateTask(idx, func(t *InstallTask) {
			t.Status = StatusInstalling
			t.Progress = 90
			t.Message = "正在解压安装到 " + destDir
		})
		if err := extractZipSafely(localFile, destDir); err != nil {
			return err
		}
		m.updateTask(idx, func(t *InstallTask) {
			t.Status = StatusDone
			t.Progress = 100
			t.TargetPath = destDir
			t.Message = fmt.Sprintf("已安装 %s (%s) 至 %s", app.DisplayName, rel.TagName, destDir)
		})
		return nil
	}

	// .exe 或 .msi 安装程序
	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusInstalling
		t.Progress = 90
		t.Message = "已通过核验，正在启动官方安装程序（请在弹窗中确认）..."
	})
	if err := launchInstallerAndWait(ctx, localFile); err != nil {
		return err
	}
	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusDone
		t.Progress = 100
		t.TargetPath = localFile
		t.Message = fmt.Sprintf("安装完成（%s %s）", app.DisplayName, rel.TagName)
	})
	return nil
}

func ghReleaseFromNetutil(r *netutil.GitHubRelease) ghRelease {
	out := ghRelease{TagName: r.TagName}
	for _, a := range r.Assets {
		out.Assets = append(out.Assets, struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
		}{
			Name:               a.Name,
			BrowserDownloadURL: a.BrowserDownloadURL,
			Size:               a.Size,
		})
	}
	return out
}

// detectInstallerInsideZip 若 ZIP 内仅包含 1 个标准安装程序（如 Setup.exe / Installer.exe / .msi）则返回其相对路径
func detectInstallerInsideZip(zipPath string) string {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return ""
	}
	defer r.Close()
	var installerCand string
	exeCount := 0
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		low := strings.ToLower(filepath.Base(f.Name))
		if strings.HasSuffix(low, ".msi") {
			return f.Name
		}
		if strings.HasSuffix(low, ".exe") {
			exeCount++
			if strings.Contains(low, "setup") || strings.Contains(low, "installer") || strings.Contains(low, "install") {
				installerCand = f.Name
			}
		}
	}
	if exeCount == 1 && installerCand != "" {
		return installerCand
	}
	return ""
}

func (m *Manager) installFromLANPeer(
	ctx context.Context,
	idx int,
	app model.AppEntry,
	portableDestRoot string,
	p peer.PairedPeerInfo,
) error {
	m.updateTask(idx, func(t *InstallTask) {
		t.Channel = "lan_peer"
		t.Status = StatusDownloading
		t.Progress = 15
		t.Message = fmt.Sprintf("正在从已配对电脑「%s」直传绿色版软件...", p.MachineName)
	})

	dlDir := filepath.Join(m.downloadRoot, "peer-transfer")
	_ = os.MkdirAll(dlDir, 0o755)
	zipPath := filepath.Join(dlDir, safeFileName(app.AppID)+".zip")

	url := fmt.Sprintf("%s/api/portable-zip?appId=%s", p.BaseURL, app.AppID)
	headers := map[string]string{"X-AppSync-Token": p.AuthToken}
	if err := m.downloadFileWithProgress(ctx, idx, url, headers, zipPath); err != nil {
		return err
	}

	destDir := filepath.Join(portableDestRoot, safeFileName(app.DisplayName))
	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusInstalling
		t.Progress = 90
		t.Message = "直传完成，正在解压到 " + destDir
	})
	if err := extractZipSafely(zipPath, destDir); err != nil {
		return err
	}
	sum, _ := fileSHA256(zipPath)
	m.updateTask(idx, func(t *InstallTask) {
		t.Status = StatusDone
		t.Progress = 100
		t.SHA256 = sum
		t.TargetPath = destDir
		t.Message = fmt.Sprintf("已从「%s」局域网直传并解压到 %s", p.MachineName, destDir)
	})
	return nil
}

// PickBestWindowsAsset 智能从 GitHub Release 附件中挑选最适合 Windows x64 的安装包/绿色压缩包
func PickBestWindowsAsset(rel ghRelease) (string, string) {
	bestScore := -1
	bestName, bestURL := "", ""

	for _, a := range rel.Assets {
		low := strings.ToLower(a.Name)
		// 严格排除非 Windows 平台与校验文件
		if strings.HasSuffix(low, ".dmg") || strings.HasSuffix(low, ".pkg") ||
			strings.HasSuffix(low, ".appimage") || strings.HasSuffix(low, ".deb") ||
			strings.HasSuffix(low, ".rpm") || strings.HasSuffix(low, ".tar.gz") ||
			strings.HasSuffix(low, ".tar.xz") || strings.HasSuffix(low, ".sha256") ||
			strings.HasSuffix(low, ".sig") || strings.HasSuffix(low, ".asc") ||
			strings.HasSuffix(low, ".blockmap") || strings.HasSuffix(low, ".yml") ||
			strings.Contains(low, "darwin") || strings.Contains(low, "macos") ||
			strings.Contains(low, "linux") || strings.Contains(low, "arm64") ||
			strings.Contains(low, "aarch64") {
			continue
		}

		ext := filepath.Ext(low)
		if ext != ".exe" && ext != ".msi" && ext != ".zip" {
			continue
		}

		score := 10
		if strings.Contains(low, "win") {
			score += 25
		}
		if strings.Contains(low, "x64") || strings.Contains(low, "amd64") || strings.Contains(low, "x86_64") || strings.Contains(low, "64") {
			score += 20
		}
		if strings.Contains(low, "setup") || strings.Contains(low, "installer") || ext == ".msi" {
			score += 15
		}
		if ext == ".exe" {
			score += 10
		}
		if strings.Contains(low, "x86") || strings.Contains(low, "386") || strings.Contains(low, "ia32") {
			score -= 10
		}
		if score > bestScore {
			bestScore = score
			bestName = a.Name
			bestURL = a.BrowserDownloadURL
		}
	}
	return bestName, bestURL
}

func (m *Manager) downloadFileWithProgress(
	ctx context.Context,
	idx int,
	url string,
	headers map[string]string,
	destPath string,
) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	// 自动在系统代理与直连双通道之间容错下载
	resp, err := netutil.DoWithFallback(cctx, 10*time.Minute, func(rctx context.Context) (*http.Request, error) {
		req, rErr := http.NewRequestWithContext(rctx, http.MethodGet, url, nil)
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("User-Agent", "AppSync-Windows/1.0")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			_ = os.Remove(destPath)
		}
	}()

	total := resp.ContentLength
	var written int64
	buf := make([]byte, 32*1024)
	lastTick := time.Now()
	for {
		if cctx.Err() != nil {
			return cctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return wErr
			}
			written += int64(n)
			if total > 0 && time.Since(lastTick) > 250*time.Millisecond {
				pct := 20 + int(float64(written)/float64(total)*60)
				if pct > 80 {
					pct = 80
				}
				m.updateTask(idx, func(t *InstallTask) { t.Progress = pct })
				lastTick = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	ok = true
	return nil
}

// extractZipSafely 防 Zip-Slip 路径穿越的安全解压
func extractZipSafely(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)

	for _, f := range r.File {
		target := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) &&
			filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("检测到不安全的压缩包路径（Zip-Slip 拦截）: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		outFile, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func launchInstallerAndWait(ctx context.Context, filePath string) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ps := `
$p = Start-Process -FilePath $env:APPSYNC_INST_FILE -Wait -PassThru
exit $p.ExitCode
`
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "APPSYNC_INST_FILE="+filePath)
	return cmd.Run()
}

func openURLInBrowser(url string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readOfflineSigner(ctx context.Context, path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".exe" && ext != ".msi" {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ps := `
try {
  $c = [System.Security.Cryptography.X509Certificates.X509Certificate]::CreateFromSignedFile($env:APPSYNC_SIGN_FILE)
  if ($c) { Write-Output $c.Subject }
} catch {}
`
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "APPSYNC_SIGN_FILE="+path)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var badFileCharsRe = regexp.MustCompile(`[^a-zA-Z0-9\p{Han}._-]+`)

func safeFileName(s string) string {
	out := badFileCharsRe.ReplaceAllString(strings.TrimSpace(s), "_")
	if out == "" {
		return "app"
	}
	return out
}
