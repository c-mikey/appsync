package installer

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
)

func TestPeerReviewBindsExecutableBeforeDeployment(t *testing.T) {
	job, dest, root := testPortableDeployment(t)
	job.app.AppID, job.app.Version, job.version = "sip", "1.5", "1.5"
	job.app.PortableShareAvailable = true
	job.app.InstallKind = model.InstallKindPortable
	expected := fmt.Sprintf("%x", sha256.Sum256(testExecutable("confirmed")))
	for _, tc := range []struct {
		mode   string
		status int
		valid  bool
	}{
		{"correct", 200, true}, {"no digest", 200, false}, {"malformed", 200, false}, {"duplicate", 200, false},
		{"unexpected device", 200, false}, {"no device", 200, false}, {"wrong version", 200, false}, {"legacy", 405, false}, {"revoked", 401, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != "/api/portable-zip" || r.URL.Query().Get("appId") != "sip" ||
					r.URL.Query().Get("version") != "1.5" || r.Header.Get("X-AppSync-Token") != "paired" || r.Header.Get("X-AppSync-Machine-ID") != "desktop" {
					t.Error("unexpected request for reviewed program")
				}
				w.Header().Set("X-AppSync-App-Version", "1.5")
				w.Header().Set("X-AppSync-Machine-ID", "desktop")
				w.Header().Set("X-AppSync-Entry-SHA256", expected)
				switch tc.mode {
				case "no digest":
					w.Header().Del("X-AppSync-Entry-SHA256")
				case "malformed":
					w.Header().Set("X-AppSync-Entry-SHA256", strings.Repeat("z", 64))
				case "duplicate":
					w.Header().Add("X-AppSync-Entry-SHA256", expected)
				case "wrong version":
					w.Header().Set("X-AppSync-App-Version", "1.4")
				case "unexpected device":
					w.Header().Set("X-AppSync-Machine-ID", "laptop")
				case "no device":
					w.Header().Del("X-AppSync-Machine-ID")
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			p := &peer.PairedPeerInfo{MachineID: "desktop", BaseURL: server.URL, AuthToken: "paired", Durable: true}
			value, err := PreflightPeerEntry(t.Context(), job.app, p)
			if tc.valid != (err == nil) || tc.valid && value != expected || !tc.valid && value != "" {
				t.Fatalf("digest %q: %v", value, err)
			}
		})
	}
	job.peerEntryDigest = expected
	r := job.installArchive("lan_peer", makeZIP(t, root, map[string][]byte{"Sip.exe": testExecutable("different, same version")}))
	if r.status != StatusUnverified || !strings.Contains(r.message, "已改变") {
		t.Fatalf("changed entry accepted: %+v", r)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatal("changed entry already deployed")
	}
}
