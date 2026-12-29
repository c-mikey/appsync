package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

func (s *AppService) defaultPortableRoot() string {
	return filepath.Join(s.store.DataDir(), "portable-apps")
}

func (s *AppService) portableRoots(configured []string) []string {
	roots := append([]string(nil), configured...)
	managed := s.defaultPortableRoot()
	for _, root := range roots {
		if localPathKey(root) == localPathKey(managed) {
			return roots
		}
	}
	return append(roots, managed)
}

func (s *AppService) installRoot(cfg *config.AppConfig) string {
	if len(cfg.PortableDirs) != 0 {
		return cfg.PortableDirs[0]
	}
	return s.defaultPortableRoot()
}

// Calls that require fresh data must serialize scans. A cancelled installation
// must also be able to leave the queue while an unrelated scan is still active.
type scanGate struct {
	once sync.Once
	held chan struct{}
}

func (g *scanGate) lockContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.once.Do(func() { g.held = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case g.held <- struct{}{}:
		return nil
	}
}

func (g *scanGate) Lock()   { _ = g.lockContext(context.Background()) }
func (g *scanGate) Unlock() { <-g.held }

func (s *AppService) ScanLocalApps() (*model.ScanResult, error) {
	return s.scanLocalApps(context.Background())
}

func (s *AppService) scanLocalApps(ctx context.Context) (*model.ScanResult, error) {
	if err := s.scanMu.lockContext(ctx); err != nil {
		return nil, err
	}
	defer s.scanMu.Unlock()
	return s.scanLocalAppsLocked(ctx)
}

// Called with scanMu held. Do not reuse a cached scan for a change of state.
func (s *AppService) scanLocalAppsLocked(ctx context.Context) (*model.ScanResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	res, meta := scanner.ScanLocalMachineWithMeta(ctx, cfg.MachineID, cfg.MachineName, s.portableRoots(cfg.PortableDirs), s.defaultPortableRoot())
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Only scanner-confirmed entries receive deployment receipts. Hash the
	// executable before taking the lock used by UI reads and the LAN listener.
	s.applyDeployments(res.Manifest.Apps, meta)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	manual, err := watcher.ReadManualRecords(s.store.DataDir())
	if err != nil {
		return nil, err
	}
	manual = refreshManualEntries(ctx, manual, meta)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	overrides, err := s.loadOverrides()
	if err != nil {
		return nil, err
	}
	mergeManualRecords(&res, meta, manual, overrides)
	s.lastScan, s.localMeta = &res, meta
	return &res, nil
}

func localPathKey(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func entryAvailable(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if runtime.GOOS == "darwin" && strings.EqualFold(filepath.Ext(path), ".app") {
		return info.IsDir()
	}
	return info.Mode().IsRegular()
}

func applyOverride(app *model.AppEntry, ov AppOverride) {
	if ov.Identity != nil && !ov.Identity.matches(*app) {
		return
	}
	app.CustomLocked = ov.CustomLocked
	if ov.BackupAsset != nil {
		app.BackupAsset = ov.BackupAsset
	}
	// Refresh catalog suggestions from the current scan. Persisted guesses
	// from older releases must never replace better evidence or a manual edit.
	if ov.Source == nil || !sourceIsManual(*ov.Source) || app.Source.MSIXFamily != "" {
		return
	}
	app.Source = *ov.Source
	if ov.SourceStatus != "" {
		app.SourceStatus = ov.SourceStatus
	}
	if ov.PedigreeTier != "" {
		app.PedigreeTier = ov.PedigreeTier
	}
	scanner.NormalizeLegacyWebsiteSource(app)
}

// Older inventories guessed WinGet IDs from product names. Retain explicit
// choices and newly corroborated package IDs, never upgrade from an old guess.
func discardStaleCatalogSource(app *model.AppEntry) {
	src := &app.Source
	if src.WingetID == "" || sourceIsManual(*src) || strings.HasPrefix(src.WingetID, "brew:") ||
		(src.ResolvedBy != "builtin_catalog" && !slices.Contains(app.ExactSignals, "builtin_catalog")) ||
		slices.Contains(app.ExactSignals, "winget_catalog_match") || slices.Contains(app.ExactSignals, "install_channel:winget") {
		return
	}
	src.WingetID = ""
	switch {
	case src.GitHubRepo != "":
		src.Kind = "github_release"
	case src.HomepageURL != "" || src.DownloadPageURL != "":
		src.Kind = "official_web"
	default:
		*src = model.SourceInfo{Kind: "unknown"}
		app.SourceStatus, app.PedigreeTier = model.SourceUnresolved, model.Tier3Unknown
	}
}

func hasSource(source model.SourceInfo) bool {
	return source.WingetID != "" || source.GitHubRepo != "" || source.HomepageURL != "" || source.DownloadPageURL != "" || source.MSIXFamily != ""
}

func mergeManualRecords(res *model.ScanResult, meta map[string]scanner.LocalAppMeta, manual []watcher.ManualEnrollRecord, overrides map[string]AppOverride) {
	byPath := make(map[string]int)
	byID := make(map[string]bool)
	manualAliases := make(map[int]watcher.ManualEnrollRecord)
	apps := res.Manifest.Apps
	for i, app := range apps {
		local := meta[app.AppID]
		path := localPathKey(local.RawExePath)
		byID[app.AppID] = true
		if path != "" {
			byPath[path] = i
			if runtime.GOOS == "darwin" && local.RawInstallDir != "" {
				byPath[localPathKey(local.RawInstallDir)] = i
			}
		}
	}
	for _, record := range manual {
		app, local := record.Entry, record.Meta
		path := localPathKey(local.RawExePath)
		if runtime.GOOS == "windows" && (scanner.IsWindowsInboxApp(app) ||
			scanner.IsWindowsInboxPath(local.RawExePath) || scanner.IsWindowsInboxPath(path)) {
			continue
		}
		discardStaleCatalogSource(&app)
		scanner.NormalizeLegacyWebsiteSource(&app)
		if existing, ok := byPath[path]; ok {
			auto := &apps[existing]
			if !savedIdentity(app).matches(*auto) {
				continue
			}
			auto.ActuallyUsed = true
			if !hasSource(auto.Source) && sourceIsManual(app.Source) && hasSource(app.Source) {
				auto.Source, auto.SourceStatus, auto.PedigreeTier = app.Source, app.SourceStatus, app.PedigreeTier
			}
			manualAliases[existing] = record
			continue
		}
		app.LocationUnavailable = app.LocationUnavailable || !entryAvailable(local.RawExePath)
		app.ActuallyUsed = !app.LocationUnavailable
		local.Manual = true
		if runtime.GOOS == "windows" {
			app.InstallKind, local.InstallKind = model.InstallKindUnknown, model.InstallKindUnknown
		}
		if runtime.GOOS == "windows" && !app.LocationUnavailable && scanner.LooksLikeInstalledApp(local.RawExePath) {
			app.InstallKind, local.InstallKind = model.InstallKindInstaller, model.InstallKindInstaller
		}
		base := app.AppID
		for n := 1; byID[app.AppID]; n++ {
			app.AppID = fmt.Sprintf("%s.manual-%d", base, n)
		}
		byID[app.AppID] = true
		apps = append(apps, app)
		manualAliases[len(apps)-1] = record
		if !app.LocationUnavailable {
			local.AppID = app.AppID
			meta[app.AppID] = local
			byPath[path] = len(apps) - 1
		}
	}
	for i := range apps {
		app := &apps[i]
		applyVerifiedSource(app)
		path := localPathKey(meta[app.AppID].RawExePath)
		record, manualMatch := manualAliases[i]
		if path == "" && manualMatch {
			path = localPathKey(record.Meta.RawExePath)
		}
		ov, ok := overrideFor(*app, path, overrides)
		if !ok && manualMatch {
			original := *app
			original.AppID = record.Entry.AppID
			ov, ok = overrideFor(original, localPathKey(record.Meta.RawExePath), overrides)
		}
		if ok {
			applyOverride(app, ov)
		}
		if runtime.GOOS == "windows" {
			scanner.ApplyProductCatalog(app)
			scanner.ApplyVerifiedProductPage(app)
		}
	}
	res.Manifest.Apps = apps
	recomputeSummary(res)
}

func recomputeSummary(scan *model.ScanResult) {
	summary := model.ScanSummary{StoreScanError: scan.Summary.StoreScanError, ScannedAt: scan.Summary.ScannedAt, DurationMs: scan.Summary.DurationMs}
	for _, app := range scan.Manifest.Apps {
		if app.LocationUnavailable {
			continue
		}
		summary.TotalFound++
		if !app.ActuallyUsed {
			continue
		}
		summary.ActuallyUsed++
		if app.InstallKind == model.InstallKindPortable {
			summary.PortableCount++
		} else if app.InstallKind == model.InstallKindInstaller {
			summary.RegistryCount++
		}
		switch app.PedigreeTier {
		case model.Tier1Exact:
			summary.Tier1ExactCount++
		case model.Tier2Clues:
			summary.Tier2CluesCount++
		default:
			summary.Tier3Count++
		}
	}
	scan.Summary = summary
	// Use the outgoing manifest itself. Usage signals include shortcuts and
	// directory discoveries and are not a measure of launch frequency.
	shared := usedManifest(scan.Manifest)
	scan.SharedAppIDs = make([]string, 0, len(shared.Apps))
	for _, app := range shared.Apps {
		scan.SharedAppIDs = append(scan.SharedAppIDs, app.AppID)
	}
}
