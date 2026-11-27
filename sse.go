package main

import (
	"net/http"
	"net/url"
	"time"
)

const pingInterval = 15 * time.Second

type initPayload struct {
	Services map[string]ServiceStatus `json:"services"`
	Widgets  map[string]WidgetResult  `json:"widgets"`
	Rev      string                   `json:"config_rev"`
}

// sameOrigin rejects cross-site streams. Browsers send Origin on cross-origin EventSource requests (not on same-origin
// GETs), so a present Origin must name this host.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return u.Host == r.Host || (r.Header.Get("X-Forwarded-Host") != "" && u.Host == r.Header.Get("X-Forwarded-Host"))
}

func (a *App) handleStream(w http.ResponseWriter, r *http.Request) {
	// No Access-Control-Allow-Origin: other websites must not be able to read service status or widget metrics.
	if !sameOrigin(r) {
		http.Error(w, "cross-origin streams are not allowed", http.StatusForbidden)
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")

	// Subscribe before taking the snapshot, so no update can fall between the two (at worst one arrives twice).
	c := a.hub.Register()
	defer a.hub.Unregister(c)

	rt := a.rt.Load()
	init := encodeFrame("init", mustJSON(initPayload{
		Services: *a.services.Load(),
		Widgets:  a.store.Snapshot(),
		Rev:      rt.Rev,
	}))
	if _, err := w.Write(retryFrame); err != nil {
		return
	}
	if _, err := w.Write(init); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return // streaming unsupported by this ResponseWriter
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		var f frame
		select {
		case f = <-c.ch:
		case <-ping.C:
			f = pingFrame
		case <-c.evict:
			return // fell behind: the browser reconnects and gets a fresh init
		case <-r.Context().Done():
			return
		}
		if _, err := w.Write(f); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
