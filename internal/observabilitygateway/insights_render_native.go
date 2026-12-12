package observabilitygateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	insightsrender "github.com/benebsworth/paprika/internal/insights/render"
	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

const nativeQueryDirectMaxBytes = 128 << 10

type nativeSavedDashboard struct {
	ID          string              `json:"id"`
	Title       string              `json:"title"`
	Description string              `json:"description"`
	TimeRange   string              `json:"timeRange"`
	Widgets     []nativeSavedWidget `json:"widgets"`
}

type nativeSavedWidget struct {
	ID          string                       `json:"id"`
	Title       string                       `json:"title"`
	Description string                       `json:"description"`
	Type        string                       `json:"type"`
	PluginID    string                       `json:"pluginId"`
	Unit        string                       `json:"unit"`
	Color       string                       `json:"color"`
	ProviderID  string                       `json:"providerId"`
	Query       string                       `json:"query"`
	QueryRef    json.RawMessage              `json:"queryRef"`
	Layout      *insightsrender.Layout       `json:"layout"`
	Options     insightsrender.WidgetOptions `json:"options"`
	Config      map[string]any               `json:"config"`
}

type nativeQueryResponse struct {
	Dashboard struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		ETag  string `json:"etag"`
	} `json:"dashboard"`
	ObservedAt string `json:"observedAt"`
	Range      struct {
		Start       string  `json:"start"`
		End         string  `json:"end"`
		StepSeconds float64 `json:"stepSeconds"`
	} `json:"range"`
	Variables map[string]variablevalue.Value `json:"variables"`
	Attention *struct {
		Widgets  int `json:"widgets"`
		Checked  int `json:"checked"`
		Critical int `json:"critical"`
		Warning  int `json:"warning"`
		Failed   int `json:"failed"`
		Stale    int `json:"stale"`
	} `json:"attention"`
	Widgets []nativeQueryWidget `json:"widgets"`
	Signals []nativeQuerySignal `json:"signals"`
}

type nativeQueryWidget struct {
	ID        string              `json:"id"`
	Title     string              `json:"title"`
	Type      string              `json:"type"`
	PluginID  string              `json:"pluginId"`
	Unit      string              `json:"unit"`
	Decimals  *int                `json:"decimals"`
	SignalID  string              `json:"signalId"`
	Error     *dashboardTextError `json:"error"`
	Attention string              `json:"attention"`
	Sample    *struct {
		State string `json:"state"`
	} `json:"sample"`
	Threshold *struct {
		State  string `json:"state"`
		Status string `json:"status"`
		Color  string `json:"color"`
		Label  string `json:"label"`
	} `json:"threshold"`
	Comparison *struct {
		State      string   `json:"state"`
		Window     string   `json:"window"`
		Delta      *float64 `json:"delta"`
		Percent    *float64 `json:"percent"`
		ChangeUnit string   `json:"changeUnit"`
		Direction  string   `json:"direction"`
		Assessment string   `json:"assessment"`
	} `json:"comparison"`
	SLO *struct {
		State     string  `json:"state"`
		Objective float64 `json:"objective"`
		Period    string  `json:"period"`
		Counts    struct {
			Meeting   int `json:"meeting"`
			AtRisk    int `json:"at_risk"` //nolint:tagliatelle // Matches wire contract.
			Breaching int `json:"breaching"`
			Unknown   int `json:"unknown"`
		} `json:"counts"`
		Groups []struct {
			Labels          map[string]string `json:"labels"`
			State           string            `json:"state"`
			Availability    *float64          `json:"availability"`
			BudgetRemaining *float64          `json:"budgetRemaining"`
		} `json:"groups"`
	} `json:"slo"`
	Ranking *struct {
		Evaluated int `json:"evaluated"`
		Columns   []struct {
			Key   string `json:"key"`
			Label string `json:"label"`
			Type  string `json:"type"`
			Unit  string `json:"unit"`
		} `json:"columns"`
		Rows     [][]any  `json:"rows"`
		Statuses []string `json:"statuses"`
	} `json:"ranking"`
}

type nativeQuerySignal struct {
	ID        string              `json:"id"`
	Kind      string              `json:"kind"`
	State     string              `json:"state"`
	Error     *dashboardTextError `json:"error"`
	Truncated bool                `json:"truncated"`
	Series    []boardSeries       `json:"series"`
	Records   *struct {
		Returned      int  `json:"returned"`
		RowsTruncated bool `json:"rowsTruncated"`
		Columns       []struct {
			Key   string `json:"key"`
			Label string `json:"label"`
			Type  string `json:"type"`
			Unit  string `json:"unit"`
		} `json:"columns"`
		Rows [][]any `json:"rows"`
	} `json:"records"`
	Traces *dashboardTextTraces `json:"traces"`
}

// renderDashboardNative queries the saved dashboard under the caller's exact human
// RBAC and renders a crisp Gamma-styled PNG or SVG entirely in-process in Go,
// without Playwright, Node, or Chromium.
//
//nolint:gocritic // Value struct is constructed directly from parsed render arguments.
func (c *InsightsAuthoringClient) renderDashboardNative(ctx context.Context, args dashboardRenderArgs, doc *insightsDocumentResult, details dashboardRenderDocDetails, targetWidget *dashboardRenderDocWidget) (*sdkmcp.CallToolResult, error) {
	var saved nativeSavedDashboard
	if err := json.Unmarshal(doc.Document, &saved); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid saved dashboard"))
	}

	// Execute live dashboard signals through the same authorized query-dashboard route.
	queryStarted := time.Now()
	histPts := 32
	maxSeries := 8
	maxTraces := 8
	qReq := dashboardQueryEnvelope{
		ID:            args.ID,
		Variables:     args.Variables,
		Range:         args.Range,
		Start:         args.Start,
		End:           args.End,
		HistoryPoints: &histPts,
		MaxSeries:     &maxSeries,
		MaxTraces:     &maxTraces,
	}
	if args.WidgetID != "" {
		qReq.WidgetIDs = []string{args.WidgetID}
	}
	qRaw, err := json.Marshal(qReq)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid dashboard query payload"))
	}
	qBody, _, err := c.requestAuthorized(ctx, http.MethodPost, "query-dashboard", qRaw, nil, false, dashboardQueryResponseBytes)
	if err != nil {
		return nil, err
	}
	queryMs := int(time.Since(queryStarted).Milliseconds())
	qBody = settleDashboardComparisons(qBody)

	var qResp nativeQueryResponse
	if unmarshalErr := json.Unmarshal(qBody, &qResp); unmarshalErr != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("insights returned an invalid dashboard query payload"))
	}
	if qResp.Dashboard.ETag != "" && doc.ETag != "" && strings.Trim(qResp.Dashboard.ETag, `"`) != strings.Trim(doc.ETag, `"`) {
		return nil, connect.NewError(connect.CodeAborted, errors.New("dashboard changed during render; render again"))
	}

	// Build native render document joining saved layout/options with live query signals.
	renderDoc := buildNativeRenderDocument(saved, qResp)

	// Optional enrichment: for single-chart record renders truncated at the 3-row preview,
	// try fetching up to 120 rows via read-only POST /api/insights/query when inline query is static.
	if args.WidgetID != "" {
		c.maybeEnrichNativeSingleRecords(ctx, saved, qResp, &renderDoc, args.WidgetID)
	}

	renderStarted := time.Now()
	renderReq := insightsrender.Request{
		Width:      args.Width,
		Height:     args.Height,
		Theme:      args.Theme,
		Chrome:     args.Chrome,
		Scale:      args.Scale,
		Padding:    args.Padding,
		WidgetID:   args.WidgetID,
		Format:     args.Format,
		RangeLabel: nativeRangeLabel(args, saved.TimeRange, qResp.Range.Start, qResp.Range.End),
		ObservedAt: qResp.ObservedAt,
		Variables:  formatNativeVariables(qResp.Variables, args.Variables),
	}
	if qResp.Attention != nil {
		renderReq.Attention = &insightsrender.AttentionSummary{
			Widgets:  qResp.Attention.Widgets,
			Checked:  qResp.Attention.Checked,
			Critical: qResp.Attention.Critical,
			Warning:  qResp.Attention.Warning,
			Failed:   qResp.Attention.Failed,
			Stale:    qResp.Attention.Stale,
		}
	}

	rendered, err := insightsrender.Render(renderDoc, renderReq)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("native dashboard render failed: %w", err))
	}
	renderMs := int(time.Since(renderStarted).Milliseconds())

	if len(rendered.Data) > dashboardRenderMaxPNG {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("rendered dashboard output exceeds 4 MiB"))
	}

	return nativeRenderResult(args, doc.ETag, details, targetWidget, rendered, queryMs, renderMs), nil
}

func buildNativeRenderDocument(saved nativeSavedDashboard, qResp nativeQueryResponse) insightsrender.Dashboard {
	sigByID := make(map[string]nativeQuerySignal, len(qResp.Signals))
	for _, s := range qResp.Signals {
		sigByID[s.ID] = s
	}
	qWidgetByID := make(map[string]nativeQueryWidget, len(qResp.Widgets))
	for i := range qResp.Widgets {
		qWidgetByID[qResp.Widgets[i].ID] = qResp.Widgets[i]
	}

	widgets := make([]insightsrender.Widget, 0, len(saved.Widgets))
	for i := range saved.Widgets {
		sw := &saved.Widgets[i]
		w := insightsrender.Widget{
			ID:          sw.ID,
			Title:       sw.Title,
			Description: sw.Description,
			Type:        sw.Type,
			PluginID:    sw.PluginID,
			Unit:        sw.Unit,
			Color:       sw.Color,
			Decimals:    sw.Options.Decimals,
			Config:      sw.Config,
			Options:     sw.Options,
		}
		if sw.Layout != nil {
			w.Layout = *sw.Layout
		}
		if qw, ok := qWidgetByID[sw.ID]; ok {
			if qw.Unit != "" && w.Unit == "" {
				w.Unit = qw.Unit
			}
			if qw.Decimals != nil && w.Decimals == nil {
				w.Decimals = qw.Decimals
			}
			w.Data.Attention = qw.Attention
			if qw.Sample != nil {
				w.Data.Freshness = qw.Sample.State
			}
			if qw.Error != nil {
				w.Data.State = "error"
				w.Data.Error = qw.Error.Message
			}
			if qw.Threshold != nil && qw.Threshold.State == "matched" {
				w.Data.Threshold = &insightsrender.MatchedThreshold{
					Status: qw.Threshold.Status,
					Color:  qw.Threshold.Color,
					Label:  qw.Threshold.Label,
				}
			}
			if qw.Comparison != nil {
				w.Data.Comparison = &insightsrender.Comparison{
					State:      qw.Comparison.State,
					Window:     qw.Comparison.Window,
					Delta:      qw.Comparison.Delta,
					Percent:    qw.Comparison.Percent,
					ChangeUnit: qw.Comparison.ChangeUnit,
					Direction:  qw.Comparison.Direction,
					Assessment: qw.Comparison.Assessment,
				}
			}
			if qw.SLO != nil {
				slo := &insightsrender.SLOSummary{
					State:     qw.SLO.State,
					Objective: qw.SLO.Objective,
					Period:    qw.SLO.Period,
				}
				slo.Counts.Meeting = qw.SLO.Counts.Meeting
				slo.Counts.AtRisk = qw.SLO.Counts.AtRisk
				slo.Counts.Breaching = qw.SLO.Counts.Breaching
				slo.Counts.Unknown = qw.SLO.Counts.Unknown
				for _, g := range qw.SLO.Groups {
					slo.Groups = append(slo.Groups, insightsrender.SLOGroup{
						Label:           compactLabelMap(g.Labels),
						State:           g.State,
						Availability:    g.Availability,
						BudgetRemaining: g.BudgetRemaining,
					})
				}
				w.Data.SLO = slo
			}
			if sig, hasSig := sigByID[qw.SignalID]; hasSig {
				attachSignalToWidget(&w, sig)
			}
			// Prefer ranked table rows (up to 10 rows + per-row statuses) when present.
			if qw.Ranking != nil && len(qw.Ranking.Rows) > 0 && len(qw.Ranking.Columns) > 0 {
				cols := make([]insightsrender.RecordColumn, len(qw.Ranking.Columns))
				for i, c := range qw.Ranking.Columns {
					cols[i] = insightsrender.RecordColumn{Key: c.Key, Label: c.Label, Type: c.Type, Unit: c.Unit}
				}
				w.Data.Records = &insightsrender.RecordTable{
					Returned:    max(qw.Ranking.Evaluated, len(qw.Ranking.Rows)),
					Columns:     cols,
					Rows:        qw.Ranking.Rows,
					RowStatuses: qw.Ranking.Statuses,
				}
				if w.Data.State == "" || w.Data.State == "empty" {
					w.Data.State = "ready"
				}
			}
		}
		widgets = append(widgets, w)
	}
	return insightsrender.Dashboard{
		ID:          saved.ID,
		Title:       saved.Title,
		Description: saved.Description,
		TimeRange:   saved.TimeRange,
		Widgets:     widgets,
	}
}

func attachSignalToWidget(w *insightsrender.Widget, sig nativeQuerySignal) {
	w.Data.Truncated = sig.Truncated
	if sig.Error != nil && w.Data.Error == "" {
		w.Data.State = "error"
		w.Data.Error = sig.Error.Message
		return
	}
	switch sig.State {
	case "ok", "partial":
		if w.Data.State == "" {
			w.Data.State = "ready"
		}
	case "empty":
		if w.Data.State == "" {
			w.Data.State = "empty"
		}
	case "error":
		w.Data.State = "error"
	}

	if len(sig.Series) > 0 {
		out := make([]insightsrender.Series, 0, len(sig.Series))
		for i := range sig.Series {
			s := &sig.Series[i]
			rs := insightsrender.Series{
				Name:   s.Name,
				Labels: s.Labels,
				Min:    s.Min,
				Max:    s.Max,
				Mean:   s.Mean,
			}
			if s.First != nil {
				rs.First = &insightsrender.Sample{Timestamp: s.First.Timestamp, Value: s.First.Value}
			}
			if s.Last != nil {
				rs.Last = &insightsrender.Sample{Timestamp: s.Last.Timestamp, Value: s.Last.Value}
			}
			if len(s.History) > 0 {
				rs.History = decodeHistorySamples(s.History)
			}
			out = append(out, rs)
		}
		w.Data.Series = out
	}

	if sig.Records != nil {
		cols := make([]insightsrender.RecordColumn, len(sig.Records.Columns))
		for i, c := range sig.Records.Columns {
			cols[i] = insightsrender.RecordColumn{Key: c.Key, Label: c.Label, Type: c.Type, Unit: c.Unit}
		}
		w.Data.Records = &insightsrender.RecordTable{
			Returned:      sig.Records.Returned,
			RowsTruncated: sig.Records.RowsTruncated,
			Columns:       cols,
			Rows:          sig.Records.Rows,
		}
	}

	if sig.Traces != nil {
		td := &insightsrender.TraceData{
			Returned:     sig.Traces.Returned,
			StatusCounts: sig.Traces.StatusCounts,
		}
		for _, ex := range sig.Traces.Examples {
			dur := 0.0
			if ex.DurationMs != nil {
				dur = *ex.DurationMs
			}
			st := 0.0
			if ex.StartTime != nil {
				st = *ex.StartTime
			}
			td.Examples = append(td.Examples, insightsrender.TraceExample{
				TraceID:    ex.TraceID,
				Service:    ex.Service,
				Operation:  ex.Operation,
				Status:     ex.Status,
				DurationMs: dur,
				StartTime:  st,
			})
		}
		w.Data.Traces = td
	}
}

func decodeHistorySamples(raw [][]json.RawMessage) []insightsrender.Sample {
	out := make([]insightsrender.Sample, 0, len(raw))
	for _, pair := range raw {
		if len(pair) < 2 {
			continue
		}
		var ts float64
		if json.Unmarshal(pair[0], &ts) != nil {
			continue
		}
		valRaw := bytes.TrimSpace(pair[1])
		if len(valRaw) == 0 || bytes.Equal(valRaw, []byte("null")) {
			out = append(out, insightsrender.Sample{Timestamp: ts, Missing: true})
			continue
		}
		var v float64
		if json.Unmarshal(valRaw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			out = append(out, insightsrender.Sample{Timestamp: ts, Missing: true})
			continue
		}
		out = append(out, insightsrender.Sample{Timestamp: ts, Value: v})
	}
	return out
}

// maybeEnrichNativeSingleRecords attempts a single read-only /api/insights/query call
// to replace a 3-row query-dashboard preview with up to 120 rows when rendering an
// individual records chart natively. Any error is safely ignored so preview rows stand.
func (c *InsightsAuthoringClient) maybeEnrichNativeSingleRecords(ctx context.Context, saved nativeSavedDashboard, qResp nativeQueryResponse, renderDoc *insightsrender.Dashboard, widgetID string) {
	var sw *nativeSavedWidget
	for i := range saved.Widgets {
		if saved.Widgets[i].ID == widgetID {
			sw = &saved.Widgets[i]
			break
		}
	}
	var rw *insightsrender.Widget
	for i := range renderDoc.Widgets {
		if renderDoc.Widgets[i].ID == widgetID {
			rw = &renderDoc.Widgets[i]
			break
		}
	}
	if sw == nil || rw == nil || rw.Data.Records == nil || !rw.Data.Records.RowsTruncated {
		return
	}
	if sw.ProviderID == "" || strings.TrimSpace(sw.Query) == "" || len(bytes.TrimSpace(sw.QueryRef)) > 0 || strings.Contains(sw.Query, "{{") {
		return
	}
	startT, err1 := time.Parse(time.RFC3339Nano, qResp.Range.Start)
	endT, err2 := time.Parse(time.RFC3339Nano, qResp.Range.End)
	if err1 != nil || err2 != nil || !endT.After(startT) {
		return
	}
	reqPayload, err := json.Marshal(map[string]any{
		"providerId": sw.ProviderID,
		"kind":       "records",
		"query":      sw.Query,
		"start":      float64(startT.Unix()),
		"end":        float64(endT.Unix()),
		"step":       max(1.0, qResp.Range.StepSeconds),
	})
	if err != nil {
		return
	}
	raw, _, err := c.requestAuthorized(ctx, http.MethodPost, "query", reqPayload, nil, false, nativeQueryDirectMaxBytes)
	if err != nil {
		return
	}
	var direct struct {
		Frame *struct {
			Fields []struct {
				Name   string `json:"name"`
				Type   string `json:"type"`
				Unit   string `json:"unit"`
				Values []any  `json:"values"`
			} `json:"fields"`
		} `json:"frame"`
	}
	if json.Unmarshal(raw, &direct) != nil || direct.Frame == nil || len(direct.Frame.Fields) == 0 {
		return
	}
	nRows := len(direct.Frame.Fields[0].Values)
	if nRows == 0 {
		return
	}
	limit := min(nRows, 120)
	nCols := min(len(direct.Frame.Fields), 12)
	cols := make([]insightsrender.RecordColumn, nCols)
	for ci := 0; ci < nCols; ci++ {
		f := direct.Frame.Fields[ci]
		cols[ci] = insightsrender.RecordColumn{Key: f.Name, Label: f.Name, Type: f.Type, Unit: f.Unit}
	}
	rows := make([][]any, limit)
	for ri := 0; ri < limit; ri++ {
		row := make([]any, nCols)
		for ci := 0; ci < nCols; ci++ {
			if ri < len(direct.Frame.Fields[ci].Values) {
				row[ci] = direct.Frame.Fields[ci].Values[ri]
			}
		}
		rows[ri] = row
	}
	rw.Data.Records = &insightsrender.RecordTable{
		Returned:      nRows,
		RowsTruncated: nRows > limit,
		Columns:       cols,
		Rows:          rows,
	}
}

func nativeRenderResult(args dashboardRenderArgs, etag string, details dashboardRenderDocDetails, targetWidget *dashboardRenderDocWidget, res *insightsrender.Result, queryMs, renderMs int) *sdkmcp.CallToolResult {
	sum := sha256.Sum256(res.Data)
	digest := hex.EncodeToString(sum[:])

	structured := map[string]any{
		"id":           args.ID,
		"etag":         etag,
		"width":        args.Width,
		"height":       res.PixelHeight,
		"theme":        args.Theme,
		"source":       "native",
		"mimeType":     res.MIMEType,
		"visualStatus": visualStatusNotRun,
		"timings": map[string]int{
			"queryMs":  queryMs,
			"renderMs": renderMs,
		},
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

	workerWidgets := make([]dashboardRenderWorkerWidget, 0, len(res.Widgets))
	fidelityByID := make(map[string]insightsrender.RenderFidelity, len(res.Widgets))
	for _, rw := range res.Widgets {
		fidelityByID[rw.ID] = rw.Fidelity
		workerWidgets = append(workerWidgets, dashboardRenderWorkerWidget{
			ID:    rw.ID,
			State: rw.State,
			Bounds: &dashboardRenderWidgetBounds{
				X: rw.Bounds.X, Y: rw.Bounds.Y, Width: rw.Bounds.Width, Height: rw.Bounds.Height,
			},
		})
	}
	renderedWidgets := buildRenderedWidgetSummaries(details.Widgets, workerWidgets, nil, args.WidgetID)
	for _, entry := range renderedWidgets {
		if id, ok := entry["id"].(string); ok && id != "" {
			if fid, hasFid := fidelityByID[id]; hasFid && fid != "" {
				entry["fidelity"] = string(fid)
			}
		}
	}
	if len(renderedWidgets) > 0 {
		structured["widgets"] = renderedWidgets
	}

	effectivePad := 24
	if args.Padding != nil {
		effectivePad = *args.Padding
	} else if args.WidgetID != "" {
		effectivePad = 20
	}
	mode := "dashboard"
	if args.WidgetID != "" {
		mode = "widget"
	}
	captureMeta := map[string]any{
		"engine":      "native",
		"mode":        mode,
		"chrome":      args.Chrome,
		"format":      res.Format,
		"mimeType":    res.MIMEType,
		"theme":       args.Theme,
		"scale":       args.Scale,
		"padding":     effectivePad,
		"pixelWidth":  res.PixelWidth,
		"pixelHeight": res.PixelHeight,
		"cssWidth":    res.CSSWidth,
		"cssHeight":   res.CSSHeight,
		"byteLength":  len(res.Data),
		"sha256":      digest,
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
	}
	structured["capture"] = captureMeta

	lines := []string{
		"Visual checks NOT RUN: rendered with the built-in native Go engine (no browser DOM checks).",
	}
	if args.WidgetID != "" {
		chartTitle := args.WidgetID
		if targetWidget != nil && targetWidget.Title != "" {
			chartTitle = targetWidget.Title
		}
		lines = append(lines, fmt.Sprintf("Native %s render of %q (%s) from %q at %dx%dpx (%dx, %s theme, %.1f KiB, sha256:%s, query %dms, render %dms).",
			strings.ToUpper(res.Format), chartTitle, args.WidgetID, details.Title,
			res.PixelWidth, res.PixelHeight, args.Scale, args.Theme, float64(len(res.Data))/1024.0, digest[:12], queryMs, renderMs))
	} else {
		lines = append(lines, fmt.Sprintf("Native %s render of %q at %dx%dpx (%dx, %s theme, %.1f KiB, sha256:%s, query %dms, render %dms).",
			strings.ToUpper(res.Format), details.Title,
			res.PixelWidth, res.PixelHeight, args.Scale, args.Theme, float64(len(res.Data))/1024.0, digest[:12], queryMs, renderMs))
	}
	if len(renderedWidgets) > 0 {
		lines = append(lines, renderedWidgetSummaryLines(renderedWidgets)...)
	}
	lines = append(lines, "Use query_dashboard for exact structured series/values or engine='browser' (when a Playwright sidecar is configured) for DOM visual QA.")

	contents := []sdkmcp.Content{&sdkmcp.TextContent{Text: strings.Join(lines, "\n")}}
	if res.Format == "svg" {
		uri := fmt.Sprintf("paprika://insights/dashboards/%s.svg", args.ID)
		if args.WidgetID != "" {
			uri = fmt.Sprintf("paprika://insights/dashboards/%s/widgets/%s.svg", args.ID, args.WidgetID)
		}
		contents = append(contents, &sdkmcp.EmbeddedResource{
			Resource: &sdkmcp.ResourceContents{
				URI:      uri,
				MIMEType: "image/svg+xml",
				Text:     string(res.Data),
			},
		})
	} else {
		contents = append(contents, &sdkmcp.ImageContent{
			Data:     res.Data,
			MIMEType: "image/png",
		})
	}
	return &sdkmcp.CallToolResult{StructuredContent: structured, Content: contents}
}

func nativeRangeLabel(args dashboardRenderArgs, savedRange, startStr, endStr string) string {
	if args.Range != "" {
		return "Last " + args.Range
	}
	if args.Start != "" && args.End != "" {
		startStr, endStr = args.Start, args.End
	}
	if startStr != "" && endStr != "" {
		s, err1 := time.Parse(time.RFC3339Nano, startStr)
		e, err2 := time.Parse(time.RFC3339Nano, endStr)
		if err1 == nil && err2 == nil {
			s, e = s.UTC(), e.UTC()
			if s.Year() == e.Year() && s.YearDay() == e.YearDay() {
				return s.Format("15:04") + "–" + e.Format("15:04") + " UTC"
			}
			return s.Format("Jan 02 15:04") + "–" + e.Format("Jan 02 15:04")
		}
	}
	if savedRange != "" {
		return "Last " + savedRange
	}
	return ""
}

func formatNativeVariables(fromQuery, fromArgs map[string]variablevalue.Value) map[string]string {
	src := fromQuery
	if len(src) == 0 {
		src = fromArgs
	}
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		if v.List {
			if len(v.Items) == 0 {
				out[k] = "All"
			} else {
				out[k] = strings.Join(v.Items, ",")
			}
		} else if s, ok := v.Text(); ok && s != "" {
			out[k] = s
		}
	}
	return out
}

func compactLabelMap(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	parts := make([]string, 0, len(labels))
	for k, v := range labels {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, ", ")
}
