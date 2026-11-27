package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SysMetrics is returned by value: callers get their own copy and cannot alias the collector's cache.
type SysMetrics struct {
	CPU    int    `json:"cpu"`
	RAM    int    `json:"ram"`
	Uptime string `json:"uptime"`
}

const (
	sysCacheTTL   = 5 * time.Second
	minCPUWindow  = 250 * time.Millisecond // shortest window that gives a meaningful CPU percentage
	procStatPath  = "/proc/stat"
	procMemPath   = "/proc/meminfo"
	procUptimeDir = "/proc/uptime"
)

// cpuSampler turns two /proc/stat readings into a usage percentage.
type cpuSampler struct {
	mu          sync.Mutex
	total, idle uint64
	at          time.Time
	read        func() ([]byte, error)
}

// Prime takes the baseline reading, so the first real sample is not a meaningless 0%.
func (s *cpuSampler) Prime() error {
	total, idle, err := s.sample()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total, s.idle, s.at = total, idle, time.Now()
	return nil
}

// Percent returns CPU usage since the previous call. The first call after Prime waits (at most minCPUWindow, and
// never past ctx) so the window is long enough to measure.
func (s *cpuSampler) Percent(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at.IsZero() {
		total, idle, err := s.sample()
		if err != nil {
			return 0, err
		}
		s.total, s.idle, s.at = total, idle, time.Now()
	}
	if wait := minCPUWindow - time.Since(s.at); wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return 0, ctx.Err()
		}
	}
	total, idle, err := s.sample()
	if err != nil {
		return 0, err
	}
	prevTotal, prevIdle := s.total, s.idle
	s.total, s.idle, s.at = total, idle, time.Now()
	if total <= prevTotal || idle < prevIdle {
		return 0, errors.New("cpu counters did not advance")
	}
	dt, di := total-prevTotal, idle-prevIdle
	return min(100, max(0, int(100*(dt-di)/dt))), nil
}

func (s *cpuSampler) sample() (total, idle uint64, err error) {
	data, err := s.read()
	if err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", procStatPath, err)
	}
	line, _, _ := bytes.Cut(data, []byte("\n"))
	fields := strings.Fields(string(line))
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, fmt.Errorf("unexpected %s format", procStatPath)
	}
	// user nice system idle iowait irq softirq steal
	var vals [8]uint64
	for i := 0; i < len(vals) && i+1 < len(fields); i++ {
		v, err := strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("parse %s: %w", procStatPath, err)
		}
		vals[i] = v
	}
	for _, v := range vals {
		total += v
	}
	return total, vals[3] + vals[4], nil
}

// sysCollector reads host metrics, caching them briefly so several widgets share one reading.
type sysCollector struct {
	cpu        cpuSampler
	readMem    func() ([]byte, error)
	readUptime func() ([]byte, error)

	mu     sync.Mutex
	cached SysMetrics
	at     time.Time
}

func newSysCollector() *sysCollector {
	return &sysCollector{
		cpu:        cpuSampler{read: func() ([]byte, error) { return os.ReadFile(procStatPath) }},
		readMem:    func() ([]byte, error) { return os.ReadFile(procMemPath) },
		readUptime: func() ([]byte, error) { return os.ReadFile(procUptimeDir) },
	}
}

func (c *sysCollector) Prime() error { return c.cpu.Prime() }

func (c *sysCollector) Read(ctx context.Context) (SysMetrics, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < sysCacheTTL {
		return c.cached, nil
	}
	cpu, err := c.cpu.Percent(ctx)
	if err != nil {
		return SysMetrics{}, err
	}
	ram, err := c.ramPercent()
	if err != nil {
		return SysMetrics{}, err
	}
	up, err := c.uptime()
	if err != nil {
		return SysMetrics{}, err
	}
	c.cached, c.at = SysMetrics{CPU: cpu, RAM: ram, Uptime: up}, time.Now()
	return c.cached, nil
}

func (c *sysCollector) ramPercent() (int, error) {
	data, err := c.readMem()
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", procMemPath, err)
	}
	var total, avail uint64
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total, _ = strconv.ParseUint(fields[1], 10, 64)
		case "MemAvailable:":
			avail, _ = strconv.ParseUint(fields[1], 10, 64)
		}
	}
	if total == 0 || avail > total {
		return 0, fmt.Errorf("unexpected %s contents", procMemPath)
	}
	return int((total - avail) * 100 / total), nil
}

func (c *sysCollector) uptime() (string, error) {
	data, err := c.readUptime()
	if err != nil {
		return "", fmt.Errorf("read %s: %w", procUptimeDir, err)
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "", fmt.Errorf("unexpected %s contents", procUptimeDir)
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", procUptimeDir, err)
	}
	return formatUptime(time.Duration(secs * float64(time.Second))), nil
}

func formatUptime(d time.Duration) string {
	total := int(d / time.Minute)
	days, hours, minutes := total/(24*60), (total/60)%24, total%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}
