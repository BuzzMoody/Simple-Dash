package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Runtime is everything derived from one config file: the config itself, the built widget instances and the HTTP
// clients. It is swapped atomically as a whole on reload.
type Runtime struct {
	Config  *Config
	Rev     string
	Widgets []*widgetInstance
	Errors  []string // problems found at startup; the affected widgets were skipped
	clients *clientSet
}

type widgetInstance struct {
	cfg   StandaloneWidgetConfig
	impl  Widget
	every time.Duration
}

// App owns all state. Nothing lives in package globals, so tests can run several Apps side by side.
type App struct {
	configPath string
	log        *slog.Logger
	hub        *ClientHub
	sys        *sysCollector
	assets     *assetSet

	rt           atomic.Pointer[Runtime]
	services     atomic.Pointer[map[string]ServiceStatus]
	store        *widgetStore
	releases     atomic.Pointer[[]byte]
	reloadErrors atomic.Pointer[[]string] // why the newest config.yaml was not applied, if it wasn't

	reloadMu     sync.Mutex
	rejectedRev  string // guarded by reloadMu
	rootCtx      context.Context
	health       *Poller
	releasesPoll *Poller

	widgetsMu sync.Mutex
	widgetGen *widgetGeneration
	fetchSem  chan struct{}

	lastServicesJSON []byte // owned by the health poller goroutine
	releasesClient   *http.Client
	releasesURL      string
	releasesCache    string
}

type widgetGeneration struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewApp(configPath string, log *slog.Logger) (*App, error) {
	assets, err := loadAssets()
	if err != nil {
		return nil, fmt.Errorf("load embedded assets: %w", err)
	}
	a := &App{
		configPath:     configPath,
		log:            log,
		hub:            newClientHub(),
		sys:            newSysCollector(),
		assets:         assets,
		store:          newWidgetStore(),
		fetchSem:       make(chan struct{}, maxConcurrentFetches),
		releasesClient: &http.Client{Timeout: releasesTimeout},
		releasesURL:    "https://api.github.com/repos/BuzzMoody/Simple-Dash/releases",
		releasesCache:  filepath.Join(filepath.Dir(configPath), ".cache", "releases.json"),
	}
	cfg, raw, err := loadConfigFile(configPath)
	if err != nil {
		return nil, err
	}
	// At startup there is no previous config to fall back on, so invalid widgets are skipped and reported in the
	// dashboard rather than refusing to start.
	rt, err := buildRuntime(cfg, configRev(raw), a.deps(), true)
	if err != nil {
		return nil, err
	}
	for _, msg := range rt.Errors {
		log.Warn("config problem", "detail", msg)
	}
	a.rt.Store(rt)
	empty := map[string]ServiceStatus{}
	a.services.Store(&empty)
	return a, nil
}

func (a *App) deps() Deps { return Deps{Log: a.log, Sys: a.sys} }

// buildRuntime validates cfg and builds its widget instances. In lenient mode broken widgets are skipped and listed in
// Runtime.Errors; otherwise any problem rejects the whole config.
func buildRuntime(cfg *Config, rev string, base Deps, lenient bool) (*Runtime, error) {
	rt := &Runtime{Config: cfg, Rev: rev}
	var errs []error

	clients, err := newClientSet(cfg.TLSCAFile)
	if err != nil {
		if !lenient {
			return nil, err
		}
		errs = append(errs, err)
		clients, _ = newClientSet("")
	}
	rt.clients = clients

	bad := map[int]bool{}
	for _, p := range cfg.problems() {
		errs = append(errs, p.err)
		bad[p.widget] = true
	}
	for i, wc := range cfg.Widgets {
		if bad[i] {
			continue
		}
		d := base
		d.Client = clients.fetchFor(wc.Insecure)
		impl, err := factories[wc.Type](wc, d)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", widgetLabel(i, wc), err))
			continue
		}
		rt.Widgets = append(rt.Widgets, &widgetInstance{cfg: wc, impl: impl, every: intervalFor(impl, wc)})
	}

	if len(errs) > 0 && !lenient {
		clients.closeIdle()
		return nil, errors.Join(errs...)
	}
	for _, e := range errs {
		rt.Errors = append(rt.Errors, e.Error())
	}
	return rt, nil
}

// Start launches every background loop. They all stop when ctx is cancelled; wg tracks them.
func (a *App) Start(ctx context.Context, wg *sync.WaitGroup) {
	a.rootCtx = ctx
	if err := a.sys.Prime(); err != nil {
		a.log.Debug("cpu sampler not primed", "err", err)
	}

	a.health = NewPoller(healthCheckInterval, a.runHealth)
	a.health.Start(ctx, wg)

	a.releasesPoll = NewPoller(time.Hour, a.refreshReleases)
	a.releasesPoll.Start(ctx, wg)

	a.restartWidgets(a.rt.Load())
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-ctx.Done()
		a.stopWidgets()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.watchConfig(ctx)
	}()
}

// reloadConfig applies config.yaml if its content changed and it is valid. A bad file leaves the previous config
// running and is reported to the dashboard.
func (a *App) reloadConfig() {
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()

	cfg, raw, err := loadConfigFile(a.configPath)
	if raw == nil {
		a.log.Error("config reload: cannot read file", "err", err)
		return
	}
	rev := configRev(raw)
	if cur := a.rt.Load(); cur != nil && cur.Rev == rev {
		a.clearReloadErrors()
		return // content unchanged (mtime-only change, or a duplicate event)
	}
	if rev == a.rejectedRev {
		return // already reported
	}
	if err != nil {
		a.rejectReload(rev, []string{"config.yaml could not be parsed – see the server log for the line"}, err)
		return
	}
	rt, err := buildRuntime(cfg, rev, a.deps(), false)
	if err != nil {
		a.rejectReload(rev, splitErrors(err), err)
		return
	}

	a.rejectedRev = ""
	a.reloadErrors.Store(nil)
	old := a.rt.Swap(rt)
	a.log.Info("config reloaded", "rev", rev, "widgets", len(rt.Widgets))
	a.hub.Broadcast(encodeFrame("config_reload", mustJSON(map[string]string{"config_rev": rev})))
	a.restartWidgets(rt)
	if a.health != nil {
		a.health.Kick()
	}
	if old != nil {
		old.clients.closeIdle()
	}
}

func (a *App) clearReloadErrors() {
	if a.rejectedRev != "" {
		a.rejectedRev = ""
		a.reloadErrors.Store(nil)
		a.hub.Broadcast(encodeFrame("config_error", mustJSON(map[string][]string{"errors": {}})))
	}
}

func (a *App) rejectReload(rev string, msgs []string, err error) {
	a.rejectedRev = rev
	a.reloadErrors.Store(&msgs)
	a.log.Error("config reload rejected; keeping the previous config", "err", err)
	a.hub.Broadcast(encodeFrame("config_error", mustJSON(map[string][]string{"errors": msgs})))
}

func splitErrors(err error) []string {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []string
		for _, e := range j.Unwrap() {
			out = append(out, splitErrors(e)...)
		}
		return out
	}
	return []string{err.Error()}
}

// configErrors lists everything the dashboard should warn about.
func (a *App) configErrors() []string {
	var out []string
	if p := a.reloadErrors.Load(); p != nil && len(*p) > 0 {
		out = append(out, "config.yaml was not applied:")
		out = append(out, *p...)
	}
	if rt := a.rt.Load(); rt != nil {
		out = append(out, rt.Errors...)
	}
	return out
}

// restartWidgets replaces the running widget pollers with rt's. The old generation is fully stopped before the new
// one starts, so a fetch made with the old config can never overwrite a result made with the new one.
func (a *App) restartWidgets(rt *Runtime) {
	a.widgetsMu.Lock()
	defer a.widgetsMu.Unlock()
	if a.rootCtx == nil {
		return // not started yet
	}
	a.stopWidgetsLocked()

	keep := make(map[string]bool, len(rt.Widgets))
	for _, w := range rt.Widgets {
		keep[w.cfg.ID] = true
	}
	a.store.Retain(keep)

	ctx, cancel := context.WithCancel(a.rootCtx)
	g := &widgetGeneration{cancel: cancel}
	for _, inst := range rt.Widgets {
		NewPoller(inst.every, func(ctx context.Context) { a.pollWidget(ctx, inst) }).Start(ctx, &g.wg)
	}
	a.widgetGen = g
}

func (a *App) stopWidgets() {
	a.widgetsMu.Lock()
	defer a.widgetsMu.Unlock()
	a.stopWidgetsLocked()
}

func (a *App) stopWidgetsLocked() {
	if g := a.widgetGen; g != nil {
		g.cancel()
		g.wg.Wait()
		a.widgetGen = nil
	}
}

func (a *App) pollWidget(ctx context.Context, inst *widgetInstance) {
	select {
	case a.fetchSem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	fctx, cancel := context.WithTimeout(ctx, widgetFetchTimeout)
	metrics, err := inst.impl.Fetch(fctx)
	cancel()
	<-a.fetchSem
	if ctx.Err() != nil {
		return // shutting down, or replaced by a reload: this result belongs to an old generation
	}

	id := inst.cfg.ID
	prev, _ := a.store.Get(id)
	res := buildResult(inst.cfg, metrics, err, prev, time.Now())
	switch {
	case err != nil && res.Error != prev.Error:
		a.log.Warn("widget fetch failed", "widget", id, "type", inst.cfg.Type, "err", err)
	case err == nil && prev.Status != "" && prev.Status != WidgetOK:
		a.log.Info("widget recovered", "widget", id, "type", inst.cfg.Type)
	}
	if a.store.Set(id, res) {
		a.hub.Broadcast(encodeFrame("widget", mustJSON(struct {
			ID     string       `json:"id"`
			Result WidgetResult `json:"result"`
		}{id, res})))
	}
}

func (a *App) runHealth(ctx context.Context) {
	rt := a.rt.Load()
	status := checkHealth(ctx, rt)
	if ctx.Err() != nil {
		return
	}
	a.services.Store(&status)
	data := mustJSON(status)
	if bytes.Equal(data, a.lastServicesJSON) {
		return
	}
	a.lastServicesJSON = data
	a.hub.Broadcast(encodeFrame("services", data))
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only called with types that always marshal
	}
	return b
}
