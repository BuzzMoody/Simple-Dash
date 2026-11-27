package main

import (
	"context"
	"fmt"
	"net/http"
)

func init() { RegisterWidget("homeassistant", newHomeAssistant) }

type homeAssistantWidget struct {
	client *http.Client
	url    string
	hdr    http.Header
}

func newHomeAssistant(cfg StandaloneWidgetConfig, d Deps) (Widget, error) {
	if cfg.URL == "" {
		return nil, ErrNoURL
	}
	hdr := http.Header{"Accept": {"application/json"}}
	if key := cfg.Auth["key"]; key != "" {
		hdr.Set("Authorization", "Bearer "+key)
	}
	return &homeAssistantWidget{client: d.Client, url: cfg.URL, hdr: hdr}, nil
}

type homeAssistantState struct {
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
}

func (w *homeAssistantWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	state, err := fetchJSON[homeAssistantState](ctx, w.client, w.url, w.hdr)
	if err != nil {
		return nil, err
	}
	formatted := state.State
	if u, ok := state.Attributes["unit_of_measurement"]; ok && u != nil {
		formatted = fmt.Sprintf("%s %v", state.State, u)
	}
	return []WidgetMetric{{Key: "state", Label: "State", Value: state.State, Formatted: formatted, Icon: "layers"}}, nil
}
