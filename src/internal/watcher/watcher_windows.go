//go:build windows

package watcher

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows/registry"
)

var targetDownloadExts = map[string]bool{
	".exe": true, ".msi": true, ".msix": true,
	".zip": true, ".7z": true, ".rar": true,
}

// Engine keeps download observations local. It never reads browser history.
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
	seenPortDirs        map[string]bool
	seenRegApps         map[string]string
	readOnly            bool
	storageError        string
	revision            uint64

	lastClipURL string
}

func NewEngine(dataDir string) *Engine {
	e := &Engine{
		eventsFile:    filepath.Join(dataDir, "captured-events.json"),
		downloadsDir:  GetWindowsDownloadsDir(),
		seenDownloads: make(map[string]bool),
		seenPortDirs:  make(map[string]bool),
		seenRegApps:   make(map[string]string),
	}
	e.loadEvents()
	return e
}

// GetWindowsDownloadsDir 读取注册表真实 Downloads 目录（兼容迁移到 D/E 盘的情况）
func GetWindowsDownloadsDir() string {
	k, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`,
		registry.QUERY_VALUE,
	)
	if err == nil {
		val, _, err2 := k.GetStringValue("{374DE290-123F-4565-9164-39C4925E467B}")
		k.Close()
		if err2 == nil && val != "" {
			expanded := expandEnvVars(val)
			if st, err := os.Stat(expanded); err == nil && st.IsDir() {
				return expanded
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "Downloads")
	}
	return ""
}

func expandEnvVars(s string) string {
	re := regexp.MustCompile(`%([^%]+)%`)
	return re.ReplaceAllStringFunc(s, func(m string) string {
		if v := os.Getenv(m[1 : len(m)-1]); v != "" {
			return v
		}
		return m
	})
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

	// 建立基线快照（只记录启动后的新增变化，避免把老文件刷屏）
	e.snapshotBaselineLocked()

	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.running = true
	e.startedAt = model.NowRFC3339()
	e.lastCheckAt = e.startedAt

	go e.loop(ctx)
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
		e.seenDownloads = watchPaths(e.allDownloadDirsLocked(), false, nil, nil)
		e.seenPortDirs = watchPaths(e.portableDirs, true, nil, nil)
	}
}

func (e *Engine) allDownloadDirsLocked() []string {
	dirs := []string{}
	if e.downloadsDir != "" {
		dirs = append(dirs, e.downloadsDir)
	}
	dirs = append(dirs, e.extraDownloadDirs...)
	return dirs
}

func (e *Engine) snapshotBaselineLocked() {
	e.seenDownloads = watchPaths(e.allDownloadDirsLocked(), false, nil, nil)
	e.seenPortDirs = watchPaths(e.portableDirs, true, nil, nil)
	e.seenRegApps = snapshotUninstallNames()
}

// Keep only the current set so removing and later adding a file with the
// same name generates a new event. A temporarily missing drive keeps its baseline.
func watchPaths(dirs []string, folders bool, old map[string]bool, onNew func(string)) map[string]bool {
	next := make(map[string]bool)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			for key := range old {
				if strings.EqualFold(filepath.Dir(key), filepath.Clean(dir)) {
					next[key] = true
				}
			}
			continue
		}
		for _, entry := range entries {
			if folders != entry.IsDir() || (!folders && !targetDownloadExts[strings.ToLower(filepath.Ext(entry.Name()))]) {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			key := strings.ToLower(path)
			if next[key] {
				continue
			}
			if !old[key] && onNew != nil {
				if !folders {
					info, err := entry.Info()
					if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
						continue
					}
				}
				onNew(path)
			}
			next[key] = true
		}
	}
	return next
}

func (e *Engine) loop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var seq uintptr
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.pollOnce(ctx, &seq)
		}
	}
}

func (e *Engine) pollOnce(ctx context.Context, seq *uintptr) {
	e.mu.RLock()
	if !e.running || ctx.Err() != nil {
		e.mu.RUnlock()
		return
	}
	rev, clip := e.revision, e.enableCloudLinkClip
	dirs, roots := e.allDownloadDirsLocked(), e.portableDirs
	downloads, portable, registry := e.seenDownloads, e.seenPortDirs, e.seenRegApps
	e.mu.RUnlock()

	var events []CapturedEvent
	var link *CloudShareLink
	if clip {
		link = ParseCloudShareFromText(changedClipboard(ctx, seq))
	}
	downloads = watchPaths(dirs, false, downloads, func(path string) {
		name := filepath.Base(path)
		events = append(events, CapturedEvent{Kind: EventDownloadDetected,
			AppName: strings.TrimSuffix(name, filepath.Ext(name)), FileName: name,
			DisplayPath: scanner.SanitizePath(path), SourceURL: scanner.ReadZoneIdentifierURL(path)})
	})
	portable = watchPaths(roots, true, portable, func(path string) {
		events = append(events, CapturedEvent{Kind: EventPortableExtracted, AppName: filepath.Base(path),
			DisplayPath: scanner.SanitizePath(path)})
	})
	if ctx.Err() != nil {
		return
	}
	registered := snapshotUninstallNames()
	for key, name := range registered {
		if _, ok := registry[key]; !ok {
			events = append(events, CapturedEvent{Kind: EventRegistryInstalled, AppName: name})
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running || ctx.Err() != nil || rev != e.revision {
		return
	}
	e.seenDownloads, e.seenPortDirs, e.seenRegApps = downloads, portable, registered
	e.lastCheckAt = model.NowRFC3339()
	if link != nil && link.URL != e.lastClipURL {
		e.lastClipURL = link.URL
		events = append(events, CapturedEvent{Kind: EventCloudLinkCaptured, AppName: "网盘分享链接",
			SourceURL: link.URL, ShareCode: link.ShareCode})
	}
	for _, ev := range events {
		e.recordLocked(ev)
	}
	if len(events) > 0 {
		e.saveEventsLocked()
	}
}

func snapshotUninstallNames() map[string]string {
	roots := []struct {
		key  registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}
	res := make(map[string]string)
	for _, rt := range roots {
		k, err := registry.OpenKey(rt.key, rt.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		subs, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, sub := range subs {
			sk, err := registry.OpenKey(rt.key, rt.path+`\`+sub, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			dn, _, err := sk.GetStringValue("DisplayName")
			component, _, _ := sk.GetIntegerValue("SystemComponent")
			parent, _, _ := sk.GetStringValue("ParentKeyName")
			sk.Close()
			dn = strings.TrimSpace(dn)
			if err == nil && dn != "" && component == 0 && parent == "" {
				res[strings.ToLower(dn)] = dn
			}
		}
	}
	return res
}
