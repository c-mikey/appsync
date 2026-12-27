//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

func TestPreflightCanStopBeforeDownload(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		t.Run(map[bool]string{true: "cancel", false: "scan failed"}[cancel], func(t *testing.T) {
			m := NewManager(t.TempDir())
			defer m.Cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			finished := make(chan InstallBatchState, 1)
			got, err := m.StartBatchWithOptions([]model.AppEntry{{AppID: "one"}, {AppID: "two"}}, "", nil, "", BatchOptions{
				BeforeBatch: func(ctx context.Context) error {
					close(entered)
					select {
					case <-release:
						return errors.New("scan unavailable")
					case <-ctx.Done():
						return ctx.Err()
					}
				},
				Authorize: func(context.Context, model.AppEntry) error {
					t.Error("started authorization after preflight failure")
					return errors.New("stop")
				},
				Reconcile:  func() error { t.Error("rescanned without a deployment"); return nil },
				OnFinished: func() { finished <- m.GetState() },
			})
			if err != nil {
				t.Fatal(err)
			}
			if !got.Running || got.Tasks[0].Status != StatusVerifying || !strings.Contains(got.Tasks[0].Message, "尚未下载") || got.Tasks[1].Status != StatusQueued {
				t.Fatalf("no immediate feedback: %+v", got)
			}
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("preflight did not start")
			}
			target := StatusFailed
			if cancel {
				m.Cancel()
				target = StatusCancelled
			} else {
				close(release)
			}
			select {
			case state := <-finished:
				if state.Completed != 2 || state.Succeeded != 0 || state.ApplyStarted || state.Tasks[0].Status != target || state.Tasks[1].Status != target {
					t.Fatalf("inaccurate result: %+v", state)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("preflight did not finish")
			}
		})
	}
}

func TestPreflightDoesNotReplacePerItemAuthorization(t *testing.T) {
	var checks, items atomic.Int32
	m := NewManager(t.TempDir())
	defer m.Cancel()
	finished := make(chan InstallBatchState, 1)
	_, err := m.StartBatchWithOptions([]model.AppEntry{{AppID: "one"}, {AppID: "two"}}, "", nil, "", BatchOptions{
		BeforeBatch: func(context.Context) error { checks.Add(1); return nil },
		Authorize: func(context.Context, model.AppEntry) error {
			if checks.Load() != 1 {
				t.Error("preflight must occur once before authorization")
			}
			items.Add(1)
			return errors.New("source changed")
		},
		Reconcile:  func() error { t.Error("rescanned after every authorization was denied"); return nil },
		OnFinished: func() { finished <- m.GetState() },
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case state := <-finished:
		if state.Completed != 2 || items.Load() != 2 || state.Succeeded != 0 || state.Tasks[0].Status != StatusUnverified || state.Tasks[1].Status != StatusUnverified {
			t.Fatalf("per-item check lost: %+v", state)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("batch hung")
	}
}
