package peer

import (
	"errors"
	"fmt"

	"github.com/appsync-project/appsync/internal/syncer"
)

var errLANPairRevoked = errors.New("配对期间撤销了该设备的直连授权，请重新发起配对")

// RevokeLANPeer stops active sharing and removes one device's direct credentials.
// The service owns the saved inventory, which remains available after revocation.
func (m *Manager) RevokeLANPeer(machineID string) (ShareStatus, error) {
	return m.RevokeLANPeerWithIntent(machineID, nil)
}

// RevokeLANPeerWithIntent records an optional per-device recovery marker before
// removing the authorization from the main store. Both writes are serialized
// with pairing and route changes.
func (m *Manager) RevokeLANPeerWithIntent(machineID string, recordIntent func() error) (ShareStatus, error) {
	if !syncer.ValidMachineID(machineID) {
		return m.GetStatus(), errors.New("目标设备标识无效")
	}
	m.pairingMu.Lock()
	// Closing first cancels old exchange requests and any active transfers.
	m.lanHost.Stop()
	var intentErr error
	if recordIntent != nil {
		intentErr = recordIntent()
	}
	m.removeLANAuthorization(machineID)
	err := m.savePendingLANRemoval()
	m.pairingMu.Unlock()
	if err != nil && recordIntent != nil {
		if intentErr != nil {
			err = fmt.Errorf("局域网共享已停止，但重启后的撤销尚未保存，请在退出前重试：%w", errors.Join(err, intentErr))
		} else {
			err = fmt.Errorf("撤销已登记，下次启动会拦截旧授权。%w", err)
		}
	}
	return m.GetStatus(), err
}

// RestoreLANRevocations applies only the devices recorded in intact recovery
// markers. A clean or unclean shutdown alone does not revoke any device.
func (m *Manager) RestoreLANRevocations(machineIDs []string) {
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	for _, machineID := range machineIDs {
		if syncer.ValidMachineID(machineID) {
			m.removeLANAuthorization(machineID)
		}
	}
}

// removeLANAuthorization is called with pairingMu held.
func (m *Manager) removeLANAuthorization(machineID string) {
	m.lanGeneration++
	m.lanRemovedAt[machineID] = m.lanGeneration
	delete(m.lanReservations, machineID)
	m.mu.Lock()
	previous, exists := m.pairedPeers[machineID]
	if exists && previous.Mode == "public_relay" {
		previous.BaseURL, previous.AuthToken, previous.InboundToken = "", "", ""
		previous.Durable = false
		m.pairedPeers[machineID] = previous
	} else {
		delete(m.pairedPeers, machineID)
	}
	delete(m.lanUnavailable, machineID)
	if m.lastIncoming != nil && m.lastIncoming.MachineID == machineID && m.lastIncoming.Mode == "lan_direct" {
		m.lastIncoming = nil
	}
	m.mu.Unlock()
	m.lanRemovalUnsaved = true
}

// savePendingLANRemoval runs under pairingMu. Sharing stays off until the
// service can replace the persisted authorization records.
func (m *Manager) savePendingLANRemoval() error {
	if !m.lanRemovalUnsaved {
		return nil
	}
	m.mu.RLock()
	save := m.onLANRouteChanged
	m.mu.RUnlock()
	if save != nil {
		if err := save(); err != nil {
			return fmt.Errorf("局域网共享已停止，配对授权文件的更新尚未完成，请重试：%w", err)
		}
	}
	m.lanRemovalUnsaved = false
	return nil
}
