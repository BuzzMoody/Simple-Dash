package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fakeCollector(stat func() ([]byte, error)) *sysCollector {
	c := newSysCollector()
	c.cpu.read = stat
	c.readMem = func() ([]byte, error) {
		return []byte("MemTotal:       16000000 kB\nMemFree:  1 kB\nMemAvailable:    4000000 kB\n"), nil
	}
	c.readUptime = func() ([]byte, error) { return []byte("273600.5 1000.0\n"), nil }
	return c
}

func TestSysCollectorReadsAndPrimes(t *testing.T) {
	var n atomic.Int64
	c := fakeCollector(func() ([]byte, error) {
		// Each reading advances 100 jiffies, 25 of them idle: 75% busy.
		i := uint64(n.Add(1))
		return fmt.Appendf(nil, "cpu  %d 0 0 %d 0 0 0 0 0 0\ncpu0 1 1 1 1\n", 1000+75*i, 1000+25*i), nil
	})
	if err := c.Prime(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	m, err := c.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < minCPUWindow/2 {
		t.Error("first read should wait out the minimum CPU window")
	}
	if m != (SysMetrics{CPU: 75, RAM: 75, Uptime: "3d 4h"}) {
		t.Errorf("metrics = %+v", m)
	}
	// Cached within the TTL: no new /proc read.
	before := n.Load()
	if _, err := c.Read(context.Background()); err != nil || n.Load() != before {
		t.Errorf("second read within TTL should be cached (reads %d -> %d, err %v)", before, n.Load(), err)
	}
}

func TestSysCollectorReturnsErrorsInsteadOfZero(t *testing.T) {
	c := fakeCollector(func() ([]byte, error) { return nil, errors.New("no /proc") })
	if _, err := c.Read(context.Background()); err == nil {
		t.Error("an unreadable /proc must be an error, not 0%")
	}
}

func TestSysCollectorConcurrentReads(t *testing.T) {
	c := newSysCollector()
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				c.Read(context.Background())
			}
		}()
	}
	wg.Wait()
}

func TestFormatUptime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		59 * time.Second: "0m", 90 * time.Minute: "1h 30m", 50 * time.Hour: "2d 2h",
	} {
		if got := formatUptime(d); got != want {
			t.Errorf("formatUptime(%v) = %q, want %q", d, got, want)
		}
	}
}
