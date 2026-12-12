package render

import (
	"fmt"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
)

// drawDirectionalTrafficWidget draws a mirrored above/below-zero bidirectional area chart
// honoring directionLabel, outboundValue, and symmetricAxis.
func drawDirectionalTrafficWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	if len(w.Data.Series) == 0 {
		drawEmptyOrError(c, t, body, "No traffic series", false)
		return "empty"
	}
	dirLabel := cfgString(w.Config, "directionLabel")
	outVal := strings.ToLower(cfgString(w.Config, "outboundValue"))
	if outVal == "" {
		outVal = "outbound"
	}
	// Copy series and negate outbound direction series so inbound draws above 0 and outbound below 0.
	mirrored := make([]Series, len(w.Data.Series))
	for i, s := range w.Data.Series {
		cp := s
		isOut := false
		if dirLabel != "" && strings.EqualFold(s.Labels[dirLabel], outVal) {
			isOut = true
		} else if i%2 == 1 && (strings.Contains(strings.ToLower(s.Name), "out") || strings.Contains(strings.ToLower(s.Name), "egress") || strings.Contains(strings.ToLower(s.Name), "tx")) {
			isOut = true
		}
		if isOut {
			cp.History = make([]Sample, len(s.History))
			for j, p := range s.History {
				cp.History[j] = Sample{Timestamp: p.Timestamp, Value: -math.Abs(p.Value), Missing: p.Missing}
			}
			if s.Last != nil {
				v := -math.Abs(s.Last.Value)
				cp.Last = &Sample{Timestamp: s.Last.Timestamp, Value: v, Missing: s.Last.Missing}
			}
		}
		mirrored[i] = cp
	}
	cpW := w
	cpW.Type = "timeseries"
	cpW.PluginID = ""
	cpW.Options.Display = "area"
	showZero := true
	cpW.Options.ShowZeroLine = &showZero
	if sym, ok := cfgBool(w.Config, "symmetricAxis"); ok && sym {
		maxAbs := 0.0
		for _, s := range mirrored {
			for _, p := range seriesPoints(s) {
				maxAbs = max(maxAbs, math.Abs(p.Value))
			}
		}
		if maxAbs > 0 {
			lo, hi := -maxAbs*1.1, maxAbs*1.1
			cpW.Options.Min = &lo
			cpW.Options.Max = &hi
		}
	}
	cpW.Data.Series = mirrored
	return drawTimeseriesWidget(c, t, cpW, body)
}

// drawSmallMultiplesWidget renders an independent mini-card sparkline grid for each series.
func drawSmallMultiplesWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	series := w.Data.Series
	if len(series) == 0 {
		drawEmptyOrError(c, t, body, "No series for small multiples", false)
		return "empty"
	}
	maxSeries := 9
	if m, ok := cfgFloat(w.Config, "maxSeries"); ok && m >= 1 {
		maxSeries = min(12, int(m))
	}
	if len(series) > maxSeries {
		series = series[:maxSeries]
	}
	cols := 2
	if colCfg, ok := cfgFloat(w.Config, "columns"); ok && colCfg >= 1 {
		cols = min(4, int(colCfg))
	} else if len(series) >= 5 && body.W >= 480 {
		cols = 3
	} else if len(series) == 1 {
		cols = 1
	}
	rows := (len(series) + cols - 1) / cols
	gap := 8.0
	cellW := (body.W - float64(cols-1)*gap) / float64(cols)
	cellH := (body.H - float64(rows-1)*gap) / float64(rows)

	nameStyle := TextStyle{Family: FontMedium, Size: 10.5, Color: t.Ink, Align: AlignLeft}
	valStyle := TextStyle{Family: FontMono, Size: 10.2, Color: t.Muted, Align: AlignRight}
	for i, s := range series {
		rIdx := i / cols
		cIdx := i % cols
		cx := body.X + float64(cIdx)*(cellW+gap)
		cy := body.Y + float64(rIdx)*(cellH+gap)
		c.FillRoundedRect(cx, cy, cellW, cellH, 6, t.Surface2)
		col := widgetAccentColor(t, w, i)
		valStr := "—"
		if s.Last != nil && !s.Last.Missing {
			valStr = FormatValue(s.Last.Value, w.Unit, w.Decimals)
		}
		vw := c.MeasureText(valStr, valStyle)
		c.DrawText(c.TruncateText(seriesDisplayName(s, i), max(24, cellW-vw-20), nameStyle), cx+8, cy+16, nameStyle)
		c.DrawText(valStr, cx+cellW-8, cy+16, valStyle)
		pts := seriesPoints(s)
		if len(pts) >= 2 && cellH >= 42 {
			drawMiniSparkline(c, t, pts, Rect{X: cx + 6, Y: cy + 22, W: cellW - 12, H: cellH - 28}, col)
		}
	}
	return "ready"
}

// drawStatusHistoryWidget renders segmented per-series status timelines (for status-history & uptime-timeline).
func drawStatusHistoryWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	series := w.Data.Series
	if len(series) == 0 {
		drawEmptyOrError(c, t, body, "No status history", false)
		return "empty"
	}
	maxRows := min(len(series), max(1, int((body.H-16)/22)))
	lblW := min(140.0, body.W*0.30)
	barX := body.X + lblW + 8
	barW := max(40.0, body.W-lblW-8)
	rowH := min(28.0, (body.H-14)/float64(maxRows))

	lblStyle := TextStyle{Family: FontRegular, Size: 10.5, Color: t.Ink, Align: AlignLeft}
	for ri := 0; ri < maxRows; ri++ {
		s := series[ri]
		ry := body.Y + float64(ri)*rowH
		sh := max(10.0, rowH-5)
		c.DrawText(c.TruncateText(seriesDisplayName(s, ri), lblW, lblStyle), body.X, ry+sh/2+3.5, lblStyle)
		pts := s.History
		if len(pts) == 0 && s.Last != nil {
			pts = []Sample{*s.Last}
		}
		if len(pts) == 0 {
			c.FillRoundedRect(barX, ry, barW, sh, 3, t.Surface2)
			continue
		}
		segGap := 1.5
		segW := max(2.0, (barW-float64(len(pts)-1)*segGap)/float64(len(pts)))
		for ci, p := range pts {
			sx := barX + float64(ci)*(segW+segGap)
			col := statusColorForValue(t, w, p)
			c.FillRoundedRect(sx, ry, segW, sh, min(2.5, segW*0.3), col)
		}
	}
	// Compact status legend along bottom.
	ly := body.Y + body.H - 2
	cx := barX
	for _, item := range []struct{ lbl, st string }{{"OK", "ok"}, {"Warn", "warning"}, {"Crit", "critical"}, {"Missing", "unknown"}} {
		mark, _, _ := t.StatusColors(item.st)
		c.FillRoundedRect(cx, ly-8, 8, 8, 2, mark)
		st := TextStyle{Family: FontRegular, Size: 9.2, Color: t.Muted, Align: AlignLeft}
		c.DrawText(item.lbl, cx+11, ly, st)
		cx += 18 + c.MeasureText(item.lbl, st)
	}
	return "ready"
}

// drawStatusGridWidget renders a compact tile grid of current entity statuses.
func drawStatusGridWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	series := w.Data.Series
	if len(series) == 0 {
		drawEmptyOrError(c, t, body, "No status entries", false)
		return "empty"
	}
	n := min(len(series), 24)
	cols := min(n, max(2, int(body.W/110)))
	rows := (n + cols - 1) / cols
	gap := 6.0
	tileW := (body.W - float64(cols-1)*gap) / float64(cols)
	tileH := min(54.0, (body.H-float64(rows-1)*gap)/float64(rows))

	for i := 0; i < n; i++ {
		s := series[i]
		rIdx, cIdx := i/cols, i%cols
		tx := body.X + float64(cIdx)*(tileW+gap)
		ty := body.Y + float64(rIdx)*(tileH+gap)
		p := Sample{Missing: true}
		if s.Last != nil {
			p = *s.Last
		}
		col := statusColorForValue(t, w, p)
		c.FillRoundedRect(tx, ty, tileW, tileH, 5, WithAlpha(col, 0.22))
		c.StrokeRoundedRect(tx, ty, tileW, tileH, 5, 1.0, WithAlpha(col, 0.72))
		c.FillRoundedRect(tx, ty, 4, tileH, 2, col)
		nameSt := TextStyle{Family: FontMedium, Size: 10.2, Color: t.Ink, Align: AlignLeft}
		c.DrawText(c.TruncateText(seriesDisplayName(s, i), tileW-16, nameSt), tx+10, ty+17, nameSt)
		if !p.Missing && tileH >= 34 {
			valSt := TextStyle{Family: FontMono, Size: 9.8, Color: t.Muted, Align: AlignLeft}
			c.DrawText(FormatValue(p.Value, w.Unit, w.Decimals), tx+10, ty+33, valSt)
		}
	}
	return "ready"
}

// drawCalendarWidget renders a 7-column calendar heatmap for uptime-calendar and incident-calendar.
func drawCalendarWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	type dayCell struct {
		label  string
		value  float64
		status string
		hasVal bool
	}
	var cells []dayCell
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		valKey := cfgString(w.Config, "value")
		statKey := cfgString(w.Config, "status")
		lblKey := cfgString(w.Config, "date", "label")
		vI, sI, lI := -1, -1, -1
		for i, col := range rec.Columns {
			if valKey != "" && col.Key == valKey {
				vI = i
			}
			if statKey != "" && col.Key == statKey {
				sI = i
			}
			if lblKey != "" && col.Key == lblKey {
				lI = i
			}
		}
		for i, col := range rec.Columns {
			if vI < 0 && col.Type == "number" {
				vI = i
			}
			if lI < 0 && col.Type == "string" {
				lI = i
			}
		}
		for ri, row := range rec.Rows {
			dc := dayCell{label: fmt.Sprintf("D%d", ri+1)}
			if lI >= 0 && lI < len(row) {
				dc.label = asString(row[lI])
			}
			if vI >= 0 && vI < len(row) {
				if v, ok := asFloat(row[vI]); ok {
					dc.value, dc.hasVal = v, true
				}
			}
			if sI >= 0 && sI < len(row) {
				dc.status = asString(row[sI])
			}
			cells = append(cells, dc)
		}
	} else if len(w.Data.Series) > 0 {
		for i, p := range seriesPoints(w.Data.Series[0]) {
			cells = append(cells, dayCell{label: strconv.Itoa(i + 1), value: p.Value, hasVal: !p.Missing})
		}
	}
	if len(cells) == 0 {
		drawEmptyOrError(c, t, body, "No calendar data", false)
		return "empty"
	}

	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, dc := range cells {
		if dc.hasVal {
			minV = min(minV, dc.value)
			maxV = max(maxV, dc.value)
		}
	}
	span := max(1e-9, maxV-minV)

	cols := 7
	if len(cells) < 7 {
		cols = len(cells)
	}
	rows := (len(cells) + cols - 1) / cols
	gap := 4.0
	cellW := (body.W - float64(cols-1)*gap) / float64(cols)
	cellH := min(36.0, (body.H-18-float64(rows-1)*gap)/float64(max(1, rows)))

	for i, dc := range cells {
		rIdx, cIdx := i/cols, i%cols
		x := body.X + float64(cIdx)*(cellW+gap)
		y := body.Y + float64(rIdx)*(cellH+gap)
		var col color.NRGBA
		if dc.status != "" {
			col, _, _ = t.StatusColors(dc.status)
		} else if dc.hasVal && len(w.Options.Thresholds) > 0 {
			col = statusColorForValue(t, w, Sample{Value: dc.value})
		} else if dc.hasVal {
			col = t.SampleRamp(w.Options.ColorRamp, clamp01((dc.value-minV)/span))
		} else {
			col = t.Surface2
		}
		c.FillRoundedRect(x, y, cellW, cellH, 4, col)
		if cellW >= 26 && cellH >= 16 && dc.hasVal {
			c.DrawText(FormatAxisTick(dc.value, w.Unit), x+cellW/2, y+cellH/2+3.5,
				TextStyle{Family: FontMono, Size: 8.8, Color: ContrastInk(col), Align: AlignCenter})
		}
	}
	return "ready"
}

// drawKubernetesPlacementWidget renders node capacity cards with utilization meters.
func drawKubernetesPlacementWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	if len(w.Data.Series) == 0 {
		drawEmptyOrError(c, t, body, "No cluster placement series", false)
		return "empty"
	}
	maxNodes := 6
	if m, ok := cfgFloat(w.Config, "maxNodes"); ok && m >= 1 {
		maxNodes = min(12, int(m))
	}
	nodes := w.Data.Series
	if len(nodes) > maxNodes {
		nodes = nodes[:maxNodes]
	}
	cols := min(len(nodes), max(1, int(body.W/170)))
	rows := (len(nodes) + cols - 1) / cols
	gap := 10.0
	cardW := (body.W - float64(cols-1)*gap) / float64(cols)
	cardH := min(88.0, (body.H-float64(rows-1)*gap)/float64(rows))

	maxV := 100.0
	for _, s := range nodes {
		if s.Last != nil && s.Last.Value > maxV {
			maxV = s.Last.Value
		}
	}
	for i, s := range nodes {
		rIdx, cIdx := i/cols, i%cols
		x := body.X + float64(cIdx)*(cardW+gap)
		y := body.Y + float64(rIdx)*(cardH+gap)
		c.FillRoundedRect(x, y, cardW, cardH, 6, t.Surface2)
		c.StrokeRoundedRect(x, y, cardW, cardH, 6, 0.9, t.Border)

		v := 0.0
		if s.Last != nil && !s.Last.Missing {
			v = s.Last.Value
		}
		ratio := clamp01(v / max(1e-9, maxV))
		col := t.SeriesColor(i, w.Options.Palette)
		if w.Options.ColorRamp != "" {
			col = t.SampleRamp(w.Options.ColorRamp, ratio)
		}
		lblStyle := TextStyle{Family: FontMedium, Size: 10.5, Color: t.Ink, Align: AlignLeft}
		valStyle := TextStyle{Family: FontMono, Size: 10.2, Color: t.Muted, Align: AlignRight}
		vStr := FormatValue(v, w.Unit, w.Decimals)
		c.DrawText(c.TruncateText(seriesDisplayName(s, i), max(24, cardW-c.MeasureText(vStr, valStyle)-22), lblStyle), x+10, y+20, lblStyle)
		c.DrawText(vStr, x+cardW-10, y+20, valStyle)

		// Capacity allocation bar + simulated pod blocks.
		barY := y + 32
		barW := cardW - 20
		c.FillRoundedRect(x+10, barY, barW, 10, 4, t.Bg)
		if fw := max(4.0, barW*ratio); fw > 0 {
			c.FillRoundedRect(x+10, barY, fw, 10, 4, col)
		}
		if cardH >= 64 {
			podY := barY + 18
			slots := min(10, max(3, int(barW/18)))
			filled := int(math.Round(ratio * float64(slots)))
			slotW := (barW - float64(slots-1)*3) / float64(slots)
			for si := 0; si < slots; si++ {
				sc := t.Bg
				if si < filled {
					sc = WithAlpha(col, 0.72)
				}
				c.FillRoundedRect(x+10+float64(si)*(slotW+3), podY, slotW, 12, 2.5, sc)
			}
		}
	}
	return "ready"
}

// drawPipelineTopologyWidget renders a directed left-to-right stage flow graph from source/target edges.
func drawPipelineTopologyWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	type edge struct {
		src, dst, status string
		value            float64
	}
	var edges []edge
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		srcKey := cfgString(w.Config, "source")
		dstKey := cfgString(w.Config, "target")
		valKey := cfgString(w.Config, "value")
		stKey := cfgString(w.Config, "status")
		sI, dI, vI, stI := -1, -1, -1, -1
		for i, col := range rec.Columns {
			switch col.Key {
			case srcKey:
				if srcKey != "" {
					sI = i
				}
			case dstKey:
				if dstKey != "" {
					dI = i
				}
			case valKey:
				if valKey != "" {
					vI = i
				}
			case stKey:
				if stKey != "" {
					stI = i
				}
			}
		}
		for i, col := range rec.Columns {
			if col.Type == "string" {
				if sI < 0 {
					sI = i
				} else if dI < 0 && i != sI {
					dI = i
				}
			} else if col.Type == "number" && vI < 0 {
				vI = i
			}
		}
		if sI >= 0 && dI >= 0 {
			for _, row := range rec.Rows {
				if sI >= len(row) || dI >= len(row) {
					continue
				}
				e := edge{src: asString(row[sI]), dst: asString(row[dI])}
				if e.src == "" || e.dst == "" {
					continue
				}
				if vI >= 0 && vI < len(row) {
					e.value, _ = asFloat(row[vI])
				}
				if stI >= 0 && stI < len(row) {
					e.status = asString(row[stI])
				}
				edges = append(edges, e)
			}
		}
	}
	if len(edges) == 0 {
		return drawTopologyOrMapWidget(c, t, w, body)
	}

	// Assign nodes to topological layers left-to-right.
	nodeOrder := []string{}
	seen := map[string]bool{}
	inDeg := map[string]int{}
	nodeStatus := map[string]string{}
	nodeVal := map[string]float64{}
	adj := map[string][]string{}
	for _, e := range edges {
		for _, n := range []string{e.src, e.dst} {
			if !seen[n] {
				seen[n] = true
				nodeOrder = append(nodeOrder, n)
			}
		}
		adj[e.src] = append(adj[e.src], e.dst)
		inDeg[e.dst]++
		if e.status != "" {
			nodeStatus[e.dst] = e.status
		}
		nodeVal[e.dst] += e.value
	}
	layer := map[string]int{}
	for _, n := range nodeOrder {
		if inDeg[n] == 0 {
			layer[n] = 0
		}
	}
	for pass := 0; pass < len(nodeOrder); pass++ {
		for _, e := range edges {
			if layer[e.dst] <= layer[e.src] {
				layer[e.dst] = min(5, layer[e.src]+1)
			}
		}
	}
	maxLayer := 0
	byLayer := map[int][]string{}
	for _, n := range nodeOrder {
		l := layer[n]
		maxLayer = max(maxLayer, l)
		byLayer[l] = append(byLayer[l], n)
	}

	nCols := maxLayer + 1
	gapX := min(44.0, max(30.0, body.W*0.065))
	nodeW := min(148.0, (body.W-float64(nCols-1)*gapX)/float64(nCols))
	totalW := float64(nCols)*nodeW + float64(nCols-1)*gapX
	startX := body.X + max(0, (body.W-totalW)/2)

	pos := map[string]Rect{}
	for l := 0; l <= maxLayer; l++ {
		list := byLayer[l]
		gapY := 12.0
		nodeH := min(56.0, (body.H-float64(max(1, len(list))-1)*gapY)/float64(max(1, len(list))))
		colH := float64(len(list))*nodeH + float64(max(0, len(list)-1))*gapY
		sy := body.Y + max(0, (body.H-colH)/2)
		for idx, name := range list {
			pos[name] = Rect{X: startX + float64(l)*(nodeW+gapX), Y: sy + float64(idx)*(nodeH+gapY), W: nodeW, H: nodeH}
		}
	}

	// Subtle editorial dot-grid canvas backdrop (matching Insights' pipeline flow canvas).
	if w.Options.PipelineStyle != "compact" {
		c.FillRoundedRect(body.X, body.Y, body.W, body.H, 6, WithAlpha(t.Bg, 0.55))
		c.DrawDotGrid(body, 14, WithAlpha(t.Border, 0.55))
	}

	// Draw directional curved Bezier edges with arrowheads and throughput badges.
	for _, e := range edges {
		a, ok1 := pos[e.src]
		b, ok2 := pos[e.dst]
		if !ok1 || !ok2 {
			continue
		}
		col := WithAlpha(t.Muted, 0.78)
		if e.status != "" {
			col, _, _ = t.StatusColors(e.status)
		}
		x1, y1 := a.X+a.W, a.Y+a.H/2
		x2, y2 := b.X-3, b.Y+b.H/2
		midX := (x1 + x2) / 2
		c.DrawCubicCurve(Pt{x1, y1}, Pt{midX, y1}, Pt{midX, y2}, Pt{x2, y2}, 1.7, col, "solid")
		c.DrawArrowHead(x2+2, y2, 0, 5.5, col)
		if e.value > 0 && gapX >= 22 {
			my := (y1 + y2) / 2
			txt := FormatAxisTick(e.value, w.Unit)
			st := TextStyle{Family: FontMono, Size: 8.5, Color: t.Ink, Align: AlignCenter}
			tw := c.MeasureText(txt, st) + 8
			c.FillRoundedRect(midX-tw/2, my-8, tw, 13, 6.5, t.Surface)
			c.StrokeRoundedRect(midX-tw/2, my-8, tw, 13, 6.5, 0.7, WithAlpha(col, 0.65))
			c.DrawText(txt, midX, my+1.5, st)
		}
	}

	// Draw stage cards.
	nameSt := TextStyle{Family: FontMedium, Size: 10.2, Color: t.Ink, Align: AlignLeft}
	valSt := TextStyle{Family: FontMono, Size: 9.5, Color: t.Muted, Align: AlignLeft}
	for i, n := range nodeOrder {
		r := pos[n]
		col := t.SeriesColor(i, w.Options.Palette)
		if st := nodeStatus[n]; st != "" {
			col, _, _ = t.StatusColors(st)
		}
		c.FillRoundedRect(r.X, r.Y, r.W, r.H, 6, t.Surface2)
		c.StrokeRoundedRect(r.X, r.Y, r.W, r.H, 6, 1.0, WithAlpha(col, 0.7))
		c.FillRoundedRect(r.X, r.Y, 4, r.H, 2, col)
		c.DrawText(c.TruncateText(n, r.W-16, nameSt), r.X+10, r.Y+min(20, r.H*0.45), nameSt)
		if r.H >= 38 && nodeVal[n] > 0 {
			c.DrawText(FormatValue(nodeVal[n], w.Unit, w.Decimals), r.X+10, r.Y+r.H-10, valSt)
		}
	}
	return "ready"
}

// drawLockTreeWidget renders an indented parent->child lock dependency hierarchy.
func drawLockTreeWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	type lockNode struct {
		id, parent, label, status string
		value                     float64
	}
	var nodes []lockNode
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		find := func(keys ...string) int {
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
		idI, parI, lblI, valI, stI := find("id"), find("parent"), find("label", "table"), find("value"), find("status")
		for ri, row := range rec.Rows {
			nd := lockNode{id: strconv.Itoa(ri)}
			if idI >= 0 && idI < len(row) {
				nd.id = asString(row[idI])
			}
			if parI >= 0 && parI < len(row) {
				nd.parent = asString(row[parI])
			}
			if lblI >= 0 && lblI < len(row) {
				nd.label = asString(row[lblI])
			} else {
				nd.label = nd.id
			}
			if valI >= 0 && valI < len(row) {
				nd.value, _ = asFloat(row[valI])
			}
			if stI >= 0 && stI < len(row) {
				nd.status = asString(row[stI])
			}
			nodes = append(nodes, nd)
		}
	}
	if len(nodes) == 0 {
		return drawTopologyOrMapWidget(c, t, w, body)
	}

	// Build depth map for hierarchical tree indentation.
	parentOf := map[string]string{}
	for _, n := range nodes {
		parentOf[n.id] = n.parent
	}
	depthOf := func(id string) int {
		d := 0
		cur := id
		for d < 4 {
			p := parentOf[cur]
			if p == "" || p == cur {
				break
			}
			if _, ok := parentOf[p]; !ok {
				break
			}
			d++
			cur = p
		}
		return d
	}

	rowH := min(34.0, body.H/float64(max(1, min(len(nodes), 7))))
	maxRows := min(len(nodes), max(1, int(body.H/rowH)))
	lblSt := TextStyle{Family: FontMedium, Size: 10.5, Color: t.Ink, Align: AlignLeft}
	valSt := TextStyle{Family: FontMono, Size: 10.2, Color: t.Muted, Align: AlignRight}

	for i := 0; i < maxRows; i++ {
		nd := nodes[i]
		depth := depthOf(nd.id)
		indent := float64(depth) * 20.0
		ry := body.Y + float64(i)*rowH
		bh := max(20.0, rowH-5)
		col := t.SeriesColor(i, w.Options.Palette)
		if nd.status != "" {
			col, _, _ = t.StatusColors(nd.status)
		}
		if depth > 0 {
			c.DrawLine(body.X+indent-12, ry-4, body.X+indent-12, ry+bh/2, 1.2, WithAlpha(t.Muted, 0.55), "solid")
			c.DrawLine(body.X+indent-12, ry+bh/2, body.X+indent, ry+bh/2, 1.2, WithAlpha(t.Muted, 0.55), "solid")
		}
		cardW := max(60.0, body.W-indent)
		c.FillRoundedRect(body.X+indent, ry, cardW, bh, 5, t.Surface2)
		c.FillRoundedRect(body.X+indent, ry, 4, bh, 2, col)
		vStr := FormatValue(nd.value, w.Unit, w.Decimals)
		vw := c.MeasureText(vStr, valSt)
		c.DrawText(c.TruncateText(nd.label, max(24, cardW-vw-22), lblSt), body.X+indent+10, ry+bh/2+3.5, lblSt)
		c.DrawText(vStr, body.X+indent+cardW-8, ry+bh/2+3.5, valSt)
	}
	return "ready"
}

// drawRecordListWidget renders structured editorial, grid, compact, or featured
// cards from record rows honoring options.recordCardStyle and options.recordCardMedia.
func drawRecordListWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	rec := w.Data.Records
	if rec == nil || len(rec.Rows) == 0 {
		drawEmptyOrError(c, t, body, "No list items", false)
		return "empty"
	}
	find := func(keys ...string) int {
		want := cfgString(w.Config, keys...)
		for i, col := range rec.Columns {
			if want != "" && col.Key == want {
				return i
			}
		}
		return -1
	}
	tI, subI, metI, stI := find("title"), find("subtitle", "body"), find("metric"), find("status")
	if tI < 0 {
		tI = 0
	}

	style := w.Options.RecordCardStyle
	if style == "" {
		style = "editorial"
	}
	showMedia := w.Options.RecordCardMedia != "none"
	titleSt := TextStyle{Family: FontMedium, Size: 11.2, Color: t.Ink, Align: AlignLeft}
	subSt := TextStyle{Family: FontRegular, Size: 9.8, Color: t.Muted, Align: AlignLeft}
	metSt := TextStyle{Family: FontMono, Size: 10.8, Color: t.Ink, Align: AlignRight}

	drawCard := func(i int, row []any, r Rect, featured bool) {
		bg := t.Surface2
		if featured {
			bg = LerpColor(t.Surface2, t.AccentSoft, 0.55)
		}
		c.FillRoundedRect(r.X, r.Y, r.W, r.H, 6, bg)
		dotCol := t.SeriesColor(i, w.Options.Palette)
		if stI >= 0 && stI < len(row) {
			if st := asString(row[stI]); st != "" {
				dotCol, _, _ = t.StatusColors(st)
			}
		}
		if featured {
			c.StrokeRoundedRect(r.X, r.Y, r.W, r.H, 6, 1.0, WithAlpha(dotCol, 0.6))
		}
		textX := r.X + 10
		if showMedia {
			if r.H >= 32 {
				c.FillRoundedRect(r.X+8, r.Y+r.H/2-10, 20, 20, 5, WithAlpha(dotCol, 0.22))
				DrawVectorIcon(c, "server", r.X+18, r.Y+r.H/2, 10, dotCol)
				textX = r.X + 34
			} else {
				c.FillCircle(r.X+10, r.Y+r.H/2, 3.2, dotCol)
				textX = r.X + 19
			}
		}
		metStr := ""
		if metI >= 0 && metI < len(row) {
			metStr = formatCell(row[metI], w.Unit)
		}
		mw := c.MeasureText(metStr, metSt)
		title := ""
		if tI < len(row) {
			title = asString(row[tI])
		}
		ts := titleSt
		if featured {
			ts.Family = FontBold
			ts.Size = 12.2
		}
		maxTW := max(24, r.W-(textX-r.X)-mw-16)
		if r.H >= 34 && subI >= 0 && subI < len(row) {
			c.DrawText(c.TruncateText(title, maxTW, ts), textX, r.Y+r.H*0.42, ts)
			c.DrawText(c.TruncateText(asString(row[subI]), maxTW, subSt), textX, r.Y+r.H*0.76, subSt)
		} else {
			c.DrawText(c.TruncateText(title, maxTW, ts), textX, r.Y+r.H/2+3.8, ts)
		}
		if metStr != "" {
			c.DrawText(metStr, r.X+r.W-10, r.Y+r.H/2+3.8, metSt)
		}
	}

	if style == "grid" && body.W >= 320 {
		cols := 2
		gap := 8.0
		cardW := (body.W - gap) / float64(cols)
		cardH := 46.0
		maxCards := min(len(rec.Rows), max(2, int(body.H/(cardH+gap))*cols))
		for i := 0; i < maxCards; i++ {
			rIdx, cIdx := i/cols, i%cols
			drawCard(i, rec.Rows[i], Rect{X: body.X + float64(cIdx)*(cardW+gap), Y: body.Y + float64(rIdx)*(cardH+gap), W: cardW, H: cardH}, false)
		}
		return "ready"
	}

	rowH := 42.0
	if style == "compact" {
		rowH = 28.0
	}
	curY := body.Y
	for i, row := range rec.Rows {
		h := rowH - 5
		feat := style == "featured" && i == 0
		if feat {
			h = min(58.0, body.H*0.42)
		}
		if curY+h > body.Y+body.H+2 {
			break
		}
		drawCard(i, row, Rect{X: body.X, Y: curY, W: body.W, H: h}, feat)
		curY += h + 5
	}
	return "ready"
}

// drawRecordMatrixWidget renders a 2D x-by-y matrix heatmap from record rows.
func drawRecordMatrixWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	rec := w.Data.Records
	if rec == nil || len(rec.Rows) == 0 {
		drawEmptyOrError(c, t, body, "No matrix rows", false)
		return "empty"
	}
	xKey := cfgString(w.Config, "x")
	yKey := cfgString(w.Config, "y")
	vKey := cfgString(w.Config, "value")
	xI, yI, vI := -1, -1, -1
	for i, col := range rec.Columns {
		if xKey != "" && col.Key == xKey {
			xI = i
		}
		if yKey != "" && col.Key == yKey {
			yI = i
		}
		if vKey != "" && col.Key == vKey {
			vI = i
		}
	}
	for i, col := range rec.Columns {
		if col.Type == "string" {
			if yI < 0 {
				yI = i
			} else if xI < 0 && i != yI {
				xI = i
			}
		} else if col.Type == "number" && vI < 0 {
			vI = i
		}
	}
	if xI < 0 || yI < 0 || vI < 0 {
		return drawTableWidget(c, t, w, body)
	}

	var xs, ys []string
	seenX, seenY := map[string]bool{}, map[string]bool{}
	grid := map[string]float64{}
	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, row := range rec.Rows {
		if max(xI, max(yI, vI)) >= len(row) {
			continue
		}
		xv, yv := asString(row[xI]), asString(row[yI])
		fv, ok := asFloat(row[vI])
		if !ok {
			continue
		}
		if !seenX[xv] {
			seenX[xv] = true
			xs = append(xs, xv)
		}
		if !seenY[yv] {
			seenY[yv] = true
			ys = append(ys, yv)
		}
		grid[yv+"\x00"+xv] = fv
		minV = min(minV, fv)
		maxV = max(maxV, fv)
	}
	if len(xs) == 0 || len(ys) == 0 {
		drawEmptyOrError(c, t, body, "No matrix cells", false)
		return "empty"
	}
	if lo, ok := cfgFloat(w.Config, "min"); ok {
		minV = lo
	}
	if hi, ok := cfgFloat(w.Config, "max"); ok {
		maxV = hi
	}
	span := max(1e-9, maxV-minV)

	lblW := min(105.0, body.W*0.26)
	hdrH := 18.0
	gx, gy := body.X+lblW+6, body.Y+hdrH
	gw, gh := max(40.0, body.W-lblW-6), max(30.0, body.H-hdrH)
	gap := 3.0
	cw := (gw - float64(len(xs)-1)*gap) / float64(len(xs))
	ch := (gh - float64(len(ys)-1)*gap) / float64(len(ys))

	xSt := TextStyle{Family: FontMono, Size: 9.2, Color: t.Muted, Align: AlignCenter}
	for ci, xv := range xs {
		c.DrawText(c.TruncateText(xv, cw, xSt), gx+float64(ci)*(cw+gap)+cw/2, body.Y+12, xSt)
	}
	ySt := TextStyle{Family: FontRegular, Size: 10.0, Color: t.Ink, Align: AlignLeft}
	for ri, yv := range ys {
		ry := gy + float64(ri)*(ch+gap)
		c.DrawText(c.TruncateText(yv, lblW, ySt), body.X, ry+ch/2+3.5, ySt)
		for ci, xv := range xs {
			cx := gx + float64(ci)*(cw+gap)
			fv, exists := grid[yv+"\x00"+xv]
			col := t.Surface2
			if exists {
				col = t.SampleRamp(w.Options.ColorRamp, clamp01((fv-minV)/span))
			}
			c.FillRoundedRect(cx, ry, cw, ch, 3.5, col)
			if exists && cw >= 32 && ch >= 16 {
				c.DrawText(FormatAxisTick(fv, w.Unit), cx+cw/2, ry+ch/2+3.5,
					TextStyle{Family: FontMono, Size: 9.0, Color: ContrastInk(col), Align: AlignCenter})
			}
		}
	}
	return "ready"
}

// drawGeoOrConnectionSummaryWidget renders a stylized coordinate/radar/graticule
// map when latitude/longitude fields exist (honoring options.mapStyle & mapShowLabels),
// and falls back to a clean regional bar projection otherwise.
func drawGeoOrConnectionSummaryWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	type geoPoint struct {
		lat, lon, val float64
		label, status string
	}
	var pts []geoPoint
	if rec := w.Data.Records; rec != nil && len(rec.Rows) > 0 {
		find := func(keys ...string) int {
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
		latI, lonI := find("latitude", "lat"), find("longitude", "lon", "lng")
		valI, lblI, stI := find("value"), find("label", "name", "region"), find("status")
		if latI >= 0 && lonI >= 0 {
			for _, row := range rec.Rows {
				if max(latI, lonI) >= len(row) {
					continue
				}
				lat, ok1 := asFloat(row[latI])
				lon, ok2 := asFloat(row[lonI])
				if !ok1 || !ok2 {
					continue
				}
				gp := geoPoint{lat: lat, lon: lon, val: 1}
				if valI >= 0 && valI < len(row) {
					if v, ok := asFloat(row[valI]); ok {
						gp.val = max(0.1, v)
					}
				}
				if lblI >= 0 && lblI < len(row) {
					gp.label = asString(row[lblI])
				}
				if stI >= 0 && stI < len(row) {
					gp.status = asString(row[stI])
				}
				pts = append(pts, gp)
			}
		}
	}

	if len(pts) > 0 {
		mapBox := Rect{X: body.X, Y: body.Y, W: body.W, H: body.H}
		c.FillRoundedRect(mapBox.X, mapBox.Y, mapBox.W, mapBox.H, 6, t.Empty)
		c.StrokeRoundedRect(mapBox.X, mapBox.Y, mapBox.W, mapBox.H, 6, 0.8, t.Border)
		c.PushClip(mapBox.X+1, mapBox.Y+1, mapBox.W-2, mapBox.H-2)
		defer c.PopClip()

		style := w.Options.MapStyle
		if style == "" {
			style = "editorial"
		}
		switch style {
		case "radar":
			cx, cy := mapBox.X+mapBox.W/2, mapBox.Y+mapBox.H/2
			maxR := min(mapBox.W, mapBox.H) * 0.46
			for _, frac := range []float64{0.33, 0.66, 1.0} {
				c.StrokeCircle(cx, cy, maxR*frac, 0.8, WithAlpha(t.StatusOK, 0.25))
			}
			c.DrawLine(mapBox.X, cy, mapBox.X+mapBox.W, cy, 0.7, WithAlpha(t.StatusOK, 0.22), "dashed")
			c.DrawLine(cx, mapBox.Y, cx, mapBox.Y+mapBox.H, 0.7, WithAlpha(t.StatusOK, 0.22), "dashed")
		case "minimal":
			// Subtle hairline equator/meridian only.
			c.DrawLine(mapBox.X, mapBox.Y+mapBox.H/2, mapBox.X+mapBox.W, mapBox.Y+mapBox.H/2, 0.6, WithAlpha(t.Border, 0.6), "dotted")
		default: // "editorial" or "topo"
			c.DrawDotGrid(mapBox, 16, WithAlpha(t.Border, 0.55))
			for _, f := range []float64{0.25, 0.5, 0.75} {
				c.DrawLine(mapBox.X, mapBox.Y+mapBox.H*f, mapBox.X+mapBox.W, mapBox.Y+mapBox.H*f, 0.6, WithAlpha(t.Grid, 0.7), "dashed")
				c.DrawLine(mapBox.X+mapBox.W*f, mapBox.Y, mapBox.X+mapBox.W*f, mapBox.Y+mapBox.H, 0.6, WithAlpha(t.Grid, 0.7), "dashed")
			}
		}

		// Equirectangular projection into mapBox.
		proj := func(lat, lon float64) Pt {
			x := mapBox.X + ((lon+180)/360)*mapBox.W
			y := mapBox.Y + ((90-lat)/180)*mapBox.H
			return Pt{X: x, Y: y}
		}
		maxV := 1.0
		for _, p := range pts {
			maxV = max(maxV, p.val)
		}
		// Curved great-circle arcs for connection-map.
		if w.Kind() == "connection-map" && len(pts) > 1 {
			hub := proj(pts[0].lat, pts[0].lon)
			for _, p := range pts[1:] {
				dst := proj(p.lat, p.lon)
				mx := (hub.X + dst.X) / 2
				my := min(hub.Y, dst.Y) - min(42.0, math.Hypot(dst.X-hub.X, dst.Y-hub.Y)*0.22)
				arcCol := WithAlpha(t.SeriesColor(0, w.Options.Palette), 0.65)
				if p.status != "" {
					sc, _, _ := t.StatusColors(p.status)
					arcCol = WithAlpha(sc, 0.7)
				}
				c.DrawCubicCurve(hub, Pt{mx, my}, Pt{mx, my}, dst, 1.4, arcCol, "solid")
			}
		}
		showLbls := w.Options.MapShowLabels == nil || *w.Options.MapShowLabels
		lblSt := TextStyle{Family: FontMedium, Size: 9.2, Color: t.Ink, Align: AlignLeft}
		for i, p := range pts {
			pt := proj(p.lat, p.lon)
			ratio := clamp01(p.val / maxV)
			r := 4.5 + 10.0*math.Sqrt(ratio)
			col := t.SampleRamp(w.Options.ColorRamp, ratio)
			if p.status != "" {
				col, _, _ = t.StatusColors(p.status)
			} else if w.Options.ColorRamp == "" {
				col = t.SeriesColor(i, w.Options.Palette)
			}
			c.FillCircle(pt.X, pt.Y, r*1.45, WithAlpha(col, 0.18))
			c.FillCircle(pt.X, pt.Y, r, WithAlpha(col, 0.62))
			c.StrokeCircle(pt.X, pt.Y, r, 1.3, col)
			if showLbls && p.label != "" && len(pts) <= 12 {
				st := lblSt
				lx := pt.X + r + 4
				if lx+68 > mapBox.X+mapBox.W {
					st.Align = AlignRight
					lx = pt.X - r - 4
				}
				c.DrawText(c.TruncateText(p.label, 84, st), lx, pt.Y+3, st)
			}
		}
		return "ready"
	}

	items := extractBarItems(t, w)
	if len(items) == 0 {
		drawEmptyOrError(c, t, body, "No geographic records", false)
		return "empty"
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].value > items[j].value })
	badge := "Regional summary"
	if w.Kind() == "connection-map" {
		badge = "Endpoint summary"
	}
	st := TextStyle{Family: FontRegular, Size: 9.5, Color: t.Muted, Align: AlignRight}
	c.DrawText(badge, body.X+body.W, body.Y+10, st)
	sub := Rect{X: body.X, Y: body.Y + 16, W: body.W, H: max(20.0, body.H-16)}
	maxV := 0.0
	for _, it := range items {
		maxV = max(maxV, math.Abs(it.value))
	}
	if maxV <= 0 {
		maxV = 1
	}
	drawHorizontalBars(c, t, w, sub, items, maxV, 4)
	return "ready"
}

func statusColorForValue(t Theme, w Widget, p Sample) color.NRGBA {
	if p.Missing {
		return t.StatusUnknown
	}
	if len(w.Options.Thresholds) > 0 {
		ths := append([]ThresholdBand(nil), w.Options.Thresholds...)
		sort.Slice(ths, func(i, j int) bool { return ths[i].Value < ths[j].Value })
		matched := ths[0]
		for _, th := range ths {
			if p.Value >= th.Value {
				matched = th
			}
		}
		if col, ok := ParseHexColor(matched.Color); ok {
			return col
		}
		if matched.Status != "" {
			mark, _, _ := t.StatusColors(matched.Status)
			return mark
		}
	}
	// Conventional uptime/status scalar fallback (1 = ok, 0.5 = warning, 0 = critical).
	switch {
	case p.Value <= 0:
		return t.StatusCritical
	case p.Value < 1:
		return t.StatusWarning
	default:
		return t.StatusOK
	}
}
