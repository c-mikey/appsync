package peer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// Manager 统一管理「局域网/Tailscale 直连配对」与「公网零服务器加密配对码」
type Manager struct {
	mu             sync.RWMutex
	lanHost        *LANHost
	publicPairCode string
	publicRelayURL string
	publicReadyAt  string
	pairedPeers    map[string]PairedPeerInfo // machineId -> 已配对直连信息
	getManifest    func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)
}

func NewManager(getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) *Manager {
	return &Manager{
		lanHost:        NewLANHost(getManifest),
		publicRelayURL: DefaultPublicRelayURL,
		pairedPeers:    make(map[string]PairedPeerInfo),
		getManifest:    getManifest,
	}
}

func (m *Manager) GetStatus() ShareStatus {
	hosting, port, pin := m.lanHost.Info()
	ips := GetLocalIPs()

	m.mu.RLock()
	pubCode := m.publicPairCode
	pubRelay := m.publicRelayURL
	pubAt := m.publicReadyAt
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
		Hosting:        hosting,
		Port:           port,
		LANIPs:         ips,
		LANPin:         pin,
		DirectShareKey: directKey,
		PublicPairCode: pubCode,
		PublicRelayURL: pubRelay,
		PublicReadyAt:  pubAt,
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

// CreatePublicPairCode 生成公网端到端加密配对码，并将本机清单密文发布到零服务器中继
func (m *Manager) CreatePublicPairCode(ctx context.Context, customRelayURL string) (ShareStatus, error) {
	manifest, _, err := m.getManifest()
	if err != nil {
		return m.GetStatus(), err
	}
	relayURL := strings.TrimSpace(customRelayURL)
	if relayURL == "" {
		relayURL = DefaultPublicRelayURL
	}
	code := GeneratePublicPairCode()
	if err := PublishManifestToPublicRelay(ctx, relayURL, code, manifest); err != nil {
		return m.GetStatus(), err
	}
	m.mu.Lock()
	m.publicPairCode = code
	m.publicRelayURL = relayURL
	m.publicReadyAt = model.NowRFC3339()
	m.mu.Unlock()
	return m.GetStatus(), nil
}

// ConnectByLANTarget 通过局域网 IP + 端口 + 6位 PIN 拉取对方电脑清单并保存直连通道（支持后续直传绿色软件）
func (m *Manager) ConnectByLANTarget(ctx context.Context, ips []string, port int, pin string) (*model.MachineManifest, *PairedPeerInfo, error) {
	if len(ips) == 0 || port <= 0 {
		return nil, nil, errors.New("缺少对方电脑的局域网地址或端口")
	}
	token := DeriveAuthToken(pin)
	client := &http.Client{Timeout: 6 * time.Second}

	var lastErr error
	for _, ip := range ips {
		baseURL := fmt.Sprintf("http://%s:%d", strings.TrimSpace(ip), port)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/manifest", nil)
		if err != nil {
			lastErr = err
			continue
		}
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
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			lastErr = fmt.Errorf("对方返回 HTTP %d", resp.StatusCode)
			continue
		}
		var manifest model.MachineManifest
		err = json.NewDecoder(resp.Body).Decode(&manifest)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}

		info := PairedPeerInfo{
			MachineID:   manifest.MachineID,
			MachineName: manifest.MachineName,
			BaseURL:     baseURL,
			AuthToken:   token,
			Mode:        "lan_direct",
			PairedAt:    model.NowRFC3339(),
		}
		m.mu.Lock()
		m.pairedPeers[manifest.MachineID] = info
		m.mu.Unlock()
		return &manifest, &info, nil
	}
	if lastErr != nil {
		return nil, nil, fmt.Errorf("无法连接到对方电脑（请确认双方在同一 Wi-Fi / Tailscale 网络且对方已开启共享）：%v", lastErr)
	}
	return nil, nil, errors.New("连接失败")
}

// ConnectByAnyCode 智能识别用户输入的配对码：
// 1) APPSYNC-LAN:... -> 局域网/Tailscale 一步直连码
// 2) 8492-jade-fox   -> 公网零服务器端到端加密配对码
func (m *Manager) ConnectByAnyCode(ctx context.Context, code string, customRelayURL string) (*model.MachineManifest, *PairedPeerInfo, error) {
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
	manifest, err := FetchManifestFromPublicRelay(ctx, relayURL, code)
	if err != nil {
		return nil, nil, err
	}
	info := PairedPeerInfo{
		MachineID:   manifest.MachineID,
		MachineName: manifest.MachineName,
		Mode:        "public_relay",
		PairedAt:    model.NowRFC3339(),
	}
	m.mu.Lock()
	m.pairedPeers[manifest.MachineID] = info
	m.mu.Unlock()
	return manifest, &info, nil
}

// GetPairedPeer 查询指定远端电脑是否具备局域网/Tailscale 直连信息（用于直传绿色软件 ZIP）
func (m *Manager) GetPairedPeer(machineID string) (PairedPeerInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	info, ok := m.pairedPeers[machineID]
	return info, ok
}
