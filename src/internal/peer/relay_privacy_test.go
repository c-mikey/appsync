package peer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestLANManifestErrorDoesNotExposeLocalPaths(t *testing.T) {
	const path = `C:\private-fixture\configuration.json`
	host := loopbackManager(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		return model.MachineManifest{}, nil, errors.New("could not open " + path)
	})
	status := routeTestStart(t, host)
	t.Cleanup(func() { host.StopLANShare() })
	base, _ := peerBaseURL("127.0.0.1", status.Port)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/api/manifest", nil)
	if err != nil {
		t.Fatal(err)
	}
	token := DeriveAuthToken(status.LANPin)
	req.Header.Set("X-AppSync-Token", token)
	resp, err := directPeerClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusInternalServerError || strings.TrimSpace(string(body)) != "local manifest unavailable" {
		t.Fatalf("manifest read did not return a safe explanation: HTTP %d, %v", resp.StatusCode, err)
	}
}

func TestRelayErrorsDoNotEchoEndpointPathsOrResponseContent(t *testing.T) {
	const (
		code       = "3513-lunar-ivory"
		relayPath  = "private-local-route"
		credential = "fixture-private-credential"
		bodyText   = "private-server-response"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, bodyText, http.StatusTooManyRequests)
	}))
	defer server.Close()
	url := strings.Replace(server.URL, "://", "://user:"+credential+"@", 1) + "/" + relayPath
	check := func(err error, reason string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("missing public retry reason %q: %v", reason, err)
		}
		for _, private := range []string{code, DeriveRelayTopic(code), DeriveRelayReplyTopic(code), relayPath, credential, bodyText} {
			if strings.Contains(err.Error(), private) {
				t.Fatal("relay error included request details or private response content")
			}
		}
	}
	manifest := model.MachineManifest{MachineID: "fixture"}
	check(PublishManifestToPublicRelay(t.Context(), url, code, manifest), strconv.Itoa(http.StatusTooManyRequests))
	_, err := FetchManifestFromPublicRelay(t.Context(), url, code)
	check(err, strconv.Itoa(http.StatusTooManyRequests))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = PublishManifestToPublicRelay(ctx, url, code, manifest)
	check(err, "已取消")
	if !errors.Is(err, context.Canceled) {
		t.Fatal("the safe error lost its cancellation category")
	}
	_, err = FetchManifestFromPublicRelay(t.Context(), url+"/%", code)
	check(err, "地址无效")
}
