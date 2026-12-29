//go:build windows || darwin

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/ai"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

func sourceRescanProduct() model.AppEntry {
	return model.AppEntry{
		AppID: "app.product", DisplayName: "Example Product", PEProductName: "Example Product",
		Publisher: "Example Vendor", SignerSubject: "Example Vendor", ExeName: "product.exe",
		Version: "1.0", ActuallyUsed: true, SourceStatus: model.SourceIdentified,
		Source: model.SourceInfo{Kind: "github_release", GitHubRepo: "vendor/product", ResolvedBy: "app_updater_meta"},
	}
}

func scanWithSourceOverrides(t *testing.T, s *AppService, apps []model.AppEntry, paths ...string) []model.AppEntry {
	t.Helper()
	overrides, err := s.loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	scan := model.ScanResult{Manifest: model.MachineManifest{Apps: append([]model.AppEntry(nil), apps...)}}
	meta := make(map[string]scanner.LocalAppMeta)
	for i, app := range apps {
		meta[app.AppID] = scanner.LocalAppMeta{RawExePath: paths[i]}
	}
	mergeManualRecords(&scan, meta, nil, overrides)
	s.lastScan, s.localMeta = &scan, meta
	return scan.Manifest.Apps
}

func TestSourceOverridesFollowCopiesWhenScannerIDsChange(t *testing.T) {
	app := sourceRescanProduct()
	root := t.TempDir()
	pathA, pathB := filepath.Join(root, "A", app.ExeName), filepath.Join(root, "B", app.ExeName)
	pathC := filepath.Join(root, "C", app.ExeName)
	variant := app
	variant.AppID += ".variant-b"
	identity := savedIdentity(app)
	oldA := AppOverride{Identity: &identity, SourceStatus: model.SourceIdentified,
		Source: &model.SourceInfo{Kind: "github_release", GitHubRepo: "vendor/copy-a", ResolvedBy: "manual_user"}}
	oldB := AppOverride{Identity: &identity, CustomLocked: true, SourceStatus: model.SourceIdentified,
		BackupAsset: &model.BackupAsset{Version: "1.0", AssetID: 42},
		Source:      &model.SourceInfo{Kind: "github_release", GitHubRepo: "vendor/copy-b", ResolvedBy: "manual_user"}}
	s := testService(t)
	if err := writePrivateJSON(s.overridesPath(), map[string]AppOverride{
		app.AppID: oldA, "exe:" + localPathKey(pathA): oldA,
		variant.AppID: oldB, "exe:" + localPathKey(pathB): oldB,
	}); err != nil {
		t.Fatal(err)
	}
	got := scanWithSourceOverrides(t, s, []model.AppEntry{app}, pathB)[0]
	if got.Source != *oldB.Source || !got.CustomLocked || got.BackupAsset == nil || *got.BackupAsset != *oldB.BackupAsset {
		t.Fatalf("remaining copy lost its source, lock or backup: %+v", got)
	}
	if _, err := s.UpdateAppSource(app.AppID, "vendor/new-copy-b", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	gotBoth := scanWithSourceOverrides(t, s, []model.AppEntry{app, variant}, pathA, pathB)
	if gotBoth[0].Source != *oldA.Source || gotBoth[0].CustomLocked || gotBoth[0].BackupAsset != nil ||
		gotBoth[1].Source.GitHubRepo != "vendor/new-copy-b" || !gotBoth[1].CustomLocked ||
		gotBoth[1].BackupAsset == nil || *gotBoth[1].BackupAsset != *oldB.BackupAsset {
		t.Fatalf("copies were mixed when both paths returned: %+v", gotBoth)
	}
	gotReordered := scanWithSourceOverrides(t, s, []model.AppEntry{app, variant}, pathB, pathA)
	if gotReordered[0].Source.GitHubRepo != "vendor/new-copy-b" || !gotReordered[0].CustomLocked ||
		gotReordered[1].Source != *oldA.Source || gotReordered[1].CustomLocked {
		t.Fatalf("copies were mixed after reversing scan order: %+v", gotReordered)
	}
	got = scanWithSourceOverrides(t, s, []model.AppEntry{app}, pathC)[0]
	if got.Source != app.Source || got.CustomLocked || got.BackupAsset != nil {
		t.Fatalf("a copy without an override inherited another copy's settings: %+v", got)
	}
}

func TestClearedSourceSurvivesOriginalScannerIDAndUpgrade(t *testing.T) {
	app := sourceRescanProduct()
	path := filepath.Join(t.TempDir(), app.ExeName)
	identity := savedIdentity(app)
	previous := AppOverride{Identity: &identity, CustomLocked: true, SourceStatus: model.SourceIdentified,
		BackupAsset: &model.BackupAsset{Version: "1.0", AssetID: 42},
		Source:      &model.SourceInfo{Kind: "github_release", GitHubRepo: "vendor/old-manual", ResolvedBy: "manual_user"}}
	s := testService(t)
	if err := writePrivateJSON(s.overridesPath(), map[string]AppOverride{app.AppID: previous, "exe:" + localPathKey(path): previous}); err != nil {
		t.Fatal(err)
	}
	rediscovered := app
	rediscovered.AppID, rediscovered.Version = "gh.vendor.product", "2.0"
	got := scanWithSourceOverrides(t, s, []model.AppEntry{rediscovered}, path)[0]
	if got.Source != *previous.Source || !got.CustomLocked {
		t.Fatalf("updated executable lost its settings: %+v", got)
	}
	if _, err := s.UpdateAppSource(rediscovered.AppID, "", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ToggleCustomLock(rediscovered.AppID, false); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []model.AppEntry{app, rediscovered} {
		got = scanWithSourceOverrides(t, s, []model.AppEntry{entry}, path)[0]
		if !sourceIsManual(got.Source) || hasSource(got.Source) || got.SourceStatus != model.SourceUnresolved ||
			got.CustomLocked || got.BackupAsset == nil || *got.BackupAsset != *previous.BackupAsset {
			t.Fatalf("old source or lock returned after rescan: %+v", got)
		}
	}
}

func TestLegacyOverridesUseTheirPathOrAnUnboundOriginalID(t *testing.T) {
	app := sourceRescanProduct()
	root := t.TempDir()
	path := localPathKey(filepath.Join(root, app.ExeName))
	otherPath := localPathKey(filepath.Join(root, "Other", app.ExeName))
	old := AppOverride{CustomLocked: true}
	overrides := map[string]AppOverride{app.AppID: old, "exe:" + path: old}
	if got, ok := overrideFor(app, path, overrides); !ok || !got.CustomLocked {
		t.Fatalf("legacy setting at the known path was lost: %+v", got)
	}
	if _, ok := overrideFor(app, otherPath, overrides); ok {
		t.Fatal("legacy setting moved when a sibling reused its ID")
	}
	delete(overrides, "exe:"+path)
	if got, ok := overrideFor(app, "", overrides); !ok || !got.CustomLocked {
		t.Fatalf("legacy ID-only setting was lost: %+v", got)
	}
}

func TestManualEnrollmentMergeKeepsCurrentPathChoice(t *testing.T) {
	app := sourceRescanProduct()
	enrolled := app
	enrolled.AppID = "manual.product"
	path := filepath.Join(t.TempDir(), app.ExeName)
	identity := savedIdentity(app)
	old := AppOverride{Identity: &identity, CustomLocked: true, SourceStatus: model.SourceIdentified,
		Source: &model.SourceInfo{Kind: "github_release", GitHubRepo: "vendor/obsolete", ResolvedBy: "manual_user"}}
	current := AppOverride{Identity: &identity, SourceStatus: model.SourceUnresolved,
		Source: &model.SourceInfo{Kind: "unknown", ResolvedBy: "manual_user"}}
	scan := model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{app}}}
	meta := map[string]scanner.LocalAppMeta{app.AppID: {RawExePath: path}}
	mergeManualRecords(&scan, meta, []watcher.ManualEnrollRecord{
		{Entry: enrolled, Meta: scanner.LocalAppMeta{RawExePath: path}},
	}, map[string]AppOverride{enrolled.AppID: old, "exe:" + localPathKey(path): current})
	if got := scan.Manifest.Apps[0]; len(scan.Manifest.Apps) != 1 || got.Source != *current.Source || got.CustomLocked {
		t.Fatalf("manual enrollment overwrote the path's current source or lock: %+v", scan.Manifest.Apps)
	}
}

func TestBatchSourceLookupSkipsClearedAppsAndSingleLookupShowsSuggestion(t *testing.T) {
	app := sourceRescanProduct()
	other := model.AppEntry{AppID: "app.other", DisplayName: "Other test application", ActuallyUsed: true}
	s := testService(t, app, other)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"githubRepo\":\"vendor/product\",\"confidence\":0.98}"}}]}`)
	}))
	defer server.Close()
	cfg, err := s.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.ActiveAIProvider, cfg.OpenAIBaseURL = ai.ProviderOpenAICompat, server.URL
	if err := s.store.SaveRaw(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAppSource(app.AppID, "", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartBatchIdentifyForApps([]string{app.AppID}); err == nil || requests.Load() != 0 {
		t.Fatalf("cleared source started a batch lookup: %v", err)
	}
	state, err := s.StartBatchIdentify(0)
	if err != nil || state.Total != 1 {
		t.Fatalf("batch should contain only the unresolved app: %+v, %v", state, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for state.Running && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
		state = s.GetBatchIdentifyState()
	}
	if state.Running || state.Completed != 1 || state.Failed != 0 || requests.Load() != 1 {
		t.Fatalf("batch did not query only the unresolved app: %+v, requests=%d", state, requests.Load())
	}
	result, err := s.IdentifyAppWithAI(ctx, app.AppID)
	if err != nil || result == nil || result.Adopted || result.GitHubRepo != app.Source.GitHubRepo || requests.Load() != 2 {
		t.Fatalf("single lookup should return a suggestion: %+v, %v", result, err)
	}
	if got := s.lastScan.Manifest.Apps[0]; !sourceIsManual(got.Source) || hasSource(got.Source) {
		t.Fatalf("single lookup overrode manually cleared source: %+v", got)
	}
	provider, err := s.buildProvider(cfg, cfg.ActiveAIProvider)
	if err != nil {
		t.Fatal(err)
	}
	queued, stop := context.WithCancel(ctx)
	s.batchAIState = BatchIdentifyState{Running: true, Total: 1}
	s.runBatchIdentify(queued, stop, []model.AppEntry{app}, provider)
	state = s.GetBatchIdentifyState()
	if state.Skipped != 1 || state.Completed != 1 || requests.Load() != 2 {
		t.Fatalf("queued lookup contacted the provider after a manual clear: %+v, requests=%d", state, requests.Load())
	}
}
