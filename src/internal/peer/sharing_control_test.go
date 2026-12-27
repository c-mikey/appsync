package peer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestLANRevocationStopsSharingAndPreservesOtherDevices(t *testing.T) {
	host, removed, retained := routeTestDevice(t, "host"), routeTestDevice(t, "removed"), routeTestDevice(t, "retained")
	first := routeTestStart(t, host)
	routeTestConnect(t, removed, first)
	routeTestConnect(t, retained, first)
	var saved map[string]PairedPeerInfo
	host.SetOnLANRouteChanged(func() error {
		saved = host.AllPairedPeers()
		return nil
	})
	status, err := host.RevokeLANPeer("removed")
	if err != nil || status.Hosting || status.LANPin != "" || status.DirectShareKey != "" {
		t.Fatalf("revocation did not stop sharing: %v", err)
	}
	if _, ok := saved["removed"]; ok || saved["retained"].InboundToken == "" {
		t.Fatal("revocation persisted the wrong set of LAN authorizations")
	}
	second := routeTestStart(t, host)
	if second.LANPin == first.LANPin {
		t.Fatal("restarting sharing reused a previous PIN")
	}
	if _, err := removed.RefreshLANPeer(t.Context(), "host"); err == nil {
		t.Fatal("the removed connection could still refresh")
	}
	if _, _, err := removed.ConnectByLANDevice(t.Context(), []string{"127.0.0.1"}, second.Port, first.LANPin, "host"); err == nil {
		t.Fatal("the previous PIN recreated the revoked connection")
	}
	routeTestRefresh(t, retained, "host")
	routeTestConnect(t, removed, second)
	routeTestRefresh(t, removed, "host")
}

func TestLANRevocationDiskFailureBlocksSharingUntilSaved(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	routeTestConnect(t, guest, routeTestStart(t, host))
	cannotSave := errors.New("fixture storage unavailable")
	var available bool
	var stored map[string]PairedPeerInfo
	host.SetOnLANRouteChanged(func() error {
		if !available {
			return cannotSave
		}
		stored = host.AllPairedPeers()
		return nil
	})
	if status, err := host.RevokeLANPeer("guest"); status.Hosting || !errors.Is(err, cannotSave) {
		t.Fatalf("write failure did not surface with sharing stopped: %v", err)
	}
	if _, ok := host.GetPairedPeer("guest"); ok {
		t.Fatal("write failure restored the in-memory authorization")
	}
	if status, err := host.StartLANShare(); status.Hosting || !errors.Is(err, cannotSave) {
		t.Fatalf("sharing restarted before revocation was persisted: %v", err)
	}
	available = true
	status := routeTestStart(t, host)
	if !status.Hosting || stored == nil {
		t.Fatal("sharing did not retry persistence before reopening")
	}
	if _, ok := stored["guest"]; ok {
		t.Fatal("the discarded authorization was written back")
	}
}

func TestLANRePairSavesPriorRevocationBeforeExchanging(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	status := routeTestStart(t, host)
	routeTestConnect(t, guest, status)
	initial := host.GetStatus().LastIncomingPeer
	diskFailure := errors.New("fixture failed to replace the authorization file")
	var writable, marked, didSave bool
	guest.SetOnLANRouteChanged(func() error {
		if !writable {
			return diskFailure
		}
		if _, old := guest.GetPairedPeer("host"); old {
			t.Error("the earlier authorization was restored before saving its removal")
		}
		marked, didSave = false, true
		return nil
	})
	if _, err := guest.RevokeLANPeerWithIntent("host", func() error { marked = true; return nil }); !errors.Is(err, diskFailure) || !marked {
		t.Fatalf("the fixture did not retain a pending revoke: %v", err)
	}
	if _, _, err := guest.ConnectByLANDevice(t.Context(), []string{"127.0.0.1"}, status.Port, status.LANPin, "host"); !errors.Is(err, diskFailure) {
		t.Fatalf("re-pairing was allowed before the old authorization could be removed from disk: %v", err)
	}
	after := host.GetStatus().LastIncomingPeer
	if initial == nil || after == nil || initial.Seq != after.Seq {
		t.Fatal("an unpersisted revoke allowed a new exchange to proceed")
	}
	writable = true
	routeTestConnect(t, guest, status)
	if marked || !didSave {
		t.Fatal("the new pairing skipped recovery of the previous revoke")
	}
	routeTestRefresh(t, guest, "host")
}

func TestLANRevocationRejectsPendingOutgoingPairing(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	status := routeTestStart(t, host)
	routeTestConnect(t, guest, status)
	arrived, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	allow := func() { releaseOnce.Do(func() { close(release) }) }
	defer allow()
	exchange := host.lanHost.onExchange
	host.lanHost.SetOnExchange(func(ctx context.Context, bundle PeerBundle, address string) (string, error) {
		token, err := exchange(ctx, bundle, address)
		close(arrived)
		<-release
		return token, err
	})
	result := make(chan error, 1)
	go func() {
		_, _, err := guest.ConnectByLANDevice(t.Context(), []string{"127.0.0.1"}, status.Port, status.LANPin, "host")
		result <- err
	}()
	awaitSharingSignal(t, arrived)
	if _, err := guest.RevokeLANPeer("host"); err != nil {
		t.Fatal(err)
	}
	allow()
	if err := <-result; !errors.Is(err, errLANPairRevoked) {
		t.Fatalf("an earlier outgoing pairing survived the revoke: %v", err)
	}
	if _, found := guest.GetPairedPeer("host"); found {
		t.Fatal("an earlier outgoing pairing restored the connection")
	}
}

func TestLANRevocationRejectsLateIncomingExchange(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	status := routeTestStart(t, host)
	routeTestConnect(t, guest, status)
	arrived, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	allow := func() { releaseOnce.Do(func() { close(release) }) }
	defer allow()
	exchange := host.lanHost.onExchange
	applied := make(chan error, 1)
	host.lanHost.SetOnExchange(func(ctx context.Context, bundle PeerBundle, address string) (string, error) {
		close(arrived)
		<-release
		token, err := exchange(ctx, bundle, address)
		applied <- err
		return token, err
	})
	result := make(chan error, 1)
	go func() {
		_, _, err := guest.ConnectByLANDevice(t.Context(), []string{"127.0.0.1"}, status.Port, status.LANPin, "host")
		result <- err
	}()
	awaitSharingSignal(t, arrived)
	if _, err := host.RevokeLANPeer("guest"); err != nil {
		t.Fatal(err)
	}
	routeTestStart(t, host)
	allow()
	if err := <-applied; !errors.Is(err, context.Canceled) {
		t.Fatalf("a request from the previous sharing session could still commit: %v", err)
	}
	if err := <-result; err == nil {
		t.Fatal("an incoming pairing reported success after closing the prior listener")
	}
	if _, found := host.GetPairedPeer("guest"); found {
		t.Fatal("an incoming pairing from the previous listener restored a revoked record")
	}
}

func TestLANRevocationDiscardsAnEarlierRefreshResponse(t *testing.T) {
	host, guest := routeTestDevice(t, "host"), routeTestDevice(t, "guest")
	routeTestConnect(t, guest, routeTestStart(t, host))
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	allow := func() { releaseOnce.Do(func() { close(release) }) }
	defer allow()
	host.SetFreshManifestProviderWithContext(func(ctx context.Context) (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
		close(started)
		select {
		case <-ctx.Done():
			return model.MachineManifest{}, nil, ctx.Err()
		case <-release:
			return host.getManifest()
		}
	})
	result := make(chan error, 1)
	go func() {
		_, err := guest.RefreshLANPeer(t.Context(), "host")
		result <- err
	}()
	awaitSharingSignal(t, started)
	if _, err := guest.RevokeLANPeer("host"); err != nil {
		t.Fatal(err)
	}
	allow()
	if err := <-result; err == nil {
		t.Fatal("an earlier refresh reported success after revocation")
	}
	if _, found := guest.GetPairedPeer("host"); found {
		t.Fatal("a refresh restored the revoked connection")
	}
}

func TestPublicPairCodeInputIsCheckedBeforeContactingRelay(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	guest := routeTestDevice(t, "guest")
	for _, input := range []string{"482916", "482-916", "APPSYNC-LAN:invalid**", "appsync-lan:bad", "arbitrary content", "8492-words", "8492-字母-jade"} {
		if _, _, err := guest.ConnectByAnyCode(t.Context(), input, server.URL); err == nil {
			t.Fatalf("invalid pairing format accepted: %q", input)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid inputs contacted the public relay")
	}
}

func TestStopPublicPairingCancelsAnInFlightPublish(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	host := routeTestDevice(t, "host")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := host.CreatePublicPairCode(ctx, server.URL)
		result <- err
	}()
	awaitSharingSignal(t, started)
	status := host.StopPublicPairing()
	if status.WaitingForPeer || status.PublicPairCode != "" || status.PublicState != "idle" {
		t.Fatal("stopped public sharing still exposed a pairing code")
	}
	if err := <-result; err == nil {
		t.Fatal("canceled publication started a new pairing wait")
	}
	awaitSharingSignal(t, canceled)
}

func TestStoppingOrReplacingPublicPairingCancelsPreviousWait(t *testing.T) {
	for _, after := range []string{"stop", "replace"} {
		t.Run(after, func(t *testing.T) {
			var posts atomic.Int32
			waiting, canceled := make(chan struct{}), make(chan struct{})
			var signalOnce sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(http.StatusOK)
					return
				}
				signalOnce.Do(func() {
					close(waiting)
					<-r.Context().Done()
					close(canceled)
				})
			}))
			defer server.Close()
			host := routeTestDevice(t, "host")
			defer host.StopPublicPairing()
			first, err := host.CreatePublicPairCode(t.Context(), server.URL)
			if err != nil || !first.WaitingForPeer {
				t.Fatalf("fixture failed to publish a first snapshot: %v", err)
			}
			awaitSharingSignal(t, waiting)
			var final ShareStatus
			if after == "replace" {
				final, err = host.CreatePublicPairCode(t.Context(), server.URL)
				if err != nil || !final.WaitingForPeer || posts.Load() != 2 {
					t.Fatalf("replacement did not start a new pairing wait: %v", err)
				}
			} else {
				final = host.StopPublicPairing()
			}
			awaitSharingSignal(t, canceled)
			current := host.GetStatus()
			if current.PublicPairCode != final.PublicPairCode || current.WaitingForPeer != final.WaitingForPeer || current.LastIncomingPeer != nil {
				t.Fatal("a prior watcher changed the newer public pairing state")
			}
		})
	}
}

func awaitSharingSignal(t *testing.T, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(6 * time.Second):
		t.Fatal("timed out waiting for the fixture")
	}
}
