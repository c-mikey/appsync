package watcher

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"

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
	StorageError        string          `json:"storageError,omitempty"`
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

const eventLimit = 200

// A download, an extracted folder and a registration are separate facts. A
// matching filename or timestamp never proves they came from the same package.
func localRecord(ev CapturedEvent) CapturedEvent {
	ev.RawPath = ""
	ev.LinkedArchive = ""
	if ev.Kind != EventCloudLinkCaptured {
		ev.ShareCode = ""
	}
	if ev.Kind != EventDownloadDetected && ev.Kind != EventCloudLinkCaptured {
		ev.SourceURL, ev.SourceDomain = "", ""
		return ev
	}
	u, err := url.Parse(ev.SourceURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		ev.SourceURL, ev.SourceDomain, ev.ShareCode = "", "", ""
		return ev
	}
	// Signed links and search parameters can contain credentials. The cloud
	// share code, if explicitly enabled, has a separate local field.
	u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
	ev.SourceURL, ev.SourceDomain = u.String(), strings.ToLower(u.Hostname())
	return ev
}

func (e *Engine) loadEvents() {
	raw, err := os.ReadFile(e.eventsFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var events []CapturedEvent
	if err != nil || json.Unmarshal(raw, &events) != nil {
		e.readOnly = true
		e.storageError = "无法读取本机记录。已保留原文件，新记录仅在本次运行中可见。"
		return
	}
	for _, ev := range events {
		if ev.Status == "dismissed" {
			continue
		}
		e.events = append(e.events, localRecord(ev))
		if len(e.events) == eventLimit {
			break
		}
	}
}

func (e *Engine) saveEventsLocked() error {
	if e.readOnly {
		return errors.New(e.storageError)
	}
	if err := savePrivateJSON(e.eventsFile, e.events); err != nil {
		e.storageError = "无法保存本机记录，请检查存储空间和目录权限"
		return errors.New(e.storageError)
	}
	e.storageError = ""
	return nil
}

func (e *Engine) recordLocked(ev CapturedEvent) {
	if ev.ID == "" {
		ev.ID = rand.Text()
	}
	if ev.Timestamp == "" {
		ev.Timestamp = model.NowRFC3339()
	}
	if ev.Status == "" {
		ev.Status = "new"
	}
	e.events = append([]CapturedEvent{localRecord(ev)}, e.events...)
	if len(e.events) > eventLimit {
		e.events = e.events[:eventLimit]
	}
}

func (e *Engine) RecordEvent(ev CapturedEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recordLocked(ev)
	e.saveEventsLocked()
}

func (e *Engine) DismissEvent(id string) (WatcherStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, ev := range e.events {
		if id == "" || ev.ID != id {
			continue
		}
		old := e.events
		e.events = append(old[:i:i], old[i+1:]...)
		if err := e.saveEventsLocked(); err != nil {
			e.events = old
			return e.statusLocked(), err
		}
		break
	}
	return e.statusLocked(), nil
}

func (e *Engine) statusLocked() WatcherStatus {
	return WatcherStatus{
		Running:             e.running,
		DownloadsDir:        scanner.SanitizePath(e.downloadsDir),
		ExtraDownloadDirs:   append([]string(nil), e.extraDownloadDirs...),
		PortableDirs:        append([]string(nil), e.portableDirs...),
		EnableCloudLinkClip: e.enableCloudLinkClip,
		StartedAt:           e.startedAt, LastCheckAt: e.lastCheckAt,
		TotalCaptured: len(e.events), RecentEvents: append([]CapturedEvent{}, e.events...),
		StorageError: e.storageError,
	}
}
