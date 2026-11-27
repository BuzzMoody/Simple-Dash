package main

import (
	"context"
	"sync"
	"time"
)

// Poller owns one refresh loop. Runs never overlap, because a single goroutine performs every run; Kick asks for an
// immediate run and coalesces with any run already queued.
type Poller struct {
	interval time.Duration
	run      func(ctx context.Context)
	kick     chan struct{}
}

func NewPoller(every time.Duration, run func(context.Context)) *Poller {
	return &Poller{interval: every, run: run, kick: make(chan struct{}, 1)}
}

// Kick requests an immediate run. It never blocks.
func (p *Poller) Kick() {
	select {
	case p.kick <- struct{}{}:
	default: // a run is already queued
	}
}

// Start runs once immediately, then every interval (or on Kick) until ctx is cancelled.
func (p *Poller) Start(ctx context.Context, wg *sync.WaitGroup) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(p.interval)
		defer t.Stop()
		p.run(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-p.kick:
				t.Reset(p.interval) // no scheduled run straight after a manual one
			}
			if ctx.Err() != nil {
				return
			}
			p.run(ctx)
		}
	}()
}
