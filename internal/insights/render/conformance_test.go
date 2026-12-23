package render

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	insightsschema "github.com/benebsworth/paprika/docs/design/insights"
)

func loadDashboardSchema(t *testing.T) map[string]any {
	t.Helper()
	raw, err := insightsschema.Document("dashboard")
	require.NoError(t, err)
	var root map[string]any
	require.NoError(t, json.Unmarshal(raw, &root))
	return root
}

func loadPluginSchemaDefs(t *testing.T) map[string]map[string]any {
	t.Helper()
	var root struct {
		Defs map[string]map[string]any `json:"$defs"`
	}
	require.NoError(t, json.Unmarshal(insightsschema.PluginConfigSchemas(), &root))
	return root.Defs
}

func walkSchema(t *testing.T, root map[string]any, path ...string) map[string]any {
	t.Helper()
	cur := root
	for _, k := range path {
		next, ok := cur[k].(map[string]any)
		require.True(t, ok, "schema missing %q in path %s", k, strings.Join(path, "/"))
		cur = next
	}
	return cur
}

func schemaEnumStrings(t *testing.T, node map[string]any) []string {
	t.Helper()
	raw, ok := node["enum"].([]any)
	require.True(t, ok, "schema node has no enum")
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		require.True(t, ok)
		out = append(out, s)
	}
	return out
}

func jsonFieldTags(typ reflect.Type) map[string]bool {
	out := make(map[string]bool, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name != "" && name != "-" {
			out[name] = true
		}
	}
	return out
}

// TestRegistryCoversEveryBuiltInWidgetTypeAndPlugin enforces 100% 1:1 coverage between
// the published Insights UI contracts (dashboard.schema.json + widget-plugins.json) and
// the pure-Go native chart registry. Adding or renaming a chart in the UI fails here
// immediately until the native renderer follows.
func TestRegistryCoversEveryBuiltInWidgetTypeAndPlugin(t *testing.T) {
	dash := loadDashboardSchema(t)
	typeNode := walkSchema(t, dash, "properties", "widgets", "items", "properties", "type")
	var wantBuiltIns []string
	for _, kind := range schemaEnumStrings(t, typeNode) {
		if kind != "plugin" {
			wantBuiltIns = append(wantBuiltIns, kind)
		}
	}
	sort.Strings(wantBuiltIns)
	require.Equal(t, wantBuiltIns, BuiltInWidgetTypes(),
		"native built-in chart registry drifted from dashboard.schema.json widget types")

	wantPlugins, err := insightsschema.BuiltInWidgetPlugins()
	require.NoError(t, err)
	sort.Strings(wantPlugins)
	require.Equal(t, wantPlugins, RegisteredPluginIDs(),
		"native plugin chart registry drifted from docs/design/insights/widget-plugins.json")

	for _, spec := range AllChartSpecs() {
		require.NotNil(t, spec.Paint, "chart %q has nil Paint function", spec.ID)
		require.Equal(t, FidelityFull, spec.Fidelity,
			"all 36 built-in charts must implement FidelityFull native painters; %q reported %q", spec.ID, spec.Fidelity)
	}
}

// TestRegistryPluginDataKindsAndConfigKeysMatchPublishedSchema verifies that every
// registered plugin declares the exact x-dataKind and valid config property names from
// docs/design/insights/widget-plugin-configs.schema.json.
func TestRegistryPluginDataKindsAndConfigKeysMatchPublishedSchema(t *testing.T) {
	defs := loadPluginSchemaDefs(t)
	for _, spec := range AllChartSpecs() {
		if spec.BuiltIn {
			continue
		}
		if spec.ID == "slo-summary" {
			require.Equal(t, "metrics", spec.DataKind)
			continue
		}
		def, ok := defs[spec.ID]
		require.True(t, ok, "plugin %q missing from widget-plugin-configs.schema.json", spec.ID)
		wantKind, _ := def["x-dataKind"].(string)
		require.Equal(t, wantKind, spec.DataKind, "plugin %q DataKind drifted from x-dataKind", spec.ID)

		props, _ := def["properties"].(map[string]any)
		for _, key := range spec.SupportedConfigKeys {
			_, exists := props[key]
			require.True(t, exists, "plugin %q declares unknown config key %q (not in widget-plugin-configs.schema.json)", spec.ID, key)
		}
	}
}

// TestWidgetOptionsStructTagsAndRegistryOptionsMatchDashboardSchema guarantees via
// reflection that WidgetOptions, ThresholdBand, ReferenceLine, SLOColors, and every
// ChartSpec.SupportedOptions entry match dashboard.schema.json with zero typos or drift.
func TestWidgetOptionsStructTagsAndRegistryOptionsMatchDashboardSchema(t *testing.T) {
	dash := loadDashboardSchema(t)
	optProps := walkSchema(t, dash, "properties", "widgets", "items", "properties", "options", "properties")

	optionStructTags := jsonFieldTags(reflect.TypeOf(WidgetOptions{}))
	require.NotEmpty(t, optionStructTags)
	for tag := range optionStructTags {
		_, exists := optProps[tag]
		require.True(t, exists, "WidgetOptions JSON tag %q does not exist in dashboard.schema.json", tag)
	}

	thProps := walkSchema(t, optProps, "thresholds", "items", "properties")
	for tag := range jsonFieldTags(reflect.TypeOf(ThresholdBand{})) {
		_, exists := thProps[tag]
		require.True(t, exists, "ThresholdBand JSON tag %q does not exist in dashboard.schema.json", tag)
	}

	rlProps := walkSchema(t, optProps, "referenceLines", "items", "properties")
	for tag := range jsonFieldTags(reflect.TypeOf(ReferenceLine{})) {
		_, exists := rlProps[tag]
		require.True(t, exists, "ReferenceLine JSON tag %q does not exist in dashboard.schema.json", tag)
	}

	sloProps := walkSchema(t, optProps, "sloColors", "properties")
	for tag := range jsonFieldTags(reflect.TypeOf(SLOColors{})) {
		_, exists := sloProps[tag]
		require.True(t, exists, "SLOColors JSON tag %q does not exist in dashboard.schema.json", tag)
	}

	scProps := walkSchema(t, optProps, "seriesColors", "items", "properties")
	for tag := range jsonFieldTags(reflect.TypeOf(SeriesColorRule{})) {
		_, exists := scProps[tag]
		require.True(t, exists, "SeriesColorRule JSON tag %q does not exist in dashboard.schema.json", tag)
	}

	tiProps := walkSchema(t, optProps, "traceIcons", "items", "properties")
	for tag := range jsonFieldTags(reflect.TypeOf(TraceIconRule{})) {
		_, exists := tiProps[tag]
		require.True(t, exists, "TraceIconRule JSON tag %q does not exist in dashboard.schema.json", tag)
	}

	for _, spec := range AllChartSpecs() {
		for _, opt := range spec.SupportedOptions {
			_, inSchema := optProps[opt]
			require.True(t, inSchema, "chart %q lists option %q not present in dashboard.schema.json", spec.ID, opt)
			require.True(t, optionStructTags[opt], "chart %q claims support for option %q which WidgetOptions does not decode", spec.ID, opt)
		}
	}
}

// TestThemeStatusTokensAndPalettesMatchPublishedDesignTokens pins Gamma light/dark
// status hex tokens to docs/design/insights/status-tokens.json and palette/ramp enums
// to dashboard.schema.json.
func TestThemeStatusTokensAndPalettesMatchPublishedDesignTokens(t *testing.T) {
	var tokens struct {
		Blocks map[string]map[string]string `json:"blocks"`
	}
	require.NoError(t, json.Unmarshal(insightsschema.StatusTokens(), &tokens))

	assertHex := func(label string, got color.NRGBA, wantHex string) {
		t.Helper()
		require.Equal(t, strings.ToLower(wantHex), strings.ToLower(SVGColor(got)), label)
	}

	for _, mode := range []string{"light", "dark"} {
		th := ThemeFor(mode)
		block := tokens.Blocks[mode]
		require.NotEmpty(t, block, "missing status token block %q", mode)
		assertHex(mode+".ok", th.StatusOK, block["--gamma-status-ok"])
		assertHex(mode+".ok-soft", th.StatusOKSoft, block["--gamma-status-ok-soft"])
		assertHex(mode+".ok-text", th.StatusOKText, block["--gamma-status-ok-text"])
		assertHex(mode+".info", th.StatusInfo, block["--gamma-status-info"])
		assertHex(mode+".info-soft", th.StatusInfoSoft, block["--gamma-status-info-soft"])
		assertHex(mode+".info-text", th.StatusInfoText, block["--gamma-status-info-text"])
		assertHex(mode+".warning", th.StatusWarning, block["--gamma-status-warning"])
		assertHex(mode+".warning-soft", th.StatusWarningSoft, block["--gamma-status-warning-soft"])
		assertHex(mode+".warning-text", th.StatusWarningText, block["--gamma-status-warning-text"])
		assertHex(mode+".critical", th.StatusCritical, block["--gamma-status-critical"])
		assertHex(mode+".critical-soft", th.StatusCriticalSoft, block["--gamma-status-critical-soft"])
		assertHex(mode+".critical-text", th.StatusCriticalText, block["--gamma-status-critical-text"])
		assertHex(mode+".unknown", th.StatusUnknown, block["--gamma-status-unknown"])
		assertHex(mode+".unknown-soft", th.StatusUnknownSoft, block["--gamma-status-unknown-soft"])
		assertHex(mode+".unknown-text", th.StatusUnknownText, block["--gamma-status-unknown-text"])
	}

	dash := loadDashboardSchema(t)
	optProps := walkSchema(t, dash, "properties", "widgets", "items", "properties", "options", "properties")

	wantPalettes := schemaEnumStrings(t, walkSchema(t, optProps, "palette"))
	gotPalettes := make([]string, 0, len(namedPalettes))
	for k := range namedPalettes {
		gotPalettes = append(gotPalettes, k)
	}
	sort.Strings(wantPalettes)
	sort.Strings(gotPalettes)
	require.Equal(t, wantPalettes, gotPalettes, "namedPalettes drifted from dashboard.schema.json palette enum")

	wantRamps := schemaEnumStrings(t, walkSchema(t, optProps, "colorRamp"))
	for _, r := range wantRamps {
		if r == "paprika" {
			_, okL := rampStops["paprika-light"]
			_, okD := rampStops["paprika-dark"]
			require.True(t, okL && okD, "paprika light/dark ramps missing")
			continue
		}
		_, ok := rampStops[r]
		require.True(t, ok, "rampStops missing %q from dashboard.schema.json colorRamp enum", r)
	}
}

func fixtureForChartSpec(spec ChartSpec) Widget {
	now := float64(time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC).UnixMilli())
	wave := func(base, amp float64) []Sample {
		pts := make([]Sample, 12)
		for i := range pts {
			pts[i] = Sample{Timestamp: now - float64(11-i)*60_000, Value: base + amp*math.Sin(float64(i)*0.7)}
		}
		return pts
	}
	fPtr := func(v float64) *float64 { return &v }
	w := Widget{
		ID:     "w-" + spec.ID,
		Title:  "Test " + spec.ID,
		Unit:   "ms",
		Layout: Layout{X: 0, Y: 0, W: 6, H: 4},
	}
	if spec.BuiltIn {
		w.Type = spec.ID
	} else {
		w.Type = "plugin"
		w.PluginID = spec.ID
	}

	s1 := wave(45, 12)
	s2 := wave(28, 8)
	s3 := wave(15, 5)
	metricSeries := []Series{
		{Name: "api-server", Labels: map[string]string{"direction": "inbound", "service": "api"}, Last: &s1[len(s1)-1], Min: fPtr(20), Max: fPtr(65), Mean: fPtr(45), History: s1},
		{Name: "controller-out", Labels: map[string]string{"direction": "outbound", "service": "ctrl"}, Last: &s2[len(s2)-1], Min: fPtr(12), Max: fPtr(40), Mean: fPtr(28), History: s2},
		{Name: "repo-server", Labels: map[string]string{"direction": "inbound", "service": "repo"}, Last: &s3[len(s3)-1], Min: fPtr(8), Max: fPtr(24), Mean: fPtr(15), History: s3},
	}

	switch spec.ID {
	case "traces":
		w.Data = WidgetData{
			State: "ready",
			Traces: &TraceData{
				Returned:     12,
				StatusCounts: map[string]int{"ok": 10, "error": 2},
				Examples: []TraceExample{
					{TraceID: "t1", Service: "api", Operation: "GET /fleet", Status: "ok", DurationMs: 42},
					{TraceID: "t2", Service: "ctrl", Operation: "Reconcile", Status: "error", DurationMs: 185},
				},
			},
		}
	case "slo-summary":
		w.Unit = "%"
		w.Data = WidgetData{
			State: "ready",
			SLO: &SLOSummary{
				State: "meeting", Objective: 99.9, Period: "30d",
				Groups: []SLOGroup{{Label: "api", State: "meeting", Availability: fPtr(99.95), BudgetRemaining: fPtr(64)}},
			},
		}
	case "scatter-quadrant":
		w.Config = map[string]any{"x": "rps", "y": "p99", "size": "errors", "label": "service", "xSplit": 150.0, "ySplit": 80.0}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 3,
			Columns:  []RecordColumn{{Key: "service", Type: "string"}, {Key: "rps", Type: "number"}, {Key: "p99", Type: "number"}, {Key: "errors", Type: "number"}},
			Rows:     [][]any{{"checkout", 220.0, 120.0, 14.0}, {"auth", 110.0, 35.0, 2.0}, {"billing", 180.0, 95.0, 8.0}},
		}}
	case "histogram":
		w.Config = map[string]any{"bucket": "bucket", "count": "count"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 5,
			Columns:  []RecordColumn{{Key: "bucket", Type: "string"}, {Key: "count", Type: "number"}},
			Rows:     [][]any{{"10ms", 40.0}, {"25ms", 120.0}, {"50ms", 180.0}, {"100ms", 65.0}, {"250ms", 18.0}},
		}}
	case "box-plot":
		w.Config = map[string]any{"category": "service", "min": "min", "q1": "q1", "median": "median", "q3": "q3", "max": "max", "mean": "mean"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 3,
			Columns: []RecordColumn{
				{Key: "service", Type: "string"}, {Key: "min", Type: "number"}, {Key: "q1", Type: "number"},
				{Key: "median", Type: "number"}, {Key: "q3", Type: "number"}, {Key: "max", Type: "number"}, {Key: "mean", Type: "number"},
			},
			Rows: [][]any{
				{"api", 8.0, 18.0, 28.0, 42.0, 74.0, 31.0},
				{"gateway", 12.0, 22.0, 34.0, 52.0, 92.0, 38.0},
				{"worker", 5.0, 14.0, 20.0, 30.0, 58.0, 22.0},
			},
		}}
	case "pipeline-topology":
		w.Config = map[string]any{"source": "src", "target": "dst", "value": "rps", "status": "status"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 3,
			Columns:  []RecordColumn{{Key: "src", Type: "string"}, {Key: "dst", Type: "string"}, {Key: "rps", Type: "number"}, {Key: "status", Type: "string"}},
			Rows:     [][]any{{"Git", "RepoServer", 180.0, "ok"}, {"RepoServer", "Controller", 180.0, "ok"}, {"Controller", "Prod", 92.0, "warning"}},
		}}
	case "lock-tree":
		w.Config = map[string]any{"id": "pid", "parent": "blocker", "label": "query", "value": "wait_ms", "status": "status"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 3,
			Columns:  []RecordColumn{{Key: "pid", Type: "string"}, {Key: "blocker", Type: "string"}, {Key: "query", Type: "string"}, {Key: "wait_ms", Type: "number"}, {Key: "status", Type: "string"}},
			Rows:     [][]any{{"101", "", "UPDATE orders", 1420.0, "critical"}, {"102", "101", "SELECT orders", 640.0, "warning"}, {"103", "102", "INSERT audit", 210.0, "ok"}},
		}}
	case "record-matrix":
		w.Config = map[string]any{"x": "region", "y": "service", "value": "latency"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 4,
			Columns:  []RecordColumn{{Key: "service", Type: "string"}, {Key: "region", Type: "string"}, {Key: "latency", Type: "number"}},
			Rows:     [][]any{{"api", "us", 22.0}, {"api", "eu", 48.0}, {"auth", "us", 18.0}, {"auth", "eu", 36.0}},
		}}
	case "record-list":
		w.Config = map[string]any{"title": "name", "subtitle": "desc", "metric": "latency", "status": "status"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 3,
			Columns:  []RecordColumn{{Key: "name", Type: "string"}, {Key: "desc", Type: "string"}, {Key: "latency", Type: "number"}, {Key: "status", Type: "string"}},
			Rows:     [][]any{{"checkout", "v2.4.1", 42.0, "ok"}, {"payments", "v1.9.0", 148.0, "warning"}, {"search", "v3.0.2", 290.0, "critical"}},
		}}
	case "incident-calendar":
		w.Config = map[string]any{"date": "day", "value": "mins", "status": "severity"}
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 7,
			Columns:  []RecordColumn{{Key: "day", Type: "string"}, {Key: "mins", Type: "number"}, {Key: "severity", Type: "string"}},
			Rows:     [][]any{{"Mon", 0.0, "ok"}, {"Tue", 12.0, "warning"}, {"Wed", 0.0, "ok"}, {"Thu", 45.0, "critical"}, {"Fri", 0.0, "ok"}, {"Sat", 5.0, "warning"}, {"Sun", 0.0, "ok"}},
		}}
	case "connection-map":
		w.Config = map[string]any{"label": "location", "latitude": "latitude", "longitude": "longitude", "value": "requests", "status": "status", "showGrid": true, "showCoordinates": true}
		w.Options.MapStyle = "editorial"
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 5,
			Columns: []RecordColumn{
				{Key: "location", Type: "string"}, {Key: "latitude", Type: "number"}, {Key: "longitude", Type: "number"},
				{Key: "requests", Type: "number"}, {Key: "status", Type: "string"},
			},
			Rows: [][]any{
				{"Sydney", -33.86, 151.21, 420.0, "ok"},
				{"Frankfurt", 50.11, 8.68, 310.0, "warning"},
				{"Virginia", 38.90, -77.04, 510.0, "ok"},
				{"Tokyo", 35.68, 139.69, 285.0, "ok"},
				{"Sao Paulo", -23.55, -46.63, 145.0, "critical"},
			},
		}}
	case "geo-heatmap":
		w.Config = map[string]any{"mode": "map", "label": "site", "latitude": "latitude", "longitude": "longitude", "value": "latency_ms", "aggregation": "mean", "radius": 18}
		w.Options.ColorRamp = "thermal"
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 6,
			Columns: []RecordColumn{
				{Key: "site", Type: "string"}, {Key: "latitude", Type: "number"}, {Key: "longitude", Type: "number"}, {Key: "latency_ms", Type: "number"},
			},
			Rows: [][]any{
				{"syd-1", -33.86, 151.21, 18.0},
				{"syd-2", -33.90, 151.18, 22.0},
				{"fra-1", 50.11, 8.68, 42.0},
				{"iad-1", 38.90, -77.04, 31.0},
				{"nrt-1", 35.68, 139.69, 55.0},
				{"gru-1", -23.55, -46.63, 88.0},
			},
		}}
	case "record-table", "records-bar", "records-line", "record-treemap":
		w.Data = WidgetData{State: "ready", Records: &RecordTable{
			Returned: 4,
			Columns:  []RecordColumn{{Key: "name", Type: "string"}, {Key: "value", Type: "number"}, {Key: "status", Type: "string"}},
			Rows:     [][]any{{"us-east", 420.0, "ok"}, {"eu-west", 280.0, "warning"}, {"ap-south", 190.0, "ok"}, {"sa-east", 95.0, "critical"}},
		}}
	default:
		w.Data = WidgetData{State: "ready", Series: metricSeries}
	}
	return w
}

// TestAll36RegisteredChartsRenderValidNonBlankPNGAndSVG exercises every registered
// chart type across populated, empty, error, adversarial, dark/light, and PNG/SVG modes,
// verifying non-blank rendered pixels inside every chart's plot body.
func TestAll36RegisteredChartsRenderValidNonBlankPNGAndSVG(t *testing.T) {
	specs := AllChartSpecs()
	require.Len(t, specs, 36, "expected 6 built-in types + 30 built-in plugins")

	for _, spec := range specs {
		t.Run(spec.ID, func(t *testing.T) {
			w := fixtureForChartSpec(spec)
			doc := Dashboard{ID: "conf-" + spec.ID, Title: "Conformance " + spec.ID, TimeRange: "1h", Widgets: []Widget{w}}

			for _, theme := range []string{"dark", "light"} {
				// PNG check + real non-blank pixel assertion.
				res, err := Render(doc, Request{Width: 640, Height: 360, Theme: theme, Scale: 1, WidgetID: w.ID, Format: "png"})
				require.NoError(t, err)
				require.Len(t, res.Widgets, 1)
				require.Equal(t, "ready", res.Widgets[0].State, "chart %s (%s) must render ready", spec.ID, theme)
				require.Equal(t, spec.Fidelity, res.Widgets[0].Fidelity)
				require.GreaterOrEqual(t, res.Widgets[0].DrawnElements, 2, "chart %s drew too few primitives", spec.ID)

				img, err := png.Decode(bytes.NewReader(res.Data))
				require.NoError(t, err)
				require.Equal(t, 640, img.Bounds().Dx())
				require.Equal(t, 360, img.Bounds().Dy())

				// Sample the widget's interior body pixels to prove the chart drew visible ink.
				b := res.Widgets[0].Bounds
				distinct := map[color.RGBA]struct{}{}
				for y := b.Y + 40; y < b.Y+b.Height-12; y += 3 {
					for x := b.X + 16; x < b.X+b.Width-16; x += 3 {
						r, g, bl, a := img.At(x, y).RGBA()
						distinct[color.RGBA{R: uint8((r >> 8) & 0xff), G: uint8((g >> 8) & 0xff), B: uint8((bl >> 8) & 0xff), A: uint8((a >> 8) & 0xff)}] = struct{}{}
						if len(distinct) >= 3 {
							break
						}
					}
					if len(distinct) >= 3 {
						break
					}
				}
				require.GreaterOrEqual(t, len(distinct), 3, "chart %s (%s) rendered a blank interior", spec.ID, theme)
			}

			// SVG well-formedness check.
			svgRes, err := Render(doc, Request{Width: 640, Height: 360, Theme: "dark", WidgetID: w.ID, Format: "svg"})
			require.NoError(t, err)
			var parsed any
			require.NoError(t, xml.Unmarshal(svgRes.Data, &parsed), "chart %s produced invalid SVG XML", spec.ID)

			// Empty state check.
			emptyW := w
			emptyW.Data = WidgetData{State: "empty"}
			emptyRes, err := Render(Dashboard{ID: "e", Widgets: []Widget{emptyW}}, Request{Width: 640, Height: 320, WidgetID: emptyW.ID})
			require.NoError(t, err)
			require.Equal(t, "empty", emptyRes.Widgets[0].State)

			// Error state check.
			errW := w
			errW.Data = WidgetData{State: "error", Error: "provider timeout"}
			errRes, err := Render(Dashboard{ID: "err", Widgets: []Widget{errW}}, Request{Width: 640, Height: 320, WidgetID: errW.ID})
			require.NoError(t, err)
			require.Equal(t, "error", errRes.Widgets[0].State)

			// Adversarial NaN/Inf/huge-title resilience check (must never panic).
			advW := w
			advW.Title = strings.Repeat("LongTitle_", 15)
			nan := math.NaN()
			inf := math.Inf(1)
			advW.Data.Series = []Series{{
				Name:    "adversarial",
				Last:    &Sample{Timestamp: 1, Value: nan},
				Min:     &nan,
				Max:     &inf,
				Mean:    &nan,
				History: []Sample{{Timestamp: 1, Value: nan}, {Timestamp: 2, Value: inf}, {Timestamp: 3, Value: -1e15}, {Timestamp: 4, Value: 1e15}},
			}}
			_, err = Render(Dashboard{ID: "adv", Widgets: []Widget{advW}}, Request{Width: 390, Theme: "dark", Format: "png"})
			require.NoError(t, err, "chart %s must survive adversarial inputs without panic or error", spec.ID)
		})
	}
}

// TestRepositoryExampleCatalogRendersWithoutPanicsOrOutOfBoundsGeometry loads every
// real example dashboard shipped in ui/packages/insights/src/repository-examples/catalog.json,
// verifies every single widget maps to a registered native renderer, and renders each
// dashboard cleanly in both PNG and SVG with strict bounding-box containment checks.
func TestRepositoryExampleCatalogRendersWithoutPanicsOrOutOfBoundsGeometry(t *testing.T) {
	catalogPath := filepath.Join("..", "..", "..", "ui", "packages", "insights", "src", "repository-examples", "catalog.json")
	raw, err := os.ReadFile(catalogPath) //nolint:gosec // fixed repository test fixture path
	require.NoError(t, err, "expected repository example catalog at %s", catalogPath)

	var entries []struct {
		ID     string `json:"id"`
		Sample struct {
			Dashboards []struct {
				ID          string `json:"id"`
				Title       string `json:"title"`
				Description string `json:"description"`
				TimeRange   string `json:"timeRange"`
				Widgets     []struct {
					ID       string         `json:"id"`
					Title    string         `json:"title"`
					Type     string         `json:"type"`
					PluginID string         `json:"pluginId"`
					Unit     string         `json:"unit"`
					Color    string         `json:"color"`
					Layout   Layout         `json:"layout"`
					Options  WidgetOptions  `json:"options"`
					Config   map[string]any `json:"config"`
				} `json:"widgets"`
			} `json:"dashboards"`
		} `json:"sample"`
	}
	require.NoError(t, json.Unmarshal(raw, &entries))
	require.NotEmpty(t, entries)

	totalWidgets := 0
	for _, entry := range entries {
		for _, sd := range entry.Sample.Dashboards {
			doc := Dashboard{
				ID:          sd.ID,
				Title:       sd.Title,
				Description: sd.Description,
				TimeRange:   sd.TimeRange,
			}
			for _, sw := range sd.Widgets {
				totalWidgets++
				kind := sw.Type
				if sw.PluginID != "" {
					kind = sw.PluginID
				}
				spec, ok := LookupChartSpec(kind)
				require.True(t, ok, "catalog dashboard %q widget %q uses unregistered chart kind %q", sd.ID, sw.ID, kind)

				fx := fixtureForChartSpec(spec)
				doc.Widgets = append(doc.Widgets, Widget{
					ID:       sw.ID,
					Title:    sw.Title,
					Type:     sw.Type,
					PluginID: sw.PluginID,
					Unit:     sw.Unit,
					Color:    sw.Color,
					Decimals: sw.Options.Decimals,
					Layout:   sw.Layout,
					Options:  sw.Options,
					Config:   sw.Config,
					Data:     fx.Data,
				})
			}

			// Render each catalog dashboard in SVG + PNG and verify geometric bounds.
			svgRes, err := Render(doc, Request{Width: 1512, Theme: "dark", Chrome: "canvas", Format: "svg"})
			require.NoError(t, err, "catalog SVG render failed for %s", sd.ID)
			var parsed any
			require.NoError(t, xml.Unmarshal(svgRes.Data, &parsed), "catalog SVG malformed for %s", sd.ID)
			require.Len(t, svgRes.Widgets, len(doc.Widgets))
			for _, rw := range svgRes.Widgets {
				require.NotEqual(t, FidelityFallback, rw.Fidelity, "catalog widget %s/%s unexpectedly fell back", sd.ID, rw.ID)
				require.GreaterOrEqual(t, rw.Bounds.X, 0)
				require.GreaterOrEqual(t, rw.Bounds.Y, 0)
				require.LessOrEqual(t, rw.Bounds.X+rw.Bounds.Width, svgRes.CSSWidth,
					"widget %s/%s overflows canvas width", sd.ID, rw.ID)
				require.LessOrEqual(t, rw.Bounds.Y+rw.Bounds.Height, svgRes.CSSHeight,
					"widget %s/%s overflows canvas height", sd.ID, rw.ID)
			}

			pngRes, err := Render(doc, Request{Width: 768, Theme: "light", Scale: 1, Format: "png"})
			require.NoError(t, err, "catalog PNG render failed for %s", sd.ID)
			cfg, err := png.DecodeConfig(bytes.NewReader(pngRes.Data))
			require.NoError(t, err, "catalog PNG decode failed for %s", sd.ID)
			require.Equal(t, 768, cfg.Width, "dashboard "+sd.ID)
		}
	}
	require.Greater(t, totalWidgets, 50, "expected repository catalog to cover dozens of real widgets")
}

// TestSeriesPalettesMatchTypeScriptSourceOfTruth verifies that the categorical light/dark
// slots and all 6 curated named palettes in theme.go match ui/packages/insights/src/series-palette.ts
// hex-for-hex so visual themes never silently diverge between React and Go renders.
func TestSeriesPalettesMatchTypeScriptSourceOfTruth(t *testing.T) {
	tsPath := filepath.Join("..", "..", "..", "ui", "packages", "insights", "src", "series-palette.ts")
	raw, err := os.ReadFile(tsPath) //nolint:gosec // fixed repository source-of-truth path
	require.NoError(t, err)
	src := string(raw)

	extractHexList := func(label string) []string {
		t.Helper()
		re := regexp.MustCompile(`(?m)\b` + regexp.QuoteMeta(label) + `\s*:\s*\[([^\]]+)\]`)
		m := re.FindStringSubmatch(src)
		require.Len(t, m, 2, "could not find palette %q in series-palette.ts", label)
		hexRe := regexp.MustCompile(`#[0-9a-fA-F]{6}`)
		got := hexRe.FindAllString(m[1], -1)
		require.Len(t, got, 8, "palette %q must define 8 hex slots", label)
		for i := range got {
			got[i] = strings.ToLower(got[i])
		}
		return got
	}

	toHexSlice := func(cols [8]color.NRGBA) []string {
		out := make([]string, 8)
		for i, c := range cols {
			out[i] = strings.ToLower(SVGColor(c))
		}
		return out
	}

	require.Equal(t, extractHexList("light"), toHexSlice(lightTheme.Series), "light Theme.Series drifted from series-palette.ts")
	require.Equal(t, extractHexList("dark"), toHexSlice(darkTheme.Series), "dark Theme.Series drifted from series-palette.ts")
	for name, cols := range namedPalettes {
		require.Equal(t, extractHexList(name), toHexSlice(cols), "namedPalettes[%q] drifted from series-palette.ts", name)
	}
}

func TestValidateDashboardFlagsDriftAndInvalidLayout(t *testing.T) {
	doc := Dashboard{
		ID: "bad",
		Widgets: []Widget{
			{ID: "dup", Type: "stat", Layout: Layout{X: 0, Y: 0, W: 3, H: 2}},
			{ID: "dup", Type: "plugin", PluginID: "mystery-chart", Layout: Layout{X: 10, Y: 0, W: 4, H: 2},
				Options: WidgetOptions{Palette: "neon", Curve: "wobbly", GridStyle: "zigzag"}},
		},
	}
	issues := ValidateDashboard(doc)
	rules := map[string]bool{}
	for _, iss := range issues {
		rules[iss.Rule] = true
	}
	require.True(t, rules["widget.duplicate-id"])
	require.True(t, rules["chart.unregistered-kind"])
	require.True(t, rules["layout.grid-bounds"])
	require.True(t, rules["options.unknown-palette"])
	require.True(t, rules["options.unknown-curve"])
	require.True(t, rules["options.unknown-grid-style"])

	// Valid showcase dashboard produces zero validation issues.
	require.Empty(t, ValidateDashboard(sampleShowcaseDashboard()))
}

func TestAssignSeriesColorsMatchesTypeScriptAlgorithm(t *testing.T) {
	th := ThemeFor("dark")

	// Well-known roles reserve their canonical slots from SERIES_ROLE_SLOT:
	// status=5xx -> server-error (slot 6), quantile=0.99 -> p99 (slot 1), status=2xx -> success (slot 4).
	series := []Series{
		{Name: "5xx", Labels: map[string]string{"status_code": "5xx"}},
		{Name: "p99", Labels: map[string]string{"quantile": "0.99"}},
		{Name: "2xx", Labels: map[string]string{"http_status": "2xx"}},
		{Name: "custom", Labels: map[string]string{"env": "prod"}},
	}
	w := Widget{
		Options: WidgetOptions{
			SeriesColors: []SeriesColorRule{
				{Label: "env", Value: "prod", Color: "#112233"},
			},
		},
	}
	cols := AssignSeriesColors(th, w, series)
	require.Len(t, cols, 4)
	require.Equal(t, th.Series[6], cols[0], "5xx must map to server-error slot 6")
	require.Equal(t, th.Series[1], cols[1], "quantile=0.99 must map to p99 slot 1")
	require.Equal(t, th.Series[4], cols[2], "2xx must map to success slot 4")
	require.Equal(t, mustHex("#112233"), cols[3], "authored seriesColors rule must override")

	// A lone series is the lead one: the ink slot, whatever its name.
	lone := AssignSeriesColors(th, Widget{}, []Series{{Name: "checkout", Labels: map[string]string{"service": "checkout"}}})
	require.Equal(t, th.Series[0], lone[0])

	// Order independence in "name" mode: reversing series keeps identical colors per identity.
	rev := []Series{series[3], series[2], series[1], series[0]}
	revCols := AssignSeriesColors(th, w, rev)
	require.Equal(t, cols[0], revCols[3])
	require.Equal(t, cols[1], revCols[2])
	require.Equal(t, cols[2], revCols[1])
	require.Equal(t, cols[3], revCols[0])
}

// The defaults a chart takes when its author sets nothing are the React renderer's own.
func TestMarkDefaultsMatchTypeScriptSourceOfTruth(t *testing.T) {
	src, err := os.ReadFile("../../../ui/packages/insights/src/chart-kit/defaults.ts")
	require.NoError(t, err)
	for key, want := range map[string]float64{
		"leadLine": leadLineWidth, "line": lineWidth, "smallLine": smallLineWidth,
		"barRadius": markRadius, "barGap": barGapShare, "axisText": axisTextSize,
	} {
		m := regexp.MustCompile(`(?m)^\s*` + key + `: ([\d.]+),`).FindSubmatch(src)
		require.Len(t, m, 2, "MARKS.%s", key)
		got, err := strconv.ParseFloat(string(m[1]), 64)
		require.NoError(t, err)
		require.InDelta(t, got, want, 1e-9, "MARKS.%s", key)
	}
}
