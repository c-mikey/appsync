package peer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// Manager 统一管理「局域网/Tailscale 直连双向配对」与「公网零服务器加密双向配对码」
type Manager struct {
	mu               sync.RWMutex
	lanHost          *LANHost
	publicPairCode   string
	publicRelayURL   string
	publicReadyAt    string
	waitingForPeer   bool
	relayWatchCancel context.CancelFunc
	incomingSeq      int64
	lastIncoming     *IncomingPeerEvent
	pairedPeers      map[string]PairedPeerInfo // machineId -> 已配对直连信息
	getManifest      func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)
	getIcons         func() map[string]string
	onIncomingPeer   func(bundle PeerBundle, info PairedPeerInfo)
}

func NewManager(getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) *Manager {
	mgr := &Manager{
		lanHost:        NewLANHost(getManifest),
		publicRelayURL: DefaultPublicRelayURL,
		pairedPeers:    make(map[string]PairedPeerInfo),
		getManifest:    getManifest,
	}
	mgr.lanHost.SetOnExchange(func(bundle PeerBundle, remoteAddr string) {
		info := PairedPeerInfo{
			MachineID:   bundle.Manifest.MachineID,
			MachineName: bundle.Manifest.MachineName,
			Mode:        "lan_direct",
			PairedAt:    model.NowRFC3339(),
		}
		mgr.recordIncomingPeer(bundle, info)
	})
	return mgr
}

// SetIconProvider 注入本机紧凑图标提供器，配对时随软件清单一起加密传输给对方电脑
func (m *Manager) SetIconProvider(fn func() map[string]string) {
	m.mu.Lock()
	m.getIcons = fn
	m.mu.Unlock()
	m.lanHost.SetIconProvider(fn)
}

// SetOnIncomingPeer 注册对方连入完成双向握手时的回调（用于持久化对方清单与图标）
func (m *Manager) SetOnIncomingPeer(fn func(bundle PeerBundle, info PairedPeerInfo)) {
	m.mu.Lock()
	m.onIncomingPeer = fn
	m.mu.Unlock()
}

func (m *Manager) buildLocalBundle() (PeerBundle, error) {
	manifest, _, err := m.getManifest()
	if err != nil {
		return PeerBundle{}, err
	}
	m.mu.RLock()
	iconFn := m.getIcons
	m.mu.RUnlock()
	var icons map[string]string
	if iconFn != nil {
		icons = iconFn()
	}
	return PeerBundle{
		Manifest: manifest,
		Icons:    icons,
	}, nil
}

func (m *Manager) recordIncomingPeer(bundle PeerBundle, info PairedPeerInfo) {
	if bundle.Manifest.MachineID == "" {
		return
	}
	m.mu.Lock()
	m.pairedPeers[bundle.Manifest.MachineID] = info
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
	cb := m.onIncomingPeer
	m.mu.Unlock()

	if cb != nil {
		cb(bundle, info)
	}
}

func (m *Manager) GetStatus() ShareStatus {
	hosting, port, pin := m.lanHost.Info()
	ips := GetLocalIPs()

	m.mu.RLock()
	pubCode := m.publicPairCode
	pubRelay := m.publicRelayURL
	pubAt := m.publicReadyAt
	waiting := m.waitingForPeer
	var lastInc *IncomingPeerEvent
	if m.lastIncoming != nil {
		cp := *m.lastIncoming
		lastInc = &cp
	}
	m.mu.RUnlock()

	directKey := ""
	if hosting && port > 0 && pin != "" {
		if manifest, _, err := m.getManifest(); err == nil {
			payload := DirectSharePayload{
				MachineID:   manifest.MachineID,
				MachineName: manifest.MachineName,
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
		WaitingForPeer:   waiting || hosting,
		LastIncomingPeer: lastInc,
	}
}

// StartLANShare 开启本机局域网/Tailscale 直连共享并生成 6 位配对 PIN
func (m *Manager) StartLANShare() (ShareStatus, error) {
	if _, _, err := m.lanHost.Start(); err != nil {
		return m.GetStatus(), err
	}
	return m.GetStatus(), nil
}

// StopLANShare 关闭局域网直连共享
func (m *Manager) StopLANShare() ShareStatus {
	m.lanHost.Stop()
	return m.GetStatus()
}

// CreatePublicPairCode 生成公网端到端加密配对码，发布「本机清单 + 真实图标」，并在后台监听对方反向回传实现双向自动连接
func (m *Manager) CreatePublicPairCode(ctx context.Context, customRelayURL string) (ShareStatus, error) {
	bundle, err := m.buildLocalBundle()
	if err != nil {
		return m.GetStatus(), err
	}
	relayURL := strings.TrimSpace(customRelayURL)
	if relayURL == "" {
		relayURL = DefaultPublicRelayURL
	}
	code := GeneratePublicPairCode()
	if err := PublishBundleToPublicRelay(ctx, relayURL, code, bundle); err != nil {
		return m.GetStatus(), err
	}

	watchCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	m.mu.Lock()
	if m.relayWatchCancel != nil {
		m.relayWatchCancel()
	}
	m.relayWatchCancel = cancel
	m.publicPairCode = code
	m.publicRelayURL = relayURL
	m.publicReadyAt = model.NowRFC3339()
	m.waitingForPeer = true
	m.mu.Unlock()

	go m.watchPublicRelayReply(watchCtx, relayURL, code, bundle.Manifest.MachineID)

	return m.GetStatus(), nil
}

func (m *Manager) watchPublicRelayReply(ctx context.Context, relayURL, pairCode, localMachineID string) {
	defer func() {
		m.mu.Lock()
		if m.publicPairCode == pairCode {
			m.waitingForPeer = false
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
				m.recordIncomingPeer(*replyBundle, info)
				return
			}
			timer.Reset(2500 * time.Millisecond)
		}
	}
}

// ConnectByLANTarget 通过局域网 IP + 端口 + 6位 PIN 与对方一步双向交换「软件清单 + 真实图标」
func (m *Manager) ConnectByLANTarget(ctx context.Context, ips []string, port int, pin string) (*PeerBundle, *PairedPeerInfo, error) {
	if len(ips) == 0 || port <= 0 {
		return nil, nil, errors.New("缺少对方电脑的局域网地址或端口")
	}
	token := DeriveAuthToken(pin)
	client := &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}

	localBundle, _ := m.buildLocalBundle()
	localPayload, _ := MarshalPeerBundle(localBundle.Manifest, localBundle.Icons)

	var lastErr error
	for _, ip := range ips {
		baseURL := fmt.Sprintf("http://%s:%d", strings.TrimSpace(ip), port)

		// 优先调用一步双向交换 /api/exchange（双方立刻互换清单与真实图标）
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/exchange", bytes.NewReader(localPayload))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AppSync-Token", token)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			resp.Body.Close()
			return nil, nil, errors.New("6 位配对 PIN 码不正确，请核对对方屏幕显示的 PIN")
		}

		// 兼容旧版仅支持 GET /api/manifest 的对端
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			getReq, gErr := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/manifest", nil)
			if gErr != nil {
				lastErr = gErr
				continue
			}
			getReq.Header.Set("X-AppSync-Token", token)
			resp, err = client.Do(getReq)
			if err != nil {
				lastErr = err
				continue
			}
		}

		if resp.StatusCode >= 400 {
			resp.Body.Close()
			lastErr = fmt.Errorf("对方返回 HTTP %d", resp.StatusCode)
			continue
		}
		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		peerBundle, err := UnmarshalPeerBundle(bodyBytes)
		if err != nil {
			lastErr = err
			continue
		}

		info := PairedPeerInfo{
			MachineID:   peerBundle.Manifest.MachineID,
			MachineName: peerBundle.Manifest.MachineName,
			BaseURL:     baseURL,
			AuthToken:   token,
			Mode:        "lan_direct",
			PairedAt:    model.NowRFC3339(),
		}
		m.mu.Lock()
		m.pairedPeers[peerBundle.Manifest.MachineID] = info
		m.mu.Unlock()
		return peerBundle, &info, nil
	}
	if lastErr != nil {
		return nil, nil, fmt.Errorf("无法连接到对方电脑（请确认双方在同一 Wi-Fi / Tailscale 网络且对方已开启共享）：%v", lastErr)
	}
	return nil, nil, errors.New("连接失败")
}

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
		return m.ConnectByLANTarget(ctx, payload.IPs, payload.Port, payload.Pin)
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

	// 关键：拉取成功后，立刻用同一配对码端到端加密回传本机清单与真实图标到回传频道，
	// 使生成配对码的另一台电脑在 2 秒内同步显示「已连接」并看到本机所有软件与图标！
	if localBundle, bErr := m.buildLocalBundle(); bErr == nil &&
		localBundle.Manifest.MachineID != "" &&
		localBundle.Manifest.MachineID != peerBundle.Manifest.MachineID {
		if pubErr := PublishReplyBundleToPublicRelay(ctx, relayURL, code, localBundle); pubErr != nil {
			// 瞬时抖动重试一次
			_ = PublishReplyBundleToPublicRelay(ctx, relayURL, code, localBundle)
		}
	}

	info := PairedPeerInfo{
		MachineID:   peerBundle.Manifest.MachineID,
		MachineName: peerBundle.Manifest.MachineName,
		Mode:        "public_relay",
		PairedAt:    model.NowRFC3339(),
	}
	m.mu.Lock()
	m.pairedPeers[peerBundle.Manifest.MachineID] = info
	m.mu.Unlock()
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
	m.mu.Lock()
	for k, v := range peers {
		if k != "" {
			m.pairedPeers[k] = v
		}
	}
	m.mu.Unlock()
}

// RefreshLANPeer 若已配对设备保留了局域网直连地址与凭证，尝试实时双向拉取对方最新软件清单与图标
func (m *Manager) RefreshLANPeer(ctx context.Context, machineID string) (*PeerBundle, error) {
	info, ok := m.GetPairedPeer(machineID)
	if !ok || info.BaseURL == "" || info.AuthToken == "" {
		return nil, errors.New("该设备当前无可用局域网直连通道")
	}
	client := &http.Client{
		Timeout:   4 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	localBundle, _ := m.buildLocalBundle()
	localPayload, _ := MarshalPeerBundle(localBundle.Manifest, localBundle.Icons)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, info.BaseURL+"/api/exchange", bytes.NewReader(localPayload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AppSync-Token", info.AuthToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
	if err != nil {
		return nil, err
	}
	return UnmarshalPeerBundle(bodyBytes)
}
