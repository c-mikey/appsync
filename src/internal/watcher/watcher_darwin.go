//go:build darwin

package watcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

type EventKind string

const (
	EventDownloadDetected  EventKind = "download_detected"
	EventPortableExtracted EventKind = "portable_extracted"
	EventRegistryInstalled EventKind = "registry_installed"
	EventManualEnrolled    EventKind = "manual_enrolled"
	EventCloudLinkCaptured EventKind = "cloud_link_captured"
)

type CapturedEvent struct {
	ID            string    `json:"id"`
	Timestamp     string    `json:"timestamp"`
	Kind          EventKind `json:"kind"`
	AppName       string    `json:"appName"`
	FileName      string    `json:"fileName,omitempty"`
	DisplayPath   string    `json:"displayPath,omitempty"`
	RawPath       string    `json:"rawPath,omitempty"`
	SourceURL     string    `json:"sourceUrl,omitempty"`
	ShareCode     string    `json:"shareCode,omitempty"`
	SourceDomain  string    `json:"sourceDomain,omitempty"`
	LinkedArchive string    `json:"linkedArchive,omitempty"`
	Status        string    `json:"status"`
}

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

type CloudShareLink struct {
	Provider   string    `json:"provider"`
	URL        string    `json:"url"`
	ShareCode  string    `json:"shareCode"`
	CapturedAt time.Time `json:"capturedAt"`
}

type ManualEnrollRecord struct {
	Entry model.AppEntry       `json:"entry"`
	Meta  scanner.LocalAppMeta `json:"meta"`
}

type InspectExeResult struct {
	RawExePath    string           `json:"rawExePath"`
	DisplayPath   string           `json:"displayPath"`
	SuggestedName string           `json:"suggestedName"`
	Version       string           `json:"version"`
	Publisher     string           `json:"publisher"`
	Signer        string           `json:"signer"`
	ExactSignals  []string         `json:"exactSignals"`
	Source        model.SourceInfo `json:"source"`
	AlreadyKnown  bool             `json:"alreadyKnown"`
}

var macDownloadExts = map[string]bool{
	".dmg": true, ".pkg": true, ".zip": true, ".app": true,
}

var cloudURLPatterns = []struct {
	provider string
	re       *regexp.Regexp
}{
	{"baidu", regexp.MustCompile(`https?://pan\.baidu\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"quark", regexp.MustCompile(`https?://pan\.quark\.cn/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"123pan", regexp.MustCompile(`https?://(?:www\.)?(?:123pan|123684|123865|123912)\.(?:com|cn)/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"alipan", regexp.MustCompile(`https?://(?:www\.)?(?:alipan|aliyundrive)\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"lanzou", regexp.MustCompile(`https?://[a-z0-9\-]*lanzou[a-z0-9]*\.com/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"xunlei", regexp.MustCompile(`https?://pan\.xunlei\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
}

var (
	pwdInQueryRe = regexp.MustCompile(`(?i)[?&](?:pwd|code|pass|password)=([A-Za-z0-9]{4,8})`)
	pwdInTextRe  = regexp.MustCompile(`(?i)(?:提取码|密码|访问码|分享码|提取密码|pwd|code)\s*[:：=]?\s*([A-Za-z0-9]{4,8})`)
)

func ParseCloudShareFromText(text string) *CloudShareLink {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 2000 {
		return nil
	}
	for _, pat := range cloudURLPatterns {
		m := pat.re.FindString(text)
		if m == "" {
			continue
		}
		code := ""
		if qm := pwdInQueryRe.FindStringSubmatch(m); len(qm) >= 2 {
			code = qm[1]
		} else if tm := pwdInTextRe.FindStringSubmatch(text); len(tm) >= 2 {
			code = tm[1]
		}
		return &CloudShareLink{
			Provider:   pat.provider,
			URL:        strings.TrimRight(m, ".,;)]}'\""),
			ShareCode:  code,
			CapturedAt: time.Now(),
		}
	}
	return nil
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
	seenApps            map[string]bool
	lastClipURL         string
}

func NewEngine(dataDir string) *Engine {
	home, _ := os.UserHomeDir()
	e := &Engine{
		eventsFile:    filepath.Join(dataDir, "captured-events.json"),
		downloadsDir:  filepath.Join(home, "Downloads"),
		seenDownloads: make(map[string]bool),
		seenApps:      make(map[string]bool),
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
}

func (e *Engine) statusLocked() WatcherStatus {
	cp := make([]CapturedEvent, len(e.events))
	copy(cp, e.events)
	return WatcherStatus{
		Running:             e.running,
		DownloadsDir:        e.downloadsDir,
		ExtraDownloadDirs:   append([]string(nil), e.extraDownloadDirs...),
		PortableDirs:        append([]string(nil), e.portableDirs...),
		EnableCloudLinkClip: e.enableCloudLinkClip,
		StartedAt:           e.startedAt,
		LastCheckAt:         e.lastCheckAt,
		TotalCaptured:       len(e.events),
		RecentEvents:        cp,
	}
}

func (e *Engine) snapshotBaselineLocked() {
	for _, dir := range append([]string{e.downloadsDir}, e.extraDownloadDirs...) {
		entries, _ := os.ReadDir(dir)
		for _, it := range entries {
			e.seenDownloads[filepath.Join(dir, it.Name())] = true
		}
	}
	for _, dir := range []string{"/Applications", filepath.Join(filepath.Dir(e.downloadsDir), "Applications")} {
		entries, _ := os.ReadDir(dir)
		for _, it := range entries {
			if strings.HasSuffix(strings.ToLower(it.Name()), ".app") {
				e.seenApps[filepath.Join(dir, it.Name())] = true
			}
		}
	}
}

func (e *Engine) pollOnce(ctx context.Context) {
	e.mu.Lock()
	dlDirs := append([]string{e.downloadsDir}, e.extraDownloadDirs...)
	clipOn := e.enableCloudLinkClip
	e.lastCheckAt = model.NowRFC3339()
	e.mu.Unlock()

	if clipOn {
		if out, err := exec.CommandContext(ctx, "pbpaste").Output(); err == nil {
			if link := ParseCloudShareFromText(string(out)); link != nil {
				e.mu.Lock()
				isNew := link.URL != e.lastClipURL
				if isNew {
					e.lastClipURL = link.URL
				}
				e.mu.Unlock()
				if isNew {
					e.RecordEvent(CapturedEvent{
						Kind:         EventCloudLinkCaptured,
						AppName:      "网盘分享链接",
						SourceURL:    link.URL,
						ShareCode:    link.ShareCode,
						SourceDomain: link.Provider,
						Status:       "new",
					})
				}
			}
		}
	}

	for _, dir := range dlDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, it := range entries {
			full := filepath.Join(dir, it.Name())
			ext := strings.ToLower(filepath.Ext(it.Name()))
			if !macDownloadExts[ext] {
				continue
			}
			e.mu.Lock()
			seen := e.seenDownloads[full]
			if !seen {
				e.seenDownloads[full] = true
			}
			e.mu.Unlock()
			if seen {
				continue
			}
			srcURL := readWhereFrom(ctx, full)
			domain := ""
			if u, err := url.Parse(srcURL); err == nil {
				domain = u.Host
			}
			e.RecordEvent(CapturedEvent{
				Kind:         EventDownloadDetected,
				AppName:      strings.TrimSuffix(it.Name(), filepath.Ext(it.Name())),
				FileName:     it.Name(),
				DisplayPath:  scanner.SanitizePath(full),
				RawPath:      full,
				SourceURL:    srcURL,
				SourceDomain: domain,
				Status:       "new",
			})
		}
	}
}

func (e *Engine) RecordEvent(ev CapturedEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("ev-%d", time.Now().UnixNano())
	}
	if ev.Timestamp == "" {
		ev.Timestamp = model.NowRFC3339()
	}
	if ev.Status == "" {
		ev.Status = "new"
	}
	e.events = append([]CapturedEvent{ev}, e.events...)
	if len(e.events) > 80 {
		e.events = e.events[:80]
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

func (e *Engine) MarkEventEnrolled(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.events {
		if e.events[i].ID == id {
			e.events[i].Status = "enrolled"
			break
		}
	}
	e.saveEventsLocked()
}

func (e *Engine) FindCapturedSourceForApp(appName, rawDir string) (string, string) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	lowName := strings.ToLower(strings.TrimSpace(appName))
	for _, ev := range e.events {
		if ev.SourceURL == "" {
			continue
		}
		if lowName != "" && strings.Contains(strings.ToLower(ev.AppName+" "+ev.FileName), lowName) {
			return ev.SourceURL, ev.ShareCode
		}
	}
	return "", ""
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
	appPath = strings.TrimRight(strings.TrimSpace(appPath), "/")
	if appPath == "" {
		return nil, errors.New("未选择应用程序")
	}
	if _, err := os.Stat(appPath); err != nil {
		return nil, err
	}
	name := strings.TrimSuffix(filepath.Base(appPath), ".app")
	src := model.SourceInfo{Kind: "unknown"}
	var signals []string
	if u := readWhereFrom(ctx, appPath); u != "" {
		signals = append(signals, "mac_wherefrom")
		src.Kind = "official_web"
		src.DownloadPageURL = u
		src.Confidence = 0.85
		src.ResolvedBy = "mac_wherefrom"
	}
	return &InspectExeResult{
		RawExePath:    appPath,
		DisplayPath:   scanner.SanitizePath(appPath),
		SuggestedName: name,
		ExactSignals:  signals,
		Source:        src,
	}, nil
}

func BuildManualRecord(insp *InspectExeResult, customName string) ManualEnrollRecord {
	name := strings.TrimSpace(customName)
	if name == "" {
		name = insp.SuggestedName
	}
	now := model.NowRFC3339()
	appID := "mac.manual." + strings.ToLower(strings.ReplaceAll(name, " ", ""))
	entry := model.AppEntry{
		AppID:           appID,
		DisplayName:     name,
		Version:         insp.Version,
		Publisher:       insp.Publisher,
		InstallKind:     model.InstallKindPortable,
		DiscoverySource: "manual_enrolled",
		ActuallyUsed:    true,
		InstallPath:     scanner.SanitizePath(insp.RawExePath),
		ExeName:         filepath.Base(insp.RawExePath),
		PedigreeTier:    model.Tier2Clues,
		SourceStatus:    model.SourceNeedsAI,
		ExactSignals:    insp.ExactSignals,
		Source:          insp.Source,
		UserState:       model.StateTracked,
		LastSeenAt:      now,
	}
	meta := scanner.LocalAppMeta{
		AppID:         appID,
		DisplayName:   name,
		Publisher:     insp.Publisher,
		InstallKind:   model.InstallKindPortable,
		RawInstallDir: insp.RawExePath,
		RawExePath:    insp.RawExePath,
	}
	return ManualEnrollRecord{Entry: entry, Meta: meta}
}

func LoadManualRecords(dataDir string) []ManualEnrollRecord {
	raw, err := os.ReadFile(filepath.Join(dataDir, "manual-apps.json"))
	if err != nil {
		return nil
	}
	var list []ManualEnrollRecord
	_ = json.Unmarshal(raw, &list)
	return list
}

func SaveManualRecord(dataDir string, rec ManualEnrollRecord) error {
	list := LoadManualRecords(dataDir)
	updated := false
	for i := range list {
		if list[i].Entry.AppID == rec.Entry.AppID {
			list[i] = rec
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, rec)
	}
	_ = os.MkdirAll(dataDir, 0o755)
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "manual-apps.json"), data, 0o644)
}

func IsContextMenuInstalled() bool       { return false }
func InstallContextMenu(_ string) error  { return errors.New("macOS 请直接点击「选择应用 (.app)」手动收录") }
func UninstallContextMenu() error        { return nil }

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
