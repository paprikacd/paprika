package insights

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// The chart, table, map and card styling options of a widget. Each mirrors a member of widgetOptionsSchema in
// ui/packages/insights/src/schema.ts with the same type, choices and bounds, and every one is optional: unset keeps the
// renderer's default. TestWidgetStyleOptionsMatchThePublishedSchema compares these tables with the published schema.

// widgetStyleFlags are the boolean styling options.
var widgetStyleFlags = []string{
	"showPoints", "legendStats", "stacked", "mapZoomEnabled", "mapShowCountryBorders", "mapShowStateBorders",
	"mapShowLabels", "pieHoverRaise", "pieCallout",
}

// widgetStyleChoice is a styling option that names one of a fixed set of values.
type widgetStyleChoice struct {
	field   string
	allowed []string
}

// widgetStyleChoices are the enumerated styling options, in the order they are checked. palette mirrors
// SERIES_PALETTE_NAMES in ui/packages/insights/src/series-palette.ts.
var widgetStyleChoices = []widgetStyleChoice{
	{"gridStyle", []string{"solid", "dashed", "dotted"}},
	{"palette", []string{"paprika", "ocean", "ember", "forest", "vivid", "mono"}},
	{"cellSize", []string{"compact", "comfortable", "spacious"}},
	{"tableDisplay", []string{"plain", "gauge", "gradient-gauge", "lcd-gauge", "color-bg"}},
	{"recordSparklineStyle", []string{"line", "area", "smooth-area"}},
	{"recordGaugeMode", []string{"basic", "gradient", "lcd", "segments"}},
	{"recordStatusStyle", []string{"pill", "solid", "dot", "subtle"}},
	{"recordCardStyle", []string{"editorial", "grid", "compact", "featured"}},
	{"recordCardMedia", []string{"auto", "emoji", "icon", "image", "none"}},
	{"treemapSizeBy", []string{"value", "sqrt", "log", "equal"}},
	{"colorRamp", []string{"paprika", "viridis", "thermal", "ocean", "emerald", "plasma"}},
	{"mapStyle", []string{"editorial", "radar", "topo", "minimal"}},
	{"mapRegion", []string{"global", "north-america", "europe", "asia-pacific", "south-america", "africa", "oceania", "us", "ca", "uk", "de", "au", "jp", "in", "br"}},
	{"pipelineStyle", []string{"editorial", "flow", "compact"}},
	{"traceView", []string{"list", "waterfall"}},
	{"traceColorMode", []string{"service", "status", "duration"}},
	{"resourceLabelTheme", []string{"editorial", "mono-terminal", "badge-pills", "high-contrast", "accent-ink", "compact-muted"}},
	{"statTone", []string{"surface", "subtle-fill", "accent"}},
	{"statLabelPosition", []string{"top-left", "top-right"}},
}

// widgetStyleNumber is a bounded numeric styling option. integer refuses a fractional value.
type widgetStyleNumber struct {
	field    string
	min, max float64
	integer  bool
}

// widgetStyleNumbers are the numeric styling options, in the order they are checked. The bounds are inclusive.
var widgetStyleNumbers = []widgetStyleNumber{
	{field: "barRadius", min: 0, max: 12},
	{field: "barGap", min: 0, max: 0.8},
	{field: "maxFields", min: 0, max: 6, integer: true},
	{field: "mapMaxZoom", min: 1, max: 16},
	{field: "mapInitialZoom", min: 1, max: 8},
}

// sloColorFields are the optional six-digit hex colours of options.sloColors.
var sloColorFields = []string{"ok", "warning", "critical", "track"}

// validateWidgetStyleOptions checks the styling options: flags, then choices, then numbers, then sloColors, each in
// table order, so the same document always names the same member. A value outside its range is refused, not clamped.
func validateWidgetStyleOptions(options map[string]json.RawMessage) error {
	for _, field := range widgetStyleFlags {
		if err := validateWidgetStyleFlag(options, field); err != nil {
			return err
		}
	}
	for _, choice := range widgetStyleChoices {
		if err := validateWidgetEnum(options, choice.field, choice.allowed, choice.field+" must be one of "+strings.Join(choice.allowed, ", ")); err != nil {
			return err
		}
	}
	for _, bound := range widgetStyleNumbers {
		if err := validateWidgetStyleNumber(options, bound); err != nil {
			return err
		}
	}
	if value, ok := options["sloColors"]; ok {
		return in("sloColors", validateSLOColors(value))
	}
	return nil
}

// validateWidgetStyleFlag refuses a set flag that is not a JSON boolean (null included).
func validateWidgetStyleFlag(options map[string]json.RawMessage, field string) error {
	value, ok := options[field]
	if !ok {
		return nil
	}
	var flag bool
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &flag) != nil {
		return fieldErr(field, field+" must be boolean")
	}
	return nil
}

// validateWidgetStyleNumber refuses a set number that is not finite, lies outside its inclusive bounds, or is
// fractional where the option takes an integer.
func validateWidgetStyleNumber(options map[string]json.RawMessage, bound widgetStyleNumber) error {
	value, ok := options[bound.field]
	if !ok {
		return nil
	}
	var n float64
	if json.Unmarshal(value, &n) == nil && finite(n) && validNumberRange(n, bound.min, bound.max) && (!bound.integer || math.Trunc(n) == n) {
		return nil
	}
	kind := "a number"
	if bound.integer {
		kind = "an integer"
	}
	return fieldErr(bound.field, fmt.Sprintf("%s must be %s from %g to %g", bound.field, kind, bound.min, bound.max))
}

// validateSLOColors checks options.sloColors: a closed object whose members are each an optional six-digit hex colour.
func validateSLOColors(raw json.RawMessage) error {
	colors, err := requireObjectShape(raw, nil, sloColorFields)
	if err != nil {
		return err
	}
	for _, field := range sloColorFields {
		value, ok := colors[field]
		if !ok {
			continue
		}
		var color string
		if json.Unmarshal(value, &color) != nil || !validWidgetColor.MatchString(color) {
			return fieldErr(field, "sloColors."+field+" must be a six-digit hex color")
		}
	}
	return nil
}
