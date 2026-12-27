package service

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCancelledInstallLeavesScanQueue(t *testing.T) {
	var s AppService
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.refreshBeforeApply(ctx) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel blocked on an unrelated inventory")
	}
}
