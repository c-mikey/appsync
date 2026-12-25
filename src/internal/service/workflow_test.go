//go:build windows || darwin

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/ai"
	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
	"github.com/appsync-project/appsync/internal/watcher"
)

type identifyStub struct {
	started chan struct{}
	release chan struct{}
	result  ai.IdentifyResult
}

func (p identifyStub) Name() string                                { return "test" }
func (p identifyStub) Kind() ai.ProviderKind                       { return "test" }
func (p identifyStub) HealthCheck(context.Context) ai.HealthStatus { return ai.HealthStatus{} }
func (p identifyStub) TestConnection(context.Context) ai.ConnectionTestResult {
	return ai.ConnectionTestResult{}
}
func (p identifyStub) IdentifyAppSource(context.Context, ai.IdentifyRequest) (*ai.IdentifyResult, error) {
	if p.started != nil {
		close(p.started)
		<-p.release // A provider returning late must not be able to mutate a newer task.
	}
	return &p.result, nil
}

func testService(t *testing.T, apps ...model.AppEntry) *AppService {
	t.Helper()
	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &AppService{
		store: store, localMeta: make(map[string]scanner.LocalAppMeta),
		lastScan: &model.ScanResult{Manifest: model.MachineManifest{MachineID: "device-local", Apps: apps}},
	}
}

func awaitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the simulated provider")
	}
}

func TestIdentifyBindsTheResultToTheOriginalApp(t *testing.T) {
	sip := model.AppEntry{AppID: "app.sip", DisplayName: "Sip", Source: model.SourceInfo{GitHubRepo: "joeseesun/sip"}}
	other := model.AppEntry{AppID: "app.other", DisplayName: "Other"}
	s := testService(t, sip, other)
	provider := identifyStub{started: make(chan struct{}), release: make(chan struct{}), result: ai.IdentifyResult{GitHubRepo: "joeseesun/sip", Confidence: .9}}
	type response struct {
		value *ai.IdentifyResult
		err   error
	}
	result := make(chan response, 1)
	go func() {
		value, err := s.identifyAppWithProvider(context.Background(), sip.AppID, provider)
		result <- response{value, err}
	}()
	awaitSignal(t, provider.started)
	s.mu.Lock()
	s.lastScan = &model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{other, sip}}}
	s.mu.Unlock()
	close(provider.release)
	got := <-result
	if got.err != nil || got.value == nil || !got.value.Adopted {
		t.Fatalf("the corroborated result was not adopted: %+v", got)
	}
	overrides, err := s.loadOverrides()
	if err != nil || overrides[sip.AppID].Source == nil || overrides[other.AppID].Source != nil {
		t.Fatalf("persisted source was not bound to the original id: %+v, %v", overrides, err)
	}
	if s.lastScan.Manifest.Apps[0].Source.GitHubRepo != "" || s.lastScan.Manifest.Apps[1].SourceStatus != model.SourceIdentified {
		t.Fatal("a reordered scan changed the wrong app")
	}
}

func TestLateAIResultCannotOverwriteUserChoice(t *testing.T) {
	old := model.AppEntry{AppID: "app.sip", DisplayName: "Sip", Source: model.SourceInfo{GitHubRepo: "joeseesun/sip"}}
	for _, action := range []string{"edit", "remove"} {
		t.Run(action, func(t *testing.T) {
			s := testService(t, old)
			provider := identifyStub{started: make(chan struct{}), release: make(chan struct{}), result: ai.IdentifyResult{GitHubRepo: old.Source.GitHubRepo, Confidence: .9}}
			done := make(chan error, 1)
			go func() {
				_, err := s.identifyAppWithProvider(context.Background(), old.AppID, provider)
				done <- err
			}()
			awaitSignal(t, provider.started)
			if action == "edit" {
				if _, err := s.UpdateAppSource(old.AppID, "", "", "https://example.test/project", "", ""); err != nil {
					t.Fatal(err)
				}
			} else {
				s.mu.Lock()
				s.lastScan = &model.ScanResult{}
				s.mu.Unlock()
			}
			close(provider.release)
			if err := <-done; err == nil {
				t.Fatal("the original request was allowed to commit after the app changed")
			}
			overrides, err := s.loadOverrides()
			if err != nil {
				t.Fatal(err)
			}
			if action == "edit" && overrides[old.AppID].Source.HomepageURL != "https://example.test/project" {
				t.Fatal("the manual source was not preserved")
			}
			if action == "remove" && len(overrides) != 0 {
				t.Fatal("a removed app received an override")
			}
		})
	}
}

func TestCancelAndRestartBatchIdentify(t *testing.T) {
	app := model.AppEntry{AppID: "app.sip", DisplayName: "Sip", Source: model.SourceInfo{GitHubRepo: "joeseesun/sip"}}
	s := testService(t, app)
	provider := identifyStub{started: make(chan struct{}), release: make(chan struct{}), result: ai.IdentifyResult{GitHubRepo: app.Source.GitHubRepo, Confidence: .9}}
	oldCtx, oldCancel := context.WithCancel(context.Background())
	s.batchAIState = BatchIdentifyState{Running: true, Total: 1}
	s.batchAICancel = oldCancel
	done := make(chan struct{})
	go func() {
		s.runBatchIdentify(oldCtx, oldCancel, []model.AppEntry{app}, provider)
		close(done)
	}()
	awaitSignal(t, provider.started)
	if result := s.CancelBatchIdentify(); result.Running || !result.Cancelled {
		t.Fatal("cancel did not close the original batch")
	}
	newCtx, newCancel := context.WithCancel(context.Background())
	defer newCancel()
	s.mu.Lock()
	s.batchAIState = BatchIdentifyState{Running: true, Total: 2, CurrentApp: "new task"}
	s.batchAICancel = newCancel
	s.mu.Unlock()
	close(provider.release)
	awaitSignal(t, done)
	state := s.GetBatchIdentifyState()
	overrides, err := s.loadOverrides()
	if !state.Running || state.CurrentApp != "new task" || len(overrides) != 0 || err != nil || newCtx.Err() != nil {
		t.Fatalf("a cancelled request changed the new batch: %+v, %v", state, err)
	}
}

func TestUncorroboratedAIResultRemainsASuggestion(t *testing.T) {
	app := model.AppEntry{AppID: "app.unknown", DisplayName: "Unknown test app"}
	s := testService(t, app)
	res, err := s.identifyAppWithProvider(context.Background(), app.AppID, identifyStub{
		result: ai.IdentifyResult{GitHubRepo: "hints/unknown", Confidence: .99},
	})
	if err != nil || res == nil || res.Adopted || res.SafetyLevel != ai.SafetyYellow {
		t.Fatalf("unverified AI source should remain a suggestion: %+v, %v", res, err)
	}
	if _, err := os.Stat(s.overridesPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unverified suggestion changed the saved source")
	}
}

func TestManualSourcePersistsAndRepeatedPathsDoNotDuplicate(t *testing.T) {
	manual := model.AppEntry{AppID: "portable.product", DisplayName: "Product", InstallKind: model.InstallKindPortable, ActuallyUsed: true}
	auto := model.AppEntry{AppID: "publisher.product", DisplayName: "Product", InstallKind: model.InstallKindInstaller}
	s := testService(t, manual)
	path := filepath.Join(t.TempDir(), "product.exe")
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.localMeta[manual.AppID] = scanner.LocalAppMeta{AppID: manual.AppID, RawExePath: path}
	if _, err := s.UpdateAppSource(manual.AppID, "", "", "https://example.test/manual", "", ""); err != nil {
		t.Fatal(err)
	}
	overrides, err := s.loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	missing := watcher.ManualEnrollRecord{
		Entry: model.AppEntry{AppID: "portable.missing", ActuallyUsed: true},
		Meta:  scanner.LocalAppMeta{RawExePath: path + ".absent"},
	}
	res := model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{auto}}}
	meta := map[string]scanner.LocalAppMeta{auto.AppID: {AppID: auto.AppID, RawExePath: path}}
	mergeManualRecords(&res, meta, []watcher.ManualEnrollRecord{{Entry: manual, Meta: s.localMeta[manual.AppID]}, missing}, overrides)
	apps := res.Manifest.Apps
	if len(apps) != 2 || apps[0].AppID != auto.AppID || apps[0].InstallKind != model.InstallKindInstaller || apps[0].Source.HomepageURL != "https://example.test/manual" {
		t.Fatalf("automatic and manual entries were not merged correctly: %+v", apps)
	}
	if !apps[1].LocationUnavailable || apps[1].ActuallyUsed || res.Summary.TotalFound != 1 || res.Summary.ActuallyUsed != 1 {
		t.Fatalf("invalid location still counted as installed: %+v / %+v", apps[1], res.Summary)
	}
	res.Manifest.Apps = nil
	mergeManualRecords(&res, make(map[string]scanner.LocalAppMeta), []watcher.ManualEnrollRecord{{Entry: manual, Meta: s.localMeta[manual.AppID]}}, overrides)
	if len(res.Manifest.Apps) != 1 || res.Manifest.Apps[0].Source.HomepageURL != "https://example.test/manual" {
		t.Fatal("the source override disappeared for a manually collected app")
	}
}

func TestSourceSaveFailureDoesNotPublishAnUnsavedChange(t *testing.T) {
	app := model.AppEntry{AppID: "app.test"}
	s := testService(t, app)
	if err := os.Mkdir(s.overridesPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAppSource(app.AppID, "", "", "https://example.test/manual", "", ""); err == nil {
		t.Fatal("source save failure was reported as success")
	}
	if s.lastScan.Manifest.Apps[0].Source.HomepageURL != "" {
		t.Fatal("an unsaved source was published in the local inventory")
	}
}

func TestComparisonDoesNotPlanAnUpgradeForALockedLocalApp(t *testing.T) {
	local := model.AppEntry{AppID: "test.app", Version: "1.0", CustomLocked: true}
	s := testService(t, local)
	remote := model.MachineManifest{MachineID: "test-peer", Apps: []model.AppEntry{{
		AppID: local.AppID, Version: "2.0", Source: model.SourceInfo{GitHubRepo: "sample/project"},
	}}}
	plan := s.planComparisonLocked(remote, nil, s.defaultPortableRoot())
	item := plan.Items[0]
	if item.Status != model.DiffOutdatedLocal || eligibleItem(item) || item.InstallBlockedReason == "" {
		t.Fatalf("locked software should remain visible but never execute: %+v", item)
	}
}

func TestPeerCacheKeepsSnapshotsOutsideCloudWorkspace(t *testing.T) {
	s := testService(t)
	manifest := model.MachineManifest{MachineID: "test-peer", UpdatedAt: "2026-12-25T12:00:00+08:00"}
	if err := s.savePeerBundle(peer.PeerBundle{Manifest: manifest}); err != nil {
		t.Fatal(err)
	}
	older := manifest
	older.UpdatedAt = "2026-12-25T01:00:00Z"
	if err := s.savePeerBundle(peer.PeerBundle{Manifest: older}); err == nil {
		t.Fatal("older peer data overwrote a newer snapshot")
	}
	got, err := s.readRemoteManifest(manifest.MachineID)
	if err != nil || got.UpdatedAt != manifest.UpdatedAt {
		t.Fatalf("incorrect cached snapshot: %+v, %v", got, err)
	}
	if _, err := syncer.LoadMachineByID(s.cloudSyncDir(""), manifest.MachineID); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a paired machine leaked into the cloud workspace")
	}
	diff, err := s.CompareWithMachine(manifest.MachineID)
	if err != nil || diff.Freshness != "cached" || diff.RemoteUpdatedAt != manifest.UpdatedAt || diff.RefreshError != "" {
		t.Fatalf("cache selection was reported as a live refresh: %+v, %v", diff, err)
	}
}
