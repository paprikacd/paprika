package render

import (
	_ "embed"
	"fmt"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// worldLandPathRaw holds the Natural Earth 1:110m public-domain land polygons
// in 720x360 WGS84 equirectangular coordinates (x=(lon+180)*2, y=(90-lat)*2),
// identical to ui/packages/insights/src/plugins/world-land.ts.
//
//go:embed world_land.txt
var worldLandPathRaw string

type worldPolygon struct {
	pts                    []Pt
	minX, minY, maxX, maxY float64
}

var (
	worldLandOnce  sync.Once
	worldLandPolys []worldPolygon
)

func loadWorldLandPolygons() []worldPolygon {
	worldLandOnce.Do(func() {
		raw := strings.TrimSpace(worldLandPathRaw)
		if raw == "" {
			return
		}
		rings := strings.Split(raw, "Z")
		out := make([]worldPolygon, 0, len(rings))
		for _, seg := range rings {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			if seg[0] == 'M' || seg[0] == 'm' {
				seg = seg[1:]
			}
			tokens := strings.Split(seg, "L")
			if len(tokens) < 3 {
				continue
			}
			pts := make([]Pt, 0, len(tokens))
			minX, minY := math.Inf(1), math.Inf(1)
			maxX, maxY := math.Inf(-1), math.Inf(-1)
			for _, tok := range tokens {
				xs, ys, ok := strings.Cut(strings.TrimSpace(tok), ",")
				if !ok {
					continue
				}
				x, err1 := strconv.ParseFloat(xs, 64)
				y, err2 := strconv.ParseFloat(ys, 64)
				if err1 != nil || err2 != nil || math.IsNaN(x) || math.IsNaN(y) {
					continue
				}
				pts = append(pts, Pt{X: x, Y: y})
				minX = min(minX, x)
				minY = min(minY, y)
				maxX = max(maxX, x)
				maxY = max(maxY, y)
			}
			if len(pts) >= 3 {
				out = append(out, worldPolygon{
					pts:  pts,
					minX: minX,
					minY: minY,
					maxX: maxX,
					maxY: maxY,
				})
			}
		}
		worldLandPolys = out
	})
	return worldLandPolys
}

// mapRegionDef mirrors ui/packages/insights/src/map-regions.ts so native Go and
// browser SVG geographic widgets share exact regional viewports and grid steps.
type mapRegionDef struct {
	id       string
	label    string
	lonMin   float64
	lonMax   float64
	latMin   float64
	latMax   float64
	gridStep float64
}

var mapRegions = map[string]mapRegionDef{
	"global":        {id: "global", label: "Global", lonMin: -180, lonMax: 180, latMin: -90, latMax: 90, gridStep: 60},
	"north-america": {id: "north-america", label: "North America", lonMin: -168, lonMax: -52, latMin: 12, latMax: 72, gridStep: 20},
	"europe":        {id: "europe", label: "Europe", lonMin: -14, lonMax: 42, latMin: 34, latMax: 71, gridStep: 10},
	"asia-pacific":  {id: "asia-pacific", label: "Asia-Pacific", lonMin: 68, lonMax: 162, latMin: -14, latMax: 56, gridStep: 20},
	"south-america": {id: "south-america", label: "South America", lonMin: -86, lonMax: -32, latMin: -58, latMax: 15, gridStep: 15},
	"africa":        {id: "africa", label: "Africa", lonMin: -22, lonMax: 56, latMin: -38, latMax: 38, gridStep: 15},
	"oceania":       {id: "oceania", label: "Oceania", lonMin: 108, lonMax: 180, latMin: -48, latMax: 4, gridStep: 15},
	"us":            {id: "us", label: "United States", lonMin: -128, lonMax: -64, latMin: 22, latMax: 52, gridStep: 10},
	"ca":            {id: "ca", label: "Canada", lonMin: -142, lonMax: -52, latMin: 41, latMax: 72, gridStep: 15},
	"uk":            {id: "uk", label: "United Kingdom", lonMin: -11, lonMax: 4, latMin: 49, latMax: 61, gridStep: 5},
	"de":            {id: "de", label: "Germany & Central EU", lonMin: 2, lonMax: 18, latMin: 45, latMax: 56, gridStep: 4},
	"au":            {id: "au", label: "Australia", lonMin: 111, lonMax: 156, latMin: -45, latMax: -9, gridStep: 10},
	"jp":            {id: "jp", label: "Japan", lonMin: 127, lonMax: 148, latMin: 29, latMax: 46, gridStep: 5},
	"in":            {id: "in", label: "India", lonMin: 66, lonMax: 99, latMin: 6, latMax: 37, gridStep: 10},
	"br":            {id: "br", label: "Brazil", lonMin: -76, lonMax: -33, latMin: -35, latMax: 7, gridStep: 10},
}

func resolveMapRegion(id string) mapRegionDef {
	if def, ok := mapRegions[id]; ok {
		return def
	}
	return mapRegions["global"]
}

type mapProjection struct {
	region      mapRegionDef
	x0, y0      float64 // region origin in 720x360 world coordinates
	vpW, vpH    float64 // region dimensions in 720x360 world coordinates
	aspect      float64
	planeW      float64 // 720
	planeH      float64 // 720 / aspect
	frame       Rect    // outer rounded map container
	fit         Rect    // aspect-ratio-preserving fitted map plane inside frame
	showCoords  bool
	scaleToFitX float64
	scaleToFitY float64
}

func newMapProjection(frame Rect, regionID string, showCoords bool) mapProjection {
	reg := resolveMapRegion(regionID)
	x0 := (reg.lonMin + 180) * 2
	x1 := (reg.lonMax + 180) * 2
	y0 := (90 - reg.latMax) * 2
	y1 := (90 - reg.latMin) * 2
	vpW := max(1.0, x1-x0)
	vpH := max(1.0, y1-y0)
	aspect := vpW / vpH

	padL, padR, padT, padB := 4.0, 4.0, 4.0, 4.0
	if showCoords {
		padL = 28.0
		padB = 14.0
		padT = 6.0
		padR = 8.0
	}
	availW := max(24.0, frame.W-padL-padR)
	availH := max(24.0, frame.H-padT-padB)

	fitW := availW
	fitH := fitW / aspect
	if fitH > availH {
		fitH = availH
		fitW = fitH * aspect
	}
	fitX := frame.X + padL + (availW-fitW)/2
	fitY := frame.Y + padT + (availH-fitH)/2

	planeW := 720.0
	planeH := planeW / aspect

	return mapProjection{
		region:      reg,
		x0:          x0,
		y0:          y0,
		vpW:         vpW,
		vpH:         vpH,
		aspect:      aspect,
		planeW:      planeW,
		planeH:      planeH,
		frame:       frame,
		fit:         Rect{X: fitX, Y: fitY, W: fitW, H: fitH},
		showCoords:  showCoords,
		scaleToFitX: fitW / planeW,
		scaleToFitY: fitH / planeH,
	}
}

func (p mapProjection) projectNorm(lat, lon float64) (nx, ny float64, inside bool) {
	wx := (lon + 180) * 2
	wy := (90 - lat) * 2
	nx = (wx - p.x0) / p.vpW
	ny = (wy - p.y0) / p.vpH
	inside = nx >= -0.02 && nx <= 1.02 && ny >= -0.02 && ny <= 1.02
	return nx, ny, inside
}

func (p mapProjection) projectLatLon(lat, lon float64) (Pt, bool) {
	nx, ny, inside := p.projectNorm(lat, lon)
	return Pt{
		X: p.fit.X + nx*p.fit.W,
		Y: p.fit.Y + ny*p.fit.H,
	}, inside
}

func (p mapProjection) projectWorld(wx, wy float64) Pt {
	return Pt{
		X: p.fit.X + ((wx-p.x0)/p.vpW)*p.fit.W,
		Y: p.fit.Y + ((wy-p.y0)/p.vpH)*p.fit.H,
	}
}

func (p mapProjection) projectPlane(px, py float64) Pt {
	return Pt{
		X: p.fit.X + px*p.scaleToFitX,
		Y: p.fit.Y + py*p.scaleToFitY,
	}
}

func gridTicks(minV, maxV, step float64) []float64 {
	if step <= 0 {
		return nil
	}
	first := math.Ceil(minV/step) * step
	var out []float64
	for v := first; v <= maxV+1e-6; v += step {
		out = append(out, v)
	}
	return out
}

func formatLatTick(lat float64) string {
	if math.Abs(lat) < 0.01 {
		return "0°"
	}
	if lat > 0 {
		return fmt.Sprintf("%.0f°N", lat)
	}
	return fmt.Sprintf("%.0f°S", -lat)
}

func formatLonTick(lon float64) string {
	if math.Abs(lon) < 0.01 {
		return "0°"
	}
	if lon > 0 {
		return fmt.Sprintf("%.0f°E", lon)
	}
	return fmt.Sprintf("%.0f°W", -lon)
}

func mapStyleColors(t Theme, style string) (ocean, landFill, landStroke, gridCol color.NRGBA) {
	if t.Dark {
		switch style {
		case "radar":
			return mustHex("#081412"), mustHex("#102721"), WithAlpha(t.StatusOK, 0.34), WithAlpha(t.StatusOK, 0.18)
		case "topo":
			return mustHex("#0e131b"), mustHex("#1c2430"), mustHex("#344155"), WithAlpha(t.Grid, 0.78)
		case "minimal":
			return t.Empty, WithAlpha(t.Border, 0.45), WithAlpha(t.Muted, 0.28), WithAlpha(t.Border, 0.42)
		default: // editorial
			return mustHex("#0c1118"), mustHex("#1b2330"), mustHex("#2e3a4c"), WithAlpha(t.Grid, 0.65)
		}
	}
	switch style {
	case "radar":
		return mustHex("#f0f8f4"), mustHex("#d9eee3"), WithAlpha(t.StatusOK, 0.42), WithAlpha(t.StatusOK, 0.22)
	case "topo":
		return mustHex("#f4f6f9"), mustHex("#e3e8ef"), mustHex("#b4c0d0"), WithAlpha(t.Grid, 0.85)
	case "minimal":
		return t.Empty, mustHex("#eceff4"), mustHex("#cfd6e0"), WithAlpha(t.Border, 0.55)
	default: // editorial
		return mustHex("#f5f7fa"), mustHex("#e6ebf1"), mustHex("#c2cbd7"), WithAlpha(t.Grid, 0.72)
	}
}

// drawGeographicBase paints the fitted Natural Earth 1:110m map base layer
// (ocean, graticule/radar rings, land polygons + coastlines, coordinate ticks,
// and optional regional badge) and returns the active mapProjection.
func drawGeographicBase(c *Canvas, t Theme, w Widget, frame Rect, showGrid, showCoords bool) mapProjection {
	style := w.Options.MapStyle
	if style == "" {
		style = "editorial"
	}
	if style == "topo" {
		showGrid = true
	}
	proj := newMapProjection(frame, w.Options.MapRegion, showCoords)
	ocean, landFill, landStroke, gridCol := mapStyleColors(t, style)

	c.FillRoundedRect(frame.X, frame.Y, frame.W, frame.H, 6, ocean)
	c.StrokeRoundedRect(frame.X, frame.Y, frame.W, frame.H, 6, 0.8, t.Border)

	// Clip map geometry cleanly to the fitted projection plane.
	c.PushClip(proj.fit.X, proj.fit.Y, proj.fit.W, proj.fit.H)

	// Subtle dot grid under topo/editorial maps.
	if style == "topo" {
		c.DrawDotGrid(proj.fit, 14, WithAlpha(gridCol, 0.55))
	}

	// Graticule lines in WGS84 coordinates.
	step := proj.region.gridStep
	if style == "topo" {
		step = max(4.0, math.Floor(step/2))
	}
	if showGrid || style == "editorial" || style == "topo" {
		dash := "dashed"
		if style == "minimal" {
			dash = "dotted"
		}
		for _, lon := range gridTicks(proj.region.lonMin, proj.region.lonMax, step) {
			if lon <= proj.region.lonMin+0.1 || lon >= proj.region.lonMax-0.1 {
				continue
			}
			pt, _ := proj.projectLatLon(0, lon)
			c.DrawLine(pt.X, proj.fit.Y, pt.X, proj.fit.Y+proj.fit.H, 0.55, gridCol, dash)
		}
		for _, lat := range gridTicks(proj.region.latMin, proj.region.latMax, step) {
			if lat <= proj.region.latMin+0.1 || lat >= proj.region.latMax-0.1 {
				continue
			}
			pt, _ := proj.projectLatLon(lat, 0)
			lineCol := gridCol
			if math.Abs(lat) < 0.01 {
				lineCol = WithAlpha(t.Muted, 0.35)
			}
			c.DrawLine(proj.fit.X, pt.Y, proj.fit.X+proj.fit.W, pt.Y, 0.55, lineCol, dash)
		}
	} else if style == "minimal" {
		if proj.region.latMin < 0 && proj.region.latMax > 0 {
			eq, _ := proj.projectLatLon(0, 0)
			c.DrawLine(proj.fit.X, eq.Y, proj.fit.X+proj.fit.W, eq.Y, 0.55, gridCol, "dotted")
		}
	}

	// Natural Earth 1:110m landmass polygons intersecting the active regional viewport.
	vpMaxX := proj.x0 + proj.vpW
	vpMaxY := proj.y0 + proj.vpH
	polys := loadWorldLandPolygons()
	projected := make([][]Pt, 0, len(polys))
	for _, wp := range polys {
		if wp.maxX < proj.x0 || wp.minX > vpMaxX || wp.maxY < proj.y0 || wp.minY > vpMaxY {
			continue
		}
		ring := make([]Pt, len(wp.pts))
		for i, pt := range wp.pts {
			ring[i] = proj.projectWorld(pt.X, pt.Y)
		}
		projected = append(projected, ring)
	}
	c.FillMultiPolygon(projected, landFill, landStroke, 0.65)

	// Radar overlay rings and sweep crosshair sit softly above land outlines.
	if style == "radar" {
		cx := proj.fit.X + proj.fit.W/2
		cy := proj.fit.Y + proj.fit.H/2
		maxR := min(proj.fit.W, proj.fit.H) * 0.46
		for _, frac := range []float64{0.33, 0.66, 1.0} {
			c.StrokeCircle(cx, cy, maxR*frac, 0.75, WithAlpha(t.StatusOK, 0.24))
		}
		c.DrawLine(proj.fit.X, cy, proj.fit.X+proj.fit.W, cy, 0.65, WithAlpha(t.StatusOK, 0.2), "dashed")
		c.DrawLine(cx, proj.fit.Y, cx, proj.fit.Y+proj.fit.H, 0.65, WithAlpha(t.StatusOK, 0.2), "dashed")
	}

	c.PopClip()

	// Coordinate axis labels around the fitted viewport when requested.
	if showCoords {
		tickSt := TextStyle{Family: FontMono, Size: 7.5, Color: t.Muted, Align: AlignRight}
		for _, lat := range gridTicks(proj.region.latMin, proj.region.latMax, step) {
			pt, _ := proj.projectLatLon(lat, 0)
			if pt.Y >= proj.fit.Y+5 && pt.Y <= proj.fit.Y+proj.fit.H-3 {
				c.DrawText(formatLatTick(lat), proj.fit.X-3, pt.Y+2.5, tickSt)
			}
		}
		lonSt := TextStyle{Family: FontMono, Size: 7.5, Color: t.Muted, Align: AlignCenter}
		lastX := -1e9
		for _, lon := range gridTicks(proj.region.lonMin, proj.region.lonMax, step) {
			pt, _ := proj.projectLatLon(0, lon)
			if pt.X >= proj.fit.X+14 && pt.X <= proj.fit.X+proj.fit.W-14 && pt.X-lastX >= 34 {
				c.DrawText(formatLonTick(lon), pt.X, proj.fit.Y+proj.fit.H+10, lonSt)
				lastX = pt.X
			}
		}
	}

	// Quiet regional badge in top-left when zoomed into a sub-global viewport.
	if proj.region.id != "global" {
		pillSt := TextStyle{Family: FontMedium, Size: 8.5, Color: t.Muted, Align: AlignLeft}
		tw := c.MeasureText(proj.region.label, pillSt)
		px, py := frame.X+6, frame.Y+6
		c.FillRoundedRect(px, py, tw+10, 15, 3, WithAlpha(t.Surface, 0.88))
		c.StrokeRoundedRect(px, py, tw+10, 15, 3, 0.6, t.Border)
		c.DrawText(proj.region.label, px+5, py+10.5, pillSt)
	}

	return proj
}

func findRecordColumn(rec *RecordTable, cfg map[string]any, cfgKey string, fallbacks ...string) int {
	want := cfgString(cfg, cfgKey)
	if want != "" {
		for i, col := range rec.Columns {
			if col.Key == want {
				return i
			}
		}
	}
	for _, fb := range fallbacks {
		for i, col := range rec.Columns {
			if col.Key == fb {
				return i
			}
		}
	}
	return -1
}

// hexCellFor mirrors cellFor in ui/packages/insights/src/plugins/geo-heatmap-data.ts:
// pointy-top axial coordinates rounded in cube space so every position maps to
// one deterministic spatial hex bin.
func hexCellFor(x, y, radius float64) (key string, cx, cy float64) {
	q := (math.Sqrt(3)/3*x - y/3) / radius
	r := (2.0 / 3.0) * y / radius
	a := math.Round(q)
	b := math.Round(r)
	cc := math.Round(-q - r)
	da, db, dc := math.Abs(a-q), math.Abs(b-r), math.Abs(cc+q+r)
	if da > db && da > dc {
		a = -b - cc
	} else if db > dc {
		b = -a - cc
	}
	key = fmt.Sprintf("%d,%d", int(a), int(b))
	cx = radius * math.Sqrt(3) * (a + b/2)
	cy = radius * 1.5 * b
	return key, cx, cy
}

func pointyHexVertices(cx, cy, r float64) []Pt {
	pts := make([]Pt, 6)
	for i := 0; i < 6; i++ {
		angle := math.Pi / 180.0 * float64(60*i-30)
		pts[i] = Pt{
			X: cx + r*math.Cos(angle),
			Y: cy + r*math.Sin(angle),
		}
	}
	return pts
}

func rectsOverlap(a, b Rect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

// drawConnectionMapWidget is the dedicated FidelityFull native Go painter for the
// connection-map plugin. It plots supplied WGS84 locations over the embedded
// Natural Earth 1:110m landmass outline with regional viewports, map styles,
// proportional square-root marker scaling, density halos, threshold/status colors,
// collision-avoiding labels, and omitted/invalid coordinate disclosures.
func drawConnectionMapWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	rec := w.Data.Records
	if rec == nil || len(rec.Rows) == 0 {
		drawEmptyOrError(c, t, body, "No geographic records", false)
		return "empty"
	}

	latI := findRecordColumn(rec, w.Config, "latitude", "latitude", "lat")
	lonI := findRecordColumn(rec, w.Config, "longitude", "longitude", "lon", "lng")
	if latI < 0 || lonI < 0 {
		return drawRegionalBarFallback(c, t, w, body, "Endpoint summary")
	}

	lblI := findRecordColumn(rec, w.Config, "label", "label", "name", "location", "region")
	valI := findRecordColumn(rec, w.Config, "value", "value")
	stI := findRecordColumn(rec, w.Config, "status", "status")
	maxPts := 120
	if v, ok := cfgFloat(w.Config, "maxPoints"); ok {
		maxPts = clampMapInt(int(v), 1, 500)
	}
	display := cfgString(w.Config, "display")
	if display == "" {
		display = "markers"
	}
	density := display == "density"
	showGrid, _ := cfgBool(w.Config, "showGrid")
	showCoords, _ := cfgBool(w.Config, "showCoordinates")

	type mapLoc struct {
		lat, lon float64
		val      float64
		hasVal   bool
		label    string
		status   string
	}
	var valid []mapLoc
	invalid := 0
	for _, row := range rec.Rows {
		if max(latI, lonI) >= len(row) {
			invalid++
			continue
		}
		lat, ok1 := asFloat(row[latI])
		lon, ok2 := asFloat(row[lonI])
		if !ok1 || !ok2 || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			invalid++
			continue
		}
		loc := mapLoc{lat: lat, lon: lon}
		if lblI >= 0 && lblI < len(row) {
			loc.label = asString(row[lblI])
		}
		if loc.label == "" {
			loc.label = fmt.Sprintf("%.2f°, %.2f°", lat, lon)
		}
		if valI >= 0 && valI < len(row) {
			if v, ok := asFloat(row[valI]); ok {
				loc.val = v
				loc.hasVal = true
			}
		}
		if stI >= 0 && stI < len(row) {
			loc.status = asString(row[stI])
		}
		valid = append(valid, loc)
	}

	omitted := 0
	if len(valid) > maxPts {
		omitted = len(valid) - maxPts
		valid = valid[:maxPts]
	}

	// Reserve a quiet 16px footer strip when thresholds, region filter, or disclosures exist.
	hasLegend := valI >= 0 && len(w.Options.Thresholds) > 0 && (w.Options.ShowLegend == nil || *w.Options.ShowLegend)
	footerH := 0.0
	if hasLegend || invalid > 0 || omitted > 0 || (w.Options.MapRegion != "" && w.Options.MapRegion != "global") {
		footerH = 16.0
	}
	mapFrame := Rect{X: body.X, Y: body.Y, W: body.W, H: max(40.0, body.H-footerH)}
	proj := drawGeographicBase(c, t, w, mapFrame, showGrid, showCoords)

	type projectedLoc struct {
		loc mapLoc
		pt  Pt
	}
	var visible []projectedLoc
	outsideRegion := 0
	maxAbs := 0.0
	for _, loc := range valid {
		pt, inside := proj.projectLatLon(loc.lat, loc.lon)
		if !inside {
			outsideRegion++
			continue
		}
		visible = append(visible, projectedLoc{loc: loc, pt: pt})
		if loc.hasVal {
			maxAbs = max(maxAbs, math.Abs(loc.val))
		}
	}
	if maxAbs <= 0 {
		maxAbs = 1
	}

	c.PushClip(proj.fit.X, proj.fit.Y, proj.fit.W, proj.fit.H)
	defaultCol := t.SeriesColor(2, w.Options.Palette)
	if w.Color != "" {
		if parsed, ok := ParseHexColor(w.Color); ok {
			defaultCol = parsed
		}
	} else if w.Options.Palette != "" {
		defaultCol = t.SeriesColor(0, w.Options.Palette)
	}

	// Draw markers sorted smallest-to-largest so highest-magnitude locations remain prominent.
	sort.SliceStable(visible, func(i, j int) bool {
		return math.Abs(visible[i].loc.val) < math.Abs(visible[j].loc.val)
	})

	showLbls := w.Options.MapShowLabels == nil || *w.Options.MapShowLabels
	lblSt := TextStyle{Family: FontMedium, Size: 8.8, Color: t.Ink, Align: AlignLeft}
	var placedLabels []Rect
	labelBudget := 12

	for i, item := range visible {
		loc := item.loc
		pt := item.pt
		ratio := 0.0
		if loc.hasVal {
			ratio = clamp01(math.Abs(loc.val) / maxAbs)
		}

		// Radius matches React proportional area mapping: sqrt(|v|/max).
		var r float64
		if !loc.hasVal {
			if density {
				r = 2.6
			} else {
				r = 4.4
			}
		} else if density {
			r = 2.2 + math.Sqrt(ratio)*3.2
		} else {
			r = 4.4 + math.Sqrt(ratio)*6.8
		}

		col := defaultCol
		if valI >= 0 && !loc.hasVal {
			col = t.StatusUnknown
		} else if loc.hasVal && len(w.Options.Thresholds) > 0 {
			col = statusColorForValue(t, w, Sample{Value: loc.val})
		} else if loc.status != "" && w.Options.Palette == "" {
			col, _, _ = t.StatusColors(loc.status)
		} else if w.Options.ColorRamp != "" && loc.hasVal {
			col = t.SampleRamp(w.Options.ColorRamp, ratio)
		} else if density {
			col = t.SampleRamp(w.Options.ColorRamp, ratio)
		} else if loc.status != "" {
			col, _, _ = t.StatusColors(loc.status)
		} else if w.Options.Palette != "" && len(visible) <= 12 {
			col = t.SeriesColor(i, w.Options.Palette)
		}

		if density {
			c.FillCircle(pt.X, pt.Y, r*2.6, WithAlpha(col, 0.14))
			c.FillCircle(pt.X, pt.Y, r*1.6, WithAlpha(col, 0.28))
			c.FillCircle(pt.X, pt.Y, r, WithAlpha(col, 0.85))
		} else {
			c.FillCircle(pt.X, pt.Y, r*1.5, WithAlpha(col, 0.18))
			c.FillCircle(pt.X, pt.Y, r, WithAlpha(col, 0.72))
			c.StrokeCircle(pt.X, pt.Y, r, 1.2, col)
		}
	}

	// Render non-overlapping labels on top (prioritizing highest-value locations first),
	// trying right, left, and above placements so labels avoid both other labels and marker circles.
	if showLbls && !density && len(visible) > 0 {
		markerBoxes := make([]Rect, len(visible))
		for i, item := range visible {
			ratio := 0.0
			if item.loc.hasVal {
				ratio = clamp01(math.Abs(item.loc.val) / maxAbs)
			}
			mr := 4.4 + math.Sqrt(ratio)*6.8
			markerBoxes[i] = Rect{X: item.pt.X - mr - 1, Y: item.pt.Y - mr - 1, W: (mr + 1) * 2, H: (mr + 1) * 2}
		}
		for idx := len(visible) - 1; idx >= 0 && len(placedLabels) < labelBudget; idx-- {
			item := visible[idx]
			if item.loc.label == "" {
				continue
			}
			ratio := 0.0
			if item.loc.hasVal {
				ratio = clamp01(math.Abs(item.loc.val) / maxAbs)
			}
			r := 4.4 + math.Sqrt(ratio)*6.8
			txt := c.TruncateText(item.loc.label, 84, lblSt)
			tw := c.MeasureText(txt, lblSt)
			type candidate struct {
				lx, ly float64
				align  TextAlign
				box    Rect
			}
			cands := []candidate{
				{
					lx: item.pt.X + r + 4, ly: item.pt.Y + 3, align: AlignLeft,
					box: Rect{X: item.pt.X + r + 3, Y: item.pt.Y - 6, W: tw + 2, H: 12},
				},
				{
					lx: item.pt.X - r - 4, ly: item.pt.Y + 3, align: AlignRight,
					box: Rect{X: item.pt.X - r - tw - 5, Y: item.pt.Y - 6, W: tw + 2, H: 12},
				},
				{
					lx: item.pt.X, ly: item.pt.Y - r - 4, align: AlignCenter,
					box: Rect{X: item.pt.X - tw/2 - 1, Y: item.pt.Y - r - 13, W: tw + 2, H: 12},
				},
			}
			for _, cand := range cands {
				b := cand.box
				if b.X < proj.fit.X || b.X+b.W > proj.fit.X+proj.fit.W || b.Y < proj.fit.Y || b.Y+b.H > proj.fit.Y+proj.fit.H {
					continue
				}
				collides := false
				for _, prev := range placedLabels {
					if rectsOverlap(b, prev) {
						collides = true
						break
					}
				}
				if !collides {
					for j, mb := range markerBoxes {
						if j == idx {
							continue
						}
						if rectsOverlap(b, mb) {
							collides = true
							break
						}
					}
				}
				if collides {
					continue
				}
				st := lblSt
				st.Align = cand.align
				placedLabels = append(placedLabels, b)
				c.FillRoundedRect(b.X-1, b.Y, b.W+2, b.H, 2.5, WithAlpha(t.Surface, 0.78))
				c.DrawText(txt, cand.lx, cand.ly, st)
				break
			}
		}
	}
	c.PopClip()

	// Footer strip: threshold swatches + honest counts disclosure.
	if footerH > 0 {
		fy := mapFrame.Y + mapFrame.H + 12
		curX := body.X
		if hasLegend {
			legSt := TextStyle{Family: FontRegular, Size: 8.5, Color: t.Muted, Align: AlignLeft}
			for _, th := range w.Options.Thresholds {
				col := t.StatusUnknown
				if th.Color != "" {
					if parsed, ok := ParseHexColor(th.Color); ok {
						col = parsed
					}
				} else if th.Status != "" {
					col, _, _ = t.StatusColors(th.Status)
				}
				lbl := th.Label
				if lbl == "" {
					lbl = "≥ " + FormatValue(th.Value, w.Unit, w.Options.Decimals)
				}
				tw := c.MeasureText(lbl, legSt)
				if curX+12+tw > body.X+body.W*0.65 {
					break
				}
				c.FillCircle(curX+3.5, fy-3, 3, col)
				c.DrawText(lbl, curX+9, fy, legSt)
				curX += 16 + tw
			}
		}
		var notes []string
		notes = append(notes, fmt.Sprintf("%d shown", len(visible)))
		if outsideRegion > 0 {
			notes = append(notes, fmt.Sprintf("%d outside %s", outsideRegion, proj.region.label))
		}
		if omitted > 0 {
			notes = append(notes, fmt.Sprintf("%d omitted", omitted))
		}
		if invalid > 0 {
			notes = append(notes, fmt.Sprintf("%d unlocated", invalid))
		}
		noteSt := TextStyle{Family: FontRegular, Size: 8.5, Color: t.Muted, Align: AlignRight}
		c.DrawText(strings.Join(notes, " · "), body.X+body.W, fy, noteSt)
	}

	if len(valid) == 0 {
		drawEmptyOrError(c, t, mapFrame, "No valid coordinates", false)
		return "empty"
	}
	return "ready"
}

// drawGeoHeatmapWidget is the dedicated FidelityFull native Go painter for the
// geo-heatmap plugin. In map mode it projects coordinates onto the Natural Earth
// 1:110m regional viewport and aggregates them into exact cube-rounded axial
// pointy-top hexagons; in grid mode it draws a bounded record honeycomb.
func drawGeoHeatmapWidget(c *Canvas, t Theme, w Widget, body Rect) string {
	rec := w.Data.Records
	if rec == nil || len(rec.Rows) == 0 {
		drawEmptyOrError(c, t, body, "No geographic records", false)
		return "empty"
	}

	mode := cfgString(w.Config, "mode")
	if mode == "" {
		mode = "map"
	}
	agg := cfgString(w.Config, "aggregation")
	if agg == "" {
		agg = "count"
	}
	radius := 18.0
	if v, ok := cfgFloat(w.Config, "radius"); ok {
		radius = clampFloat(v, 8, 36)
	}
	gridCols := 20
	if v, ok := cfgFloat(w.Config, "gridColumns"); ok {
		gridCols = clampMapInt(int(v), 8, 48)
	}
	maxRecs := 200
	if v, ok := cfgFloat(w.Config, "maxRecords"); ok {
		maxRecs = clampMapInt(int(v), 1, 500)
	}

	lblI := findRecordColumn(rec, w.Config, "label", "label", "name", "region")
	valI := findRecordColumn(rec, w.Config, "value", "value")
	latI := -1
	lonI := -1
	if mode == "map" {
		latI = findRecordColumn(rec, w.Config, "latitude", "latitude", "lat")
		lonI = findRecordColumn(rec, w.Config, "longitude", "longitude", "lon", "lng")
		if latI < 0 || lonI < 0 {
			return drawRegionalBarFallback(c, t, w, body, "Regional summary")
		}
	}

	rows := rec.Rows
	omitted := 0
	if len(rows) > maxRecs {
		omitted = len(rows) - maxRecs
		rows = rows[:maxRecs]
	}

	legendH := 20.0
	plotFrame := Rect{X: body.X, Y: body.Y, W: body.W, H: max(40.0, body.H-legendH)}

	type hexBin struct {
		key     string
		px, py  float64 // plane coordinates
		count   int
		sum     float64
		missing int
		val     float64
		hasVal  bool
		label   string
	}

	binsMap := map[string]*hexBin{}
	var binOrder []string
	invalid := 0
	outsideRegion := 0

	var proj mapProjection
	var hexRadiusScreen float64

	if mode == "map" {
		proj = drawGeographicBase(c, t, w, plotFrame, false, false)
		for _, row := range rows {
			if max(latI, lonI) >= len(row) {
				invalid++
				continue
			}
			lat, ok1 := asFloat(row[latI])
			lon, ok2 := asFloat(row[lonI])
			if !ok1 || !ok2 || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
				invalid++
				continue
			}
			nx, ny, inside := proj.projectNorm(lat, lon)
			if !inside {
				outsideRegion++
				continue
			}
			key, hx, hy := hexCellFor(nx*proj.planeW, ny*proj.planeH, radius)
			b, ok := binsMap[key]
			if !ok {
				b = &hexBin{key: key, px: hx, py: hy}
				binsMap[key] = b
				binOrder = append(binOrder, key)
			}
			b.count++
			if b.count == 1 && lblI >= 0 && lblI < len(row) {
				b.label = asString(row[lblI])
			}
			if valI >= 0 && valI < len(row) {
				if v, ok := asFloat(row[valI]); ok {
					b.sum += v
				} else {
					b.missing++
				}
			} else if valI >= 0 {
				b.missing++
			}
		}
		hexRadiusScreen = radius * min(proj.scaleToFitX, proj.scaleToFitY) * 0.94
	} else {
		// Record honeycomb grid mode (1 hexagon per record).
		c.FillRoundedRect(plotFrame.X, plotFrame.Y, plotFrame.W, plotFrame.H, 6, t.Empty)
		c.StrokeRoundedRect(plotFrame.X, plotFrame.Y, plotFrame.W, plotFrame.H, 6, 0.8, t.Border)
		nRows := int(math.Ceil(float64(len(rows)) / float64(gridCols)))
		if nRows < 1 {
			nRows = 1
		}
		innerPad := 8.0
		availW := max(20.0, plotFrame.W-innerPad*2)
		availH := max(20.0, plotFrame.H-innerPad*2)
		// Width of gridCols hexes with 0.5-column stagger = (gridCols + 0.5) * sqrt(3) * r
		rByW := availW / ((float64(gridCols) + 0.5) * math.Sqrt(3))
		// Height of nRows hexes = (1.5*(nRows-1) + 2) * r
		rByH := availH / (1.5*float64(nRows-1) + 2.0)
		hexRadiusScreen = max(3.5, min(rByW, rByH)*0.94)
		stepX := math.Sqrt(3) * (hexRadiusScreen / 0.94)
		stepY := 1.5 * (hexRadiusScreen / 0.94)
		gridW := (float64(min(len(rows), gridCols)) + 0.5) * stepX
		gridH := float64(nRows-1)*stepY + 2*(hexRadiusScreen/0.94)
		originX := plotFrame.X + (plotFrame.W-gridW)/2 + stepX/2
		originY := plotFrame.Y + (plotFrame.H-gridH)/2 + (hexRadiusScreen / 0.94)

		for idx, row := range rows {
			ri := idx / gridCols
			ci := idx % gridCols
			stagger := 0.0
			if ri%2 == 1 {
				stagger = stepX / 2
			}
			cx := originX + float64(ci)*stepX + stagger
			cy := originY + float64(ri)*stepY
			key := strconv.Itoa(idx)
			b := &hexBin{key: key, px: cx, py: cy, count: 1}
			if lblI >= 0 && lblI < len(row) {
				b.label = asString(row[lblI])
			}
			if valI >= 0 && valI < len(row) {
				if v, ok := asFloat(row[valI]); ok {
					b.sum = v
				} else {
					b.missing = 1
				}
			} else if valI >= 0 {
				b.missing = 1
			}
			binsMap[key] = b
			binOrder = append(binOrder, key)
		}
	}

	// Finalize aggregated values cleanly (partial missing sum/mean stays unknown).
	minV, maxV := math.Inf(1), math.Inf(-1)
	hasFinite := false
	for _, k := range binOrder {
		b := binsMap[k]
		switch agg {
		case "sum":
			if valI >= 0 && b.missing == 0 && b.count > 0 {
				b.val = b.sum
				b.hasVal = true
			}
		case "mean":
			if valI >= 0 && b.missing == 0 && b.count > 0 {
				b.val = b.sum / float64(b.count)
				b.hasVal = true
			}
		default: // count (or grid mode value if provided)
			if mode == "grid" && valI >= 0 {
				if b.missing == 0 {
					b.val = b.sum
					b.hasVal = true
				}
			} else {
				b.val = float64(b.count)
				b.hasVal = true
			}
		}
		if b.hasVal {
			minV = min(minV, b.val)
			maxV = max(maxV, b.val)
			hasFinite = true
		}
	}

	if len(binOrder) == 0 {
		drawEmptyOrError(c, t, plotFrame, "No mappable hex bins", false)
		return "empty"
	}

	if mode == "map" {
		c.PushClip(proj.fit.X, proj.fit.Y, proj.fit.W, proj.fit.H)
	} else {
		c.PushClip(plotFrame.X+1, plotFrame.Y+1, plotFrame.W-2, plotFrame.H-2)
	}

	showLbls := w.Options.MapShowLabels == nil || *w.Options.MapShowLabels
	strokeCol := WithAlpha(t.Surface, 0.85)
	if t.Dark {
		strokeCol = WithAlpha(mustHex("#0b0f16"), 0.8)
	}
	for _, k := range binOrder {
		b := binsMap[k]
		var center Pt
		if mode == "map" {
			center = proj.projectPlane(b.px, b.py)
		} else {
			center = Pt{X: b.px, Y: b.py}
		}
		var fillCol color.NRGBA
		if !b.hasVal {
			fillCol = WithAlpha(t.StatusUnknown, 0.55)
		} else {
			ratio := 0.5
			if hasFinite && maxV > minV {
				ratio = clamp01((b.val - minV) / (maxV - minV))
			} else if hasFinite {
				ratio = 0.82
			}
			fillCol = WithAlpha(t.SampleRamp(w.Options.ColorRamp, ratio), 0.86)
		}
		verts := pointyHexVertices(center.X, center.Y, max(3.0, hexRadiusScreen))
		c.FillPolygon(verts, fillCol)
		c.StrokePolygon(verts, 0.85, strokeCol)

		// Centered compact value label inside hexes large enough to read cleanly.
		if showLbls && hexRadiusScreen >= 10.5 && b.hasVal {
			lbl := FormatValue(b.val, "", w.Options.Decimals)
			if agg == "count" && mode == "map" {
				lbl = strconv.Itoa(b.count)
			}
			ink := ContrastInk(fillCol)
			st := TextStyle{Family: FontMono, Size: min(9.0, hexRadiusScreen*0.58), Color: ink, Align: AlignCenter}
			if c.MeasureText(lbl, st) <= hexRadiusScreen*1.55 {
				c.DrawText(lbl, center.X, center.Y+st.Size*0.35, st)
			}
		}
	}
	c.PopClip()

	// Color ramp scale bar + summary notes footer.
	fy := plotFrame.Y + plotFrame.H + 5
	unit := w.Unit
	if agg == "count" && mode == "map" && valI < 0 {
		unit = ""
	}
	if hasFinite {
		barX := body.X
		barW := min(112.0, body.W*0.32)
		barH := 7.0
		steps := 16
		segW := barW / float64(steps)
		for i := 0; i < steps; i++ {
			r := float64(i) / float64(steps-1)
			c.FillRect(barX+float64(i)*segW, fy+2, segW+0.5, barH, t.SampleRamp(w.Options.ColorRamp, r))
		}
		c.StrokeRoundedRect(barX, fy+2, barW, barH, 2, 0.6, t.Border)
		lblSt := TextStyle{Family: FontMono, Size: 8.2, Color: t.Muted, Align: AlignLeft}
		rangeTxt := fmt.Sprintf("%s – %s", FormatValue(minV, unit, w.Options.Decimals), FormatValue(maxV, unit, w.Options.Decimals))
		c.DrawText(rangeTxt, barX+barW+6, fy+8.5, lblSt)
	}

	var notes []string
	if mode == "map" {
		notes = append(notes, fmt.Sprintf("%d bins (%s)", len(binOrder), agg))
	} else {
		notes = append(notes, fmt.Sprintf("%d cells", len(binOrder)))
	}
	if outsideRegion > 0 {
		notes = append(notes, fmt.Sprintf("%d outside %s", outsideRegion, proj.region.label))
	}
	if omitted > 0 {
		notes = append(notes, fmt.Sprintf("%d omitted", omitted))
	}
	if invalid > 0 {
		notes = append(notes, fmt.Sprintf("%d unlocated", invalid))
	}
	noteSt := TextStyle{Family: FontRegular, Size: 8.5, Color: t.Muted, Align: AlignRight}
	c.DrawText(strings.Join(notes, " · "), body.X+body.W, fy+8.5, noteSt)

	return "ready"
}

func drawRegionalBarFallback(c *Canvas, t Theme, w Widget, body Rect, badge string) string {
	items := extractBarItems(t, w)
	if len(items) == 0 {
		drawEmptyOrError(c, t, body, "No geographic records", false)
		return "empty"
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].value > items[j].value })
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

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampMapInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
