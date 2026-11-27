package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPollerNeverOverlapsAndCoalescesKicks(t *testing.T) {
	var running, maxRunning, runs atomic.Int64
	release := make(chan struct{})
	p := NewPoller(time.Hour, func(ctx context.Context) {
		n := running.Add(1)
		for {
			m := maxRunning.Load()
			if n <= m || maxRunning.CompareAndSwap(m, n) {
				break
			}
		}
		runs.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		running.Add(-1)
	})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	p.Start(ctx, &wg)

	eventually(t, time.Second, "first run", func() bool { return runs.Load() == 1 })
	for range 10 {
		p.Kick() // while a run is in progress: must coalesce into one queued run
	}
	release <- struct{}{}
	eventually(t, time.Second, "kicked run", func() bool { return runs.Load() == 2 })
	release <- struct{}{}
	time.Sleep(50 * time.Millisecond)
	if got := runs.Load(); got != 2 {
		t.Errorf("runs = %d, want 2 (ten kicks during one run coalesce into one)", got)
	}
	if maxRunning.Load() != 1 {
		t.Errorf("runs overlapped: %d at once", maxRunning.Load())
	}
	cancel()
	wg.Wait()
}

func TestPollerStopsOnCancel(t *testing.T) {
	p := NewPoller(time.Millisecond, func(ctx context.Context) {})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	p.Start(ctx, &wg)
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("poller did not stop after cancel")
	}
}
