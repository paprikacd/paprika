package render

import (
	"math"
	"sort"
)

// Dashboard describes a saved dashboard enriched with live query observations
// for native server-side PNG or SVG rendering.
type Dashboard struct {
	ID          string
	Title       string
	Description string
	TimeRange   string
	Widgets     []Widget
}

// Layout mirrors the 12-column Insights dashboard grid coordinates.
type Layout struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// ThresholdBand is an author-configured threshold boundary on a widget.
// JSON tags match docs/design/insights/dashboard.schema.json.
type ThresholdBand struct {
	Value  float64 `json:"value"`
	Status string  `json:"status,omitempty"`
	Color  string  `json:"color,omitempty"`
	Label  string  `json:"label,omitempty"`
}

// ReferenceLine is an author-configured horizontal reference marker on a chart.
// JSON tags match docs/design/insights/dashboard.schema.json.
type ReferenceLine struct {
	Value float64 `json:"value"`
	Label string  `json:"label,omitempty"`
	Color string  `json:"color,omitempty"`
}

// SLOColors overrides the status/track colors of an slo-summary widget.
// JSON tags match docs/design/insights/dashboard.schema.json.
type SLOColors struct {
	OK       string `json:"ok,omitempty"`
	Warning  string `json:"warning,omitempty"`
	Critical string `json:"critical,omitempty"`
	Track    string `json:"track,omitempty"`
}

// SeriesColorRule maps a specific metric label=value pair to a hex color or semantic role.
// JSON tags match docs/design/insights/dashboard.schema.json.
type SeriesColorRule struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Color string `json:"color,omitempty"`
	Role  string `json:"role,omitempty"`
}

// TraceIconRule matches a trace service/operation to an icon or label marker.
// JSON tags match docs/design/insights/dashboard.schema.json.
type TraceIconRule struct {
	Match        string `json:"match"`
	Target       string `json:"target,omitempty"`
	AttributeKey string `json:"attributeKey,omitempty"`
	Kind         string `json:"kind"`
	Value        string `json:"value"`
	Label        string `json:"label,omitempty"`
}

// WidgetOptions captures the canonical visual styling options honored by the native renderer.
// Every exported field's JSON tag MUST exist in docs/design/insights/dashboard.schema.json
// under widgets.items.properties.options.properties — enforced by conformance_test.go.
type WidgetOptions struct {
	Background            string            `json:"background,omitempty"`
	TextColor             string            `json:"textColor,omitempty"`
	Decimals              *int              `json:"decimals,omitempty"`
	Display               string            `json:"display,omitempty"`     // "line", "area"
	Curve                 string            `json:"curve,omitempty"`       // "linear", "step", "monotone"
	LineWidth             *float64          `json:"lineWidth,omitempty"`   // 0.5..8
	FillOpacity           *float64          `json:"fillOpacity,omitempty"` // 0..1
	ShowLegend            *bool             `json:"showLegend,omitempty"`
	ShowLabels            *bool             `json:"showLabels,omitempty"`
	ShowValues            *bool             `json:"showValues,omitempty"`
	ShowGrid              *bool             `json:"showGrid,omitempty"`
	GridX                 bool              `json:"gridX,omitempty"`
	ShowZeroLine          *bool             `json:"showZeroLine,omitempty"`
	ShowSparkline         *bool             `json:"showSparkline,omitempty"`
	ShowStatBar           bool              `json:"showStatBar,omitempty"`
	SparklinePlacement    string            `json:"sparklinePlacement,omitempty"` // "background", "side"
	StatIcon              string            `json:"statIcon,omitempty"`           // "arrow-down","arrow-up","shield","network","activity","target","pie"
	StatLabelPosition     string            `json:"statLabelPosition,omitempty"`  // "top-left", "top-right"
	StatTone              string            `json:"statTone,omitempty"`           // "surface", "subtle-fill", "accent"
	Palette               string            `json:"palette,omitempty"`
	ColorRamp             string            `json:"colorRamp,omitempty"`
	SeriesColors          []SeriesColorRule `json:"seriesColors,omitempty"`
	SeriesColorMode       string            `json:"seriesColorMode,omitempty"` // "name", "index"
	GridStyle             string            `json:"gridStyle,omitempty"`       // "solid", "dashed", "dotted"
	Stacked               bool              `json:"stacked,omitempty"`
	ShowPoints            bool              `json:"showPoints,omitempty"`
	BarRadius             *float64          `json:"barRadius,omitempty"` // 0..12
	BarGap                *float64          `json:"barGap,omitempty"`    // 0..0.8
	Min                   *float64          `json:"min,omitempty"`
	Max                   *float64          `json:"max,omitempty"`
	LegendStats           bool              `json:"legendStats,omitempty"`
	CellSize              string            `json:"cellSize,omitempty"`             // "compact", "comfortable", "spacious"
	TableDisplay          string            `json:"tableDisplay,omitempty"`         // "plain", "gauge", "gradient-gauge", "lcd-gauge", "color-bg"
	RecordSparklineStyle  string            `json:"recordSparklineStyle,omitempty"` // "line", "area", "smooth-area"
	RecordGaugeMode       string            `json:"recordGaugeMode,omitempty"`      // "basic", "gradient", "lcd", "segments"
	RecordStatusStyle     string            `json:"recordStatusStyle,omitempty"`    // "pill", "solid", "dot", "subtle"
	RecordCardStyle       string            `json:"recordCardStyle,omitempty"`      // "editorial", "grid", "compact", "featured"
	RecordCardMedia       string            `json:"recordCardMedia,omitempty"`      // "auto", "emoji", "icon", "image", "none"
	TreemapSizeBy         string            `json:"treemapSizeBy,omitempty"`        // "value", "sqrt", "log", "equal"
	MapStyle              string            `json:"mapStyle,omitempty"`             // "editorial", "radar", "topo", "minimal"
	MapRegion             string            `json:"mapRegion,omitempty"`
	MapShowCountryBorders *bool             `json:"mapShowCountryBorders,omitempty"`
	MapShowStateBorders   *bool             `json:"mapShowStateBorders,omitempty"`
	MapShowLabels         *bool             `json:"mapShowLabels,omitempty"`
	PipelineStyle         string            `json:"pipelineStyle,omitempty"` // "editorial", "flow", "compact"
	SLOColors             *SLOColors        `json:"sloColors,omitempty"`
	TraceView             string            `json:"traceView,omitempty"`      // "list", "waterfall"
	TraceColorMode        string            `json:"traceColorMode,omitempty"` // "service", "status", "duration"
	TraceIconMode         string            `json:"traceIconMode,omitempty"`  // "auto", "icons", "favicons", "emoji", "none"
	TraceIcons            []TraceIconRule   `json:"traceIcons,omitempty"`
	ResourceLabelTheme    string            `json:"resourceLabelTheme,omitempty"` // "editorial","mono-terminal","badge-pills","high-contrast","accent-ink","compact-muted"
	PieCallout            bool              `json:"pieCallout,omitempty"`
	XAxisLabel            string            `json:"xAxisLabel,omitempty"`
	YAxisLabel            string            `json:"yAxisLabel,omitempty"`
	AxisUnit              string            `json:"axisUnit,omitempty"` // "auto", "ticks", "caption"
	PlotInsetLeft         *float64          `json:"plotInsetLeft,omitempty"`
	PlotInsetRight        *float64          `json:"plotInsetRight,omitempty"`
	Thresholds            []ThresholdBand   `json:"thresholds,omitempty"`
	ReferenceLines        []ReferenceLine   `json:"referenceLines,omitempty"`
}

// RenderFidelity honestly classifies how faithfully the native Go renderer draws a chart type.
type RenderFidelity string

const (
	// FidelityFull means the chart has a dedicated native painter matching UI layout and config semantics.
	FidelityFull RenderFidelity = "full"
	// FidelitySummary means complex interactive maps/geo views render as a structured native visual summary.
	FidelitySummary RenderFidelity = "summary"
	// FidelityFallback means an unrecognized external/custom plugin fell back to generic data rendering.
	FidelityFallback RenderFidelity = "fallback"
)

// Widget represents a single dashboard panel + its live data.
type Widget struct {
	ID          string
	Title       string
	Description string
	Type        string
	PluginID    string
	Unit        string
	Color       string
	Decimals    *int
	Layout      Layout
	Options     WidgetOptions
	Config      map[string]any
	Data        WidgetData
}

// Kind returns the effective visualization identifier (PluginID if plugin, else Type).
func (w Widget) Kind() string {
	if w.PluginID != "" {
		return w.PluginID
	}
	return w.Type
}

// WidgetData holds live query results attached to a widget.
type WidgetData struct {
	State        string // "ready", "empty", "error", "unknown"
	Error        string
	Attention    string // "critical", "warning", "failed", "stale", ""
	Freshness    string // "fresh", "stale", "unknown", ""
	RangeStartMs *float64
	RangeEndMs   *float64
	Threshold    *MatchedThreshold
	Comparison   *Comparison
	SLO          *SLOSummary
	Series       []Series
	Records      *RecordTable
	Traces       *TraceData
	Truncated    bool
}

// MatchedThreshold is the evaluated author-configured threshold band.
type MatchedThreshold struct {
	Status string
	Color  string
	Label  string
}

// Comparison is a stat widget's comparison against an earlier window.
type Comparison struct {
	State      string
	Window     string
	Delta      *float64
	Percent    *float64
	ChangeUnit string
	Direction  string // "up", "down", "flat"
	Assessment string // "better", "worse", "unchanged"
}

// SLOSummary holds evaluated SLO compliance for slo-summary widgets.
type SLOSummary struct {
	State     string // "meeting", "at_risk", "breaching", "unknown", "partial"
	Objective float64
	Period    string
	Counts    struct {
		Meeting   int
		AtRisk    int
		Breaching int
		Unknown   int
	}
	Groups []SLOGroup
}

// SLOGroup is one service/group row in an SLO summary.
type SLOGroup struct {
	Label           string
	State           string
	Availability    *float64
	BudgetRemaining *float64
}

// Series is a single metric time series with summary stats and bounded history points.
type Series struct {
	ID      string
	Name    string
	Labels  map[string]string
	Last    *Sample
	First   *Sample
	Min     *float64
	Max     *float64
	Mean    *float64
	History []Sample
}

// Sample is a single timestamped observation (Unix ms, optional finite value).
type Sample struct {
	Timestamp float64
	Value     float64
	Missing   bool
}

// RecordColumn describes one column of a record table.
type RecordColumn struct {
	Key   string
	Label string
	Type  string // "string", "number", "boolean", "timestamp"
	Unit  string
}

// RecordTable holds tabular record rows for record-based charts.
type RecordTable struct {
	Returned      int
	RowsTruncated bool
	Columns       []RecordColumn
	Rows          [][]any
	RowStatuses   []string // optional per-row status from ranking
}

// TraceData holds bounded trace summaries for trace widgets.
type TraceData struct {
	Returned     int
	StatusCounts map[string]int
	Examples     []TraceExample
}

// TraceExample is a single sampled trace span/root.
type TraceExample struct {
	TraceID    string
	Service    string
	Operation  string
	Status     string
	DurationMs float64
	StartTime  float64
}

// AttentionSummary summarizes dashboard-level attention counts for the header bar.
type AttentionSummary struct {
	Widgets  int
	Checked  int
	Critical int
	Warning  int
	Failed   int
	Stale    int
}

// Request specifies native rendering parameters.
type Request struct {
	Width      int
	Height     int
	Theme      string // "dark" or "light"
	Chrome     string // "full", "canvas", "card"
	Scale      int    // 1 or 2
	Padding    *int
	WidgetID   string
	Format     string // "png" or "svg"
	RangeLabel string
	ObservedAt string
	Variables  map[string]string
	Attention  *AttentionSummary
}

// WidgetBounds reports a widget's rendered CSS pixel footprint.
type WidgetBounds struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// RenderedWidget reports the rendered state, fidelity tier, geometry count, and bounds of one widget.
type RenderedWidget struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"`
	State         string         `json:"state"`
	Fidelity      RenderFidelity `json:"fidelity"`
	DrawnElements int            `json:"drawnElements"`
	Bounds        WidgetBounds   `json:"bounds"`
}

// Result is the output of Render.
type Result struct {
	Data        []byte
	MIMEType    string
	Format      string
	PixelWidth  int
	PixelHeight int
	CSSWidth    int
	CSSHeight   int
	Widgets     []RenderedWidget
}

const (
	gridColumns     = 12
	standardRowH    = 58.0
	standardGapX    = 12.0
	standardGapY    = 12.0
	headerHeight    = 56.0
	headerDescExtra = 18.0
	headerGap       = 14.0
)

type placedWidget struct {
	widget Widget
	rect   Rect
}

type layoutPlan struct {
	cssWidth   int
	cssHeight  int
	pad        float64
	showHeader bool
	headerRect Rect
	widgets    []placedWidget
}

// computeLayout resolves exact CSS pixel rectangles for every widget and the tight canvas height.
func computeLayout(doc Dashboard, req Request) layoutPlan {
	width := req.Width
	if width <= 0 {
		if req.WidgetID != "" {
			width = 960
		} else {
			width = 1512
		}
	}
	pad := 24.0
	if req.Padding != nil {
		pad = float64(*req.Padding)
	} else if req.WidgetID != "" {
		pad = 20.0
	}

	// Single-widget card mode.
	if req.WidgetID != "" {
		var chosen *Widget
		for i := range doc.Widgets {
			if doc.Widgets[i].ID == req.WidgetID {
				chosen = &doc.Widgets[i]
				break
			}
		}
		h := req.Height
		if h <= 0 {
			if chosen != nil && chosen.Type == "stat" && chosen.Layout.H <= 2 {
				h = 260
			} else if chosen != nil && chosen.Layout.H > 0 {
				h = min(max(chosen.Layout.H*96+96, 340), 920)
			} else {
				h = 500
			}
		}
		innerW := max(120.0, float64(width)-2*pad)
		innerH := max(120.0, float64(h)-2*pad)
		plan := layoutPlan{
			cssWidth:  width,
			cssHeight: h,
			pad:       pad,
		}
		if chosen != nil {
			plan.widgets = []placedWidget{{
				widget: *chosen,
				rect:   Rect{X: pad, Y: pad, W: innerW, H: innerH},
			}}
		}
		return plan
	}

	// Full dashboard layout.
	showHeader := req.Chrome != "card"
	innerW := max(240.0, float64(width)-2*pad)
	yStart := pad
	var headerRect Rect
	if showHeader {
		hh := headerHeight
		if doc.Description != "" && width >= 640 {
			hh += headerDescExtra
		}
		if len(req.Variables) > 0 {
			hh += 20
		}
		headerRect = Rect{X: pad, Y: pad, W: innerW, H: hh}
		yStart = pad + hh + headerGap
	}

	// Sort widgets in reading order (y, then x) for deterministic placement.
	ordered := make([]Widget, len(doc.Widgets))
	copy(ordered, doc.Widgets)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Layout.Y != ordered[j].Layout.Y {
			return ordered[i].Layout.Y < ordered[j].Layout.Y
		}
		return ordered[i].Layout.X < ordered[j].Layout.X
	})

	placed := make([]placedWidget, 0, len(ordered))
	maxBottom := yStart

	// Narrow mobile layout stacks widgets vertically for clean readability.
	if width <= 520 {
		curY := yStart
		for _, w := range ordered {
			hRows := max(w.Layout.H, 2)
			hPx := float64(hRows)*(standardRowH+standardGapY) - standardGapY
			if w.Type == "stat" {
				hPx = max(hPx, 118)
			} else {
				hPx = max(hPx, 210)
			}
			r := Rect{X: pad, Y: curY, W: innerW, H: hPx}
			placed = append(placed, placedWidget{widget: w, rect: r})
			curY += hPx + standardGapY
			maxBottom = max(maxBottom, r.Y+r.H)
		}
	} else {
		// Tablet (521..840) uses a clean 2-column or scaled 12-col layout; desktop uses exact 12-col grid.
		colW := (innerW - (gridColumns-1)*standardGapX) / gridColumns
		rowH := standardRowH
		if width >= 2200 {
			rowH = 66.0
		} else if width < 900 {
			rowH = 54.0
		}
		autoY := 0
		for _, w := range ordered {
			lx := max(0, min(w.Layout.X, gridColumns-1))
			lw := w.Layout.W
			if lw <= 0 {
				lw = 6
			}
			if lx+lw > gridColumns {
				lw = gridColumns - lx
			}
			lh := w.Layout.H
			if lh <= 0 {
				if w.Type == "stat" {
					lh = 2
				} else {
					lh = 5
				}
			}
			ly := w.Layout.Y
			if ly < 0 {
				ly = autoY
			}
			autoY = max(autoY, ly+lh)

			rx := pad + float64(lx)*(colW+standardGapX)
			rw := float64(lw)*colW + float64(lw-1)*standardGapX
			ry := yStart + float64(ly)*(rowH+standardGapY)
			rh := float64(lh)*rowH + float64(lh-1)*standardGapY
			r := Rect{X: rx, Y: ry, W: rw, H: rh}
			placed = append(placed, placedWidget{widget: w, rect: r})
			maxBottom = max(maxBottom, r.Y+r.H)
		}
	}

	if len(placed) == 0 {
		maxBottom = yStart + 180
	}
	cssH := int(math.Ceil(maxBottom + pad))
	cssH = min(max(cssH, 180), 12000)

	return layoutPlan{
		cssWidth:   width,
		cssHeight:  cssH,
		pad:        pad,
		showHeader: showHeader,
		headerRect: headerRect,
		widgets:    placed,
	}
}
