package main

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

func init() { RegisterWidget("speedtest", newSpeedtest) }

type speedtestWidget struct {
	client *http.Client
	url    string
	hdr    http.Header
}

func newSpeedtest(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	hdr := http.Header{"Accept": {"application/json"}}
	if key := cfg.Auth["key"]; key != "" {
		hdr.Set("Authorization", "Bearer "+key)
	}
	return &speedtestWidget{client: d.Client, url: cfg.URL, hdr: hdr}, nil
}

// Interval: speed tests run every hour or so; polling every 10s only re-reads the same result.
func (w *speedtestWidget) Interval() time.Duration { return 5 * time.Minute }

type speedtestResult struct {
	Data struct {
		Ping     float64 `json:"ping"`
		Download float64 `json:"download"`
		Upload   float64 `json:"upload"`
	} `json:"data"`
}

func (w *speedtestWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	r, err := fetchJSON[speedtestResult](ctx, w.client, w.url, w.hdr)
	if err != nil {
		return nil, err
	}
	return []WidgetMetric{
		{Key: "ping", Label: "Ping", Value: r.Data.Ping, Formatted: fmt.Sprintf("%.0f ms", r.Data.Ping), Unit: "ms", Icon: "activity",
			Threshold: &MetricThreshold{Warning: 50, Danger: 100}},
		{Key: "download", Label: "Down", Value: r.Data.Download, Formatted: fmt.Sprintf("%.0f Mbps", r.Data.Download), Unit: "Mbps", Icon: "download"},
		{Key: "upload", Label: "Up", Value: r.Data.Upload, Formatted: fmt.Sprintf("%.0f Mbps", r.Data.Upload), Unit: "Mbps", Icon: "upload"},
	}, nil
}
