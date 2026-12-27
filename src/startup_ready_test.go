package main

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestStartupAcknowledgesOnlyMountedRuntime(t *testing.T) {
	for _, uiFirst := range []bool{true, false} {
		var ready atomic.Int32
		first, second := startupSignals(func() { ready.Add(1) })
		if uiFirst {
			first, second = second, first
		}
		first()
		first()
		if ready.Load() != 0 {
			t.Fatal("single event accepted an incomplete startup")
		}
		var wg sync.WaitGroup
		for range 12 {
			wg.Add(2)
			go func() { defer wg.Done(); first() }()
			go func() { defer wg.Done(); second() }()
		}
		wg.Wait()
		if ready.Load() != 1 {
			t.Fatalf("ready called %d times", ready.Load())
		}
	}
}
