package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
	"github.com/appsync-project/appsync/internal/vault"
)

const (
	discoveryUDPPort     = 18766
	lanBeaconInterval    = 3 * time.Second
	lanDiscoveryDuration = lanBeaconInterval + 300*time.Millisecond
)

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
	PublicState      string             `json:"publicState"`
	PublicExpiresAt  string             `json:"publicExpiresAt,omitempty"`
	WaitingForPeer   bool               `json:"waitingForPeer"`             // 是否正在后台等待对方输入配对码并自动完成双向连接
	LastIncomingPeer *IncomingPeerEvent `json:"lastIncomingPeer,omitempty"` // 最近一次对方主动连入完成双向握手的记录
}

// PairedPeerInfo 已成功配对的对方电脑连接信息（用于后续直接流式拉取绿色软件 ZIP）
type PairedPeerInfo struct {
	MachineID    string `json:"machineId"`
	MachineName  string `json:"machineName"`
	BaseURL      string `json:"baseUrl,omitempty"` // 局域网/Tailscale 可直连时有值
	AuthToken    string `json:"authToken,omitempty"`
	InboundToken string `json:"inboundToken,omitempty"`
	Durable      bool   `json:"durable,omitempty"`
	Mode         string `json:"mode"` // lan_direct | public_relay
	PairedAt     string `json:"pairedAt"`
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
			if v4 == nil || !validLANIP(v4) {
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

func validLANIP(ip net.IP) bool {
	v4 := ip.To4()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
}

// LANHost 负责本机局域网/Tailscale HTTP 对等服务与 UDP 广播发现
type LANHost struct {
	mu          sync.RWMutex
	server      *http.Server
	listener    net.Listener
	cancel      context.CancelFunc
	pin         string
	authToken   string
	issuedPINs  map[string]bool
	port        int
	getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)
	getSummary  func() (machineID, machineName string, appCount int)
	getIcons    func() map[string]string
	onExchange  func(ctx context.Context, bundle PeerBundle, remoteAddr string) (string, error)
	getFresh    func(context.Context) (model.MachineManifest, map[string]scanner.LocalAppMeta, error)
	authorize   func(token string) string
	onRoute     func(ctx context.Context, machineID, inboundToken, baseURL, remoteToken string) error
	getRoots    func() []string
	listenAddr  string
	discovery   bool
}

func NewLANHost(getManifest func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) *LANHost {
	return &LANHost{getManifest: getManifest, listenAddr: "0.0.0.0:18765", discovery: true, issuedPINs: make(map[string]bool)}
}

func (h *LANHost) SetIconProvider(fn func() map[string]string) {
	h.mu.Lock()
	h.getIcons = fn
	h.mu.Unlock()
}

func (h *LANHost) SetOnExchange(fn func(ctx context.Context, bundle PeerBundle, remoteAddr string) (string, error)) {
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

	var pin string
	for range 8 {
		candidate, err := GenerateSixDigitPIN()
		if err != nil {
			return 0, "", fmt.Errorf("无法生成局域网配对 PIN: %w", err)
		}
		if !h.issuedPINs[candidate] {
			pin = candidate
			break
		}
	}
	if pin == "" {
		return 0, "", fmt.Errorf("无法生成新的局域网配对 PIN，请重试")
	}
	ln, err := h.listen()
	if err != nil {
		return 0, "", fmt.Errorf("启动局域网配对服务失败: %w", err)
	}

	h.pin = pin
	h.issuedPINs[pin] = true
	h.authToken = DeriveAuthToken(pin)
	h.listener = ln
	h.port = ln.Addr().(*net.TCPAddr).Port

	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", h.handlePing)
	mux.HandleFunc("/api/manifest", h.handleManifest)
	mux.HandleFunc("/api/exchange", h.handleExchange)
	mux.HandleFunc("/api/refresh", h.handleRefresh)
	mux.HandleFunc("/api/portable-zip", h.handlePortableZip)

	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	server := h.server
	go func() { _ = server.Serve(ln) }()
	if h.discovery {
		go h.broadcastLoop(ctx, h.port)
	}

	return h.port, h.pin, nil
}

func (h *LANHost) listen() (net.Listener, error) {
	// Paired devices remember the port. Reuse the last one even if the
	// default port was occupied and the OS assigned a dynamic port.
	if h.port != 0 {
		host, _, err := net.SplitHostPort(h.listenAddr)
		if err == nil {
			lastAddr := net.JoinHostPort(host, strconv.Itoa(h.port))
			if lastAddr != h.listenAddr {
				if ln, err := net.Listen("tcp", lastAddr); err == nil {
					return ln, nil
				}
			}
		}
	}
	ln, err := net.Listen("tcp", h.listenAddr)
	if err != nil && h.listenAddr == "0.0.0.0:18765" {
		return net.Listen("tcp", "0.0.0.0:0")
	}
	return ln, err
}

func (h *LANHost) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	if h.server != nil {
		_ = h.server.Close()
		// Serve may not yet have registered the listener with the server.
		_ = h.listener.Close()
	}
	h.server = nil
	h.listener = nil
	h.pin = ""
	h.authToken = ""
}

func (h *LANHost) Info() (bool, int, string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.server == nil {
		return false, 0, ""
	}
	return true, h.port, h.pin
}

func (h *LANHost) summary() (machineID, machineName string, appCount int) {
	h.mu.RLock()
	getSummary := h.getSummary
	h.mu.RUnlock()
	if getSummary != nil {
		return getSummary()
	}
	manifest, _, err := h.getManifest()
	if err != nil {
		return "", "", 0
	}
	return manifest.MachineID, manifest.MachineName, len(manifest.Apps)
}

func (h *LANHost) checkAuth(r *http.Request) bool {
	if !localRequest(r) {
		return false
	}
	h.mu.RLock()
	expected := h.authToken
	h.mu.RUnlock()
	got := strings.TrimSpace(r.Header.Get("X-AppSync-Token"))
	return expected != "" && got == expected
}

func (h *LANHost) handlePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	machineID, machineName, appCount := h.summary()
	if machineID == "" {
		http.Error(w, "local manifest unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"machineId":   machineID,
		"machineName": machineName,
		"appCount":    appCount,
	})
}

func (h *LANHost) handleManifest(w http.ResponseWriter, r *http.Request) {
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	manifest, _, err := h.getManifest()
	if err != nil {
		http.Error(w, "local manifest unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(syncer.ShareableManifest(manifest))
}

// handleExchange exchanges snapshots and remembers the explicitly paired devices.
func (h *LANHost) handleExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !h.checkAuth(r) {
		http.Error(w, "invalid pairing PIN", http.StatusUnauthorized)
		return
	}
	if expected := r.Header.Get(machineIDHeader); expected != "" {
		localID, _, _ := h.summary()
		if !matchesRequestTarget(w, expected, localID) {
			return
		}
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPeerBundleBytes))
	if err != nil {
		http.Error(w, "invalid pairing bundle", http.StatusBadRequest)
		return
	}
	incoming, err := UnmarshalPeerBundle(raw)
	if err != nil || incoming.Manifest.MachineID == "" {
		http.Error(w, "invalid pairing bundle", http.StatusBadRequest)
		return
	}
	manifest, _, err := h.getManifest()
	if err != nil {
		http.Error(w, "local manifest unavailable", http.StatusInternalServerError)
		return
	}
	if !matchesRequestTarget(w, r.Header.Get(machineIDHeader), manifest.MachineID) || r.Context().Err() != nil {
		return
	}
	if incoming.Manifest.MachineID == manifest.MachineID {
		http.Error(w, "cannot pair this device with itself", http.StatusBadRequest)
		return
	}
	h.mu.RLock()
	cb := h.onExchange
	h.mu.RUnlock()
	out := h.withIcons(manifest)
	if r.Context().Err() != nil {
		return
	}
	if cb != nil {
		token, err := cb(r.Context(), *incoming, r.RemoteAddr)
		if err != nil {
			http.Error(w, "failed to save paired device", http.StatusInternalServerError)
			return
		}
		out.LAN = &LANPairing{Token: token}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (h *LANHost) withIcons(manifest model.MachineManifest) PeerBundle {
	manifest = syncer.ShareableManifest(manifest)
	h.mu.RLock()
	iconFn := h.getIcons
	h.mu.RUnlock()
	var icons map[string]string
	if iconFn != nil {
		icons = ManifestIcons(manifest, iconFn())
	}
	return PeerBundle{Manifest: manifest, Icons: icons}
}

func (h *LANHost) pairedRequest(r *http.Request) string {
	h.mu.RLock()
	authorize := h.authorize
	active := h.server != nil
	h.mu.RUnlock()
	if active && localRequest(r) && authorize != nil {
		return authorize(r.Header.Get("X-AppSync-Token"))
	}
	return ""
}

func matchesRequestTarget(w http.ResponseWriter, expected, actual string) bool {
	if expected != "" && expected != actual {
		http.Error(w, "pairing device changed", http.StatusConflict)
		return false
	}
	return true
}

func localRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && validLANIP(net.ParseIP(host))
}

func (h *LANHost) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	requester := h.pairedRequest(r)
	if requester == "" {
		http.Error(w, "paired device required", http.StatusUnauthorized)
		return
	}
	h.mu.RLock()
	freshFn := h.getFresh
	h.mu.RUnlock()
	if freshFn == nil {
		http.Error(w, "fresh scan unavailable", http.StatusServiceUnavailable)
		return
	}
	manifest, _, err := freshFn(r.Context())
	if err != nil {
		http.Error(w, "fresh scan failed", http.StatusServiceUnavailable)
		return
	}
	if !matchesRequestTarget(w, r.Header.Get(machineIDHeader), manifest.MachineID) || r.Context().Err() != nil {
		return
	}
	h.rememberReturnRoute(r, requester)
	out := h.withIcons(manifest)
	out.Fresh = true
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(machineIDHeader, manifest.MachineID)
	_ = json.NewEncoder(w).Encode(out)
}

func (h *LANHost) rememberReturnRoute(r *http.Request, requester string) {
	port, err := strconv.Atoi(r.Header.Get(callbackPortHeader))
	if err != nil {
		return
	}
	remoteToken := r.Header.Get(callbackTokenHeader)
	if remoteToken == "" || len(remoteToken) > 128 {
		return
	}
	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return
	}
	baseURL, ok := peerBaseURL(address, port)
	if ok && h.onRoute != nil {
		_ = h.onRoute(r.Context(), requester, r.Header.Get("X-AppSync-Token"), baseURL, remoteToken)
	}
}

func (h *LANHost) handlePortableZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if h.pairedRequest(r) == "" {
		http.Error(w, "paired device required", http.StatusUnauthorized)
		return
	}
	appID := strings.TrimSpace(r.URL.Query().Get("appId"))
	version := strings.TrimSpace(r.URL.Query().Get("version"))
	if appID == "" || version == "" {
		http.Error(w, "appId and expected version are required", http.StatusBadRequest)
		return
	}
	h.mu.RLock()
	getRoots := h.getRoots
	freshFn := h.getFresh
	cachedFn := h.getManifest
	h.mu.RUnlock()
	if getRoots == nil || (r.Method == http.MethodGet && freshFn == nil) || (r.Method == http.MethodHead && cachedFn == nil) {
		http.Error(w, "portable app sharing unavailable", http.StatusServiceUnavailable)
		return
	}
	var manifest model.MachineManifest
	var metaMap map[string]scanner.LocalAppMeta
	var err error
	if r.Method == http.MethodHead {
		// Review reads only the primary file from the current published inventory.
		manifest, metaMap, err = cachedFn()
	} else {
		manifest, metaMap, err = freshFn(r.Context())
	}
	if err != nil {
		http.Error(w, "local manifest unavailable", http.StatusInternalServerError)
		return
	}
	if !matchesRequestTarget(w, r.Header.Get(machineIDHeader), manifest.MachineID) || r.Context().Err() != nil {
		return
	}
	if !SupportsPortableArchive(manifest.OS) {
		http.Error(w, "portable archive does not preserve signed app bundles", http.StatusUnprocessableEntity)
		return
	}
	var appVersion string
	for _, app := range manifest.Apps {
		if app.AppID == appID && app.InstallKind == model.InstallKindPortable && app.PortableShareAvailable && !app.CustomLocked &&
			!app.LocationUnavailable && app.UserState != model.StateIgnored {
			appVersion = strings.TrimSpace(app.Version)
			break
		}
	}
	if appVersion != version {
		http.Error(w, "the requested app version is unavailable", http.StatusConflict)
		return
	}
	meta := metaMap[appID]
	dir, err := PortableTransferDir(meta, getRoots())
	if err != nil {
		http.Error(w, "portable app is outside the sharing scope", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodHead {
		digest, err := vault.PortableArchiveEntrySHA256(r.Context(), dir, meta.RawExePath)
		if err != nil {
			http.Error(w, "portable entry is unavailable", http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set(machineIDHeader, manifest.MachineID)
		w.Header().Set("X-AppSync-App-Version", appVersion)
		w.Header().Set("X-AppSync-Entry-SHA256", digest)
		w.WriteHeader(http.StatusOK)
		return
	}
	archive, err := vault.PlanPortableAppArchive(dir, meta.RawExePath)
	if err != nil {
		http.Error(w, "portable archive unavailable", http.StatusUnprocessableEntity)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set(machineIDHeader, manifest.MachineID)
	w.Header().Set("X-AppSync-App-Version", appVersion)
	w.Header().Set("Content-Disposition", `attachment; filename="portable.zip"`)
	if err := archive.WriteZIP(w); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func (h *LANHost) broadcastLoop(ctx context.Context, port int) {
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{
		IP:   net.IPv4bcast,
		Port: discoveryUDPPort,
	})
	if err != nil {
		return
	}
	defer conn.Close()

	sendOnce := func() {
		machineID, machineName, appCount := h.summary()
		if machineID == "" || ctx.Err() != nil {
			return
		}
		pkt := beaconPacket{
			Magic:       "APPSYNC_LAN_V1",
			MachineID:   machineID,
			MachineName: machineName,
			IPs:         GetLocalIPs(),
			Port:        port,
			AppCount:    appCount,
		}
		if raw, err := json.Marshal(pkt); err == nil && ctx.Err() == nil {
			_, _ = conn.Write(raw)
		}
	}

	sendOnce()
	ticker := time.NewTicker(lanBeaconInterval)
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

// DiscoverLANPeers 监听至少一个广播周期，发现同一 Wi-Fi 下开启共享的其他 AppSync 电脑
func DiscoverLANPeers(ctx context.Context, selfMachineID string) []DiscoveredPeer {
	pc, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", discoveryUDPPort))
	if err != nil {
		return []DiscoveredPeer{}
	}
	defer pc.Close()
	return readLANPeers(ctx, pc, selfMachineID)
}

func readLANPeers(ctx context.Context, pc net.PacketConn, selfMachineID string) []DiscoveredPeer {
	_ = pc.SetReadDeadline(time.Now().Add(lanDiscoveryDuration))
	stop := context.AfterFunc(ctx, func() { _ = pc.SetReadDeadline(time.Now()) })
	defer stop()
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
			otherIPs := slices.DeleteFunc(ips, func(ip string) bool { return ip == srcIP })
			ips = append([]string{srcIP}, otherIPs...)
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
