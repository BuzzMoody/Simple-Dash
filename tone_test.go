package main

import "testing"

func fp(f float64) *float64 { return &f }

// These cases mirror the former browser implementation (getMetricColors in widgets.js) branch by branch.
func TestResolveTone(t *testing.T) {
	cpuTh := &MetricThreshold{Warning: 75, Danger: 90}
	inv := &MetricThreshold{Warning: 50, Danger: 20, Inverted: true}
	steps := &WidgetLabelConfig{Default: "primary", Steps: []MetricStep{{150, "secondary"}, {50, "yellow"}, {300, "red"}}}

	tests := []struct {
		name   string
		value  any
		th     *MetricThreshold
		colour string
		lbl    *WidgetLabelConfig
		want   Tone
	}{
		{"no config, no threshold", 5, nil, "", nil, ToneDefault},
		{"built-in ok", 10, cpuTh, "", nil, ToneOK},
		{"built-in zero stays default", 0, cpuTh, "", nil, ToneDefault},
		{"built-in warning", 80, cpuTh, "", nil, ToneWarn},
		{"built-in danger", 95.5, cpuTh, "", nil, ToneDanger},
		{"inverted ok", 100, inv, "", nil, ToneOK},
		{"inverted warning", 40, inv, "", nil, ToneWarn},
		{"inverted danger", 10, inv, "", nil, ToneDanger},
		{"widget colour", "+$5.50", nil, "green", nil, ToneOK},
		{"widget colour beats built-in", 99, cpuTh, "red", nil, ToneDanger},
		{"steps below all fall back to default", 10, nil, "", steps, TonePrimary},
		{"steps unsorted input", 60, nil, "", steps, ToneWarn},
		{"steps middle", 200, nil, "", steps, ToneSecondary},
		{"steps top", 300, nil, "", steps, ToneDanger},
		{"label warning", 60, nil, "", &WidgetLabelConfig{Warning: fp(50), Danger: fp(150), Default: "primary"}, ToneWarn},
		{"label danger", 150, nil, "", &WidgetLabelConfig{Warning: fp(50), Danger: fp(150)}, ToneDanger},
		{"label thresholds not crossed use default", 1, nil, "", &WidgetLabelConfig{Warning: fp(50), Default: "green"}, ToneOK},
		{"label colour", 10, nil, "", &WidgetLabelConfig{Colour: "secondary"}, ToneSecondary},
		{"label colour but built-in alert wins", 95, cpuTh, "", &WidgetLabelConfig{Colour: "primary"}, ToneDanger},
		{"label colour beats widget colour", "1", nil, "red", &WidgetLabelConfig{Colour: "primary"}, TonePrimary},
		{"title-only label falls through", 95, cpuTh, "", &WidgetLabelConfig{Title: new(string)}, ToneDanger},
		{"uptime string uses its leading number, like parseFloat", "3d 4h", nil, "", &WidgetLabelConfig{Colour: "primary"}, TonePrimary},
		{"non-numeric with thresholds ignored", "n/a", cpuTh, "", &WidgetLabelConfig{Warning: fp(1)}, ToneDefault},
		{"string decimal parses like parseFloat", "456.789", nil, "", &WidgetLabelConfig{Warning: fp(400)}, ToneWarn},
		{"unknown colour name", 1, nil, "", &WidgetLabelConfig{Colour: "blue"}, ToneDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveTone(tt.value, tt.th, tt.colour, tt.lbl); got != tt.want {
				t.Errorf("resolveTone(%v) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}
}

func TestNumericValueMatchesParseFloat(t *testing.T) {
	tests := map[string]struct {
		v  float64
		ok bool
	}{
		"12.5": {12.5, true}, "  -3": {-3, true}, "1,234": {1, true}, "3d 4h": {3, true},
		".5x": {0.5, true}, "1e3": {1000, true}, "+$1": {0, false}, "abc": {0, false}, "": {0, false},
	}
	for in, want := range tests {
		v, ok := numericValue(in)
		if v != want.v || ok != want.ok {
			t.Errorf("numericValue(%q) = %v,%v want %v,%v", in, v, ok, want.v, want.ok)
		}
	}
}
