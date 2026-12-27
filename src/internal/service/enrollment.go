package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

type enrollmentReview struct {
	id, path string
	knownID  string
	identity appPlanIdentity
	digest   string
	file     os.FileInfo
	expires  time.Time
}

func (s *AppService) PickExeForEnroll(ctx context.Context) (*watcher.InspectExeResult, error) {
	path, err := watcher.PickExeDialog(ctx)
	if err != nil || path == "" {
		return nil, err
	}
	return s.InspectExePath(ctx, path)
}

func (s *AppService) InspectExePath(ctx context.Context, exePath string) (*watcher.InspectExeResult, error) {
	insp, err := watcher.InspectExeForEnroll(ctx, exePath)
	if err != nil {
		return nil, err
	}
	entry := watcher.BuildManualRecord(insp, "")
	path := insp.RawExePath
	file, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	p := &enrollmentReview{id: rand.Text(), path: path, identity: appIdentity(&entry.Entry), file: file, expires: time.Now().Add(10 * time.Minute)}
	if runtime.GOOS == "windows" {
		p.digest = entryDigest(path, file)
		if p.digest == "" {
			return nil, errors.New("主程序已变化或无法读取，请重新选择")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	metadata := s.localMeta
	s.mu.RUnlock()
	key := localPathKey(path)
	for id, m := range metadata {
		if key == localPathKey(m.RawExePath) || runtime.GOOS == "darwin" && key == localPathKey(m.RawInstallDir) {
			insp.AlreadyKnown = true
			p.knownID = id
			break
		}
	}
	insp.ConfirmationID = p.id
	s.mu.Lock()
	s.pendingEnrollment = p
	s.mu.Unlock()
	return insp, nil
}

// The only path that may be enrolled is the one shown in a recent preview.
// No source is inferred from adjacent download events or the editable label.
func (s *AppService) ConfirmManualEnroll(ctx context.Context, confirmationID, customName string) (*model.AppEntry, error) {
	customName = strings.TrimSpace(customName)
	if utf8.RuneCountInString(customName) > 100 || strings.ContainsAny(customName, "\x00\r\n\t") {
		return nil, errors.New("请使用不超过 100 个字的单行软件名称")
	}
	s.mu.Lock()
	p := s.pendingEnrollment
	if p == nil || p.id != confirmationID || !time.Now().Before(p.expires) {
		s.mu.Unlock()
		return nil, errors.New("收录预览已失效，请重新选择主程序")
	}
	s.pendingEnrollment = nil
	s.mu.Unlock()
	insp, err := watcher.InspectExeForEnroll(ctx, p.path)
	if err != nil {
		return nil, err
	}
	current := watcher.BuildManualRecord(insp, "")
	if appIdentity(&current.Entry) != p.identity {
		return nil, errors.New("软件身份或来源已变化，请重新预览后收录")
	}
	rec := watcher.BuildManualRecord(insp, customName)
	rec.Meta.Manual = true
	if runtime.GOOS == "windows" {
		rec.Entry.InstallKind, rec.Meta.InstallKind = model.InstallKindUnknown, model.InstallKindUnknown
		if scanner.LooksLikeInstalledApp(rec.Meta.RawExePath) {
			rec.Entry.InstallKind, rec.Meta.InstallKind = model.InstallKindInstaller, model.InstallKindInstaller
		}
		rec.EntryDigest = p.digest
	}
	if err := s.scanMu.lockContext(ctx); err != nil {
		return nil, err
	}
	info, err := os.Stat(p.path)
	if err != nil || !os.SameFile(p.file, info) || runtime.GOOS == "windows" && entryDigest(p.path, info) != p.digest {
		s.scanMu.Unlock()
		return nil, errors.New("主程序与预览时不同，未收录。请重新选择并核对")
	}
	if err := ctx.Err(); err != nil {
		s.scanMu.Unlock()
		return nil, err
	}
	if p.knownID == "" {
		if err := watcher.SaveManualRecord(s.store.DataDir(), rec); err != nil {
			s.scanMu.Unlock()
			return nil, err
		}
	}
	s.scanMu.Unlock()
	if p.knownID == "" && s.watchEng != nil {
		s.watchEng.RecordEvent(watcher.CapturedEvent{Kind: watcher.EventManualEnrolled, AppName: rec.Entry.DisplayName,
			FileName: rec.Entry.ExeName, DisplayPath: rec.Entry.InstallPath, RawPath: rec.Meta.RawInstallDir, Status: "enrolled"})
	}
	if _, err := s.scanLocalApps(ctx); err != nil {
		if p.knownID != "" {
			return nil, fmt.Errorf("未能刷新本机软件：%w", err)
		}
		return nil, fmt.Errorf("已保存手动收录，刷新清单失败：%w", err)
	}
	s.mu.RLock()
	scan, metadata := s.lastScan, s.localMeta
	s.mu.RUnlock()
	path := localPathKey(rec.Meta.RawExePath)
	for _, app := range scan.Manifest.Apps {
		meta := metadata[app.AppID]
		if !app.LocationUnavailable && (localPathKey(meta.RawExePath) == path || strings.EqualFold(filepath.Ext(path), ".app") && localPathKey(meta.RawInstallDir) == path) {
			return &app, nil
		}
	}
	if p.knownID != "" {
		return nil, errors.New("本机清单已变化，请重新选择主程序")
	}
	return nil, errors.New("已保存收录记录，重新扫描时未能核对该程序。请确认主程序位置和文件内容")
}
