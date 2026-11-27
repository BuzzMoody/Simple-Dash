package main

import (
	"context"
	"net/http"
)

func init() { RegisterWidget("portainer", newPortainer) }

type portainerWidget struct {
	client *http.Client
	url    string
	hdr    http.Header
}

func newPortainer(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	hdr := http.Header{}
	if key := cfg.Auth["key"]; key != "" {
		hdr.Set("X-API-Key", key)
	}
	return &portainerWidget{client: d.Client, url: cfg.URL, hdr: hdr}, nil
}

type portainerContainer struct {
	State string `json:"State"`
}

func (w *portainerWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	containers, err := fetchJSON[[]portainerContainer](ctx, w.client, w.url, w.hdr)
	if err != nil {
		return nil, err
	}
	running, stopped := 0, 0
	for _, c := range containers {
		if c.State == "running" {
			running++
		} else {
			stopped++
		}
	}
	return []WidgetMetric{
		{Key: "running", Label: "Running", Value: running, Formatted: formatNumber(running), Icon: "activity"},
		{Key: "stopped", Label: "Stopped", Value: stopped, Formatted: formatNumber(stopped), Icon: "stop-circle",
			Threshold: &MetricThreshold{Warning: 1, Danger: 5}},
	}, nil
}
