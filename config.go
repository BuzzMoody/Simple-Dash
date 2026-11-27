package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Announcement struct {
	Text string `yaml:"text" json:"text"`
	Type string `yaml:"type" json:"type"`
}

type CategoryColoursConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	Titles  bool `yaml:"titles" json:"titles"`
}

func (c *CategoryColoursConfig) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		var b bool
		if err := value.Decode(&b); err != nil {
			return fmt.Errorf("line %d: category_colors must be true, false or a mapping", value.Line)
		}
		c.Enabled = b
		return nil
	}
	type alias CategoryColoursConfig
	var a alias
	if err := value.Decode(&a); err != nil {
		return err
	}
	*c = CategoryColoursConfig(a)
	return nil
}

// MetricStep defines a threshold value and colour transition for widget metrics.
type MetricStep struct {
	Value  float64 `yaml:"value" json:"value"`
	Colour string  `yaml:"colour" json:"colour"`
}

func (s *MetricStep) UnmarshalYAML(value *yaml.Node) error {
	type alias MetricStep
	var a struct {
		alias `yaml:",inline"`
		Color string `yaml:"color"`
	}
	if err := value.Decode(&a); err != nil {
		return fmt.Errorf("line %d: a step needs a numeric value and a colour", value.Line)
	}
	*s = MetricStep(a.alias)
	if s.Colour == "" && a.Color != "" {
		s.Colour = a.Color
	}
	s.Colour = normColour(s.Colour)
	return nil
}

// WidgetLabelConfig defines custom title and colour settings for a widget metric.
type WidgetLabelConfig struct {
	Title   *string      `yaml:"title" json:"title,omitempty"`
	Colour  string       `yaml:"colour" json:"colour,omitempty"`
	Default string       `yaml:"default" json:"default,omitempty"`
	Warning *float64     `yaml:"warning" json:"warning,omitempty"`
	Danger  *float64     `yaml:"danger" json:"danger,omitempty"`
	Steps   []MetricStep `yaml:"steps" json:"steps,omitempty"`
}

func isNullScalar(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "" || n.Value == "null" || n.Value == "~")
}

func normColour(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Errors deliberately name the line and field but never echo the value, so a secret pasted into the wrong place does
// not end up in logs or in the browser.
func decodeNumber(n *yaml.Node, field string) (*float64, error) {
	var f float64
	if err := n.Decode(&f); err != nil {
		return nil, fmt.Errorf("line %d: %s must be a number", n.Line, field)
	}
	return &f, nil
}

func decodeSteps(n *yaml.Node) ([]MetricStep, error) {
	var steps []MetricStep
	if err := n.Decode(&steps); err != nil {
		return nil, fmt.Errorf("line %d: steps must be a list of {value, colour} entries", n.Line)
	}
	return steps, nil
}

func (w *WidgetLabelConfig) UnmarshalYAML(value *yaml.Node) error {
	// Scalar: null (icon only) or a shorthand title.
	if value.Kind == yaml.ScalarNode {
		title := ""
		if !isNullScalar(value) {
			title = value.Value
		}
		w.Title = &title
		return nil
	}
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a label must be a title, null or a mapping", value.Line)
	}

	for i := 0; i+1 < len(value.Content); i += 2 {
		k := strings.ToLower(strings.TrimSpace(value.Content[i].Value))
		v := value.Content[i+1]
		var err error
		switch k {
		case "title", "label", "name":
			title := ""
			if !isNullScalar(v) {
				title = v.Value
			}
			w.Title = &title
		case "warning":
			w.Warning, err = decodeNumber(v, "warning")
		case "danger":
			w.Danger, err = decodeNumber(v, "danger")
		case "default":
			w.Default = normColour(v.Value)
		case "steps":
			w.Steps, err = decodeSteps(v)
		case "colour", "color":
			err = w.decodeColour(v)
		default:
			err = fmt.Errorf("line %d: unknown label setting %q (expected title, colour, default, warning, danger or steps)", value.Content[i].Line, k)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// decodeColour accepts a single colour, a list of steps, or a mapping of warning/danger/default/steps and numeric
// thresholds (e.g. 50: "yellow").
func (w *WidgetLabelConfig) decodeColour(v *yaml.Node) error {
	switch v.Kind {
	case yaml.ScalarNode:
		w.Colour = normColour(v.Value)
		return nil
	case yaml.SequenceNode:
		steps, err := decodeSteps(v)
		w.Steps = steps
		return err
	case yaml.MappingNode:
		for j := 0; j+1 < len(v.Content); j += 2 {
			ck := strings.ToLower(strings.TrimSpace(v.Content[j].Value))
			cv := v.Content[j+1]
			var err error
			switch ck {
			case "warning":
				w.Warning, err = decodeNumber(cv, "colour.warning")
			case "danger":
				w.Danger, err = decodeNumber(cv, "colour.danger")
			case "default":
				w.Default = normColour(cv.Value)
			case "steps":
				w.Steps, err = decodeSteps(cv)
			default:
				f, perr := strconv.ParseFloat(ck, 64)
				if perr != nil {
					return fmt.Errorf("line %d: unknown colour setting %q (expected warning, danger, default, steps or a number)", v.Content[j].Line, ck)
				}
				w.Steps = append(w.Steps, MetricStep{Value: f, Colour: normColour(cv.Value)})
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("line %d: colour must be a name, a list or a mapping", v.Line)
}

type StandaloneWidgetConfig struct {
	ID        string `yaml:"id" json:"id"`
	Name      string `yaml:"name" json:"name"`
	Type      string `yaml:"type" json:"type"`
	URL       string `yaml:"url" json:"-"`
	Icon      string `yaml:"icon" json:"icon"`
	Logo      string `yaml:"logo" json:"logo"`
	LogoDark  string `yaml:"logo_dark" json:"logo_dark"`
	LogoLight string `yaml:"logo_light" json:"logo_light"`
	// Link, if set, makes the widget card open this http(s) URL when clicked (it follows new_tabs).
	Link string `yaml:"link" json:"link,omitempty"`
	// Interval overrides how often this widget is polled (e.g. "30s", "5m"). Zero uses the widget's default.
	Interval time.Duration `yaml:"interval" json:"-"`
	// Insecure skips TLS certificate verification for this widget only (self-signed homelab services).
	Insecure bool              `yaml:"insecure" json:"-"`
	Auth     map[string]string `yaml:"auth" json:"-"`
	// Options holds widget-specific settings; each widget decodes it into its own typed struct.
	Options yaml.Node                    `yaml:"options" json:"-"`
	Labels  map[string]WidgetLabelConfig `yaml:"labels" json:"-"`
}

func (w *StandaloneWidgetConfig) UnmarshalYAML(value *yaml.Node) error {
	type alias StandaloneWidgetConfig
	var a alias
	if err := value.Decode(&a); err != nil {
		return err
	}
	*w = StandaloneWidgetConfig(a)

	// labels: (or its alias metrics:), with keys normalised and explicit nulls meaning "icon only".
	for i := 0; i+1 < len(value.Content); i += 2 {
		k := strings.ToLower(strings.TrimSpace(value.Content[i].Value))
		v := value.Content[i+1]
		if (k != "labels" && k != "metrics") || v.Kind != yaml.MappingNode {
			continue
		}
		if w.Labels == nil {
			w.Labels = make(map[string]WidgetLabelConfig)
		}
		for j := 0; j+1 < len(v.Content); j += 2 {
			lk := strings.ToLower(strings.TrimSpace(v.Content[j].Value))
			lv := v.Content[j+1]
			var item WidgetLabelConfig
			if isNullScalar(lv) {
				empty := "" // yaml.v3 skips UnmarshalYAML for null, so "uptime: null" (icon only) is handled here
				item.Title = &empty
			} else if err := lv.Decode(&item); err != nil {
				return fmt.Errorf("labels.%s: %w", lk, err)
			}
			w.Labels[lk] = item
		}
	}
	return nil
}

type Button struct {
	Name      string `yaml:"name" json:"name"`
	URL       string `yaml:"url" json:"url"`
	Icon      string `yaml:"icon" json:"icon"`
	Logo      string `yaml:"logo" json:"logo"`
	LogoDark  string `yaml:"logo_dark" json:"logo_dark"`
	LogoLight string `yaml:"logo_light" json:"logo_light"`
}

type Service struct {
	Name        string `yaml:"name" json:"name"`
	URL         string `yaml:"url" json:"url"`
	Category    string `yaml:"category" json:"category"`
	Logo        string `yaml:"logo" json:"logo"`
	LogoDark    string `yaml:"logo_dark" json:"logo_dark"`
	LogoLight   string `yaml:"logo_light" json:"logo_light"`
	Icon        string `yaml:"icon" json:"icon"`
	Description string `yaml:"description" json:"description"`
	Pinned      bool   `yaml:"pinned" json:"pinned"`
	// Insecure skips TLS certificate verification for this service's health check only.
	Insecure bool `yaml:"insecure" json:"-"`
}

type ServiceStatus struct {
	IsUp    bool `json:"is_up"`
	Latency int  `json:"latency,omitempty"`
}

type Config struct {
	Header         string                   `yaml:"header" json:"header"`
	Description    string                   `yaml:"description" json:"description"`
	HeaderColors   []string                 `yaml:"header_colors" json:"header_colors"`
	Footer         string                   `yaml:"footer" json:"footer"`
	Favicon        string                   `yaml:"favicon" json:"favicon"`
	NewTabs        *bool                    `yaml:"new_tabs" json:"new_tabs"`
	ShowOnlyDown   bool                     `yaml:"show_only_down" json:"show_only_down"`
	ShowPing       bool                     `yaml:"show_ping" json:"show_ping"`
	ShowWeather    bool                     `yaml:"show_weather" json:"show_weather"`
	WeatherAnimate *bool                    `yaml:"weather_animate" json:"weather_animate"`
	WeatherCoords  string                   `yaml:"weather_coords" json:"weather_coords"`
	GithubToken    string                   `yaml:"github_token" json:"-"`
	TLSCAFile      string                   `yaml:"tls_ca_file" json:"-"`
	CategoryColors CategoryColoursConfig    `yaml:"category_colors" json:"category_colors"`
	Announcements  []Announcement           `yaml:"announcements" json:"announcements"`
	Buttons        []Button                 `yaml:"buttons" json:"buttons"`
	Widgets        []StandaloneWidgetConfig `yaml:"widgets" json:"widgets"`
	Services       []Service                `yaml:"services" json:"services"`
}

func sanitizeID(s string) string {
	s = strings.ToLower(s)
	var sb strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			lastDash = false
		} else if sb.Len() > 0 && !lastDash {
			sb.WriteByte('-')
			lastDash = true
		}
	}
	res := strings.Trim(sb.String(), "-")
	if res == "" {
		return "widget"
	}
	return res
}

func applyDefaults(cfg *Config) {
	if cfg.Header == "" {
		cfg.Header = "Simple Dash"
	}
	if cfg.Description == "" {
		cfg.Description = "A simple homelab dashboard"
	}
	if cfg.Footer == "" {
		cfg.Footer = "© 2026 Buzz Moody • [GitHub](https://github.com/BuzzMoody) • Built with ☕ and Go"
	}
	if cfg.NewTabs == nil {
		defaultTabs := true
		cfg.NewTabs = &defaultTabs
	}

	// Generated IDs never collide with each other or with an explicit ID: two widgets both named "Proxmox" become
	// w-proxmox and w-proxmox-2. (Explicit duplicate IDs are reported by Validate.)
	seen := make(map[string]int)
	for _, w := range cfg.Widgets {
		if w.ID != "" {
			seen[w.ID]++
		}
	}
	for i := range cfg.Widgets {
		w := &cfg.Widgets[i]
		if w.ID != "" {
			continue
		}
		base := "w-" + sanitizeID(cmp.Or(w.Name, w.Type))
		id := base
		for n := 2; seen[id] > 0; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		seen[id]++
		w.ID = id
	}
}

// configProblem is one validation finding. widget is the index into Config.Widgets, or -1 for the whole config.
type configProblem struct {
	widget int
	err    error
}

func widgetLabel(i int, w StandaloneWidgetConfig) string {
	return fmt.Sprintf("widgets[%d] %q", i, cmp.Or(w.Name, w.ID))
}

func (c *Config) problems() []configProblem {
	var out []configProblem
	ids := make(map[string]bool)
	for i, w := range c.Widgets {
		add := func(format string, args ...any) {
			out = append(out, configProblem{i, fmt.Errorf("%s: "+format, append([]any{widgetLabel(i, w)}, args...)...)})
		}
		if ids[w.ID] {
			add("duplicate id %q", w.ID)
		}
		ids[w.ID] = true
		switch {
		case w.Type == "":
			add("type is required")
		case factories[w.Type] == nil:
			add("unknown type %q", w.Type)
		}
		if w.Interval != 0 && w.Interval < time.Second {
			add("interval must be a duration such as 30s or 5m")
		}
		if w.Link != "" && !isWebURL(w.Link) {
			add("link must be an http:// or https:// URL")
		}
	}
	return out
}

// isWebURL reports whether s is an absolute http(s) URL, so a link can never be a javascript: or data: URL.
func isWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// Validate reports every problem in the config at once.
func (c *Config) Validate() error {
	var errs []error
	for _, p := range c.problems() {
		errs = append(errs, p.err)
	}
	return errors.Join(errs...)
}

// loadConfigFile reads and parses the config. raw is returned whenever the file could be read, even if it does not
// parse, so the caller can recognise a file it has already rejected.
func loadConfigFile(path string) (cfg *Config, raw []byte, err error) {
	raw, err = os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, raw, err
	}
	applyDefaults(&c)
	return &c, raw, nil
}

// configRev identifies a config by content, so a reload is skipped when only the modification time changed and the
// browser can tell whether the config it holds is current.
func configRev(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:6])
}
