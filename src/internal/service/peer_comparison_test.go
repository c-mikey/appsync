//go:build windows || darwin

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

func TestPeerRouteAvailabilityChangesOnlyTheTransferPlan(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("program-only ZIP does not support signed macOS bundles")
	}
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	remote := model.MachineManifest{
		MachineID: "remote", MachineName: "Remote", OS: runtime.GOOS, Arch: runtime.GOARCH, UpdatedAt: "2026-12-25T02:00:00Z",
		Apps: []model.AppEntry{
			{AppID: "direct-only", DisplayName: "Loopback Transfer", InstallKind: model.InstallKindPortable, Version: "1.0", PortableShareAvailable: true},
			{AppID: "direct-and-website", DisplayName: "Loopback Website", InstallKind: model.InstallKindPortable, Version: "1.0", PortableShareAvailable: true,
				Source: model.SourceInfo{Kind: "official_web", HomepageURL: "https://vendor.example.org/download", ResolvedBy: "known_source"}},
		},
	}
	var online atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/refresh" || !online.Load() {
			http.Error(w, "sharing inactive", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(peer.PeerBundle{Manifest: remote, Fresh: true})
	}))
	defer server.Close()
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{remote.MachineID: {
		MachineID: remote.MachineID, Mode: "lan_direct", Durable: true, BaseURL: server.URL, AuthToken: "test-route",
	}})
	if err := s.savePeerBundle(peer.PeerBundle{Manifest: remote}); err != nil {
		t.Fatal(err)
	}
	online.Store(true)
	if _, err := s.peerMgr.RefreshLANPeer(context.Background(), remote.MachineID); err != nil {
		t.Fatal(err)
	}
	initial, err := s.CompareWithMachine(remote.MachineID)
	if err != nil || initial.MissingCount != 2 {
		t.Fatalf("paired snapshot did not produce both rows: %v", err)
	}
	for _, row := range initial.Items {
		if !eligibleItem(row) || row.InstallChannel != "lan_peer" {
			t.Fatalf("expected a reviewable LAN channel for %s", row.AppID)
		}
	}
	online.Store(false)
	if _, err := s.peerMgr.RefreshLANPeer(context.Background(), remote.MachineID); err == nil {
		t.Fatal("the fixture returned a live inventory after sharing stopped")
	}
	cached, err := s.CompareWithMachine(remote.MachineID)
	if err != nil || cached.Freshness != "cached" || cached.MissingCount != 2 {
		t.Fatalf("cached comparison lost coverage while the route was unavailable: %v", err)
	}
	byID := actionableItems(*cached)
	if row := byID["direct-only"]; row.InstallChannel != "" || !strings.Contains(row.InstallBlockedReason, "当前无法直传") {
		t.Fatalf("an unavailable route remained selectable: %+v", row)
	}
	if row := byID["direct-and-website"]; !eligibleItem(row) || row.InstallChannel != "website" {
		t.Fatalf("route failure hid an independently usable source: %+v", row)
	}
	if _, err := s.PrepareInstall(t.Context(), remote.MachineID, []string{"direct-only"}, ""); err == nil {
		t.Fatal("the install review accepted a blocked cached selection")
	}
	online.Store(true)
	if _, err := s.peerMgr.RefreshLANPeer(context.Background(), remote.MachineID); err != nil {
		t.Fatal(err)
	}
	current, err := s.CompareWithMachine(remote.MachineID)
	if err != nil {
		t.Fatal(err)
	}
	if row := actionableItems(*current)["direct-only"]; !eligibleItem(row) || row.InstallChannel != "lan_peer" {
		t.Fatalf("the direct route was not restored on a successful refresh: %+v", row)
	}
}

func TestComparisonDoesNotOfferIncompleteMacAppArchive(t *testing.T) {
	s := testService(t)
	s.lastScan.Summary.StoreScanError = "simulated Windows Store enumeration failure"
	s.peerMgr = peer.NewManager(nil)
	remote := model.MachineManifest{
		MachineID: "mac", OS: "darwin", Arch: runtime.GOARCH,
		Apps: []model.AppEntry{
			{AppID: "mac-only", DisplayName: "Mac App", InstallKind: model.InstallKindPortable, Version: "1.0", PortableShareAvailable: true},
			{AppID: "mac-site", DisplayName: "Mac Website", InstallKind: model.InstallKindPortable, Version: "1.0", PortableShareAvailable: true,
				Source: model.SourceInfo{Kind: "official_web", HomepageURL: "https://vendor.example.org/download", ResolvedBy: "known_source"}},
			{AppID: "mac-store", DisplayName: "Mac Store App", InstallKind: model.InstallKindMSIX, Version: "1.0",
				Source: model.SourceInfo{Kind: "app_store", MSIXFamily: "com.example.macos.app"}},
		},
	}
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{"mac": {
		MachineID: "mac", Mode: "lan_direct", Durable: true, BaseURL: "http://127.0.0.1:18765", AuthToken: "test-route",
	}})
	items := actionableItems(s.planComparisonLocked(remote))
	if row := items["mac-only"]; row.InstallChannel != "" || !strings.Contains(row.InstallBlockedReason, "macOS 应用签名") {
		t.Fatalf("an incomplete macOS archive appeared installable: %+v", row)
	}
	if row := items["mac-site"]; row.InstallChannel != "website" || !eligibleItem(row) {
		t.Fatalf("the verified website was lost when macOS directory transfer was disabled: %+v", row)
	}
	if row := items["mac-store"]; row.InstallChannel != "" || !strings.Contains(row.InstallBlockedReason, "Mac App Store") {
		t.Fatalf("the Mac Store app was treated as a Windows package: %+v", row)
	}
}

func TestPairedSnapshotRemainsTheSourceForComparisonAndInstall(t *testing.T) {
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	direct := model.MachineManifest{MachineID: "paired", MachineName: "Paired", UpdatedAt: "2026-12-25T02:00:00Z", Apps: []model.AppEntry{
		{AppID: "pair.app", DisplayName: "Paired Copy", Version: "2.0"},
	}}
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{direct.MachineID: {
		MachineID: direct.MachineID, Durable: true, Mode: "lan_direct", BaseURL: "http://127.0.0.1:18765", AuthToken: "test-route",
	}})
	if err := s.savePairedBundle(peer.PeerBundle{Manifest: direct}); err != nil {
		t.Fatal(err)
	}
	cloud := direct
	cloud.UpdatedAt = "2026-12-25T12:00:00Z"
	cloud.Apps = []model.AppEntry{{AppID: "cloud.app", DisplayName: "Cloud Copy", Version: "1.0"}}
	if _, err := syncer.SaveLocalManifest(s.cloudSyncDir(""), cloud); err != nil {
		t.Fatal(err)
	}
	older := cloud
	older.UpdatedAt = "2026-12-25T01:00:00Z"
	if err := s.savePairedBundle(peer.PeerBundle{Manifest: older}); err != nil {
		t.Fatalf("renewed pairing rejected an older snapshot: %v", err)
	}
	if err := s.savePeerBundle(peer.PeerBundle{Manifest: older, Fresh: true}); !errors.Is(err, errOlderPeerSnapshot) {
		t.Fatalf("explicit live refresh accepted an older snapshot: %v", err)
	}
	current, err := s.readRemoteManifest(direct.MachineID)
	if err != nil || current.UpdatedAt != direct.UpdatedAt || current.Apps[0].AppID != direct.Apps[0].AppID {
		t.Fatalf("paired snapshot was replaced by a different source or an older exchange: %+v / %v", current, err)
	}
	devices, err := s.ListSyncedMachines()
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range devices {
		if device.MachineID == direct.MachineID {
			if device.UpdatedAt != direct.UpdatedAt || device.RefreshMode != "direct" {
				t.Fatalf("device entry advertised an inventory different from the comparison: %+v", device)
			}
			return
		}
	}
	t.Fatal("paired device disappeared from the device list")
}

func TestComparisonKeepsUnverifiedRegistrationWebsiteOutOfInstallPlans(t *testing.T) {
	s := testService(t)
	const clueURL = "https://legacy.example.org/download"
	remote := model.MachineManifest{MachineID: "older", OS: "windows", Apps: []model.AppEntry{
		{AppID: "unknown", DisplayName: "Unknown Publisher App", InstallKind: model.InstallKindInstaller, Version: "1.0",
			Source: model.SourceInfo{Kind: "official_web", HomepageURL: clueURL, ResolvedBy: "registry_url"}},
		{AppID: "verified", DisplayName: "Capwise", Version: "1.0", InstallKind: model.InstallKindInstaller,
			ExeName: "Capwise.exe", Publisher: "capwise", PEProductName: "Capwise",
			Source: model.SourceInfo{Kind: "official_web", HomepageURL: clueURL, ResolvedBy: "electron_meta"}},
	}}
	items := actionableItems(s.planComparisonLocked(remote))
	unknown := items["unknown"]
	if unknown.InstallChannel != "" || unknown.RemoteApp == nil || unknown.RemoteApp.Source.Kind != scanner.MetadataWebsiteKind ||
		unknown.RemoteApp.Source.HomepageURL != clueURL || !strings.Contains(unknown.InstallBlockedReason, "尚未核验") {
		t.Fatalf("the registration website was lost or treated as approval to install: %+v", unknown)
	}
	if verified := items["verified"]; verified.InstallChannel != "github_release" || verified.RemoteApp.Source.GitHubRepo != "joeseesun/capwise" {
		t.Fatalf("a metadata clue hid an independently corroborated source: %+v", verified)
	}
}

func TestPartialPackageCoverageSurvivesPairingAndOfflineComparison(t *testing.T) {
	s := testService(t)
	remote := model.MachineManifest{
		MachineID: "partial-peer", MachineName: "Partial", OS: "windows", Arch: "amd64",
		UpdatedAt: "2026-12-25T01:00:00Z", StoreScanIncomplete: true,
		Apps: []model.AppEntry{
			{AppID: "example-desktop", DisplayName: "Desktop app", Version: "1.0", ActuallyUsed: true,
				InstallKind: model.InstallKindInstaller},
		},
	}
	if err := s.savePairedBundle(peer.PeerBundle{Manifest: usedManifest(remote)}); err != nil {
		t.Fatal(err)
	}
	diff, err := s.CompareWithMachine(remote.MachineID)
	if err != nil || !diff.RemoteStoreScanIncomplete || diff.MissingCount != 1 || diff.Items[0].AppID != "example-desktop" {
		t.Fatalf("partial scan lost its warning or known desktop apps: %+v / %v", diff, err)
	}
	remote.UpdatedAt = "2026-12-25T02:00:00Z"
	remote.StoreScanIncomplete = false
	if err := s.savePeerBundle(peer.PeerBundle{Manifest: usedManifest(remote), Fresh: true}); err != nil {
		t.Fatal(err)
	}
	diff, err = s.CompareWithMachine(remote.MachineID)
	if err != nil || diff.RemoteStoreScanIncomplete || diff.MissingCount != 1 {
		t.Fatalf("a successful scan did not clear the package warning: %+v / %v", diff, err)
	}
}

func TestPeerScanActivityOnlyReflectsSuccessfulFreshReads(t *testing.T) {
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	s.peerScanRevision = 5
	if _, _, err := s.sharedScan(false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.sharedScanWithContext(ctx, true); err == nil {
		t.Fatal("cancelled peer read was not stopped")
	}
	if rev := s.GetShareActivity().PeerScanRevision; rev != 5 {
		t.Fatalf("cached or cancelled read published an additional scan: %d", rev)
	}
}

func TestSavedDeviceRefreshModesFollowSelectedManifest(t *testing.T) {
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{
		"relay":    {MachineID: "relay", Mode: "public_relay"},
		"incoming": {MachineID: "incoming", Mode: "lan_direct", Durable: true, InboundToken: "test-inbound"},
	})
	for _, id := range []string{"relay", "incoming", "saved"} {
		if err := s.savePairedBundle(peer.PeerBundle{Manifest: model.MachineManifest{MachineID: id, MachineName: id, UpdatedAt: "2026-12-24T12:00:00Z"}}); err != nil {
			t.Fatal(err)
		}
	}
	current, err := s.ListSyncedMachines()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, device := range current {
		if device.IsCurrent {
			continue
		}
		count++
		if device.RefreshMode != device.MachineID {
			t.Fatalf("wrong route for %s: %s", device.MachineID, device.RefreshMode)
		}
	}
	if count != 3 {
		t.Fatalf("want 3 snapshots, got %d", count)
	}
	if s.machineRefreshMode("relay", s.cloudSyncDir("repo"), "repo") != "cloud" {
		t.Fatal("newer cloud copy requires an explicit cloud sync")
	}
}
