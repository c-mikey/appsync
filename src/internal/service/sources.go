package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/appsync-project/appsync/internal/ai"
	"github.com/appsync-project/appsync/internal/model"
)

var (
	gitHubRepoPattern         = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*/[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	packageIDPattern          = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]*$`)
	errBatchSourceUnavailable = errors.New("当前软件已不符合批量查源条件")
)

func sourceURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" && parsed.User == nil
}

func (s *AppService) appIndexLocked(appID string) int {
	if s.lastScan != nil {
		for i, app := range s.lastScan.Manifest.Apps {
			if app.AppID == appID {
				return i
			}
		}
	}
	return -1
}

func (s *AppService) replaceAppLocked(index int, app model.AppEntry) *model.ScanResult {
	scan := *s.lastScan
	scan.Manifest.Apps = append([]model.AppEntry(nil), scan.Manifest.Apps...)
	scan.Manifest.Apps[index] = app
	recomputeSummary(&scan)
	s.lastScan = &scan
	if s.sourceRevision == nil {
		s.sourceRevision = make(map[string]uint64)
	}
	s.sourceRevision[app.AppID]++
	return &scan
}

func sourceIsManual(src model.SourceInfo) bool {
	return src.ResolvedBy == "manual_user"
}

func (s *AppService) IdentifyAppWithAI(ctx context.Context, appID string) (*ai.IdentifyResult, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	provider, err := s.buildProvider(cfg, cfg.ActiveAIProvider)
	if err != nil {
		return nil, err
	}
	return s.identifyAppWithProvider(ctx, appID, provider)
}

func (s *AppService) identifyAppWithProvider(ctx context.Context, appID string, provider ai.Provider) (*ai.IdentifyResult, error) {
	return s.lookupAppSource(ctx, appID, provider, false)
}

func (s *AppService) lookupAppSource(ctx context.Context, appID string, provider ai.Provider, batch bool) (*ai.IdentifyResult, error) {
	s.mu.RLock()
	idx := s.appIndexLocked(appID)
	if idx < 0 {
		s.mu.RUnlock()
		return nil, fmt.Errorf("未找到软件 %s，请先扫描本机", appID)
	}
	request := s.lastScan.Manifest.Apps[idx]
	path := s.localMeta[appID].RawExePath
	revision := s.sourceRevision[appID]
	s.mu.RUnlock()
	if batch && !batchSourceEligible(request) {
		return nil, errBatchSourceUnavailable
	}
	if request.CustomLocked || request.LocationUnavailable {
		return nil, errors.New("软件已锁定或本地位置已失效")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res, err := provider.IdentifyAppSource(ctx, ai.ToIdentifyRequest(request))
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("识别服务未返回结果")
	}
	res.Adopted = false
	if !gitHubRepoPattern.MatchString(res.GitHubRepo) || strings.Contains(res.GitHubRepo, "..") {
		res.GitHubRepo = ""
	}
	if !packageIDPattern.MatchString(res.WingetID) {
		res.WingetID = ""
	}
	if !sourceURL(res.HomepageURL) || !strings.HasPrefix(res.HomepageURL, "https://") {
		res.HomepageURL = ""
	}
	if !sourceURL(res.DownloadPageURL) || !strings.HasPrefix(res.DownloadPageURL, "https://") {
		res.DownloadPageURL = ""
	}
	res.SafetyLevel = ai.EvaluateSafety(res)

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	idx = s.appIndexLocked(appID)
	if idx < 0 {
		return nil, errors.New("识别期间该软件已从本机清单移除")
	}
	app := s.lastScan.Manifest.Apps[idx]
	if s.sourceRevision[appID] != revision || appIdentity(&app) != appIdentity(&request) || app.CustomLocked || app.LocationUnavailable ||
		localPathKey(path) != localPathKey(s.localMeta[appID].RawExePath) {
		return nil, errors.New("识别期间软件或来源已变更，保留当前选择")
	}
	if res.SafetyLevel == ai.SafetyRed || sourceIsManual(app.Source) {
		return res, nil
	}
	// A provider may suggest a repository or package, but the installed app or the
	// built-in catalog must independently corroborate it before we save it.
	known := independentlyKnownSource(app)
	verifiedRepo := res.GitHubRepo != "" && strings.EqualFold(res.GitHubRepo, known.GitHubRepo)
	verifiedPackage := res.WingetID != "" && strings.EqualFold(res.WingetID, known.WingetID)
	if !verifiedRepo && !verifiedPackage || res.GitHubRepo != "" && !verifiedRepo || res.WingetID != "" && !verifiedPackage {
		return res, nil
	}
	app.Source = known
	app.SourceStatus, app.PedigreeTier = model.SourceIdentified, model.Tier1Exact
	if err := s.persistAppOverrideLocked(app, true); err != nil {
		return nil, err
	}
	s.replaceAppLocked(idx, app)
	res.Adopted, res.SafetyLevel = true, ai.SafetyGreen
	res.GitHubRepo, res.WingetID = app.Source.GitHubRepo, app.Source.WingetID
	res.HomepageURL, res.DownloadPageURL = app.Source.HomepageURL, app.Source.DownloadPageURL
	return res, nil
}

func (s *AppService) UpdateAppSource(appID, githubRepo, wingetID, homepageURL, downloadPageURL, shareCode string) (*model.ScanResult, error) {
	gh := strings.Trim(strings.TrimSpace(githubRepo), "/")
	gh = strings.TrimPrefix(strings.TrimPrefix(gh, "https://github.com/"), "http://github.com/")
	wg, hp, dl, sc := strings.TrimSpace(wingetID), strings.TrimSpace(homepageURL), strings.TrimSpace(downloadPageURL), strings.TrimSpace(shareCode)
	if gh != "" && (!gitHubRepoPattern.MatchString(gh) || strings.Contains(gh, "..")) {
		return nil, errors.New("GitHub 仓库应填写 owner/repo 或仓库主页")
	}
	if wg != "" && !packageIDPattern.MatchString(wg) {
		return nil, errors.New("软件包 ID 格式无效")
	}
	if (hp != "" && !sourceURL(hp)) || (dl != "" && !sourceURL(dl)) {
		return nil, errors.New("来源链接应为完整的 HTTP 或 HTTPS 地址")
	}
	if sc != "" && hp == "" && dl == "" {
		return nil, errors.New("保存提取码前请填写对应的分享链接")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.appIndexLocked(appID)
	if idx < 0 {
		return nil, fmt.Errorf("未找到软件 %s，请先扫描本机", appID)
	}
	app := s.lastScan.Manifest.Apps[idx]
	if app.LocationUnavailable {
		return nil, errors.New("本机程序位置已变化，请刷新后重新收录")
	}
	if app.Source.MSIXFamily != "" {
		return nil, errors.New("此应用由系统管理，保留已识别的应用包信息")
	}
	if sc != "" && sc == app.Source.ShareCode && (app.Source.DownloadPageURL != dl || dl == "" && app.Source.HomepageURL != hp) {
		return nil, errors.New("分享链接已更改，请先清除原提取码并保存，再核对新链接的提取码")
	}
	app.Source = model.SourceInfo{
		GitHubRepo: gh, WingetID: wg, HomepageURL: hp, DownloadPageURL: dl, ShareCode: sc,
		ResolvedBy: "manual_user", Confidence: 1, Kind: "unknown",
	}
	switch {
	case gh != "":
		app.Source.Kind = "github_release"
	case wg != "":
		app.Source.Kind = "winget"
	case sc != "":
		app.Source.Kind = "cloud_share"
	case hp != "" || dl != "":
		app.Source.Kind = "official_web"
	}
	app.SourceStatus, app.PedigreeTier = model.SourceIdentified, model.Tier1Exact
	if app.Source.Kind == "unknown" {
		app.SourceStatus, app.PedigreeTier = model.SourceUnresolved, model.Tier3Unknown
		app.Source.Confidence = 0
	}
	if err := s.persistAppOverrideLocked(app, true); err != nil {
		return nil, err
	}
	return s.replaceAppLocked(idx, app), nil
}

func (s *AppService) overridesPath() string {
	return filepath.Join(s.store.DataDir(), "app-overrides.json")
}

func (s *AppService) loadOverrides() (map[string]AppOverride, error) {
	data, err := os.ReadFile(s.overridesPath())
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]AppOverride), nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取软件来源设置失败: %w", err)
	}
	var out map[string]AppOverride
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return nil, errors.New("软件来源设置文件格式无效，原文件已保留")
	}
	return out, nil
}

func writePrivateJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".appsync-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(append(data, '\n'))
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *AppService) persistAppOverrideLocked(app model.AppEntry, updateSource bool) error {
	overrides, err := s.loadOverrides()
	if err != nil {
		return err
	}
	path := localPathKey(s.localMeta[app.AppID].RawExePath)
	ov, _ := overrideFor(app, path, overrides)
	id := savedIdentity(app)
	ov.Identity = &id
	ov.CustomLocked, ov.BackupAsset = app.CustomLocked, app.BackupAsset
	if updateSource || sourceIsManual(app.Source) {
		ov.Source, ov.SourceStatus, ov.PedigreeTier = &app.Source, app.SourceStatus, app.PedigreeTier
	}
	key := app.AppID
	if path != "" {
		key = "exe:" + path
	}
	overrides[key] = ov
	if err := writePrivateJSON(s.overridesPath(), overrides); err != nil {
		return fmt.Errorf("保存软件来源设置失败: %w", err)
	}
	return nil
}

func (s *AppService) ToggleCustomLock(appID string, locked bool) (*model.ScanResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.appIndexLocked(appID)
	if idx < 0 {
		return nil, fmt.Errorf("未找到软件 %s，请先扫描本机", appID)
	}
	app := s.lastScan.Manifest.Apps[idx]
	app.CustomLocked = locked
	if err := s.persistAppOverrideLocked(app, false); err != nil {
		return nil, err
	}
	return s.replaceAppLocked(idx, app), nil
}

func (s *AppService) batchStateLocked() BatchIdentifyState {
	state := s.batchAIState
	state.Logs = append([]string(nil), state.Logs...)
	return state
}

func (s *AppService) GetBatchIdentifyState() BatchIdentifyState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.batchStateLocked()
}

func (s *AppService) CancelBatchIdentify() BatchIdentifyState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batchAICancel != nil {
		s.batchAICancel()
		s.batchAICancel = nil
		s.batchAIState.Running = false
		s.batchAIState.Cancelled = true
		s.batchAIState.CurrentApp = ""
		s.batchAIState.Logs = append(s.batchAIState.Logs, "批量查源已取消")
	}
	return s.batchStateLocked()
}

func (s *AppService) StartBatchIdentify(maxCount int) (BatchIdentifyState, error) {
	return s.startBatchIdentify(maxCount, nil)
}

func (s *AppService) StartBatchIdentifyForApps(appIDs []string) (BatchIdentifyState, error) {
	if len(appIDs) == 0 {
		return BatchIdentifyState{}, errors.New("请先选择要识别来源的软件")
	}
	wanted := make(map[string]bool, len(appIDs))
	for _, appID := range appIDs {
		wanted[appID] = true
	}
	return s.startBatchIdentify(0, wanted)
}

func batchSourceEligible(app model.AppEntry) bool {
	return !app.LocationUnavailable && !app.CustomLocked && app.SourceStatus != model.SourceIdentified && !sourceIsManual(app.Source)
}

func (s *AppService) startBatchIdentify(maxCount int, wanted map[string]bool) (BatchIdentifyState, error) {
	cfg, err := s.store.Load()
	if err != nil {
		return BatchIdentifyState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batchAIState.Running {
		return s.batchStateLocked(), errors.New("批量查源正在运行")
	}
	if s.lastScan == nil {
		return BatchIdentifyState{}, errors.New("请先扫描本机软件")
	}
	var pending []model.AppEntry
	for _, app := range s.lastScan.Manifest.Apps {
		if !batchSourceEligible(app) {
			continue
		}
		if (wanted == nil && app.ActuallyUsed) || wanted[app.AppID] {
			pending = append(pending, app)
		}
	}
	if len(pending) == 0 {
		return BatchIdentifyState{}, errors.New("没有符合条件的待查源软件")
	}
	provider, err := s.buildProvider(cfg, cfg.ActiveAIProvider)
	if err != nil {
		return BatchIdentifyState{}, err
	}
	if maxCount > 0 && len(pending) > maxCount {
		pending = pending[:maxCount]
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.batchAICancel = cancel
	s.batchAIState = BatchIdentifyState{
		Running: true, Total: len(pending), Logs: []string{fmt.Sprintf("开始查源，共 %d 款软件", len(pending))},
	}
	go s.runBatchIdentify(ctx, cancel, pending, provider)
	return s.batchStateLocked(), nil
}

func (s *AppService) runBatchIdentify(ctx context.Context, cancel context.CancelFunc, pending []model.AppEntry, provider ai.Provider) {
	defer cancel()
	for _, app := range pending {
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		s.batchAIState.CurrentApp = app.DisplayName
		s.mu.Unlock()

		res, err := s.lookupAppSource(ctx, app.AppID, provider, true)
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		s.batchAIState.Completed++
		var line string
		switch {
		case errors.Is(err, errBatchSourceUnavailable):
			s.batchAIState.Skipped++
			line = fmt.Sprintf("%s · %s", app.DisplayName, err)
		case err != nil:
			s.batchAIState.Failed++
			s.batchAIState.LastError = err.Error()
			line = fmt.Sprintf("%s · %s", app.DisplayName, err)
		case res.Adopted:
			s.batchAIState.Succeeded++
			line = fmt.Sprintf("%s · 来源已保存", app.DisplayName)
		case res.SafetyLevel == ai.SafetyRed:
			s.batchAIState.Skipped++
			line = fmt.Sprintf("%s · 未找到可信的来源建议", app.DisplayName)
		default:
			s.batchAIState.Skipped++
			line = fmt.Sprintf("%s · 来源待手工核对", app.DisplayName)
		}
		s.batchAIState.Logs = append(s.batchAIState.Logs, line)
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() == nil {
		s.batchAIState.Running = false
		s.batchAIState.CurrentApp = ""
		s.batchAICancel = nil
		s.batchAIState.Logs = append(s.batchAIState.Logs, "批量查源已结束")
	}
}
