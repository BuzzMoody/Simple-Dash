package main

import (
	"context"
	"fmt"
	"net/http"
)

func init() { RegisterWidget("proxmox", newProxmox) }

type proxmoxWidget struct {
	client *http.Client
	url    string
	hdr    http.Header
}

func newProxmox(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	hdr := http.Header{}
	if key := cfg.Auth["key"]; key != "" {
		hdr.Set("Authorization", "PVEAPIToken="+key)
	}
	return &proxmoxWidget{client: d.Client, url: cfg.URL, hdr: hdr}, nil
}

type proxmoxStatus struct {
	Data struct {
		CPU    float64 `json:"cpu"`
		MaxCPU float64 `json:"maxcpu"`
		Mem    float64 `json:"mem"`
		MaxMem float64 `json:"maxmem"`
	} `json:"data"`
}

func (w *proxmoxWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	result, err := fetchJSON[proxmoxStatus](ctx, w.client, w.url, w.hdr)
	if err != nil {
		return nil, err
	}
	cpu, ram := 0.0, 0.0
	if result.Data.MaxCPU > 0 {
		cpu = result.Data.CPU * 100 // already a 0..1 fraction of all cores
	}
	if result.Data.MaxMem > 0 {
		ram = result.Data.Mem / result.Data.MaxMem * 100
	}
	return []WidgetMetric{
		{Key: "cpu", Label: "CPU", Value: cpu, Formatted: fmt.Sprintf("%.1f%%", cpu), Unit: "%", Icon: "cpu",
			Threshold: &MetricThreshold{Warning: 75, Danger: 90}},
		{Key: "ram", Label: "RAM", Value: ram, Formatted: fmt.Sprintf("%.1f%%", ram), Unit: "%", Icon: "ram",
			Threshold: &MetricThreshold{Warning: 80, Danger: 95}},
	}, nil
}
