package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

func init() { RegisterWidget("pihole", newPihole) }

// piholeOptions are the widget's typed options (the options: block).
type piholeOptions struct {
	// Version forces the API: 5 (admin/api.php) or 6 (REST /api). Zero picks it from the URL: a URL ending in
	// api.php is v5, anything else is v6.
	Version int `yaml:"version"`
}

// piholeWidget supports Pi-hole v5's admin/api.php and v6's REST API. On v6 it logs in once and reuses the session
// until it expires, so it doesn't exhaust Pi-hole's session slots.
type piholeWidget struct {
	client *http.Client
	legacy bool
	url    string // v5: full api.php URL including ?auth=; v6: base URL (scheme://host[/prefix])
	key    string

	mu        sync.Mutex
	sid       string
	sidExpiry time.Time
}

func newPihole(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	var opts piholeOptions
	if !cfg.Options.IsZero() {
		if err := cfg.Options.Decode(&opts); err != nil {
			return nil, errors.New("options: version must be 5 or 6")
		}
	}
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" {
		return nil, errors.New("url is not a valid absolute URL")
	}
	legacy := strings.HasSuffix(u.Path, "api.php")
	switch opts.Version {
	case 0:
	case 5:
		legacy = true
	case 6:
		legacy = false
	default:
		return nil, errors.New("options: version must be 5 or 6")
	}

	w := &piholeWidget{client: d.Client, legacy: legacy, key: cfg.Auth["key"]}
	if legacy {
		q := u.Query()
		if !q.Has("summaryRaw") && !q.Has("summary") {
			q.Set("summaryRaw", "")
		}
		if w.key != "" {
			q.Set("auth", w.key) // v5 only accepts the token in the query; fetch errors redact it
		}
		u.RawQuery = q.Encode()
		w.url = u.String()
	} else {
		// Accept http://pi.hole, http://pi.hole/admin or http://pi.hole/api/... and reduce them to the base.
		p := u.Path
		for _, marker := range []string{"/admin", "/api"} {
			if i := strings.Index(p, marker); i >= 0 {
				p = p[:i]
			}
		}
		u.Path, u.RawQuery = strings.TrimRight(p, "/"), ""
		w.url = u.String()
	}
	return w, nil
}

func (p *piholeWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	if p.legacy {
		return p.fetchV5(ctx)
	}
	return p.fetchV6(ctx)
}

type piholeV5Summary struct {
	AdsBlockedToday int     `json:"ads_blocked_today"`
	AdsPercentage   float64 `json:"ads_percentage_today"`
	UniqueClients   int     `json:"unique_clients_ever_seen"`
}

func (p *piholeWidget) fetchV5(ctx context.Context) ([]WidgetMetric, error) {
	data, err := fetchJSON[piholeV5Summary](ctx, p.client, p.url, nil)
	if err != nil {
		return nil, err
	}
	return piholeMetrics(data.AdsBlockedToday, data.AdsPercentage, data.UniqueClients), nil
}

type piholeV6Summary struct {
	Queries struct {
		Total          int     `json:"total"`
		Blocked        int     `json:"blocked"`
		PercentBlocked float64 `json:"percent_blocked"`
	} `json:"queries"`
	Clients struct {
		Active int `json:"active"`
		Total  int `json:"total"`
	} `json:"clients"`
}

func (p *piholeWidget) fetchV6(ctx context.Context) ([]WidgetMetric, error) {
	body, err := p.getV6(ctx, "/api/stats/summary")
	var se *HTTPStatusError
	if errors.As(err, &se) && se.Code == http.StatusUnauthorized && p.key != "" {
		p.dropSession() // expired or revoked: log in again once
		body, err = p.getV6(ctx, "/api/stats/summary")
	}
	if err != nil {
		return nil, err
	}
	data, err := decodeJSON[piholeV6Summary](body)
	if err != nil {
		return nil, err
	}
	return piholeMetrics(data.Queries.Blocked, data.Queries.PercentBlocked, data.Clients.Total), nil
}

func (p *piholeWidget) getV6(ctx context.Context, path string) ([]byte, error) {
	hdr := http.Header{"Accept": {"application/json"}}
	if p.key != "" {
		sid, err := p.session(ctx)
		if err != nil {
			return nil, err
		}
		hdr.Set("X-FTL-SID", sid) // a header, not the URL, so the session never reaches a log line
	}
	return fetchBody(ctx, p.client, p.url+path, hdr)
}

// session returns a valid session ID, logging in when there is none or it is about to expire.
func (p *piholeWidget) session(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sid != "" && time.Now().Before(p.sidExpiry) {
		return p.sid, nil
	}
	payload, _ := json.Marshal(map[string]string{"password": p.key})
	req, err := newRequest(ctx, http.MethodPost, p.url+"/api/auth", bytes.NewReader(payload),
		http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}})
	if err != nil {
		return "", err
	}
	body, _, err := do(p.client, req)
	var se *HTTPStatusError
	if errors.As(err, &se) && se.Code == http.StatusUnauthorized {
		return "", fmt.Errorf("pihole: %w", errAuthFailed)
	}
	if err != nil {
		return "", err
	}
	auth, err := decodeJSON[struct {
		Session struct {
			Valid    bool   `json:"valid"`
			SID      string `json:"sid"`
			Validity int    `json:"validity"` // seconds
		} `json:"session"`
	}](body)
	if err != nil {
		return "", err
	}
	if !auth.Session.Valid || auth.Session.SID == "" {
		return "", fmt.Errorf("pihole: %w", errAuthFailed)
	}
	p.sid = auth.Session.SID
	// Renew a little early so a poll never races the expiry.
	p.sidExpiry = time.Now().Add(time.Duration(max(auth.Session.Validity-30, 30)) * time.Second)
	return p.sid, nil
}

func (p *piholeWidget) dropSession() {
	p.mu.Lock()
	p.sid = ""
	p.mu.Unlock()
}

func piholeMetrics(blocked int, percent float64, clients int) []WidgetMetric {
	return []WidgetMetric{
		{Key: "blocked", Label: "Blocked", Value: blocked, Formatted: formatNumber(blocked), Icon: "shield"},
		{Key: "percentage", Label: "Percentage", Value: percent, Formatted: fmt.Sprintf("%.1f%%", percent), Unit: "%", Icon: "percent"},
		{Key: "clients", Label: "Clients", Value: clients, Formatted: formatNumber(clients), Icon: "users"},
	}
}
