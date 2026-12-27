package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/syncer"
)

// The main window only needs activity, not a new pairing code or a list of IPs.
type ShareActivity struct {
	Hosting          bool                    `json:"hosting"`
	WaitingForPeer   bool                    `json:"waitingForPeer"`
	LastIncomingPeer *peer.IncomingPeerEvent `json:"lastIncomingPeer,omitempty"`
	PeerScanRevision uint64                  `json:"peerScanRevision,omitempty"`
}

func (s *AppService) GetShareActivity() ShareActivity {
	hosting, waiting, last := s.peerMgr.ShareActivity()
	s.mu.RLock()
	revision := s.peerScanRevision
	s.mu.RUnlock()
	return ShareActivity{Hosting: hosting, WaitingForPeer: waiting, LastIncomingPeer: last, PeerScanRevision: revision}
}

// LANAuthorization is a display record. Credentials and routes stay in Go.
type LANAuthorization struct {
	MachineID   string `json:"machineId"`
	MachineName string `json:"machineName"`
	PairedAt    string `json:"pairedAt"`
}

func (s *AppService) ListLANAuthorizations() []LANAuthorization {
	list := make([]LANAuthorization, 0)
	for id, info := range s.peerMgr.AllPairedPeers() {
		if info.Mode == "lan_direct" || info.Durable || info.InboundToken != "" {
			list = append(list, LANAuthorization{MachineID: id, MachineName: info.MachineName, PairedAt: info.PairedAt})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].PairedAt == list[j].PairedAt {
			return list[i].MachineID < list[j].MachineID
		}
		return list[i].PairedAt > list[j].PairedAt
	})
	return list
}

func (s *AppService) RevokeLANPeer(machineID string) (peer.ShareStatus, error) {
	status, err := s.peerMgr.RevokeLANPeerWithIntent(machineID, func() error {
		return s.recordLANRevocation(machineID)
	})
	// A failed disk write can still close the listener and revoke the in-memory
	// authorization. Never leave an earlier confirmation usable in either case.
	s.mu.Lock()
	delete(s.confirmedDiffs, machineID)
	if plan := s.pendingInstall; plan != nil && plan.machine == machineID {
		s.pendingInstall = nil
	}
	s.mu.Unlock()
	return status, err
}

func (s *AppService) StopPublicPairing() peer.ShareStatus {
	return s.peerMgr.StopPublicPairing()
}

func (s *AppService) lanRevocationDir() string {
	return filepath.Join(s.store.DataDir(), "lan-revocations")
}

func lanRevocationFilename(machineID string) string {
	return fmt.Sprintf("%x.pending", sha256.Sum256([]byte(machineID)))
}

func (s *AppService) recordLANRevocation(machineID string) error {
	dir := s.lanRevocationDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("撤销记录目录不可用")
	}
	file, err := os.CreateTemp(dir, ".writing-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(machineID + "\n")
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, lanRevocationFilename(machineID)))
}

func (s *AppService) pendingLANRevocations() ([]string, error) {
	dir := s.lanRevocationDir()
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("无法读取撤销记录目录")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var devices []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".pending") {
			continue
		}
		file, err := root.Open(entry.Name())
		if err != nil {
			continue
		}
		content, err := io.ReadAll(io.LimitReader(file, 130))
		file.Close()
		machineID, complete := strings.CutSuffix(string(content), "\n")
		if err == nil && complete && syncer.ValidMachineID(machineID) && entry.Name() == lanRevocationFilename(machineID) {
			devices = append(devices, machineID)
		}
	}
	return devices, nil
}

func (s *AppService) restoreLANRevocations() {
	if devices, err := s.pendingLANRevocations(); err == nil {
		s.peerMgr.RestoreLANRevocations(devices)
	}
}

// The peer manager serializes this callback with local revocation and pairing.
// Keep the recovery markers until the main authorization file is replaced.
func (s *AppService) saveLANAuthorizationState() error {
	if err := s.savePairedPeersToDisk(); err != nil {
		return err
	}
	devices, err := s.pendingLANRevocations()
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return nil
	}
	authorizations, err := os.OpenFile(s.pairedPeersPath(), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(authorizations.Sync(), authorizations.Close()); err != nil {
		return err
	}
	for _, id := range devices {
		if err := os.Remove(filepath.Join(s.lanRevocationDir(), lanRevocationFilename(id))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("清理已保存的撤销标记失败: %w", err)
		}
	}
	return nil
}
