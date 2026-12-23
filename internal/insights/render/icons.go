package render

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// FillHorizontalGradientRoundedRect fills a rounded rectangle with a smooth horizontal
// linear gradient from leftCol to rightCol (used for accent stat cards and gradient gauges).
func (c *Canvas) FillHorizontalGradientRoundedRect(x, y, w, h, radius float64, leftCol, rightCol color.NRGBA) {
	if w <= 0 || h <= 0 || (leftCol.A == 0 && rightCol.A == 0) {
		return
	}
	c.drawn++
	r := clampRadius(radius, w, h)
	if c.svg {
		c.gradID++
		gid := fmt.Sprintf("hg%d", c.gradID)
		fmt.Fprintf(&c.svgDef, `<linearGradient id="%s" x1="0%%" y1="0%%" x2="100%%" y2="15%%"><stop offset="0%%" stop-color="#%02x%02x%02x" stop-opacity="%.3f"/><stop offset="100%%" stop-color="#%02x%02x%02x" stop-opacity="%.3f"/></linearGradient>`,
			gid,
			leftCol.R, leftCol.G, leftCol.B, float64(leftCol.A)/255.0,
			rightCol.R, rightCol.G, rightCol.B, float64(rightCol.A)/255.0)
		fmt.Fprintf(&c.svgOut, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" ry="%.2f" fill="url(#%s)"/>`,
			x, y, w, h, r, r, gid)
		return
	}
	bounds := c.pixelBounds(x-1, y-1, x+w+1, y+h+1)
	if bounds.Empty() {
		return
	}
	c.ras.Reset(bounds.Dx(), bounds.Dy())
	ox, oy := float32(bounds.Min.X), float32(bounds.Min.Y)
	addRoundedRectPath(c.ras, x*c.scale-float64(ox), y*c.scale-float64(oy), w*c.scale, h*c.scale, r*c.scale, false)
	alpha := c.scratchAlpha(bounds.Dx(), bounds.Dy())
	c.ras.Draw(alpha, alpha.Bounds(), image.Opaque, image.Point{})
	compositeHorizontalGradient(c.img, bounds, alpha, x*c.scale, (x+w)*c.scale, leftCol, rightCol)
}

func compositeHorizontalGradient(dst *image.RGBA, bounds image.Rectangle, mask *image.Alpha, x0, x1 float64, leftCol, rightCol color.NRGBA) {
	w, h := bounds.Dx(), bounds.Dy()
	span := x1 - x0
	var stackCols [512]color.NRGBA
	cols := stackCols[:0]
	if w > len(stackCols) {
		cols = make([]color.NRGBA, 0, w)
	}
	for dx := range w {
		t := 0.0
		if span > 0 {
			t = (float64(bounds.Min.X+dx) - x0) / span
		}
		cols = append(cols, LerpColor(leftCol, rightCol, t))
	}
	for dy := range h {
		mRow := mask.Pix[dy*mask.Stride : dy*mask.Stride+w]
		dOff := dst.PixOffset(bounds.Min.X, bounds.Min.Y+dy)
		blendLUTRowOver(dst.Pix[dOff:dOff+w*4], mRow, cols)
	}
}

func blendLUTRowOver(dstRow, maskRow []byte, cols []color.NRGBA) {
	for x, ma8 := range maskRow {
		if ma8 == 0 {
			continue
		}
		col := cols[x]
		if col.A == 0 {
			continue
		}
		effA := (uint32(col.A) * 0x101 * uint32(ma8) * 0x101) / 0xffff
		if effA == 0 {
			continue
		}
		i := x * 4
		invA := 0xffff - effA
		dstRow[i+0] = blendChannelOver(uint32(col.R)*0x101, dstRow[i+0], effA, invA)
		dstRow[i+1] = blendChannelOver(uint32(col.G)*0x101, dstRow[i+1], effA, invA)
		dstRow[i+2] = blendChannelOver(uint32(col.B)*0x101, dstRow[i+2], effA, invA)
		dstRow[i+3] = blendAlphaOver(dstRow[i+3], effA, invA)
	}
}

// DrawCubicCurve strokes a smooth cubic Bezier curve between p0 and p3 with controls p1, p2.
func (c *Canvas) DrawCubicCurve(p0, p1, p2, p3 Pt, strokeW float64, col color.NRGBA, dashStyle string) {
	const steps = 18
	pts := make([]Pt, steps+1)
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		u := 1 - t
		pts[i] = Pt{
			X: u*u*u*p0.X + 3*u*u*t*p1.X + 3*u*t*t*p2.X + t*t*t*p3.X,
			Y: u*u*u*p0.Y + 3*u*u*t*p1.Y + 3*u*t*t*p2.Y + t*t*t*p3.Y,
		}
	}
	c.DrawPolyline(pts, strokeW, col, dashStyle, false)
}

// DrawArrowHead draws a sharp filled triangular arrowhead pointing along angle (radians).
func (c *Canvas) DrawArrowHead(tipX, tipY, angle, size float64, col color.NRGBA) {
	back := angle + math.Pi
	spread := 0.44
	p1 := Pt{X: tipX + size*math.Cos(back-spread), Y: tipY + size*math.Sin(back-spread)}
	p2 := Pt{X: tipX + size*math.Cos(back+spread), Y: tipY + size*math.Sin(back+spread)}
	c.FillPolygon([]Pt{{X: tipX, Y: tipY}, p1, p2}, col)
}

// DrawDotGrid draws a subtle editorial dot-grid pattern inside r (used on topology and map canvases).
func (c *Canvas) DrawDotGrid(r Rect, spacing float64, col color.NRGBA) {
	if spacing < 8 {
		spacing = 12
	}
	for y := r.Y + spacing/2; y < r.Y+r.H-4; y += spacing {
		for x := r.X + spacing/2; x < r.X+r.W-4; x += spacing {
			c.FillCircle(x, y, 0.9, col)
		}
	}
}

// DrawVectorIcon draws crisp pure-vector UI icons matching Paprika's statIcon and
// operational trace/list iconography ("activity", "shield", "target", "network",
// "arrow-up", "arrow-down", "pie", "alert", "check", "clock", "database", "server", "globe").
func DrawVectorIcon(c *Canvas, name string, cx, cy, size float64, col color.NRGBA) {
	s := size / 2
	sw := max(1.1, size*0.115)
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "activity", "pulse":
		c.DrawPolyline([]Pt{
			{cx - s*0.95, cy},
			{cx - s*0.42, cy},
			{cx - s*0.18, cy - s*0.72},
			{cx + s*0.16, cy + s*0.68},
			{cx + s*0.42, cy},
			{cx + s*0.95, cy},
		}, sw, col, "solid", false)
	case "shield":
		c.DrawPolyline([]Pt{
			{cx, cy - s*0.85},
			{cx + s*0.72, cy - s*0.52},
			{cx + s*0.66, cy + s*0.15},
			{cx, cy + s*0.85},
			{cx - s*0.66, cy + s*0.15},
			{cx - s*0.72, cy - s*0.52},
			{cx, cy - s*0.85},
		}, sw, col, "solid", false)
	case "target":
		c.StrokeCircle(cx, cy, s*0.82, sw, col)
		c.StrokeCircle(cx, cy, s*0.44, sw*0.85, col)
		c.FillCircle(cx, cy, max(1.2, s*0.16), col)
	case "network":
		top := Pt{cx, cy - s*0.68}
		bl := Pt{cx - s*0.68, cy + s*0.58}
		br := Pt{cx + s*0.68, cy + s*0.58}
		c.DrawLine(top.X, top.Y, bl.X, bl.Y, sw*0.9, col, "solid")
		c.DrawLine(top.X, top.Y, br.X, br.Y, sw*0.9, col, "solid")
		c.DrawLine(bl.X, bl.Y, br.X, br.Y, sw*0.9, col, "solid")
		r := max(1.6, s*0.22)
		c.FillCircle(top.X, top.Y, r, col)
		c.FillCircle(bl.X, bl.Y, r, col)
		c.FillCircle(br.X, br.Y, r, col)
	case "arrow-up":
		c.DrawLine(cx, cy+s*0.72, cx, cy-s*0.68, sw, col, "solid")
		c.DrawPolyline([]Pt{{cx - s*0.52, cy - s*0.18}, {cx, cy - s*0.72}, {cx + s*0.52, cy - s*0.18}}, sw, col, "solid", false)
	case "arrow-down":
		c.DrawLine(cx, cy-s*0.72, cx, cy+s*0.68, sw, col, "solid")
		c.DrawPolyline([]Pt{{cx - s*0.52, cy + s*0.18}, {cx, cy + s*0.72}, {cx + s*0.52, cy + s*0.18}}, sw, col, "solid", false)
	case "pie":
		c.StrokeCircle(cx, cy, s*0.8, sw, col)
		c.FillAnnularSector(cx, cy, 0, s*0.8, -math.Pi/2, 0.15, col)
	case "check":
		c.DrawPolyline([]Pt{{cx - s*0.62, cy + s*0.05}, {cx - s*0.14, cy + s*0.52}, {cx + s*0.68, cy - s*0.48}}, sw*1.1, col, "solid", false)
	case "alert":
		c.DrawLine(cx, cy-s*0.55, cx, cy+s*0.15, sw*1.15, col, "solid")
		c.FillCircle(cx, cy+s*0.55, max(1.0, sw*0.75), col)
	case "clock":
		c.StrokeCircle(cx, cy, s*0.82, sw, col)
		c.DrawPolyline([]Pt{{cx, cy - s*0.46}, {cx, cy}, {cx + s*0.42, cy + s*0.22}}, sw, col, "solid", false)
	case "database":
		c.StrokeRoundedRect(cx-s*0.68, cy-s*0.72, s*1.36, s*1.44, s*0.32, sw, col)
		c.DrawLine(cx-s*0.64, cy-s*0.18, cx+s*0.64, cy-s*0.18, sw*0.85, col, "solid")
		c.DrawLine(cx-s*0.64, cy+s*0.28, cx+s*0.64, cy+s*0.28, sw*0.85, col, "solid")
	case "server":
		c.StrokeRoundedRect(cx-s*0.75, cy-s*0.72, s*1.5, s*0.62, 2, sw, col)
		c.StrokeRoundedRect(cx-s*0.75, cy+s*0.1, s*1.5, s*0.62, 2, sw, col)
		c.FillCircle(cx+s*0.42, cy-s*0.41, 1.1, col)
		c.FillCircle(cx+s*0.42, cy+s*0.41, 1.1, col)
	default: // globe / generic dot
		c.StrokeCircle(cx, cy, s*0.76, sw, col)
		c.DrawLine(cx-s*0.74, cy, cx+s*0.74, cy, sw*0.8, col, "solid")
		c.DrawLine(cx, cy-s*0.74, cx, cy+s*0.74, sw*0.8, col, "solid")
	}
}

// DrawLCDMeter draws a sleek segmented LCD bar meter (for recordGaugeMode/tableDisplay "lcd" & "segments").
func DrawLCDMeter(c *Canvas, t Theme, x, y, w, h, ratio float64, segments int, startCol, endCol color.NRGBA) {
	if w <= 6 || h <= 2 {
		return
	}
	if segments < 4 {
		segments = 12
	}
	gap := 2.0
	segW := (w - float64(segments-1)*gap) / float64(segments)
	if segW < 2.2 {
		segments = max(4, int(w/4.2))
		segW = (w - float64(segments-1)*gap) / float64(segments)
	}
	lit := int(math.Round(clamp01(ratio) * float64(segments)))
	for i := 0; i < segments; i++ {
		sx := x + float64(i)*(segW+gap)
		if i < lit {
			frac := float64(i) / float64(max(1, segments-1))
			c.FillRoundedRect(sx, y, segW, h, min(2.0, segW*0.3), LerpColor(startCol, endCol, frac))
		} else {
			c.FillRoundedRect(sx, y, segW, h, min(2.0, segW*0.3), WithAlpha(t.Border, 0.55))
		}
	}
}
