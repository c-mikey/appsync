package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/syncer"
)

const (
	machineIDHeader     = "X-AppSync-Machine-ID"
	callbackPortHeader  = "X-AppSync-Callback-Port"
	callbackTokenHeader = "X-AppSync-Callback-Token"
	maxPeerBundleBytes  = 25 << 20
	lanPairTimeout      = 20 * time.Second
	lanProbeTimeout     = 2 * time.Second
)

var (
	errInvalidLANPIN = errors.New("6 位配对 PIN 码不正确，请核对对方屏幕显示的 PIN")
	errWrongLANPeer  = errors.New("当前地址上的设备与选择的电脑不符，请重新发现或获取配对码")
)

// ConnectByLANTarget pairs with an address entered directly by the user.
func (m *Manager) ConnectByLANTarget(ctx context.Context, ips []string, port int, pin string) (*PeerBundle, *PairedPeerInfo, error) {
	return m.connectByLANTarget(ctx, ips, port, pin, "")
}

// ConnectByLANDevice pairs only with the selected discovery or share-code device.
func (m *Manager) ConnectByLANDevice(ctx context.Context, ips []string, port int, pin, expectedMachineID string) (*PeerBundle, *PairedPeerInfo, error) {
	if !syncer.ValidMachineID(expectedMachineID) {
		return nil, nil, errors.New("目标设备标识无效，请重新发现或获取配对码")
	}
	return m.connectByLANTarget(ctx, ips, port, pin, expectedMachineID)
}

func (m *Manager) connectByLANTarget(ctx context.Context, ips []string, port int, pin, expectedID string) (*PeerBundle, *PairedPeerInfo, error) {
	if len(ips) == 0 || port < 1 || port > 65535 {
		return nil, nil, errors.New("缺少有效的局域网地址或端口")
	}
	m.pairingMu.Lock()
	generation := m.lanGeneration
	m.pairingMu.Unlock()
	localBundle, err := m.buildLocalBundle()
	if err != nil {
		return nil, nil, err
	}
	if expectedID != "" && expectedID == localBundle.Manifest.MachineID {
		return nil, nil, errors.New("不能使用本机的配对码连接自己")
	}
	ctx, cancel := context.WithTimeout(ctx, lanPairTimeout)
	defer cancel()
	token := DeriveAuthToken(pin)
	client := directPeerClient()
	seen := make(map[string]bool, len(ips))
	var lastErr error
	var wrongPeer, wrongPIN bool
	for _, ip := range ips {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("配对超时或已取消，请检查对方是否开启共享：%w", ctx.Err())
		}
		baseURL, ok := peerBaseURL(ip, port)
		if !ok || seen[baseURL] {
			continue
		}
		seen[baseURL] = true
		probe, cancelProbe := context.WithTimeout(ctx, lanProbeTimeout)
		targetID, legacy, err := identifyLANTarget(probe, client, baseURL, token)
		cancelProbe()
		switch {
		case errors.Is(err, errInvalidLANPIN):
			wrongPIN = true
			continue
		case err != nil:
			lastErr = err
			continue
		case expectedID != "" && targetID != expectedID:
			wrongPeer = true
			continue
		case targetID == localBundle.Manifest.MachineID:
			return nil, nil, errors.New("不能使用本机的配对码连接自己")
		}
		if legacy != nil {
			legacy.LAN = nil
			return m.finishLANPairing(legacy, baseURL, token, "", generation)
		}
		return m.exchangeLANBundle(ctx, client, localBundle, baseURL, token, targetID, generation)
	}
	switch {
	case wrongPeer:
		return nil, nil, errWrongLANPeer
	case wrongPIN:
		return nil, nil, errInvalidLANPIN
	case lastErr != nil:
		return nil, nil, fmt.Errorf("无法连接到对方电脑，请确认双方在同一 Wi-Fi / Tailscale 网络且对方已开启共享：%w", lastErr)
	default:
		return nil, nil, errors.New("没有可连接的局域网或 Tailscale 地址")
	}
}

func identifyLANTarget(ctx context.Context, client *http.Client, baseURL, token string) (string, *PeerBundle, error) {
	resp, err := getLANPairingResponse(ctx, client, baseURL+"/api/ping", token)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		bundle, err := getLegacyLANBundle(ctx, client, baseURL, token)
		if err != nil {
			return "", nil, err
		}
		return bundle.Manifest.MachineID, bundle, nil
	}
	if err := checkLANPairingStatus(resp.StatusCode); err != nil {
		return "", nil, err
	}
	var identity struct {
		MachineID string `json:"machineId"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&identity); err != nil || !syncer.ValidMachineID(identity.MachineID) {
		return "", nil, errors.New("无法核对当前地址上的设备，请重新发现或获取配对码")
	}
	return identity.MachineID, nil, nil
}

func (m *Manager) exchangeLANBundle(ctx context.Context, client *http.Client, localBundle PeerBundle, baseURL, token, targetID string, generation uint64) (*PeerBundle, *PairedPeerInfo, error) {
	inboundToken, release, err := m.reserveLANToken(targetID, generation)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	if hosting, port, _ := m.lanHost.Info(); hosting {
		localBundle.LAN = &LANPairing{Port: port, Token: inboundToken}
	}
	payload, err := json.Marshal(localBundle)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/exchange", bytes.NewReader(payload))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Expect", "100-continue")
	req.Header.Set(machineIDHeader, targetID)
	req.Header.Set("X-AppSync-Token", token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("连接目标电脑时配对中断，请重试：%w", err)
	}
	defer resp.Body.Close()
	var bundle *PeerBundle
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		bundle, err = getLegacyLANBundle(ctx, client, baseURL, token)
	} else if err = checkLANPairingStatus(resp.StatusCode); err == nil {
		bundle, err = readLANBundle(resp.Body)
	}
	if err != nil {
		return nil, nil, err
	}
	if bundle.Manifest.MachineID != targetID {
		return nil, nil, errWrongLANPeer
	}
	return m.finishLANPairing(bundle, baseURL, token, inboundToken, generation)
}

func (m *Manager) finishLANPairing(bundle *PeerBundle, baseURL, token, inboundToken string, generation uint64) (*PeerBundle, *PairedPeerInfo, error) {
	info := PairedPeerInfo{
		MachineID: bundle.Manifest.MachineID, MachineName: bundle.Manifest.MachineName,
		BaseURL: baseURL, AuthToken: token, Mode: "lan_direct", PairedAt: model.NowRFC3339(),
	}
	if bundle.LAN != nil && bundle.LAN.Token != "" {
		info.AuthToken, info.InboundToken, info.Durable = bundle.LAN.Token, inboundToken, true
	}
	bundle.LAN = nil
	info, err := m.recordOutgoingLANPeer(info, generation)
	if err != nil {
		return nil, nil, err
	}
	return bundle, &info, nil
}

func getLANPairingResponse(ctx context.Context, client *http.Client, endpoint, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-AppSync-Token", token)
	return client.Do(req)
}

func getLegacyLANBundle(ctx context.Context, client *http.Client, baseURL, token string) (*PeerBundle, error) {
	resp, err := getLANPairingResponse(ctx, client, baseURL+"/api/manifest", token)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := checkLANPairingStatus(resp.StatusCode); err != nil {
		return nil, err
	}
	return readLANBundle(resp.Body)
}

func checkLANPairingStatus(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return errInvalidLANPIN
	case http.StatusConflict:
		return errWrongLANPeer
	default:
		return fmt.Errorf("对方返回 HTTP %d", status)
	}
}

func readLANBundle(body io.Reader) (*PeerBundle, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxPeerBundleBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxPeerBundleBytes {
		return nil, errors.New("对方清单超过可接收大小")
	}
	return UnmarshalPeerBundle(raw)
}
