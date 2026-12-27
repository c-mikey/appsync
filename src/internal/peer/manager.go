package peer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

// Manager 统一管理「局域网/Tailscale 直连双向配对」与「公网零服务器加密双向配对码」
type Manager struct {
	mu                sync.RWMutex
	pairingMu         sync.Mutex // Serializes pairing commits, persistence, and share cancellation.
	lanHost           *LANHost
	publicPairCode    string
	publicRelayURL    string
	publicReadyAt     string
	publicExpiresAt   string
	publicState       string
	publicGeneration  uint64
	publicIssuedCodes map[string]bool
	waitingForPeer    bool
	relayWatchCancel  context.CancelFunc
	incomingSeq       int64
	lastIncoming      *IncomingPeerEvent
	pairedPeers       map[string]PairedPeerInfo // machineId -> 已配对直连信息
	lanUnavailable    map[string]bool
	// Pending LAN exchanges use a version captured before the first network request.
	// These fields are guarded by pairingMu.
	lanReservations   map[string]lanReservation
	lanRemovedAt      map[string]uint64
	lanGeneration     uint64
	lanRemovalUnsaved bool

	getManifest       func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)
	getIcons          func() map[string]string
	onIncomingPeer    func(bundle PeerBundle, info PairedPeerInfo) error
	onLANRouteChanged func() error
}

type lanReservation struct {
	token string
	users int
}

func NewManager(getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) *Manager {
	mgr := &Manager{
		lanHost:           NewLANHost(getManifest),
		publicRelayURL:    DefaultPublicRelayURL,
		publicIssuedCodes: make(map[string]bool),
		pairedPeers:       make(map[string]PairedPeerInfo),
		lanReservations:   make(map[string]lanReservation),
		lanUnavailable:    make(map[string]bool),
		lanRemovedAt:      make(map[string]uint64),
		getManifest:       getManifest,
		publicState:       "idle",
	}
	mgr.lanHost.authorize = mgr.pairedMachineForToken
	mgr.lanHost.onRoute = mgr.recordLANRoute
	mgr.lanHost.SetOnExchange(func(ctx context.Context, bundle PeerBundle, remoteAddr string) (string, error) {
		info := PairedPeerInfo{
			MachineID:   bundle.Manifest.MachineID,
			MachineName: bundle.Manifest.MachineName,
			Mode:        "lan_direct",
			PairedAt:    model.NowRFC3339(),
		}
		if bundle.LAN != nil && bundle.LAN.Token != "" {
			if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
				if baseURL, ok := peerBaseURL(host, bundle.LAN.Port); ok {
					info.BaseURL, info.AuthToken, info.Durable = baseURL, bundle.LAN.Token, true
				}
			}
		}
		bundle.LAN = nil
		info, err := mgr.recordIncomingPeer(ctx, bundle, info)
		if err != nil {
			return "", err
		}
		return info.InboundToken, nil
	})
	return mgr
}

// SetFreshManifestProvider supplies an actual rescan for a paired device's explicit refresh.
func (m *Manager) SetFreshManifestProvider(fn func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) {
	if fn == nil {
		m.SetFreshManifestProviderWithContext(nil)
		return
	}
	m.SetFreshManifestProviderWithContext(func(context.Context) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return fn()
	})
}

// SetFreshManifestProviderWithContext lets the scan stop when a paired request ends.
func (m *Manager) SetFreshManifestProviderWithContext(fn func(context.Context) (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) {
	m.lanHost.mu.Lock()
	m.lanHost.getFresh = fn
	m.lanHost.mu.Unlock()
}

// SetSummaryProvider supplies cached metadata for discovery and share status.
func (m *Manager) SetSummaryProvider(fn func() (machineID, machineName string, appCount int)) {
	m.lanHost.mu.Lock()
	m.lanHost.getSummary = fn
	m.lanHost.mu.Unlock()
}

func (m *Manager) SetPortableRootsProvider(fn func() []string) {
	m.lanHost.mu.Lock()
	m.lanHost.getRoots = fn
	m.lanHost.mu.Unlock()
}

func (m *Manager) pairedMachineForToken(token string) string {
	if token == "" {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, info := range m.pairedPeers {
		if subtle.ConstantTimeCompare([]byte(token), []byte(info.InboundToken)) == 1 {
			return id
		}
	}
	return ""
}

func peerBaseURL(host string, port int) (string, bool) {
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil || !validLANIP(ip) || port < 1 || port > 65535 {
		return "", false
	}
	return "http://" + net.JoinHostPort(ip.String(), strconv.Itoa(port)), true
}

func preferExistingDirect(info *PairedPeerInfo, existing PairedPeerInfo) {
	if info.InboundToken == "" {
		info.InboundToken = existing.InboundToken
	}
	if !info.Durable && (existing.Durable || info.BaseURL == "") {
		info.BaseURL = existing.BaseURL
		info.AuthToken = existing.AuthToken
		info.Durable = existing.Durable
	}
}

// SetIconProvider 注入本机紧凑图标提供器，配对时随软件清单一起加密传输给对方电脑
func (m *Manager) SetIconProvider(fn func() map[string]string) {
	m.mu.Lock()
	m.getIcons = fn
	m.mu.Unlock()
	m.lanHost.SetIconProvider(fn)
}

// SetOnIncomingPeer 注册对方连入完成双向握手时的回调（用于持久化对方清单与图标）
func (m *Manager) SetOnIncomingPeer(fn func(bundle PeerBundle, info PairedPeerInfo) error) {
	m.mu.Lock()
	m.onIncomingPeer = fn
	m.mu.Unlock()
}

// SetOnLANRouteChanged persists updated routes and revoked authorizations.
func (m *Manager) SetOnLANRouteChanged(fn func() error) {
	m.mu.Lock()
	m.onLANRouteChanged = fn
	m.mu.Unlock()
}

func (m *Manager) buildLocalBundle() (PeerBundle, error) {
	manifest, _, err := m.getManifest()
	if err != nil {
		return PeerBundle{}, err
	}
	manifest = syncer.ShareableManifest(manifest)
	m.mu.RLock()
	iconFn := m.getIcons
	m.mu.RUnlock()
	var icons map[string]string
	if iconFn != nil {
		icons = ManifestIcons(manifest, iconFn())
	}
	return PeerBundle{
		Manifest: manifest,
		Icons:    icons,
	}, nil
}

// ManifestIcons keeps the icons associated with entries in the given manifest.
func ManifestIcons(manifest model.MachineManifest, available map[string]string) map[string]string {
	icons := make(map[string]string)
	for _, app := range manifest.Apps {
		if icon := available[app.AppID]; icon != "" {
			icons[app.AppID] = icon
		}
	}
	return icons
}

func (m *Manager) recordIncomingPeer(ctx context.Context, bundle PeerBundle, info PairedPeerInfo) (PairedPeerInfo, error) {
	if bundle.Manifest.MachineID == "" {
		return PairedPeerInfo{}, errors.New("对方设备标识无效")
	}
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	if err := ctx.Err(); err != nil {
		return PairedPeerInfo{}, err
	}
	m.mu.Lock()
	previous, hadPrevious := m.pairedPeers[bundle.Manifest.MachineID]
	preferExistingDirect(&info, previous)
	if info.Mode == "lan_direct" && info.InboundToken == "" {
		info.InboundToken = m.lanReservations[info.MachineID].token
		if info.InboundToken == "" {
			info.InboundToken = rand.Text()
		}
	}
	m.pairedPeers[bundle.Manifest.MachineID] = info
	cb := m.onIncomingPeer
	m.mu.Unlock()
	if cb != nil {
		if err := cb(bundle, info); err != nil {
			m.restorePair(info.MachineID, previous, hadPrevious)
			return PairedPeerInfo{}, err
		}
	}
	m.mu.Lock()
	if info.BaseURL != previous.BaseURL || info.AuthToken != previous.AuthToken {
		delete(m.lanUnavailable, info.MachineID)
	}
	m.incomingSeq++
	ev := IncomingPeerEvent{
		Seq:         m.incomingSeq,
		MachineID:   bundle.Manifest.MachineID,
		MachineName: bundle.Manifest.MachineName,
		AppCount:    len(bundle.Manifest.Apps),
		IconCount:   len(bundle.Icons),
		Mode:        info.Mode,
		PairedAt:    info.PairedAt,
	}
	m.lastIncoming = &ev
	m.mu.Unlock()
	return info, nil
}

// reserveLANToken gives simultaneous incoming and outgoing exchanges for the
// same device one local token, including before either exchange has committed.
func (m *Manager) reserveLANToken(machineID string, generation uint64) (string, func(), error) {
	m.pairingMu.Lock()
	if err := m.checkLANRePair(machineID, generation); err != nil {
		m.pairingMu.Unlock()
		return "", nil, err
	}
	if info, _ := m.GetPairedPeer(machineID); info.InboundToken != "" {
		m.pairingMu.Unlock()
		return info.InboundToken, func() {}, nil
	}
	reservation := m.lanReservations[machineID]
	if reservation.token == "" {
		reservation.token = rand.Text()
	}
	reservation.users++
	m.lanReservations[machineID] = reservation
	m.pairingMu.Unlock()
	return reservation.token, func() {
		m.pairingMu.Lock()
		defer m.pairingMu.Unlock()
		current := m.lanReservations[machineID]
		if current.token != reservation.token {
			return
		}
		if current.users == 1 {
			delete(m.lanReservations, machineID)
		} else {
			current.users--
			m.lanReservations[machineID] = current
		}
	}, nil
}

func (m *Manager) recordOutgoingPeer(info PairedPeerInfo) PairedPeerInfo {
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	return m.storeOutgoingPeer(info)
}

func (m *Manager) recordOutgoingLANPeer(info PairedPeerInfo, generation uint64) (PairedPeerInfo, error) {
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	if err := m.checkLANRePair(info.MachineID, generation); err != nil {
		return PairedPeerInfo{}, err
	}
	return m.storeOutgoingPeer(info), nil
}

func (m *Manager) checkLANRePair(machineID string, generation uint64) error {
	removedAt := m.lanRemovedAt[machineID]
	if removedAt > generation {
		return errLANPairRevoked
	}
	if removedAt != 0 {
		return m.savePendingLANRemoval()
	}
	return nil
}

// storeOutgoingPeer completes a pairing while pairingMu is held.
func (m *Manager) storeOutgoingPeer(info PairedPeerInfo) PairedPeerInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	verifiedDirect := info.Durable && info.Mode == "lan_direct"
	preferExistingDirect(&info, m.pairedPeers[info.MachineID])
	m.pairedPeers[info.MachineID] = info
	if verifiedDirect {
		delete(m.lanUnavailable, info.MachineID)
	}
	return info
}

func (m *Manager) restorePair(id string, previous PairedPeerInfo, existed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed {
		m.pairedPeers[id] = previous
	} else {
		delete(m.pairedPeers, id)
	}
}

func (m *Manager) recordLANRoute(ctx context.Context, machineID, inboundToken, baseURL, remoteToken string) error {
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	previous, ok := m.pairedPeers[machineID]
	if !ok || previous.InboundToken != inboundToken {
		m.mu.Unlock()
		return errors.New("paired device changed")
	}
	if previous.Durable && previous.BaseURL == baseURL && previous.AuthToken == remoteToken {
		m.mu.Unlock()
		return nil
	}
	info := previous
	info.BaseURL, info.AuthToken, info.Durable = baseURL, remoteToken, true
	m.pairedPeers[machineID] = info
	cb := m.onLANRouteChanged
	m.mu.Unlock()
	if cb != nil {
		if err := cb(); err != nil {
			m.restorePair(machineID, previous, true)
			return err
		}
	}
	m.mu.Lock()
	delete(m.lanUnavailable, machineID)
	m.mu.Unlock()
	return nil
}

// An older outbound pairing could have no return token if sharing was off.
func (m *Manager) ensureLANReturnToken(machineID string, generation uint64) string {
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	if m.lanRemovedAt[machineID] > generation {
		return ""
	}
	m.mu.Lock()
	previous, ok := m.pairedPeers[machineID]
	if !ok || previous.InboundToken != "" {
		m.mu.Unlock()
		return previous.InboundToken
	}
	info := previous
	info.InboundToken = m.lanReservations[machineID].token
	if info.InboundToken == "" {
		info.InboundToken = rand.Text()
	}
	m.pairedPeers[machineID] = info
	cb := m.onLANRouteChanged
	m.mu.Unlock()
	if cb != nil {
		if err := cb(); err != nil {
			m.restorePair(machineID, previous, true)
			return ""
		}
	}
	return info.InboundToken
}

func (m *Manager) GetStatus() ShareStatus {
	hosting, port, pin := m.lanHost.Info()
	ips := []string{}

	m.mu.RLock()
	pubCode := m.publicPairCode
	pubRelay := m.publicRelayURL
	pubAt := m.publicReadyAt
	pubExpires := m.publicExpiresAt
	pubState := m.publicState
	waiting := m.waitingForPeer
	var lastInc *IncomingPeerEvent
	if m.lastIncoming != nil {
		cp := *m.lastIncoming
		lastInc = &cp
	}
	m.mu.RUnlock()

	directKey := ""
	if hosting && port > 0 && pin != "" {
		ips = append(ips, GetLocalIPs()...)
		if machineID, machineName, _ := m.lanHost.summary(); machineID != "" {
			payload := DirectSharePayload{
				MachineID:   machineID,
				MachineName: machineName,
				IPs:         ips,
				Port:        port,
				Pin:         pin,
			}
			if raw, err := json.Marshal(payload); err == nil {
				directKey = "APPSYNC-LAN:" + base64.RawURLEncoding.EncodeToString(raw)
			}
		}
	}

	return ShareStatus{
		Hosting:          hosting,
		Port:             port,
		LANIPs:           ips,
		LANPin:           pin,
		DirectShareKey:   directKey,
		PublicPairCode:   pubCode,
		PublicRelayURL:   pubRelay,
		PublicReadyAt:    pubAt,
		PublicState:      pubState,
		PublicExpiresAt:  pubExpires,
		WaitingForPeer:   waiting,
		LastIncomingPeer: lastInc,
	}
}

// ShareActivity returns only the in-memory status needed by background polling.
func (m *Manager) ShareActivity() (hosting bool, waiting bool, last *IncomingPeerEvent) {
	hosting, _, _ = m.lanHost.Info()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.lastIncoming != nil {
		event := *m.lastIncoming
		last = &event
	}
	return hosting, m.waitingForPeer, last
}

// RestoreLANPort only supplies a candidate for the next explicit start.
// Do not restore the binding address, PIN, or a running listener.
func (m *Manager) RestoreLANPort(port int) {
	if port < 1024 || port > 65535 {
		return
	}
	h := m.lanHost
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.port == 0 && h.server == nil {
		h.port = port
	}
}

// StartLANShare 开启本机局域网/Tailscale 直连共享并生成 6 位配对 PIN
func (m *Manager) StartLANShare() (ShareStatus, error) {
	m.pairingMu.Lock()
	err := m.savePendingLANRemoval()
	if err == nil {
		_, _, err = m.lanHost.Start()
	}
	m.pairingMu.Unlock()
	return m.GetStatus(), err
}

// StopLANShare 关闭局域网直连共享
func (m *Manager) StopLANShare() ShareStatus {
	m.pairingMu.Lock()
	m.lanHost.Stop()
	m.pairingMu.Unlock()
	return m.GetStatus()
}

// CreatePublicPairCode 生成公网端到端加密配对码，发布「本机清单 + 真实图标」，并在后台监听对方反向回传实现双向自动连接
func (m *Manager) CreatePublicPairCode(ctx context.Context, customRelayURL string) (ShareStatus, error) {
	m.pairingMu.Lock()
	m.mu.Lock()
	m.clearPublicPairing()
	generation := m.publicGeneration
	publishCtx, cancelPublish := context.WithCancel(ctx)
	m.relayWatchCancel = cancelPublish
	m.mu.Unlock()
	m.pairingMu.Unlock()
	defer cancelPublish()

	bundle, err := m.buildLocalBundle()
	if err != nil {
		return m.GetStatus(), err
	}
	relayURL := strings.TrimSpace(customRelayURL)
	if relayURL == "" {
		relayURL = DefaultPublicRelayURL
	}
	code, err := m.nextPublicPairCode(generation)
	if err != nil {
		return m.GetStatus(), fmt.Errorf("无法生成公网配对码: %w", err)
	}
	if err := PublishBundleToPublicRelay(publishCtx, relayURL, code, bundle); err != nil {
		return m.GetStatus(), err
	}

	const pairingWait = 20 * time.Minute
	m.pairingMu.Lock()
	m.mu.Lock()
	if m.publicGeneration != generation || publishCtx.Err() != nil {
		m.mu.Unlock()
		m.pairingMu.Unlock()
		return m.GetStatus(), errors.New("公网配对已取消或由新的配对码替换")
	}
	watchCtx, cancel := context.WithTimeout(context.Background(), pairingWait)
	m.relayWatchCancel = cancel
	m.publicPairCode = code
	m.publicRelayURL = relayURL
	m.publicReadyAt = model.NowRFC3339()
	m.publicExpiresAt = time.Now().Add(pairingWait).UTC().Format(time.RFC3339)
	m.publicState = "waiting"
	m.waitingForPeer = true
	m.mu.Unlock()
	m.pairingMu.Unlock()

	go func() {
		defer cancel()
		m.watchPublicRelayReply(watchCtx, generation, relayURL, code, bundle.Manifest.MachineID)
	}()

	return m.GetStatus(), nil
}

func (m *Manager) nextPublicPairCode(generation uint64) (string, error) {
	for range 8 {
		code, err := GeneratePublicPairCode()
		if err != nil {
			return "", err
		}
		m.mu.Lock()
		if m.publicGeneration != generation {
			m.mu.Unlock()
			return "", errors.New("公网配对已取消或由新的配对码替换")
		}
		if !m.publicIssuedCodes[code] {
			m.publicIssuedCodes[code] = true
			m.mu.Unlock()
			return code, nil
		}
		m.mu.Unlock()
	}
	return "", errors.New("无法生成新的公网配对码，请重试")
}

// StopPublicPairing stops this device's wait and clears the displayed code.
func (m *Manager) StopPublicPairing() ShareStatus {
	m.pairingMu.Lock()
	m.mu.Lock()
	m.clearPublicPairing()
	m.mu.Unlock()
	m.pairingMu.Unlock()
	return m.GetStatus()
}

// clearPublicPairing runs with both pairingMu and mu held.
func (m *Manager) clearPublicPairing() {
	m.publicGeneration++
	if m.relayWatchCancel != nil {
		m.relayWatchCancel()
	}
	m.relayWatchCancel = nil
	m.publicPairCode, m.publicReadyAt, m.publicExpiresAt = "", "", ""
	m.publicState, m.waitingForPeer = "idle", false
}

func (m *Manager) watchPublicRelayReply(ctx context.Context, generation uint64, relayURL, pairCode, localMachineID string) {
	defer func() {
		m.mu.Lock()
		if m.publicGeneration == generation {
			m.waitingForPeer = false
			m.relayWatchCancel = nil
			if m.publicState == "waiting" {
				m.publicState = "expired"
			}
		}
		m.mu.Unlock()
	}()

	timer := time.NewTimer(1500 * time.Millisecond)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			replyBundle, err := FetchReplyBundleFromPublicRelay(ctx, relayURL, pairCode)
			if err == nil && replyBundle != nil && replyBundle.Manifest.MachineID != "" &&
				replyBundle.Manifest.MachineID != localMachineID {
				info := PairedPeerInfo{
					MachineID:   replyBundle.Manifest.MachineID,
					MachineName: replyBundle.Manifest.MachineName,
					Mode:        "public_relay",
					PairedAt:    model.NowRFC3339(),
				}
				if _, err := m.recordIncomingPeer(ctx, *replyBundle, info); err == nil {
					m.mu.Lock()
					if m.publicGeneration == generation {
						m.publicState = "paired"
					}
					m.mu.Unlock()
					return
				}
			}
			timer.Reset(2500 * time.Millisecond)
		}
	}
}

var publicPairCodePattern = regexp.MustCompile(`^[0-9]{4}-[a-z]+-[a-z]+$`)

// ConnectByAnyCode 智能识别用户输入的配对码，完成双向配对（拉取对方清单与图标 + 自动回传本机清单与图标）：
// 1) APPSYNC-LAN:... -> 局域网/Tailscale 一步双向直连码
// 2) 8492-jade-fox   -> 公网零服务器端到端加密双向配对码
func (m *Manager) ConnectByAnyCode(ctx context.Context, code string, customRelayURL string) (*PeerBundle, *PairedPeerInfo, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, nil, errors.New("请输入对方电脑生成的配对码")
	}

	if strings.HasPrefix(code, "APPSYNC-LAN:") {
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(code, "APPSYNC-LAN:"))
		if err != nil {
			return nil, nil, errors.New("局域网分享码格式损坏，请重新复制")
		}
		var payload DirectSharePayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, nil, errors.New("解析局域网分享码失败")
		}
		return m.ConnectByLANDevice(ctx, payload.IPs, payload.Port, payload.Pin, payload.MachineID)
	}

	code = NormalizeCode(code)
	if !publicPairCodePattern.MatchString(code) {
		return nil, nil, errors.New("公网配对码应为 4 位数字和两个英文词，局域网 PIN 请在发现设备后输入")
	}
	// 公网配对码（端到端加密中继）
	relayURL := strings.TrimSpace(customRelayURL)
	if relayURL == "" {
		relayURL = DefaultPublicRelayURL
	}
	peerBundle, err := FetchBundleFromPublicRelay(ctx, relayURL, code)
	if err != nil {
		return nil, nil, err
	}

	// Send the local snapshot back before reporting success to the joining device.
	localBundle, err := m.buildLocalBundle()
	if err != nil {
		return nil, nil, err
	}
	if localBundle.Manifest.MachineID == peerBundle.Manifest.MachineID {
		return nil, nil, errors.New("不能使用本机的配对码连接自己")
	}
	if err := PublishReplyBundleToPublicRelay(ctx, relayURL, code, localBundle); err != nil {
		return nil, nil, fmt.Errorf("已读取对方快照，但回传本机快照失败，请重试：%w", err)
	}
	info := PairedPeerInfo{
		MachineID:   peerBundle.Manifest.MachineID,
		MachineName: peerBundle.Manifest.MachineName,
		Mode:        "public_relay",
		PairedAt:    model.NowRFC3339(),
	}
	info = m.recordOutgoingPeer(info)
	return peerBundle, &info, nil
}

// GetPairedPeer 查询指定远端电脑是否具备局域网/Tailscale 直连信息（用于直传绿色软件 ZIP）
func (m *Manager) GetPairedPeer(machineID string) (PairedPeerInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	info, ok := m.pairedPeers[machineID]
	return info, ok
}

// AllPairedPeers 导出全部已配对设备的直连信息（供持久化到磁盘）
func (m *Manager) AllPairedPeers() map[string]PairedPeerInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]PairedPeerInfo, len(m.pairedPeers))
	for k, v := range m.pairedPeers {
		out[k] = v
	}
	return out
}

// LoadPairedPeers 启动时恢复之前持久化的已配对设备直连信息
func (m *Manager) LoadPairedPeers(peers map[string]PairedPeerInfo) {
	if len(peers) == 0 {
		return
	}
	m.pairingMu.Lock()
	defer m.pairingMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range peers {
		if !syncer.ValidMachineID(k) || v.MachineID != "" && v.MachineID != k || m.lanRemovedAt[k] != 0 {
			continue
		}
		v.MachineID = k
		m.pairedPeers[k] = v
		delete(m.lanUnavailable, k)
	}
}

var ErrSnapshotOnly = errors.New("该设备通过公网配对码交换的是快照，请重新生成配对码获取新清单")

func directPeerClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			DisableKeepAlives:     true,
			ExpectContinueTimeout: time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// LANRouteUnavailable reports a failed refresh on the current paired route.
func (m *Manager) LANRouteUnavailable(machineID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lanUnavailable[machineID]
}

// RefreshLANPeer pulls a fresh scan and advertises our return route when sharing is active.
func (m *Manager) RefreshLANPeer(ctx context.Context, machineID string) (_ *PeerBundle, refreshErr error) {
	m.pairingMu.Lock()
	generation := m.lanGeneration
	info, ok := m.GetPairedPeer(machineID)
	m.pairingMu.Unlock()
	if !ok {
		return nil, errors.New("没有该设备的当前配对记录")
	}
	if info.Mode == "public_relay" && !info.Durable {
		return nil, ErrSnapshotOnly
	}
	if !info.Durable || info.BaseURL == "" || info.AuthToken == "" {
		return nil, errors.New("对方尚无可用的刷新地址。请让对方开启共享并刷新本机清单，或两端开启共享后重新配对")
	}
	defer func() {
		if ctx.Err() != nil {
			return
		}
		m.pairingMu.Lock()
		defer m.pairingMu.Unlock()
		if m.lanRemovedAt[machineID] > generation {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		current := m.pairedPeers[machineID]
		if current.BaseURL == info.BaseURL && current.AuthToken == info.AuthToken {
			if refreshErr == nil {
				delete(m.lanUnavailable, machineID)
			} else {
				m.lanUnavailable[machineID] = true
			}
		}
	}()
	endpoint, err := url.Parse(info.BaseURL)
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil || endpoint.RawQuery != "" ||
		endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") || !validLANIP(net.ParseIP(endpoint.Hostname())) {
		return nil, errors.New("已保存的局域网设备地址无效，请重新配对")
	}
	endpoint.Path = "/api/refresh"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-AppSync-Token", info.AuthToken)
	req.Header.Set(machineIDHeader, machineID)
	if hosting, port, _ := m.lanHost.Info(); hosting {
		if token := m.ensureLANReturnToken(machineID, generation); token != "" {
			req.Header.Set(callbackPortHeader, strconv.Itoa(port))
			req.Header.Set(callbackTokenHeader, token)
		}
	}
	resp, err := directPeerClient().Do(req)
	if err != nil {
		return nil, errors.New("无法连接对方；请确认对方已开启共享，且双方在同一局域网或 Tailscale 网络")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusNotFound:
		return nil, errors.New("对方设备的局域网访问授权已失效，请重新配对")
	case http.StatusConflict:
		return nil, errWrongLANPeer
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("对方未能完成实时扫描（HTTP %d）", resp.StatusCode)
	}
	bundle, err := readLANBundle(resp.Body)
	if err != nil {
		return nil, err
	}
	if bundle.Manifest.MachineID != machineID || !bundle.Fresh {
		return nil, errors.New("没有收到该设备的实时扫描清单")
	}
	m.pairingMu.Lock()
	revoked := m.lanRemovedAt[machineID] > generation
	m.pairingMu.Unlock()
	if revoked {
		return nil, errors.New("刷新期间撤销了该设备的直连授权")
	}
	return bundle, nil
}
