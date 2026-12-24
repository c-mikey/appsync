package peer

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

const discoveryUDPPort = 18766

// DiscoveredPeer 局域网自动发现的另一台 AppSync 电脑
type DiscoveredPeer struct {
	MachineID   string   `json:"machineId"`
	MachineName string   `json:"machineName"`
	IPs         []string `json:"ips"`
	Port        int      `json:"port"`
	AppCount    int      `json:"appCount"`
	LastSeenAt  string   `json:"lastSeenAt"`
}

type beaconPacket struct {
	Magic       string   `json:"magic"`
	MachineID   string   `json:"machineId"`
	MachineName string   `json:"machineName"`
	IPs         []string `json:"ips"`
	Port        int      `json:"port"`
	AppCount    int      `json:"appCount"`
}

// ShareStatus 本机共享与配对状态
type ShareStatus struct {
	Hosting          bool               `json:"hosting"`
	Port             int                `json:"port"`
	LANIPs           []string           `json:"lanIps"`
	LANPin           string             `json:"lanPin"`
	DirectShareKey   string             `json:"directShareKey"` // 含 IP/端口/PIN 的短分享码，可用于局域网或 Tailscale 直连
	PublicPairCode   string             `json:"publicPairCode"` // 公网零服务器端到端加密配对码
	PublicRelayURL   string             `json:"publicRelayUrl"`
	PublicReadyAt    string             `json:"publicReadyAt,omitempty"`
	WaitingForPeer   bool               `json:"waitingForPeer"`             // 是否正在后台等待对方输入配对码并自动完成双向连接
	LastIncomingPeer *IncomingPeerEvent `json:"lastIncomingPeer,omitempty"` // 最近一次对方主动连入完成双向握手的记录
}

// PairedPeerInfo 已成功配对的对方电脑连接信息（用于后续直接流式拉取绿色软件 ZIP）
type PairedPeerInfo struct {
	MachineID   string   `json:"machineId"`
	MachineName string   `json:"machineName"`
	BaseURL     string   `json:"baseUrl,omitempty"` // 局域网/Tailscale 可直连时有值
	AuthToken   string   `json:"authToken,omitempty"`
	Mode        string   `json:"mode"` // lan_direct | public_relay
	PairedAt    string   `json:"pairedAt"`
}

// DirectSharePayload 编码在直连分享码中的结构
type DirectSharePayload struct {
	MachineID   string   `json:"id"`
	MachineName string   `json:"name"`
	IPs         []string `json:"ips"`
	Port        int      `json:"port"`
	Pin         string   `json:"pin"`
}

// GetLocalIPs 获取本机所有可用局域网及虚拟局域网（如 Tailscale 100.x）IPv4 地址
func GetLocalIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	seen := make(map[string]bool)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLinkLocalUnicast() {
				continue
			}
			s := v4.String()
			if !seen[s] {
				seen[s] = true
				ips = append(ips, s)
			}
		}
	}
	return ips
}

// LANHost 负责本机局域网/Tailscale HTTP 对等服务与 UDP 广播发现
type LANHost struct {
	mu          sync.RWMutex
	server      *http.Server
	listener    net.Listener
	cancel      context.CancelFunc
	pin         string
	authToken   string
	port        int
	getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)
	getIcons    func() map[string]string
	onExchange  func(bundle PeerBundle, remoteAddr string)
}

func NewLANHost(getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) *LANHost {
	return &LANHost{getManifest: getManifest}
}

func (h *LANHost) SetIconProvider(fn func() map[string]string) {
	h.mu.Lock()
	h.getIcons = fn
	h.mu.Unlock()
}

func (h *LANHost) SetOnExchange(fn func(bundle PeerBundle, remoteAddr string)) {
	h.mu.Lock()
	h.onExchange = fn
	h.mu.Unlock()
}

func (h *LANHost) Start() (int, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.server != nil {
		return h.port, h.pin, nil
	}

	ln, err := net.Listen("tcp", "0.0.0.0:18765")
	if err != nil {
		ln, err = net.Listen("tcp", "0.0.0.0:0")
		if err != nil {
			return 0, "", fmt.Errorf("启动局域网配对服务失败: %w", err)
		}
	}

	pin := GenerateSixDigitPIN()
	h.pin = pin
	h.authToken = DeriveAuthToken(pin)
	h.listener = ln
	h.port = ln.Addr().(*net.TCPAddr).Port

	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", h.handlePing)
	mux.HandleFunc("/api/manifest", h.handleManifest)
	mux.HandleFunc("/api/exchange", h.handleExchange)
	mux.HandleFunc("/api/portable-zip", h.handlePortableZip)

	h.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel

	go func() {
		_ = h.server.Serve(ln)
	}()
	go h.broadcastLoop(ctx)

	return h.port, h.pin, nil
}

func (h *LANHost) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	if h.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = h.server.Shutdown(ctx)
		cancel()
		h.server = nil
	}
	h.listener = nil
	h.port = 0
	h.pin = ""
	h.authToken = ""
}

func (h *LANHost) Info() (bool, int, string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.server != nil, h.port, h.pin
}

func (h *LANHost) checkAuth(r *http.Request) bool {
	h.mu.RLock()
	expected := h.authToken
	h.mu.RUnlock()
	got := strings.TrimSpace(r.Header.Get("X-AppSync-Token"))
	return expected != "" && got == expected
}

func (h *LANHost) handlePing(w http.ResponseWriter, r *http.Request) {
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	manifest, _, err := h.getManifest()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"machineId":   manifest.MachineID,
		"machineName": manifest.MachineName,
		"appCount":    len(manifest.Apps),
	})
}

func (h *LANHost) handleManifest(w http.ResponseWriter, r *http.Request) {
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	manifest, _, err := h.getManifest()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(manifest)
}

// handleExchange 局域网/Tailscale 一步双向握手：接收对方清单与图标，同时回传本机清单与图标
func (h *LANHost) handleExchange(w http.ResponseWriter, r *http.Request) {
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodPost {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
		if err == nil && len(raw) > 0 {
			if incoming, err := UnmarshalPeerBundle(raw); err == nil && incoming.Manifest.MachineID != "" {
				h.mu.RLock()
				cb := h.onExchange
				h.mu.RUnlock()
				if cb != nil {
					cb(*incoming, r.RemoteAddr)
				}
			}
		}
	}

	manifest, _, err := h.getManifest()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	h.mu.RLock()
	iconFn := h.getIcons
	h.mu.RUnlock()
	var icons map[string]string
	if iconFn != nil {
		icons = iconFn()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(PeerBundle{
		Manifest: manifest,
		Icons:    icons,
	})
}

// handlePortableZip 将本机绿色免安装软件目录实时打包为 ZIP 流式传给已配对的对方电脑（零中转、局域网满速）
func (h *LANHost) handlePortableZip(w http.ResponseWriter, r *http.Request) {
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	appID := strings.TrimSpace(r.URL.Query().Get("appId"))
	if appID == "" {
		http.Error(w, "missing appId", http.StatusBadRequest)
		return
	}
	_, metaMap, err := h.getManifest()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	meta, ok := metaMap[appID]
	if !ok || meta.RawInstallDir == "" {
		http.Error(w, "app folder not found on peer", http.StatusNotFound)
		return
	}
	if meta.InstallKind != model.InstallKindPortable {
		http.Error(w, "only portable apps can be direct-streamed", http.StatusForbidden)
		return
	}
	st, err := os.Stat(meta.RawInstallDir)
	if err != nil || !st.IsDir() {
		http.Error(w, "portable directory unavailable", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, filepath.Base(meta.RawInstallDir)))

	zw := zip.NewWriter(w)
	defer zw.Close()

	baseDir := filepath.Clean(meta.RawInstallDir)
	_ = filepath.Walk(baseDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info == nil || info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(baseDir, path)
		if err != nil {
			return nil
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		_, _ = io.Copy(fw, f)
		f.Close()
		return nil
	})
}

func (h *LANHost) broadcastLoop(ctx context.Context) {
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{
		IP:   net.IPv4bcast,
		Port: discoveryUDPPort,
	})
	if err != nil {
		return
	}
	defer conn.Close()

	sendOnce := func() {
		manifest, _, err := h.getManifest()
		if err != nil {
			return
		}
		h.mu.RLock()
		port := h.port
		h.mu.RUnlock()
		if port == 0 {
			return
		}
		pkt := beaconPacket{
			Magic:       "APPSYNC_LAN_V1",
			MachineID:   manifest.MachineID,
			MachineName: manifest.MachineName,
			IPs:         GetLocalIPs(),
			Port:        port,
			AppCount:    len(manifest.Apps),
		}
		if raw, err := json.Marshal(pkt); err == nil {
			_, _ = conn.Write(raw)
		}
	}

	sendOnce()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sendOnce()
		}
	}
}

// DiscoverLANPeers 监听局域网广播 2.2 秒，发现同一 Wi-Fi 下开启共享的其他 AppSync 电脑
func DiscoverLANPeers(ctx context.Context, selfMachineID string) []DiscoveredPeer {
	pc, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", discoveryUDPPort))
	if err != nil {
		return []DiscoveredPeer{}
	}
	defer pc.Close()

	_ = pc.SetReadDeadline(time.Now().Add(2200 * time.Millisecond))
	found := make(map[string]DiscoveredPeer)
	buf := make([]byte, 4096)

	for {
		select {
		case <-ctx.Done():
			return mapToPeerSlice(found)
		default:
		}
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			break
		}
		var pkt beaconPacket
		if json.Unmarshal(buf[:n], &pkt) != nil || pkt.Magic != "APPSYNC_LAN_V1" {
			continue
		}
		if pkt.MachineID == "" || pkt.MachineID == selfMachineID {
			continue
		}
		ips := pkt.IPs
		if udpAddr, ok := addr.(*net.UDPAddr); ok && udpAddr.IP != nil {
			srcIP := udpAddr.IP.String()
			has := false
			for _, x := range ips {
				if x == srcIP {
					has = true
					break
				}
			}
			if !has {
				ips = append([]string{srcIP}, ips...)
			}
		}
		found[pkt.MachineID] = DiscoveredPeer{
			MachineID:   pkt.MachineID,
			MachineName: pkt.MachineName,
			IPs:         ips,
			Port:        pkt.Port,
			AppCount:    pkt.AppCount,
			LastSeenAt:  model.NowRFC3339(),
		}
	}
	return mapToPeerSlice(found)
}

func mapToPeerSlice(m map[string]DiscoveredPeer) []DiscoveredPeer {
	out := make([]DiscoveredPeer, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}
