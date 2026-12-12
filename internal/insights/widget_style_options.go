package insights

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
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
	{"traceIconMode", []string{"auto", "icons", "favicons", "emoji", "none"}},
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

// traceIconRequiredFields and traceIconOptionalFields match options.traceIcons[] items in dashboard.schema.json.
var (
	traceIconRequiredFields = []string{"match", "kind", "value"}
	traceIconOptionalFields = []string{"target", "attributeKey", "label"}
)

const (
	maxTraceIcons          = 32
	maxTraceIconMatchLen   = 120
	maxTraceIconAttrKeyLen = 120
	maxTraceIconValueLen   = 32768
	maxTraceIconLabelLen   = 80
	maxTraceFaviconTmplLen = 256
)

// validateWidgetStyleOptions checks the styling options: flags, then choices, then numbers, then sloColors and trace
// icon options, each in table order, so the same document always names the same member. A value outside its range is
// refused, not clamped.
//
//nolint:cyclop // sequential table-order validation preserves deterministic error reporting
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
		if err := in("sloColors", validateSLOColors(value)); err != nil {
			return err
		}
	}
	if value, ok := options["traceIcons"]; ok {
		if err := in("traceIcons", validateTraceIcons(value)); err != nil {
			return err
		}
	}
	if value, ok := options["traceFaviconTemplate"]; ok {
		if err := validateTrimmedStringField(value, "traceFaviconTemplate", maxTraceFaviconTmplLen); err != nil {
			return err
		}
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

func validateTraceIcons(raw json.RawMessage) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fieldErr("", "traceIcons must be an array")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return fieldErr("", "traceIcons must be an array")
	}
	if len(items) > maxTraceIcons {
		return fieldErr("", fmt.Sprintf("traceIcons allows at most %d rules", maxTraceIcons))
	}
	for idx, item := range items {
		if err := in(strconv.Itoa(idx), validateTraceIconRule(item)); err != nil {
			return err
		}
	}
	return nil
}

func validateTraceIconRule(raw json.RawMessage) error {
	fields, err := requireObjectShape(raw, traceIconRequiredFields, traceIconOptionalFields)
	if err != nil {
		return err
	}
	if err := validateTrimmedStringField(fields["match"], "match", maxTraceIconMatchLen); err != nil {
		return err
	}
	if err := validateWidgetEnum(fields, "target", []string{"any", "service", "operation", "host", "attribute"}, "target must be one of any, service, operation, host, attribute"); err != nil {
		return err
	}
	if value, ok := fields["attributeKey"]; ok {
		if err := validateTrimmedStringField(value, "attributeKey", maxTraceIconAttrKeyLen); err != nil {
			return err
		}
	}
	if err := validateWidgetEnum(fields, "kind", []string{"favicon", "emoji", "icon"}, "kind must be one of favicon, emoji, icon"); err != nil {
		return err
	}
	if err := validateTrimmedStringField(fields["value"], "value", maxTraceIconValueLen); err != nil {
		return err
	}
	if value, ok := fields["label"]; ok {
		if err := validateTrimmedStringField(value, "label", maxTraceIconLabelLen); err != nil {
			return err
		}
	}
	return nil
}

func validateTrimmedStringField(raw json.RawMessage, field string, maxLen int) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fieldErr(field, field+" must be a non-empty string")
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return fieldErr(field, field+" must be a string")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len([]rune(trimmed)) > maxLen {
		return fieldErr(field, fmt.Sprintf("%s must be 1..%d characters", field, maxLen))
	}
	return nil
}
