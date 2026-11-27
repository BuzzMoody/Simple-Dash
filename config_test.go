package main

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestApplyDefaults(t *testing.T) {
	cfg := &Config{Widgets: []StandaloneWidgetConfig{{Name: "Test Widget", Type: "sys_metrics"}, {Type: "pihole"}}}
	applyDefaults(cfg)
	if cfg.Header != "Simple Dash" || cfg.Description != "A simple homelab dashboard" {
		t.Errorf("defaults not applied: %q / %q", cfg.Header, cfg.Description)
	}
	if cfg.NewTabs == nil || !*cfg.NewTabs {
		t.Error("NewTabs should default to true")
	}
	if cfg.Widgets[0].ID != "w-test-widget" || cfg.Widgets[1].ID != "w-pihole" {
		t.Errorf("unexpected IDs: %q, %q", cfg.Widgets[0].ID, cfg.Widgets[1].ID)
	}
}

func TestApplyDefaultsGeneratesUniqueIDs(t *testing.T) {
	cfg := &Config{Widgets: []StandaloneWidgetConfig{
		{Name: "Proxmox", Type: "proxmox"},
		{Name: "Proxmox", Type: "proxmox"},
		{Type: "proxmox"},                        // unnamed: also w-proxmox
		{ID: "w-proxmox-4", Type: "sys_metrics"}, // explicit ID is reserved before generation
		{Type: "proxmox"},
	}}
	applyDefaults(cfg)
	want := []string{"w-proxmox", "w-proxmox-2", "w-proxmox-3", "w-proxmox-4", "w-proxmox-5"}
	for i, w := range cfg.Widgets {
		if w.ID != want[i] {
			t.Errorf("widget %d: id %q, want %q", i, w.ID, want[i])
		}
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("generated IDs should validate: %v", err)
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	cfg := &Config{Widgets: []StandaloneWidgetConfig{
		{ID: "a", Type: "sys_metrics"},
		{ID: "a", Type: "sys_metrics"},
		{ID: "b", Type: "nope"},
		{ID: "c"},
		{ID: "d", Type: "sys_metrics", Interval: 30}, // "interval: 30" decodes to 30ns: a missing unit
		{ID: "e", Type: "sys_metrics", Link: "javascript:alert(1)"},
		{ID: "f", Type: "sys_metrics", Link: "https://proxmox.lan:8006"}, // valid
	}}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation errors")
	}
	for _, want := range []string{`duplicate id "a"`, `unknown type "nope"`, "type is required", "interval must be a duration", `"e": link must be`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), `"f"`) {
		t.Errorf("a valid https link was rejected:\n%v", err)
	}
}

func TestWidgetLabelConfig(t *testing.T) {
	yamlData := `
widgets:
  - name: "qBittorrent"
    type: "qbittorrent"
    labels:
      download: "Download"
      upload: null
      torrents:
        title: null
        colour: "primary"
      ratio:
        color: "secondary"
      latency:
        colour:
          default: "primary"
          warning: 50
          danger: 150
      ping:
        colour:
          default: "primary"
          50: "yellow"
          150: "secondary"
          300: "red"
      custom_steps:
        steps:
          - value: 10
            color: "secondary"
          - value: 50
            colour: "red"
  - name: "Aliased Metrics"
    type: "pihole"
    interval: 45s
    metrics:
      queries: "DNS Queries"
      blocked: null
`
	var cfg struct {
		Widgets []StandaloneWidgetConfig `yaml:"widgets"`
	}
	if err := yaml.Unmarshal([]byte(yamlData), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	w1 := cfg.Widgets[0]
	title := func(key string) string {
		if p := w1.Labels[key].Title; p != nil {
			return *p
		}
		return "<nil>"
	}
	if title("download") != "Download" || title("upload") != "" || title("torrents") != "" {
		t.Errorf("titles: %q %q %q", title("download"), title("upload"), title("torrents"))
	}
	if w1.Labels["torrents"].Colour != "primary" || w1.Labels["ratio"].Colour != "secondary" {
		t.Error("single colours not decoded")
	}
	lat := w1.Labels["latency"]
	if lat.Default != "primary" || lat.Warning == nil || *lat.Warning != 50 || lat.Danger == nil || *lat.Danger != 150 {
		t.Errorf("latency thresholds: %+v", lat)
	}
	png := w1.Labels["ping"]
	if png.Default != "primary" || len(png.Steps) != 3 || png.Steps[0] != (MetricStep{50, "yellow"}) || png.Steps[2] != (MetricStep{300, "red"}) {
		t.Errorf("ping steps: %+v", png)
	}
	cs := w1.Labels["custom_steps"]
	if len(cs.Steps) != 2 || cs.Steps[0] != (MetricStep{10, "secondary"}) || cs.Steps[1] != (MetricStep{50, "red"}) {
		t.Errorf("custom steps: %+v", cs.Steps)
	}
	w2 := cfg.Widgets[1]
	if p := w2.Labels["queries"].Title; p == nil || *p != "DNS Queries" {
		t.Error("metrics: alias not applied")
	}
	if w2.Interval != 45*time.Second {
		t.Errorf("interval = %v, want 45s", w2.Interval)
	}
}

func TestWidgetLabelConfigRejectsBadValues(t *testing.T) {
	for name, labels := range map[string]string{
		"non-numeric warning": "cpu:\n        warning: 8o",
		"misspelt setting":    "cpu:\n        colur: red",
		"bad colour key":      "cpu:\n        colour:\n          hot: red",
		"bad step":            "cpu:\n        steps:\n          - value: high\n            colour: red",
	} {
		t.Run(name, func(t *testing.T) {
			src := "widgets:\n  - type: sys_metrics\n    labels:\n      " + labels + "\n"
			var cfg Config
			err := yaml.Unmarshal([]byte(src), &cfg)
			if err == nil {
				t.Fatal("expected an error")
			}
			if strings.Contains(err.Error(), "8o") || strings.Contains(err.Error(), "high") {
				t.Errorf("error echoes the value: %v", err)
			}
			if !strings.Contains(err.Error(), "line ") {
				t.Errorf("error should name the line: %v", err)
			}
		})
	}
}

func TestConfigRev(t *testing.T) {
	if configRev([]byte("a")) == configRev([]byte("b")) || len(configRev([]byte("a"))) != 12 {
		t.Error("configRev should be a 12-char content hash")
	}
}

// TestExampleConfigIsValid keeps the shipped example in step with validation.
func TestExampleConfigIsValid(t *testing.T) {
	cfg, raw, err := loadConfigFile("data/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildRuntime(cfg, configRev(raw), Deps{Log: quietLogger(), Sys: newSysCollector()}, false); err != nil {
		t.Fatalf("config.example.yaml does not validate:\n%v", err)
	}
}
