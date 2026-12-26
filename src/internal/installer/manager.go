//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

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
	StatusUnverified    TaskStatus = "unverified"
	StatusFailed        TaskStatus = "failed"
	StatusCancelled     TaskStatus = "cancelled"
)

type InstallTask struct {
	AppID           string     `json:"appId"`
	VerifiedAppID   string     `json:"verifiedAppId,omitempty"`
	DisplayName     string     `json:"displayName"`
	Status          TaskStatus `json:"status"`
	Channel         string     `json:"channel,omitempty"`
	Progress        int        `json:"progress"`
	Message         string     `json:"message"`
	TargetPath      string     `json:"targetPath,omitempty"`
	SHA256          string     `json:"sha256,omitempty"`
	Signer          string     `json:"signer,omitempty"`
	ExpectedVersion string     `json:"expectedVersion,omitempty"`
}

type InstallBatchState struct {
	Running    bool          `json:"running"`
	StartedAt  string        `json:"startedAt"`
	FinishedAt string        `json:"finishedAt,omitempty"`
	Total      int           `json:"total"`
	Completed  int           `json:"completed"`
	Succeeded  int           `json:"succeeded"`
	Failed     int           `json:"failed"`
	Tasks      []InstallTask `json:"tasks"`
}

type BatchOptions struct {
	TargetDirs         map[string]string
	ExpectedVersions   map[string]string
	Channels           map[string]string
	GitHubPackages     map[string]GitHubPackage
	CatalogPackages    map[string]CatalogPackage
	WingetUpgrades     map[string]bool
	Authorize          func(context.Context, model.AppEntry) error
	RefreshBeforeApply func(context.Context) error
	Verify             func(context.Context, model.AppEntry, *InstallTask) error
	OnFinished         func()
}

type Manager struct {
	mu           sync.RWMutex
	state        InstallBatchState
	downloadRoot string
	targetDirs   map[string]string
	cancel       context.CancelFunc
}

func NewManager(downloadRoot string) *Manager {
	return &Manager{downloadRoot: downloadRoot, targetDirs: make(map[string]string)}
}

// SetTargetDir supplies a one-batch target to the original StartBatch API.
func (m *Manager) SetTargetDir(appID, rawDir string) {
	if appID == "" || strings.TrimSpace(rawDir) == "" {
		return
	}
	m.mu.Lock()
	m.targetDirs[appID] = rawDir
	m.mu.Unlock()
}

func (m *Manager) snapshot() InstallBatchState {
	state := m.state
	state.Tasks = append([]InstallTask(nil), state.Tasks...)
	return state
}

func (m *Manager) GetState() InstallBatchState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot()
}

func (m *Manager) StartBatch(apps []model.AppEntry, portableRoot string, pairedPeer *peer.PairedPeerInfo, token string, onFinished func()) (InstallBatchState, error) {
	return m.startBatch(apps, portableRoot, pairedPeer, token, BatchOptions{OnFinished: onFinished}, true)
}

func (m *Manager) StartBatchWithOptions(apps []model.AppEntry, portableRoot string, pairedPeer *peer.PairedPeerInfo, token string, options BatchOptions) (InstallBatchState, error) {
	return m.startBatch(apps, portableRoot, pairedPeer, token, options, false)
}

func (m *Manager) startBatch(apps []model.AppEntry, portableRoot string, pairedPeer *peer.PairedPeerInfo, token string, options BatchOptions, useLegacyTargets bool) (InstallBatchState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Running {
		return m.snapshot(), errors.New("当前已有安装任务正在运行，请等待完成后再启动新任务")
	}
	if len(apps) == 0 {
		return InstallBatchState{}, errors.New("未勾选任何待安装软件")
	}

	options.TargetDirs = maps.Clone(options.TargetDirs)
	options.ExpectedVersions = maps.Clone(options.ExpectedVersions)
	options.Channels = maps.Clone(options.Channels)
	options.GitHubPackages = maps.Clone(options.GitHubPackages)
	options.CatalogPackages = maps.Clone(options.CatalogPackages)
	options.WingetUpgrades = maps.Clone(options.WingetUpgrades)
	if useLegacyTargets {
		options.TargetDirs = m.targetDirs
		m.targetDirs = make(map[string]string)
	}
	tasks := make([]InstallTask, len(apps))
	for i, app := range apps {
		channel := options.Channels[app.AppID]
		if channel == "" {
			channel = defaultInstallChannel(app)
		}
		tasks[i] = InstallTask{
			AppID: app.AppID, DisplayName: app.DisplayName, Status: StatusQueued, Channel: channel,
			Message: "排队等待中", ExpectedVersion: strings.TrimSpace(options.ExpectedVersions[app.AppID]),
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.state = InstallBatchState{Running: true, StartedAt: model.NowRFC3339(), Total: len(tasks), Tasks: tasks}
	go m.runBatch(ctx, cancel, append([]model.AppEntry(nil), apps...), portableRoot, pairedPeer, token, options)
	return m.snapshot(), nil
}

func (m *Manager) runBatch(ctx context.Context, cancel context.CancelFunc, apps []model.AppEntry, portableRoot string, pairedPeer *peer.PairedPeerInfo, token string, options BatchOptions) {
	defer cancel()
	for i, app := range apps {
		if ctx.Err() != nil {
			m.finishTask(i, StatusCancelled, "已停止")
			continue
		}
		job := installJob{
			ctx: ctx, manager: m, index: i, app: app, root: portableRoot, targetDir: options.TargetDirs[app.AppID],
			version: strings.TrimSpace(options.ExpectedVersions[app.AppID]), token: token, authorize: options.Authorize,
			githubPackage: options.GitHubPackages[app.AppID], wingetUpgrade: options.WingetUpgrades[app.AppID],
			catalogPackage: options.CatalogPackages[app.AppID],
		}
		job.change(func(task *InstallTask) { job.channel = task.Channel })
		result := job.checkAuthorization()
		if result.status == "" {
			// Re-read the installed inventory at the point of use, after
			// downloading/staging, without repeating the scan before download.
			job.refreshBeforeApply = options.RefreshBeforeApply
			result = job.execute(pairedPeer)
		}
		if result.needsVerification {
			result = job.verifyInstallation(result, options.Verify)
		} else if ctx.Err() != nil && result.status == StatusFailed {
			result = installResult{status: StatusCancelled, message: "已停止"}
		}
		m.finishTask(i, result.status, result.message)
		if result.restartRequired {
			for k := i + 1; k < len(apps); k++ {
				m.finishTask(k, StatusCancelled, "前一项需要重启 Windows，此项尚未开始，重启后请重新选择")
			}
			break
		}
	}
	if options.OnFinished != nil {
		options.OnFinished()
	}
	m.mu.Lock()
	m.state.Running = false
	m.state.FinishedAt = model.NowRFC3339()
	m.cancel = nil
	m.mu.Unlock()
}

// Cancel requests cancellation. The batch stays active until its worker has
// stopped writing files and completed cleanup, so a retry cannot overlap it.
func (m *Manager) Cancel() InstallBatchState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		for i := range m.state.Tasks {
			if !terminalStatus(m.state.Tasks[i].Status) {
				m.state.Tasks[i].Message = "正在停止。若有安装向导，请在向导中完成或退出"
			}
		}
	}
	return m.snapshot()
}

func terminalStatus(status TaskStatus) bool {
	switch status {
	case StatusDone, StatusFailed, StatusCancelled, StatusOpenedBrowser, StatusUnverified:
		return true
	}
	return false
}

func (m *Manager) finishTask(i int, status TaskStatus, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task := &m.state.Tasks[i]
	task.Status, task.Message = status, message
	m.state.Completed++
	switch status {
	case StatusDone:
		m.state.Succeeded++
		task.Progress = 100
	case StatusFailed:
		m.state.Failed++
	case StatusOpenedBrowser, StatusUnverified:
		task.Progress = 100
	}
}

type installJob struct {
	catalogPackage     CatalogPackage
	githubPackage      GitHubPackage
	wingetUpgrade      bool
	ctx                context.Context
	manager            *Manager
	index              int
	app                model.AppEntry
	root               string
	targetDir          string
	version            string
	channel            string
	token              string
	authorize          func(context.Context, model.AppEntry) error
	refreshBeforeApply func(context.Context) error
}

type installResult struct {
	status             TaskStatus
	message            string
	needsVerification  bool
	restartRequired    bool
	finishVerification func(verified bool) string
}

func completedInstallation(message string) installResult {
	return installResult{status: StatusUnverified, message: message, needsVerification: true}
}

func failedInstallation(err error) installResult {
	return installResult{status: StatusFailed, message: err.Error()}
}

func (j installJob) checkAuthorization() installResult {
	if err := j.ctx.Err(); err != nil {
		return failedInstallation(err)
	}
	if j.refreshBeforeApply != nil && j.channel != "website" {
		var prior InstallTask
		j.change(func(t *InstallTask) {
			prior = *t
			t.Status, t.Message = StatusVerifying, "正在复查本机是否已安装或更新"
		})
		err := j.refreshBeforeApply(j.ctx)
		if j.ctx.Err() != nil {
			return failedInstallation(j.ctx.Err())
		}
		if err != nil {
			return installResult{status: StatusUnverified, message: "无法复查本机软件，已停止安装：" + err.Error()}
		}
		j.change(func(t *InstallTask) {
			t.Status, t.Message = prior.Status, prior.Message
		})
	}
	if j.authorize != nil {
		if err := j.authorize(j.ctx, j.app); err != nil {
			return installResult{status: StatusUnverified, message: "安装条件已变更，请重新确认：" + err.Error()}
		}
	}
	return installResult{}
}

func (j installJob) change(fn func(*InstallTask)) {
	j.manager.mu.Lock()
	defer j.manager.mu.Unlock()
	fn(&j.manager.state.Tasks[j.index])
}

func (j installJob) progress(channel string, status TaskStatus, pct int, message string) {
	j.change(func(task *InstallTask) {
		task.Channel, task.Status, task.Progress, task.Message = channel, status, pct, message
	})
}

func (j installJob) verifyInstallation(result installResult, verify func(context.Context, model.AppEntry, *InstallTask) error) (out installResult) {
	if finish := result.finishVerification; finish != nil {
		defer func() {
			if note := finish(out.status == StatusDone && j.ctx.Err() == nil); note != "" {
				out.message += "。" + note
			}
		}()
	}
	if j.ctx.Err() != nil {
		result.message += "，核验已停止，请检查本机安装结果"
		return result
	}
	if verify == nil {
		result.message += "，请检查本机入口与版本"
		return result
	}
	var task InstallTask
	j.change(func(current *InstallTask) {
		current.Status, current.Progress, current.Message = StatusVerifying, 96, "正在核验本机入口与版本"
		task = *current
	})
	if err := verify(j.ctx, j.app, &task); err != nil {
		result.message += fmt.Sprintf("，%v", err)
		return result
	}
	if j.ctx.Err() != nil {
		result.message += "，核验已停止，请检查本机安装结果"
		return result
	}
	j.change(func(current *InstallTask) {
		current.VerifiedAppID, current.TargetPath = task.VerifiedAppID, task.TargetPath
	})
	return installResult{status: StatusDone, message: "已核验本机安装入口与版本"}
}
