package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
)

func TestRevokeAccessInvalidatesOnlyThatDeviceAndSurvivesRestart(t *testing.T) {
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	s.peerMgr.SetOnLANRouteChanged(s.saveLANAuthorizationState)
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{
		"first":  {Mode: "lan_direct", MachineName: "Notebook", Durable: true, BaseURL: "http://127.0.0.1:8008", AuthToken: "private-token", InboundToken: "private-inbound"},
		"second": {Mode: "public_relay", Durable: true, InboundToken: "private-second", BaseURL: "http://127.0.0.1:8009", AuthToken: "private-outbound"},
		"relay":  {Mode: "public_relay"},
	})
	if err := s.savePairedPeersToDisk(); err != nil {
		t.Fatal(err)
	}
	list := s.ListLANAuthorizations()
	if len(list) != 2 || list[0].MachineID != "first" || list[1].MachineID != "second" {
		t.Fatal(list)
	}
	wire, err := json.Marshal([]any{list, s.GetShareActivity()})
	if err != nil || strings.Contains(string(wire), "private-") || strings.Contains(string(wire), "127.0.0.1") || strings.Contains(string(wire), "lanPin") {
		t.Fatal("access list or activity exposed credentials")
	}
	s.confirmedDiffs = map[string]model.DiffResult{"first": {}, "second": {}}
	s.pendingInstall = &installPlan{id: "checked", machine: "first", expires: time.Now().Add(time.Minute)}
	if _, err := s.RevokeLANPeer("first"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.confirmedDiffs["first"]; ok || len(s.confirmedDiffs) != 1 || s.pendingInstall != nil {
		t.Fatal("the revoked route retained a previous install plan or cleared an unrelated comparison")
	}
	s.peerMgr = peer.NewManager(nil)
	s.loadPairedPeersFromDisk()
	s.restoreLANRevocations()
	list = s.ListLANAuthorizations()
	if len(list) != 1 || list[0].MachineID != "second" {
		t.Fatal(list)
	}
	if _, ok := s.peerMgr.GetPairedPeer("relay"); !ok {
		t.Fatal("unrelated relay-only device was removed")
	}
}

func TestLANRevocationMarkerSuppressesOnlyTheRecordedDeviceAfterRestart(t *testing.T) {
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{
		"revoked": {Mode: "lan_direct", Durable: true, BaseURL: "http://127.0.0.1:8008", AuthToken: "fixture-outbound", InboundToken: "fixture-inbound"},
		"kept":    {Mode: "lan_direct", Durable: true, BaseURL: "http://127.0.0.1:8009", AuthToken: "fixture-second", InboundToken: "fixture-second-inbound"},
	})
	if err := s.savePairedPeersToDisk(); err != nil {
		t.Fatal(err)
	}
	diskFailure := errors.New("synthetic failure replacing the authorization file")
	s.peerMgr.SetOnLANRouteChanged(func() error { return diskFailure })
	if _, err := s.RevokeLANPeer("revoked"); !errors.Is(err, diskFailure) || !strings.Contains(err.Error(), "撤销已登记") {
		t.Fatalf("recovery state was not reported after the write error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.lanRevocationDir(), lanRevocationFilename("kept")), []byte("revoked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.peerMgr = peer.NewManager(nil)
	s.loadPairedPeersFromDisk()
	if _, stillOnDisk := s.peerMgr.GetPairedPeer("revoked"); !stillOnDisk {
		t.Fatal("fixture did not retain the previous authorization on disk")
	}
	s.restoreLANRevocations()
	if _, found := s.peerMgr.GetPairedPeer("revoked"); found {
		t.Fatal("old access returned after restart despite its recovery marker")
	}
	if _, found := s.peerMgr.GetPairedPeer("kept"); !found {
		t.Fatal("another device was disabled by an invalid marker")
	}
	if err := s.saveLANAuthorizationState(); err != nil {
		t.Fatal(err)
	}
	if devices, err := s.pendingLANRevocations(); err != nil || len(devices) != 0 {
		t.Fatalf("successful persistence left a pending revocation: %v, %v", devices, err)
	}
	// A later explicit pairing writes a new record for the same device.
	s.peerMgr = peer.NewManager(nil)
	s.loadPairedPeersFromDisk()
	s.restoreLANRevocations()
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{
		"revoked": {Mode: "lan_direct", Durable: true, BaseURL: "http://127.0.0.1:8108", AuthToken: "fixture-new", InboundToken: "fixture-new-inbound"},
	})
	if err := s.savePairedPeersToDisk(); err != nil {
		t.Fatal(err)
	}
	s.peerMgr = peer.NewManager(nil)
	s.loadPairedPeersFromDisk()
	s.restoreLANRevocations()
	if info, ok := s.peerMgr.GetPairedPeer("revoked"); !ok || info.AuthToken != "fixture-new" {
		t.Fatal("a completed revocation invalidated the later pairing")
	}
}

func TestLANRevocationWithoutWritableMarkerReportsRestartLimit(t *testing.T) {
	s := testService(t)
	s.peerMgr = peer.NewManager(nil)
	s.peerMgr.LoadPairedPeers(map[string]peer.PairedPeerInfo{"peer": {Mode: "lan_direct", InboundToken: "fixture"}})
	if err := s.savePairedPeersToDisk(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.lanRevocationDir(), []byte("fixture prevents marker directory creation"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.peerMgr.SetOnLANRouteChanged(func() error { return errors.New("fixture failure replacing authorization file") })
	if status, err := s.RevokeLANPeer("peer"); status.Hosting || err == nil || !strings.Contains(err.Error(), "重启后的撤销尚未保存") {
		t.Fatalf("double write failure did not explain restart risk: %v", err)
	}
	if _, found := s.peerMgr.GetPairedPeer("peer"); found {
		t.Fatal("double write failure restored live credentials")
	}
	s.peerMgr = peer.NewManager(nil)
	s.loadPairedPeersFromDisk()
	s.restoreLANRevocations()
	if _, found := s.peerMgr.GetPairedPeer("peer"); !found {
		t.Fatal("restart disabled an existing credential without a reliable marker")
	}
}
