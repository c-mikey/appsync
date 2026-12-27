package watcher

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

var manualMu sync.Mutex

type ManualEnrollRecord struct {
	Entry       model.AppEntry       `json:"entry"`
	Meta        scanner.LocalAppMeta `json:"meta"`
	EntryDigest string               `json:"entryDigest,omitempty"`
}

type InspectExeResult struct {
	ConfirmationID string           `json:"confirmationId"`
	RawExePath     string           `json:"rawExePath"`
	DisplayPath    string           `json:"displayPath"`
	SuggestedName  string           `json:"suggestedName"`
	Version        string           `json:"version"`
	Publisher      string           `json:"publisher"`
	Signer         string           `json:"signer"`
	ExactSignals   []string         `json:"exactSignals"`
	Source         model.SourceInfo `json:"source"`
	AlreadyKnown   bool             `json:"alreadyKnown"`
	current        model.AppEntry
}

func inspectEntry(ctx context.Context, path string) (*InspectExeResult, error) {
	app, ok := scanner.InspectManualEntries(ctx, []string{path})[path]
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !ok {
		if runtime.GOOS == "darwin" {
			return nil, errors.New("请选择本地安装的完整 .app，不支持系统应用或失效的应用包")
		}
		return nil, errors.New("无法确认这是可用的应用程序。请选择软件主程序，系统工具、安装包和辅助组件不收录")
	}
	return &InspectExeResult{RawExePath: path, DisplayPath: scanner.SanitizePath(path), SuggestedName: app.DisplayName,
		Version: app.Version, Publisher: app.Publisher, Signer: app.SignerSubject, ExactSignals: app.ExactSignals, Source: app.Source, current: app}, nil
}

func BuildManualRecord(insp *InspectExeResult, customName string) ManualEnrollRecord {
	name := strings.TrimSpace(customName)
	if name == "" {
		name = insp.SuggestedName
	}
	dir := filepath.Dir(insp.RawExePath)
	if runtime.GOOS == "darwin" {
		dir = insp.RawExePath
	}
	app := insp.current
	if app.AppID == "" {
		app = model.AppEntry{AppID: "manual." + scanner.CanonicalAppKey(name), PEProductName: insp.SuggestedName,
			Version: insp.Version, Publisher: insp.Publisher, SignerSubject: insp.Signer, InstallKind: model.InstallKindUnknown,
			InstallPath: scanner.SanitizePath(dir), ExeName: filepath.Base(insp.RawExePath), SourceStatus: model.SourceUnresolved,
			PedigreeTier: model.Tier3Unknown, UserState: model.StateTracked, LastSeenAt: model.NowRFC3339()}
	}
	app.DisplayName, app.ActuallyUsed, app.DiscoverySource = name, true, "manual_enrolled"
	app.Source, app.ExactSignals = insp.Source, insp.ExactSignals
	if app.Source.ResolvedBy == "watcher_event" {
		app.SourceStatus, app.PedigreeTier = model.SourceNeedsAI, model.Tier2Clues
	}
	meta := scanner.LocalAppMeta{AppID: app.AppID, DisplayName: name, Publisher: app.Publisher, InstallKind: app.InstallKind,
		RawInstallDir: dir, RawExePath: insp.RawExePath, Manual: true, ExeVersion: app.Version, MSIXFamily: app.Source.MSIXFamily}
	return ManualEnrollRecord{Entry: app, Meta: meta}
}

func ReadManualRecords(dataDir string) ([]ManualEnrollRecord, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "manual-apps.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []ManualEnrollRecord
	if err := json.Unmarshal(raw, &records); err != nil {
		return nil, fmt.Errorf("手工收录记录无法读取，已保留原文件: %w", err)
	}
	return records, nil
}

func LoadManualRecords(dataDir string) []ManualEnrollRecord {
	records, _ := ReadManualRecords(dataDir)
	return records
}

func SaveManualRecord(dataDir string, rec ManualEnrollRecord) error {
	manualMu.Lock()
	defer manualMu.Unlock()
	list, err := ReadManualRecords(dataDir)
	if err != nil {
		return err
	}
	path := filepath.Clean(rec.Meta.RawExePath)
	if !filepath.IsAbs(path) {
		return errors.New("手工收录需要完整路径")
	}
	index := -1
	collision := false
	for i, prev := range list {
		old := filepath.Clean(prev.Meta.RawExePath)
		if old == path || (runtime.GOOS == "windows" && strings.EqualFold(old, path)) {
			index = i
			rec.Entry.AppID = prev.Entry.AppID
			break
		}
		if prev.Entry.AppID == rec.Entry.AppID {
			collision = true
		}
	}
	if index < 0 && collision {
		rec.Entry.AppID += "." + rand.Text()
	}
	rec.Meta.AppID = rec.Entry.AppID
	rec.Meta.Manual = true
	if index < 0 {
		list = append(list, rec)
	} else {
		list[index] = rec
	}
	return savePrivateJSON(filepath.Join(dataDir, "manual-apps.json"), list)
}

// Replace only after writing and syncing the entire record in the same directory.
func savePrivateJSON(path string, value any) error {
	dataDir := filepath.Dir(path)
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dataDir, ".records-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
