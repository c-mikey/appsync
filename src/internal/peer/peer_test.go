package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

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
	code := GeneratePublicPairCode()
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

	mgr := NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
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

	// 验证正确 PIN 成功双向交换清单与真实图标
	got, info, err := mgr.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, st.Port, st.LANPin)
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
	mgrA := NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return manifestA, map[string]scanner.LocalAppMeta{}, nil
	})
	mgrA.SetIconProvider(func() map[string]string {
		return map[string]string{"app-a": "data:image/png;base64,AAA"}
	})
	mgrA.SetOnIncomingPeer(func(bundle PeerBundle, info PairedPeerInfo) {
		cp := bundle
		receivedOnA = &cp
	})

	mgrB := NewManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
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
			topics[path] = body.String()
			w.WriteHeader(http.StatusOK)
			return
		}
		if strings.HasSuffix(path, "/json") {
			topic := strings.TrimSuffix(path, "/json")
			if msg, ok := topics[topic]; ok {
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
	mgrA.SetOnIncomingPeer(func(bundle PeerBundle, info PairedPeerInfo) {
		doneCh <- bundle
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
	gotOnB, _, err := mgrB.ConnectByAnyCode(context.Background(), stA.PublicPairCode, srv.URL)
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
