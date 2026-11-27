package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Tone is a metric's final colour decision. The browser maps it to a theme token; it never computes colours itself.
type Tone string

const (
	ToneDefault   Tone = ""
	ToneOK        Tone = "ok"
	ToneWarn      Tone = "warn"
	ToneDanger    Tone = "danger"
	TonePrimary   Tone = "primary"
	ToneSecondary Tone = "secondary"
)

// toneOf maps a colour name from config (or a widget) to a tone. Unknown names fall back to the default text colour.
func toneOf(colour string) Tone {
	switch normColour(colour) {
	case "primary":
		return TonePrimary
	case "secondary":
		return ToneSecondary
	case "green", "ok":
		return ToneOK
	case "red", "danger":
		return ToneDanger
	case "yellow", "warning", "amber", "warn":
		return ToneWarn
	}
	return ToneDefault
}

// resolveTone decides a metric's colour. Precedence (unchanged from the former browser implementation):
//  1. the user's label steps, then label warning/danger, then a label colour (where a widget's built-in alert still wins);
//  2. a colour chosen by the widget itself (e.g. green gain / red loss);
//  3. the widget's built-in thresholds.
func resolveTone(value any, th *MetricThreshold, widgetColour string, lbl *WidgetLabelConfig) Tone {
	val, hasVal := numericValue(value)
	inverted := th != nil && th.Inverted

	if lbl != nil && hasVal {
		if len(lbl.Steps) > 0 {
			steps := slices.Clone(lbl.Steps)
			slices.SortStableFunc(steps, func(a, b MetricStep) int {
				switch {
				case a.Value < b.Value:
					return -1
				case a.Value > b.Value:
					return 1
				}
				return 0
			})
			if inverted {
				for _, s := range steps {
					if val <= s.Value {
						return toneOf(s.Colour)
					}
				}
			} else {
				for i := len(steps) - 1; i >= 0; i-- {
					if val >= steps[i].Value {
						return toneOf(steps[i].Colour)
					}
				}
			}
			return toneOf(firstNonEmpty(lbl.Default, lbl.Colour))
		}

		if lbl.Warning != nil || lbl.Danger != nil {
			if t, hit := alert(val, lbl.Warning, lbl.Danger, inverted); hit {
				return t
			}
			return toneOf(firstNonEmpty(lbl.Default, lbl.Colour))
		}

		if chosen := firstNonEmpty(lbl.Colour, lbl.Default); chosen != "" {
			if th != nil {
				if t, hit := alert(val, thresholdPtr(th.Warning), thresholdPtr(th.Danger), th.Inverted); hit {
					return t
				}
			}
			return toneOf(chosen)
		}
	}

	if widgetColour != "" {
		return toneOf(widgetColour)
	}

	if th != nil && hasVal {
		if t, hit := alert(val, thresholdPtr(th.Warning), thresholdPtr(th.Danger), th.Inverted); hit {
			return t
		}
		if th.Inverted || val > 0 {
			return ToneOK
		}
	}
	return ToneDefault
}

// alert reports whether val crosses the danger or warning threshold (danger first).
func alert(val float64, warning, danger *float64, inverted bool) (Tone, bool) {
	crosses := func(limit *float64) bool {
		if limit == nil {
			return false
		}
		if inverted {
			return val <= *limit
		}
		return val >= *limit
	}
	switch {
	case crosses(danger):
		return ToneDanger, true
	case crosses(warning):
		return ToneWarn, true
	}
	return ToneDefault, false
}

// thresholdPtr treats a zero built-in threshold as unset, matching how the widgets declare them.
func thresholdPtr(v float64) *float64 {
	if v == 0 {
		return nil
	}
	return &v
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

var leadingNumber = regexp.MustCompile(`^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?`)

// numericValue reads a metric value the way JavaScript's parseFloat would, so string values such as the ASXDash
// decimal amounts ("456.789") still take part in thresholds.
func numericValue(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case string:
		s := strings.TrimLeftFunc(n, unicode.IsSpace)
		m := leadingNumber.FindString(s)
		if m == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(m, 64)
		return f, err == nil
	}
	return 0, false
}
