package render

import (
	"fmt"
	"image/color"
	"math"
	"sort"
	"strings"
)

const (
	cardRadius    = 8.0
	cardPadX      = 16.0
	cardHeaderH   = 36.0
	cardBottomPad = 12.0
)

func drawWidgetCard(c *Canvas, t Theme, w Widget, r Rect) (state string, fidelity RenderFidelity, drawn int) {
	// Resolve card surface, border, and ink tokens honoring options.background,
	// options.textColor, options.statTone, and status washes.
	cardTheme := t
	bg := t.Surface
	border := t.Border
	isAccentCard := false
	leftAccentCol := color.NRGBA{}

	if w.Type == "stat" {
		switch w.Options.StatTone {
		case "subtle-fill":
			bg = t.Surface2
		case "accent":
			isAccentCard = true
			accentBase := widgetAccentColor(t, w, 0)
			accentDark := LerpColor(accentBase, color.NRGBA{R: 8, G: 24, B: 32, A: 255}, 0.36)
			c.FillHorizontalGradientRoundedRect(r.X, r.Y, r.W, r.H, cardRadius, accentBase, accentDark)
			border = WithAlpha(accentBase, 0.75)
			ink := ContrastInk(accentBase)
			cardTheme.Ink = ink
			cardTheme.Muted = WithAlpha(ink, 0.80)
			cardTheme.Surface = accentBase
			cardTheme.Surface2 = WithAlpha(ink, 0.16)
		default:
			// Subtle warm/critical surface tint on stat cards matching warning/critical threshold,
			// mirroring Insights' Gamma stat card styling.
			if w.Data.Threshold != nil && (w.Data.Threshold.Status == "warning" || w.Data.Threshold.Status == "critical") {
				mark, soft, _ := t.StatusColors(w.Data.Threshold.Status)
				bg = LerpColor(t.Surface, soft, 0.48)
				border = WithAlpha(mark, 0.42)
			}
		}
	}
	if !isAccentCard {
		if customBg, ok := ParseHexColor(w.Options.Background); ok {
			bg = customBg
			cardTheme.Surface = customBg
			ink := ContrastInk(customBg)
			cardTheme.Ink = ink
			cardTheme.Muted = WithAlpha(ink, 0.72)
		}
		if w.Data.Attention == "critical" || w.Data.Attention == "failed" {
			border = WithAlpha(t.StatusCritical, 0.52)
			leftAccentCol = t.StatusCritical
		} else if w.Data.Attention == "warning" {
			border = WithAlpha(t.StatusWarning, 0.46)
		} else if w.Data.SLO != nil && w.Data.SLO.State == "breaching" {
			border = WithAlpha(t.StatusCritical, 0.52)
			leftAccentCol = t.StatusCritical
		}
		c.FillRoundedRect(r.X, r.Y, r.W, r.H, cardRadius, bg)
	}
	if customText, ok := ParseHexColor(w.Options.TextColor); ok {
		cardTheme.Ink = customText
		cardTheme.Muted = WithAlpha(customText, 0.74)
	}
	c.StrokeRoundedRect(r.X, r.Y, r.W, r.H, cardRadius, 1.0, border)
	if leftAccentCol.A > 0 {
		c.FillRoundedRect(r.X, r.Y+1, 3.5, r.H-2, 2, leftAccentCol)
	}

	c.PushClip(r.X+1, r.Y+1, r.W-2, r.H-2)
	defer c.PopClip()

	// Header strip: optional statIcon badge, title, optional subtitle description, and right-side badge/unit.
	leftEdge := r.X + cardPadX
	rightEdge := r.X + r.W - cardPadX

	if w.Options.StatIcon != "" {
		iconBg := cardTheme.Surface2
		iconFg := cardTheme.Muted
		if w.Data.Threshold != nil && w.Data.Threshold.Status != "" && !isAccentCard {
			mark, soft, _ := t.StatusColors(w.Data.Threshold.Status)
			iconBg = soft
			iconFg = mark
		} else if isAccentCard {
			iconFg = cardTheme.Ink
		}
		c.FillRoundedRect(leftEdge, r.Y+11, 20, 20, 5, iconBg)
		DrawVectorIcon(c, w.Options.StatIcon, leftEdge+10, r.Y+21, 11, iconFg)
		leftEdge += 27
	}

	if !isAccentCard {
		if badgeText, badgeStatus := widgetHeaderBadge(w); badgeText != "" && w.Type != "stat" {
			pillW := drawStatusPill(c, t, rightEdge, r.Y+12, badgeText, badgeStatus, true)
			rightEdge -= pillW + 8
		} else if w.Type == "stat" && w.Data.Attention != "" && w.Data.Threshold == nil {
			if badgeText, badgeStatus := widgetHeaderBadge(w); badgeText != "" {
				pillW := drawStatusPill(c, t, rightEdge, r.Y+12, badgeText, badgeStatus, true)
				rightEdge -= pillW + 8
			}
		} else if w.Unit != "" && w.Type != "stat" && w.Kind() != "slo-summary" && w.Kind() != "threshold-gauge" && w.Options.AxisUnit != "ticks" {
			unitStyle := TextStyle{Family: FontMono, Size: 10.5, Color: cardTheme.Muted, Align: AlignRight}
			uw := c.MeasureText(w.Unit, unitStyle)
			if uw < r.W*0.3 {
				c.DrawText(w.Unit, rightEdge, r.Y+23, unitStyle)
				rightEdge -= uw + 8
			}
		}
	}

	title := strings.TrimSpace(w.Title)
	if title == "" {
		title = w.ID
	}
	titleStyle := TextStyle{Family: FontMedium, Size: 13.0, Color: cardTheme.Ink, Align: AlignLeft}
	maxTitleW := max(40.0, rightEdge-leftEdge)
	title = c.TruncateText(title, maxTitleW, titleStyle)
	if w.Type == "stat" && w.Options.StatLabelPosition == "top-right" {
		titleStyle.Align = AlignRight
		c.DrawText(title, rightEdge, r.Y+23.5, titleStyle)
	} else {
		c.DrawText(title, leftEdge, r.Y+23.5, titleStyle)
	}

	headerH := cardHeaderH
	if desc := strings.TrimSpace(w.Description); desc != "" && r.H >= 165 {
		descStyle := TextStyle{Family: FontRegular, Size: 10.5, Color: cardTheme.Muted, Align: AlignLeft}
		c.DrawText(c.TruncateText(desc, r.W-2*cardPadX, descStyle), r.X+cardPadX, r.Y+37.5, descStyle)
		headerH = 48.0
	}

	body := Rect{
		X: r.X + cardPadX,
		Y: r.Y + headerH,
		W: max(20.0, r.W-2*cardPadX),
		H: max(20.0, r.H-headerH-cardBottomPad),
	}

	spec, known := LookupChartSpec(w.Kind())
	fidelity = FidelityFallback
	if known {
		fidelity = spec.Fidelity
	}

	before := c.DrawnCount()
	// Error short-circuit.
	if w.Data.State == "error" || w.Data.Error != "" {
		msg := w.Data.Error
		if msg == "" {
			msg = "Query error"
		}
		drawEmptyOrError(c, cardTheme, body, msg, true)
		return "error", fidelity, c.DrawnCount() - before
	}

	if known && spec.Paint != nil {
		state = spec.Paint(c, cardTheme, w, body)
		return state, fidelity, c.DrawnCount() - before
	}

	// Fallback for unrecognized third-party/custom plugins outside the 36 built-in types.
	switch {
	case w.Data.SLO != nil:
		state = drawSLOSummaryWidget(c, cardTheme, w, body)
	case w.Data.Traces != nil && len(w.Data.Traces.Examples) > 0:
		state = drawTracesWidget(c, cardTheme, w, body)
	case w.Data.Records != nil && len(w.Data.Records.Rows) > 0:
		state = drawTableWidget(c, cardTheme, w, body)
	case len(w.Data.Series) > 0:
		state = drawTimeseriesWidget(c, cardTheme, w, body)
	default:
		drawEmptyOrError(c, cardTheme, body, "No data in range", false)
		state = "empty"
	}
	return state, FidelityFallback, c.DrawnCount() - before
}

func widgetHeaderBadge(w Widget) (label, status string) {
	switch w.Data.Attention {
	case "critical":
		return "CRITICAL", "critical"
	case "warning":
		return "WARNING", "warning"
	case "failed":
		return "ERROR", "critical"
	case "stale":
		return "STALE", "warning"
	}
	if w.Data.Threshold != nil && w.Data.Threshold.Status != "" && w.Data.Threshold.Status != "ok" {
		lbl := w.Data.Threshold.Label
		if lbl == "" {
			lbl = strings.ToUpper(w.Data.Threshold.Status)
		}
		return lbl, w.Data.Threshold.Status
	}
	if w.Data.SLO != nil && w.Data.SLO.State != "" {
		switch w.Data.SLO.State {
		case "meeting":
			return "MEETING", "ok"
		case "at_risk":
			return "AT RISK", "warning"
		case "breaching":
			return "BREACHING", "critical"
		}
	}
	return "", ""
}

func drawStatusPill(c *Canvas, t Theme, x, y float64, label, status string, alignRight bool) float64 {
	mark, soft, txt := t.StatusColors(status)
	style := TextStyle{Family: FontBold, Size: 9.5, Color: txt, Align: AlignLeft}
	tw := c.MeasureText(label, style)
	pillW := tw + 20
	pillH := 18.0
	px := x
	if alignRight {
		px = x - pillW
	}
	c.FillRoundedRect(px, y, pillW, pillH, 9, soft)
	c.StrokeRoundedRect(px, y, pillW, pillH, 9, 0.8, WithAlpha(mark, 0.4))
	c.FillCircle(px+7.5, y+pillH/2, 2.8, mark)
	c.DrawText(label, px+13.5, y+12.3, style)
	return pillW
}

func widgetAccentColor(t Theme, w Widget, index int) color.NRGBA {
	if index == 0 {
		if w.Data.Threshold != nil {
			if col, ok := ParseHexColor(w.Data.Threshold.Color); ok {
				return col
			}
			if w.Data.Threshold.Status != "" && w.Options.StatTone != "accent" {
				mark, _, _ := t.StatusColors(w.Data.Threshold.Status)
				return mark
			}
		}
		if col, ok := ParseHexColor(w.Color); ok {
			return col
		}
	}
	return t.SeriesColor(index, w.Options.Palette)
}

// drawStatWidget renders a KPI reading with optional inline threshold pill,
// comparison delta, stat bar, and side or background sparkline.
func drawStatWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	val, hasVal, spark := extractStatValue(w)
	if !hasVal {
		drawEmptyOrError(c, t, body, "No value", false)
		return "empty"
	}
	formatted := FormatValue(val, w.Unit, w.Decimals)
	isAccent := w.Options.StatTone == "accent"

	// Soft full-bleed background sparkline sits behind the KPI value when requested.
	showSpark := w.Options.ShowSparkline == nil || *w.Options.ShowSparkline
	sparkCol := widgetAccentColor(t, w, 0)
	if isAccent {
		sparkCol = WithAlpha(t.Ink, 0.90)
	}
	if showSpark && len(spark) >= 2 && w.Options.SparklinePlacement == "background" {
		bgSpark := Rect{
			X: body.X - 4,
			Y: body.Y + body.H*0.36,
			W: body.W + 8,
			H: body.H*0.64 + 4,
		}
		drawMiniSparklineStyled(c, t, spark, bgSpark, sparkCol, 0.18, 1.6, false)
	}

	// Reserve space for side sparkline if requested and width permits.
	sideSpark := showSpark && len(spark) >= 2 && w.Options.SparklinePlacement == "side" && body.W >= 210
	availTextW := body.W
	if sideSpark {
		availTextW = body.W * 0.56
	}

	valColor := t.Ink
	if !isAccent && w.Data.Threshold != nil {
		if col, ok := ParseHexColor(w.Data.Threshold.Color); ok {
			valColor = col
		} else if w.Data.Threshold.Status != "" && w.Data.Threshold.Status != "ok" {
			_, _, valColor = t.StatusColors(w.Data.Threshold.Status)
		}
	}

	fontSize := min(34.0, max(20.0, body.H*0.36))
	valStyle := TextStyle{Family: FontBold, Size: fontSize, Color: valColor, Align: AlignLeft}
	for fontSize > 16 && c.MeasureText(formatted, valStyle) > availTextW {
		fontSize -= 2
		valStyle.Size = fontSize
	}

	valY := body.Y + fontSize + 2
	c.DrawText(formatted, body.X, valY, valStyle)

	// Inline status pill beside the big value when threshold matched and room permits.
	valEndX := body.X + c.MeasureText(formatted, valStyle) + 10
	drewInlineThreshold := false
	if w.Data.Threshold != nil && w.Data.Threshold.Status != "" && !isAccent {
		lbl := w.Data.Threshold.Label
		if lbl == "" {
			lbl = strings.Title(w.Data.Threshold.Status) //nolint:staticcheck // Simple ASCII status tag.
		}
		if valEndX+74 <= body.X+availTextW {
			drawStatusPill(c, t, valEndX, valY-17, lbl, w.Data.Threshold.Status, false)
			drewInlineThreshold = true
		}
	}

	// Comparison delta chip & threshold label on sub-row.
	subY := valY + 18
	curX := body.X
	if comp := w.Data.Comparison; comp != nil && comp.State == "ok" && (comp.Percent != nil || comp.Delta != nil) {
		arrow := "•"
		switch comp.Direction {
		case "up":
			arrow = "▲"
		case "down":
			arrow = "▼"
		}
		var deltaTxt string
		if comp.Percent != nil {
			sign := ""
			if *comp.Percent > 0 {
				sign = "+"
			}
			deltaTxt = fmt.Sprintf("%s %s%.1f%%", arrow, sign, *comp.Percent)
		} else if comp.Delta != nil {
			sign := ""
			if *comp.Delta > 0 {
				sign = "+"
			}
			deltaTxt = fmt.Sprintf("%s %s%s", arrow, sign, FormatValue(*comp.Delta, comp.ChangeUnit, w.Decimals))
		}
		if comp.Window != "" {
			deltaTxt += " vs " + comp.Window
		}
		bg := t.Surface2
		fg := t.Muted
		if isAccent {
			fg = t.Ink
		} else {
			switch comp.Assessment {
			case "better":
				_, bg, fg = t.StatusColors("ok")
			case "worse":
				_, bg, fg = t.StatusColors("critical")
			}
		}
		chipStyle := TextStyle{Family: FontMedium, Size: 10.2, Color: fg, Align: AlignLeft}
		cw := c.MeasureText(deltaTxt, chipStyle) + 12
		if curX+cw <= body.X+availTextW+12 {
			c.FillRoundedRect(curX, subY-12, cw, 17, 4, bg)
			c.DrawText(deltaTxt, curX+6, subY, chipStyle)
			curX += cw + 8
		}
	}
	if !drewInlineThreshold && w.Data.Threshold != nil && w.Data.Threshold.Label != "" {
		mark, _, txt := t.StatusColors(w.Data.Threshold.Status)
		if isAccent {
			mark, txt = t.Ink, t.Ink
		}
		lblStyle := TextStyle{Family: FontMedium, Size: 10.5, Color: txt, Align: AlignLeft}
		if curX+20 < body.X+availTextW {
			c.FillCircle(curX+4, subY-3.5, 3, mark)
			lbl := c.TruncateText(w.Data.Threshold.Label, body.X+availTextW-(curX+11), lblStyle)
			c.DrawText(lbl, curX+11, subY, lblStyle)
		}
	}

	// Optional horizontal stat meter bar.
	barBottom := subY + 8
	if w.Options.ShowStatBar && w.Options.Min != nil && w.Options.Max != nil && *w.Options.Max > *w.Options.Min {
		barY := subY + 10
		if barY+10 <= body.Y+body.H {
			ratio := clamp01((val - *w.Options.Min) / (*w.Options.Max - *w.Options.Min))
			c.FillRoundedRect(body.X, barY, availTextW, 7, 3.5, t.Surface2)
			if fillW := availTextW * ratio; fillW > 1 {
				c.FillRoundedRect(body.X, barY, fillW, 7, 3.5, sparkCol)
			}
			barBottom = barY + 14
		}
	}

	// Side or bottom sparkline (unless already drawn as background).
	if showSpark && len(spark) >= 2 && w.Options.SparklinePlacement != "background" {
		if sideSpark {
			sideX := body.X + availTextW + 10
			sideW := body.X + body.W - sideX
			if sideW >= 46 {
				drawMiniSparklineStyled(c, t, spark, Rect{X: sideX, Y: body.Y + 4, W: sideW, H: max(24, body.H-8)}, sparkCol, 0.28, 1.8, true)
				return "ready"
			}
		}
		sparkH := body.Y + body.H - barBottom
		if sparkH >= 20 {
			drawMiniSparklineStyled(c, t, spark, Rect{
				X: body.X, Y: barBottom + 4, W: body.W, H: sparkH - 6,
			}, sparkCol, 0.24, 1.8, true)
		}
	}
	return "ready"
}

func extractStatValue(w Widget) (float64, bool, []Sample) {
	if len(w.Data.Series) > 0 {
		s := w.Data.Series[0]
		if s.Last != nil && !s.Last.Missing {
			return s.Last.Value, true, validSamples(s.History)
		}
		if s.Mean != nil {
			return *s.Mean, true, validSamples(s.History)
		}
		if pts := validSamples(s.History); len(pts) > 0 {
			return pts[len(pts)-1].Value, true, pts
		}
	}
	if w.Data.Records != nil && len(w.Data.Records.Rows) > 0 {
		for colIdx, col := range w.Data.Records.Columns {
			if col.Type == "number" && colIdx < len(w.Data.Records.Rows[0]) {
				if v, ok := asFloat(w.Data.Records.Rows[0][colIdx]); ok {
					return v, true, nil
				}
			}
		}
	}
	return 0, false, nil
}

func drawMiniSparkline(c *Canvas, t Theme, pts []Sample, area Rect, col color.NRGBA) {
	drawMiniSparklineStyled(c, t, pts, area, col, 0.24, 1.8, true)
}

func drawMiniSparklineStyled(c *Canvas, t Theme, pts []Sample, area Rect, col color.NRGBA, topAlpha, strokeW float64, showEndDot bool) {
	if len(pts) < 2 || area.W < 12 || area.H < 10 {
		return
	}
	minV, maxV := pts[0].Value, pts[0].Value
	for _, p := range pts[1:] {
		minV = min(minV, p.Value)
		maxV = max(maxV, p.Value)
	}
	span := maxV - minV
	if span < 1e-9 {
		minV -= 1
		maxV += 1
		span = 2
	}
	padY := area.H * 0.12
	drawPts := make([]Pt, len(pts))
	for i, p := range pts {
		x := area.X + area.W*float64(i)/float64(len(pts)-1)
		norm := (p.Value - minV) / span
		y := area.Y + area.H - padY - norm*(area.H-2*padY)
		drawPts[i] = Pt{X: x, Y: y}
	}
	smooth := smoothPolyline(drawPts, 5)
	if topAlpha > 0 {
		poly := make([]Pt, 0, len(smooth)+2)
		poly = append(poly, smooth...)
		poly = append(poly, Pt{X: drawPts[len(drawPts)-1].X, Y: area.Y + area.H}, Pt{X: drawPts[0].X, Y: area.Y + area.H})
		c.FillAreaGradient(poly, area.Y, area.Y+area.H, WithAlpha(col, topAlpha), WithAlpha(col, 0.01))
	}
	c.DrawPolyline(smooth, strokeW, col, "solid", false)
	if showEndDot {
		last := drawPts[len(drawPts)-1]
		c.FillCircle(last.X, last.Y, 3.6, t.Surface)
		c.FillCircle(last.X, last.Y, 2.4, col)
	}
}

// drawTimeseriesWidget draws line, area, stacked, streamgraph, or multi-series time charts
// with full Gamma styling parity (deterministic series colors, curves, gridX, axis labels,
// reference lines, thresholds, and inline/table/right legends).
func drawTimeseriesWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	series := w.Data.Series
	if len(series) == 0 && w.Data.Records != nil {
		series = recordsToSeries(w.Data.Records)
	}
	if len(series) == 0 {
		drawEmptyOrError(c, t, body, "No series data", false)
		return "empty"
	}

	kind := w.Kind()
	isStream := kind == "streamgraph"
	stacked := w.Options.Stacked || kind == "stacked-timeseries" || isStream
	curveMode := w.Options.Curve
	if curveMode == "" {
		curveMode = "monotone"
	}
	smoothCurve := curveMode == "monotone"
	stepCurve := curveMode == "step"
	strokeW := 2.0
	if w.Options.LineWidth != nil && *w.Options.LineWidth >= 0.5 && *w.Options.LineWidth <= 8 {
		strokeW = *w.Options.LineWidth
	}
	seriesCols := AssignSeriesColors(t, w, series)

	// Collect timestamps and value bounds.
	minT, maxT := math.Inf(1), math.Inf(-1)
	minV, maxV := math.Inf(1), math.Inf(-1)
	hasHistory := false
	for _, s := range series {
		pts := seriesPoints(s)
		if len(pts) > 0 {
			hasHistory = true
		}
		for _, p := range pts {
			minT = min(minT, p.Timestamp)
			maxT = max(maxT, p.Timestamp)
			minV = min(minV, p.Value)
			maxV = max(maxV, p.Value)
		}
	}
	if !hasHistory {
		return drawBarWidget(c, t, w, body)
	}
	if w.Data.RangeStartMs != nil && !math.IsNaN(*w.Data.RangeStartMs) && !math.IsInf(*w.Data.RangeStartMs, 0) {
		minT = min(minT, *w.Data.RangeStartMs)
	}
	if w.Data.RangeEndMs != nil && !math.IsNaN(*w.Data.RangeEndMs) && !math.IsInf(*w.Data.RangeEndMs, 0) {
		maxT = max(maxT, *w.Data.RangeEndMs)
	}
	if stacked && len(series) > 1 {
		minV = 0
		maxLen := 0
		for _, s := range series {
			maxLen = max(maxLen, len(seriesPoints(s)))
		}
		maxSum := 0.0
		for i := 0; i < maxLen; i++ {
			sum := 0.0
			for _, s := range series {
				pts := seriesPoints(s)
				if i < len(pts) && pts[i].Value > 0 {
					sum += pts[i].Value
				}
			}
			maxSum = max(maxSum, sum)
		}
		if isStream && cfgString(w.Config, "offset") != "zero" {
			minV = -maxSum * 0.55
			maxV = maxSum * 0.55
		} else {
			maxV = max(maxV, maxSum)
		}
	}
	if w.Options.Min != nil {
		minV = *w.Options.Min
	} else if minV > 0 && (stacked || minV < maxV*0.35) {
		minV = 0
	}
	if w.Options.Max != nil {
		maxV = *w.Options.Max
	}
	for _, th := range w.Options.Thresholds {
		if th.Value > minV && th.Value < maxV*1.6 {
			maxV = max(maxV, th.Value)
		}
	}
	for _, rl := range w.Options.ReferenceLines {
		if rl.Value > minV && rl.Value < maxV*1.6 {
			maxV = max(maxV, rl.Value)
		}
	}

	tickCount := 5
	if body.H < 170 {
		tickCount = 3
	} else if body.H < 230 {
		tickCount = 4
	}
	yMin, yMax, yTicks := NiceTicks(minV, maxV, tickCount)
	if w.Options.Min != nil {
		yMin = *w.Options.Min
	}
	if w.Options.Max != nil {
		yMax = *w.Options.Max
	}
	ySpan := yMax - yMin
	if ySpan <= 1e-12 {
		ySpan = 1
	}

	// Legend placement: right column, compact table (legendStats/legendDisplay=table), or bottom inline.
	showLegend := w.Options.ShowLegend == nil || *w.Options.ShowLegend
	legendRight := showLegend && cfgString(w.Config, "legendPosition") == "right" && body.W >= 440
	legendTable := showLegend && !legendRight && (w.Options.LegendStats || cfgString(w.Config, "legendDisplay") == "table") && body.H >= 175
	legendH := 0.0
	rightLegendW := 0.0
	if legendRight {
		rightLegendW = min(195.0, body.W*0.30)
	} else if legendTable {
		legendH = min(92.0, 20.0+float64(min(len(series), 4))*17.0)
	} else if showLegend && len(series) > 0 && body.H >= 130 {
		legendH = 22.0
		if len(series) > 4 && body.H >= 210 {
			legendH = 38.0
		}
	}

	// Optional Y/X axis captions.
	yCaptionH := 0.0
	if w.Options.YAxisLabel != "" || (w.Options.AxisUnit == "caption" && w.Unit != "") {
		yCaptionH = 13.0
	}
	xCaptionH := 0.0
	if w.Options.XAxisLabel != "" {
		xCaptionH = 14.0
	}

	tickUnit := w.Unit
	if w.Options.AxisUnit == "caption" {
		tickUnit = ""
	}
	axisFont := TextStyle{Family: FontMono, Size: 10.0, Color: t.Axis, Align: AlignRight}
	maxLabelW := 28.0
	if !isStream {
		for _, tv := range yTicks {
			maxLabelW = max(maxLabelW, c.MeasureText(FormatAxisTick(tv, tickUnit), axisFont))
		}
	} else {
		maxLabelW = 8.0
	}
	leftMargin := min(maxLabelW+10, body.W*0.26)
	if w.Options.PlotInsetLeft != nil && *w.Options.PlotInsetLeft > leftMargin {
		leftMargin = min(*w.Options.PlotInsetLeft, body.W*0.32)
	}
	rightMargin := 10.0 + rightLegendW
	if w.Options.PlotInsetRight != nil {
		rightMargin = max(rightMargin, *w.Options.PlotInsetRight)
	}
	xAxisH := 18.0 + xCaptionH
	plot := Rect{
		X: body.X + leftMargin,
		Y: body.Y + 6 + yCaptionH,
		W: max(30.0, body.W-leftMargin-rightMargin),
		H: max(30.0, body.H-6-yCaptionH-xAxisH-legendH),
	}

	if yCaptionH > 0 {
		capTxt := w.Options.YAxisLabel
		if capTxt == "" {
			capTxt = w.Unit
		}
		c.DrawText(capTxt, plot.X, body.Y+12, TextStyle{Family: FontMedium, Size: 9.5, Color: t.Muted, Align: AlignLeft})
	}

	// Gridlines & Y-axis ticks.
	showGrid := w.Options.ShowGrid == nil || *w.Options.ShowGrid
	gridStyle := w.Options.GridStyle
	if gridStyle == "" {
		gridStyle = "solid"
	}
	if !isStream {
		for _, tv := range yTicks {
			norm := (tv - yMin) / ySpan
			if norm < -0.01 || norm > 1.01 {
				continue
			}
			py := plot.Y + plot.H - norm*plot.H
			if showGrid {
				c.DrawLine(plot.X, py, plot.X+plot.W, py, 0.85, t.Grid, gridStyle)
			}
			c.DrawText(FormatAxisTick(tv, tickUnit), plot.X-7, py+3.5, axisFont)
		}
	}
	if w.Options.ShowZeroLine != nil && *w.Options.ShowZeroLine && yMin < 0 && yMax > 0 {
		zy := plot.Y + plot.H - ((0-yMin)/ySpan)*plot.H
		c.DrawLine(plot.X, zy, plot.X+plot.W, zy, 1.1, WithAlpha(t.Axis, 0.65), "solid")
	}

	// X-axis ticks + optional vertical gridX lines.
	tSpan := maxT - minT
	xTickStyle := TextStyle{Family: FontMono, Size: 9.8, Color: t.Axis, Align: AlignCenter}
	xTickCount := min(5, max(2, int(plot.W/110)))
	if tSpan > 0 {
		for i := 0; i < xTickCount; i++ {
			frac := float64(i) / float64(xTickCount-1)
			tx := plot.X + frac*plot.W
			ts := minT + frac*tSpan
			if w.Options.GridX && showGrid && i > 0 && i < xTickCount-1 {
				c.DrawLine(tx, plot.Y, tx, plot.Y+plot.H, 0.8, WithAlpha(t.Grid, 0.75), gridStyle)
			}
			st := xTickStyle
			if i == 0 {
				st.Align = AlignLeft
			} else if i == xTickCount-1 {
				st.Align = AlignRight
			}
			c.DrawText(FormatTimestamp(ts, tSpan), tx, plot.Y+plot.H+14, st)
		}
	}
	if w.Options.XAxisLabel != "" {
		c.DrawText(w.Options.XAxisLabel, plot.X+plot.W/2, plot.Y+plot.H+27,
			TextStyle{Family: FontMedium, Size: 9.5, Color: t.Muted, Align: AlignCenter})
	}

	// Plot series inside clipped plot rect (padded slightly for end-point dots).
	c.PushClip(plot.X-4, plot.Y-5, plot.W+9, plot.H+10)
	toX := func(ts float64, idx, total int) float64 {
		if tSpan > 0 {
			return plot.X + ((ts-minT)/tSpan)*plot.W
		}
		if total <= 1 {
			return plot.X + plot.W/2
		}
		return plot.X + plot.W*float64(idx)/float64(total-1)
	}
	toY := func(val float64) float64 {
		return plot.Y + plot.H - ((val-yMin)/ySpan)*plot.H
	}

	if stacked && len(series) > 1 {
		maxLen := 0
		allPts := make([][]Sample, len(series))
		for i, s := range series {
			allPts[i] = seriesPoints(s)
			maxLen = max(maxLen, len(allPts[i]))
		}
		base := make([]float64, maxLen)
		if isStream && cfgString(w.Config, "offset") != "zero" {
			// Silhouette baseline centers total stack vertically around 0.
			for i := 0; i < maxLen; i++ {
				tot := 0.0
				for _, pts := range allPts {
					if i < len(pts) && pts[i].Value > 0 {
						tot += pts[i].Value
					}
				}
				base[i] = -tot / 2
			}
		}
		areaAlpha := 0.42
		if isStream {
			areaAlpha = 0.78
		}
		if w.Options.FillOpacity != nil {
			areaAlpha = clamp01(*w.Options.FillOpacity)
		}
		for si, pts := range allPts {
			if len(pts) < 2 {
				continue
			}
			col := seriesCols[si]
			topPts := make([]Pt, len(pts))
			botPts := make([]Pt, len(pts))
			for i, p := range pts {
				lo := base[i]
				hi := lo + max(0, p.Value)
				base[i] = hi
				x := toX(p.Timestamp, i, len(pts))
				topPts[i] = Pt{X: x, Y: toY(hi)}
				botPts[i] = Pt{X: x, Y: toY(lo)}
			}
			smoothTop, smoothBot := topPts, botPts
			if stepCurve {
				smoothTop, smoothBot = stepPolyline(topPts), stepPolyline(botPts)
			} else if smoothCurve && len(pts) >= 3 {
				smoothTop = smoothPolyline(topPts, 4)
				smoothBot = smoothPolyline(botPts, 4)
			}
			poly := make([]Pt, 0, len(smoothTop)+len(smoothBot))
			poly = append(poly, smoothTop...)
			for i := len(smoothBot) - 1; i >= 0; i-- {
				poly = append(poly, smoothBot[i])
			}
			c.FillPolygon(poly, WithAlpha(col, areaAlpha))
			if !isStream {
				c.DrawPolyline(smoothTop, max(1.4, strokeW*0.85), col, "solid", false)
			}
		}
	} else {
		fillArea := w.Options.Display == "area" || (w.Options.Display == "" && len(series) <= 2)
		if w.Options.Display == "line" {
			fillArea = false
		}
		for si, s := range series {
			col := seriesCols[si]
			runs := contiguousRuns(s)
			for _, run := range runs {
				if len(run) == 0 {
					continue
				}
				pts := make([]Pt, len(run))
				for i, p := range run {
					pts[i] = Pt{X: toX(p.Timestamp, i, len(run)), Y: toY(p.Value)}
				}
				if len(pts) == 1 {
					c.FillCircle(pts[0].X, pts[0].Y, 3.2, col)
					continue
				}
				curve := pts
				if stepCurve {
					curve = stepPolyline(pts)
				} else if smoothCurve && len(pts) >= 3 {
					curve = smoothPolyline(pts, 5)
				}
				if fillArea {
					topAlpha := 0.22
					if len(series) > 1 {
						topAlpha = 0.14
					}
					if w.Options.FillOpacity != nil {
						topAlpha = clamp01(*w.Options.FillOpacity)
					}
					poly := make([]Pt, 0, len(curve)+2)
					poly = append(poly, curve...)
					poly = append(poly, Pt{X: curve[len(curve)-1].X, Y: plot.Y + plot.H}, Pt{X: curve[0].X, Y: plot.Y + plot.H})
					c.FillAreaGradient(poly, plot.Y, plot.Y+plot.H, WithAlpha(col, topAlpha), WithAlpha(col, 0.01))
				}
				c.DrawPolyline(curve, strokeW, col, "solid", false)
				if w.Options.ShowPoints || len(pts) <= 5 {
					for _, pt := range pts {
						c.FillCircle(pt.X, pt.Y, 3.2, t.Surface)
						c.FillCircle(pt.X, pt.Y, 2.1, col)
					}
				} else {
					last := pts[len(pts)-1]
					c.FillCircle(last.X, last.Y, 3.4, t.Surface)
					c.FillCircle(last.X, last.Y, 2.3, col)
				}
				if w.Options.ShowValues != nil && *w.Options.ShowValues {
					last := pts[len(pts)-1]
					vLbl := FormatAxisTick(run[len(run)-1].Value, w.Unit)
					c.DrawText(vLbl, last.X-4, max(plot.Y+10, last.Y-7),
						TextStyle{Family: FontMono, Size: 9.2, Color: col, Align: AlignRight})
				}
			}
		}
	}

	// Threshold & reference lines.
	drawRefLine := func(val float64, lbl string, col color.NRGBA) {
		if val < yMin || val > yMax {
			return
		}
		ty := toY(val)
		c.DrawLine(plot.X, ty, plot.X+plot.W, ty, 1.2, WithAlpha(col, 0.85), "dashed")
		if lbl == "" {
			lbl = FormatAxisTick(val, w.Unit)
		}
		lblStyle := TextStyle{Family: FontMedium, Size: 9.5, Color: col, Align: AlignRight}
		lw := c.MeasureText(lbl, lblStyle)
		ly := max(plot.Y+12, ty-5)
		c.FillRoundedRect(plot.X+plot.W-lw-10, ly-10, lw+8, 13, 3, WithAlpha(t.Surface, 0.88))
		c.DrawText(lbl, plot.X+plot.W-6, ly, lblStyle)
	}
	for _, th := range w.Options.Thresholds {
		col := t.StatusWarning
		if parsed, ok := ParseHexColor(th.Color); ok {
			col = parsed
		} else if th.Status != "" {
			col, _, _ = t.StatusColors(th.Status)
		}
		drawRefLine(th.Value, th.Label, col)
	}
	for _, rl := range w.Options.ReferenceLines {
		col := t.Accent
		if parsed, ok := ParseHexColor(rl.Color); ok {
			col = parsed
		}
		drawRefLine(rl.Value, rl.Label, col)
	}
	c.PopClip()

	// Legend rendering (right column, tabular stats, or compact inline row).
	if legendRight {
		drawSeriesLegendRight(c, t, w, series, seriesCols, Rect{
			X: body.X + body.W - rightLegendW + 10,
			Y: plot.Y,
			W: rightLegendW - 10,
			H: plot.H,
		})
	} else if legendTable {
		drawSeriesLegendTable(c, t, w, series, seriesCols, Rect{
			X: body.X,
			Y: body.Y + body.H - legendH + 4,
			W: body.W,
			H: legendH - 4,
		})
	} else if legendH > 0 {
		drawSeriesLegend(c, t, w, series, seriesCols, Rect{
			X: body.X,
			Y: body.Y + body.H - legendH + 4,
			W: body.W,
			H: legendH - 4,
		})
	}
	return "ready"
}

func drawSeriesLegend(c *Canvas, t Theme, w Widget, series []Series, cols []color.NRGBA, area Rect) {
	labelStyle := TextStyle{Family: FontRegular, Size: 10.5, Color: t.Muted, Align: AlignLeft}
	valStyle := TextStyle{Family: FontMono, Size: 10.2, Color: t.Ink, Align: AlignLeft}
	curX := area.X
	curY := area.Y + 11
	maxLines := 1
	if area.H >= 28 {
		maxLines = 2
	}
	line := 0
	for i, s := range series {
		name := seriesDisplayName(s, i)
		name = c.TruncateText(name, min(145.0, area.W*0.36), labelStyle)
		valTxt := ""
		if s.Last != nil && !s.Last.Missing {
			valTxt = FormatValue(s.Last.Value, w.Unit, w.Decimals)
		}
		itemW := 15 + c.MeasureText(name, labelStyle)
		if valTxt != "" {
			itemW += 6 + c.MeasureText(valTxt, valStyle)
		}
		if curX+itemW > area.X+area.W && curX > area.X {
			line++
			if line >= maxLines {
				rem := fmt.Sprintf("+%d more", len(series)-i)
				c.DrawText(rem, area.X+area.W, curY, TextStyle{Family: FontRegular, Size: 10, Color: t.Muted, Align: AlignRight})
				break
			}
			curX = area.X
			curY += 15
		}
		c.FillRoundedRect(curX, curY-5.5, 11, 3.5, 1.7, cols[i])
		c.DrawText(name, curX+14, curY, labelStyle)
		nx := curX + 14 + c.MeasureText(name, labelStyle)
		if valTxt != "" {
			c.DrawText(valTxt, nx+6, curY, valStyle)
		}
		curX += itemW + 14
	}
}

func drawSeriesLegendRight(c *Canvas, t Theme, w Widget, series []Series, cols []color.NRGBA, area Rect) {
	rowH := 20.0
	maxRows := min(len(series), max(1, int(area.H/rowH)))
	lblStyle := TextStyle{Family: FontRegular, Size: 10.2, Color: t.Muted, Align: AlignLeft}
	valStyle := TextStyle{Family: FontMono, Size: 10.0, Color: t.Ink, Align: AlignRight}
	for i := 0; i < maxRows; i++ {
		ry := area.Y + float64(i)*rowH + 12
		c.FillRoundedRect(area.X, ry-5.5, 9, 3.5, 1.6, cols[i])
		valTxt := "—"
		if series[i].Last != nil && !series[i].Last.Missing {
			valTxt = FormatValue(series[i].Last.Value, w.Unit, w.Decimals)
		}
		vw := c.MeasureText(valTxt, valStyle)
		name := c.TruncateText(seriesDisplayName(series[i], i), max(20, area.W-vw-18), lblStyle)
		c.DrawText(name, area.X+13, ry, lblStyle)
		c.DrawText(valTxt, area.X+area.W, ry, valStyle)
	}
}

func drawSeriesLegendTable(c *Canvas, t Theme, w Widget, series []Series, cols []color.NRGBA, area Rect) {
	c.DrawLine(area.X, area.Y, area.X+area.W, area.Y, 0.8, t.Border, "solid")
	hdrSt := TextStyle{Family: FontBold, Size: 9.0, Color: t.Muted, Align: AlignRight}
	colLast := area.X + area.W - 130
	colMean := area.X + area.W - 65
	colMax := area.X + area.W
	c.DrawText("SERIES", area.X, area.Y+12, TextStyle{Family: FontBold, Size: 9.0, Color: t.Muted, Align: AlignLeft})
	c.DrawText("LAST", colLast, area.Y+12, hdrSt)
	c.DrawText("MEAN", colMean, area.Y+12, hdrSt)
	c.DrawText("MAX", colMax, area.Y+12, hdrSt)

	rowH := 16.5
	maxRows := min(len(series), max(1, int((area.H-15)/rowH)))
	nameSt := TextStyle{Family: FontRegular, Size: 10.0, Color: t.Ink, Align: AlignLeft}
	numSt := TextStyle{Family: FontMono, Size: 9.8, Color: t.Muted, Align: AlignRight}
	lastSt := TextStyle{Family: FontMono, Size: 9.8, Color: t.Ink, Align: AlignRight}

	for i := 0; i < maxRows; i++ {
		s := series[i]
		ry := area.Y + 26 + float64(i)*rowH
		c.FillRoundedRect(area.X, ry-5.5, 9, 3.5, 1.5, cols[i])
		c.DrawText(c.TruncateText(seriesDisplayName(s, i), max(40, colLast-area.X-78), nameSt), area.X+13, ry, nameSt)
		if s.Last != nil && !s.Last.Missing {
			c.DrawText(FormatAxisTick(s.Last.Value, w.Unit), colLast, ry, lastSt)
		}
		if s.Mean != nil {
			c.DrawText(FormatAxisTick(*s.Mean, w.Unit), colMean, ry, numSt)
		}
		if s.Max != nil {
			c.DrawText(FormatAxisTick(*s.Max, w.Unit), colMax, ry, numSt)
		}
	}
}

type barItem struct {
	label string
	value float64
	color color.NRGBA
}

// drawBarWidget draws horizontal or vertical rounded bars honoring barRadius, barGap,
// showValues, thresholds, resourceLabelTheme, and kubernetes-resource-bars limits.
func drawBarWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	if w.Kind() == "kubernetes-resource-bars" && cfgString(w.Config, "displayMode") == "memory-request-ledger" {
		return drawMemoryRequestLedgerWidget(c, t, w, body)
	}
	items := extractBarItems(t, w)
	if len(items) == 0 {
		drawEmptyOrError(c, t, body, "No bar data", false)
		return "empty"
	}
	radius := 4.0
	if w.Options.BarRadius != nil {
		radius = *w.Options.BarRadius
	}
	maxVal := 0.0
	maxLblLen := 0
	for _, it := range items {
		maxVal = max(maxVal, math.Abs(it.value))
		maxLblLen = max(maxLblLen, len([]rune(it.label)))
	}
	if w.Options.Max != nil && *w.Options.Max > maxVal {
		maxVal = *w.Options.Max
	}
	if maxVal <= 0 {
		maxVal = 1
	}

	horizontal := cfgString(w.Config, "orientation") == "horizontal" ||
		w.Kind() == "records-bar" ||
		w.Kind() == "kubernetes-resource-bars" ||
		(len(items) > 1 && maxLblLen > 9) ||
		body.W < float64(len(items))*52

	if horizontal {
		drawHorizontalBars(c, t, w, body, items, maxVal, radius)
		return "ready"
	}
	drawVerticalBars(c, t, w, body, items, maxVal, radius)
	return "ready"
}

type memoryLedgerRow struct {
	pod          string
	usedMiB      *float64
	requestMiB   *float64
	ratioPercent *float64
	stateLabel   string
	stateOrder   int
}

var memoryUnitToMiBFactor = map[string]float64{
	"":         1.0 / (1024 * 1024),
	"B":        1.0 / (1024 * 1024),
	"b":        1.0 / (1024 * 1024),
	"byte":     1.0 / (1024 * 1024),
	"bytes":    1.0 / (1024 * 1024),
	"decbytes": 1.0 / (1024 * 1024),
	"KiB":      1.0 / 1024,
	"kib":      1.0 / 1024,
	"MiB":      1.0,
	"mib":      1.0,
	"GiB":      1024.0,
	"gib":      1024.0,
	"TiB":      1024.0 * 1024.0,
	"tib":      1024.0 * 1024.0,
	"KB":       1e3 / (1024 * 1024),
	"kB":       1e3 / (1024 * 1024),
	"MB":       1e6 / (1024 * 1024),
	"GB":       1e9 / (1024 * 1024),
}

func convertToMiB(val float64, unit string) (float64, bool) {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, false
	}
	factor, ok := memoryUnitToMiBFactor[strings.TrimSpace(unit)]
	if !ok {
		return 0, false
	}
	return val * factor, true
}

type memoryLedgerBucket struct {
	pod        string
	usedMiB    *float64
	requestMiB *float64
}

func collectMemoryLedgerBuckets(w *Widget) map[string]*memoryLedgerBucket {
	byPod := map[string]*memoryLedgerBucket{}
	for i := range w.Data.Series {
		s := &w.Data.Series[i]
		sig := s.Labels["signal"]
		if sig != "memory-usage" && sig != "memory-request" {
			continue
		}
		pod := strings.TrimSpace(s.Labels["pod"])
		if pod == "" {
			continue
		}
		key := pod
		if ns := strings.TrimSpace(s.Labels["namespace"]); ns != "" {
			key = ns + "/" + pod
		}
		b, ok := byPod[key]
		if !ok {
			b = &memoryLedgerBucket{pod: pod}
			byPod[key] = b
		}
		assignMemoryBucketValue(b, sig, s, w.Unit)
	}
	return byPod
}

func assignMemoryBucketValue(b *memoryLedgerBucket, sig string, s *Series, fallbackUnit string) {
	if s.Last == nil || s.Last.Missing {
		return
	}
	unit := s.Labels["unit"]
	if unit == "" {
		unit = fallbackUnit
	}
	mib, valid := convertToMiB(s.Last.Value, unit)
	if !valid {
		return
	}
	v := mib
	if sig == "memory-usage" {
		b.usedMiB = &v
	} else {
		b.requestMiB = &v
	}
}

func buildMemoryLedgerRows(byPod map[string]*memoryLedgerBucket, initialScaleMax float64) (rows []memoryLedgerRow, scaleMax float64) {
	rows = make([]memoryLedgerRow, 0, len(byPod))
	scaleMax = initialScaleMax
	for _, b := range byPod {
		row := classifyMemoryLedgerBucket(b)
		if row.ratioPercent != nil && *row.ratioPercent > scaleMax {
			scaleMax = math.Ceil(*row.ratioPercent/100.0) * 100.0
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		return memoryLedgerRowBefore(rows[i], rows[j])
	})
	return rows, scaleMax
}

func classifyMemoryLedgerBucket(b *memoryLedgerBucket) memoryLedgerRow {
	row := memoryLedgerRow{pod: b.pod, usedMiB: b.usedMiB, requestMiB: b.requestMiB}
	switch {
	case b.usedMiB == nil:
		row.stateLabel, row.stateOrder = "Usage unavailable", 5
	case b.requestMiB == nil:
		row.stateLabel, row.stateOrder = "Request absent", 3
	case *b.requestMiB == 0:
		row.stateLabel, row.stateOrder = "Zero request", 4
	default:
		r := (*b.usedMiB / *b.requestMiB) * 100.0
		row.ratioPercent = &r
		switch {
		case *b.usedMiB == 0:
			row.stateLabel, row.stateOrder = "Observed zero", 2
		case r > 100:
			row.stateLabel, row.stateOrder = "Above request", 0
		default:
			row.stateLabel, row.stateOrder = "Within request", 1
		}
	}
	return row
}

func memoryLedgerRowBefore(a, b memoryLedgerRow) bool {
	if a.ratioPercent != nil && b.ratioPercent != nil {
		if *a.ratioPercent != *b.ratioPercent {
			return *a.ratioPercent > *b.ratioPercent
		}
		return a.pod < b.pod
	}
	if a.ratioPercent != nil || b.ratioPercent != nil {
		return a.ratioPercent != nil
	}
	if a.stateOrder != b.stateOrder {
		return a.stateOrder < b.stateOrder
	}
	return a.pod < b.pod
}

func drawMemoryLedgerRatioBar(c *Canvas, t *Theme, ratio *float64, trackX, trackW, refX, cy, rowH, scaleMax, pctColW float64, barColor color.NRGBA) {
	if ratio == nil {
		c.DrawText("—", trackX+trackW+pctColW, cy+3, TextStyle{Family: FontMono, Size: 9.5, Color: t.Muted, Align: AlignRight})
		return
	}
	barH := min(11.0, rowH*0.55)
	c.FillRoundedRect(trackX, cy-barH/2, trackW, barH, 2, t.Surface2)
	if *ratio == 0 {
		c.FillRoundedRect(trackX, cy-barH/2, 2, barH, 1, t.Ink)
	} else {
		fw := max(2.0, trackW*clamp01(*ratio/scaleMax))
		fill := barColor
		if *ratio <= 100 {
			fill = t.StatusOK
		}
		c.FillRoundedRect(trackX, cy-barH/2, fw, barH, 2, fill)
	}
	c.DrawLine(refX, cy-barH/2-2, refX, cy+barH/2+2, 1.0, WithAlpha(t.Ink, 0.65), "dashed")
	c.DrawText(fmt.Sprintf("%.1f%%", *ratio), trackX+trackW+pctColW, cy+3, TextStyle{Family: FontMono, Size: 9.5, Color: t.Ink, Align: AlignRight})
}

func memoryLedgerStateColor(t *Theme, label string) color.NRGBA {
	switch label {
	case "Above request":
		return t.StatusWarning
	case "Within request":
		return t.StatusOK
	default:
		return t.Muted
	}
}

//nolint:gocritic // Matches the uniform draw*Widget(c, t, w, body) dispatch signature in charts.go.
func drawMemoryRequestLedgerWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	byPod := collectMemoryLedgerBuckets(&w)
	if len(byPod) == 0 {
		drawEmptyOrError(c, t, body, "No pod memory data", false)
		return "empty"
	}

	scaleMax := 500.0
	if cfgMax, ok := cfgFloat(w.Config, "scaleMaxPercent"); ok && cfgMax >= 100 {
		scaleMax = min(2000.0, cfgMax)
	}
	rows, scaleMax := buildMemoryLedgerRows(byPod, scaleMax)

	hdrY := body.Y + 11
	c.DrawText("Pod", body.X, hdrY, TextStyle{Family: FontBold, Size: 9.2, Color: t.Muted, Align: AlignLeft})
	c.DrawText("Request is not a memory limit", body.X+body.W, hdrY, TextStyle{Family: FontRegular, Size: 9.0, Color: t.Muted, Align: AlignRight})

	podColW := min(175.0, body.W*0.36)
	stateColW := 96.0
	pctColW := 48.0
	trackX := body.X + podColW + 8
	trackW := max(48.0, body.W-podColW-stateColW-pctColW-20)
	refX := trackX + trackW*(100.0/scaleMax)

	listTop := body.Y + 20
	c.DrawLine(body.X, listTop, body.X+body.W, listTop, 0.8, t.Border, "solid")
	rowH := min(24.0, max(16.0, (body.H-24)/float64(max(1, len(rows)))))
	maxRows := min(len(rows), max(1, int((body.H-24)/rowH)))
	podStyle := TextStyle{Family: FontMono, Size: 9.5, Color: t.Ink, Align: AlignLeft}
	barColor := t.AccentText
	if len(t.Series) > 0 {
		barColor = t.Series[0]
	}

	for i := range maxRows {
		r := rows[i]
		cy := listTop + 4 + float64(i)*rowH + rowH/2
		c.DrawText(c.TruncateText(r.pod, podColW-4, podStyle), body.X, cy+3, podStyle)
		drawMemoryLedgerRatioBar(c, &t, r.ratioPercent, trackX, trackW, refX, cy, rowH, scaleMax, pctColW, barColor)
		c.DrawText(r.stateLabel, body.X+body.W-stateColW+4, cy+3, TextStyle{Family: FontRegular, Size: 9.2, Color: memoryLedgerStateColor(&t, r.stateLabel), Align: AlignLeft})
	}
	return "ready"
}

func drawHorizontalBars(c *Canvas, t Theme, w Widget, body Rect, items []barItem, maxVal, radius float64) {
	maxRows := min(len(items), max(3, int(body.H/26)))
	if m, ok := cfgFloat(w.Config, "maxGroups"); ok && m >= 1 {
		maxRows = min(maxRows, int(m))
	}
	items = items[:maxRows]
	rowH := body.H / float64(len(items))
	gapFrac := 0.44
	if w.Options.BarGap != nil {
		gapFrac = clamp01(*w.Options.BarGap)
	}
	barH := min(20.0, max(7.0, rowH*(1-gapFrac)))

	lblStyle := resourceLabelStyle(t, w.Options.ResourceLabelTheme)
	valStyle := TextStyle{Family: FontMono, Size: 10.5, Color: t.Muted, Align: AlignRight}
	showValues := w.Options.ShowValues == nil || *w.Options.ShowValues

	lblColW := min(160.0, body.W*0.34)
	valColW := 66.0
	if !showValues {
		valColW = 0
	}
	barX := body.X + lblColW + 8
	barW := max(30.0, body.W-lblColW-valColW-16)
	showLimits, _ := cfgBool(w.Config, "showLimits")

	for i, it := range items {
		cy := body.Y + float64(i)*rowH + rowH/2
		lbl := c.TruncateText(it.label, lblColW-4, lblStyle)
		if w.Options.ResourceLabelTheme == "badge-pills" {
			pw := min(lblColW, c.MeasureText(lbl, lblStyle)+12)
			c.FillRoundedRect(body.X, cy-9, pw, 18, 9, t.Surface2)
			c.DrawText(lbl, body.X+6, cy+3.5, lblStyle)
		} else {
			c.DrawText(lbl, body.X, cy+4, lblStyle)
		}
		c.FillRoundedRect(barX, cy-barH/2, barW, barH, radius, t.Surface2)
		ratio := clamp01(math.Abs(it.value) / maxVal)
		if fw := max(3.0, barW*ratio); fw > 0 {
			c.FillRoundedRect(barX, cy-barH/2, fw, barH, radius, it.color)
		}
		if showLimits {
			limX := barX + barW*0.85
			c.DrawLine(limX, cy-barH/2-2, limX, cy+barH/2+2, 1.4, WithAlpha(t.StatusWarning, 0.85), "solid")
		}
		if showValues {
			c.DrawText(FormatValue(it.value, w.Unit, w.Decimals), body.X+body.W, cy+4, valStyle)
		}
	}
}

func resourceLabelStyle(t Theme, themeName string) TextStyle {
	switch themeName {
	case "mono-terminal":
		return TextStyle{Family: FontMono, Size: 10.2, Color: t.Ink, Align: AlignLeft}
	case "badge-pills":
		return TextStyle{Family: FontMedium, Size: 9.8, Color: t.Ink, Align: AlignLeft}
	case "high-contrast":
		return TextStyle{Family: FontBold, Size: 11.0, Color: t.Ink, Align: AlignLeft}
	case "accent-ink":
		return TextStyle{Family: FontMedium, Size: 10.8, Color: t.AccentText, Align: AlignLeft}
	case "compact-muted":
		return TextStyle{Family: FontRegular, Size: 10.0, Color: t.Muted, Align: AlignLeft}
	default:
		return TextStyle{Family: FontRegular, Size: 11.0, Color: t.Ink, Align: AlignLeft}
	}
}

func drawVerticalBars(c *Canvas, t Theme, w Widget, body Rect, items []barItem, maxVal, radius float64) {
	_, yMax, yTicks := NiceTicks(0, maxVal, 4)
	if yMax <= 0 {
		yMax = 1
	}
	axisStyle := TextStyle{Family: FontMono, Size: 10.0, Color: t.Axis, Align: AlignRight}
	leftM := 36.0
	for _, tv := range yTicks {
		leftM = max(leftM, c.MeasureText(FormatAxisTick(tv, w.Unit), axisStyle)+8)
	}
	plot := Rect{
		X: body.X + leftM,
		Y: body.Y + 14,
		W: max(30.0, body.W-leftM-6),
		H: max(30.0, body.H-36),
	}
	showGrid := w.Options.ShowGrid == nil || *w.Options.ShowGrid
	gridStyle := w.Options.GridStyle
	if gridStyle == "" {
		gridStyle = "solid"
	}
	for _, tv := range yTicks {
		py := plot.Y + plot.H - (tv/yMax)*plot.H
		if showGrid {
			c.DrawLine(plot.X, py, plot.X+plot.W, py, 0.85, t.Grid, gridStyle)
		}
		c.DrawText(FormatAxisTick(tv, w.Unit), plot.X-7, py+3.5, axisStyle)
	}

	n := len(items)
	slotW := plot.W / float64(n)
	fillFrac := 0.64
	if w.Options.BarGap != nil {
		fillFrac = max(0.2, 1.0-*w.Options.BarGap)
	}
	barW := min(54.0, max(8.0, slotW*fillFrac))
	xStyle := TextStyle{Family: FontRegular, Size: 10.2, Color: t.Axis, Align: AlignCenter}
	topValStyle := TextStyle{Family: FontMono, Size: 9.5, Color: t.Muted, Align: AlignCenter}
	showValues := (w.Options.ShowValues != nil && *w.Options.ShowValues) || (w.Options.ShowValues == nil && slotW >= 44)

	for i, it := range items {
		cx := plot.X + slotW*(float64(i)+0.5)
		bh := max(2.0, (clamp01(math.Abs(it.value)/yMax))*plot.H)
		by := plot.Y + plot.H - bh
		c.FillRoundedRect(cx-barW/2, by, barW, bh, radius, it.color)
		if showValues {
			c.DrawText(FormatAxisTick(it.value, w.Unit), cx, max(plot.Y-2, by-4), topValStyle)
		}
		lbl := c.TruncateText(it.label, slotW-4, xStyle)
		c.DrawText(lbl, cx, plot.Y+plot.H+15, xStyle)
	}
}

func extractBarItems(t Theme, w Widget) []barItem {
	if len(w.Data.Series) > 0 {
		cols := AssignSeriesColors(t, w, w.Data.Series)
		out := make([]barItem, 0, len(w.Data.Series))
		for i, s := range w.Data.Series {
			var v float64
			has := false
			if s.Last != nil && !s.Last.Missing {
				v, has = s.Last.Value, true
			} else if s.Mean != nil {
				v, has = *s.Mean, true
			}
			if !has {
				continue
			}
			col := cols[i]
			if len(w.Options.Thresholds) > 0 {
				col = statusColorForValue(t, w, Sample{Value: v})
			}
			out = append(out, barItem{
				label: seriesDisplayName(s, i),
				value: v,
				color: col,
			})
		}
		if len(out) > 0 {
			return out
		}
	}
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		lblIdx, valIdx := pickLabelAndValueCols(rec, w.Config)
		if valIdx >= 0 {
			out := make([]barItem, 0, len(rec.Rows))
			for i, row := range rec.Rows {
				if valIdx >= len(row) {
					continue
				}
				v, ok := asFloat(row[valIdx])
				if !ok {
					continue
				}
				lbl := fmt.Sprintf("#%d", i+1)
				if lblIdx >= 0 && lblIdx < len(row) {
					if s := asString(row[lblIdx]); s != "" {
						lbl = s
					}
				}
				col := t.SeriesColor(i, w.Options.Palette)
				if len(w.Options.Thresholds) > 0 {
					col = statusColorForValue(t, w, Sample{Value: v})
				}
				out = append(out, barItem{
					label: lbl,
					value: v,
					color: col,
				})
			}
			return out
		}
	}
	return nil
}

// drawPieWidget renders an anti-aliased donut or pie chart with optional leader-line
// callouts (options.pieCallout) and an aligned share legend.
func drawPieWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	items := extractBarItems(t, w)
	if len(items) == 0 {
		drawEmptyOrError(c, t, body, "No slice data", false)
		return "empty"
	}
	total := 0.0
	filtered := items[:0]
	for _, it := range items {
		if it.value > 0 {
			total += it.value
			filtered = append(filtered, it)
		}
	}
	if total <= 0 || len(filtered) == 0 {
		drawEmptyOrError(c, t, body, "No positive values", false)
		return "empty"
	}
	sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].value > filtered[j].value })

	donut := true
	if v, ok := cfgBool(w.Config, "donut"); ok {
		donut = v
	}
	showLegend := w.Options.ShowLegend == nil || *w.Options.ShowLegend
	calloutMode := w.Options.PieCallout && body.W >= 260 && body.H >= 150

	var cx, cy, rOuter float64
	var legendRect Rect
	if calloutMode {
		rOuter = max(24.0, min(body.W*0.30, body.H*0.42)-6)
		cx = body.X + body.W/2
		cy = body.Y + body.H/2
		showLegend = false
	} else if !showLegend {
		rOuter = max(24.0, min(body.W, body.H)/2-8)
		cx = body.X + body.W/2
		cy = body.Y + body.H/2
	} else if body.W >= 260 {
		ringAreaW := min(body.W*0.48, body.H+20)
		rOuter = max(24.0, min(ringAreaW, body.H)/2-8)
		cx = body.X + ringAreaW/2
		cy = body.Y + body.H/2
		legendRect = Rect{
			X: body.X + ringAreaW + 12,
			Y: body.Y + 6,
			W: max(60.0, body.W-ringAreaW-12),
			H: body.H - 12,
		}
	} else {
		rOuter = max(22.0, min(body.W, body.H*0.58)/2-6)
		cx = body.X + body.W/2
		cy = body.Y + rOuter + 6
		legendRect = Rect{
			X: body.X,
			Y: cy + rOuter + 10,
			W: body.W,
			H: max(20.0, body.Y+body.H-(cy+rOuter+10)),
		}
	}
	rInner := 0.0
	if donut {
		rInner = rOuter * 0.58
	}

	angle := -math.Pi / 2
	gap := 0.018
	if len(filtered) == 1 {
		gap = 0
	}
	for i, it := range filtered {
		sweep := (it.value / total) * 2 * math.Pi
		if sweep > gap*1.5 {
			c.FillAnnularSector(cx, cy, rInner, rOuter, angle+gap/2, angle+sweep-gap/2, it.color)
		} else {
			c.FillAnnularSector(cx, cy, rInner, rOuter, angle, angle+sweep, it.color)
		}
		if calloutMode && i < 6 && sweep > 0.14 {
			mid := angle + sweep/2
			p1 := Pt{X: cx + (rOuter+2)*math.Cos(mid), Y: cy + (rOuter+2)*math.Sin(mid)}
			p2 := Pt{X: cx + (rOuter+14)*math.Cos(mid), Y: cy + (rOuter+14)*math.Sin(mid)}
			rightSide := math.Cos(mid) >= 0
			p3 := Pt{X: p2.X - 14, Y: p2.Y}
			align := AlignRight
			lblX := p3.X - 4
			if rightSide {
				p3.X = p2.X + 14
				align = AlignLeft
				lblX = p3.X + 4
			}
			c.DrawPolyline([]Pt{p1, p2, p3}, 1.0, WithAlpha(it.color, 0.78), "solid", false)
			c.FillCircle(p1.X, p1.Y, 2.0, it.color)
			txt := fmt.Sprintf("%s %.0f%%", it.label, (it.value/total)*100)
			st := TextStyle{Family: FontMedium, Size: 9.8, Color: t.Ink, Align: align}
			maxW := max(28.0, body.W/2-rOuter-32)
			c.DrawText(c.TruncateText(txt, maxW, st), lblX, p3.Y+3.5, st)
		}
		angle += sweep
	}

	if donut && rInner >= 22 {
		totStr := FormatValue(total, w.Unit, w.Decimals)
		numStyle := TextStyle{Family: FontBold, Size: min(17.0, rInner*0.44), Color: t.Ink, Align: AlignCenter}
		totStr = c.TruncateText(totStr, rInner*1.75, numStyle)
		c.DrawText(totStr, cx, cy+4, numStyle)
		c.DrawText("TOTAL", cx, cy+16, TextStyle{Family: FontMedium, Size: 8.5, Color: t.Muted, Align: AlignCenter})
	}

	if showLegend {
		rowH := 22.0
		maxRows := min(len(filtered), max(1, int(legendRect.H/rowH)))
		startY := legendRect.Y + max(0, (legendRect.H-float64(maxRows)*rowH)/2)
		nameStyle := TextStyle{Family: FontRegular, Size: 11.0, Color: t.Ink, Align: AlignLeft}
		pctStyle := TextStyle{Family: FontMono, Size: 10.5, Color: t.Muted, Align: AlignRight}
		for i := 0; i < maxRows; i++ {
			it := filtered[i]
			ry := startY + float64(i)*rowH + 13
			c.FillCircle(legendRect.X+5, ry-3.5, 4, it.color)
			pct := fmt.Sprintf("%.1f%%", (it.value/total)*100)
			pctW := c.MeasureText(pct, pctStyle)
			lbl := c.TruncateText(it.label, max(24.0, legendRect.W-pctW-22), nameStyle)
			c.DrawText(lbl, legendRect.X+15, ry, nameStyle)
			c.DrawText(pct, legendRect.X+legendRect.W, ry, pctStyle)
		}
	}
	return "ready"
}

func validSamples(in []Sample) []Sample {
	out := make([]Sample, 0, len(in))
	for _, s := range in {
		if !s.Missing && !math.IsNaN(s.Value) && !math.IsInf(s.Value, 0) {
			out = append(out, s)
		}
	}
	return out
}

func seriesPoints(s Series) []Sample {
	if pts := validSamples(s.History); len(pts) > 0 {
		return pts
	}
	var out []Sample
	if s.First != nil && !s.First.Missing {
		out = append(out, *s.First)
	}
	if s.Last != nil && !s.Last.Missing && (len(out) == 0 || s.Last.Timestamp != out[0].Timestamp) {
		out = append(out, *s.Last)
	}
	return out
}

func contiguousRuns(s Series) [][]Sample {
	if len(s.History) == 0 {
		pts := seriesPoints(s)
		if len(pts) == 0 {
			return nil
		}
		return [][]Sample{pts}
	}
	var runs [][]Sample
	var cur []Sample
	for _, p := range s.History {
		if p.Missing || math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
			if len(cur) > 0 {
				runs = append(runs, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, p)
	}
	if len(cur) > 0 {
		runs = append(runs, cur)
	}
	return runs
}

var preferredSeriesLabelKeys = map[string]int{
	"pod":       0,
	"container": 1,
	"service":   2,
	"namespace": 3,
	"node":      4,
	"instance":  5,
	"job":       6,
}

func formatCompactLabels(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k, v := range labels {
		if k == "__name__" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Slice(keys, func(i, j int) bool {
		pi, oki := preferredSeriesLabelKeys[keys[i]]
		if !oki {
			pi = len(preferredSeriesLabelKeys)
		}
		pj, okj := preferredSeriesLabelKeys[keys[j]]
		if !okj {
			pj = len(preferredSeriesLabelKeys)
		}
		if pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, min(len(keys), 2))
	for _, k := range keys {
		if len(parts) == 2 {
			break
		}
		parts = append(parts, labels[k])
	}
	return strings.Join(parts, " · ")
}

// compactPrometheusSelector shortens canonical Prometheus label selectors such as
// `{quantile="p95"}` or `http_requests_total{service="api"}` into readable legend
// names (`p95`, `api`), mirroring ui/packages/insights/src/series-display.ts while
// leaving authored aliases untouched.
func compactPrometheusSelector(name string) string {
	open := strings.IndexByte(name, '{')
	if open < 0 || !strings.HasSuffix(name, "}") {
		return ""
	}
	inner := strings.TrimSpace(name[open+1 : len(name)-1])
	if inner == "" {
		return ""
	}
	labels := make(map[string]string)
	for len(inner) > 0 {
		eq := strings.IndexByte(inner, '=')
		if eq <= 0 {
			return ""
		}
		key := strings.TrimSpace(inner[:eq])
		rest := strings.TrimSpace(inner[eq+1:])
		if len(rest) < 2 || rest[0] != '"' {
			return ""
		}
		// Find closing unescaped quote.
		var val strings.Builder
		closed := -1
		for i := 1; i < len(rest); i++ {
			if rest[i] == '\\' && i+1 < len(rest) {
				i++
				val.WriteByte(rest[i])
				continue
			}
			if rest[i] == '"' {
				closed = i
				break
			}
			val.WriteByte(rest[i])
		}
		if closed < 0 {
			return ""
		}
		labels[key] = val.String()
		inner = strings.TrimSpace(rest[closed+1:])
		if strings.HasPrefix(inner, ",") {
			inner = strings.TrimSpace(inner[1:])
		} else if len(inner) > 0 {
			return ""
		}
	}
	return formatCompactLabels(labels)
}

func seriesDisplayName(s Series, idx int) string {
	trimmed := strings.TrimSpace(s.Name)
	if trimmed != "" {
		if compact := compactPrometheusSelector(trimmed); compact != "" {
			return compact
		}
		return trimmed
	}
	if len(s.Labels) > 0 {
		if compact := formatCompactLabels(s.Labels); compact != "" {
			return compact
		}
	}
	return fmt.Sprintf("series %d", idx+1)
}

func recordsToSeries(rec *RecordTable) []Series {
	if rec == nil || len(rec.Rows) == 0 {
		return nil
	}
	tsCol := -1
	var numCols []int
	for i, col := range rec.Columns {
		if col.Type == "timestamp" && tsCol < 0 {
			tsCol = i
		} else if col.Type == "number" {
			numCols = append(numCols, i)
		}
	}
	if len(numCols) == 0 {
		return nil
	}
	out := make([]Series, 0, min(len(numCols), 4))
	for _, ci := range numCols[:min(len(numCols), 4)] {
		col := rec.Columns[ci]
		name := col.Label
		if name == "" {
			name = col.Key
		}
		var hist []Sample
		for ri, row := range rec.Rows {
			if ci >= len(row) {
				continue
			}
			v, ok := asFloat(row[ci])
			if !ok {
				continue
			}
			ts := float64(ri) * 60000
			if tsCol >= 0 && tsCol < len(row) {
				if parsed, ok := asFloat(row[tsCol]); ok {
					ts = parsed
				}
			}
			hist = append(hist, Sample{Timestamp: ts, Value: v})
		}
		if len(hist) > 0 {
			last := hist[len(hist)-1]
			out = append(out, Series{Name: name, Last: &last, History: hist})
		}
	}
	return out
}

func pickLabelAndValueCols(rec *RecordTable, cfg map[string]any) (labelIdx, valueIdx int) {
	labelIdx, valueIdx = -1, -1
	wantLabel := cfgString(cfg, "x", "label", "category", "bucket", "title", "group", "labelField", "categoryField", "nameField", "groupField")
	wantValue := cfgString(cfg, "y", "value", "count", "metric", "valueField", "metricField", "yField")
	for i, col := range rec.Columns {
		if wantLabel != "" && col.Key == wantLabel {
			labelIdx = i
		}
		if wantValue != "" && col.Key == wantValue {
			valueIdx = i
		}
	}
	for i, col := range rec.Columns {
		if labelIdx < 0 && col.Type == "string" {
			labelIdx = i
		}
		if valueIdx < 0 && col.Type == "number" {
			valueIdx = i
		}
	}
	return labelIdx, valueIdx
}

func cfgString(cfg map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := cfg[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func cfgFloat(cfg map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := cfg[k]; ok {
			if f, ok := asFloat(v); ok {
				return f, true
			}
		}
	}
	return 0, false
}

func cfgBool(cfg map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		if v, ok := cfg[k]; ok {
			if b, ok := v.(bool); ok {
				return b, true
			}
		}
	}
	return false, false
}

func stepPolyline(pts []Pt) []Pt {
	if len(pts) < 2 {
		return pts
	}
	out := make([]Pt, 0, len(pts)*2-1)
	out = append(out, pts[0])
	for i := 1; i < len(pts); i++ {
		out = append(out, Pt{X: pts[i].X, Y: pts[i-1].Y}, pts[i])
	}
	return out
}
