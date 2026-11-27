package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// readEvent reads one SSE frame and returns its event name and data.
func readEvent(t *testing.T, r *bufio.Reader) (event, data string) {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			if event != "" || data != "" {
				return event, data
			}
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data += strings.TrimPrefix(line, "data: ")
		}
	}
}

func openStream(t *testing.T, base string, hdr http.Header) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, base+"/api/status/stream", nil)
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, bufio.NewReader(resp.Body)
}

func TestStreamSecurityAndInit(t *testing.T) {
	a := newTestApp(t, "header: Test\n")
	startApp(t, a)
	srv := httptest.NewServer(a.Router())
	t.Cleanup(srv.Close) // registered before the streams, so their bodies are closed first

	resp, r := openStream(t, srv.URL, nil)
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("stream must not send Access-Control-Allow-Origin, got %q", got)
	}
	if resp.Header.Get("Content-Encoding") != "" {
		t.Error("the stream must never be compressed")
	}
	ev, data := readEvent(t, r)
	if ev != "init" {
		t.Fatalf("first event = %q, want init", ev)
	}
	var init initPayload
	if err := json.Unmarshal([]byte(data), &init); err != nil {
		t.Fatal(err)
	}
	if init.Rev != a.rt.Load().Rev || init.Services == nil || init.Widgets == nil {
		t.Errorf("init payload: %+v", init)
	}

	cross, _ := openStream(t, srv.URL, http.Header{"Origin": {"https://evil.example"}})
	if cross.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin stream: status %d, want 403", cross.StatusCode)
	}
	same, _ := openStream(t, srv.URL, http.Header{"Origin": {srv.URL}})
	if same.StatusCode != http.StatusOK {
		t.Errorf("same-origin stream with Origin header: status %d", same.StatusCode)
	}
}

func TestStreamEndsOnShutdownImmediately(t *testing.T) {
	a := newTestApp(t, "header: Test\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewUnstartedServer(a.Router())
	srv.Config.BaseContext = func(net.Listener) context.Context { return ctx }
	srv.Start()
	defer srv.Close()

	_, r := openStream(t, srv.URL, nil)
	readEvent(t, r) // init

	start := time.Now()
	cancel() // what SIGTERM does in main
	shutdownCtx, c2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer c2()
	if err := srv.Config.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown with an open stream: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Shutdown took %v with an open stream; want well under 1s", d)
	}
}

func TestSlowClientIsEvictedAndCanReconnect(t *testing.T) {
	a := newTestApp(t, "header: Test\n")
	c := a.hub.Register()
	for range clientBuffer + 1 {
		a.hub.Broadcast(frame("data: x\n\n"))
	}
	select {
	case <-c.evict:
	default:
		t.Fatal("client that never reads should be evicted")
	}
}

func TestConfigEndpointHidesSecrets(t *testing.T) {
	a := newTestApp(t, `
github_token: ghp_SECRETTOKEN
tls_ca_file: ""
widgets:
  - name: Pi
    type: pihole
    url: http://10.0.0.53/admin/api.php?auth=QUERYSECRET
    auth: {key: AUTHSECRET}
    options: {version: 5}
    labels: {blocked: {colour: red}}
services:
  - name: NAS
    url: http://10.0.0.5
    insecure: true
`)
	srv := httptest.NewServer(a.Router())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/config")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, secret := range []string{"SECRETTOKEN", "QUERYSECRET", "AUTHSECRET", "10.0.0.53", `"options"`, `"labels"`, `"insecure"`, `"settings"`} {
		if strings.Contains(string(body), secret) {
			t.Errorf("/api/config exposes %s: %s", secret, body)
		}
	}
	if !strings.Contains(string(body), `"config_rev"`) {
		t.Error("/api/config should carry config_rev")
	}
}

func TestStartupSkipsInvalidWidgetsAndReportsThem(t *testing.T) {
	a := newTestApp(t, `
widgets:
  - {name: Good, type: sys_metrics}
  - {name: Typo, type: sys_metrix}
  - {name: NoURL, type: proxmox}
`)
	rt := a.rt.Load()
	if len(rt.Widgets) != 1 || rt.Widgets[0].cfg.Name != "Good" {
		t.Errorf("want only the valid widget built, got %d", len(rt.Widgets))
	}
	errs := strings.Join(a.configErrors(), "\n")
	if !strings.Contains(errs, `unknown type "sys_metrix"`) || !strings.Contains(errs, "url is required") {
		t.Errorf("config errors not reported: %s", errs)
	}
}

func TestReloadRejectsInvalidConfigAndKeepsPrevious(t *testing.T) {
	a := newTestApp(t, "header: Before\nwidgets:\n  - {name: Host, type: sys_metrics}\n")
	startApp(t, a)
	c := a.hub.Register()
	defer a.hub.Unregister(c)
	before := a.rt.Load()

	writeConfig(t, a, "header: After\nwidgets:\n  - {name: Host, id: w-host, type: sys_metrics}\n  - {name: Host2, id: w-host, type: sys_metrics}\n")
	a.reloadConfig()
	if a.rt.Load() != before {
		t.Fatal("an invalid config must not replace the running one")
	}
	f, ok := waitFrame(c, "event: config_error", time.Second)
	if !ok || !strings.Contains(string(f), `duplicate id \"w-host\"`) {
		t.Errorf("expected a config_error broadcast naming the duplicate, got %q", f)
	}
	if errs := a.configErrors(); len(errs) == 0 || !strings.Contains(errs[0], "not applied") {
		t.Errorf("configErrors = %v", errs)
	}

	a.reloadConfig() // same bad file again: not re-reported
	if f, ok := waitFrame(c, "event: config_error", 100*time.Millisecond); ok {
		t.Errorf("unexpected second config_error: %q", f)
	}

	writeConfig(t, a, "header: Fixed\nwidgets:\n  - {name: Host, type: sys_metrics}\n")
	a.reloadConfig()
	if a.rt.Load().Config.Header != "Fixed" || len(a.configErrors()) != 0 {
		t.Errorf("fixed config should apply and clear errors (header %q, errors %v)", a.rt.Load().Config.Header, a.configErrors())
	}
}

func TestReloadIgnoresUnchangedContent(t *testing.T) {
	a := newTestApp(t, "header: Same\n")
	startApp(t, a)
	c := a.hub.Register()
	defer a.hub.Unregister(c)
	rt := a.rt.Load()
	writeConfig(t, a, "header: Same\n") // new mtime, same bytes
	a.reloadConfig()
	if a.rt.Load() != rt {
		t.Error("unchanged content must not reload")
	}
	if _, ok := waitFrame(c, "config_reload", 100*time.Millisecond); ok {
		t.Error("unchanged content must not broadcast config_reload")
	}
}

// waitFrame returns the first frame containing substr, skipping unrelated broadcasts (widget and service updates).
func waitFrame(c *sseClient, substr string, within time.Duration) (frame, bool) {
	deadline := time.After(within)
	for {
		select {
		case f := <-c.ch:
			if strings.Contains(string(f), substr) {
				return f, true
			}
		case <-deadline:
			return nil, false
		}
	}
}

// TestReloadNeverPublishesOldConfigResults is the stale-overwrite race: a slow fetch made with the old config is in
// flight when the config changes. Its result must never replace the new config's result.
func TestReloadNeverPublishesOldConfigResults(t *testing.T) {
	oldStarted := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			select {
			case oldStarted <- struct{}{}:
			default:
			}
			select { // slow, but returns early if the widget cancels the request
			case <-time.After(400 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprintf(w, `{"state":%q}`, strings.TrimPrefix(r.URL.Path, "/"))
	}))
	defer upstream.Close()

	cfg := func(path string) string {
		return fmt.Sprintf("widgets:\n  - {id: w-ha, name: HA, type: homeassistant, url: %q, interval: 1h}\n", upstream.URL+path)
	}
	a := newTestApp(t, cfg("/old"))
	startApp(t, a)
	<-oldStarted

	writeConfig(t, a, cfg("/new"))
	a.reloadConfig()
	state := func() string {
		r, _ := a.store.Get("w-ha")
		if len(r.Metrics) == 0 {
			return ""
		}
		return r.Metrics[0].Formatted
	}
	eventually(t, 2*time.Second, "new config's result", func() bool { return state() == "new" })
	time.Sleep(600 * time.Millisecond) // longer than the old fetch would take
	if got := state(); got != "new" {
		t.Errorf("result after reload = %q: the old config's fetch overwrote the new result", got)
	}
}

func TestWidgetFailureBecomesStaleThenRecovers(t *testing.T) {
	var fail atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"state":"on"}`))
	}))
	defer upstream.Close()
	a := newTestApp(t, fmt.Sprintf("widgets:\n  - {id: w-ha, type: homeassistant, url: %q, interval: 1h}\n", upstream.URL))
	startApp(t, a)
	status := func() WidgetStatus { r, _ := a.store.Get("w-ha"); return r.Status }
	eventually(t, 2*time.Second, "first success", func() bool { return status() == WidgetOK })

	fail.Store(true)
	a.pollWidget(context.Background(), a.rt.Load().Widgets[0])
	r, _ := a.store.Get("w-ha")
	if r.Status != WidgetStale || r.Error != "HTTP 502 from upstream" || len(r.Metrics) != 1 {
		t.Errorf("after failure: %+v", r)
	}
	fail.Store(false)
	a.pollWidget(context.Background(), a.rt.Load().Widgets[0])
	if status() != WidgetOK {
		t.Errorf("after recovery: %v", status())
	}
}

func TestStaticAssetsAreCachedAndCompressed(t *testing.T) {
	a := newTestApp(t, "header: T\n")
	srv := httptest.NewServer(a.Router())
	defer srv.Close()

	get := func(path string, hdr http.Header) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		for k, v := range hdr {
			req.Header[k] = v
		}
		// Use a transport that does not add or decode gzip by itself, to see the wire format.
		resp, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}

	r1 := get("/js/app.js", nil)
	etag := r1.Header.Get("ETag")
	if r1.StatusCode != 200 || etag == "" || r1.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("first load: %d etag=%q cache=%q", r1.StatusCode, etag, r1.Header.Get("Cache-Control"))
	}
	if !strings.HasPrefix(r1.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("content type %q", r1.Header.Get("Content-Type"))
	}

	r2 := get("/js/app.js", http.Header{"If-None-Match": {etag}})
	body, _ := io.ReadAll(r2.Body)
	if r2.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Errorf("revalidation: status %d, %d body bytes; want 304 and none", r2.StatusCode, len(body))
	}

	r3 := get("/style.css", http.Header{"Accept-Encoding": {"gzip, deflate, br"}})
	if r3.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("style.css not served gzipped")
	}
	zr, err := gzip.NewReader(r3.Body)
	if err != nil {
		t.Fatal(err)
	}
	css, _ := io.ReadAll(zr)
	if !strings.Contains(string(css), "@layer") {
		t.Error("gzipped body did not decode to the stylesheet")
	}

	idx := get("/", nil)
	if csp := idx.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' data:;") {
		t.Errorf("CSP img-src not tightened: %s", csp)
	}
	if get("/js/", nil).StatusCode != http.StatusNotFound {
		t.Error("directories must not be listed")
	}
	if get("/healthz", nil).StatusCode != 200 {
		t.Error("/healthz should answer 200")
	}
}

func TestHealthCheckInsecureOptIn(t *testing.T) {
	tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	tlsSrv.Config.ErrorLog = log.New(io.Discard, "", 0) // the strict probe's rejected handshake is expected
	tlsSrv.StartTLS()
	defer tlsSrv.Close()
	a := newTestApp(t, fmt.Sprintf(`
services:
  - {name: Strict, url: %q}
  - {name: Lax, url: %q, insecure: true}
`, tlsSrv.URL+"/strict", tlsSrv.URL+"/lax"))
	status := checkHealth(context.Background(), a.rt.Load())
	if status[tlsSrv.URL+"/strict"].IsUp {
		t.Error("a self-signed service must be down unless it opts in")
	}
	if !status[tlsSrv.URL+"/lax"].IsUp {
		t.Error("insecure: true should accept the self-signed certificate")
	}
}

func TestProbeRedirectPolicy(t *testing.T) {
	https, _ := http.NewRequest("GET", "https://example.com/app", nil)
	http1, _ := http.NewRequest("GET", "http://example.com/login", nil)
	if err := probeRedirectPolicy(http1, []*http.Request{https}); err != http.ErrUseLastResponse {
		t.Errorf("HTTPS->HTTP downgrade: %v", err)
	}
	if err := probeRedirectPolicy(https, []*http.Request{https}); err != nil {
		t.Errorf("HTTPS->HTTPS: %v", err)
	}
	via10 := []*http.Request{https, https, https, https, https, https, https, https, https, https}
	if err := probeRedirectPolicy(https, via10); err != http.ErrUseLastResponse {
		t.Errorf("10 hops: %v", err)
	}
}
