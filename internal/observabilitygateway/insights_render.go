package observabilitygateway

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/benebsworth/paprika/internal/api/mcp"
	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

const (
	dashboardRenderTimeout = 24 * time.Second
	dashboardRenderMaxPNG  = 4 << 20
	// The worker returns the PNG base64-encoded in a JSON envelope with the bounded
	// visual findings and timings, so the body limit is the encoded PNG plus room
	// for at most maxVisualFindings findings.
	dashboardRenderMaxResponse = (dashboardRenderMaxPNG+2)/3*4 + 64<<10
	// maxVisualFindings matches the CheckReport bound used for every check result.
	maxVisualFindings = checkwire.MaxIssues
	// maxVisualTextLines bounds the findings listed in the text summary.
	maxVisualTextLines = 16
)

// dashboardRenderWidths are the viewport widths the renderer captures for full
// dashboards. dashboardChartRenderWidths adds report-friendly single-chart widths.
// The worker keeps the same lists in ui/render-worker.mjs.
var (
	dashboardRenderWidths      = []int{390, 768, 1512, 2560}
	dashboardChartRenderWidths = []int{390, 640, 768, 960, 1200, 1512, 2560}
)

const dashboardRenderSchema = `{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":` + insightsIDSchema + `,"width":{"enum":[390,640,768,960,1200,1512,2560],"type":"integer","description":"CSS viewport width in pixels. Full dashboards accept 390, 768, 1512 or 2560 (default 1512); single-chart captures with widget_id also accept 640, 960 and 1200."},"height":{"type":"integer","minimum":240,"maximum":1600,"description":"Optional CSS height in pixels when capturing a single chart with widget_id."},"theme":{"enum":["dark","light"],"type":"string"},"chrome":{"enum":["full","canvas","card"],"type":"string","description":"Framing mode: full captures the console page (default for dashboards); canvas strips navigation/editor chrome for clean report screenshots; card frames a single widget_id."},"widget_id":` + insightsIDSchema + `,"scale":{"enum":[1,2],"type":"integer","description":"Pixel density multiplier (1 = standard, 2 = retina HiDPI). Defaults to 1."},"padding":{"type":"integer","minimum":0,"maximum":48,"description":"Outer framing padding in CSS pixels for canvas (default 24) or card/widget_id (default 20) captures."},"engine":{"enum":["auto","native","browser"],"type":"string","description":"Rendering backend: auto (default; uses browser sidecar when configured, otherwise built-in native Go renderer), native (fast zero-Playwright in-process Go renderer for PNG or SVG), or browser (requires Playwright sidecar for full DOM visual QA)."},"format":{"enum":["png","svg"],"type":"string","description":"Output image format: png (default) or svg (standalone vector SVG via the built-in native engine)."},"inspect":{"type":"boolean","description":"Open an observation tooltip and any embedded sub-chart on widget_id before capture (browser engine)."},"focus_widget":` + insightsIDSchema + `,"checks_only":{"type":"boolean","description":"Run browser DOM visual checks without capturing an image. Requires the browser engine and cannot be combined with focus_widget, widget_id, or format=svg."},"variables":{"type":"object","maxProperties":20,"additionalProperties":{"anyOf":[{"type":"string","maxLength":1024},{"type":"array","maxItems":100,"uniqueItems":true,"items":{"type":"string","maxLength":1024}}]},"description":"Optional variable overrides applied via dashboard URL parameters (matching query_dashboard)."},"range":{"type":"string","enum":["15m","30m","1h","6h","24h","7d","30d"],"description":"Optional relative range preset; mutually exclusive with start/end."},"start":{"type":"string","format":"date-time","description":"Optional RFC3339 start timestamp; provide end too."},"end":{"type":"string","format":"date-time","description":"Optional RFC3339 end timestamp; provide start too (at most 31 days after start)."}}}`

const chartRenderSchema = `{"type":"object","additionalProperties":false,"required":["id","widget_id"],"properties":{"id":` + insightsIDSchema + `,"widget_id":` + insightsIDSchema + `,"width":{"enum":[390,640,768,960,1200,1512,2560],"type":"integer","description":"CSS capture width in pixels (defaults to 960)."},"height":{"type":"integer","minimum":240,"maximum":1600,"description":"Optional CSS capture height in pixels (defaults automatically from the widget's layout height)."},"theme":{"enum":["dark","light"],"type":"string","description":"Appearance theme (defaults to dark)."},"scale":{"enum":[1,2],"type":"integer","description":"Pixel density multiplier (defaults to 2 for crisp retina chart screenshots)."},"padding":{"type":"integer","minimum":0,"maximum":48,"description":"Outer framing padding in CSS pixels (defaults to 20)."},"engine":{"enum":["auto","native","browser"],"type":"string","description":"Rendering backend: auto (default; browser sidecar when configured, otherwise built-in native Go renderer), native (fast zero-Playwright Go renderer), or browser (Playwright sidecar)."},"format":{"enum":["png","svg"],"type":"string","description":"Output format: png (default) or svg (vector SVG via the native engine)."},"inspect":{"type":"boolean","description":"Open an observation tooltip (and any embedded sub-chart) on the chart before capture (browser engine)."},"variables":{"type":"object","maxProperties":20,"additionalProperties":{"anyOf":[{"type":"string","maxLength":1024},{"type":"array","maxItems":100,"uniqueItems":true,"items":{"type":"string","maxLength":1024}}]},"description":"Optional variable overrides applied via dashboard URL parameters (matching query_dashboard)."},"range":{"type":"string","enum":["15m","30m","1h","6h","24h","7d","30d"],"description":"Optional relative range preset; mutually exclusive with start/end."},"start":{"type":"string","format":"date-time","description":"Optional RFC3339 start timestamp; provide end too."},"end":{"type":"string","format":"date-time","description":"Optional RFC3339 end timestamp; provide start too (at most 31 days after start)."}}}`

// Visual statuses are the structured verdict an agent acts on. failed means at
// least one error finding; passed means the checks ran with no errors; not_run
// means this renderer did not report checks at all.
const (
	visualStatusFailed = "failed"
	visualStatusPassed = "passed"
	visualStatusNotRun = "not_run"
)

// visualText is the gateway's wording for one rule and severity. Worker message and
// fix text is never copied to an agent, and a finding with no entry here is dropped.
type visualText struct{ message, fix string }

var dashboardVisualText = map[string]visualText{
	"visual.widget-error|SEVERITY_ERROR": {
		"Widget shows an error instead of data.",
		"Fix the query, provider or source binding, then render again. A widget error fails the visual check.",
	},
	"visual.page-overflow|SEVERITY_ERROR": {
		"The page scrolls horizontally.",
		"Reduce the widget width, or wrap long text, so the page fits without horizontal scrolling.",
	},
	"visual.clipped-text|SEVERITY_ERROR": {
		"A metric value or its unit is cut off.",
		"Widen the widget (layout.w), give the reading more height (layout.h), or shorten the unit. Stat values must never be ellipsised.",
	},
	"visual.clipped-text|SEVERITY_WARNING": {
		"Text is cut off inside its widget.",
		"Widen or heighten the widget, shorten the text, or let it wrap.",
	},
	"visual.internal-scroll|SEVERITY_WARNING": {
		"Widget body scrolls vertically inside its tile.",
		"Increase layout.h, or remove extra description, stat bar or sparkline text so the widget fits without a scrollbar.",
	},
	"visual.empty-plot|SEVERITY_WARNING": {
		"Chart area has data but nothing is drawn.",
		"Check the line width, display mode and series options so the series is drawn.",
	},
}

type dashboardPreviewRenderer struct {
	endpoint string
	secret   string
	client   *http.Client
}
type dashboardRenderArgs struct {
	ID          string                         `json:"id"`
	Width       int                            `json:"width,omitempty"`
	Height      int                            `json:"height,omitempty"`
	Theme       string                         `json:"theme,omitempty"`
	Chrome      string                         `json:"chrome,omitempty"`
	WidgetID    string                         `json:"widget_id,omitempty"` //nolint:tagliatelle // MCP uses snake_case.
	Scale       int                            `json:"scale,omitempty"`
	Padding     *int                           `json:"padding,omitempty"`
	Engine      string                         `json:"engine,omitempty"`
	Format      string                         `json:"format,omitempty"`
	Inspect     bool                           `json:"inspect,omitempty"`
	FocusWidget string                         `json:"focus_widget,omitempty"` //nolint:tagliatelle // MCP uses snake_case.
	ChecksOnly  bool                           `json:"checks_only,omitempty"`  //nolint:tagliatelle // MCP uses snake_case.
	Variables   map[string]variablevalue.Value `json:"variables,omitempty"`
	Range       string                         `json:"range,omitempty"`
	Start       string                         `json:"start,omitempty"`
	End         string                         `json:"end,omitempty"`
}

type chartRenderArgs struct {
	ID        string                         `json:"id"`
	WidgetID  string                         `json:"widget_id"` //nolint:tagliatelle // MCP uses snake_case.
	Width     int                            `json:"width,omitempty"`
	Height    int                            `json:"height,omitempty"`
	Theme     string                         `json:"theme,omitempty"`
	Scale     int                            `json:"scale,omitempty"`
	Padding   *int                           `json:"padding,omitempty"`
	Engine    string                         `json:"engine,omitempty"`
	Format    string                         `json:"format,omitempty"`
	Inspect   bool                           `json:"inspect,omitempty"`
	Variables map[string]variablevalue.Value `json:"variables,omitempty"`
	Range     string                         `json:"range,omitempty"`
	Start     string                         `json:"start,omitempty"`
	End       string                         `json:"end,omitempty"`
}

// ConfigureDashboardRenderer enables a local, separate Chromium sidecar.
// The URL is deployment configuration, never an MCP input. Loopback-only
// prevents a client-selected destination from receiving human credentials.
//
//nolint:cyclop // Security-sensitive endpoint checks must remain independently explicit.
func (c *InsightsAuthoringClient) ConfigureDashboardRenderer(endpoint, secret string) error {
	if endpoint == "" && secret == "" {
		c.renderer = nil
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" ||
		u.Port() == "" || u.Path != "/render" || u.RawQuery != "" ||
		u.User != nil || u.Fragment != "" || len(secret) < 32 {
		return errors.New("dashboard browser renderer requires http://127.0.0.1:<port>/render and a secret of at least 32 bytes")
	}
	c.renderer = &dashboardPreviewRenderer{endpoint: u.String(), secret: secret,
		client: &http.Client{
			Timeout: dashboardRenderTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	return nil
}

//nolint:cyclop // Validate every independent bound on untrusted MCP arguments.
func parseDashboardRenderArgs(raw json.RawMessage) (dashboardRenderArgs, error) {
	var args dashboardRenderArgs
	if len(raw) == 0 || len(raw) > 16<<10 {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("browser render arguments are too large"))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid browser render arguments"))
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) ||
		!insightsDocumentID.MatchString(args.ID) ||
		(args.FocusWidget != "" && !insightsDocumentID.MatchString(args.FocusWidget)) ||
		(args.WidgetID != "" && !insightsDocumentID.MatchString(args.WidgetID)) {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid dashboard or widget identifier"))
	}
	if args.Width == 0 {
		if args.WidgetID != "" {
			args.Width = 960
		} else {
			args.Width = 1512
		}
	}
	if args.Theme == "" {
		args.Theme = "dark"
	}
	if args.Chrome == "" {
		if args.WidgetID != "" {
			args.Chrome = "card"
		} else {
			args.Chrome = "full"
		}
	}
	if args.Scale == 0 {
		args.Scale = 1
	}
	if args.Engine == "" {
		args.Engine = "auto"
	}
	if args.Format == "" {
		args.Format = "png"
	}
	if args.WidgetID != "" {
		if !slices.Contains(dashboardChartRenderWidths, args.Width) {
			return args, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported chart width; use one of 390, 640, 768, 960, 1200, 1512, 2560"))
		}
	} else if !slices.Contains(dashboardRenderWidths, args.Width) {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported preview width; use one of 390, 768, 1512, 2560"))
	}
	if args.Theme != "dark" && args.Theme != "light" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported preview appearance"))
	}
	if args.Chrome != "full" && args.Chrome != "canvas" && args.Chrome != "card" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported chrome mode; use full, canvas, or card"))
	}
	if args.Engine != "auto" && args.Engine != "native" && args.Engine != "browser" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("engine must be auto, native, or browser"))
	}
	if args.Format != "png" && args.Format != "svg" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("format must be png or svg"))
	}
	if args.Format == "svg" && args.Engine == "browser" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("format=svg is supported only by the native engine"))
	}
	if args.Format == "svg" && (args.ChecksOnly || args.FocusWidget != "") {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("format=svg cannot be combined with checks_only or focus_widget"))
	}
	if args.Engine == "native" && (args.ChecksOnly || args.FocusWidget != "") {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("checks_only and focus_widget require the browser engine"))
	}
	if args.Chrome == "card" && args.WidgetID == "" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("chrome=card requires widget_id"))
	}
	if args.WidgetID != "" && args.Chrome == "canvas" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("chrome=canvas cannot be combined with widget_id"))
	}
	if args.Scale != 1 && args.Scale != 2 {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("scale must be 1 or 2"))
	}
	if args.Height != 0 && (args.WidgetID == "" || args.Height < 240 || args.Height > 1600) {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("height must be between 240 and 1600 and requires widget_id"))
	}
	if args.Padding != nil && (*args.Padding < 0 || *args.Padding > 48) {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("padding must be between 0 and 48"))
	}
	if args.Inspect && args.WidgetID == "" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("inspect requires widget_id"))
	}
	if args.ChecksOnly && (args.FocusWidget != "" || args.WidgetID != "") {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("checks_only does not capture an image, so it cannot focus or isolate a widget"))
	}
	if args.WidgetID != "" && args.FocusWidget != "" {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("widget_id cannot be combined with focus_widget; use inspect=true with widget_id"))
	}
	if err := validateDashboardRenderWindowAndVars(args.Variables, args.Range, args.Start, args.End); err != nil {
		return args, err
	}
	return args, nil
}

func parseChartRenderArgs(raw json.RawMessage) (dashboardRenderArgs, error) {
	var in chartRenderArgs
	if len(raw) == 0 || len(raw) > 16<<10 {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("chart render arguments are too large"))
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid chart render arguments"))
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) ||
		!insightsDocumentID.MatchString(in.ID) || !insightsDocumentID.MatchString(in.WidgetID) {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid dashboard or widget identifier"))
	}
	width := in.Width
	if width == 0 {
		width = 960
	}
	theme := in.Theme
	if theme == "" {
		theme = "dark"
	}
	scale := in.Scale
	if scale == 0 {
		scale = 2
	}
	padding := in.Padding
	if padding == nil {
		defaultPad := 20
		padding = &defaultPad
	}
	engine := in.Engine
	if engine == "" {
		engine = "auto"
	}
	format := in.Format
	if format == "" {
		format = "png"
	}
	args := dashboardRenderArgs{
		ID:        in.ID,
		WidgetID:  in.WidgetID,
		Width:     width,
		Height:    in.Height,
		Theme:     theme,
		Chrome:    "card",
		Scale:     scale,
		Padding:   padding,
		Engine:    engine,
		Format:    format,
		Inspect:   in.Inspect,
		Variables: in.Variables,
		Range:     in.Range,
		Start:     in.Start,
		End:       in.End,
	}
	if !slices.Contains(dashboardChartRenderWidths, args.Width) {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported chart width; use one of 390, 640, 768, 960, 1200, 1512, 2560"))
	}
	if args.Theme != "dark" && args.Theme != "light" {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("unsupported preview appearance"))
	}
	if args.Engine != "auto" && args.Engine != "native" && args.Engine != "browser" {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("engine must be auto, native, or browser"))
	}
	if args.Format != "png" && args.Format != "svg" {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("format must be png or svg"))
	}
	if args.Format == "svg" && args.Engine == "browser" {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("format=svg is supported only by the native engine"))
	}
	if args.Scale != 1 && args.Scale != 2 {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("scale must be 1 or 2"))
	}
	if args.Height != 0 && (args.Height < 240 || args.Height > 1600) {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("height must be between 240 and 1600"))
	}
	if *args.Padding < 0 || *args.Padding > 48 {
		return dashboardRenderArgs{}, connect.NewError(connect.CodeInvalidArgument, errors.New("padding must be between 0 and 48"))
	}
	if err := validateDashboardRenderWindowAndVars(args.Variables, args.Range, args.Start, args.End); err != nil {
		return dashboardRenderArgs{}, err
	}
	return args, nil
}

func validateDashboardRenderWindowAndVars(variables map[string]variablevalue.Value, rng, start, end string) error {
	if len(variables) > 20 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("variables must contain at most 20 entries"))
	}
	for k, v := range variables {
		if !insightsDocumentID.MatchString(k) || v.Validate() != nil {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("invalid variable override"))
		}
	}
	if rng != "" {
		if !dashboardQueryValidRanges[rng] {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("range must be one of 15m, 30m, 1h, 6h, 24h, 7d, or 30d"))
		}
		if start != "" || end != "" {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("range cannot be combined with start or end"))
		}
	} else if (start != "") != (end != "") {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("start and end must both be provided"))
	} else if start != "" {
		s, errS := time.Parse(time.RFC3339Nano, start)
		e, errE := time.Parse(time.RFC3339Nano, end)
		if errS != nil || errE != nil || !e.After(s) || e.Sub(s) > 31*24*time.Hour {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("start and end must be increasing RFC3339 timestamps at most 31 days apart"))
		}
	}
	return nil
}

func insightsRenderDashboardTool(c *InsightsAuthoringClient) mcp.Tool {
	return mcp.Tool{Name: "render_dashboard", Title: "Render Insights dashboard image",
		Description: "Read-only rendered snapshot of an authorized saved dashboard (or a cleanly framed single chart with widget_id), returning structured capture metadata, rendered widget inventory, visual QA status, and an image/png (or vector image/svg+xml when format='svg'). Works out of the box with the built-in pure-Go native engine (no Playwright required; fast ~150ms 2x PNG or <5ms SVG), or automatically uses the operator's isolated browser sidecar when configured for full DOM visual QA. Set engine='native' for fast zero-browser PNG/SVG snapshots, or engine='browser' (requires sidecar) for DOM visual QA and tooltip inspection. Use chrome='canvas' for clean presentation captures, scale=2 for retina HiDPI output, and widget_id for a tightly framed single chart. The result starts with a verdict line and structured visualStatus: failed, passed (browser QA) or not_run (native engine or checks unavailable). ANY SEVERITY_ERROR finding means visualStatus is failed. checks_only requires the browser engine.",
		Scope:       mcp.ScopeObserve, InputSchema: json.RawMessage(dashboardRenderSchema),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
			if err := requireDashboardQueryAdmission(ctx); err != nil {
				return nil, err
			}
			args, err := parseDashboardRenderArgs(raw)
			if err != nil {
				return nil, err
			}
			return c.renderDashboard(ctx, args)
		},
	}
}

func insightsRenderChartTool(c *InsightsAuthoringClient) mcp.Tool {
	return mcp.Tool{Name: "render_chart", Title: "Render single Insights chart image",
		Description: "Capture a cleanly framed, HiDPI (2x retina by default) snapshot of a single chart/widget from an authorized saved dashboard, returning structured metadata (capture dimensions, engine, sha256, widget bounds, visual QA status) plus image/png (or image/svg+xml when format='svg'). Runs out of the box via the built-in pure-Go native renderer with zero Playwright dependency, or uses the isolated browser sidecar when configured (supporting inspect=true observation tooltips). Supports custom width/height/padding, light/dark themes, variable/time-range overrides, and zero document mutations.",
		Scope:       mcp.ScopeObserve, InputSchema: json.RawMessage(chartRenderSchema),
		Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
			if err := requireDashboardQueryAdmission(ctx); err != nil {
				return nil, err
			}
			args, err := parseChartRenderArgs(raw)
			if err != nil {
				return nil, err
			}
			return c.renderDashboard(ctx, args)
		},
	}
}

type dashboardRenderDocDetails struct {
	Title       string                     `json:"title"`
	Description string                     `json:"description,omitempty"`
	TimeRange   string                     `json:"timeRange,omitempty"`
	Widgets     []dashboardRenderDocWidget `json:"widgets"`
}

type dashboardRenderDocWidget struct {
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	Type     string `json:"type,omitempty"`
	PluginID string `json:"pluginId,omitempty"`
	Layout   *struct {
		X int `json:"x"`
		Y int `json:"y"`
		W int `json:"w"`
		H int `json:"h"`
	} `json:"layout,omitempty"`
}

func defaultChartRenderHeight(w dashboardRenderDocWidget) int {
	if w.Type == "stat" && (w.Layout == nil || w.Layout.H <= 2) {
		return 280
	}
	if w.Layout != nil && w.Layout.H > 0 {
		h := w.Layout.H*96 + 96
		return min(max(h, 320), 960)
	}
	return 520
}

func resolveRenderEngine(args dashboardRenderArgs, hasBrowser bool) (string, error) {
	format := args.Format
	if format == "" {
		format = "png"
	}
	engine := args.Engine
	if engine == "" {
		engine = "auto"
	}
	if format == "svg" {
		if engine == "browser" {
			return "", connect.NewError(connect.CodeInvalidArgument, errors.New("format=svg is supported only by the native engine"))
		}
		return "native", nil
	}
	switch engine {
	case "native":
		return "native", nil
	case "browser":
		if !hasBrowser {
			return "", connect.NewError(connect.CodeUnavailable, errors.New("dashboard browser renderer is not configured"))
		}
		return "browser", nil
	default: // "auto"
		if args.ChecksOnly || args.FocusWidget != "" {
			if !hasBrowser {
				return "", connect.NewError(connect.CodeUnavailable, errors.New("dashboard browser renderer is not configured"))
			}
			return "browser", nil
		}
		if hasBrowser {
			return "browser", nil
		}
		return "native", nil
	}
}

//nolint:cyclop // Keep caller authorization and image checks explicit.
func (c *InsightsAuthoringClient) renderDashboard(ctx context.Context, args dashboardRenderArgs) (*sdkmcp.CallToolResult, error) {
	if args.Engine == "" {
		args.Engine = "auto"
	}
	if args.Format == "" {
		args.Format = "png"
	}
	selectedEngine, err := resolveRenderEngine(args, c.renderer != nil)
	if err != nil {
		return nil, err
	}
	// The existing Insights GET path validates human read access before either
	// the native renderer or browser worker executes any queries.
	doc, err := c.get(ctx, "dashboards", args.ID)
	if err != nil {
		return nil, err
	}
	var details dashboardRenderDocDetails
	if json.Unmarshal(doc.Document, &details) != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid saved dashboard"))
	}
	if args.Scale == 0 {
		args.Scale = 1
	}
	if args.Chrome == "" {
		if args.WidgetID != "" {
			args.Chrome = "card"
		} else {
			args.Chrome = "full"
		}
	}
	targetWidgetID := args.FocusWidget
	if args.WidgetID != "" {
		targetWidgetID = args.WidgetID
	}
	var targetWidget *dashboardRenderDocWidget
	if targetWidgetID != "" {
		for i := range details.Widgets {
			if details.Widgets[i].ID == targetWidgetID {
				targetWidget = &details.Widgets[i]
				break
			}
		}
		if targetWidget == nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("widget does not exist in this dashboard"))
		}
	}
	if args.WidgetID != "" && args.Height == 0 && targetWidget != nil {
		args.Height = defaultChartRenderHeight(*targetWidget)
	}
	if selectedEngine == "native" {
		return c.renderDashboardNative(ctx, args, doc, details, targetWidget)
	}
	token, err := c.credential(ctx, false)
	if err != nil {
		return nil, err
	}
	// Strip gateway-only routing fields before forwarding to render-worker.mjs,
	// which enforces a closed allowlist of JSON keys.
	workerArgs := args
	workerArgs.Engine = ""
	workerArgs.Format = ""
	payload, err := json.Marshal(workerArgs)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid renderer request"))
	}
	bounded, cancel := context.WithTimeout(ctx, dashboardRenderTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(bounded, http.MethodPost, c.renderer.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid renderer URL"))
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Paprika-Render-Secret", c.renderer.secret)
	req.Header.Set("X-Paprika-Dashboard-ETag", doc.ETag)
	req.Header.Set("Content-Type", "application/json")
	// The worker answers JSON, which carries the visual checks with the image.
	req.Header.Set("Accept", "application/json")
	response, err := c.renderer.client.Do(req) // #nosec G704 -- Operator-configured, fixed loopback-only URL.
	if err != nil {
		return dashboardRenderFailureResult("renderer_transport", 0, 0, nil), nil
	}
	outcome, err := readDashboardRenderResponse(response, args.ChecksOnly)
	if err != nil {
		var failure *dashboardRenderFailure
		if errors.As(err, &failure) {
			return dashboardRenderFailureResult(failure.category, failure.status, failure.upstreamStatus, nil), nil
		}
		return nil, err
	}
	if response.Header.Get("X-Paprika-Dashboard-ETag") != doc.ETag {
		return nil, connect.NewError(connect.CodeAborted, errors.New("dashboard changed during browser capture; render again"))
	}
	if args.ChecksOnly {
		return dashboardRenderResult(args, doc.ETag, details, targetWidget, nil, outcome, nil), nil
	}
	config, err := png.DecodeConfig(bytes.NewReader(outcome.png))
	if err != nil {
		return dashboardRenderFailureResult("png_decode_failed", response.StatusCode, 0, nil), nil
	}
	expectedWidth := args.Width * args.Scale
	maxHeight := 12000 * args.Scale
	badWidth := config.Width != expectedWidth
	if args.WidgetID != "" {
		badWidth = config.Width < 1 || config.Width > expectedWidth
	}
	if badWidth || config.Height < 1 || config.Height > maxHeight {
		return dashboardRenderFailureResult("png_dimensions_mismatch", response.StatusCode, 0, map[string]int{
			"expectedWidth": expectedWidth, "actualWidth": config.Width, "actualHeight": config.Height,
		}), nil
	}
	return dashboardRenderResult(args, doc.ETag, details, targetWidget, &config, outcome, outcome.png), nil
}

// dashboardRenderResult is the successful tool result. It always starts with the
// verdict, so a client that reads only the first line still sees pass or fail. A
// capture that ran its checks is a success with a verdict, not a tool error.
func dashboardRenderResult(args dashboardRenderArgs, etag string, details dashboardRenderDocDetails, targetWidget *dashboardRenderDocWidget, config *image.Config, outcome dashboardRenderOutcome, pngData []byte) *sdkmcp.CallToolResult {
	widgets := widgetIDs(details.Widgets)
	structured := map[string]any{
		"id":     args.ID,
		"etag":   etag,
		"width":  args.Width,
		"theme":  args.Theme,
		"source": "browser",
	}
	dashboardMeta := map[string]any{
		"id":          args.ID,
		"title":       details.Title,
		"widgetCount": len(details.Widgets),
	}
	if details.Description != "" {
		dashboardMeta["description"] = details.Description
	}
	if details.TimeRange != "" {
		dashboardMeta["timeRange"] = details.TimeRange
	}
	structured["dashboard"] = dashboardMeta
	if args.Range != "" || args.Start != "" {
		window := map[string]any{}
		if args.Range != "" {
			window["range"] = args.Range
		}
		if args.Start != "" {
			window["start"] = args.Start
			window["end"] = args.End
		}
		structured["window"] = window
	}
	if len(args.Variables) > 0 {
		structured["variables"] = args.Variables
	}

	var report *insightsv1.CheckReport
	if outcome.checks != nil {
		report = visualCheckReport(outcome.checks, widgets)
		checkJSON, err := checkwire.Marshal(report)
		if err != nil {
			checkJSON = []byte(`{"issues":[],"total":0,"truncated":false}`)
		}
		structured["checks"] = json.RawMessage(checkJSON)
		structured["timings"] = outcome.timings
	}
	status := visualStatusOf(report)
	structured["visualStatus"] = status

	renderedWidgets := buildRenderedWidgetSummaries(details.Widgets, outcome.widgets, report, args.WidgetID)
	if len(renderedWidgets) > 0 {
		structured["widgets"] = renderedWidgets
	}

	effectivePad := 0
	if args.Padding != nil {
		effectivePad = *args.Padding
	} else if args.WidgetID != "" {
		effectivePad = 20
	} else if args.Chrome == "canvas" {
		effectivePad = 24
	}
	mode := "dashboard"
	if args.WidgetID != "" {
		mode = "widget"
	}
	captureMeta := map[string]any{
		"engine":  "browser",
		"format":  "png",
		"mode":    mode,
		"chrome":  args.Chrome,
		"theme":   args.Theme,
		"scale":   args.Scale,
		"padding": effectivePad,
	}
	if args.WidgetID != "" {
		captureMeta["widgetId"] = args.WidgetID
		if targetWidget != nil {
			if targetWidget.Title != "" {
				captureMeta["widgetTitle"] = targetWidget.Title
			}
			if targetWidget.Type != "" {
				captureMeta["widgetType"] = targetWidget.Type
			}
			if targetWidget.PluginID != "" {
				captureMeta["pluginId"] = targetWidget.PluginID
			}
		}
		if args.Inspect {
			captureMeta["inspected"] = outcome.capture == nil || outcome.capture.Inspected
		}
	} else if args.FocusWidget != "" {
		captureMeta["focusWidget"] = args.FocusWidget
		captureMeta["inspected"] = true
	}

	lines := []string{visualVerdict(status, report)}
	if config == nil {
		structured["checksOnly"] = true
		captureMeta["checksOnly"] = true
		lines = append(lines, fmt.Sprintf("Visual checks of %q without an image.", details.Title))
	} else {
		sum := sha256.Sum256(pngData)
		digest := hex.EncodeToString(sum[:])
		cssW := config.Width / max(args.Scale, 1)
		cssH := config.Height / max(args.Scale, 1)
		structured["height"] = config.Height
		structured["mimeType"] = "image/png"
		captureMeta["mimeType"] = "image/png"
		captureMeta["pixelWidth"] = config.Width
		captureMeta["pixelHeight"] = config.Height
		captureMeta["cssWidth"] = cssW
		captureMeta["cssHeight"] = cssH
		captureMeta["byteLength"] = len(pngData)
		captureMeta["sha256"] = digest
		var caption string
		if args.WidgetID != "" {
			chartTitle := args.WidgetID
			if targetWidget != nil && targetWidget.Title != "" {
				chartTitle = targetWidget.Title
			}
			caption = fmt.Sprintf("Chart screenshot of %q (%s) from %q at %dx%dpx (%dx, %s theme, %s chrome, %.1f KiB, sha256:%s).",
				chartTitle, args.WidgetID, details.Title, config.Width, config.Height, args.Scale, args.Theme, args.Chrome, float64(len(pngData))/1024.0, digest[:12])
		} else {
			caption = fmt.Sprintf("Browser screenshot of %q at %dpx, %s theme.", details.Title, args.Width, args.Theme)
			if args.Chrome != "full" || args.Scale > 1 {
				caption = fmt.Sprintf("Browser screenshot of %q at %dx%dpx (%dx, %s theme, %s chrome, %.1f KiB, sha256:%s).",
					details.Title, config.Width, config.Height, args.Scale, args.Theme, args.Chrome, float64(len(pngData))/1024.0, digest[:12])
			}
		}
		if report != nil {
			caption += " Visual checks are DOM heuristics: a passed status does not prove the design is good."
		}
		lines = append(lines, caption)
	}
	structured["capture"] = captureMeta
	if len(renderedWidgets) > 0 && (report == nil || report.GetTotal() <= 8) {
		lines = append(lines, renderedWidgetSummaryLines(renderedWidgets)...)
	}
	lines = append(lines, visualFindingLines(report)...)
	lines = append(lines, "Use query_dashboard separately to verify current data and errors.")
	result := &sdkmcp.CallToolResult{StructuredContent: structured, Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: strings.Join(lines, "\n")}}}
	if config != nil {
		result.Content = append(result.Content, &sdkmcp.ImageContent{Data: pngData, MIMEType: "image/png"})
	}
	return result
}

// visualStatusOf is the structured verdict. A renderer that ran no checks is not_run.
func visualStatusOf(report *insightsv1.CheckReport) string {
	switch {
	case report == nil:
		return visualStatusNotRun
	case report.GetErrorCount() > 0:
		return visualStatusFailed
	default:
		return visualStatusPassed
	}
}

// visualVerdict is the first line of the text result. Counts come from the whole
// check run, so a truncated list never changes the verdict.
func visualVerdict(status string, report *insightsv1.CheckReport) string {
	switch status {
	case visualStatusFailed:
		return "Visual checks FAILED: " + visualCountPhrase(report, true) + "."
	case visualStatusPassed:
		if report.GetWarningCount() == 0 && report.GetInfoCount() == 0 {
			return "Visual checks passed with no findings."
		}
		return "Visual checks passed with " + visualCountPhrase(report, false) + "."
	default:
		return "Visual checks NOT RUN: this renderer version does not report them."
	}
}

// visualCountPhrase names the non-zero counts, for example "1 error, 2 warnings".
func visualCountPhrase(report *insightsv1.CheckReport, withErrors bool) string {
	var parts []string
	plural := func(n uint32, singular, many string) string {
		if n == 1 {
			return "1 " + singular
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	if withErrors && report.GetErrorCount() > 0 {
		parts = append(parts, plural(report.GetErrorCount(), "error", "errors"))
	}
	if report.GetWarningCount() > 0 {
		parts = append(parts, plural(report.GetWarningCount(), "warning", "warnings"))
	}
	if report.GetInfoCount() > 0 {
		parts = append(parts, fmt.Sprintf("%d info", report.GetInfoCount()))
	}
	return strings.Join(parts, ", ")
}

// visualFindingLines lists the first findings, one per line, with the fix. Anything
// beyond the list is counted, and the counts above it are complete.
func visualFindingLines(report *insightsv1.CheckReport) []string {
	if report == nil {
		return nil
	}
	var lines []string
	issues := report.GetIssues()
	for i, issue := range issues {
		if i == maxVisualTextLines {
			break
		}
		location := "dashboard"
		if issue.GetWidgetId() != "" {
			location = "widget " + checkwire.Printable(issue.GetWidgetId())
		}
		lines = append(lines, fmt.Sprintf("- %s %s on %s: %s Fix: %s",
			strings.TrimPrefix(issue.GetSeverity().String(), "SEVERITY_"), issue.GetRuleId(), location,
			checkwire.Printable(issue.GetMessage()), checkwire.Printable(issue.GetFix())))
	}
	if remaining := int(report.GetTotal()) - min(len(issues), maxVisualTextLines); remaining > 0 {
		lines = append(lines, fmt.Sprintf("… %d more finding(s) in checks; the counts above include them.", remaining))
	}
	return lines
}

// dashboardRenderTimings are the worker's measurements in milliseconds.
type dashboardRenderTimings struct {
	ReadyMs  int `json:"readyMs"`
	ProbeMs  int `json:"probeMs"`
	RenderMs int `json:"renderMs"`
}

// visualCheckReport turns the worker's findings into the CheckReport the gateway
// returns. Only visual findings with a known rule and severity survive, and the
// gateway writes their text. Widget findings point at their document widget, and
// an unknown widget is dropped rather than named. Errors come first, then page-level
// findings, and the counts come from the whole run, never from the cut list.
func visualCheckReport(raw *dashboardRenderChecks, widgets []string) *insightsv1.CheckReport {
	report := &insightsv1.CheckReport{}
	if raw == nil {
		return report
	}
	index := make(map[string]int, len(widgets))
	for i, id := range widgets {
		index[id] = i
	}
	kept := make([]*insightsv1.CheckFinding, 0, len(raw.Issues))
	for _, issue := range raw.Issues {
		if finding, ok := decodeVisualFinding(issue); ok {
			kept = append(kept, finding)
		}
	}
	// Order by what the probe reported, then resolve each widget against the document.
	slices.SortStableFunc(kept, compareVisualFindings)
	for _, finding := range kept {
		resolveVisualWidget(finding, index)
	}
	errors, warnings, infos := severityCounts(kept)
	report.ErrorCount = workerCount(raw.ErrorCount, errors)
	report.WarningCount = workerCount(raw.WarningCount, warnings)
	report.InfoCount = workerCount(raw.InfoCount, infos)
	for _, finding := range kept {
		if len(report.GetIssues()) == maxVisualFindings {
			break
		}
		report.Issues = append(report.Issues, finding)
	}
	report.Total = max(raw.Total, report.GetErrorCount()+report.GetWarningCount()+report.GetInfoCount())
	report.Truncated = raw.Truncated || report.GetTotal() > checkwire.Count(len(report.GetIssues()))
	return report
}

// workerCount keeps the worker's count when it is present, and never below the
// findings the gateway itself kept.
func workerCount(reported *uint32, kept uint32) uint32 {
	if reported == nil {
		return kept
	}
	return max(*reported, kept)
}

// decodeVisualFinding accepts one worker finding only when it is a visual finding with a
// known rule and severity. It replaces the message and fix with the gateway's text.
func decodeVisualFinding(issue json.RawMessage) (*insightsv1.CheckFinding, bool) {
	var finding insightsv1.CheckFinding
	if checkwire.Unmarshal(issue, &finding) != nil || finding.GetSource() != insightsv1.Source_SOURCE_VISUAL {
		return nil, false
	}
	text, known := dashboardVisualText[finding.GetRuleId()+"|"+finding.GetSeverity().String()]
	if !known {
		return nil, false
	}
	finding.Message = text.message
	finding.Fix = text.fix
	finding.Pointer = ""
	return checkwire.Bound(&finding), true
}

// resolveVisualWidget points a widget finding at its document widget. A widget the
// document does not contain is unnamed, and page-level findings never carry a pointer.
func resolveVisualWidget(finding *insightsv1.CheckFinding, index map[string]int) {
	finding.Pointer = ""
	if position, ok := index[finding.GetWidgetId()]; ok && finding.GetWidgetId() != "" {
		finding.Pointer = "/widgets/" + strconv.Itoa(position)
		return
	}
	finding.WidgetId = ""
}

// compareVisualFindings orders errors first, then warnings, then info. Within a severity,
// page-level findings come before widget findings, and probe order is kept otherwise.
func compareVisualFindings(a, b *insightsv1.CheckFinding) int {
	return cmp.Or(
		cmp.Compare(visualSeverityRank(a.GetSeverity()), visualSeverityRank(b.GetSeverity())),
		cmp.Compare(boolRank(a.GetWidgetId() != ""), boolRank(b.GetWidgetId() != "")),
	)
}

func visualSeverityRank(severity insightsv1.Severity) int {
	switch severity {
	case insightsv1.Severity_SEVERITY_ERROR:
		return 0
	case insightsv1.Severity_SEVERITY_WARNING:
		return 1
	case insightsv1.Severity_SEVERITY_INFO, insightsv1.Severity_SEVERITY_UNSPECIFIED:
	}
	return 2
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}

func severityCounts(findings []*insightsv1.CheckFinding) (errors, warnings, infos uint32) {
	for _, finding := range findings {
		switch finding.GetSeverity() {
		case insightsv1.Severity_SEVERITY_ERROR:
			errors++
		case insightsv1.Severity_SEVERITY_WARNING:
			warnings++
		case insightsv1.Severity_SEVERITY_INFO:
			infos++
		case insightsv1.Severity_SEVERITY_UNSPECIFIED:
		}
	}
	return errors, warnings, infos
}

func widgetIDs(widgets []dashboardRenderDocWidget) []string {
	ids := make([]string, 0, len(widgets))
	for _, widget := range widgets {
		ids = append(ids, widget.ID)
	}
	return ids
}

type dashboardRenderWidgetBounds struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type dashboardRenderWorkerWidget struct {
	ID     string                       `json:"id"`
	State  string                       `json:"state"`
	Bounds *dashboardRenderWidgetBounds `json:"bounds,omitempty"`
}

type dashboardRenderWorkerCapture struct {
	Chrome      string `json:"chrome,omitempty"`
	WidgetID    string `json:"widgetId,omitempty"`
	Inspected   bool   `json:"inspected,omitempty"`
	Scale       int    `json:"scale,omitempty"`
	Padding     int    `json:"padding,omitempty"`
	PixelWidth  int    `json:"pixelWidth,omitempty"`
	PixelHeight int    `json:"pixelHeight,omitempty"`
	CSSWidth    int    `json:"cssWidth,omitempty"`
	CSSHeight   int    `json:"cssHeight,omitempty"`
}

func sanitizeWidgetBounds(b *dashboardRenderWidgetBounds) *dashboardRenderWidgetBounds {
	if b == nil {
		return nil
	}
	clamp := func(v int) int { return min(max(v, 0), 65536) }
	return &dashboardRenderWidgetBounds{
		X: clamp(b.X), Y: clamp(b.Y), Width: clamp(b.Width), Height: clamp(b.Height),
	}
}

func sanitizeWidgetState(state string) string {
	switch state {
	case "ready", "empty", "error":
		return state
	default:
		return "unknown"
	}
}

// buildRenderedWidgetSummaries merges trusted saved-document widget metadata with
// strictly sanitized bounds/state measured by the browser worker.
func buildRenderedWidgetSummaries(docWidgets []dashboardRenderDocWidget, workerWidgets []dashboardRenderWorkerWidget, report *insightsv1.CheckReport, filterWidgetID string) []map[string]any {
	byWorker := make(map[string]dashboardRenderWorkerWidget, len(workerWidgets))
	for _, w := range workerWidgets {
		if w.ID != "" {
			byWorker[w.ID] = w
		}
	}
	findingCounts := map[string]int{}
	if report != nil {
		for _, issue := range report.GetIssues() {
			if wid := issue.GetWidgetId(); wid != "" {
				findingCounts[wid]++
			}
		}
	}
	out := make([]map[string]any, 0, len(docWidgets))
	for _, w := range docWidgets {
		if filterWidgetID != "" && w.ID != filterWidgetID {
			continue
		}
		if len(out) >= 48 {
			break
		}
		entry := map[string]any{
			"id":           w.ID,
			"findingCount": findingCounts[w.ID],
		}
		if w.Title != "" {
			entry["title"] = w.Title
		}
		if w.Type != "" {
			entry["type"] = w.Type
		}
		if w.PluginID != "" {
			entry["pluginId"] = w.PluginID
		}
		if w.Layout != nil {
			entry["layout"] = map[string]int{"x": w.Layout.X, "y": w.Layout.Y, "w": w.Layout.W, "h": w.Layout.H}
		}
		if observed, ok := byWorker[w.ID]; ok {
			entry["state"] = sanitizeWidgetState(observed.State)
			if bounds := sanitizeWidgetBounds(observed.Bounds); bounds != nil {
				entry["bounds"] = bounds
			}
		}
		out = append(out, entry)
	}
	return out
}

func renderedWidgetSummaryLines(widgets []map[string]any) []string {
	const maxRows = 8
	lines := []string{"Widgets:"}
	for i, w := range widgets {
		if i == maxRows {
			lines = append(lines, fmt.Sprintf("… %d more widget(s) in structuredContent.widgets.", len(widgets)-maxRows))
			break
		}
		id, _ := w["id"].(string)         //nolint:errcheck // non-string degrades to empty label
		title, _ := w["title"].(string)   //nolint:errcheck // non-string degrades to empty title
		kind, _ := w["pluginId"].(string) //nolint:errcheck // non-string falls back to type below
		if kind == "" {
			kind, _ = w["type"].(string) //nolint:errcheck // non-string degrades to empty kind
		}
		state, _ := w["state"].(string)        //nolint:errcheck // non-string degrades to empty state
		findings, _ := w["findingCount"].(int) //nolint:errcheck // non-int degrades to zero findings
		label := checkwire.Printable(id)
		if title != "" && title != id {
			cleanTitle := checkwire.Printable(title)
			if len(cleanTitle) > 40 {
				cleanTitle = cleanTitle[:39] + "…"
			}
			label += " (" + cleanTitle + ")"
		}
		var meta []string
		if kind != "" {
			meta = append(meta, checkwire.Printable(kind))
		}
		if b, ok := w["bounds"].(*dashboardRenderWidgetBounds); ok && b != nil && b.Width > 0 && b.Height > 0 {
			meta = append(meta, fmt.Sprintf("%dx%dpx", b.Width, b.Height))
		}
		if state != "" {
			meta = append(meta, state)
		}
		if findings > 0 {
			meta = append(meta, fmt.Sprintf("%d finding(s)", findings))
		}
		if len(meta) > 0 {
			lines = append(lines, fmt.Sprintf("- %s [%s]", label, strings.Join(meta, ", ")))
		} else {
			lines = append(lines, "- "+label)
		}
	}
	return lines
}

// dashboardRenderChecks is the worker's CheckReport list shape. Issues stay raw
// until each one has been decoded and validated. Counts are pointers, so a
// worker that omits them is distinguished from one that reports zero.
type dashboardRenderChecks struct {
	Issues       []json.RawMessage `json:"issues"`
	Total        uint32            `json:"total"`
	ErrorCount   *uint32           `json:"errorCount"`
	WarningCount *uint32           `json:"warningCount"`
	InfoCount    *uint32           `json:"infoCount"`
	Truncated    bool              `json:"truncated"`
}

// boundedTimings clamps worker measurements to a plausible range, so a
// misbehaving renderer cannot put arbitrary numbers in the tool result.
func boundedTimings(timings dashboardRenderTimings) dashboardRenderTimings {
	clamp := func(value int) int { return min(max(value, 0), 600000) }
	return dashboardRenderTimings{ReadyMs: clamp(timings.ReadyMs), ProbeMs: clamp(timings.ProbeMs), RenderMs: clamp(timings.RenderMs)}
}

// dashboardRenderOutcome is one successful worker response.
type dashboardRenderOutcome struct {
	png     []byte
	checks  *dashboardRenderChecks
	widgets []dashboardRenderWorkerWidget
	capture *dashboardRenderWorkerCapture
	timings dashboardRenderTimings
}

// readDashboardRenderResponse validates one worker response. The worker's JSON
// envelope carries the base64 PNG, the visual checks and timings. A PNG-only
// response is still accepted from a worker that predates the envelope; it has
// no checks, so it cannot answer checks_only.
func readDashboardRenderResponse(response *http.Response, checksOnly bool) (dashboardRenderOutcome, error) {
	data, readErr := io.ReadAll(io.LimitReader(response.Body, dashboardRenderMaxResponse+1))
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil {
		return dashboardRenderOutcome{}, &dashboardRenderFailure{category: "renderer_response_read", status: response.StatusCode}
	}
	if response.StatusCode == http.StatusConflict {
		return dashboardRenderOutcome{}, connect.NewError(connect.CodeAborted, errors.New("dashboard changed during browser capture; render again"))
	}
	if response.StatusCode != http.StatusOK {
		return dashboardRenderOutcome{}, &dashboardRenderFailure{
			category: dashboardRenderFailureCategory(response.Header), status: response.StatusCode,
			upstreamStatus: dashboardRenderUpstreamStatus(response.Header),
		}
	}
	mediaType := response.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(mediaType, "application/json"):
		return readDashboardRenderEnvelope(data, response.StatusCode, checksOnly)
	case strings.HasPrefix(mediaType, "image/png") && !checksOnly:
		if len(data) > dashboardRenderMaxPNG {
			return dashboardRenderOutcome{}, connect.NewError(connect.CodeResourceExhausted, errors.New("dashboard screenshot exceeds 4 MiB"))
		}
		return dashboardRenderOutcome{png: data}, nil
	default:
		return dashboardRenderOutcome{}, &dashboardRenderFailure{category: "renderer_content_type", status: response.StatusCode}
	}
}

// readDashboardRenderEnvelope decodes the JSON envelope. Without checks_only it
// must also carry a PNG within the image bound.
func readDashboardRenderEnvelope(data []byte, status int, checksOnly bool) (dashboardRenderOutcome, error) {
	if len(data) > dashboardRenderMaxResponse {
		return dashboardRenderOutcome{}, connect.NewError(connect.CodeResourceExhausted, errors.New("dashboard screenshot exceeds 4 MiB"))
	}
	var envelope struct {
		PNG     string                        `json:"png"`
		Checks  *dashboardRenderChecks        `json:"checks"`
		Widgets []dashboardRenderWorkerWidget `json:"widgets"`
		Capture *dashboardRenderWorkerCapture `json:"capture"`
		Timings dashboardRenderTimings        `json:"timings"`
	}
	malformed := &dashboardRenderFailure{category: "renderer_response_read", status: status}
	if json.Unmarshal(data, &envelope) != nil || envelope.Checks == nil {
		return dashboardRenderOutcome{}, malformed
	}
	outcome := dashboardRenderOutcome{
		checks:  envelope.Checks,
		widgets: envelope.Widgets,
		capture: envelope.Capture,
		timings: boundedTimings(envelope.Timings),
	}
	if checksOnly {
		return outcome, nil
	}
	if envelope.PNG == "" {
		return dashboardRenderOutcome{}, malformed
	}
	decoded, err := base64.StdEncoding.DecodeString(envelope.PNG)
	if err != nil {
		return dashboardRenderOutcome{}, &dashboardRenderFailure{category: "png_decode_failed", status: status}
	}
	if len(decoded) > dashboardRenderMaxPNG {
		return dashboardRenderOutcome{}, connect.NewError(connect.CodeResourceExhausted, errors.New("dashboard screenshot exceeds 4 MiB"))
	}
	outcome.png = decoded
	return outcome, nil
}

type dashboardRenderFailure struct {
	category       string
	status         int
	upstreamStatus int
}

func (*dashboardRenderFailure) Error() string { return "browser screenshot was not produced" }

// Only these worker-defined codes cross the authenticated MCP boundary. Never
// copy worker bodies, arbitrary headers, URLs, or browser exception messages.
var dashboardRenderWorkerFailures = map[string]struct{}{
	"render_failed": {}, "request_invalid": {}, "request_bounds": {}, "render_deadline": {},
	"browser_start": {}, "browser_context": {}, "ui_navigation": {}, "ui_readiness": {},
	"widget_readiness": {}, "widget_error": {}, "focus_unavailable": {}, "visual_check_failed": {},
	"network_error": {}, "redirect_rejected": {}, "insights_http": {}, "query_error": {},
	"script_error": {}, "revision_conflict": {}, "screenshot_bounds": {}, "screenshot_failed": {},
}

func dashboardRenderFailureCategory(headers http.Header) string {
	values := headers.Values("X-Paprika-Render-Failure")
	if len(values) == 1 {
		if _, allowed := dashboardRenderWorkerFailures[values[0]]; allowed {
			return values[0]
		}
	}
	return "renderer_failure"
}

func dashboardRenderUpstreamStatus(headers http.Header) int {
	values := headers.Values("X-Paprika-Render-Upstream-Status")
	if len(values) != 1 || len(values[0]) != 3 {
		return 0
	}
	status, err := strconv.Atoi(values[0])
	if err != nil || status < 100 || status > 599 {
		return 0
	}
	return status
}

func dashboardRenderFailureResult(category string, status, upstreamStatus int, dimensions map[string]int) *sdkmcp.CallToolResult {
	details := map[string]any{"code": connect.CodeUnavailable.String(), "category": category}
	message := "Dashboard browser capture failed: " + category + "."
	if status != 0 {
		details["httpStatus"] = status
		message += fmt.Sprintf(" Renderer HTTP status: %d.", status)
	}
	if upstreamStatus != 0 {
		details["upstreamStatus"] = upstreamStatus
		message += fmt.Sprintf(" Upstream HTTP status: %d.", upstreamStatus)
	}
	for name, value := range dimensions {
		details[name] = value
	}
	if dimensions != nil {
		message += fmt.Sprintf(" Expected width: %d. PNG dimensions: %d by %d.",
			dimensions["expectedWidth"], dimensions["actualWidth"], dimensions["actualHeight"])
	}
	return &sdkmcp.CallToolResult{
		IsError: true, StructuredContent: map[string]any{"error": details},
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: message}},
	}
}
