package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

func init() { RegisterWidget("blocky", newBlocky) }

type blockyWidget struct {
	client *http.Client
	url    string
}

func newBlocky(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	u := cfg.URL
	if !strings.HasSuffix(u, "/api/stats") {
		u = strings.TrimRight(u, "/") + "/api/stats"
	}
	return &blockyWidget{client: d.Client, url: u}, nil
}

type blockyStats struct {
	Summary struct {
		Queries int `json:"queries"`
		Blocked int `json:"blocked"`
	} `json:"summary"`
}

func (w *blockyWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	data, err := fetchJSON[blockyStats](ctx, w.client, w.url, nil)
	if err != nil {
		return nil, err
	}
	percentage := 0.0
	if data.Summary.Queries > 0 {
		percentage = float64(data.Summary.Blocked) / float64(data.Summary.Queries) * 100
	}
	return []WidgetMetric{
		{Key: "queries", Label: "Queries", Value: data.Summary.Queries, Formatted: formatNumber(data.Summary.Queries), Icon: "help-circle"},
		// One figure for blocking: the count with the share of all queries after it, e.g. "250 (25.0%)".
		{Key: "blocked", Label: "Blocked", Value: data.Summary.Blocked, Formatted: fmt.Sprintf("%s (%.1f%%)", formatNumber(data.Summary.Blocked), percentage), Icon: "shield"},
	}, nil
}
