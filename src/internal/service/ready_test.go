//go:build windows || darwin

package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/appsync-project/appsync/internal/selfupdate"
)

func TestClientReadinessAndStaleUpdateReview(t *testing.T) {
	s := testService(t)
	var signals atomic.Int32
	RegisterWindowReadyHandler(s, func() { signals.Add(1) })
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); s.ReportWindowReady() }()
	}
	wg.Wait()
	if signals.Load() != 1 {
		t.Fatalf("mounted %d times", signals.Load())
	}
	s.selfUpdMgr = selfupdate.NewManager()
	if _, err := s.StartAppSelfUpdate("2027.1", "unknown", ""); err == nil {
		t.Fatal("unreviewed client update started")
	}
	if _, err := s.CancelAppSelfUpdate(); err == nil {
		t.Fatal("idle updater accepted cancellation")
	}
	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()
	if _, err := s.StartAppSelfUpdate("2027.1", "unknown", ""); err == nil {
		t.Fatal("installer lock bypassed")
	}
}
func TestCancelledUpdateDoesNotSupersedeAReview(t *testing.T) {
	s := testService(t)
	s.checkedUpdates = map[string]checkedUpdate{"kept": {version: "2"}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.CheckAllUpdates(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("check after cancellation: %v", err)
	}
	if s.checkedUpdates["kept"].version != "2" {
		t.Fatal("cancelled request cleared the current review")
	}
}
