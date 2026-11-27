package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func metricsByKey(ms []WidgetMetric) map[string]WidgetMetric {
	out := map[string]WidgetMetric{}
	for _, m := range ms {
		out[m.Key] = m
	}
	return out
}

func TestEveryWidgetTypeIsRegistered(t *testing.T) {
	for _, typ := range []string{"pihole", "proxmox", "portainer", "qbittorrent", "jellyfin", "speedtest",
		"homeassistant", "blocky", "asxdash", "sys_metrics", "system"} {
		if factories[typ] == nil {
			t.Errorf("widget type %q is not registered", typ)
		}
	}
}

func TestFactoriesRejectMissingURL(t *testing.T) {
	for typ := range factories {
		if typ == "sys_metrics" || typ == "system" {
			continue
		}
		_, err := factories[typ](StandaloneWidgetConfig{Type: typ}, Deps{Client: http.DefaultClient})
		if !errors.Is(err, ErrNoURL) {
			t.Errorf("%s: want ErrNoURL at build time, got %v", typ, err)
		}
	}
}

func TestBlockyWidget(t *testing.T) {
	ts := jsonServer(t, map[string]string{"/api/stats": `{"summary":{"queries":1000,"blocked":250}}`})
	w := buildWidget(t, StandaloneWidgetConfig{Type: "blocky", URL: ts.URL}, ts.Client())
	ms, err := w.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := metricsByKey(ms)
	if m["queries"].Formatted != "1,000" || m["blocked"].Formatted != "250" || m["percent"].Formatted != "25.0%" {
		t.Errorf("unexpected metrics: %+v", ms)
	}
}

func asxdashServer(t *testing.T, changeText, changeTrend, pctText, pctTrend string) *httptest.Server {
	t.Helper()
	return jsonServer(t, map[string]string{asxdashSummaryPath: fmt.Sprintf(`{
		"total_value": "123456.789", "day_change": "456.789", "day_change_ratio": "0.003714",
		"display": {
			"total_value": {"text": "$123,456.78", "trend": "neutral"},
			"day_change": {"text": %q, "trend": %q},
			"day_change_percent": {"text": %q, "trend": %q}
		}
	}`, changeText, changeTrend, pctText, pctTrend)})
}

func TestAsxdashWidget(t *testing.T) {
	tests := []struct {
		name                                       string
		changeText, changeTrend, pctText, pctTrend string
		wantFormatted                              string
		wantTone                                   Tone
	}{
		{"gain", "+$456.78", "gain", "+0.37%", "gain", "+$456.78 (+0.37%)", ToneOK},
		{"loss", "-$1,234.56", "loss", "-1.23%", "loss", "-$1,234.56 (-1.23%)", ToneDanger},
		{"flat", "$0.00", "neutral", "0.00%", "neutral", "$0.00 (0.00%)", ToneDefault},
		{"dollar gain too small for the percentage", "+$5.50", "gain", "0.00%", "neutral", "+$5.50 (0.00%)", ToneOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := asxdashServer(t, tt.changeText, tt.changeTrend, tt.pctText, tt.pctTrend)
			cfg := StandaloneWidgetConfig{Type: "asxdash", URL: ts.URL}
			ms, err := buildWidget(t, cfg, ts.Client()).Fetch(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			res := buildResult(cfg, ms, nil, WidgetResult{}, time.Now())
			m := metricsByKey(res.Metrics)
			if m["value"].Formatted != "$123,456.78" || m["value"].Icon != "wallet" {
				t.Errorf("value metric: %+v", m["value"])
			}
			if m["change"].Formatted != tt.wantFormatted || m["change"].Tone != tt.wantTone {
				t.Errorf("change metric: %+v, want %q tone %q", m["change"], tt.wantFormatted, tt.wantTone)
			}
		})
	}
}

func TestAsxdashWidgetURLs(t *testing.T) {
	ts := asxdashServer(t, "+$1.00", "gain", "+0.01%", "gain")
	for _, u := range []string{ts.URL, ts.URL + "/", ts.URL + asxdashSummaryPath} {
		if _, err := buildWidget(t, StandaloneWidgetConfig{Type: "asxdash", URL: u}, ts.Client()).Fetch(context.Background()); err != nil {
			t.Errorf("Fetch(%q): %v", u, err)
		}
	}
	// A URL with its own path is used as given (e.g. behind a reverse proxy), so a wrong path is an error.
	if _, err := buildWidget(t, StandaloneWidgetConfig{Type: "asxdash", URL: ts.URL + "/elsewhere"}, ts.Client()).Fetch(context.Background()); err == nil {
		t.Error("expected an error for a path that is not the summary")
	}
}

func TestPiholeV5(t *testing.T) {
	var gotAuth atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.URL.Query().Get("auth"))
		w.Write([]byte(`{"ads_blocked_today":1234,"ads_percentage_today":12.34,"unique_clients_ever_seen":7}`))
	}))
	defer ts.Close()
	w := buildWidget(t, StandaloneWidgetConfig{Type: "pihole", URL: ts.URL + "/admin/api.php", Auth: map[string]string{"key": "k1"}}, ts.Client())
	ms, err := w.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := metricsByKey(ms)
	if m["blocked"].Formatted != "1,234" || m["percentage"].Formatted != "12.3%" || m["clients"].Formatted != "7" {
		t.Errorf("metrics: %+v", ms)
	}
	if gotAuth.Load() != "k1" {
		t.Errorf("v5 auth query = %v", gotAuth.Load())
	}
}

func TestPiholeV6SessionReuseAndRenewal(t *testing.T) {
	var logins, summaries atomic.Int64
	var currentSID atomic.Value
	currentSID.Store("sid-1")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if r.Method != http.MethodPost || body["password"] != "app-pass" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"session":{"valid":false}}`))
				return
			}
			n := logins.Add(1)
			sid := fmt.Sprintf("sid-%d", n)
			currentSID.Store(sid)
			fmt.Fprintf(w, `{"session":{"valid":true,"sid":%q,"validity":1800}}`, sid)
		case "/api/stats/summary":
			if r.Header.Get("X-FTL-SID") != currentSID.Load() || r.URL.Query().Get("sid") != "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			summaries.Add(1)
			w.Write([]byte(`{"queries":{"total":5000,"blocked":500,"percent_blocked":10},"clients":{"active":3,"total":9}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// The old-style ".../admin" URL is reduced to the base.
	w := buildWidget(t, StandaloneWidgetConfig{Type: "pihole", URL: ts.URL + "/admin", Auth: map[string]string{"key": "app-pass"}}, ts.Client())
	for range 3 {
		ms, err := w.Fetch(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if m := metricsByKey(ms); m["blocked"].Formatted != "500" || m["percentage"].Formatted != "10.0%" || m["clients"].Formatted != "9" {
			t.Fatalf("metrics: %+v", ms)
		}
	}
	if logins.Load() != 1 {
		t.Errorf("logged in %d times for 3 polls, want 1 (session reuse)", logins.Load())
	}

	currentSID.Store("revoked") // server forgets the session: the widget must log in again once
	if _, err := w.Fetch(context.Background()); err != nil {
		t.Fatalf("after revocation: %v", err)
	}
	if logins.Load() != 2 {
		t.Errorf("logins = %d, want 2 after a 401", logins.Load())
	}

	bad := buildWidget(t, StandaloneWidgetConfig{Type: "pihole", URL: ts.URL, Auth: map[string]string{"key": "wrong"}}, ts.Client())
	if _, err := bad.Fetch(context.Background()); !errors.Is(err, errAuthFailed) {
		t.Errorf("wrong password: want errAuthFailed, got %v", err)
	}
}

func TestPiholeOptionsVersion(t *testing.T) {
	var cfg Config
	src := "widgets:\n  - type: pihole\n    url: http://pi.hole/admin/api.php\n    options:\n      version: 7\n"
	if err := yamlUnmarshal(src, &cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := factories["pihole"](cfg.Widgets[0], Deps{Client: http.DefaultClient}); err == nil {
		t.Error("version 7 should be rejected")
	}
}

func TestQbittorrentIncrementalSyncAndLogin(t *testing.T) {
	var fullDownloads atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			r.ParseForm()
			if r.PostForm.Get("username") == "admin" && r.PostForm.Get("password") == "pw" {
				http.SetCookie(w, &http.Cookie{Name: "SID", Value: "s3ss"})
				w.Write([]byte("Ok."))
				return
			}
			w.Write([]byte("Fails."))
			return
		}
		if c, err := r.Cookie("SID"); err != nil || c.Value != "s3ss" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/v2/transfer/info":
			w.Write([]byte(`{"dl_info_speed":2097152,"up_info_speed":512}`))
		case "/api/v2/sync/maindata":
			switch r.URL.Query().Get("rid") {
			case "0":
				fullDownloads.Add(1)
				w.Write([]byte(`{"rid":1,"full_update":true,"torrents":{"a":{"name":"x"},"b":{},"c":{}}}`))
			case "1":
				w.Write([]byte(`{"rid":2,"torrents":{"d":{}},"torrents_removed":["a","b"]}`))
			default:
				w.Write([]byte(`{"rid":3}`))
			}
		}
	}))
	defer ts.Close()

	cfg := StandaloneWidgetConfig{Type: "qbittorrent", URL: ts.URL + "/api/v2/sync/maindata",
		Auth: map[string]string{"username": "admin", "password": "pw"}}
	w := buildWidget(t, cfg, ts.Client())
	wantCounts := []string{"3", "2", "2"}
	for i, want := range wantCounts {
		ms, err := w.Fetch(context.Background())
		if err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
		m := metricsByKey(ms)
		if m["torrents"].Formatted != want {
			t.Errorf("poll %d: torrents = %s, want %s", i, m["torrents"].Formatted, want)
		}
		if m["download"].Formatted != "2.0 MB/s" || m["upload"].Formatted != "0.5 KB/s" {
			t.Errorf("poll %d: speeds %+v", i, ms)
		}
	}
	if fullDownloads.Load() != 1 {
		t.Errorf("full torrent list downloaded %d times, want 1", fullDownloads.Load())
	}

	cfg.Auth["password"] = "nope"
	if _, err := buildWidget(t, cfg, ts.Client()).Fetch(context.Background()); !errors.Is(err, errAuthFailed) {
		t.Errorf("bad password: want errAuthFailed, got %v", err)
	}
}

func TestJellyfinCountsOnlyPlayingSessions(t *testing.T) {
	ts := jsonServer(t, map[string]string{"/Sessions": `[{"NowPlayingItem":{"Name":"x"}},{"NowPlayingItem":null},{}]`})
	ms, err := buildWidget(t, StandaloneWidgetConfig{Type: "jellyfin", URL: ts.URL + "/Sessions"}, ts.Client()).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ms[0].Value != 1 {
		t.Errorf("streams = %v, want 1", ms[0].Value)
	}
}

func TestSpeedtestPollsSlowly(t *testing.T) {
	w := buildWidget(t, StandaloneWidgetConfig{Type: "speedtest", URL: "http://x"}, http.DefaultClient)
	if got := intervalFor(w, StandaloneWidgetConfig{}); got != 5*time.Minute {
		t.Errorf("speedtest default interval = %v", got)
	}
	if got := intervalFor(w, StandaloneWidgetConfig{Interval: time.Second}); got != minWidgetInterval {
		t.Errorf("interval floor not applied: %v", got)
	}
	if got := intervalFor(w, StandaloneWidgetConfig{Interval: 30 * time.Second}); got != 30*time.Second {
		t.Errorf("user interval not applied: %v", got)
	}
}

func TestBuildResultStatuses(t *testing.T) {
	cpu := "Processor"
	empty := ""
	cfg := StandaloneWidgetConfig{Labels: map[string]WidgetLabelConfig{"cpu": {Title: &cpu}, "ram": {Title: &empty}}}
	now := time.Now()

	ok := buildResult(cfg, []WidgetMetric{{Key: "cpu", Label: "CPU"}, {Key: "ram", Label: "RAM"}, {Key: "uptime", Label: "Uptime"}}, nil, WidgetResult{}, now)
	m := metricsByKey(ok.Metrics)
	if ok.Status != WidgetOK || !ok.UpdatedAt.Equal(now) || m["cpu"].Label != "Processor" || m["ram"].Label != "" || m["uptime"].Label != "Uptime" {
		t.Errorf("ok result: %+v", ok)
	}

	stale := buildResult(cfg, nil, &HTTPStatusError{Code: 401}, ok, now.Add(time.Minute))
	if stale.Status != WidgetStale || len(stale.Metrics) != 3 || !stale.UpdatedAt.Equal(now) || !strings.Contains(stale.Error, "401") {
		t.Errorf("stale result: %+v", stale)
	}

	never := buildResult(cfg, nil, context.DeadlineExceeded, WidgetResult{}, now)
	if never.Status != WidgetError || never.Error != "Timed out" || never.Metrics == nil {
		t.Errorf("error result: %+v", never)
	}
	b, _ := json.Marshal(never)
	if strings.Contains(string(b), "updated_at") {
		t.Errorf("a widget that never succeeded should not report updated_at: %s", b)
	}
}

func TestWidgetStoreIgnoresTimestampOnlyChanges(t *testing.T) {
	s := newWidgetStore()
	r := WidgetResult{Status: WidgetOK, UpdatedAt: time.Now(), Metrics: []WidgetMetric{{Key: "a", Formatted: "1"}}}
	if !s.Set("w", r) {
		t.Error("first result should count as a change")
	}
	r.UpdatedAt = r.UpdatedAt.Add(time.Minute)
	if s.Set("w", r) {
		t.Error("a new timestamp alone must not trigger a broadcast")
	}
	r.Metrics = []WidgetMetric{{Key: "a", Formatted: "2"}}
	if !s.Set("w", r) {
		t.Error("a changed value must count as a change")
	}
	s.Retain(map[string]bool{})
	if _, ok := s.Get("w"); ok {
		t.Error("Retain should drop unconfigured widgets")
	}
}

func TestFormatNumber(t *testing.T) {
	for in, want := range map[int]string{0: "0", 5: "5", 455: "455", 1000: "1,000", 185776: "185,776", 1000000: "1,000,000", -12345: "-12,345"} {
		if got := formatNumber(in); got != want {
			t.Errorf("formatNumber(%d) = %q, want %q", in, got, want)
		}
	}
}

// TestWidgetIconsExistInFrontend keeps the icon names the widgets send in step with static/js/icons.js, which resolves
// names by exact lookup.
func TestWidgetIconsExistInFrontend(t *testing.T) {
	js, err := embeddedFiles.ReadFile("static/js/icons.js")
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s+'?([a-z0-9-]+)'?:`).FindAllStringSubmatch(string(js), -1) {
		known[m[1]] = true
	}
	entries, _ := os.ReadDir(".")
	iconRe := regexp.MustCompile(`Icon:\s*"([^"]+)"`)
	checked := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "widget_") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, _ := os.ReadFile(e.Name())
		for _, m := range iconRe.FindAllStringSubmatch(string(src), -1) {
			checked++
			if !known[m[1]] {
				t.Errorf("%s uses icon %q, which static/js/icons.js does not define", e.Name(), m[1])
			}
		}
	}
	if checked < 15 {
		t.Errorf("only found %d icon uses; is the regexp still matching?", checked)
	}
}
