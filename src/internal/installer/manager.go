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
	StatusOpenedStore   TaskStatus = "opened_store"
	StatusUnverified    TaskStatus = "unverified"
	StatusFailed        TaskStatus = "failed"
	StatusCancelled     TaskStatus = "cancelled"
)

type InstallTask struct {
	// SHA256 covers the download. EntrySHA256 binds the installed executable
	// to the staged archive without exposing an additional UI field.
	EntrySHA256   string `json:"-"`
	Unpacked      bool   `json:"unpacked,omitempty"`
	AppID         string `json:"appId"`
	VerifiedAppID string `json:"verifiedAppId,omitempty"`
	// Observing an entry in a subsequent scan never proves who installed it.
	DetectedAppID   string     `json:"detectedAppId,omitempty"`
	DetectedVersion string     `json:"detectedVersion,omitempty"`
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
	// A terminal task can fail before the first write. Only real deployment
	// attempts need a final inventory reconciliation.
	ApplyStarted bool          `json:"-"`
	RefreshError string        `json:"refreshError,omitempty"`
	Running      bool          `json:"running"`
	StartedAt    string        `json:"startedAt"`
	FinishedAt   string        `json:"finishedAt,omitempty"`
	Total        int           `json:"total"`
	Completed    int           `json:"completed"`
	Succeeded    int           `json:"succeeded"`
	Failed       int           `json:"failed"`
	Tasks        []InstallTask `json:"tasks"`
}

type BatchOptions struct {
	BeforeBatch        func(context.Context) error
	Reconcile          func() error
	PeerEntryDigests   map[string]string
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
	requests     []model.AppEntry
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

// SnapshotForReview binds a finished task to the product it was started
// for, independent of the selected computer or changes to its shared list.
// Inputs stay in the native process, outside the serializable task state.
func (m *Manager) SnapshotForReview() (InstallBatchState, []model.AppEntry) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.state.Running {
		return m.snapshot(), nil
	}
	return m.snapshot(), append([]model.AppEntry(nil), m.requests...)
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
	options.PeerEntryDigests = maps.Clone(options.PeerEntryDigests)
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
	if options.BeforeBatch != nil {
		tasks[0].Status, tasks[0].Message = StatusVerifying, "正在核对本机软件，尚未下载或安装"
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.state = InstallBatchState{Running: true, StartedAt: model.NowRFC3339(), Total: len(tasks), Tasks: tasks}
	m.requests = append([]model.AppEntry(nil), apps...)
	go m.runBatch(ctx, cancel, m.requests, portableRoot, pairedPeer, token, options)
	return m.snapshot(), nil
}

func (m *Manager) runBatch(ctx context.Context, cancel context.CancelFunc, apps []model.AppEntry, portableRoot string, pairedPeer *peer.PairedPeerInfo, token string, options BatchOptions) {
	defer cancel()
	var initialErr error
	if options.BeforeBatch != nil && ctx.Err() == nil {
		initialErr = options.BeforeBatch(ctx)
	}
	for i, app := range apps {
		if ctx.Err() != nil {
			m.finishTask(i, StatusCancelled, "已停止")
			continue
		}
		if initialErr != nil {
			m.finishTask(i, StatusFailed, "无法核对本机软件，未开始安装："+initialErr.Error())
			continue
		}
		job := installJob{
			ctx: ctx, manager: m, index: i, app: app, root: portableRoot, targetDir: options.TargetDirs[app.AppID],
			version: strings.TrimSpace(options.ExpectedVersions[app.AppID]), token: token, authorize: options.Authorize,
			githubPackage: options.GitHubPackages[app.AppID], wingetUpgrade: options.WingetUpgrades[app.AppID],
			catalogPackage:  options.CatalogPackages[app.AppID],
			peerEntryDigest: options.PeerEntryDigests[app.AppID],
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
	if options.Reconcile != nil && m.GetState().ApplyStarted {
		if err := options.Reconcile(); err != nil {
			m.mu.Lock()
			m.state.RefreshError = err.Error()
			m.mu.Unlock()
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
	case StatusDone, StatusFailed, StatusCancelled, StatusOpenedBrowser, StatusOpenedStore, StatusUnverified:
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
	case StatusOpenedBrowser, StatusOpenedStore, StatusUnverified, StatusCancelled:
		task.Progress = 0
	}
}

type installJob struct {
	peerEntryDigest    string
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
	if j.refreshBeforeApply != nil && j.channel != "website" && j.channel != "microsoft_store" {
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
		err := j.authorize(j.ctx, j.app)
		if cancelErr := j.ctx.Err(); cancelErr != nil {
			return failedInstallation(cancelErr)
		}
		if err != nil {
			return installResult{status: StatusUnverified, message: "安装条件已变更，请重新确认：" + err.Error()}
		}
	}
	return installResult{}
}

// Serialize the last cancellation check with Cancel before dispatching a
// real installer or committing a directory. Once dispatched, never claim that
// a third-party installer was rolled back by cancelling this batch.
func (j installJob) beginApply() error {
	j.manager.mu.Lock()
	defer j.manager.mu.Unlock()
	if err := j.ctx.Err(); err != nil {
		return err
	}
	j.manager.state.ApplyStarted = true
	return nil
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
			if note := finish(out.status == StatusDone); note != "" {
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
