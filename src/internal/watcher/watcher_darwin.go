//go:build darwin

package watcher

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

var macDownloadExts = map[string]bool{
	".dmg": true, ".pkg": true, ".zip": true, ".app": true,
}

type Engine struct {
	mu                  sync.RWMutex
	eventsFile          string
	running             bool
	cancel              context.CancelFunc
	downloadsDir        string
	extraDownloadDirs   []string
	portableDirs        []string
	enableCloudLinkClip bool
	startedAt           string
	lastCheckAt         string
	events              []CapturedEvent
	seenDownloads       map[string]bool
	readOnly            bool
	storageError        string
	revision            uint64
	lastClipURL         string
}

func NewEngine(dataDir string) *Engine {
	home, _ := os.UserHomeDir()
	e := &Engine{
		eventsFile:    filepath.Join(dataDir, "captured-events.json"),
		downloadsDir:  filepath.Join(home, "Downloads"),
		seenDownloads: make(map[string]bool),
	}
	e.loadEvents()
	return e
}

func (e *Engine) Start(portableDirs, extraDownloadDirs []string, enableCloudClip bool) WatcherStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.portableDirs = append([]string(nil), portableDirs...)
	e.extraDownloadDirs = append([]string(nil), extraDownloadDirs...)
	e.enableCloudLinkClip = enableCloudClip
	if e.running {
		return e.statusLocked()
	}
	e.snapshotBaselineLocked()
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.running = true
	e.startedAt = model.NowRFC3339()

	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.pollOnce(ctx)
			}
		}
	}()
	return e.statusLocked()
}

func (e *Engine) Stop() WatcherStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.running = false
	return e.statusLocked()
}

func (e *Engine) GetStatus() WatcherStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.statusLocked()
}

func (e *Engine) UpdateOptions(portableDirs, extraDownloadDirs []string, enableCloudClip bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.portableDirs = append([]string(nil), portableDirs...)
	e.extraDownloadDirs = append([]string(nil), extraDownloadDirs...)
	e.enableCloudLinkClip = enableCloudClip
	e.revision++
	if e.running {
		e.snapshotBaselineLocked()
	}
}

func (e *Engine) snapshotBaselineLocked() {
	e.seenDownloads = macDownloadPaths(append([]string{e.downloadsDir}, e.extraDownloadDirs...), nil, nil)
}

func macDownloadPaths(dirs []string, old map[string]bool, onNew func(string)) map[string]bool {
	next := make(map[string]bool)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			for key := range old {
				if filepath.Dir(key) == filepath.Clean(dir) {
					next[key] = true
				}
			}
			continue
		}
		for _, entry := range entries {
			if !macDownloadExts[strings.ToLower(filepath.Ext(entry.Name()))] {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if !old[path] && !next[path] && onNew != nil {
				onNew(path)
			}
			next[path] = true
		}
	}
	return next
}

func (e *Engine) pollOnce(ctx context.Context) {
	e.mu.RLock()
	if !e.running || ctx.Err() != nil {
		e.mu.RUnlock()
		return
	}
	dirs := append([]string{e.downloadsDir}, e.extraDownloadDirs...)
	rev, clip, previous := e.revision, e.enableCloudLinkClip, e.seenDownloads
	e.mu.RUnlock()

	var events []CapturedEvent
	var link *CloudShareLink
	if clip {
		child, cancel := context.WithTimeout(ctx, 2*time.Second)
		if out, err := exec.CommandContext(child, "pbpaste").Output(); err == nil {
			link = ParseCloudShareFromText(string(out))
		}
		cancel()
	}
	next := macDownloadPaths(dirs, previous, func(path string) {
		name := filepath.Base(path)
		if ctx.Err() != nil {
			return
		}
		events = append(events, CapturedEvent{Kind: EventDownloadDetected,
			AppName: strings.TrimSuffix(name, filepath.Ext(name)), FileName: name,
			DisplayPath: scanner.SanitizePath(path), SourceURL: readWhereFrom(ctx, path)})
	})
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running || ctx.Err() != nil || rev != e.revision {
		return
	}
	e.seenDownloads = next
	e.lastCheckAt = model.NowRFC3339()
	if link != nil && link.URL != e.lastClipURL {
		e.lastClipURL = link.URL
		events = append(events, CapturedEvent{Kind: EventCloudLinkCaptured,
			AppName: "网盘分享链接", SourceURL: link.URL, ShareCode: link.ShareCode})
	}
	for _, ev := range events {
		e.recordLocked(ev)
	}
	if len(events) > 0 {
		e.saveEventsLocked()
	}
}

func PickExeDialog(ctx context.Context) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(cctx, "osascript", "-e",
		`POSIX path of (choose file of type {"com.apple.application-bundle"} with prompt "选择要收录到 AppSync 的 macOS 应用 (.app)")`,
	).Output()
	if err != nil {
		return "", nil
	}
	return strings.TrimRight(strings.TrimSpace(string(out)), "/"), nil
}

func InspectExeForEnroll(ctx context.Context, appPath string) (*InspectExeResult, error) {
	return inspectEntry(ctx, strings.TrimRight(strings.TrimSpace(appPath), "/"))
}

func IsContextMenuInstalled() bool { return false }
func InstallContextMenu(_ string) error {
	return errors.New("macOS 请直接点击「选择应用 (.app)」手动收录")
}
func UninstallContextMenu() error { return nil }

func readWhereFrom(ctx context.Context, p string) string {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(cctx, "mdls", "-raw", "-name", "kMDItemWhereFroms", p).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		l := strings.TrimSpace(strings.Trim(line, `",()`))
		if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
			return l
		}
	}
	return ""
}
