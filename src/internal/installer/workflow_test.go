//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
)

func TestCancelledBatchCannotBeReplacedDuringCleanup(t *testing.T) {
	mgr := NewManager(t.TempDir())
	apps := []model.AppEntry{{AppID: "first"}}
	started := make(chan struct{})
	release := make(chan struct{})
	stopped := make(chan struct{})
	defer close(release)
	options := BatchOptions{
		Authorize: func(ctx context.Context, _ model.AppEntry) error {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				<-release
			}
			return ctx.Err()
		},
		OnFinished: func() { close(stopped) },
	}
	if _, err := mgr.StartBatchWithOptions(apps, "", nil, "", options); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first batch did not start")
	}
	if state := mgr.Cancel(); !state.Running {
		t.Fatal("batch released while still cleaning up")
	}
	if _, err := mgr.StartBatch([]model.AppEntry{{AppID: "second"}}, "", nil, "", nil); err == nil {
		t.Fatal("a new batch started before the first finished cleanup")
	}
	select {
	case <-stopped:
		t.Fatal("first batch stopped before cleanup was released")
	default:
	}
}

func TestCancelDuringAuthorizationSkipsActiveAndQueuedTasks(t *testing.T) {
	for _, scenario := range []struct {
		name string
		err  error
	}{
		{name: "authorization succeeds"},
		{name: "authorization fails", err: errors.New("来源已变更")},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			mgr := NewManager(t.TempDir())
			t.Cleanup(func() { mgr.Cancel() })
			entered := make(chan struct{})
			finished := make(chan InstallBatchState, 1)
			apps := []model.AppEntry{{AppID: "first", CustomLocked: true}, {AppID: "queued"}}
			_, err := mgr.StartBatchWithOptions(apps, "", nil, "", BatchOptions{
				Channels: map[string]string{"first": "github_release"},
				Authorize: func(ctx context.Context, app model.AppEntry) error {
					if app.AppID != "first" {
						t.Error("started a queued task after cancellation")
						return ctx.Err()
					}
					close(entered)
					<-ctx.Done()
					return scenario.err
				},
				OnFinished: func() { finished <- mgr.GetState() },
			})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("authorization did not start")
			}
			mgr.Cancel()
			select {
			case state := <-finished:
				if state.Completed != 2 || state.Succeeded != 0 || state.Failed != 0 ||
					state.Tasks[0].Status != StatusCancelled || state.Tasks[1].Status != StatusCancelled {
					t.Fatalf("authorization cancellation did not reach both tasks: %+v", state)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled batch did not finish")
			}
		})
	}
}

func TestOnlyVerifiedInstallationCountsAsSuccessful(t *testing.T) {
	mgr := NewManager(t.TempDir())
	mgr.state.Tasks = make([]InstallTask, 3)
	job := installJob{ctx: t.Context(), manager: mgr}
	pending := completedInstallation("已部署")
	unverified := job.verifyInstallation(pending, func(context.Context, model.AppEntry, *InstallTask) error {
		return errors.New("实际版本仍旧")
	})
	mgr.finishTask(0, unverified.status, unverified.message)
	mgr.finishTask(1, StatusOpenedBrowser, "浏览器已打开")
	job.index = 2
	done := job.verifyInstallation(pending, func(context.Context, model.AppEntry, *InstallTask) error { return nil })
	mgr.finishTask(2, done.status, done.message)
	if got := mgr.GetState(); got.Completed != 3 || got.Succeeded != 1 || got.Failed != 0 || got.Tasks[0].Status != StatusUnverified {
		t.Fatalf("unexpected counters: %+v", got)
	}
}

func TestDirectoryReplacementRestoresOriginalOnFailure(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "original")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(dest, "entry")
	if err := os.WriteFile(original, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := deployInstallDirectory(t.Context(), filepath.Join(dir, "invalid"), dest, true); err == nil {
		t.Fatal("expected replacement to fail")
	}
	if got, err := os.ReadFile(original); err != nil || string(got) != "original" {
		t.Fatalf("original was not restored: %s %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := deployInstallDirectory(ctx, filepath.Join(dir, "invalid"), dest, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if got, err := os.ReadFile(original); err != nil || string(got) != "original" {
		t.Fatalf("original changed after cancellation: %s %v", got, err)
	}
}

func TestDarwinAssetsAreMatchedByArchitecture(t *testing.T) {
	assets := []netutil.GitHubAsset{
		{Name: "app-win-arm64.zip"},
		{Name: "app-darwin-x86_64.zip"},
		{Name: "app-darwin-arm64.zip"},
	}
	for _, tc := range []struct{ arch, want string }{{"arm64", "app-darwin-arm64.zip"}, {"amd64", "app-darwin-x86_64.zip"}} {
		if got := bestMacAsset(assets, tc.arch, false).Name; got != tc.want {
			t.Fatalf("arch %s got %q, want %q", tc.arch, got, tc.want)
		}
	}
}

func TestPackageDigestMustMatch(t *testing.T) {
	known := strings.Repeat("a", 64)
	if err := checkPackageDigest(known, known); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"", strings.Repeat("b", 64)} {
		if err := checkPackageDigest(want, known); err == nil {
			t.Fatalf("accepted unverified package for %q", want)
		}
	}
}

func TestDownloadedPackageMatchesPublishedSize(t *testing.T) {
	for _, tc := range []struct {
		name, body    string
		contentLength int64
		shouldSucceed bool
	}{
		{"complete", "12345", -1, true},
		{"wrong response length", "1234", 4, false},
		{"truncated stream", "1234", -1, false},
		{"oversized stream", "123456", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := installJob{ctx: t.Context()}
			resp := &http.Response{ContentLength: tc.contentLength, Body: io.NopCloser(strings.NewReader(tc.body))}
			if _, err := job.saveResponse(resp, filepath.Join(t.TempDir(), "asset.zip"), 5); (err == nil) != tc.shouldSucceed {
				t.Fatalf("unexpected download result: %v", err)
			}
		})
	}
}

func TestPeerTransferChecksSelectedDeviceBeforeSaving(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply []string
		want  bool
	}{
		{"matching device", []string{"desk"}, true},
		{"legacy host without the header", nil, true},
		{"different device using the old address", []string{"laptop"}, false},
		{"ambiguous device", []string{"desk", "laptop"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-AppSync-Machine-ID") != "desk" {
					t.Error("missing selected device identifier")
				}
				for _, id := range test.reply {
					w.Header().Add("X-AppSync-Machine-ID", id)
				}
				w.Header().Set("X-AppSync-App-Version", "1.0")
				_, _ = io.WriteString(w, "test archive")
			}))
			defer server.Close()
			root := filepath.Join(t.TempDir(), "downloads")
			mgr := NewManager(root)
			mgr.state.Tasks = []InstallTask{{}}
			job := installJob{ctx: t.Context(), manager: mgr, version: "1.0", app: model.AppEntry{
				AppID: "test", Version: "1.0", InstallKind: model.InstallKindPortable, PortableShareAvailable: true,
			}}
			p := &peer.PairedPeerInfo{MachineID: "desk", BaseURL: server.URL, AuthToken: "local-test", Durable: true}
			name, cleanup, err := job.getPeerPackage(p)
			if cleanup != nil {
				defer cleanup()
			}
			if (err == nil) != test.want {
				t.Fatalf("transfer success %t, error %v", err == nil, err)
			}
			if test.want {
				if data, err := os.ReadFile(name); err != nil || string(data) != "test archive" {
					t.Fatal("no archive returned by matching device")
				}
			} else if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatal("wrote to disk before confirming the selected computer")
			}
		})
	}
}

func TestOnlyActionableWebsiteIsPresentedForInstallation(t *testing.T) {
	for _, test := range []struct {
		kind, by string
		want     bool
	}{
		{"metadata_web", "registry_url", false},
		{"official_web", "ai_unconfirmed", false},
		{"official_web", "manual_user", true},
		{"official_web", "product_web", true},
	} {
		src := model.SourceInfo{Kind: test.kind, ResolvedBy: test.by, HomepageURL: "https://example.org/software"}
		if got := ManualDownloadPage(src); (got != "") != test.want {
			t.Errorf("%s/%s returned %q", test.kind, test.by, got)
		}
	}
}

func TestPeerTransferRejectsUnconfirmedVersions(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 && r.URL.Query().Get("version") == "2.0" {
			w.Header().Set("X-AppSync-App-Version", "1.0")
		}
		_, _ = w.Write([]byte("must not be saved"))
	}))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "downloads")
	mgr := NewManager(dir)
	mgr.state.Tasks = []InstallTask{{}}
	p := &peer.PairedPeerInfo{BaseURL: server.URL, AuthToken: "fake-token", Durable: true}
	job := installJob{ctx: t.Context(), manager: mgr, app: model.AppEntry{
		AppID: "sip", Version: "2.0", InstallKind: model.InstallKindPortable, PortableShareAvailable: true,
	}}
	if _, _, err := job.getPeerPackage(p); err == nil || requests.Load() != 0 {
		t.Fatal("missing confirmed version triggered a request")
	}
	job.version = "1.0"
	if _, _, err := job.getPeerPackage(p); err == nil || requests.Load() != 0 {
		t.Fatal("mismatching expected version triggered a request")
	}
	job.version = "2.0"
	if _, _, err := job.getPeerPackage(p); err == nil || requests.Load() != 1 {
		t.Fatal("receiver accepted a server without version confirmation")
	}
	if _, _, err := job.getPeerPackage(p); err == nil || requests.Load() != 2 {
		t.Fatal("receiver accepted a different version than the server reported")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("receiver staged unconfirmed package data")
	}
}

func TestGitHubFailureDoesNotChangeConfirmedChannel(t *testing.T) {
	app := model.AppEntry{AppID: "sip", Source: model.SourceInfo{
		GitHubRepo: "invalid", WingetID: "Winget.Test", HomepageURL: "https://example.test",
	}}
	mgr := NewManager(t.TempDir())
	finished := make(chan InstallBatchState, 1)
	_, err := mgr.StartBatchWithOptions([]model.AppEntry{app}, "", nil, "", BatchOptions{
		Channels:   map[string]string{"sip": "github_release"},
		OnFinished: func() { finished <- mgr.GetState() },
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case state := <-finished:
		if !state.Running || state.Completed != 1 || state.Succeeded != 0 ||
			state.Tasks[0].Status != StatusUnverified || state.Tasks[0].Channel != "github_release" {
			t.Fatalf("confirmed channel changed or batch finished before refresh: %+v", state)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("batch did not finish")
	}
}

func TestGitHubVersionsUseInventoryComparison(t *testing.T) {
	if !sameReleaseVersion("v0.5.4", "0.5.4.0") || sameReleaseVersion("v0.5.4", "0.5.4-beta") ||
		sameReleaseVersion("latest", "latest") {
		t.Fatal("GitHub release version differs from inventory comparison")
	}
	found := false
	for _, tag := range githubTagCandidates("0.5.4.0") {
		found = found || tag == "v0.5.4"
	}
	if !found {
		t.Fatal("expected GitHub tag lookup to include shortened PE version")
	}
}

func TestReleaseDownloadRecoversOnlyFromInterruptedBody(t *testing.T) {
	const content = "full release"
	for _, scenario := range []string{"short", "stream-reset", "interrupted-twice", "occupied", "wrong-size", "cancelled", "rejected"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "release.zip")
			if scenario == "occupied" {
				if err := os.WriteFile(path, []byte("leave alone"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m := NewManager(dir)
			m.state.Tasks = []InstallTask{{}}
			job := installJob{ctx: ctx, manager: m}
			calls := 0
			want := int64(len(content))
			sum, err := job.downloadRelease("github_release", path, want, func() (*http.Response, error) {
				calls++
				resp := &http.Response{ContentLength: want, Body: io.NopCloser(strings.NewReader(content))}
				if calls == 1 || scenario == "interrupted-twice" {
					switch scenario {
					case "short", "interrupted-twice":
						resp.Body = io.NopCloser(strings.NewReader("full"))
					case "stream-reset":
						r, w := io.Pipe()
						if err := w.CloseWithError(errors.New("stream closed by server")); err != nil {
							t.Fatal(err)
						}
						resp.Body = r
					case "wrong-size":
						resp.ContentLength++
					case "cancelled":
						cancel()
					case "rejected":
						return nil, errors.New("URL refused")
					}
				}
				return resp, nil
			})
			success := scenario == "short" || scenario == "stream-reset"
			retried := success || scenario == "interrupted-twice"
			if (err == nil) != success || (calls == 2) != retried || calls > 2 || success && len(sum) != 64 {
				t.Fatalf("requests=%d sum=%s err=%v", calls, sum, err)
			}
			got, _ := os.ReadFile(path)
			if success && string(got) != content || scenario == "occupied" && string(got) != "leave alone" {
				t.Fatalf("bad result %q", got)
			}
		})
	}
}

func TestStopBeforeApplyDoesNotDispatch(t *testing.T) {
	m := NewManager(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	m.cancel = cancel
	j := installJob{ctx: ctx, manager: m}
	m.Cancel()
	if err := j.beginApply(); !errors.Is(err, context.Canceled) || m.state.ApplyStarted {
		t.Fatalf("cancelled batch reached application: %v %+v", err, m.state)
	}
}
