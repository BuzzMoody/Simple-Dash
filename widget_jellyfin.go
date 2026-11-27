package main

import (
	"context"
	"encoding/json"
	"net/http"
)

func init() { RegisterWidget("jellyfin", newJellyfin) }

type jellyfinWidget struct {
	client *http.Client
	url    string
	hdr    http.Header
}

func newJellyfin(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	hdr := http.Header{}
	if key := cfg.Auth["key"]; key != "" {
		hdr.Set("X-MediaBrowser-Token", key)
	}
	return &jellyfinWidget{client: d.Client, url: cfg.URL, hdr: hdr}, nil
}

// jellyfinSession decodes only what is counted; a null NowPlayingItem decodes to a nil pointer.
type jellyfinSession struct {
	NowPlayingItem *json.RawMessage `json:"NowPlayingItem"`
}

func (w *jellyfinWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	sessions, err := fetchJSON[[]jellyfinSession](ctx, w.client, w.url, w.hdr)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, s := range sessions {
		if s.NowPlayingItem != nil {
			active++
		}
	}
	return []WidgetMetric{{Key: "streams", Label: "Active Streams", Value: active, Formatted: formatNumber(active), Icon: "play"}}, nil
}
