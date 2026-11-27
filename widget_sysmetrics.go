package main

import (
	"context"
	"errors"
	"fmt"
)

func init() { RegisterWidget("sys_metrics", newSysMetrics, "system") }

type sysMetricsWidget struct{ sys *sysCollector }

func newSysMetrics(_ StandaloneWidgetConfig, d Deps) (Widget, error) {
	if d.Sys == nil {
		return nil, errors.New("host metrics are unavailable")
	}
	return &sysMetricsWidget{sys: d.Sys}, nil
}

func (w *sysMetricsWidget) Fetch(ctx context.Context) ([]WidgetMetric, error) {
	m, err := w.sys.Read(ctx)
	if err != nil {
		return nil, err
	}
	return []WidgetMetric{
		{Key: "cpu", Label: "CPU", Value: m.CPU, Formatted: fmt.Sprintf("%d%%", m.CPU), Unit: "%", Icon: "cpu",
			Threshold: &MetricThreshold{Warning: 75, Danger: 90}},
		{Key: "ram", Label: "RAM", Value: m.RAM, Formatted: fmt.Sprintf("%d%%", m.RAM), Unit: "%", Icon: "ram",
			Threshold: &MetricThreshold{Warning: 80, Danger: 95}},
		{Key: "uptime", Label: "Uptime", Value: m.Uptime, Formatted: m.Uptime, Icon: "clock"},
	}, nil
}
