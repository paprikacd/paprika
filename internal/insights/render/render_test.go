package render

import (
	"bytes"
	"encoding/xml"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/testutil"
)

func sampleShowcaseDashboard() Dashboard {
	now := float64(time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC).UnixMilli())
	makeWave := func(base, amp, phase float64, n int) []Sample {
		pts := make([]Sample, n)
		for i := 0; i < n; i++ {
			ts := now - float64(n-1-i)*120_000
			v := base + amp*math.Sin(float64(i)*0.45+phase) + amp*0.35*math.Cos(float64(i)*0.9)
			pts[i] = Sample{Timestamp: ts, Value: math.Max(0, v)}
		}
		return pts
	}
	fPtr := func(v float64) *float64 { return &v }
	boolPtr := func(v bool) *bool { return &v }

	reqHist := makeWave(4200, 680, 0.2, 28)
	errHist := makeWave(0.18, 0.08, 1.4, 28)
	p95Hist := makeWave(46, 14, 0.8, 28)
	p99Hist := makeWave(112, 34, 1.1, 28)
	p50Hist := makeWave(18, 5, 0.3, 28)
	cpuAPI := makeWave(38, 12, 0.1, 24)
	cpuCtrl := makeWave(26, 9, 1.2, 24)
	cpuRepo := makeWave(19, 7, 2.3, 24)

	return Dashboard{
		ID:          "paprika-control-plane",
		Title:       "Paprika Control Plane · Production Fleet",
		Description: "Live reconciliation latency, admission throughput, SLO error budget, and trace health across omega clusters.",
		TimeRange:   "1h",
		Widgets: []Widget{
			{
				ID: "kpi-rps", Title: "Request Throughput", Type: "stat", Unit: "req/s",
				Layout:  Layout{X: 0, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{Palette: "paprika", ShowSparkline: boolPtr(true)},
				Data: WidgetData{
					State:      "ready",
					Comparison: &Comparison{State: "ok", Window: "24h", Percent: fPtr(8.4), Direction: "up", Assessment: "better"},
					Series:     []Series{{Name: "rps", Last: &reqHist[len(reqHist)-1], History: reqHist}},
				},
			},
			{
				ID: "kpi-err", Title: "Error Rate", Type: "stat", Unit: "%",
				Layout:  Layout{X: 3, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{ShowSparkline: boolPtr(true)},
				Data: WidgetData{
					State:      "ready",
					Threshold:  &MatchedThreshold{Status: "ok", Label: "Within SLO"},
					Comparison: &Comparison{State: "ok", Window: "24h", Percent: fPtr(-12.5), Direction: "down", Assessment: "better"},
					Series:     []Series{{Name: "err", Last: &errHist[len(errHist)-1], History: errHist}},
				},
			},
			{
				ID: "kpi-p95", Title: "Reconcile p95", Type: "stat", Unit: "ms",
				Layout:  Layout{X: 6, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{ShowStatBar: true, Min: fPtr(0), Max: fPtr(100), ShowSparkline: boolPtr(true)},
				Data: WidgetData{
					State:      "ready",
					Attention:  "warning",
					Threshold:  &MatchedThreshold{Status: "warning", Label: "Elevated"},
					Comparison: &Comparison{State: "ok", Window: "1h", Percent: fPtr(14.2), Direction: "up", Assessment: "worse"},
					Series:     []Series{{Name: "p95", Last: &p95Hist[len(p95Hist)-1], History: p95Hist}},
				},
			},
			{
				ID: "slo-api", Title: "API Availability SLO", Type: "plugin", PluginID: "slo-summary", Unit: "%",
				Layout: Layout{X: 9, Y: 0, W: 3, H: 2},
				Data: WidgetData{
					State: "ready",
					SLO: &SLOSummary{
						State: "meeting", Objective: 99.9, Period: "30d",
						Groups: []SLOGroup{
							{Label: "api-server", State: "meeting", Availability: fPtr(99.962), BudgetRemaining: fPtr(68.4)},
							{Label: "gateway", State: "meeting", Availability: fPtr(99.985), BudgetRemaining: fPtr(85.0)},
						},
					},
				},
			},
			{
				ID: "ts-latency", Title: "Controller Latency Percentiles", Type: "timeseries", Unit: "ms",
				Layout: Layout{X: 0, Y: 2, W: 8, H: 4},
				Options: WidgetOptions{
					Palette:   "vivid",
					GridStyle: "dashed",
					Thresholds: []ThresholdBand{
						{Value: 130, Status: "warning", Label: "p99 warn"},
					},
				},
				Data: WidgetData{
					State: "ready",
					Series: []Series{
						{Name: "p50", Last: &p50Hist[len(p50Hist)-1], History: p50Hist},
						{Name: "p95", Last: &p95Hist[len(p95Hist)-1], History: p95Hist},
						{Name: "p99", Last: &p99Hist[len(p99Hist)-1], History: p99Hist},
					},
				},
			},
			{
				ID: "gauge-cpu", Title: "Cluster CPU Headroom", Type: "plugin", PluginID: "threshold-gauge", Unit: "%",
				Layout: Layout{X: 8, Y: 2, W: 4, H: 4},
				Options: WidgetOptions{
					Min: fPtr(0), Max: fPtr(100),
					Thresholds: []ThresholdBand{
						{Value: 70, Status: "warning"},
						{Value: 90, Status: "critical"},
					},
				},
				Data: WidgetData{
					State:     "ready",
					Threshold: &MatchedThreshold{Status: "warning", Label: "Warm · 74%"},
					Series:    []Series{{Name: "cpu", Last: &Sample{Timestamp: now, Value: 74.2}}},
				},
			},
			{
				ID: "stacked-cpu", Title: "CPU by Component (Stacked)", Type: "plugin", PluginID: "stacked-timeseries", Unit: "%",
				Layout:  Layout{X: 0, Y: 6, W: 6, H: 4},
				Options: WidgetOptions{Palette: "ocean", Stacked: true},
				Data: WidgetData{
					State: "ready",
					Series: []Series{
						{Name: "api-server", Last: &cpuAPI[len(cpuAPI)-1], History: cpuAPI},
						{Name: "controller-manager", Last: &cpuCtrl[len(cpuCtrl)-1], History: cpuCtrl},
						{Name: "repo-server", Last: &cpuRepo[len(cpuRepo)-1], History: cpuRepo},
					},
				},
			},
			{
				ID: "scatter-workloads", Title: "Workload Risk Quadrant", Type: "plugin", PluginID: "scatter-quadrant", Unit: "ms",
				Layout:  Layout{X: 6, Y: 6, W: 6, H: 4},
				Options: WidgetOptions{ColorRamp: "thermal"},
				Config:  map[string]any{"xField": "rps", "yField": "p99_ms", "sizeField": "errors", "labelField": "service", "xSplit": 180.0, "ySplit": 90.0},
				Data: WidgetData{
					State: "ready",
					Records: &RecordTable{
						Returned: 6,
						Columns: []RecordColumn{
							{Key: "service", Label: "Service", Type: "string"},
							{Key: "rps", Label: "RPS", Type: "number"},
							{Key: "p99_ms", Label: "p99", Type: "number", Unit: "ms"},
							{Key: "errors", Label: "Errors", Type: "number"},
						},
						Rows: [][]any{
							{"checkout-api", 290.0, 148.0, 42.0},
							{"auth-edge", 320.0, 42.0, 6.0},
							{"search-idx", 220.0, 118.0, 28.0},
							{"billing-worker", 95.0, 126.0, 14.0},
							{"catalog-svc", 140.0, 34.0, 4.0},
							{"notif-relay", 60.0, 58.0, 9.0},
						},
					},
				},
			},
			{
				ID: "traces-slow", Title: "Slowest Reconciliation Traces", Type: "traces",
				Layout: Layout{X: 0, Y: 10, W: 6, H: 4},
				Data: WidgetData{
					State: "ready",
					Traces: &TraceData{
						Returned:     148,
						StatusCounts: map[string]int{"ok": 141, "error": 7},
						Examples: []TraceExample{
							{TraceID: "t1", Service: "controller", Operation: "ReconcileApplication/checkout", Status: "error", DurationMs: 412},
							{TraceID: "t2", Service: "repo-server", Operation: "RenderHelmChart/payments", Status: "ok", DurationMs: 285},
							{TraceID: "t3", Service: "api-server", Operation: "QueryDashboard/fleet", Status: "ok", DurationMs: 194},
							{TraceID: "t4", Service: "gateway", Operation: "PrometheusRangeQuery", Status: "ok", DurationMs: 132},
							{TraceID: "t5", Service: "controller", Operation: "DiffLiveManifests/edge", Status: "ok", DurationMs: 88},
						},
					},
				},
			},
			{
				ID: "table-apps", Title: "Managed Applications Status", Type: "plugin", PluginID: "record-table",
				Layout: Layout{X: 6, Y: 10, W: 6, H: 4},
				Data: WidgetData{
					State: "ready",
					Records: &RecordTable{
						Returned: 14,
						Columns: []RecordColumn{
							{Key: "app", Label: "Application", Type: "string"},
							{Key: "status", Label: "Status", Type: "string"},
							{Key: "out_of_sync", Label: "Drift", Type: "number"},
							{Key: "p95_ms", Label: "Sync p95", Type: "number", Unit: "ms"},
						},
						Rows: [][]any{
							{"checkout-prod", "warning", 1.0, 148.0},
							{"deephost-core", "ok", 0.0, 34.0},
							{"payments-v2", "ok", 0.0, 41.0},
							{"edge-gateway", "critical", 3.0, 290.0},
							{"observability", "ok", 0.0, 28.0},
						},
					},
				},
			},
		},
	}
}

func TestRenderDashboardPNGAndSVG(t *testing.T) {
	doc := sampleShowcaseDashboard()
	att := &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Warning: 1}
	vars := map[string]string{"cluster": "omega-vke", "env": "production"}

	for _, tc := range []struct {
		name   string
		theme  string
		scale  int
		width  int
		format string
	}{
		{name: "dark-2x-desktop", theme: "dark", scale: 2, width: 1512, format: "png"},
		{name: "light-2x-desktop", theme: "light", scale: 2, width: 1512, format: "png"},
		{name: "dark-1x-mobile", theme: "dark", scale: 1, width: 390, format: "png"},
		{name: "dark-svg", theme: "dark", scale: 1, width: 1512, format: "svg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Render(doc, Request{
				Width:      tc.width,
				Theme:      tc.theme,
				Chrome:     "canvas",
				Scale:      tc.scale,
				Format:     tc.format,
				RangeLabel: "Last 1h",
				Variables:  vars,
				Attention:  att,
			})
			require.NoError(t, err)
			require.NotEmpty(t, res.Data)
			require.Equal(t, tc.width, res.CSSWidth)
			require.Greater(t, res.CSSHeight, 300)
			require.Len(t, res.Widgets, len(doc.Widgets))

			if tc.format == "png" {
				require.Equal(t, "image/png", res.MIMEType)
				cfg, err := png.DecodeConfig(bytes.NewReader(res.Data))
				require.NoError(t, err)
				require.Equal(t, tc.width*tc.scale, cfg.Width)
				require.Equal(t, res.PixelHeight, cfg.Height)
			} else {
				require.Equal(t, "image/svg+xml", res.MIMEType)
				require.True(t, bytes.HasPrefix(res.Data, []byte("<svg ")))
				var root any
				require.NoError(t, xml.Unmarshal(res.Data, &root), "SVG must be well-formed XML")
			}

			if outDir := os.Getenv("PAPRIKA_WRITE_RENDER_SAMPLES"); outDir != "" {
				ext := tc.format
				require.NoError(t, os.WriteFile(filepath.Join(outDir, tc.name+"."+ext), res.Data, 0o600)) //nolint:gosec // optional developer visual sample export directory
			}
		})
	}
}

// TestRenderDashboardPNG_AllocRegression locks in the rasterizer allocation
// budget (optimized down from ~225k allocs/board to ~4.3k allocs/board).
func TestRenderDashboardPNG_AllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")

	doc := sampleShowcaseDashboard()
	req := Request{
		Width:      1512,
		Theme:      "dark",
		Chrome:     "canvas",
		Scale:      1,
		Format:     "png",
		RangeLabel: "Last 1h",
		Variables:  map[string]string{"cluster": "omega-vke", "env": "production"},
		Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Warning: 1},
	}

	// Warm up font/glyph/rasterizer caches.
	res, err := Render(doc, req)
	require.NoError(t, err)
	require.NotEmpty(t, res.Data)

	testutil.AssertMaxAllocs(t, 2, 8000, "Render(PNG)", func() {
		out, rerr := Render(doc, req)
		if rerr != nil || len(out.Data) == 0 {
			t.Fatalf("unexpected render failure: %v", rerr)
		}
	})
}

func TestByteBufPool_NoEmptyPoisoning(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")

	p := byteBufPool{maxBytes: 1 << 20}
	buf, slot := p.borrow(64 * 1024)
	p.release(buf, slot)

	testutil.AssertMaxAllocs(t, 50, 0, "warm byteBufPool borrow/release", func() {
		b, s := p.borrow(64 * 1024)
		p.release(b, s)
	})
}

func BenchmarkRenderDashboardPNG(b *testing.B) {
	doc := sampleShowcaseDashboard()
	req := Request{
		Width:      1512,
		Theme:      "dark",
		Chrome:     "canvas",
		Scale:      1,
		Format:     "png",
		RangeLabel: "Last 1h",
		Variables:  map[string]string{"cluster": "omega-vke", "env": "production"},
		Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Warning: 1},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := Render(doc, req)
		if err != nil || len(res.Data) == 0 {
			b.Fatalf("render failed: %v", err)
		}
	}
}

func TestRenderSingleChartAndExtraVisualizations(t *testing.T) {
	doc := sampleShowcaseDashboard()
	pad := 20
	res, err := Render(doc, Request{
		Width:    960,
		Height:   480,
		Theme:    "dark",
		Chrome:   "card",
		Scale:    2,
		Padding:  &pad,
		WidgetID: "ts-latency",
		Format:   "png",
	})
	require.NoError(t, err)
	cfg, err := png.DecodeConfig(bytes.NewReader(res.Data))
	require.NoError(t, err)
	require.Equal(t, 1920, cfg.Width)
	require.Equal(t, 960, cfg.Height)
	require.Len(t, res.Widgets, 1)
	require.Equal(t, "ts-latency", res.Widgets[0].ID)

	if outDir := os.Getenv("PAPRIKA_WRITE_RENDER_SAMPLES"); outDir != "" {
		require.NoError(t, os.WriteFile(filepath.Join(outDir, "single-chart-2x.png"), res.Data, 0o600)) //nolint:gosec // optional developer visual sample export directory
	}

	// Verify extra chart families: pie, bar, histogram, box-plot, heatmap, treemap, lock-tree, empty, error.
	extraDoc := Dashboard{
		ID: "extra-viz", Title: "Extended Native Visualizations", TimeRange: "6h",
		Widgets: []Widget{
			{
				ID: "pie", Title: "Traffic Share", Type: "pie", Unit: "req/s", Layout: Layout{X: 0, Y: 0, W: 4, H: 4},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "api-v2", Last: &Sample{Value: 540}},
					{Name: "mcp", Last: &Sample{Value: 260}},
					{Name: "webhooks", Last: &Sample{Value: 120}},
					{Name: "internal", Last: &Sample{Value: 80}},
				}},
			},
			{
				ID: "hist", Title: "Latency Histogram", Type: "plugin", PluginID: "histogram", Unit: "ms", Layout: Layout{X: 4, Y: 0, W: 4, H: 4},
				Data: WidgetData{State: "ready", Records: &RecordTable{
					Returned: 8,
					Columns:  []RecordColumn{{Key: "bucket", Type: "string"}, {Key: "count", Type: "number"}},
					Rows:     [][]any{{"10ms", 120.0}, {"25ms", 340.0}, {"50ms", 420.0}, {"100ms", 210.0}, {"250ms", 85.0}, {"500ms", 28.0}, {"1s", 11.0}},
				}},
			},
			{
				ID: "box", Title: "Pod Latency Distribution", Type: "plugin", PluginID: "box-plot", Unit: "ms", Layout: Layout{X: 8, Y: 0, W: 4, H: 4},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "us-east", History: []Sample{{Value: 12}, {Value: 18}, {Value: 24}, {Value: 32}, {Value: 58}}},
					{Name: "eu-west", History: []Sample{{Value: 16}, {Value: 25}, {Value: 31}, {Value: 44}, {Value: 72}}},
					{Name: "ap-south", History: []Sample{{Value: 22}, {Value: 36}, {Value: 48}, {Value: 64}, {Value: 96}}},
				}},
			},
			{
				ID: "heat", Title: "CPU Throttle Heatmap", Type: "heatmap", Unit: "%", Layout: Layout{X: 0, Y: 4, W: 4, H: 4},
				Options: WidgetOptions{ColorRamp: "viridis"},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "api-0", History: []Sample{{Value: 4}, {Value: 12}, {Value: 28}, {Value: 42}, {Value: 18}, {Value: 9}}},
					{Name: "api-1", History: []Sample{{Value: 8}, {Value: 22}, {Value: 65}, {Value: 82}, {Value: 44}, {Value: 15}}},
					{Name: "ctrl-0", History: []Sample{{Value: 2}, {Value: 6}, {Value: 14}, {Value: 19}, {Value: 11}, {Value: 5}}},
				}},
			},
			{
				ID: "tree", Title: "Memory Footprint Treemap", Type: "plugin", PluginID: "record-treemap", Unit: "MiB", Layout: Layout{X: 4, Y: 4, W: 4, H: 4},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "prometheus", Last: &Sample{Value: 1840}},
					{Name: "tempo", Last: &Sample{Value: 920}},
					{Name: "controller", Last: &Sample{Value: 512}},
					{Name: "api-server", Last: &Sample{Value: 256}},
					{Name: "gateway", Last: &Sample{Value: 180}},
				}},
			},
			{
				ID: "topo", Title: "DB Lock Tree", Type: "plugin", PluginID: "lock-tree", Unit: "ms", Layout: Layout{X: 8, Y: 4, W: 4, H: 4},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "tx-8841 (blocker)", Last: &Sample{Value: 1420}},
					{Name: "tx-8845 (orders)", Last: &Sample{Value: 680}},
					{Name: "tx-8849 (inventory)", Last: &Sample{Value: 510}},
					{Name: "tx-8852 (audit)", Last: &Sample{Value: 220}},
				}},
			},
			{ID: "empty-w", Title: "Unbound Series", Type: "timeseries", Layout: Layout{X: 0, Y: 8, W: 6, H: 2}, Data: WidgetData{State: "empty"}},
			{ID: "err-w", Title: "Broken Provider", Type: "timeseries", Layout: Layout{X: 6, Y: 8, W: 6, H: 2}, Data: WidgetData{State: "error", Error: "provider timeout after 15s"}},
		},
	}
	extraRes, err := Render(extraDoc, Request{Width: 1512, Theme: "dark", Scale: 2, Format: "png"})
	require.NoError(t, err)
	require.Len(t, extraRes.Widgets, 8)
	require.Equal(t, "empty", extraRes.Widgets[6].State)
	require.Equal(t, "error", extraRes.Widgets[7].State)
	if outDir := os.Getenv("PAPRIKA_WRITE_RENDER_SAMPLES"); outDir != "" {
		require.NoError(t, os.WriteFile(filepath.Join(outDir, "extra-viz-2x.png"), extraRes.Data, 0o600)) //nolint:gosec // optional developer visual sample export directory
	}
}

func TestRenderConcurrentSafety(t *testing.T) {
	doc := sampleShowcaseDashboard()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			theme := "dark"
			format := "png"
			if idx%2 == 1 {
				theme = "light"
			}
			if idx == 5 {
				format = "svg"
			}
			res, err := Render(doc, Request{Width: 768, Theme: theme, Scale: 1, Format: format})
			require.NoError(t, err)
			require.NotEmpty(t, res.Data)
		}(i)
	}
	wg.Wait()
}

func sampleRichGammaStylingShowcase() Dashboard {
	now := float64(time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC).UnixMilli())
	wave := func(base, amp, phase float64, n int) []Sample {
		pts := make([]Sample, n)
		for i := 0; i < n; i++ {
			ts := now - float64(n-1-i)*180_000
			pts[i] = Sample{Timestamp: ts, Value: math.Max(1, base+amp*math.Sin(float64(i)*0.5+phase))}
		}
		return pts
	}
	fPtr := func(v float64) *float64 { return &v }
	bPtr := func(v bool) *bool { return &v }

	hRec := wave(40.8, 8.5, 0.3, 24)
	hStale := wave(1.0, 0.2, 0.0, 12)
	hDrift := wave(3.0, 1.0, 1.0, 12)
	hLat50 := wave(18, 4, 0.2, 20)
	hLat95 := wave(54, 15, 0.8, 20)
	hLat99 := wave(124, 30, 1.4, 20)
	hS1 := wave(32, 9, 0.1, 20)
	hS2 := wave(22, 6, 1.3, 20)
	hS3 := wave(14, 5, 2.5, 20)

	return Dashboard{
		ID:          "gamma-styling-showcase",
		Title:       "Paprika Control Plane · Full Gamma Styling Parity",
		Description: "Stat icons & accent cards, curved pipeline DAG, multi-group SLO table, gradient table gauges, LCD arcs, pie callouts, radar map, and streamgraph.",
		TimeRange:   "6h",
		Widgets: []Widget{
			{
				ID: "st-stale", Title: "Stale Applications", Type: "stat", Layout: Layout{X: 0, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{StatIcon: "activity", ShowSparkline: bPtr(false)},
				Data: WidgetData{
					State: "ready", Threshold: &MatchedThreshold{Status: "warning", Label: "Warning"},
					Comparison: &Comparison{State: "ok", Window: "6h", Percent: fPtr(0), Direction: "flat"},
					Series:     []Series{{Name: "stale", Last: &Sample{Timestamp: now, Value: 1}, History: hStale}},
				},
			},
			{
				ID: "st-drift", Title: "Out-Of-Sync Resources", Type: "stat", Layout: Layout{X: 3, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{StatIcon: "target", SparklinePlacement: "background"},
				Data: WidgetData{
					State: "ready", Threshold: &MatchedThreshold{Status: "warning", Label: "Warning"},
					Comparison: &Comparison{State: "ok", Window: "6h", Percent: fPtr(12.5), Direction: "up", Assessment: "worse"},
					Series:     []Series{{Name: "drift", Last: &Sample{Timestamp: now, Value: 3}, History: hDrift}},
				},
			},
			{
				ID: "st-retries", Title: "Retries Exhausted", Type: "stat", Layout: Layout{X: 6, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{StatIcon: "shield", StatTone: "subtle-fill", ShowSparkline: bPtr(false)},
				Data: WidgetData{
					State: "ready", Threshold: &MatchedThreshold{Status: "ok", Label: "Healthy"},
					Comparison: &Comparison{State: "ok", Window: "6h", Percent: fPtr(0), Direction: "flat", Assessment: "better"},
					Series:     []Series{{Name: "retries", Last: &Sample{Timestamp: now, Value: 0}}},
				},
			},
			{
				ID: "st-rate", Title: "Reconciles / sec", Type: "stat", Unit: "/s", Color: "#0c8d9e",
				Layout:  Layout{X: 9, Y: 0, W: 3, H: 2},
				Options: WidgetOptions{StatIcon: "activity", StatTone: "accent", SparklinePlacement: "side"},
				Data: WidgetData{
					State:      "ready",
					Comparison: &Comparison{State: "ok", Window: "6h", Percent: fPtr(37.5), Direction: "up", Assessment: "better"},
					Series:     []Series{{Name: "reconciles", Last: &hRec[len(hRec)-1], History: hRec}},
				},
			},
			{
				ID: "pipe", Title: "GitOps Promotion & Reconciliation Flow",
				Description: "End-to-end GitOps pipeline from Git Upstream through Canary Gate to Production Fleet.",
				Type:        "plugin", PluginID: "pipeline-topology", Unit: "req/s",
				Layout:  Layout{X: 0, Y: 2, W: 7, H: 4},
				Options: WidgetOptions{PipelineStyle: "flow", Palette: "ocean"},
				Config:  map[string]any{"source": "src", "target": "dst", "value": "rate", "status": "status"},
				Data: WidgetData{State: "ready", Records: &RecordTable{
					Returned: 5,
					Columns:  []RecordColumn{{Key: "src", Type: "string"}, {Key: "dst", Type: "string"}, {Key: "rate", Type: "number"}, {Key: "status", Type: "string"}},
					Rows: [][]any{
						{"Git Upstream", "Repo Server", 184.0, "ok"},
						{"Repo Server", "Controller", 184.0, "ok"},
						{"Controller", "Dev Stage", 96.0, "ok"},
						{"Controller", "Canary Gate", 62.0, "warning"},
						{"Canary Gate", "Prod Fleet", 48.0, "ok"},
					},
				}},
			},
			{
				ID: "slo-multi", Title: "30-Day Controller Reconcile SLOs", Type: "plugin", PluginID: "slo-summary", Unit: "%",
				Layout: Layout{X: 7, Y: 2, W: 5, H: 4},
				Data: WidgetData{State: "ready", SLO: &SLOSummary{
					State: "breaching", Objective: 99.9, Period: "30d",
					Groups: []SLOGroup{
						{Label: "release", State: "breaching", Availability: fPtr(99.86), BudgetRemaining: fPtr(-41.2)},
						{Label: "application", State: "meeting", Availability: fPtr(99.92), BudgetRemaining: fPtr(18.9)},
						{Label: "stage", State: "meeting", Availability: fPtr(99.92), BudgetRemaining: fPtr(24.1)},
						{Label: "cluster", State: "meeting", Availability: fPtr(99.95), BudgetRemaining: fPtr(48.8)},
					},
				}},
			},
			{
				ID: "ts-table-legend", Title: "Step Latency with Tabular Legend & GridX", Type: "timeseries", Unit: "ms",
				Layout: Layout{X: 0, Y: 6, W: 7, H: 4},
				Options: WidgetOptions{
					Curve: "step", GridX: true, GridStyle: "dashed", LegendStats: true, YAxisLabel: "Latency (ms)",
					ReferenceLines: []ReferenceLine{{Value: 135, Label: "SLO 135ms", Color: "#e86518"}},
				},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "p50", Labels: map[string]string{"quantile": "0.5"}, Last: &hLat50[len(hLat50)-1], Mean: fPtr(18.4), Max: fPtr(22.1), History: hLat50},
					{Name: "p95", Labels: map[string]string{"quantile": "0.95"}, Last: &hLat95[len(hLat95)-1], Mean: fPtr(54.2), Max: fPtr(69.0), History: hLat95},
					{Name: "p99", Labels: map[string]string{"quantile": "0.99"}, Last: &hLat99[len(hLat99)-1], Mean: fPtr(122.0), Max: fPtr(154.0), History: hLat99},
				}},
			},
			{
				ID: "pie-callouts", Title: "Traffic Share (Callout Leaders)", Type: "plugin", PluginID: "pie", Unit: "req/s",
				Layout:  Layout{X: 7, Y: 6, W: 5, H: 4},
				Options: WidgetOptions{Palette: "vivid", PieCallout: true},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "api-v2", Last: &Sample{Value: 540}},
					{Name: "observe-mcp", Last: &Sample{Value: 260}},
					{Name: "webhooks", Last: &Sample{Value: 120}},
					{Name: "internal", Last: &Sample{Value: 80}},
				}},
			},
			{
				ID: "tbl-gauges", Title: "Application Drift & Reconcile Lag (Gradient Gauges)", Type: "plugin", PluginID: "record-table",
				Layout:  Layout{X: 0, Y: 10, W: 7, H: 4},
				Options: WidgetOptions{CellSize: "comfortable", TableDisplay: "gradient-gauge", RecordStatusStyle: "solid", ColorRamp: "thermal"},
				Config:  map[string]any{"showRowNumbers": true},
				Data: WidgetData{State: "ready", Records: &RecordTable{
					Returned: 8,
					Columns: []RecordColumn{
						{Key: "app", Label: "Application", Type: "string"},
						{Key: "phase", Label: "Phase", Type: "string"},
						{Key: "lag_ms", Label: "Reconcile Lag", Type: "number", Unit: "ms"},
					},
					Rows: [][]any{
						{"billing-ledger", "critical", 412.0},
						{"checkout-prod", "warning", 184.0},
						{"deephost-core", "ok", 34.0},
						{"edge-gateway", "ok", 28.0},
					},
				}},
			},
			{
				ID: "gauge-lcd", Title: "Cluster Headroom (LCD Arc)", Type: "plugin", PluginID: "threshold-gauge", Unit: "%",
				Layout: Layout{X: 7, Y: 10, W: 5, H: 4},
				Options: WidgetOptions{
					RecordGaugeMode: "lcd", Min: fPtr(0), Max: fPtr(100),
					Thresholds: []ThresholdBand{{Value: 65, Status: "warning"}, {Value: 85, Status: "critical"}},
				},
				Data: WidgetData{
					State: "ready", Threshold: &MatchedThreshold{Status: "warning", Label: "78% · Warm"},
					Series: []Series{{Name: "cpu", Last: &Sample{Timestamp: now, Value: 78.0}}},
				},
			},
			{
				ID: "map-radar", Title: "Global Satellite Mesh (Radar Map)", Type: "plugin", PluginID: "connection-map", Unit: "ms",
				Layout:  Layout{X: 0, Y: 14, W: 6, H: 4},
				Options: WidgetOptions{MapStyle: "radar", Palette: "ocean", MapShowLabels: bPtr(true)},
				Config:  map[string]any{"label": "cluster", "latitude": "lat", "longitude": "lon", "value": "rps", "status": "status"},
				Data: WidgetData{State: "ready", Records: &RecordTable{
					Returned: 5,
					Columns: []RecordColumn{
						{Key: "cluster", Type: "string"}, {Key: "lat", Type: "number"}, {Key: "lon", Type: "number"},
						{Key: "rps", Type: "number"}, {Key: "status", Type: "string"},
					},
					Rows: [][]any{
						{"omega-syd", -33.8, 151.2, 420.0, "ok"},
						{"edge-sfo", 37.7, -122.4, 310.0, "ok"},
						{"edge-fra", 50.1, 8.6, 260.0, "warning"},
						{"edge-nrt", 35.6, 139.7, 290.0, "ok"},
						{"edge-iad", 38.9, -77.0, 195.0, "critical"},
					},
				}},
			},
			{
				ID: "stream-sig", Title: "Signal Streamgraph (Silhouette)", Type: "plugin", PluginID: "streamgraph", Unit: "req/s",
				Layout:  Layout{X: 6, Y: 14, W: 6, H: 4},
				Options: WidgetOptions{Palette: "ember"},
				Data: WidgetData{State: "ready", Series: []Series{
					{Name: "metrics", Last: &hS1[len(hS1)-1], History: hS1},
					{Name: "logs", Last: &hS2[len(hS2)-1], History: hS2},
					{Name: "traces", Last: &hS3[len(hS3)-1], History: hS3},
				}},
			},
		},
	}
}

func TestRenderRichGammaStylingShowcase(t *testing.T) {
	doc := sampleRichGammaStylingShowcase()
	require.Empty(t, ValidateDashboard(doc))
	for _, theme := range []string{"dark", "light"} {
		res, err := Render(doc, Request{
			Width: 1512, Theme: theme, Chrome: "canvas", Scale: 2, Format: "png",
			RangeLabel: "Last 6h",
			Variables:  map[string]string{"cluster": "omega-vke"},
			Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Critical: 1, Warning: 2},
		})
		require.NoError(t, err)
		require.Len(t, res.Widgets, len(doc.Widgets))
		if outDir := os.Getenv("PAPRIKA_WRITE_RENDER_SAMPLES"); outDir != "" {
			require.NoError(t, os.WriteFile(filepath.Join(outDir, "styling-showcase-"+theme+"-2x.png"), res.Data, 0o600)) //nolint:gosec // optional developer visual sample export directory
		}
	}
}

func BenchmarkRenderShowcaseDashboard_PNG(b *testing.B) {
	doc := sampleShowcaseDashboard()
	req := Request{
		Width: 1440, Theme: "dark", Chrome: "canvas", Scale: 1, Format: "png",
		RangeLabel: "Last 6h",
		Variables:  map[string]string{"cluster": "omega-vke"},
		Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Critical: 1, Warning: 2},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := Render(doc, req)
		if err != nil || len(res.Data) == 0 {
			b.Fatalf("render png failed: %v", err)
		}
	}
}

func BenchmarkRenderShowcaseDashboard_SVG(b *testing.B) {
	doc := sampleShowcaseDashboard()
	req := Request{
		Width: 1440, Theme: "dark", Chrome: "canvas", Scale: 1, Format: "svg",
		RangeLabel: "Last 6h",
		Variables:  map[string]string{"cluster": "omega-vke"},
		Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Critical: 1, Warning: 2},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := Render(doc, req)
		if err != nil || len(res.Data) == 0 {
			b.Fatalf("render svg failed: %v", err)
		}
	}
}

func BenchmarkRenderRichShowcaseDashboard_PNG(b *testing.B) {
	doc := sampleRichGammaStylingShowcase()
	req := Request{
		Width: 1440, Theme: "dark", Chrome: "canvas", Scale: 1, Format: "png",
		RangeLabel: "Last 6h",
		Variables:  map[string]string{"cluster": "omega-vke"},
		Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Critical: 1, Warning: 2},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := Render(doc, req)
		if err != nil || len(res.Data) == 0 {
			b.Fatalf("render png failed: %v", err)
		}
	}
}

func BenchmarkRenderRichShowcaseDashboard_SVG(b *testing.B) {
	doc := sampleRichGammaStylingShowcase()
	req := Request{
		Width: 1440, Theme: "dark", Chrome: "canvas", Scale: 1, Format: "svg",
		RangeLabel: "Last 6h",
		Variables:  map[string]string{"cluster": "omega-vke"},
		Attention:  &AttentionSummary{Widgets: len(doc.Widgets), Checked: len(doc.Widgets), Critical: 1, Warning: 2},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := Render(doc, req)
		if err != nil || len(res.Data) == 0 {
			b.Fatalf("render svg failed: %v", err)
		}
	}
}
