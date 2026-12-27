package peer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func routeTestDevice(t *testing.T, id string) *Manager {
	t.Helper()
	m := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: id, MachineName: id, Apps: []model.AppEntry{{AppID: id + "-app", Version: "1.0"}}}, nil, nil
	})
	m.SetFreshManifestProvider(m.getManifest)
	t.Cleanup(func() { m.StopLANShare() })
	return m
}

func routeTestStart(t *testing.T, m *Manager) ShareStatus {
	t.Helper()
	status, err := m.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func routeTestConnect(t *testing.T, guest *Manager, status ShareStatus) *PairedPeerInfo {
	t.Helper()
	_, info, err := guest.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, status.Port, status.LANPin)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func routeTestRefresh(t *testing.T, guest *Manager, id string) {
	t.Helper()
	bundle, err := guest.RefreshLANPeer(context.Background(), id)
	if err != nil || bundle == nil || !bundle.Fresh || bundle.Manifest.MachineID != id {
		t.Fatalf("expected a fresh manifest from %s, got %v", id, err)
	}
}

func TestPairCodesFailClosedWhenRandomnessIsUnavailable(t *testing.T) {
	want := errors.New("fixture entropy source unavailable")
	for _, generate := range []func(io.Reader) (string, error){generateSixDigitPIN, generatePublicPairCode} {
		if code, err := generate(iotest.ErrReader(want)); code != "" || !errors.Is(err, want) {
			t.Fatal("pairing accepted a code with an unavailable entropy source")
		}
	}
}

func TestLegacyPeerBundleCompactsPhysicalAliasesBeforeRemovingPaths(t *testing.T) {
	registered := model.AppEntry{
		AppID: "qq-pc-manager", DisplayName: "腾讯电脑管家", PEProductName: "腾讯电脑管家", ExeName: "QQPCTray.exe",
		Publisher: "腾讯科技(深圳)有限公司", SignerSubject: "Tencent Technology (Shenzhen) Company Limited",
		Version: "18.3.31385.210", InstallKind: model.InstallKindInstaller,
		DiscoverySource: "registry", InstallPath: `D:\Software\QQPCMgr\18.3.31385.210`,
	}
	launcher := registered
	launcher.AppID, launcher.DisplayName, launcher.PEProductName, launcher.ExeName = "qq-software-market", "软件市场", "软件市场-启动器", "QQPCSoftMgr.exe"
	launcher.DiscoverySource, launcher.Publisher = "shortcut", "Tencent"
	incoming := PeerBundle{
		Manifest: model.MachineManifest{MachineID: "older-windows", OS: "windows", Apps: []model.AppEntry{launcher, registered}},
		Icons:    map[string]string{launcher.AppID: "launcher-icon", registered.AppID: "registered-icon"},
	}
	raw, err := json.Marshal(incoming)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := UnmarshalPeerBundle(raw)
	if err != nil || len(bundle.Manifest.Apps) != 1 || bundle.Manifest.Apps[0].AppID != registered.AppID ||
		bundle.Manifest.Apps[0].InstallPath != "" || len(bundle.Icons) != 1 || bundle.Icons[registered.AppID] != "registered-icon" {
		t.Fatalf("legacy paired snapshot did not retain only the primary registration: %+v / %v", bundle, err)
	}
}

func TestLANShareCodeChecksDeviceBeforeSendingInventory(t *testing.T) {
	wrong := routeTestDevice(t, "old-address-owner")
	status := routeTestStart(t, wrong)
	guest := routeTestDevice(t, "guest")
	raw, err := json.Marshal(DirectSharePayload{
		MachineID: "selected-device", IPs: []string{"127.0.0.1"}, Port: status.Port, Pin: status.LANPin,
	})
	if err != nil {
		t.Fatal(err)
	}
	code := "APPSYNC-LAN:" + base64.RawURLEncoding.EncodeToString(raw)
	if _, _, err := guest.ConnectByAnyCode(context.Background(), code, ""); err == nil {
		t.Fatal("pairing accepted a device other than the selected device")
	}
	if _, ok := wrong.GetPairedPeer("guest"); ok || wrong.GetStatus().LastIncomingPeer != nil {
		t.Fatal("the device at the old address received the guest's inventory")
	}
}

func TestLANConcurrentPairingKeepsBothRefreshRoutes(t *testing.T) {
	a, b := routeTestDevice(t, "a"), routeTestDevice(t, "b")
	sa, sb := routeTestStart(t, a), routeTestStart(t, b)
	arrived := make(chan struct{}, 2)
	stored := make(chan struct{}, 2)
	accept, respond := make(chan struct{}), make(chan struct{})
	var acceptOnce, respondOnce sync.Once
	allowAccept := func() { acceptOnce.Do(func() { close(accept) }) }
	allowRespond := func() { respondOnce.Do(func() { close(respond) }) }
	defer allowAccept()
	defer allowRespond()
	for _, m := range []*Manager{a, b} {
		onExchange := m.lanHost.onExchange
		m.lanHost.SetOnExchange(func(ctx context.Context, bundle PeerBundle, address string) (string, error) {
			arrived <- struct{}{}
			<-accept
			token, err := onExchange(ctx, bundle, address)
			stored <- struct{}{}
			<-respond
			return token, err
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 2)
	for _, job := range []struct {
		device *Manager
		target ShareStatus
	}{{a, sb}, {b, sa}} {
		go func() {
			_, _, err := job.device.ConnectByLANTarget(ctx, []string{"127.0.0.1"}, job.target.Port, job.target.LANPin)
			result <- err
		}()
	}
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal("both devices did not receive the concurrent exchange")
		}
	}
	allowAccept()
	for range 2 {
		select {
		case <-stored:
		case <-ctx.Done():
			t.Fatal("both devices did not save the concurrent exchange")
		}
	}
	allowRespond()
	for range 2 {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	routeTestRefresh(t, a, "b")
	routeTestRefresh(t, b, "a")
}

func TestLANReturnRouteRequiresExplicitShare(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	persisted := make(chan map[string]PairedPeerInfo, 2)
	host.SetOnLANRouteChanged(func() error {
		persisted <- host.AllPairedPeers()
		return nil
	})
	status := routeTestStart(t, host)
	routeTestConnect(t, guest, status)
	if share := guest.GetStatus(); share.Hosting || share.Port != 0 {
		t.Fatal("joining another device started local sharing")
	}
	routeTestRefresh(t, guest, "host")
	if _, err := host.RefreshLANPeer(context.Background(), "guest"); err == nil {
		t.Fatal("the host could refresh a guest with its sharing disabled")
	}
	select {
	case <-persisted:
		t.Fatal("a receive-only guest advertised a return route")
	default:
	}
	initial := host.GetStatus().LastIncomingPeer
	if initial == nil {
		t.Fatal("the host did not record the original exchange")
	}
	routeTestStart(t, guest)
	routeTestRefresh(t, guest, "host")
	latest := host.GetStatus().LastIncomingPeer
	if guest.GetStatus().LastIncomingPeer != nil || latest == nil || latest.Seq != initial.Seq {
		t.Fatal("refresh created an incoming pairing event")
	}
	var records map[string]PairedPeerInfo
	select {
	case records = <-persisted:
	default:
	}
	if !records["guest"].Durable {
		t.Fatal("the advertised route was not persisted")
	}
	newHost := routeTestDevice(t, "host")
	newHost.LoadPairedPeers(records)
	routeTestRefresh(t, newHost, "guest")
	guest.StopLANShare()
	if _, err := newHost.RefreshLANPeer(context.Background(), "guest"); err == nil {
		t.Fatal("the host could still refresh after the guest stopped sharing")
	}
}

func TestLANRefreshCancelsRemoteWorkAndCanBeRetried(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	routeTestConnect(t, guest, routeTestStart(t, host))
	started, canceled := make(chan struct{}), make(chan struct{})
	host.SetFreshManifestProviderWithContext(func(ctx context.Context) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return model.MachineManifest{}, nil, ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := guest.RefreshLANPeer(ctx, "host")
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the refresh never reached the paired host")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the host did not observe the refresh cancellation")
	}
	if err := <-result; err == nil || guest.LANRouteUnavailable("host") {
		t.Fatal("canceling an explicit refresh incorrectly classified the route")
	}
	host.SetFreshManifestProvider(host.getManifest)
	routeTestRefresh(t, guest, "host")
}

func TestLANPairAgainAfterTheHostPortChanges(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	initial := routeTestStart(t, host)
	before := routeTestConnect(t, guest, initial)
	host.StopLANShare()
	occupied, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(initial.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	next := routeTestStart(t, host)
	if next.Port == initial.Port {
		t.Fatal("host did not obtain a fallback listener while its old port was occupied")
	}
	if err := occupied.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := guest.RefreshLANPeer(context.Background(), "host"); err == nil || !guest.LANRouteUnavailable("host") {
		t.Fatal("the stale route still appeared available")
	}
	after := routeTestConnect(t, guest, next)
	if before.AuthToken != after.AuthToken || before.InboundToken != after.InboundToken || before.BaseURL == after.BaseURL {
		t.Fatal("explicit re-pairing did not renew the address with the existing peer relationship")
	}
	routeTestRefresh(t, guest, "host")
	if guest.LANRouteUnavailable("host") {
		t.Fatal("a successful refresh did not clear the stale route")
	}
}

func TestLANConnectReadsLegacyManifestWithoutAdvertisingDirectTransfer(t *testing.T) {
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/manifest" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(model.MachineManifest{MachineID: "legacy", Apps: []model.AppEntry{{AppID: "old-app"}}})
	}))
	defer legacy.Close()
	endpoint, err := url.Parse(legacy.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(endpoint.Port())
	if err != nil {
		t.Fatal(err)
	}
	guest := routeTestDevice(t, "guest")
	bundle, info, err := guest.ConnectByLANDevice(context.Background(), []string{endpoint.Hostname()}, port, "123456", "legacy")
	if err != nil || info.Durable || bundle.Fresh || len(bundle.Manifest.Apps) != 1 {
		t.Fatalf("legacy reader did not produce a snapshot-only result: %v", err)
	}
}
