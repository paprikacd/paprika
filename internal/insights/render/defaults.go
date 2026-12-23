package render

import (
	_ "embed"
	"image/color"
	"strings"
)

// The console sets names and figures in Barlow Condensed (SIL Open Font License 1.1, fonts/OFL.txt).
//
//go:embed fonts/BarlowCondensed-Medium.ttf
var barlowCondensedMedium []byte

// How every chart is drawn when its author sets nothing. The React renderer keeps the same values in
// ui/packages/insights/src/chart-kit/defaults.ts and chart-kit/geometry.ts.
const (
	leadLineWidth  = 2.5  // the lead series: ink, heavier than the rest
	lineWidth      = 1.75 // every other series
	smallLineWidth = 1.75 // sparklines and small multiples
	markRadius     = 0.0  // bars, cells, cards and panels have square corners
	barGapShare    = 0.2  // the share of a slot left empty between two bars
	axisTextSize   = 12.0
	smallTextSize  = 11.0

	areaOpacity     = 0.14 // an area that carries its own reading
	washOpacity     = 0.07 // the quiet ground under a lone line
	manyWashOpacity = 0.08 // three or more overlapping areas
)

// leadSeries is the series drawn heavier: the one in the ink slot, otherwise the first.
func leadSeries(t Theme, w Widget, colors []color.NRGBA) int {
	ink := t.SeriesColor(0, w.Options.Palette)
	for i, col := range colors {
		if col == ink {
			return i
		}
	}
	return 0
}

// drawStatusMark draws a status as a shape as well as a colour, so it reads without the colour:
// a disc when all is well, a triangle for a warning, a diamond when it is critical, a ring otherwise.
func drawStatusMark(c *Canvas, t Theme, cx, cy float64, status string) {
	mark, _, _ := t.StatusColors(status)
	switch mark {
	case t.StatusOK:
		c.FillCircle(cx, cy, 3.2, mark)
	case t.StatusWarning:
		c.FillPolygon([]Pt{{cx, cy - 4.2}, {cx + 4.6, cy + 3.8}, {cx - 4.6, cy + 3.8}}, mark)
	case t.StatusCritical:
		c.FillPolygon([]Pt{{cx, cy - 4.6}, {cx + 4.6, cy}, {cx, cy + 4.6}, {cx - 4.6, cy}}, mark)
	default:
		c.StrokeCircle(cx, cy, 3.2, 1.4, mark)
	}
}

// statusCell is a status mark's ground and ink inside a filled cell: quiet green, amber, deep red.
// An authored colour keeps its own hex.
func (t *Theme) statusCell(mark color.NRGBA) (paint, ink color.NRGBA) {
	switch mark {
	case t.StatusOK:
		return t.CellOK, t.CellOKOn
	case t.StatusWarning:
		return t.CellWarning, t.CellWarningOn
	case t.StatusCritical:
		return t.CellCritical, t.CellCriticalOn
	case t.StatusUnknown:
		return t.Surface2, t.Muted
	default:
		return mark, ContrastInk(mark)
	}
}

// drawStatusCell fills one cell of a status history. A cell with no observation is hatched, never coloured.
func drawStatusCell(c *Canvas, t Theme, r Rect, mark color.NRGBA, missing bool) {
	if !missing {
		paint, _ := t.statusCell(mark)
		c.FillRect(r.X, r.Y, r.W, r.H, paint)
		return
	}
	c.PushClip(r.X, r.Y, r.W, r.H)
	defer c.PopClip()
	c.FillRect(r.X, r.Y, r.W, r.H, t.Surface2)
	for x := r.X - r.H; x < r.X+r.W; x += 5 {
		c.DrawLine(x, r.Y+r.H, x+r.H, r.Y, 1, t.Border, "solid")
	}
}

// readingUnit splits a formatted reading into its figure and its unit ("54.5 ms" -> "54.5", " ms").
func readingUnit(s string) (figure, unit string) {
	i := strings.LastIndexAny(s, "0123456789") + 1
	if i == 0 {
		return s, ""
	}
	return s[:i], s[i:]
}

// drawReading sets the figure large and its unit at half the size beside it.
func drawReading(c *Canvas, s string, x, y float64, style TextStyle, unitColor color.NRGBA) {
	figure, unit := readingUnit(s)
	c.DrawText(figure, x, y, style)
	x += c.MeasureText(figure, style) + 2
	style.Size, style.Color = style.Size*0.5, unitColor
	c.DrawText(strings.TrimSpace(unit), x, y, style)
}

func measureReading(c *Canvas, s string, style TextStyle) float64 {
	figure, unit := readingUnit(s)
	w := c.MeasureText(figure, style)
	if unit == "" {
		return w
	}
	style.Size *= 0.5
	return w + 2 + c.MeasureText(strings.TrimSpace(unit), style)
}

func sentenceCase(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return s
	}
	if s == "ok" {
		return "OK"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
