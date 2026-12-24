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

	// 验证正确 PIN 成功拉取清单
	got, info, err := mgr.ConnectByLANTarget(context.Background(), []string{"127.0.0.1"}, st.Port, st.LANPin)
	if err != nil {
		t.Fatalf("ConnectByLANTarget failed: %v", err)
	}
	if got.MachineID != "peer-pc-01" || len(got.Apps) != 1 || info.Mode != "lan_direct" {
		t.Fatalf("unexpected fetched manifest/info: %+v / %+v", got, info)
	}
}
