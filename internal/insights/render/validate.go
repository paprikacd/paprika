package render

import (
	"fmt"
	"math"
)

// ValidationIssue describes a structural, schema, or layout defect discovered on a
// Dashboard before or during native rendering.
type ValidationIssue struct {
	WidgetID string `json:"widgetId,omitempty"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // "error" or "warning"
	Message  string `json:"message"`
}

// ValidateDashboard checks a Dashboard document against the native renderer's chart
// registry, option enums, and 12-column grid invariants. Callers and tests can run
// it alongside Render to catch drift or malformed documents early.
func ValidateDashboard(doc Dashboard) []ValidationIssue {
	var issues []ValidationIssue
	seenIDs := make(map[string]bool, len(doc.Widgets))

	for _, w := range doc.Widgets {
		if w.ID == "" {
			issues = append(issues, ValidationIssue{
				Rule: "widget.missing-id", Severity: "error",
				Message: "widget has an empty id",
			})
		} else if seenIDs[w.ID] {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "widget.duplicate-id", Severity: "error",
				Message: fmt.Sprintf("duplicate widget id %q", w.ID),
			})
		} else {
			seenIDs[w.ID] = true
		}

		kind := w.Kind()
		if _, ok := LookupChartSpec(kind); !ok {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "chart.unregistered-kind", Severity: "warning",
				Message: fmt.Sprintf("chart kind %q is not in the 36-type native registry; fallback renderer will be used", kind),
			})
		}

		if w.Layout.X < 0 || w.Layout.W <= 0 || w.Layout.X+w.Layout.W > gridColumns {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "layout.grid-bounds", Severity: "error",
				Message: fmt.Sprintf("layout x=%d w=%d exceeds the 12-column grid", w.Layout.X, w.Layout.W),
			})
		}
		if w.Layout.Y < 0 || w.Layout.H <= 0 {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "layout.negative-dimensions", Severity: "error",
				Message: fmt.Sprintf("layout y=%d h=%d must be non-negative with positive height", w.Layout.Y, w.Layout.H),
			})
		}

		if w.Options.Min != nil && w.Options.Max != nil && *w.Options.Min >= *w.Options.Max {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "options.invalid-range", Severity: "error",
				Message: fmt.Sprintf("options.min (%g) must be less than options.max (%g)", *w.Options.Min, *w.Options.Max),
			})
		}
		if w.Options.Palette != "" {
			if _, ok := namedPalettes[w.Options.Palette]; !ok {
				issues = append(issues, ValidationIssue{
					WidgetID: w.ID, Rule: "options.unknown-palette", Severity: "warning",
					Message: fmt.Sprintf("unknown palette %q", w.Options.Palette),
				})
			}
		}
		if w.Options.ColorRamp != "" && w.Options.ColorRamp != "paprika" {
			if _, ok := rampStops[w.Options.ColorRamp]; !ok {
				issues = append(issues, ValidationIssue{
					WidgetID: w.ID, Rule: "options.unknown-color-ramp", Severity: "warning",
					Message: fmt.Sprintf("unknown colorRamp %q", w.Options.ColorRamp),
				})
			}
		}
		if w.Options.Curve != "" && w.Options.Curve != "linear" && w.Options.Curve != "step" && w.Options.Curve != "monotone" {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "options.unknown-curve", Severity: "warning",
				Message: fmt.Sprintf("unknown curve %q", w.Options.Curve),
			})
		}
		if w.Options.Display != "" && w.Options.Display != "line" && w.Options.Display != "area" {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "options.unknown-display", Severity: "warning",
				Message: fmt.Sprintf("unknown display %q", w.Options.Display),
			})
		}
		if w.Options.GridStyle != "" && w.Options.GridStyle != "solid" && w.Options.GridStyle != "dashed" && w.Options.GridStyle != "dotted" {
			issues = append(issues, ValidationIssue{
				WidgetID: w.ID, Rule: "options.unknown-grid-style", Severity: "warning",
				Message: fmt.Sprintf("unknown gridStyle %q", w.Options.GridStyle),
			})
		}
		for _, th := range w.Options.Thresholds {
			if math.IsNaN(th.Value) || math.IsInf(th.Value, 0) {
				issues = append(issues, ValidationIssue{
					WidgetID: w.ID, Rule: "options.non-finite-threshold", Severity: "error",
					Message: "threshold value must be finite",
				})
			}
		}
	}
	return issues
}
