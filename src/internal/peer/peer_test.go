package peer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func loopbackManager(get func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error)) *Manager {
	m := NewManager(get)
	m.lanHost.listenAddr = "127.0.0.1:0"
	m.lanHost.discovery = false
	return m
}

func TestUnmarshalLegacyPeerBundleFiltersWindowsInboxAppsAndIcons(t *testing.T) {
	const inboxID = "msix.microsoft.windows.photos_8wekyb3d8bbwe"
	const regularID = "vendor.photos"
	manifest := model.MachineManifest{MachineID: "legacy-pc", Apps: []model.AppEntry{
		{AppID: inboxID, DisplayName: "Photos", InstallKind: model.InstallKindMSIX, Source: model.SourceInfo{MSIXFamily: "Microsoft.Windows.Photos_8wekyb3d8bbwe"}},
		{AppID: regularID, DisplayName: "Photos", InstallKind: model.InstallKindInstaller},
	}}
	for _, payload := range []any{manifest, PeerBundle{
		Manifest: manifest, Icons: map[string]string{inboxID: "inbox-icon", regularID: "regular-icon"},
	}} {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		bundle, err := UnmarshalPeerBundle(raw)
		if err != nil || len(bundle.Manifest.Apps) != 1 || bundle.Manifest.Apps[0].AppID != regularID {
			t.Fatalf("unexpected decoded manifest: %+v, %v", bundle, err)
		}
		if _, wrapped := payload.(PeerBundle); wrapped && (len(bundle.Icons) != 1 || bundle.Icons[regularID] != "regular-icon") {
			t.Fatalf("unexpected decoded icons: %+v", bundle.Icons)
		}
	}
}

func TestFetchManifestFromPublicRelayAttachment(t *testing.T) {
	code := "3513-lunar-ivory"
	want := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "office-pc-01",
		MachineName:   "公司电脑",
		Apps: []model.AppEntry{
			{AppID: "obsidian", DisplayName: "Obsidian", Version: "1.8.4"},
			{AppID: "t3code", DisplayName: "T3 Code", Version: "0.1.17"},
		},
	}
	rawJSON, _ := json.Marshal(want)
	cipherText, err := EncryptPayload(code, rawJSON)
	if err != nil {
		t.Fatal(err)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/json") {
			// 模拟 ntfy.sh 对 >4KB 清单自动转为 attachment 附件的响应格式
			fmt.Fprintf(w, `{"id":"abc","event":"message","title":"appsync-e2ee","message":"You received a file: attachment.txt","attachment":{"name":"attachment.txt","size":%d,"url":"%s/file/abc.txt"}}`+"\n",
				len(cipherText), srv.URL)
			return
		}
		if r.URL.Path == "/file/abc.txt" {
			_, _ = w.Write([]byte(cipherText))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	got, err := FetchManifestFromPublicRelay(context.Background(), srv.URL, code)
	if err != nil {
		t.Fatalf("FetchManifestFromPublicRelay attachment failed: %v", err)
	}
	if got.MachineID != want.MachineID || len(got.Apps) != 2 {
		t.Fatalf("unexpected manifest: %+v", got)
	}
}

func TestE2EEncryptDecryptRoundTrip(t *testing.T) {
	code, err := GeneratePublicPairCode()
	if err != nil {
		t.Fatal(err)
	}
	original := `{"machineId":"home-pc","apps":[{"appId":"snipaste","displayName":"Snipaste"}]}`

	cipherText, err := EncryptPayload(code, []byte(original))
	if err != nil {
		t.Fatalf("EncryptPayload failed: %v", err)
	}
	if cipherText == original {
		t.Fatalf("payload was not encrypted")
	}

	plain, err := DecryptPayload(code, cipherText)
	if err != nil {
		t.Fatalf("DecryptPayload failed: %v", err)
	}
	if string(plain) != original {
		t.Fatalf("decrypted mismatch: got %s", string(plain))
	}

	if _, err := DecryptPayload("0000-wrong-code", cipherText); err == nil {
		t.Fatalf("expected decryption to fail with wrong pairing code")
	}
}

func TestLANHostAndConnectLoopback(t *testing.T) {
	mockManifest := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "peer-pc-01",
		MachineName:   "测试电脑 A",
		Apps: []model.AppEntry{
			{AppID: "snipaste", DisplayName: "Snipaste", Version: "2.8.9"},
		},
	}

	mgr := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return mockManifest, map[string]scanner.LocalAppMeta{}, nil
	})
	st, err := mgr.StartLANShare()
	if err != nil {
		t.Fatalf("StartLANShare failed: %v", err)
	}
	defer mgr.StopLANShare()

	if !st.Hosting || st.Port <= 0 || st.LANPin == "" {
		t.Fatalf("unexpected share status: %+v", st)
	}

	// 验证错误 PIN 被拒绝
	if _, _, err := mgr.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, st.Port, "000-000"); err == nil {
		t.Fatalf("expected unauthorized error with wrong PIN")
	}

	joining := NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "peer-pc-02"}, nil, nil
	})
	// 验证正确 PIN 成功双向交换清单与真实图标
	got, info, err := joining.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, st.Port, st.LANPin)
	if err != nil {
		t.Fatalf("ConnectByLANTarget failed: %v", err)
	}
	if got.Manifest.MachineID != "peer-pc-01" || len(got.Manifest.Apps) != 1 || info.Mode != "lan_direct" {
		t.Fatalf("unexpected fetched manifest/info: %+v / %+v", got, info)
	}
}

func TestBidirectionalLANExchangeWithIcons(t *testing.T) {
	manifestA := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "pc-a",
		MachineName:   "电脑A",
		Apps:          []model.AppEntry{{AppID: "app-a", DisplayName: "AutoCAD"}},
	}
	manifestB := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "pc-b",
		MachineName:   "电脑B",
		Apps:          []model.AppEntry{{AppID: "app-b", DisplayName: "Obsidian"}},
	}

	var receivedOnA *PeerBundle
	mgrA := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return manifestA, map[string]scanner.LocalAppMeta{}, nil
	})
	mgrA.SetIconProvider(func() map[string]string {
		return map[string]string{"app-a": "data:image/png;base64,AAA"}
	})
	mgrA.SetOnIncomingPeer(func(bundle PeerBundle, info PairedPeerInfo) error {
		cp := bundle
		receivedOnA = &cp
		return nil
	})

	mgrB := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return manifestB, map[string]scanner.LocalAppMeta{}, nil
	})
	mgrB.SetIconProvider(func() map[string]string {
		return map[string]string{"app-b": "data:image/png;base64,BBB"}
	})

	stA, err := mgrA.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	defer mgrA.StopLANShare()

	gotOnB, _, err := mgrB.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, stA.Port, stA.LANPin)
	if err != nil {
		t.Fatalf("B connect to A failed: %v", err)
	}
	if gotOnB.Manifest.MachineID != "pc-a" || gotOnB.Icons["app-a"] != "data:image/png;base64,AAA" {
		t.Fatalf("B did not receive A's manifest+icons: %+v", gotOnB)
	}
	if receivedOnA == nil || receivedOnA.Manifest.MachineID != "pc-b" || receivedOnA.Icons["app-b"] != "data:image/png;base64,BBB" {
		t.Fatalf("A did not receive B's manifest+icons via bidirectional exchange: %+v", receivedOnA)
	}
	afterA := mgrA.GetStatus()
	if afterA.LastIncomingPeer == nil || afterA.LastIncomingPeer.MachineID != "pc-b" {
		t.Fatalf("A ShareStatus missing LastIncomingPeer: %+v", afterA.LastIncomingPeer)
	}
}

func TestBidirectionalPublicRelayWithIcons(t *testing.T) {
	// 内存模拟 ntfy.sh 多频道中继服务器
	topics := make(map[string]string)
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if r.Method == http.MethodPost {
			var body strings.Builder
			buf := make([]byte, 4096)
			for {
				n, err := r.Body.Read(buf)
				if n > 0 {
					body.Write(buf[:n])
				}
				if err != nil {
					break
				}
			}
			mu.Lock()
			topics[path] = body.String()
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		if strings.HasSuffix(path, "/json") {
			topic := strings.TrimSuffix(path, "/json")
			mu.Lock()
			msg, ok := topics[topic]
			mu.Unlock()
			if ok {
				b, _ := json.Marshal(map[string]any{
					"id":      "msg1",
					"event":   "message",
					"title":   "appsync-e2ee",
					"message": msg,
				})
				_, _ = w.Write(append(b, '\n'))
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	manifestA := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "cmq-pc",
		MachineName:   "CMQ",
		Apps:          []model.AppEntry{{AppID: "arco", DisplayName: "Arco"}},
	}
	manifestB := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "desktop-pc",
		MachineName:   "DESKTOP-R3FSB19",
		Apps:          []model.AppEntry{{AppID: "photoshop", DisplayName: "Adobe Photoshop 2025"}},
	}

	doneCh := make(chan PeerBundle, 1)
	mgrA := NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return manifestA, map[string]scanner.LocalAppMeta{}, nil
	})
	mgrA.SetIconProvider(func() map[string]string {
		return map[string]string{"arco": "data:image/png;base64,ARCO"}
	})
	mgrA.SetOnIncomingPeer(func(bundle PeerBundle, info PairedPeerInfo) error {
		doneCh <- bundle
		return nil
	})

	mgrB := NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return manifestB, map[string]scanner.LocalAppMeta{}, nil
	})
	mgrB.SetIconProvider(func() map[string]string {
		return map[string]string{"photoshop": "data:image/png;base64,PS25"}
	})

	// 1. A 生成公网配对码并开始后台等待回传
	stA, err := mgrA.CreatePublicPairCode(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("CreatePublicPairCode failed: %v", err)
	}
	if !stA.WaitingForPeer || stA.PublicPairCode == "" {
		t.Fatalf("expected WaitingForPeer=true and PublicPairCode, got %+v", stA)
	}

	// 2. B 输入配对码：拉取 A 的清单+图标，同时回传 B 的清单+图标
	gotOnB, _, err := mgrB.ConnectByAnyCode(context.Background(), strings.ToUpper(stA.PublicPairCode), srv.URL)
	if err != nil {
		t.Fatalf("B ConnectByAnyCode failed: %v", err)
	}
	if gotOnB.Manifest.MachineID != "cmq-pc" || gotOnB.Icons["arco"] != "data:image/png;base64,ARCO" {
		t.Fatalf("B missing A's bundle+icons: %+v", gotOnB)
	}

	// 3. A 的后台监听应在 2 秒内自动收到 B 的清单+图标
	gotOnA := <-doneCh
	if gotOnA.Manifest.MachineID != "desktop-pc" || gotOnA.Icons["photoshop"] != "data:image/png;base64,PS25" {
		t.Fatalf("A missing B's reply bundle+icons: %+v", gotOnA)
	}
}

func TestLANFreshRefreshAfterExplicitRestartOnBothDevices(t *testing.T) {
	ctx := context.Background()
	newDevice := func(id string) *Manager {
		m := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
			return model.MachineManifest{MachineID: id, Apps: []model.AppEntry{{AppID: "app", Version: "cached"}}}, nil, nil
		})
		m.SetFreshManifestProvider(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
			return model.MachineManifest{MachineID: id, Apps: []model.AppEntry{{AppID: "app", Version: "fresh"}}}, nil, nil
		})
		t.Cleanup(func() { m.StopLANShare() })
		return m
	}
	restart := func(id string, first *Manager, port int) *Manager {
		records := first.AllPairedPeers()
		first.StopLANShare()
		m := newDevice(id)
		m.LoadPairedPeers(records)
		m.RestoreLANPort(port)
		if st := m.GetStatus(); st.Hosting || st.Port != 0 || st.LANPin != "" || st.LANIPs == nil || len(st.LANIPs) > 0 {
			t.Fatal("restoring peers exposed a listener or invalid address list")
		}
		return m
	}
	a, b := newDevice("device-a"), newDevice("device-b")
	statusA, err := a.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	statusB, err := b.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, _, err := b.ConnectByLANTarget(ctx, []string{"127.0.0.1"}, statusA.Port, statusA.LANPin)
	if err != nil || snapshot.Fresh || snapshot.Manifest.Apps[0].Version != "cached" {
		t.Fatalf("expected initial snapshot: %+v, %v", snapshot, err)
	}
	newA := restart("device-a", a, statusA.Port)
	if _, err := b.RefreshLANPeer(ctx, "device-a"); err == nil {
		t.Fatal("stopped host reported a live refresh")
	}
	newB := restart("device-b", b, statusB.Port)
	for _, m := range []*Manager{newA, newB} {
		if _, err := m.StartLANShare(); err != nil {
			t.Fatal(err)
		}
	}
	for _, route := range []struct {
		from *Manager
		to   string
	}{{newA, "device-b"}, {newB, "device-a"}} {
		bundle, err := route.from.RefreshLANPeer(ctx, route.to)
		if err != nil || !bundle.Fresh || bundle.Manifest.Apps[0].Version != "fresh" {
			t.Fatalf("expected fresh manifest from %s: %+v, %v", route.to, bundle, err)
		}
		if route.from.GetStatus().LastIncomingPeer != nil {
			t.Fatal("refresh unexpectedly created an incoming pairing event")
		}
	}
}

func TestLANRestorePortIgnoresInvalidOrBusyPreferences(t *testing.T) {
	host := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "host"}, nil, nil
	})
	for _, port := range []int{-1, 0, 80, 1023, 65536} {
		host.RestoreLANPort(port)
		if host.lanHost.port != 0 {
			t.Fatalf("accepted invalid port %d", port)
		}
	}
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	busy := other.Addr().(*net.TCPAddr).Port
	host.RestoreLANPort(busy)
	if host.lanHost.port != busy {
		t.Fatal("valid saved port was not considered")
	}
	st, err := host.StartLANShare()
	defer host.StopLANShare()
	if err != nil || !st.Hosting || st.Port == busy || st.Port == 0 {
		t.Fatalf("busy port prevented fallback: port %d, error %v", st.Port, err)
	}
	host.RestoreLANPort(busy)
	if host.GetStatus().Port != st.Port {
		t.Fatal("reloaded preference changed an active listener")
	}
}

func TestLANRefreshAfterReopeningShareOnDynamicPort(t *testing.T) {
	host := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "host"}, nil, nil
	})
	host.SetFreshManifestProvider(host.getManifest)
	first, err := host.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.StopLANShare() })
	guest := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "guest"}, nil, nil
	})
	ctx := context.Background()
	if _, _, err := guest.ConnectByLANTarget(ctx, []string{"127.0.0.1"}, first.Port, first.LANPin); err != nil {
		t.Fatal(err)
	}
	if stopped := host.StopLANShare(); stopped.Hosting || stopped.Port != 0 || stopped.DirectShareKey != "" {
		t.Fatalf("stopped share advertised a listener: %+v", stopped)
	}
	if _, err := guest.RefreshLANPeer(ctx, "host"); err == nil {
		t.Fatal("stopped share accepted refresh")
	}
	reopened, err := host.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Port != first.Port {
		t.Fatalf("reopened share changed the stored port: %d -> %d", first.Port, reopened.Port)
	}
	if bundle, err := guest.RefreshLANPeer(ctx, "host"); err != nil || !bundle.Fresh {
		t.Fatalf("reopened share rejected live refresh: %v", err)
	}
}

func TestLANShareStatusUsesSummaryWhileManifestIsUnavailable(t *testing.T) {
	manifestCalls := 0
	host := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		manifestCalls++
		return model.MachineManifest{}, nil, errors.New("manifest is unavailable")
	})
	ready := false
	host.SetSummaryProvider(func() (string, string, int) {
		if !ready {
			return "", "", 0
		}
		return "host", "Test host", 3
	})
	status, err := host.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	defer host.StopLANShare()
	if !status.Hosting || status.DirectShareKey != "" {
		t.Fatalf("expected an active listener without an invalid share key: %+v", status)
	}
	ready = true
	status = host.GetStatus()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(status.DirectShareKey, "APPSYNC-LAN:"))
	if err != nil {
		t.Fatal(err)
	}
	var payload DirectSharePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MachineID != "host" || payload.MachineName != "Test host" || payload.Port != status.Port || payload.Pin != status.LANPin {
		t.Fatalf("unexpected share key from device summary: %+v", payload)
	}
	if manifestCalls != 0 {
		t.Fatalf("device summary required %d manifest reads", manifestCalls)
	}
}

func TestLANDiscoveryWaitsForBeaconAndPrefersItsSource(t *testing.T) {
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sender, err := net.Dial("udp4", listener.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	payload, err := json.Marshal(beaconPacket{
		Magic: "APPSYNC_LAN_V1", MachineID: "host", IPs: []string{"100.64.0.1", "127.0.0.1"}, Port: 18765,
	})
	if err != nil {
		t.Fatal(err)
	}
	found := make(chan []DiscoveredPeer, 1)
	go func() { found <- readLANPeers(context.Background(), listener, "guest") }()
	// An existing broadcaster can go 3 seconds between announcements.
	select {
	case peers := <-found:
		t.Fatalf("discovery ended before the next scheduled announcement: %+v", peers)
	case <-time.After(2400 * time.Millisecond):
	}
	if _, err := sender.Write(payload); err != nil {
		t.Fatal(err)
	}
	select {
	case peers := <-found:
		if len(peers) != 1 || len(peers[0].IPs) != 2 || peers[0].IPs[0] != "127.0.0.1" {
			t.Fatalf("expected the previously listed source first: %+v", peers)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("discovery did not finish after receiving a beacon")
	}
}

func TestLANDiscoveryStopsWhenCanceled(t *testing.T) {
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		readLANPeers(ctx, listener, "guest")
		close(done)
	}()
	select {
	case <-done:
		if ctx.Err() == nil {
			t.Fatal("discovery ended before cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("discovery did not stop after cancellation")
	}
}

func TestIncomingFailureDoesNotAuthorizePairedDevice(t *testing.T) {
	host := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "host"}, nil, nil
	})
	host.SetOnIncomingPeer(func(PeerBundle, PairedPeerInfo) error {
		return errors.New("synthetic disk write failure")
	})
	status, err := host.StartLANShare()
	if err != nil {
		t.Fatal(err)
	}
	defer host.StopLANShare()
	guest := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "guest"}, nil, nil
	})
	if _, _, err := guest.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, status.Port, status.LANPin); err == nil {
		t.Fatal("the failed pairing reported success")
	}
	if _, ok := host.GetPairedPeer("guest"); ok || host.GetStatus().LastIncomingPeer != nil {
		t.Fatal("failed pairing was authorized or announced")
	}
}

func TestPublicSnapshotReturnsFailureWhenReplyFails(t *testing.T) {
	code := "3513-lunar-ivory"
	payload, err := MarshalPeerBundle(model.MachineManifest{MachineID: "remote"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	message, err := EncryptPayload(code, payload)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "1", "event": "message", "message": message})
	}))
	defer srv.Close()
	m := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{MachineID: "local"}, nil, nil
	})
	if _, _, err := m.ConnectByAnyCode(context.Background(), code, srv.URL); err == nil {
		t.Fatal("reply failure reported success")
	}
	if _, ok := m.GetPairedPeer("remote"); ok {
		t.Fatal("reply failure persisted a completed public pairing")
	}
	m.LoadPairedPeers(map[string]PairedPeerInfo{"remote": {Mode: "public_relay"}})
	if _, err := m.RefreshLANPeer(context.Background(), "remote"); !errors.Is(err, ErrSnapshotOnly) {
		t.Fatalf("expected snapshot-only status, got %v", err)
	}
}
