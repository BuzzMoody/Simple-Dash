package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Widget fetches the current metrics for one configured widget instance. Instances are built once per config load
// by the widget's Factory, so they may keep state (sessions, sync cursors) between polls.
type Widget interface {
	Fetch(ctx context.Context) ([]WidgetMetric, error)
}

// Intervaler is optional: widgets whose data changes slowly declare a longer default poll interval.
type Intervaler interface {
	Interval() time.Duration
}

// Deps are the shared services a widget may use.
type Deps struct {
	Client *http.Client // TLS policy already chosen for this widget (see insecure / tls_ca_file)
	Log    *slog.Logger
	Sys    *sysCollector
}

// Factory validates a widget's config and builds an instance. Errors must not include URLs or credentials: they are
// shown in the dashboard.
type Factory func(cfg StandaloneWidgetConfig, d Deps) (Widget, error)

var factories = map[string]Factory{}

// RegisterWidget is called from each widget file's init, so adding a widget never touches the core.
func RegisterWidget(typ string, f Factory, aliases ...string) {
	for _, name := range append([]string{typ}, aliases...) {
		if _, dup := factories[name]; dup {
			panic("widget type registered twice: " + name)
		}
		factories[name] = f
	}
}

const (
	defaultWidgetInterval = 10 * time.Second
	minWidgetInterval     = 5 * time.Second
	widgetFetchTimeout    = 5 * time.Second
	maxConcurrentFetches  = 5
)

func intervalFor(impl Widget, cfg StandaloneWidgetConfig) time.Duration {
	if cfg.Interval > 0 {
		return max(cfg.Interval, minWidgetInterval)
	}
	if iv, ok := impl.(Intervaler); ok {
		return max(iv.Interval(), minWidgetInterval)
	}
	return defaultWidgetInterval
}

// MetricThreshold defines a widget's built-in colour thresholds.
type MetricThreshold struct {
	Warning  float64
	Danger   float64
	Inverted bool // true if lower numbers are worse (e.g. download speed)
}

// WidgetMetric is one self-describing value. Threshold and Colour are inputs to resolveTone; only the resolved Tone is
// sent to the browser.
type WidgetMetric struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Value     any    `json:"value"`
	Formatted string `json:"formatted"`
	Unit      string `json:"unit,omitempty"`
	Icon      string `json:"icon,omitempty"`
	Tone      Tone   `json:"tone,omitempty"`

	Threshold *MetricThreshold `json:"-"`
	// Colour lets a widget colour a value itself (e.g. "green" for a gain). A user's labels: colour or thresholds win.
	Colour string `json:"-"`
}

type WidgetStatus string

const (
	WidgetOK    WidgetStatus = "ok"
	WidgetStale WidgetStatus = "stale" // the latest fetch failed; the last good metrics are kept
	WidgetError WidgetStatus = "error" // the widget has never fetched successfully
)

type WidgetResult struct {
	Status    WidgetStatus   `json:"status"`
	Error     string         `json:"error,omitempty"`     // short and safe to show (no URLs or secrets)
	UpdatedAt time.Time      `json:"updated_at,omitzero"` // last successful fetch
	Metrics   []WidgetMetric `json:"metrics"`
}

// buildResult turns one fetch outcome into the result to publish.
func buildResult(cfg StandaloneWidgetConfig, metrics []WidgetMetric, err error, prev WidgetResult, now time.Time) WidgetResult {
	if err == nil {
		applyLabels(cfg, metrics)
		if metrics == nil {
			metrics = []WidgetMetric{}
		}
		return WidgetResult{Status: WidgetOK, UpdatedAt: now, Metrics: metrics}
	}
	msg := userSafeError(err)
	if len(prev.Metrics) > 0 {
		return WidgetResult{Status: WidgetStale, Error: msg, UpdatedAt: prev.UpdatedAt, Metrics: prev.Metrics}
	}
	return WidgetResult{Status: WidgetError, Error: msg, Metrics: []WidgetMetric{}}
}

// applyLabels applies the user's title overrides and resolves every metric's final tone.
func applyLabels(cfg StandaloneWidgetConfig, metrics []WidgetMetric) {
	for i := range metrics {
		m := &metrics[i]
		var lbl *WidgetLabelConfig
		if l, ok := cfg.Labels[m.Key]; ok {
			lbl = &l
			if l.Title != nil {
				m.Label = *l.Title
			}
		}
		m.Tone = resolveTone(m.Value, m.Threshold, m.Colour, lbl)
	}
}

// widgetStore holds the latest result per widget. Each widget's poller is the only writer of its entry.
type widgetStore struct {
	mu      sync.RWMutex
	results map[string]WidgetResult
	sigs    map[string][]byte
}

func newWidgetStore() *widgetStore {
	return &widgetStore{results: map[string]WidgetResult{}, sigs: map[string][]byte{}}
}

func (s *widgetStore) Get(id string) (WidgetResult, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.results[id]
	return r, ok
}

// Set stores r and reports whether it differs from the previous result in anything the dashboard shows. The
// timestamp is left out of the comparison, so an unchanged widget is not re-broadcast every poll.
func (s *widgetStore) Set(id string, r WidgetResult) (changed bool) {
	sig, _ := json.Marshal(struct {
		Status  WidgetStatus
		Error   string
		Metrics []WidgetMetric
	}{r.Status, r.Error, r.Metrics})
	s.mu.Lock()
	defer s.mu.Unlock()
	changed = !bytes.Equal(s.sigs[id], sig)
	s.results[id] = r
	s.sigs[id] = sig
	return changed
}

// Retain drops results for widgets that are no longer configured.
func (s *widgetStore) Retain(keep map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.results {
		if !keep[id] {
			delete(s.results, id)
			delete(s.sigs, id)
		}
	}
}

func (s *widgetStore) Snapshot() map[string]WidgetResult {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]WidgetResult, len(s.results))
	for k, v := range s.results {
		out[k] = v
	}
	return out
}

// formatNumber formats an integer with thousands comma separators (e.g. 185776 -> "185,776").
func formatNumber[T int | int64 | uint | uint64](n T) string {
	val := int64(n)
	sign := ""
	if val < 0 {
		sign = "-"
		val = -val
	}
	in := strconv.FormatInt(val, 10)
	out := make([]byte, 0, len(in)+(len(in)-1)/3)
	offset := len(in) % 3
	if offset == 0 {
		offset = 3
	}
	for i, b := range []byte(in) {
		if i > 0 && (i-offset)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, b)
	}
	return sign + string(out)
}
