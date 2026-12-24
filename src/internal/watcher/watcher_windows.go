//go:build windows

package watcher

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows/registry"
)

// EventKind 后台监听捕获的事件类型
type EventKind string

const (
	EventDownloadDetected  EventKind = "download_detected"  // 下载目录落新安装包/压缩包
	EventPortableExtracted EventKind = "portable_extracted" // 绿色目录新解压出文件夹（关联下载源）
	EventRegistryInstalled EventKind = "registry_installed" // 卸载注册表新增已装软件
	EventManualEnrolled    EventKind = "manual_enrolled"    // 用户手动/右键收录的绿色软件
	EventCloudLinkCaptured EventKind = "cloud_link_captured" // 剪贴板定向捕获到网盘分享链接+提取码
)

// CapturedEvent 后台监听记下的一条软件来源事件（用于「装后记账，不用猜」）
type CapturedEvent struct {
	ID            string    `json:"id"`
	Timestamp     string    `json:"timestamp"`
	Kind          EventKind `json:"kind"`
	AppName       string    `json:"appName"`
	FileName      string    `json:"fileName,omitempty"`
	DisplayPath   string    `json:"displayPath,omitempty"` // 脱敏路径
	RawPath       string    `json:"rawPath,omitempty"`     // 仅存本机 .localdata，绝不同步 Git
	SourceURL     string    `json:"sourceUrl,omitempty"`
	ShareCode     string    `json:"shareCode,omitempty"` // 网盘提取码/密码
	SourceDomain  string    `json:"sourceDomain,omitempty"`
	LinkedArchive string    `json:"linkedArchive,omitempty"`
	Status        string    `json:"status"` // new | enrolled | dismissed
}

// WatcherStatus 后台实时监听运行状态
type WatcherStatus struct {
	Running             bool            `json:"running"`
	DownloadsDir        string          `json:"downloadsDir"`
	ExtraDownloadDirs   []string        `json:"extraDownloadDirs"`
	PortableDirs        []string        `json:"portableDirs"`
	EnableCloudLinkClip bool            `json:"enableCloudLinkClip"`
	StartedAt           string          `json:"startedAt,omitempty"`
	LastCheckAt         string          `json:"lastCheckAt,omitempty"`
	TotalCaptured       int             `json:"totalCaptured"`
	RecentEvents        []CapturedEvent `json:"recentEvents"`
}

type recentDownloadMemo struct {
	FileName  string
	StemNorm  string
	SourceURL string
	ShareCode string
	Domain    string
	SeenAt    time.Time
}

var targetDownloadExts = map[string]bool{
	".exe": true, ".msi": true, ".msix": true,
	".zip": true, ".7z": true, ".rar": true,
}

// Engine 低功耗事件监听引擎（盯住多下载目录 ADS + 浏览器历史反查 + 网盘链接/提取码记忆 + 新解压绿色目录 + 新装软件）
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
	recentDls           []recentDownloadMemo
	recentCloudLinks    []CloudShareLink
	lastClipURL         string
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
	for _, pdir := range portableDirs {
		if entries, err := os.ReadDir(pdir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					e.seenPortDirs[strings.ToLower(filepath.Join(pdir, ent.Name()))] = true
				}
			}
		}
	}
	for _, ddir := range extraDownloadDirs {
		if entries, err := os.ReadDir(ddir); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() {
					e.seenDownloads[strings.ToLower(filepath.Join(ddir, ent.Name()))] = true
				}
			}
		}
	}
}

func (e *Engine) RecordEvent(ev CapturedEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("ev_%d", time.Now().UnixNano())
	}
	if ev.Timestamp == "" {
		ev.Timestamp = model.NowRFC3339()
	}
	if ev.Status == "" {
		ev.Status = "new"
	}
	e.events = append([]CapturedEvent{ev}, e.events...)
	if len(e.events) > 200 {
		e.events = e.events[:200]
	}
	e.saveEventsLocked()
}

func (e *Engine) DismissEvent(id string) WatcherStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.events {
		if e.events[i].ID == id {
			e.events[i].Status = "dismissed"
			break
		}
	}
	e.saveEventsLocked()
	return e.statusLocked()
}

func (e *Engine) MarkEventEnrolled(id string) WatcherStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.events {
		if e.events[i].ID == id {
			e.events[i].Status = "enrolled"
			break
		}
	}
	e.saveEventsLocked()
	return e.statusLocked()
}

// FindCapturedSourceForApp 查询历史监听事件库，返回捕获到的来源 URL 与网盘提取码
func (e *Engine) FindCapturedSourceForApp(appName, rawInstallDir string) (string, string) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	nameNorm := normSimple(appName)
	dirLow := strings.ToLower(strings.TrimRight(filepath.Clean(rawInstallDir), `\/`))
	for _, ev := range e.events {
		if ev.SourceURL == "" {
			continue
		}
		if dirLow != "" && ev.RawPath != "" && strings.EqualFold(filepath.Clean(ev.RawPath), dirLow) {
			return ev.SourceURL, ev.ShareCode
		}
		if nameNorm != "" && len(nameNorm) >= 3 && strings.Contains(normSimple(ev.AppName+" "+ev.FileName), nameNorm) {
			return ev.SourceURL, ev.ShareCode
		}
	}
	return "", ""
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
	e.seenDownloads = make(map[string]bool)
	for _, ddir := range e.allDownloadDirsLocked() {
		if entries, err := os.ReadDir(ddir); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() {
					e.seenDownloads[strings.ToLower(filepath.Join(ddir, ent.Name()))] = true
				}
			}
		}
	}
	e.seenPortDirs = make(map[string]bool)
	for _, pdir := range e.portableDirs {
		if entries, err := os.ReadDir(pdir); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					e.seenPortDirs[strings.ToLower(filepath.Join(pdir, ent.Name()))] = true
				}
			}
		}
	}
	e.seenRegApps = snapshotUninstallNames()
}

func (e *Engine) loop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.pollOnce()
		}
	}
}

func (e *Engine) pollOnce() {
	e.mu.Lock()
	defer e.mu.Unlock()

	now := time.Now()
	e.lastCheckAt = now.Format(time.RFC3339)

	// 清理超过 30 分钟的短时下载与网盘链接记忆缓存
	kept := e.recentDls[:0]
	for _, m := range e.recentDls {
		if now.Sub(m.SeenAt) <= 30*time.Minute {
			kept = append(kept, m)
		}
	}
	e.recentDls = kept

	keptCloud := e.recentCloudLinks[:0]
	for _, cl := range e.recentCloudLinks {
		if now.Sub(cl.CapturedAt) <= 30*time.Minute {
			keptCloud = append(keptCloud, cl)
		}
	}
	e.recentCloudLinks = keptCloud

	changed := false

	// 0. 可选：定向捕获剪贴板中的主流网盘分享链接+提取码（严格白名单，绝不存储其他任何剪贴板内容）
	if e.enableCloudLinkClip {
		clipText := ReadClipboardTextSafely(context.Background())
		if cl := ParseCloudShareFromText(clipText); cl != nil && cl.URL != e.lastClipURL {
			e.lastClipURL = cl.URL
			e.recentCloudLinks = append(e.recentCloudLinks, *cl)
			label := strings.ToUpper(cl.Provider) + " 网盘分享链接"
			e.events = append([]CapturedEvent{{
				ID:           fmt.Sprintf("ev_%d", time.Now().UnixNano()),
				Timestamp:    now.Format(time.RFC3339),
				Kind:         EventCloudLinkCaptured,
				AppName:      label,
				SourceURL:    cl.URL,
				ShareCode:    cl.ShareCode,
				SourceDomain: extractDomain(cl.URL),
				Status:       "new",
			}}, e.events...)
			changed = true
		}
	}

	// 1. 盯住所有下载目录新落盘文件（默认 Downloads + 网盘/迅雷/IDM/微信目录）
	for _, ddir := range e.allDownloadDirsLocked() {
		entries, err := os.ReadDir(ddir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			name := ent.Name()
			fullPath := filepath.Join(ddir, name)
			lowKey := strings.ToLower(fullPath)
			if e.seenDownloads[lowKey] {
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			if !targetDownloadExts[ext] {
				continue
			}
			info, err := ent.Info()
			if err != nil || info.Size() == 0 {
				continue
			}
			e.seenDownloads[lowKey] = true
			srcURL := scanner.ReadZoneIdentifierURL(fullPath)
			shareCode := ""
			// 若文件缺失 ADS，依次尝试 Edge/Chrome 下载历史 tab_url 与最近 30 分钟网盘链接池补救
			if srcURL == "" {
				if histURL := LookupBrowserDownloadOrigin(context.Background(), name); histURL != "" {
					srcURL = histURL
					if cl := ParseCloudShareFromText(histURL); cl != nil {
						shareCode = cl.ShareCode
					}
				}
			}
			if srcURL == "" && len(e.recentCloudLinks) > 0 {
				latest := e.recentCloudLinks[len(e.recentCloudLinks)-1]
				if now.Sub(latest.CapturedAt) <= 15*time.Minute {
					srcURL = latest.URL
					shareCode = latest.ShareCode
				}
			}
			domain := extractDomain(srcURL)
			stem := strings.TrimSuffix(name, filepath.Ext(name))

			e.recentDls = append(e.recentDls, recentDownloadMemo{
				FileName:  name,
				StemNorm:  normSimple(stem),
				SourceURL: srcURL,
				ShareCode: shareCode,
				Domain:    domain,
				SeenAt:    now,
			})

			e.events = append([]CapturedEvent{{
				ID:           fmt.Sprintf("ev_%d", time.Now().UnixNano()),
				Timestamp:    now.Format(time.RFC3339),
				Kind:         EventDownloadDetected,
				AppName:      stem,
				FileName:     name,
				DisplayPath:  scanner.SanitizePath(fullPath),
				RawPath:      fullPath,
				SourceURL:    srcURL,
				ShareCode:    shareCode,
				SourceDomain: domain,
				Status:       "new",
			}}, e.events...)
			changed = true
		}
	}

	// 2. 盯住绿色软件目录新解压出的文件夹，并用短时缓存把刚下载的压缩包来源与提取码自动贴上去
	for _, pdir := range e.portableDirs {
		entries, err := os.ReadDir(pdir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			fullDir := filepath.Join(pdir, ent.Name())
			key := strings.ToLower(fullDir)
			if e.seenPortDirs[key] {
				continue
			}
			e.seenPortDirs[key] = true

			dirNorm := normSimple(ent.Name())
			srcURL, shareCode, domain, linked := matchRecentDownload(e.recentDls, dirNorm)
			if srcURL == "" {
				srcURL = findFirstADSInDir(fullDir)
				domain = extractDomain(srcURL)
			}

			e.events = append([]CapturedEvent{{
				ID:            fmt.Sprintf("ev_%d", time.Now().UnixNano()),
				Timestamp:     now.Format(time.RFC3339),
				Kind:          EventPortableExtracted,
				AppName:       ent.Name(),
				DisplayPath:   scanner.SanitizePath(fullDir),
				RawPath:       fullDir,
				SourceURL:     srcURL,
				ShareCode:     shareCode,
				SourceDomain:  domain,
				LinkedArchive: linked,
				Status:        "new",
			}}, e.events...)
			changed = true
		}
	}

	// 3. 盯住卸载注册表新增条目（发现新装软件时自动关联刚刚下载的安装包来源与提取码）
	curReg := snapshotUninstallNames()
	for lowName, displayName := range curReg {
		if _, existed := e.seenRegApps[lowName]; existed {
			continue
		}
		e.seenRegApps[lowName] = displayName
		srcURL, shareCode, domain, linked := matchRecentDownload(e.recentDls, normSimple(displayName))
		e.events = append([]CapturedEvent{{
			ID:            fmt.Sprintf("ev_%d", time.Now().UnixNano()),
			Timestamp:     now.Format(time.RFC3339),
			Kind:          EventRegistryInstalled,
			AppName:       displayName,
			SourceURL:     srcURL,
			ShareCode:     shareCode,
			SourceDomain:  domain,
			LinkedArchive: linked,
			Status:        "new",
		}}, e.events...)
		changed = true
	}

	if changed {
		if len(e.events) > 200 {
			e.events = e.events[:200]
		}
		e.saveEventsLocked()
	}
}

func matchRecentDownload(memos []recentDownloadMemo, targetNorm string) (string, string, string, string) {
	if len(memos) == 0 {
		return "", "", "", ""
	}
	for i := len(memos) - 1; i >= 0; i-- {
		m := memos[i]
		if targetNorm != "" && m.StemNorm != "" &&
			(strings.Contains(m.StemNorm, targetNorm) || strings.Contains(targetNorm, m.StemNorm)) {
			return m.SourceURL, m.ShareCode, m.Domain, m.FileName
		}
	}
	for i := len(memos) - 1; i >= 0; i-- {
		m := memos[i]
		if m.SourceURL != "" && time.Since(m.SeenAt) <= 5*time.Minute {
			return m.SourceURL, m.ShareCode, m.Domain, m.FileName
		}
	}
	return "", "", "", ""
}

func findFirstADSInDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, ent := range entries {
		if !ent.IsDir() && strings.EqualFold(filepath.Ext(ent.Name()), ".exe") {
			if u := scanner.ReadZoneIdentifierURL(filepath.Join(dir, ent.Name())); u != "" {
				return u
			}
		}
	}
	return ""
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
			sk.Close()
			dn = strings.TrimSpace(dn)
			if err == nil && dn != "" {
				res[strings.ToLower(dn)] = dn
			}
		}
	}
	return res
}

func (e *Engine) statusLocked() WatcherStatus {
	recent := make([]CapturedEvent, 0, len(e.events))
	for _, ev := range e.events {
		if ev.Status != "dismissed" {
			recent = append(recent, ev)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool {
		return recent[i].Timestamp > recent[j].Timestamp
	})
	if len(recent) > 50 {
		recent = recent[:50]
	}
	return WatcherStatus{
		Running:             e.running,
		DownloadsDir:        scanner.SanitizePath(e.downloadsDir),
		ExtraDownloadDirs:   append([]string(nil), e.extraDownloadDirs...),
		PortableDirs:        append([]string(nil), e.portableDirs...),
		EnableCloudLinkClip: e.enableCloudLinkClip,
		StartedAt:           e.startedAt,
		LastCheckAt:         e.lastCheckAt,
		TotalCaptured:       len(recent),
		RecentEvents:        recent,
	}
}

func (e *Engine) loadEvents() {
	raw, err := os.ReadFile(e.eventsFile)
	if err != nil {
		return
	}
	_ = json.Unmarshal(raw, &e.events)
}

func (e *Engine) saveEventsLocked() {
	_ = os.MkdirAll(filepath.Dir(e.eventsFile), 0o755)
	if data, err := json.MarshalIndent(e.events, "", "  "); err == nil {
		_ = os.WriteFile(e.eventsFile, data, 0o644)
	}
}

func extractDomain(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func normSimple(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
