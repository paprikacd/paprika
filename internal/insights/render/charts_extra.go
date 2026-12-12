package render

import (
	"fmt"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
)

// drawThresholdGaugeWidget renders either a 240° radial threshold arc gauge (basic or
// segmented LCD) or a horizontal/multi-series threshold meter bar honoring config.display,
// config.orientation, config.segments, and options.recordGaugeMode.
func drawThresholdGaugeWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	// Multi-series or explicit bar/segmented mode renders crisp horizontal threshold gauges.
	display := strings.ToLower(cfgString(w.Config, "display"))
	orient := strings.ToLower(cfgString(w.Config, "orientation"))
	isBarMode := display == "bar" || display == "segmented" || display == "lcd" ||
		orient == "horizontal" || len(w.Data.Series) > 1

	if isBarMode && len(w.Data.Series) > 0 {
		return drawHorizontalThresholdGauges(c, t, w, body)
	}

	val, hasVal, _ := extractStatValue(w)
	if !hasVal {
		drawEmptyOrError(c, t, body, "No gauge data", false)
		return "empty"
	}
	minV := 0.0
	maxV := 100.0
	if w.Options.Min != nil {
		minV = *w.Options.Min
	}
	if w.Options.Max != nil {
		maxV = *w.Options.Max
	} else if val > maxV {
		maxV = niceNum(val*1.2, false)
	}
	if maxV <= minV {
		maxV = minV + 100
	}
	ratio := clamp01((val - minV) / (maxV - minV))

	rOuter := max(28.0, min(body.W*0.44, body.H*0.58))
	thickness := max(9.0, min(20.0, rOuter*0.24))
	rInner := rOuter - thickness
	cx := body.X + body.W/2
	cy := body.Y + body.H*0.56

	startA := math.Pi * 0.78
	sweepA := math.Pi * 1.44
	endA := startA + sweepA

	mode := w.Options.RecordGaugeMode
	valCol := widgetAccentColor(t, w, 0)
	if len(w.Options.Thresholds) > 0 {
		valCol = statusColorForValue(t, w, Sample{Value: val})
	}

	if mode == "lcd" || mode == "segments" {
		segs := 20
		if sc, ok := cfgFloat(w.Config, "segments"); ok && sc >= 6 {
			segs = min(32, int(sc))
		}
		segSweep := sweepA / float64(segs)
		gap := min(0.03, segSweep*0.22)
		lit := int(math.Round(ratio * float64(segs)))
		for i := 0; i < segs; i++ {
			a0 := startA + float64(i)*segSweep + gap/2
			a1 := startA + float64(i+1)*segSweep - gap/2
			col := t.Surface2
			if i < lit {
				frac := float64(i) / float64(max(1, segs-1))
				if len(w.Options.Thresholds) > 0 {
					col = statusColorForValue(t, w, Sample{Value: minV + frac*(maxV-minV)})
				} else {
					col = LerpColor(t.StatusOK, valCol, frac)
				}
			}
			c.FillAnnularSector(cx, cy, rInner, rOuter, a0, a1, col)
		}
	} else {
		// Smooth background track + active arc.
		c.FillAnnularSector(cx, cy, rInner, rOuter, startA, endA, t.Surface2)
		if ratio > 0.005 {
			c.FillAnnularSector(cx, cy, rInner, rOuter, startA, startA+ratio*sweepA, valCol)
		}
	}

	// Outer threshold band ring when configured.
	showTh := true
	if v, ok := cfgBool(w.Config, "showThresholds"); ok {
		showTh = v
	}
	if showTh && len(w.Options.Thresholds) > 0 {
		ths := append([]ThresholdBand(nil), w.Options.Thresholds...)
		sort.Slice(ths, func(i, j int) bool { return ths[i].Value < ths[j].Value })
		prevR := 0.0
		prevCol := t.StatusOK
		for _, th := range ths {
			tr := clamp01((th.Value - minV) / (maxV - minV))
			if tr > prevR {
				c.FillAnnularSector(cx, cy, rOuter+2.5, rOuter+5.5, startA+prevR*sweepA, startA+tr*sweepA, WithAlpha(prevCol, 0.78))
			}
			prevR = tr
			if col, ok := ParseHexColor(th.Color); ok {
				prevCol = col
			} else {
				prevCol, _, _ = t.StatusColors(th.Status)
			}
		}
		if prevR < 1 {
			c.FillAnnularSector(cx, cy, rOuter+2.5, rOuter+5.5, startA+prevR*sweepA, endA, WithAlpha(prevCol, 0.78))
		}
	}

	// Center readout.
	formatted := FormatValue(val, w.Unit, w.Decimals)
	fs := min(26.0, max(14.0, rInner*0.52))
	valStyle := TextStyle{Family: FontBold, Size: fs, Color: t.Ink, Align: AlignCenter}
	for fs > 12 && c.MeasureText(formatted, valStyle) > rInner*1.75 {
		fs -= 2
		valStyle.Size = fs
	}
	c.DrawText(formatted, cx, cy+fs*0.25, valStyle)

	if w.Data.Threshold != nil && w.Data.Threshold.Label != "" {
		_, _, txt := t.StatusColors(w.Data.Threshold.Status)
		c.DrawText(w.Data.Threshold.Label, cx, cy+fs*0.25+16, TextStyle{Family: FontMedium, Size: 10.5, Color: txt, Align: AlignCenter})
	}

	// Min / max foot labels.
	footY := min(body.Y+body.H-2, cy+rOuter*0.72)
	footStyle := TextStyle{Family: FontMono, Size: 9.5, Color: t.Muted, Align: AlignCenter}
	c.DrawText(FormatAxisTick(minV, w.Unit), cx-rOuter*0.72, footY, footStyle)
	c.DrawText(FormatAxisTick(maxV, w.Unit), cx+rOuter*0.72, footY, footStyle)
	return "ready"
}

func drawHorizontalThresholdGauges(c *Canvas, t Theme, w Widget, body Rect) string {
	series := w.Data.Series
	maxSeries := min(len(series), max(1, int(body.H/34)))
	if ms, ok := cfgFloat(w.Config, "maxSeries"); ok && ms >= 1 {
		maxSeries = min(maxSeries, int(ms))
	}
	series = series[:maxSeries]
	minV := 0.0
	maxV := 100.0
	if w.Options.Min != nil {
		minV = *w.Options.Min
	}
	if w.Options.Max != nil {
		maxV = *w.Options.Max
	} else {
		for _, s := range series {
			if s.Last != nil && s.Last.Value > maxV {
				maxV = niceNum(s.Last.Value*1.15, false)
			}
		}
	}
	if maxV <= minV {
		maxV = minV + 100
	}

	rowH := body.H / float64(len(series))
	barH := min(14.0, max(8.0, rowH*0.36))
	lblSt := TextStyle{Family: FontMedium, Size: 10.8, Color: t.Ink, Align: AlignLeft}
	valSt := TextStyle{Family: FontMono, Size: 10.5, Color: t.Ink, Align: AlignRight}
	mode := w.Options.RecordGaugeMode
	if mode == "" && cfgString(w.Config, "display") == "segmented" {
		mode = "segments"
	}

	for i, s := range series {
		v := 0.0
		if s.Last != nil && !s.Last.Missing {
			v = s.Last.Value
		}
		ratio := clamp01((v - minV) / (maxV - minV))
		col := statusColorForValue(t, w, Sample{Value: v})
		if len(w.Options.Thresholds) == 0 {
			col = t.SeriesColor(i, w.Options.Palette)
		}
		ry := body.Y + float64(i)*rowH
		vStr := FormatValue(v, w.Unit, w.Decimals)
		c.DrawText(c.TruncateText(seriesDisplayName(s, i), max(40, body.W-c.MeasureText(vStr, valSt)-16), lblSt), body.X, ry+14, lblSt)
		c.DrawText(vStr, body.X+body.W, ry+14, valSt)

		barY := ry + 20
		switch mode {
		case "lcd", "segments":
			segs := 18
			if sc, ok := cfgFloat(w.Config, "segments"); ok && sc >= 4 {
				segs = min(32, int(sc))
			}
			DrawLCDMeter(c, t, body.X, barY, body.W, barH, ratio, segs, t.StatusOK, col)
		case "gradient":
			c.FillRoundedRect(body.X, barY, body.W, barH, barH/2, t.Surface2)
			if fw := max(4.0, body.W*ratio); fw > 0 {
				c.FillHorizontalGradientRoundedRect(body.X, barY, fw, barH, barH/2, t.StatusOK, col)
			}
		default:
			c.FillRoundedRect(body.X, barY, body.W, barH, barH/2, t.Surface2)
			if fw := max(4.0, body.W*ratio); fw > 0 {
				c.FillRoundedRect(body.X, barY, fw, barH, barH/2, col)
			}
		}
	}
	return "ready"
}

// drawSLOSummaryWidget renders either a multi-group SLO status table (matching
// Chromium's "30-Day Controller Reconcile SLOs" view) or a single-objective hero summary.
func drawSLOSummaryWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	slo := w.Data.SLO
	if slo == nil {
		return drawStatWidget(c, t, w, body)
	}
	resolveSLOColor := func(st string) (mark, soft, txt color.NRGBA) {
		mark, soft, txt = t.StatusColors(st)
		if sc := w.Options.SLOColors; sc != nil {
			if parsed, ok := ParseHexColor(sc.Track); ok {
				soft = parsed
			}
			switch st {
			case "meeting":
				if parsed, ok := ParseHexColor(sc.OK); ok {
					mark = parsed
				}
			case "at_risk":
				if parsed, ok := ParseHexColor(sc.Warning); ok {
					mark = parsed
				}
			case "breaching":
				if parsed, ok := ParseHexColor(sc.Critical); ok {
					mark = parsed
				}
			}
		}
		return mark, soft, txt
	}

	// Rich multi-group table layout when multiple groups exist and card has room.
	if len(slo.Groups) > 1 && body.H >= 140 && body.W >= 340 {
		hdrStyle := TextStyle{Family: FontBold, Size: 9.8, Color: t.Muted, Align: AlignLeft}
		cName := body.X
		cStatus := body.X + body.W*0.26
		cAvail := body.X + body.W*0.54
		cBudget := body.X + body.W*0.70
		budgetBarW := max(36.0, body.W*0.18)

		c.DrawText("GROUP", cName, body.Y+12, hdrStyle)
		c.DrawText("STATUS", cStatus, body.Y+12, hdrStyle)
		c.DrawText("AVAILABILITY", cAvail, body.Y+12, hdrStyle)
		c.DrawText("BUDGET", cBudget, body.Y+12, hdrStyle)
		c.DrawLine(body.X, body.Y+18, body.X+body.W, body.Y+18, 0.8, t.Border, "solid")

		rowH := 30.0
		maxRows := min(len(slo.Groups), max(1, int((body.H-34)/rowH)))
		nameSt := TextStyle{Family: FontMedium, Size: 11.0, Color: t.Ink, Align: AlignLeft}
		numSt := TextStyle{Family: FontMono, Size: 10.8, Color: t.Ink, Align: AlignLeft}
		budSt := TextStyle{Family: FontMono, Size: 10.2, Color: t.Muted, Align: AlignRight}

		for i := 0; i < maxRows; i++ {
			g := slo.Groups[i]
			ry := body.Y + 22 + float64(i)*rowH
			if i%2 == 1 {
				c.FillRect(body.X, ry, body.W, rowH, WithAlpha(t.Surface2, 0.42))
			}
			gm, gSoft, gTxt := resolveSLOColor(g.State)
			lbl := g.Label
			if lbl == "" {
				lbl = fmt.Sprintf("group %d", i+1)
			}
			c.DrawText(c.TruncateText(lbl, max(36, cStatus-cName-10), nameSt), cName, ry+19, nameSt)

			stLabel := strings.ToUpper(strings.ReplaceAll(g.State, "_", " "))
			drawStatusPill(c, t, cStatus, ry+6, stLabel, g.State, false)

			if g.Availability != nil {
				c.DrawText(fmt.Sprintf("%.2f%%", *g.Availability), cAvail, ry+19, numSt)
			}
			if g.BudgetRemaining != nil {
				c.FillRoundedRect(cBudget, ry+11, budgetBarW, 7, 3.5, gSoft)
				fillR := clamp01(*g.BudgetRemaining / 100.0)
				if fillR > 0 {
					c.FillRoundedRect(cBudget, ry+11, max(4, budgetBarW*fillR), 7, 3.5, gm)
				}
				bs := budSt
				if *g.BudgetRemaining < 0 {
					bs.Color = gTxt
				}
				c.DrawText(fmt.Sprintf("%.1f%%", *g.BudgetRemaining), body.X+body.W-2, ry+19, bs)
			}
		}

		foot := fmt.Sprintf("Request ratio SLI · Objective %.2f%% · %s · %d groups", slo.Objective, slo.Period, len(slo.Groups))
		c.DrawText(foot, body.X, body.Y+body.H-2, TextStyle{Family: FontRegular, Size: 9.8, Color: t.Muted, Align: AlignLeft})
		return "ready"
	}

	// Compact hero SLO KPI + budget bar.
	var avail, budget *float64
	if len(slo.Groups) > 0 {
		avail = slo.Groups[0].Availability
		budget = slo.Groups[0].BudgetRemaining
	}
	mark, soft, txt := resolveSLOColor(slo.State)

	topText := "—"
	if avail != nil {
		topText = fmt.Sprintf("%.3f%%", *avail)
	}
	valStyle := TextStyle{Family: FontBold, Size: min(32.0, max(20.0, body.H*0.24)), Color: t.Ink, Align: AlignLeft}
	c.DrawText(topText, body.X, body.Y+valStyle.Size, valStyle)

	targetStr := fmt.Sprintf("Target %.2f%%", slo.Objective)
	if slo.Period != "" {
		targetStr += " · " + slo.Period
	}
	c.DrawText(targetStr, body.X, body.Y+valStyle.Size+16, TextStyle{Family: FontRegular, Size: 11.0, Color: t.Muted, Align: AlignLeft})

	barY := body.Y + valStyle.Size + 28
	if budget != nil && barY+24 <= body.Y+body.H {
		bLbl := fmt.Sprintf("Error budget remaining: %.1f%%", *budget)
		c.DrawText(bLbl, body.X, barY+10, TextStyle{Family: FontMedium, Size: 10.5, Color: txt, Align: AlignLeft})
		c.FillRoundedRect(body.X, barY+16, body.W, 8, 4, soft)
		if fillRatio := clamp01(*budget / 100.0); fillRatio > 0 {
			c.FillRoundedRect(body.X, barY+16, max(4, body.W*fillRatio), 8, 4, mark)
		}
	}
	return "ready"
}

type scatterPoint struct {
	x, y, size float64
	label      string
	category   string
}

// drawScatterQuadrantWidget renders an XY scatter/bubble plot with optional quadrant splits & labels.
func drawScatterQuadrantWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	pts := extractScatterPoints(w)
	if len(pts) == 0 {
		drawEmptyOrError(c, t, body, "No scatter points", false)
		return "empty"
	}

	minX, maxX := pts[0].x, pts[0].x
	minY, maxY := pts[0].y, pts[0].y
	minS, maxS := pts[0].size, pts[0].size
	for _, p := range pts[1:] {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
		minS, maxS = min(minS, p.size), max(maxS, p.size)
	}
	xMin, xMax, xTicks := NiceTicks(min(0, minX), maxX*1.08, 4)
	yMin, yMax, yTicks := NiceTicks(min(0, minY), maxY*1.08, 4)

	axisStyle := TextStyle{Family: FontMono, Size: 9.8, Color: t.Axis, Align: AlignRight}
	leftM := 36.0
	for _, tv := range yTicks {
		leftM = max(leftM, c.MeasureText(FormatAxisTick(tv, w.Unit), axisStyle)+8)
	}
	xCapH := 0.0
	xLbl := cfgString(w.Config, "xLabel")
	if xLbl == "" {
		xLbl = w.Options.XAxisLabel
	}
	if xLbl != "" {
		xCapH = 14.0
	}
	plot := Rect{
		X: body.X + leftM,
		Y: body.Y + 8,
		W: max(40.0, body.W-leftM-10),
		H: max(40.0, body.H-30-xCapH),
	}
	toX := func(v float64) float64 { return plot.X + ((v-xMin)/max(1e-9, xMax-xMin))*plot.W }
	toY := func(v float64) float64 { return plot.Y + plot.H - ((v-yMin)/max(1e-9, yMax-yMin))*plot.H }

	showGrid := w.Options.ShowGrid == nil || *w.Options.ShowGrid
	gs := w.Options.GridStyle
	if gs == "" {
		gs = "dashed"
	}
	for _, tv := range yTicks {
		py := toY(tv)
		if showGrid {
			c.DrawLine(plot.X, py, plot.X+plot.W, py, 0.8, t.Grid, gs)
		}
		c.DrawText(FormatAxisTick(tv, w.Unit), plot.X-6, py+3.5, axisStyle)
	}
	xStyle := TextStyle{Family: FontMono, Size: 9.8, Color: t.Axis, Align: AlignCenter}
	for i, tv := range xTicks {
		px := toX(tv)
		if showGrid {
			c.DrawLine(px, plot.Y, px, plot.Y+plot.H, 0.8, t.Grid, gs)
		}
		st := xStyle
		if i == 0 {
			st.Align = AlignLeft
		} else if i == len(xTicks)-1 {
			st.Align = AlignRight
		}
		c.DrawText(FormatAxisTick(tv, ""), px, plot.Y+plot.H+14, st)
	}
	if xLbl != "" {
		c.DrawText(xLbl, plot.X+plot.W/2, plot.Y+plot.H+27, TextStyle{Family: FontMedium, Size: 9.5, Color: t.Muted, Align: AlignCenter})
	}

	xSplit, hasXS := cfgFloat(w.Config, "xSplit", "splitX")
	ySplit, hasYS := cfgFloat(w.Config, "ySplit", "splitY")
	if !hasXS {
		xSplit = (xMin + xMax) / 2
	}
	if !hasYS {
		ySplit = (yMin + yMax) / 2
	}
	sx := toX(xSplit)
	sy := toY(ySplit)
	if sx > plot.X+10 && sx < plot.X+plot.W-10 && sy > plot.Y+10 && sy < plot.Y+plot.H-10 {
		c.FillRect(sx, plot.Y, plot.X+plot.W-sx, sy-plot.Y, WithAlpha(t.StatusCritical, 0.08))
		c.DrawLine(sx, plot.Y, sx, plot.Y+plot.H, 1.0, WithAlpha(t.Muted, 0.45), "dashed")
		c.DrawLine(plot.X, sy, plot.X+plot.W, sy, 1.0, WithAlpha(t.Muted, 0.45), "dashed")
		qTopRight := "High priority"
		if ql, ok := w.Config["quadrantLabels"].(map[string]any); ok {
			if s, ok := ql["topRight"].(string); ok && strings.TrimSpace(s) != "" {
				qTopRight = strings.TrimSpace(s)
			}
		}
		c.DrawText(qTopRight, plot.X+plot.W-6, plot.Y+13, TextStyle{Family: FontMedium, Size: 9.5, Color: t.StatusCriticalText, Align: AlignRight})
	}

	c.PushClip(plot.X, plot.Y, plot.W, plot.H)
	showLabels := w.Options.ShowLabels == nil || *w.Options.ShowLabels
	catColors := map[string]color.NRGBA{}
	for i, p := range pts {
		px, py := toX(p.x), toY(p.y)
		r := 6.5
		if maxS > minS {
			r = 5.0 + 11.0*math.Sqrt(clamp01((p.size-minS)/(maxS-minS)))
		}
		var col color.NRGBA
		if w.Options.ColorRamp != "" {
			col = t.SampleRamp(w.Options.ColorRamp, clamp01((p.y-yMin)/max(1e-9, yMax-yMin)))
		} else if p.category != "" {
			if existing, ok := catColors[p.category]; ok {
				col = existing
			} else {
				col = t.SeriesColor(len(catColors), w.Options.Palette)
				catColors[p.category] = col
			}
		} else {
			col = t.SeriesColor(i, w.Options.Palette)
		}
		c.FillCircle(px, py, r, WithAlpha(col, 0.55))
		c.StrokeCircle(px, py, r, 1.5, col)
		if showLabels && p.label != "" && len(pts) <= 14 {
			lblStyle := TextStyle{Family: FontRegular, Size: 9.5, Color: t.Ink, Align: AlignLeft}
			lx := px + r + 4
			if lx+55 > plot.X+plot.W {
				lblStyle.Align = AlignRight
				lx = px - r - 4
			}
			c.DrawText(c.TruncateText(p.label, 84, lblStyle), lx, py+3, lblStyle)
		}
	}
	c.PopClip()
	return "ready"
}

func extractScatterPoints(w Widget) []scatterPoint {
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		xKey := cfgString(w.Config, "x", "xField")
		yKey := cfgString(w.Config, "y", "yField")
		sKey := cfgString(w.Config, "size", "sizeField")
		lKey := cfgString(w.Config, "label", "labelField", "nameField")
		cKey := cfgString(w.Config, "group", "color", "categoryField", "groupField", "statusField")
		xIdx, yIdx, sIdx, lIdx, cIdx := -1, -1, -1, -1, -1
		for i, col := range rec.Columns {
			switch col.Key {
			case xKey:
				if xKey != "" {
					xIdx = i
				}
			case yKey:
				if yKey != "" {
					yIdx = i
				}
			case sKey:
				if sKey != "" {
					sIdx = i
				}
			case lKey:
				if lKey != "" {
					lIdx = i
				}
			case cKey:
				if cKey != "" {
					cIdx = i
				}
			}
		}
		for i, col := range rec.Columns {
			if col.Type == "number" {
				if xIdx < 0 {
					xIdx = i
				} else if yIdx < 0 && i != xIdx {
					yIdx = i
				} else if sIdx < 0 && i != xIdx && i != yIdx {
					sIdx = i
				}
			} else if col.Type == "string" && lIdx < 0 {
				lIdx = i
			}
		}
		if xIdx >= 0 && yIdx >= 0 {
			var pts []scatterPoint
			for _, row := range rec.Rows {
				if xIdx >= len(row) || yIdx >= len(row) {
					continue
				}
				xv, ok1 := asFloat(row[xIdx])
				yv, ok2 := asFloat(row[yIdx])
				if !ok1 || !ok2 {
					continue
				}
				p := scatterPoint{x: xv, y: yv, size: 1}
				if sIdx >= 0 && sIdx < len(row) {
					if sv, ok := asFloat(row[sIdx]); ok {
						p.size = max(0.1, sv)
					}
				}
				if lIdx >= 0 && lIdx < len(row) {
					p.label = asString(row[lIdx])
				}
				if cIdx >= 0 && cIdx < len(row) {
					p.category = asString(row[cIdx])
				}
				pts = append(pts, p)
			}
			return pts
		}
	}
	var pts []scatterPoint
	for i, s := range w.Data.Series {
		if s.Mean != nil && s.Max != nil {
			pts = append(pts, scatterPoint{
				x:     *s.Mean,
				y:     *s.Max,
				size:  float64(max(1, len(s.History))),
				label: seriesDisplayName(s, i),
			})
		}
	}
	return pts
}

// drawHistogramWidget renders distribution bucket bars with percentile vertical markers
// and optional baseline curve.
func drawHistogramWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	type bucket struct {
		label    string
		count    float64
		baseline float64
		hasBase  bool
	}
	var buckets []bucket
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		lIdx, vIdx := pickLabelAndValueCols(rec, w.Config)
		baseKey := cfgString(w.Config, "baseline")
		bIdx := -1
		if baseKey != "" {
			for i, col := range rec.Columns {
				if col.Key == baseKey {
					bIdx = i
					break
				}
			}
		}
		if vIdx >= 0 {
			for i, row := range rec.Rows {
				if vIdx >= len(row) {
					continue
				}
				v, ok := asFloat(row[vIdx])
				if !ok {
					continue
				}
				lbl := fmt.Sprintf("B%d", i+1)
				if lIdx >= 0 && lIdx < len(row) {
					if s := asString(row[lIdx]); s != "" {
						lbl = s
					}
				}
				bk := bucket{label: lbl, count: max(0, v)}
				if bIdx >= 0 && bIdx < len(row) {
					if bv, ok := asFloat(row[bIdx]); ok {
						bk.baseline, bk.hasBase = max(0, bv), true
					}
				}
				buckets = append(buckets, bk)
			}
		}
	}
	if len(buckets) == 0 && len(w.Data.Series) > 0 {
		pts := seriesPoints(w.Data.Series[0])
		if len(pts) >= 2 {
			minV, maxV := pts[0].Value, pts[0].Value
			for _, p := range pts[1:] {
				minV, maxV = min(minV, p.Value), max(maxV, p.Value)
			}
			nBins := min(10, max(5, len(pts)/3))
			span := max(1e-9, maxV-minV)
			counts := make([]float64, nBins)
			for _, p := range pts {
				idx := min(nBins-1, int(((p.Value-minV)/span)*float64(nBins)))
				counts[idx]++
			}
			for i, cnt := range counts {
				lo := minV + (float64(i)/float64(nBins))*span
				buckets = append(buckets, bucket{label: FormatAxisTick(lo, w.Unit), count: cnt})
			}
		}
	}
	if len(buckets) == 0 {
		drawEmptyOrError(c, t, body, "No distribution data", false)
		return "empty"
	}

	maxC := 0.0
	total := 0.0
	for _, b := range buckets {
		maxC = max(maxC, b.count)
		if b.hasBase {
			maxC = max(maxC, b.baseline)
		}
		total += b.count
	}
	_, yMax, yTicks := NiceTicks(0, max(1, maxC), 4)
	axisStyle := TextStyle{Family: FontMono, Size: 9.8, Color: t.Axis, Align: AlignRight}
	leftM := 32.0
	for _, tv := range yTicks {
		leftM = max(leftM, c.MeasureText(FormatAxisTick(tv, ""), axisStyle)+8)
	}
	plot := Rect{
		X: body.X + leftM,
		Y: body.Y + 18,
		W: max(40.0, body.W-leftM-8),
		H: max(30.0, body.H-40),
	}
	showGrid := w.Options.ShowGrid == nil || *w.Options.ShowGrid
	gs := w.Options.GridStyle
	if gs == "" {
		gs = "solid"
	}
	for _, tv := range yTicks {
		py := plot.Y + plot.H - (tv/yMax)*plot.H
		if showGrid {
			c.DrawLine(plot.X, py, plot.X+plot.W, py, 0.8, t.Grid, gs)
		}
		c.DrawText(FormatAxisTick(tv, ""), plot.X-6, py+3.5, axisStyle)
	}

	barColor := widgetAccentColor(t, w, 0)
	tailColor := t.StatusWarning
	radius := 3.0
	if w.Options.BarRadius != nil {
		radius = *w.Options.BarRadius
	}
	slotW := plot.W / float64(len(buckets))
	gap := min(4.0, slotW*0.14)
	bw := max(3.0, slotW-gap)
	xStyle := TextStyle{Family: FontMono, Size: 9.2, Color: t.Axis, Align: AlignCenter}
	labelStep := max(1, int(math.Ceil(44.0/max(1.0, slotW))))

	cum := 0.0
	p50X, p95X := -1.0, -1.0
	var basePts []Pt
	for i, b := range buckets {
		x := plot.X + float64(i)*slotW + gap/2
		bh := max(1.0, (b.count/yMax)*plot.H)
		col := barColor
		if total > 0 && (cum+b.count)/total > 0.90 {
			col = tailColor
		}
		c.FillRoundedRect(x, plot.Y+plot.H-bh, bw, bh, radius, WithAlpha(col, 0.86))
		if b.hasBase {
			basePts = append(basePts, Pt{X: x + bw/2, Y: plot.Y + plot.H - (b.baseline/yMax)*plot.H})
		}
		if i%labelStep == 0 {
			c.DrawText(c.TruncateText(b.label, slotW*float64(labelStep)-2, xStyle), x+bw/2, plot.Y+plot.H+14, xStyle)
		}
		prevFrac := cum / max(1, total)
		cum += b.count
		nextFrac := cum / max(1, total)
		if p50X < 0 && nextFrac >= 0.50 {
			inner := (0.50 - prevFrac) / max(1e-6, nextFrac-prevFrac)
			p50X = x + bw*clamp01(inner)
		}
		if p95X < 0 && nextFrac >= 0.95 {
			inner := (0.95 - prevFrac) / max(1e-6, nextFrac-prevFrac)
			p95X = x + bw*clamp01(inner)
		}
	}
	if len(basePts) >= 2 {
		c.DrawPolyline(basePts, 1.6, WithAlpha(t.Ink, 0.72), "dashed", true)
	}
	showQ := true
	if v, ok := cfgBool(w.Config, "showQuantiles"); ok {
		showQ = v
	}
	if showQ && p50X > 0 {
		c.DrawLine(p50X, plot.Y, p50X, plot.Y+plot.H, 1.3, t.StatusInfo, "dashed")
		c.DrawText("p50", p50X, plot.Y-4, TextStyle{Family: FontBold, Size: 9.2, Color: t.StatusInfoText, Align: AlignCenter})
	}
	if showQ && p95X > 0 && math.Abs(p95X-p50X) > 22 {
		c.DrawLine(p95X, plot.Y, p95X, plot.Y+plot.H, 1.3, t.StatusWarning, "dashed")
		c.DrawText("p95", p95X, plot.Y-4, TextStyle{Family: FontBold, Size: 9.2, Color: t.StatusWarningText, Align: AlignCenter})
	}
	return "ready"
}

// drawBoxPlotWidget renders grouped min/Q1/median/Q3/max box-and-whisker summaries
// from either pre-aggregated record rows or metric series distributions.
func drawBoxPlotWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	type boxGroup struct {
		label                   string
		minV, q1, med, q3, maxV float64
		mean                    float64
	}
	var groups []boxGroup
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		colIdx := func(keys ...string) int {
			want := cfgString(w.Config, keys...)
			for i, col := range rec.Columns {
				if want != "" && col.Key == want {
					return i
				}
			}
			for _, k := range keys {
				for i, col := range rec.Columns {
					if col.Key == k {
						return i
					}
				}
			}
			return -1
		}
		catI := colIdx("category")
		minI, q1I, medI, q3I, maxI, meanI := colIdx("min"), colIdx("q1"), colIdx("median"), colIdx("q3"), colIdx("max"), colIdx("mean")
		if minI >= 0 && q1I >= 0 && medI >= 0 && q3I >= 0 && maxI >= 0 {
			for ri, row := range rec.Rows {
				if max(minI, max(q1I, max(medI, max(q3I, maxI)))) >= len(row) {
					continue
				}
				vMin, ok1 := asFloat(row[minI])
				vQ1, ok2 := asFloat(row[q1I])
				vMed, ok3 := asFloat(row[medI])
				vQ3, ok4 := asFloat(row[q3I])
				vMax, ok5 := asFloat(row[maxI])
				if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
					continue
				}
				vMean := vMed
				if meanI >= 0 && meanI < len(row) {
					if vm, ok := asFloat(row[meanI]); ok {
						vMean = vm
					}
				}
				lbl := fmt.Sprintf("G%d", ri+1)
				if catI >= 0 && catI < len(row) {
					if s := asString(row[catI]); s != "" {
						lbl = s
					}
				}
				groups = append(groups, boxGroup{label: lbl, minV: vMin, q1: vQ1, med: vMed, q3: vQ3, maxV: vMax, mean: vMean})
			}
		}
	}
	if len(groups) == 0 {
		for i, s := range w.Data.Series {
			pts := seriesPoints(s)
			vals := make([]float64, 0, len(pts))
			for _, p := range pts {
				vals = append(vals, p.Value)
			}
			if len(vals) == 0 && s.Min != nil && s.Max != nil {
				m := (*s.Min + *s.Max) / 2
				if s.Mean != nil {
					m = *s.Mean
				}
				vals = []float64{*s.Min, m, *s.Max}
			}
			if len(vals) == 0 {
				continue
			}
			sort.Float64s(vals)
			sum := 0.0
			for _, v := range vals {
				sum += v
			}
			groups = append(groups, boxGroup{
				label: seriesDisplayName(s, i),
				minV:  vals[0],
				q1:    quantile(vals, 0.25),
				med:   quantile(vals, 0.50),
				q3:    quantile(vals, 0.75),
				maxV:  vals[len(vals)-1],
				mean:  sum / float64(len(vals)),
			})
		}
	}
	if len(groups) == 0 {
		return drawBarWidget(c, t, w, body)
	}

	gMin, gMax := groups[0].minV, groups[0].maxV
	for _, g := range groups[1:] {
		gMin = min(gMin, g.minV)
		gMax = max(gMax, g.maxV)
	}
	if sla, ok := cfgFloat(w.Config, "slaThreshold"); ok {
		gMax = max(gMax, sla*1.08)
	}
	yMin, yMax, yTicks := NiceTicks(gMin, gMax, 4)
	axisStyle := TextStyle{Family: FontMono, Size: 9.8, Color: t.Axis, Align: AlignRight}
	leftM := 36.0
	for _, tv := range yTicks {
		leftM = max(leftM, c.MeasureText(FormatAxisTick(tv, w.Unit), axisStyle)+8)
	}
	plot := Rect{
		X: body.X + leftM,
		Y: body.Y + 10,
		W: max(40.0, body.W-leftM-8),
		H: max(30.0, body.H-32),
	}
	toY := func(v float64) float64 { return plot.Y + plot.H - ((v-yMin)/max(1e-9, yMax-yMin))*plot.H }
	showGrid := w.Options.ShowGrid == nil || *w.Options.ShowGrid
	gs := w.Options.GridStyle
	if gs == "" {
		gs = "solid"
	}
	for _, tv := range yTicks {
		py := toY(tv)
		if showGrid {
			c.DrawLine(plot.X, py, plot.X+plot.W, py, 0.8, t.Grid, gs)
		}
		c.DrawText(FormatAxisTick(tv, w.Unit), plot.X-6, py+3.5, axisStyle)
	}
	if sla, ok := cfgFloat(w.Config, "slaThreshold"); ok && sla >= yMin && sla <= yMax {
		sy := toY(sla)
		c.DrawLine(plot.X, sy, plot.X+plot.W, sy, 1.2, WithAlpha(t.StatusWarning, 0.85), "dashed")
		lbl := cfgString(w.Config, "slaLabel")
		if lbl == "" {
			lbl = "SLA"
		}
		c.DrawText(lbl, plot.X+plot.W-4, max(plot.Y+10, sy-4), TextStyle{Family: FontMedium, Size: 9.2, Color: t.StatusWarningText, Align: AlignRight})
	}

	slotW := plot.W / float64(len(groups))
	boxW := min(40.0, max(12.0, slotW*0.46))
	xStyle := TextStyle{Family: FontRegular, Size: 10.2, Color: t.Axis, Align: AlignCenter}
	for i, g := range groups {
		cx := plot.X + slotW*(float64(i)+0.5)
		col := t.SeriesColor(i, w.Options.Palette)
		yMinP, yQ1P, yMedP, yQ3P, yMaxP := toY(g.minV), toY(g.q1), toY(g.med), toY(g.q3), toY(g.maxV)
		c.DrawLine(cx, yMaxP, cx, yQ3P, 1.5, col, "solid")
		c.DrawLine(cx, yQ1P, cx, yMinP, 1.5, col, "solid")
		capW := boxW * 0.45
		c.DrawLine(cx-capW/2, yMaxP, cx+capW/2, yMaxP, 1.5, col, "solid")
		c.DrawLine(cx-capW/2, yMinP, cx+capW/2, yMinP, 1.5, col, "solid")
		bh := max(4.0, yQ1P-yQ3P)
		c.FillRoundedRect(cx-boxW/2, yQ3P, boxW, bh, 3, WithAlpha(col, 0.28))
		c.StrokeRoundedRect(cx-boxW/2, yQ3P, boxW, bh, 3, 1.5, col)
		c.DrawLine(cx-boxW/2+1, yMedP, cx+boxW/2-1, yMedP, 2.4, col, "solid")
		c.FillCircle(cx, toY(g.mean), 3.0, t.Ink)
		c.DrawText(c.TruncateText(g.label, slotW-4, xStyle), cx, plot.Y+plot.H+15, xStyle)
	}
	return "ready"
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := min(len(sorted)-1, lo+1)
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}

// drawHeatmapWidget renders density matrices and distribution heatmaps.
func drawHeatmapWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	series := w.Data.Series
	if len(series) == 0 && w.Data.Records != nil {
		series = recordsToSeries(w.Data.Records)
	}
	if len(series) == 0 {
		drawEmptyOrError(c, t, body, "No matrix data", false)
		return "empty"
	}

	minV, maxV := math.Inf(1), math.Inf(-1)
	maxCols := 1
	rows := make([][]Sample, len(series))
	for i, s := range series {
		pts := seriesPoints(s)
		if len(pts) == 0 && s.Last != nil {
			pts = []Sample{*s.Last}
		}
		rows[i] = pts
		maxCols = max(maxCols, len(pts))
		for _, p := range pts {
			minV = min(minV, p.Value)
			maxV = max(maxV, p.Value)
		}
	}
	if math.IsInf(minV, 1) {
		drawEmptyOrError(c, t, body, "No heatmap observations", false)
		return "empty"
	}
	if ceil, ok := cfgFloat(w.Config, "ceiling"); ok && ceil > minV {
		maxV = max(maxV, ceil)
	}
	span := max(1e-9, maxV-minV)

	maxRows := min(len(series), max(1, int((body.H-20)/18)))
	lblW := min(120.0, body.W*0.28)
	if len(series) == 1 && maxCols == 1 {
		lblW = 0
	}
	gridX := body.X + lblW + 6
	gridW := max(40.0, body.W-lblW-6)
	gridH := max(24.0, body.H-18)
	rowH := gridH / float64(maxRows)
	cellGap := 2.5
	colW := (gridW - float64(maxCols-1)*cellGap) / float64(maxCols)

	lblStyle := TextStyle{Family: FontRegular, Size: 10.2, Color: t.Ink, Align: AlignLeft}
	showValues := w.Options.ShowValues == nil || *w.Options.ShowValues
	for ri := 0; ri < maxRows; ri++ {
		ry := body.Y + float64(ri)*rowH
		ch := max(6.0, rowH-cellGap)
		if lblW > 0 {
			c.DrawText(c.TruncateText(seriesDisplayName(series[ri], ri), lblW, lblStyle), body.X, ry+ch/2+3.5, lblStyle)
		}
		pts := rows[ri]
		for ci := 0; ci < len(pts); ci++ {
			cx := gridX + float64(ci)*(colW+cellGap)
			ratio := clamp01((pts[ci].Value - minV) / span)
			cellCol := t.SampleRamp(w.Options.ColorRamp, ratio)
			c.FillRoundedRect(cx, ry, max(2.0, colW), ch, min(3.5, ch*0.25), cellCol)
			if showValues && colW >= 34 && ch >= 16 {
				txtCol := ContrastInk(cellCol)
				c.DrawText(FormatAxisTick(pts[ci].Value, w.Unit), cx+colW/2, ry+ch/2+3.5,
					TextStyle{Family: FontMono, Size: 9.0, Color: txtCol, Align: AlignCenter})
			}
		}
	}

	barY := body.Y + body.H - 9
	maxStyle := TextStyle{Family: FontMono, Size: 8.8, Color: t.Muted, Align: AlignRight}
	maxStr := FormatAxisTick(maxV, w.Unit)
	maxLblW := c.MeasureText(maxStr, maxStyle) + 6
	steps := 20
	barW := min(150.0, max(40.0, gridW-maxLblW-48))
	barX := gridX + gridW - maxLblW - barW
	stepW := barW / float64(steps)
	for i := 0; i < steps; i++ {
		c.FillRect(barX+float64(i)*stepW, barY, stepW+0.6, 6, t.SampleRamp(w.Options.ColorRamp, float64(i)/float64(steps-1)))
	}
	c.DrawText(FormatAxisTick(minV, w.Unit), barX-5, barY+6, maxStyle)
	c.DrawText(maxStr, gridX+gridW, barY+6, maxStyle)
	return "ready"
}

// drawTreemapWidget renders proportional colored tiles honoring options.treemapSizeBy
// ("value", "sqrt", "log", "equal") and options.colorRamp.
func drawTreemapWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	items := extractBarItems(t, w)
	if len(items) == 0 {
		drawEmptyOrError(c, t, body, "No treemap data", false)
		return "empty"
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].value > items[j].value })

	type weightedTile struct {
		item   barItem
		weight float64
	}
	maxVal := 1.0
	for _, it := range items {
		maxVal = max(maxVal, it.value)
	}
	tiles := make([]weightedTile, 0, min(len(items), 16))
	totalWeight := 0.0
	for _, it := range items[:min(len(items), 16)] {
		if it.value <= 0 {
			continue
		}
		wt := it.value
		switch w.Options.TreemapSizeBy {
		case "sqrt":
			wt = math.Sqrt(it.value)
		case "log":
			wt = math.Log1p(it.value)
		case "equal":
			wt = 1
		}
		if w.Options.ColorRamp != "" {
			it.color = t.SampleRamp(w.Options.ColorRamp, clamp01(it.value/maxVal))
		}
		tiles = append(tiles, weightedTile{item: it, weight: wt})
		totalWeight += wt
	}
	if totalWeight <= 0 || len(tiles) == 0 {
		drawEmptyOrError(c, t, body, "No positive values", false)
		return "empty"
	}

	var partition func(list []weightedTile, sum float64, r Rect)
	partition = func(list []weightedTile, sum float64, r Rect) {
		if len(list) == 0 || r.W < 4 || r.H < 4 {
			return
		}
		if len(list) == 1 {
			pad := 2.0
			tr := Rect{X: r.X + pad, Y: r.Y + pad, W: max(2, r.W-2*pad), H: max(2, r.H-2*pad)}
			c.FillRoundedRect(tr.X, tr.Y, tr.W, tr.H, 5, list[0].item.color)
			ink := ContrastInk(list[0].item.color)
			if tr.W >= 46 && tr.H >= 24 {
				st := TextStyle{Family: FontMedium, Size: 10.5, Color: ink, Align: AlignLeft}
				c.DrawText(c.TruncateText(list[0].item.label, tr.W-12, st), tr.X+6, tr.Y+16, st)
			}
			if tr.W >= 46 && tr.H >= 38 {
				vs := TextStyle{Family: FontMono, Size: 9.8, Color: WithAlpha(ink, 0.85), Align: AlignLeft}
				c.DrawText(FormatValue(list[0].item.value, w.Unit, w.Decimals), tr.X+6, tr.Y+30, vs)
			}
			return
		}
		half := sum / 2
		acc := 0.0
		split := 1
		for i, it := range list {
			acc += it.weight
			if acc >= half && i+1 < len(list) {
				split = i + 1
				break
			}
		}
		leftSum := 0.0
		for _, it := range list[:split] {
			leftSum += it.weight
		}
		frac := clamp01(leftSum / max(1e-9, sum))
		if r.W >= r.H {
			w1 := r.W * frac
			partition(list[:split], leftSum, Rect{X: r.X, Y: r.Y, W: w1, H: r.H})
			partition(list[split:], sum-leftSum, Rect{X: r.X + w1, Y: r.Y, W: r.W - w1, H: r.H})
		} else {
			h1 := r.H * frac
			partition(list[:split], leftSum, Rect{X: r.X, Y: r.Y, W: r.W, H: h1})
			partition(list[split:], sum-leftSum, Rect{X: r.X, Y: r.Y + h1, W: r.W, H: r.H - h1})
		}
	}
	partition(tiles, totalWeight, body)
	return "ready"
}

// drawTableWidget renders structured tabular records or series summaries honoring
// options.cellSize ("compact"|"comfortable"|"spacious"), options.tableDisplay
// ("plain"|"gauge"|"gradient-gauge"|"lcd-gauge"|"color-bg"), options.recordStatusStyle
// ("pill"|"solid"|"dot"|"subtle"), and config.showRowNumbers.
func drawTableWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	var cols []RecordColumn
	var rows [][]any
	var statuses []string
	totalReturned := 0

	if rec := w.Data.Records; rec != nil && len(rec.Columns) > 0 && len(rec.Rows) > 0 {
		cols = rec.Columns
		rows = rec.Rows
		statuses = rec.RowStatuses
		totalReturned = max(rec.Returned, len(rows))
	} else if len(w.Data.Series) > 0 {
		cols = []RecordColumn{
			{Key: "series", Label: "Series", Type: "string"},
			{Key: "last", Label: "Latest", Type: "number", Unit: w.Unit},
			{Key: "mean", Label: "Mean", Type: "number", Unit: w.Unit},
			{Key: "max", Label: "Max", Type: "number", Unit: w.Unit},
		}
		for i, s := range w.Data.Series {
			var lastV, meanV, maxV any
			if s.Last != nil && !s.Last.Missing {
				lastV = s.Last.Value
			}
			if s.Mean != nil {
				meanV = *s.Mean
			}
			if s.Max != nil {
				maxV = *s.Max
			}
			rows = append(rows, []any{seriesDisplayName(s, i), lastV, meanV, maxV})
		}
		totalReturned = len(rows)
	}
	if len(rows) == 0 {
		drawEmptyOrError(c, t, body, "No rows", false)
		return "empty"
	}

	showRowNums, _ := cfgBool(w.Config, "showRowNumbers")
	rowNumW := 0.0
	if showRowNums {
		rowNumW = 28.0
	}

	maxCols := min(len(cols), max(2, int((body.W-rowNumW)/86)))
	cols = cols[:maxCols]
	colWidths := make([]float64, maxCols)
	colMax := make([]float64, maxCols)
	totalWeight := 0.0
	for i, col := range cols {
		weight := 1.0
		if col.Type == "string" {
			weight = 1.65
		} else if col.Type == "number" && w.Options.TableDisplay != "" && w.Options.TableDisplay != "plain" {
			weight = 1.45
		}
		colWidths[i] = weight
		totalWeight += weight
		if col.Type == "number" {
			for _, row := range rows {
				if i < len(row) {
					if fv, ok := asFloat(row[i]); ok {
						colMax[i] = max(colMax[i], math.Abs(fv))
					}
				}
			}
			if colMax[i] <= 0 {
				colMax[i] = 1
			}
		}
	}
	usableW := max(40.0, body.W-rowNumW)
	for i := range colWidths {
		colWidths[i] = (colWidths[i] / totalWeight) * usableW
	}

	hdrH := 24.0
	c.FillRoundedRect(body.X, body.Y, body.W, hdrH, 4, t.Surface2)
	hdrStyle := TextStyle{Family: FontBold, Size: 9.8, Color: t.Muted, Align: AlignLeft}
	cx := body.X
	if showRowNums {
		c.DrawText("#", cx+8, body.Y+15.5, hdrStyle)
		cx += rowNumW
	}
	for i, col := range cols {
		lbl := col.Label
		if lbl == "" {
			lbl = col.Key
		}
		st := hdrStyle
		tx := cx + 8
		if col.Type == "number" {
			st.Align = AlignRight
			tx = cx + colWidths[i] - 8
		}
		c.DrawText(c.TruncateText(strings.ToUpper(lbl), max(16, colWidths[i]-14), st), tx, body.Y+15.5, st)
		cx += colWidths[i]
	}

	rowH := 26.0
	switch w.Options.CellSize {
	case "compact":
		rowH = 22.0
	case "comfortable":
		rowH = 29.0
	case "spacious":
		rowH = 35.0
	}
	footerH := 0.0
	if totalReturned > len(rows) {
		footerH = 18.0
	}
	maxRows := min(len(rows), max(1, int((body.H-hdrH-footerH-2)/rowH)))
	cellStr := TextStyle{Family: FontRegular, Size: 10.6, Color: t.Ink, Align: AlignLeft}
	cellNum := TextStyle{Family: FontMono, Size: 10.3, Color: t.Ink, Align: AlignRight}
	statusStyle := w.Options.RecordStatusStyle
	if statusStyle == "" {
		statusStyle = "pill"
	}
	tableDisp := w.Options.TableDisplay
	if tableDisp == "" {
		tableDisp = "plain"
	}

	for ri := 0; ri < maxRows; ri++ {
		ry := body.Y + hdrH + 2 + float64(ri)*rowH
		textY := ry + rowH/2 + 3.5
		if ri%2 == 1 {
			c.FillRect(body.X, ry, body.W, rowH, WithAlpha(t.Surface2, 0.45))
		}
		c.DrawLine(body.X, ry+rowH, body.X+body.W, ry+rowH, 0.6, WithAlpha(t.Border, 0.6), "solid")

		row := rows[ri]
		cx = body.X
		if showRowNums {
			c.DrawText(strconv.Itoa(ri+1), cx+8, textY, TextStyle{Family: FontMono, Size: 9.8, Color: t.Muted, Align: AlignLeft})
			cx += rowNumW
		}
		for ci, col := range cols {
			var cell any
			if ci < len(row) {
				cell = row[ci]
			}
			txt := formatCell(cell, col.Unit)
			if ci == 0 && ri < len(statuses) && statuses[ri] != "" && statuses[ri] != "undeclared" {
				mark, _, _ := t.StatusColors(statuses[ri])
				c.FillCircle(cx+9, ry+rowH/2, 3.2, mark)
				c.DrawText(c.TruncateText(txt, max(16, colWidths[ci]-24), cellStr), cx+17, textY, cellStr)
			} else if isStatusLikeColumn(col.Key, txt) {
				drawTableStatusCell(c, t, cx, ry, colWidths[ci], rowH, txt, statusStyle)
			} else if col.Type == "number" {
				if fv, ok := asFloat(cell); ok && tableDisp != "plain" && colWidths[ci] >= 74 {
					drawTableNumericGaugeCell(c, t, w, cx, ry, colWidths[ci], rowH, fv, colMax[ci], txt, tableDisp)
				} else {
					c.DrawText(c.TruncateText(txt, max(16, colWidths[ci]-14), cellNum), cx+colWidths[ci]-8, textY, cellNum)
				}
			} else {
				c.DrawText(c.TruncateText(txt, max(16, colWidths[ci]-14), cellStr), cx+8, textY, cellStr)
			}
			cx += colWidths[ci]
		}
	}

	if footerH > 0 {
		c.DrawText(fmt.Sprintf("Showing %d of %d rows", maxRows, totalReturned), body.X+4, body.Y+body.H-2,
			TextStyle{Family: FontRegular, Size: 9.8, Color: t.Muted, Align: AlignLeft})
	}
	return "ready"
}

func drawTableStatusCell(c *Canvas, t Theme, x, y, w, h float64, txt, style string) {
	mark, soft, fg := t.StatusColors(txt)
	up := strings.ToUpper(txt)
	cy := y + h/2
	switch style {
	case "solid":
		ink := ContrastInk(mark)
		ps := TextStyle{Family: FontBold, Size: 9.0, Color: ink, Align: AlignLeft}
		pw := min(w-10, c.MeasureText(up, ps)+14)
		c.FillRoundedRect(x+6, cy-8.5, pw, 17, 4, mark)
		c.DrawText(c.TruncateText(up, max(10, pw-10), ps), x+11, cy+3.2, ps)
	case "dot":
		c.FillCircle(x+11, cy, 3.2, mark)
		ps := TextStyle{Family: FontMedium, Size: 10.2, Color: fg, Align: AlignLeft}
		c.DrawText(c.TruncateText(txt, max(12, w-24), ps), x+19, cy+3.5, ps)
	case "subtle":
		c.FillRect(x+2, y+2, w-4, h-4, WithAlpha(soft, 0.85))
		ps := TextStyle{Family: FontMedium, Size: 10.0, Color: fg, Align: AlignLeft}
		c.DrawText(c.TruncateText(up, max(12, w-16), ps), x+8, cy+3.5, ps)
	default: // "pill"
		ps := TextStyle{Family: FontBold, Size: 9.0, Color: fg, Align: AlignLeft}
		pw := min(w-10, c.MeasureText(up, ps)+18)
		c.FillRoundedRect(x+6, cy-8.5, pw, 17, 8.5, soft)
		c.FillCircle(x+12.5, cy, 2.5, mark)
		c.DrawText(c.TruncateText(up, max(10, pw-16), ps), x+18, cy+3.2, ps)
	}
}

func drawTableNumericGaugeCell(c *Canvas, t Theme, w Widget, x, y, colW, rowH, val, maxVal float64, txt, mode string) {
	ratio := clamp01(math.Abs(val) / max(1e-9, maxVal))
	cy := y + rowH/2
	col := t.SampleRamp(w.Options.ColorRamp, ratio)
	if w.Options.ColorRamp == "" {
		col = LerpColor(t.SeriesColor(0, w.Options.Palette), t.StatusWarning, ratio)
	}
	if mode == "color-bg" {
		c.FillRoundedRect(x+3, y+2.5, colW-6, rowH-5, 3, WithAlpha(col, 0.82))
		st := TextStyle{Family: FontMono, Size: 10.2, Color: ContrastInk(col), Align: AlignRight}
		c.DrawText(c.TruncateText(txt, colW-14, st), x+colW-8, cy+3.5, st)
		return
	}
	numSt := TextStyle{Family: FontMono, Size: 10.0, Color: t.Ink, Align: AlignRight}
	numW := min(colW*0.48, c.MeasureText(txt, numSt)+12)
	barX := x + 6
	barW := max(22.0, colW-numW-12)
	barH := min(8.0, rowH*0.34)
	switch mode {
	case "lcd-gauge":
		DrawLCDMeter(c, t, barX, cy-barH/2, barW, barH, ratio, 10, t.StatusOK, col)
	case "gradient-gauge":
		c.FillRoundedRect(barX, cy-barH/2, barW, barH, barH/2, t.Surface2)
		if fw := max(3.0, barW*ratio); fw > 0 {
			c.FillHorizontalGradientRoundedRect(barX, cy-barH/2, fw, barH, barH/2, t.StatusOK, col)
		}
	default: // "gauge"
		c.FillRoundedRect(barX, cy-barH/2, barW, barH, barH/2, t.Surface2)
		if fw := max(3.0, barW*ratio); fw > 0 {
			c.FillRoundedRect(barX, cy-barH/2, fw, barH, barH/2, col)
		}
	}
	c.DrawText(c.TruncateText(txt, numW, numSt), x+colW-6, cy+3.5, numSt)
}

func isStatusLikeColumn(key, val string) bool {
	k := strings.ToLower(key)
	if k != "status" && k != "state" && k != "severity" && k != "health" && k != "level" && k != "phase" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "ok", "healthy", "warning", "warn", "critical", "error", "failed", "degraded", "info":
		return true
	}
	return false
}

// drawTracesWidget renders trace summary counts and either a waterfall span view or compact list,
// honoring options.traceView, options.traceColorMode ("service"|"status"|"duration"), and traceIconMode.
func drawTracesWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	tr := w.Data.Traces
	if tr == nil || len(tr.Examples) == 0 {
		drawEmptyOrError(c, t, body, "No traces in range", false)
		return "empty"
	}

	curX := body.X
	summaryY := body.Y + 12
	countChip := fmt.Sprintf("%d traces sampled", max(tr.Returned, len(tr.Examples)))
	chipStyle := TextStyle{Family: FontMedium, Size: 10.2, Color: t.Ink, Align: AlignLeft}
	cw := c.MeasureText(countChip, chipStyle) + 14
	c.FillRoundedRect(curX, body.Y, cw, 18, 9, t.Surface2)
	c.DrawText(countChip, curX+7, summaryY, chipStyle)
	curX += cw + 8

	for _, key := range []string{"ok", "error"} {
		if n, ok := tr.StatusCounts[key]; ok && n > 0 {
			pw := drawStatusPill(c, t, curX, body.Y, fmt.Sprintf("%s %d", strings.ToUpper(key), n), key, false)
			curX += pw + 6
		}
	}

	maxDur := 1.0
	for _, ex := range tr.Examples {
		maxDur = max(maxDur, ex.DurationMs)
	}

	listTop := body.Y + 26
	rowH := 26.0
	maxRows := min(len(tr.Examples), max(1, int((body.Y+body.H-listTop)/rowH)))
	svcStyle := TextStyle{Family: FontMedium, Size: 10.5, Color: t.Ink, Align: AlignLeft}
	opStyle := TextStyle{Family: FontRegular, Size: 10.2, Color: t.Muted, Align: AlignLeft}
	durStyle := TextStyle{Family: FontMono, Size: 10.2, Color: t.Ink, Align: AlignRight}

	isList := w.Options.TraceView == "list"
	svcW := min(125.0, body.W*0.26)
	durW := 66.0
	opW := min(190.0, body.W*0.32)
	if isList {
		opW = max(60.0, body.W-svcW-durW-24)
	}
	barX := body.X + svcW + opW + 12
	barW := max(40.0, body.W-svcW-opW-durW-20)

	svcColors := map[string]color.NRGBA{}
	for i := 0; i < maxRows; i++ {
		ex := tr.Examples[i]
		ry := listTop + float64(i)*rowH
		if i%2 == 1 {
			c.FillRoundedRect(body.X, ry, body.W, rowH-2, 4, WithAlpha(t.Surface2, 0.45))
		}
		var col color.NRGBA
		switch w.Options.TraceColorMode {
		case "status":
			col, _, _ = t.StatusColors(ex.Status)
		case "duration":
			col = t.SampleRamp(w.Options.ColorRamp, clamp01(ex.DurationMs/maxDur))
		default: // "service"
			if strings.EqualFold(ex.Status, "error") {
				col = t.StatusCritical
			} else if existing, ok := svcColors[ex.Service]; ok {
				col = existing
			} else {
				col = t.SeriesColor(len(svcColors), w.Options.Palette)
				svcColors[ex.Service] = col
			}
		}

		// Optional trace icon badge (traceIconMode != "none").
		svcTextX := body.X + 14
		if w.Options.TraceIconMode != "none" && (w.Options.TraceIconMode == "icons" || len(w.Options.TraceIcons) > 0) {
			iconName := inferTraceIcon(ex, w.Options.TraceIcons)
			c.FillRoundedRect(body.X+2, ry+4, 16, 16, 4, WithAlpha(col, 0.20))
			DrawVectorIcon(c, iconName, body.X+10, ry+12, 9.5, col)
			svcTextX = body.X + 22
		} else {
			c.FillCircle(body.X+6, ry+rowH/2-1, 3.2, col)
		}
		c.DrawText(c.TruncateText(ex.Service, max(20, svcW-(svcTextX-body.X)-4), svcStyle), svcTextX, ry+16, svcStyle)
		c.DrawText(c.TruncateText(ex.Operation, opW-8, opStyle), body.X+svcW+4, ry+16, opStyle)
		if !isList {
			c.FillRoundedRect(barX, ry+7, barW, 10, 5, t.Surface2)
			fw := max(5.0, barW*clamp01(ex.DurationMs/maxDur))
			c.FillRoundedRect(barX, ry+7, fw, 10, 5, col)
		}
		c.DrawText(FormatValue(ex.DurationMs, "ms", nil), body.X+body.W-2, ry+16, durStyle)
	}
	return "ready"
}

func inferTraceIcon(ex TraceExample, rules []TraceIconRule) string {
	lowSvc := strings.ToLower(ex.Service + " " + ex.Operation)
	for _, r := range rules {
		if r.Match != "" && strings.Contains(lowSvc, strings.ToLower(r.Match)) {
			if r.Kind == "icon" && r.Value != "" {
				return r.Value
			}
		}
	}
	switch {
	case strings.Contains(lowSvc, "postgres"), strings.Contains(lowSvc, "sql"), strings.Contains(lowSvc, "db"), strings.Contains(lowSvc, "redis"):
		return "database"
	case strings.Contains(lowSvc, "gateway"), strings.Contains(lowSvc, "edge"), strings.Contains(lowSvc, "http"):
		return "network"
	case strings.Contains(lowSvc, "auth"), strings.Contains(lowSvc, "rbac"):
		return "shield"
	default:
		return "server"
	}
}

// drawTopologyOrMapWidget renders a structured node graph fallback.
func drawTopologyOrMapWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	items := extractBarItems(t, w)
	if len(items) == 0 && w.Data.Records != nil && len(w.Data.Records.Rows) > 0 {
		return drawTableWidget(c, t, w, body)
	}
	if len(items) == 0 {
		drawEmptyOrError(c, t, body, "No topology data", false)
		return "empty"
	}
	nodes := items[:min(len(items), 6)]
	n := len(nodes)
	cols := min(n, 3)
	rows := (n + cols - 1) / cols
	gapX, gapY := 24.0, 18.0
	nodeW := (body.W - float64(cols-1)*gapX) / float64(cols)
	nodeH := min(68.0, (body.H-float64(rows-1)*gapY)/float64(rows))
	startY := body.Y + max(0, (body.H-(float64(rows)*nodeH+float64(rows-1)*gapY))/2)

	centers := make([]Pt, n)
	for i := range nodes {
		colIdx := i % cols
		rowIdx := i / cols
		nx := body.X + float64(colIdx)*(nodeW+gapX)
		ny := startY + float64(rowIdx)*(nodeH+gapY)
		centers[i] = Pt{X: nx + nodeW/2, Y: ny + nodeH/2}
	}
	for i := 1; i < n; i++ {
		parent := (i - 1) / 2
		c.DrawLine(centers[parent].X, centers[parent].Y, centers[i].X, centers[i].Y, 1.5, WithAlpha(t.Muted, 0.55), "solid")
	}
	nameStyle := TextStyle{Family: FontMedium, Size: 10.8, Color: t.Ink, Align: AlignLeft}
	valStyle := TextStyle{Family: FontMono, Size: 11.5, Color: t.Muted, Align: AlignLeft}
	for i, nd := range nodes {
		colIdx := i % cols
		rowIdx := i / cols
		nx := body.X + float64(colIdx)*(nodeW+gapX)
		ny := startY + float64(rowIdx)*(nodeH+gapY)
		c.FillRoundedRect(nx, ny, nodeW, nodeH, 6, t.Surface2)
		c.StrokeRoundedRect(nx, ny, nodeW, nodeH, 6, 1.0, WithAlpha(nd.color, 0.7))
		c.FillRoundedRect(nx, ny, 4, nodeH, 2, nd.color)
		c.DrawText(c.TruncateText(nd.label, nodeW-18, nameStyle), nx+12, ny+22, nameStyle)
		c.DrawText(FormatValue(nd.value, w.Unit, w.Decimals), nx+12, ny+42, valStyle)
	}
	return "ready"
}

func drawEmptyOrError(c *Canvas, t Theme, body Rect, message string, isError bool) {
	cx := body.X + body.W/2
	cy := body.Y + body.H/2
	bg := t.Surface2
	fg := t.Muted
	dot := t.StatusUnknown
	if isError {
		dot, bg, fg = t.StatusColors("critical")
	}
	st := TextStyle{Family: FontMedium, Size: 11.0, Color: fg, Align: AlignLeft}
	msg := c.TruncateText(message, max(40.0, body.W-36), st)
	tw := c.MeasureText(msg, st)
	pw := tw + 26
	ph := 26.0
	c.FillRoundedRect(cx-pw/2, cy-ph/2, pw, ph, 13, bg)
	c.FillCircle(cx-pw/2+11, cy, 3.5, dot)
	c.DrawText(msg, cx-pw/2+19, cy+4, st)
}
