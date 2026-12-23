package render

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// FontFamily selects the typeface for canvas text.
type FontFamily uint8

const (
	FontRegular FontFamily = iota
	FontMedium
	FontBold
	FontMono
)

// TextAlign controls horizontal text alignment relative to x.
type TextAlign uint8

const (
	AlignLeft TextAlign = iota
	AlignCenter
	AlignRight
)

// TextStyle specifies font appearance in logical CSS pixels.
type TextStyle struct {
	Family FontFamily
	Size   float64
	Color  color.NRGBA
	Align  TextAlign
}

// Pt is a 2D point in logical CSS pixels.
type Pt struct {
	X, Y float64
}

// Rect is a rectangle in logical CSS pixels.
type Rect struct {
	X, Y, W, H float64
}

var (
	parsedFontsOnce sync.Once
	parsedFonts     [4]*opentype.Font
	parsedFontsErr  error
	facePools       sync.Map // faceKey -> *sync.Pool
)

func facePoolFor(key faceKey) *sync.Pool {
	if v, ok := facePools.Load(key); ok {
		if p, ok := v.(*sync.Pool); ok {
			return p
		}
	}
	p := &sync.Pool{}
	actual, _ := facePools.LoadOrStore(key, p)
	if stored, ok := actual.(*sync.Pool); ok {
		return stored
	}
	return p
}

type pngBufPool struct {
	pool sync.Pool
}

func (p *pngBufPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		if buf, ok := v.(*png.EncoderBuffer); ok {
			return buf
		}
	}
	return nil
}

func (p *pngBufPool) Put(b *png.EncoderBuffer) {
	p.pool.Put(b)
}

var sharedPNGBufPool pngBufPool

const (
	maxPooledRGBABytes  = 16 << 20
	maxPooledAlphaBytes = 4 << 20
)

var rgbaPixPool = sync.Pool{
	New: func() any { return new([]byte) },
}

var alphaPixPool = sync.Pool{
	New: func() any { return new([]byte) },
}

var rasPool = sync.Pool{
	New: func() any { return new(vector.Rasterizer) },
}

func borrowAlphaBuf(need int) []byte {
	if need <= 0 || need > maxPooledAlphaBytes {
		return make([]byte, max(need, 0))
	}
	var buf []byte
	if bp, ok := alphaPixPool.Get().(*[]byte); ok && bp != nil {
		buf = *bp
		*bp = nil
		alphaPixPool.Put(bp)
	}
	if cap(buf) < need {
		return make([]byte, need)
	}
	return buf[:need]
}

func releaseAlphaBuf(buf []byte) {
	if cap(buf) == 0 || cap(buf) > maxPooledAlphaBytes {
		return
	}
	bp, ok := alphaPixPool.Get().(*[]byte)
	if !ok || bp == nil {
		bp = new([]byte)
	}
	*bp = buf[:0]
	alphaPixPool.Put(bp)
}

func borrowRGBA(w, h int) *image.RGBA {
	need := w * h * 4
	if need <= 0 || need > maxPooledRGBABytes {
		return image.NewRGBA(image.Rect(0, 0, w, h))
	}
	var buf []byte
	if bp, ok := rgbaPixPool.Get().(*[]byte); ok && bp != nil {
		buf = *bp
		*bp = nil
		rgbaPixPool.Put(bp)
	}
	if cap(buf) < need {
		buf = make([]byte, need)
	} else {
		buf = buf[:need]
		clear(buf)
	}
	return &image.RGBA{
		Pix:    buf,
		Stride: w * 4,
		Rect:   image.Rect(0, 0, w, h),
	}
}

func releaseRGBA(img *image.RGBA) {
	if img == nil || cap(img.Pix) == 0 || cap(img.Pix) > maxPooledRGBABytes {
		return
	}
	bp, ok := rgbaPixPool.Get().(*[]byte)
	if !ok || bp == nil {
		bp = new([]byte)
	}
	*bp = img.Pix[:0]
	rgbaPixPool.Put(bp)
}

func loadParsedFonts() error {
	parsedFontsOnce.Do(func() {
		raws := [4][]byte{goregular.TTF, gomedium.TTF, gobold.TTF, gomono.TTF}
		for i, data := range raws {
			f, err := opentype.Parse(data)
			if err != nil {
				parsedFontsErr = fmt.Errorf("parse embedded font %d: %w", i, err)
				return
			}
			parsedFonts[i] = f
		}
	})
	return parsedFontsErr
}

type faceKey struct {
	family FontFamily
	size10 int
}

// Canvas records anti-aliased vector graphics in logical CSS pixels and
// renders either a crisp 1x/2x PNG or a standalone SVG.
type Canvas struct {
	cssW     int
	cssH     int
	scale    float64
	svg      bool
	img      *image.RGBA
	ras      *vector.Rasterizer
	alphaBuf []byte
	uniform  image.Uniform
	faces    map[faceKey]font.Face
	clips    []image.Rectangle
	svgDef   strings.Builder
	svgOut   strings.Builder
	svgBuf   []byte
	gradID   int
	clipID   int
	drawn    int
}

func (c *Canvas) uniformColor(col color.NRGBA) *image.Uniform {
	c.uniform.C = col
	return &c.uniform
}

func (c *Canvas) scratchAlpha(w, h int) *image.Alpha {
	need := w * h
	if cap(c.alphaBuf) < need {
		if len(c.alphaBuf) > 0 || cap(c.alphaBuf) > 0 {
			releaseAlphaBuf(c.alphaBuf)
		}
		c.alphaBuf = borrowAlphaBuf(need)
	} else {
		c.alphaBuf = c.alphaBuf[:need]
	}
	clear(c.alphaBuf)
	return &image.Alpha{
		Pix:    c.alphaBuf,
		Stride: w,
		Rect:   image.Rect(0, 0, w, h),
	}
}

// DrawnCount returns the number of geometric/text primitives painted so far.
// Used by the renderer framework and conformance tests to detect silent empty plots.
func (c *Canvas) DrawnCount() int { return c.drawn }

// NewCanvas creates a dual-capable canvas. When svgMode is true, vector
// geometry is emitted as SVG (with embedded OpenType metrics for exact text
// measurement/ellipsis) and rasterization is skipped.
func NewCanvas(cssW, cssH, scale int, svgMode bool) (*Canvas, error) {
	if err := loadParsedFonts(); err != nil {
		return nil, err
	}
	if scale < 1 {
		scale = 1
	}
	if cssW < 1 {
		cssW = 1
	}
	if cssH < 1 {
		cssH = 1
	}
	c := &Canvas{
		cssW:  cssW,
		cssH:  cssH,
		scale: float64(scale),
		svg:   svgMode,
		faces: make(map[faceKey]font.Face, 16),
	}
	if svgMode {
		c.svgDef.Grow(2048)
		c.svgOut.Grow(32 * 1024)
		c.svgBuf = make([]byte, 0, 256)
	} else {
		c.img = borrowRGBA(cssW*scale, cssH*scale)
		if ras, ok := rasPool.Get().(*vector.Rasterizer); ok && ras != nil {
			c.ras = ras
		} else {
			c.ras = new(vector.Rasterizer)
		}
	}
	return c, nil
}

// Close returns font faces, rasterizer, and pixel buffers owned by the canvas to shared pools.
func (c *Canvas) Close() {
	for key, f := range c.faces {
		facePoolFor(key).Put(f)
	}
	c.faces = nil
	if c.img != nil {
		releaseRGBA(c.img)
		c.img = nil
	}
	if c.ras != nil {
		rasPool.Put(c.ras)
		c.ras = nil
	}
	if cap(c.alphaBuf) > 0 {
		releaseAlphaBuf(c.alphaBuf)
		c.alphaBuf = nil
	}
}

// PixelSize returns the raster pixel dimensions.
func (c *Canvas) PixelSize() (int, int) {
	return int(math.Round(float64(c.cssW) * c.scale)), int(math.Round(float64(c.cssH) * c.scale))
}

func (c *Canvas) face(family FontFamily, cssSize float64) font.Face {
	if cssSize < 6 {
		cssSize = 6
	}
	s := c.scale
	if c.svg {
		s = 1
	}
	key := faceKey{family: family, size10: int(math.Round(cssSize * s * 10))}
	if f, ok := c.faces[key]; ok {
		return f
	}
	if pooled := facePoolFor(key).Get(); pooled != nil {
		if f, ok := pooled.(font.Face); ok {
			c.faces[key] = f
			return f
		}
	}
	f, err := opentype.NewFace(parsedFonts[family], &opentype.FaceOptions{
		Size:    cssSize * s,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil
	}
	c.faces[key] = f
	return f
}

func (c *Canvas) activeClip() image.Rectangle {
	if c.img == nil {
		return image.Rectangle{}
	}
	if len(c.clips) == 0 {
		return c.img.Bounds()
	}
	return c.clips[len(c.clips)-1]
}

// PushClip restricts subsequent drawing to the given CSS rectangle.
func (c *Canvas) PushClip(x, y, w, h float64) {
	if c.svg {
		c.clipID++
		id := fmt.Sprintf("cp%d", c.clipID)
		fmt.Fprintf(&c.svgDef, `<clipPath id="%s"><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f"/></clipPath>`,
			id, x, y, max(0, w), max(0, h))
		fmt.Fprintf(&c.svgOut, `<g clip-path="url(#%s)">`, id)
		return
	}
	r := image.Rect(
		int(math.Floor(x*c.scale)),
		int(math.Floor(y*c.scale)),
		int(math.Ceil((x+w)*c.scale)),
		int(math.Ceil((y+h)*c.scale)),
	).Intersect(c.activeClip())
	c.clips = append(c.clips, r)
}

// PopClip restores the previous clip rectangle.
func (c *Canvas) PopClip() {
	if c.svg {
		c.svgOut.WriteString(`</g>`)
		return
	}
	if len(c.clips) > 0 {
		c.clips = c.clips[:len(c.clips)-1]
	}
}

// FillBackground fills the entire canvas with a solid opaque color.
func (c *Canvas) FillBackground(col color.NRGBA) {
	if c.svg {
		fmt.Fprintf(&c.svgOut, `<rect x="0" y="0" width="%d" height="%d" fill="%s"/>`, c.cssW, c.cssH, SVGColor(col))
		return
	}
	draw.Draw(c.img, c.img.Bounds(), c.uniformColor(col), image.Point{}, draw.Src)
}

// FillRect draws a filled rectangle.
func (c *Canvas) FillRect(x, y, w, h float64, col color.NRGBA) {
	if w <= 0 || h <= 0 || col.A == 0 {
		return
	}
	c.drawn++
	if c.svg {
		c.writeSVGRect(x, y, w, h, 0, col)
		return
	}
	if rect, aligned := c.alignedRect(x, y, w, h); aligned {
		clipped := rect.Intersect(c.activeClip())
		if !clipped.Empty() {
			op := draw.Over
			if col.A == 255 {
				op = draw.Src
			}
			draw.Draw(c.img, clipped, c.uniformColor(col), image.Point{}, op)
		}
		return
	}
	c.rasterizePath(x, y, x+w, y+h, col, func(r *vector.Rasterizer, ox, oy float32) {
		x0, y0 := float32(x*c.scale)-ox, float32(y*c.scale)-oy
		x1, y1 := float32((x+w)*c.scale)-ox, float32((y+h)*c.scale)-oy
		r.MoveTo(x0, y0)
		r.LineTo(x1, y0)
		r.LineTo(x1, y1)
		r.LineTo(x0, y1)
		r.ClosePath()
	})
}

func (c *Canvas) alignedRect(x, y, w, h float64) (image.Rectangle, bool) {
	sx0, sy0 := x*c.scale, y*c.scale
	sx1, sy1 := (x+w)*c.scale, (y+h)*c.scale
	rx0, ry0 := math.Round(sx0), math.Round(sy0)
	rx1, ry1 := math.Round(sx1), math.Round(sy1)
	if math.Abs(sx0-rx0) > 1e-4 || math.Abs(sy0-ry0) > 1e-4 || math.Abs(sx1-rx1) > 1e-4 || math.Abs(sy1-ry1) > 1e-4 {
		return image.Rectangle{}, false
	}
	return image.Rect(int(rx0), int(ry0), int(rx1), int(ry1)), true
}

// FillRoundedRect draws an anti-aliased rounded rectangle.
func (c *Canvas) FillRoundedRect(x, y, w, h, radius float64, col color.NRGBA) {
	if w <= 0 || h <= 0 || col.A == 0 {
		return
	}
	r := clampRadius(radius, w, h)
	if r <= 0.1 {
		c.FillRect(x, y, w, h, col)
		return
	}
	c.drawn++
	if c.svg {
		c.writeSVGRect(x, y, w, h, r, col)
		return
	}
	if c.fillRoundedRectTiled(x, y, w, h, r, col) {
		return
	}
	c.rasterizePath(x, y, x+w, y+h, col, func(ras *vector.Rasterizer, ox, oy float32) {
		addRoundedRectPath(ras, x*c.scale-float64(ox), y*c.scale-float64(oy), w*c.scale, h*c.scale, r*c.scale, false)
	})
}

func (c *Canvas) fillRoundedRectTiled(x, y, w, h, r float64, col color.NRGBA) bool {
	rect, aligned := c.alignedRect(x, y, w, h)
	if !aligned {
		return false
	}
	ir := int(math.Ceil(r * c.scale))
	if ir < 1 || rect.Dx() <= 2*ir+2 || rect.Dy() <= 2*ir+2 {
		return false
	}
	clip := c.activeClip()
	if clip.Empty() {
		return true
	}
	op := draw.Over
	if col.A == 255 {
		op = draw.Src
	}
	u := c.uniformColor(col)
	x0, y0, x1, y1 := rect.Min.X, rect.Min.Y, rect.Max.X, rect.Max.Y
	bands := [3]image.Rectangle{
		image.Rect(x0, y0+ir, x1, y1-ir),
		image.Rect(x0+ir, y0, x1-ir, y0+ir),
		image.Rect(x0+ir, y1-ir, x1-ir, y1),
	}
	for _, band := range bands {
		if clipped := band.Intersect(clip); !clipped.Empty() {
			draw.Draw(c.img, clipped, u, image.Point{}, op)
		}
	}
	corners := [4]image.Rectangle{
		image.Rect(x0, y0, x0+ir, y0+ir),
		image.Rect(x1-ir, y0, x1, y0+ir),
		image.Rect(x0, y1-ir, x0+ir, y1),
		image.Rect(x1-ir, y1-ir, x1, y1),
	}
	sx, sy, sw, sh, sr := x*c.scale, y*c.scale, w*c.scale, h*c.scale, r*c.scale
	for _, corner := range corners {
		clipped := corner.Intersect(clip)
		if clipped.Empty() {
			continue
		}
		c.ras.Reset(clipped.Dx(), clipped.Dy())
		addRoundedRectPath(c.ras, sx-float64(clipped.Min.X), sy-float64(clipped.Min.Y), sw, sh, sr, false)
		c.ras.Draw(c.img, clipped, u, image.Point{})
	}
	return true
}

// StrokeRoundedRect draws an anti-aliased rounded rectangle outline.
func (c *Canvas) StrokeRoundedRect(x, y, w, h, radius, strokeW float64, col color.NRGBA) {
	if w <= 0 || h <= 0 || strokeW <= 0 || col.A == 0 {
		return
	}
	r := clampRadius(radius, w, h)
	if c.svg {
		inset := strokeW / 2
		fmt.Fprintf(&c.svgOut, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" ry="%.2f" fill="none" stroke="%s" stroke-width="%.2f"/>`,
			x+inset, y+inset, max(0, w-strokeW), max(0, h-strokeW), max(0, r-inset), max(0, r-inset), SVGColor(col), strokeW)
		return
	}
	// Outer clockwise minus inner counter-clockwise yields an exact non-zero
	// winding annular rounded border with razor-sharp hairlines.
	if c.strokeRoundedRectStrips(x, y, w, h, r, strokeW, col) {
		return
	}
	c.rasterizePath(x-1, y-1, x+w+1, y+h+1, col, func(ras *vector.Rasterizer, ox, oy float32) {
		c.buildStrokeRoundedRectPath(ras, x, y, w, h, r, strokeW, ox, oy)
	})
}

func (c *Canvas) buildStrokeRoundedRectPath(ras *vector.Rasterizer, x, y, w, h, r, strokeW float64, ox, oy float32) {
	sw := strokeW * c.scale
	addRoundedRectPath(ras, x*c.scale-float64(ox), y*c.scale-float64(oy), w*c.scale, h*c.scale, r*c.scale, false)
	iw := w*c.scale - 2*sw
	ih := h*c.scale - 2*sw
	if iw > 0 && ih > 0 {
		ir := max(0, r*c.scale-sw)
		addRoundedRectPath(ras, x*c.scale+sw-float64(ox), y*c.scale+sw-float64(oy), iw, ih, ir, true)
	}
}

func (c *Canvas) strokeRoundedRectStrips(x, y, w, h, r, strokeW float64, col color.NRGBA) bool {
	outer := c.pixelBounds(x-1, y-1, x+w+1, y+h+1)
	if outer.Empty() {
		return true
	}
	pad := max(r, strokeW)
	ix0 := int(math.Ceil((x+pad)*c.scale)) + 1
	iy0 := int(math.Ceil((y+pad)*c.scale)) + 1
	ix1 := int(math.Floor((x+w-pad)*c.scale)) - 1
	iy1 := int(math.Floor((y+h-pad)*c.scale)) - 1
	if ix1-ix0 < 16 || iy1-iy0 < 16 {
		return false
	}
	edgePad := int(math.Ceil(strokeW*c.scale)) + 1
	lx1 := min(ix0, int(math.Ceil(x*c.scale))+edgePad)
	rx0 := max(ix1, int(math.Floor((x+w)*c.scale))-edgePad)
	strips := [4]image.Rectangle{
		image.Rect(outer.Min.X, outer.Min.Y, outer.Max.X, min(iy0, outer.Max.Y)),
		image.Rect(outer.Min.X, max(iy1, outer.Min.Y), outer.Max.X, outer.Max.Y),
		image.Rect(outer.Min.X, max(iy0, outer.Min.Y), min(lx1, outer.Max.X), min(iy1, outer.Max.Y)),
		image.Rect(max(rx0, outer.Min.X), max(iy0, outer.Min.Y), outer.Max.X, min(iy1, outer.Max.Y)),
	}
	u := c.uniformColor(col)
	for _, strip := range strips {
		clipped := strip.Intersect(outer)
		if clipped.Empty() {
			continue
		}
		c.ras.Reset(clipped.Dx(), clipped.Dy())
		c.buildStrokeRoundedRectPath(c.ras, x, y, w, h, r, strokeW, float32(clipped.Min.X), float32(clipped.Min.Y))
		c.ras.Draw(c.img, clipped, u, image.Point{})
	}
	return true
}

// FillCircle draws a smooth anti-aliased filled circle.
func (c *Canvas) FillCircle(cx, cy, radius float64, col color.NRGBA) {
	if radius <= 0 || col.A == 0 {
		return
	}
	c.drawn++
	if c.svg {
		c.svgBuf = c.svgBuf[:0]
		c.svgBuf = append(c.svgBuf, `<circle cx="`...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, cx, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, `" cy="`...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, cy, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, `" r="`...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, radius, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, `" fill="`...)
		c.svgBuf = append(c.svgBuf, SVGColor(col)...)
		c.svgBuf = append(c.svgBuf, `"/>`...)
		_, _ = c.svgOut.Write(c.svgBuf)
		return
	}
	c.rasterizePath(cx-radius-1, cy-radius-1, cx+radius+1, cy+radius+1, col, func(ras *vector.Rasterizer, ox, oy float32) {
		addCirclePath(ras, cx*c.scale-float64(ox), cy*c.scale-float64(oy), radius*c.scale, false)
	})
}

// StrokeCircle draws an anti-aliased circle ring.
func (c *Canvas) StrokeCircle(cx, cy, radius, strokeW float64, col color.NRGBA) {
	if radius <= 0 || strokeW <= 0 || col.A == 0 {
		return
	}
	if c.svg {
		fmt.Fprintf(&c.svgOut, `<circle cx="%.2f" cy="%.2f" r="%.2f" fill="none" stroke="%s" stroke-width="%.2f"/>`,
			cx, cy, radius, SVGColor(col), strokeW)
		return
	}
	ro := radius + strokeW/2
	ri := max(0, radius-strokeW/2)
	c.rasterizePath(cx-ro-1, cy-ro-1, cx+ro+1, cy+ro+1, col, func(ras *vector.Rasterizer, ox, oy float32) {
		addCirclePath(ras, cx*c.scale-float64(ox), cy*c.scale-float64(oy), ro*c.scale, false)
		if ri > 0.1 {
			addCirclePath(ras, cx*c.scale-float64(ox), cy*c.scale-float64(oy), ri*c.scale, true)
		}
	})
}

// FillAnnularSector draws a pie slice (rInner==0) or donut/gauge arc sector.
// Angles are in radians (0 = 3 o'clock, increasing clockwise).
func (c *Canvas) FillAnnularSector(cx, cy, rInner, rOuter, startAngle, endAngle float64, col color.NRGBA) {
	if rOuter <= 0 || endAngle <= startAngle || col.A == 0 {
		return
	}
	c.drawn++
	sweep := endAngle - startAngle
	if sweep >= 2*math.Pi-1e-4 {
		if rInner <= 0.1 {
			c.FillCircle(cx, cy, rOuter, col)
		} else {
			c.StrokeCircle(cx, cy, (rOuter+rInner)/2, rOuter-rInner, col)
		}
		return
	}
	if c.svg {
		large := 0
		if sweep > math.Pi {
			large = 1
		}
		x0, y0 := cx+rOuter*math.Cos(startAngle), cy+rOuter*math.Sin(startAngle)
		x1, y1 := cx+rOuter*math.Cos(endAngle), cy+rOuter*math.Sin(endAngle)
		if rInner <= 0.1 {
			fmt.Fprintf(&c.svgOut, `<path d="M %.2f %.2f L %.2f %.2f A %.2f %.2f 0 %d 1 %.2f %.2f Z" fill="%s"/>`,
				cx, cy, x0, y0, rOuter, rOuter, large, x1, y1, SVGColor(col))
		} else {
			x2, y2 := cx+rInner*math.Cos(endAngle), cy+rInner*math.Sin(endAngle)
			x3, y3 := cx+rInner*math.Cos(startAngle), cy+rInner*math.Sin(startAngle)
			fmt.Fprintf(&c.svgOut, `<path d="M %.2f %.2f A %.2f %.2f 0 %d 1 %.2f %.2f L %.2f %.2f A %.2f %.2f 0 %d 0 %.2f %.2f Z" fill="%s"/>`,
				x0, y0, rOuter, rOuter, large, x1, y1, x2, y2, rInner, rInner, large, x3, y3, SVGColor(col))
		}
		return
	}
	c.rasterizePath(cx-rOuter-1, cy-rOuter-1, cx+rOuter+1, cy+rOuter+1, col, func(ras *vector.Rasterizer, ox, oy float32) {
		sx := cx*c.scale - float64(ox)
		sy := cy*c.scale - float64(oy)
		ro := rOuter * c.scale
		ri := rInner * c.scale
		steps := max(4, int(math.Ceil(sweep/(math.Pi/24))))
		if ri <= 0.1 {
			ras.MoveTo(float32(sx), float32(sy))
			for i := 0; i <= steps; i++ {
				a := startAngle + sweep*float64(i)/float64(steps)
				ras.LineTo(float32(sx+ro*math.Cos(a)), float32(sy+ro*math.Sin(a)))
			}
			ras.ClosePath()
			return
		}
		ras.MoveTo(float32(sx+ro*math.Cos(startAngle)), float32(sy+ro*math.Sin(startAngle)))
		for i := 1; i <= steps; i++ {
			a := startAngle + sweep*float64(i)/float64(steps)
			ras.LineTo(float32(sx+ro*math.Cos(a)), float32(sy+ro*math.Sin(a)))
		}
		for i := steps; i >= 0; i-- {
			a := startAngle + sweep*float64(i)/float64(steps)
			ras.LineTo(float32(sx+ri*math.Cos(a)), float32(sy+ri*math.Sin(a)))
		}
		ras.ClosePath()
	})
}

// DrawLine draws an anti-aliased line segment with optional dash pattern ("solid", "dashed", "dotted").
func (c *Canvas) DrawLine(x1, y1, x2, y2, strokeW float64, col color.NRGBA, dashStyle string) {
	if strokeW <= 0 || col.A == 0 {
		return
	}
	c.DrawPolyline([]Pt{{X: x1, Y: y1}, {X: x2, Y: y2}}, strokeW, col, dashStyle, false)
}

// DrawPolyline strokes a polyline with optional monotone smoothing and dash style.
func (c *Canvas) DrawPolyline(pts []Pt, strokeW float64, col color.NRGBA, dashStyle string, smooth bool) {
	if len(pts) < 2 || strokeW <= 0 || col.A == 0 {
		return
	}
	c.drawn++
	if smooth && len(pts) >= 3 {
		pts = smoothPolyline(pts, 6)
	}
	if c.svg {
		c.svgBuf = c.svgBuf[:0]
		c.svgBuf = append(c.svgBuf, `<path d="M `...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[0].X, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, ' ')
		c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[0].Y, 'f', 2, 64)
		for i := 1; i < len(pts); i++ {
			c.svgBuf = append(c.svgBuf, " L "...)
			c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[i].X, 'f', 2, 64)
			c.svgBuf = append(c.svgBuf, ' ')
			c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[i].Y, 'f', 2, 64)
		}
		c.svgBuf = append(c.svgBuf, `" fill="none" stroke="`...)
		c.svgBuf = append(c.svgBuf, SVGColor(col)...)
		c.svgBuf = append(c.svgBuf, `" stroke-width="`...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, strokeW, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, `" stroke-linecap="round" stroke-linejoin="round"`...)
		switch dashStyle {
		case "dashed":
			c.svgBuf = append(c.svgBuf, ` stroke-dasharray="5 4"`...)
		case "dotted":
			c.svgBuf = append(c.svgBuf, ` stroke-dasharray="1.6 3.2"`...)
		}
		c.svgBuf = append(c.svgBuf, `/>`...)
		_, _ = c.svgOut.Write(c.svgBuf)
		return
	}
	var segments [][]Pt
	switch dashStyle {
	case "dashed":
		segments = dashPolyline(pts, 5, 4)
	case "dotted":
		segments = dashPolyline(pts, 1.5, 3.2)
	default:
		segments = [][]Pt{pts}
	}
	for _, seg := range segments {
		if len(seg) < 2 {
			continue
		}
		c.strokeSolidPolylinePNG(seg, strokeW, col)
	}
}

func (c *Canvas) strokeSolidPolylinePNG(pts []Pt, strokeW float64, col color.NRGBA) {
	minX, minY := pts[0].X, pts[0].Y
	maxX, maxY := minX, minY
	for _, p := range pts[1:] {
		minX = min(minX, p.X)
		minY = min(minY, p.Y)
		maxX = max(maxX, p.X)
		maxY = max(maxY, p.Y)
	}
	pad := strokeW + 2
	half := (strokeW * c.scale) / 2
	c.rasterizePath(minX-pad, minY-pad, maxX+pad, maxY+pad, col, func(ras *vector.Rasterizer, ox, oy float32) {
		for i := 0; i < len(pts)-1; i++ {
			x0, y0 := pts[i].X*c.scale-float64(ox), pts[i].Y*c.scale-float64(oy)
			x1, y1 := pts[i+1].X*c.scale-float64(ox), pts[i+1].Y*c.scale-float64(oy)
			dx, dy := x1-x0, y1-y0
			dist := math.Hypot(dx, dy)
			if dist < 1e-4 {
				continue
			}
			nx, ny := -dy/dist*half, dx/dist*half
			// Extend each segment very slightly along its direction at interior joins
			// to prevent micro-notches between consecutive segments.
			ex, ey := 0.0, 0.0
			if half > 0.6 {
				ex, ey = dx/dist*(half*0.35), dy/dist*(half*0.35)
			}
			ras.MoveTo(float32(x0-ex+nx), float32(y0-ey+ny))
			ras.LineTo(float32(x1+ex+nx), float32(y1+ey+ny))
			ras.LineTo(float32(x1+ex-nx), float32(y1+ey-ny))
			ras.LineTo(float32(x0-ex-nx), float32(y0-ey-ny))
			ras.ClosePath()
		}
	})
}

// FillPolygon draws an anti-aliased filled polygon.
func (c *Canvas) FillPolygon(pts []Pt, col color.NRGBA) {
	if len(pts) < 3 || col.A == 0 {
		return
	}
	c.drawn++
	if c.svg {
		c.svgBuf = c.svgBuf[:0]
		c.svgBuf = append(c.svgBuf, `<path d="M `...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[0].X, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, ' ')
		c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[0].Y, 'f', 2, 64)
		for i := 1; i < len(pts); i++ {
			c.svgBuf = append(c.svgBuf, " L "...)
			c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[i].X, 'f', 2, 64)
			c.svgBuf = append(c.svgBuf, ' ')
			c.svgBuf = strconv.AppendFloat(c.svgBuf, pts[i].Y, 'f', 2, 64)
		}
		c.svgBuf = append(c.svgBuf, ` Z" fill="`...)
		c.svgBuf = append(c.svgBuf, SVGColor(col)...)
		c.svgBuf = append(c.svgBuf, `"/>`...)
		_, _ = c.svgOut.Write(c.svgBuf)
		return
	}
	minX, minY, maxX, maxY := polyBounds(pts)
	c.rasterizePath(minX-1, minY-1, maxX+1, maxY+1, col, func(ras *vector.Rasterizer, ox, oy float32) {
		ras.MoveTo(float32(pts[0].X*c.scale)-ox, float32(pts[0].Y*c.scale)-oy)
		for i := 1; i < len(pts); i++ {
			ras.LineTo(float32(pts[i].X*c.scale)-ox, float32(pts[i].Y*c.scale)-oy)
		}
		ras.ClosePath()
	})
}

// StrokePolygon strokes the closed outline of a polygon ring.
func (c *Canvas) StrokePolygon(pts []Pt, strokeW float64, col color.NRGBA) {
	if len(pts) < 3 || strokeW <= 0 || col.A == 0 {
		return
	}
	c.drawn++
	if c.svg {
		var d strings.Builder
		fmt.Fprintf(&d, "M %.2f %.2f", pts[0].X, pts[0].Y)
		for i := 1; i < len(pts); i++ {
			fmt.Fprintf(&d, " L %.2f %.2f", pts[i].X, pts[i].Y)
		}
		d.WriteString(" Z")
		fmt.Fprintf(&c.svgOut, `<path d="%s" fill="none" stroke="%s" stroke-width="%.2f" stroke-linejoin="round"/>`,
			d.String(), SVGColor(col), strokeW)
		return
	}
	closed := make([]Pt, len(pts)+1)
	copy(closed, pts)
	closed[len(pts)] = pts[0]
	c.strokeSolidPolylinePNG(closed, strokeW, col)
}

// FillMultiPolygon renders a batch of closed polygon rings in one anti-aliased
// fill pass (with optional coastline/border stroke), ideal for geographic land outlines.
func (c *Canvas) FillMultiPolygon(polys [][]Pt, fill, stroke color.NRGBA, strokeW float64) {
	if len(polys) == 0 || (fill.A == 0 && (stroke.A == 0 || strokeW <= 0)) {
		return
	}
	if c.svg {
		c.svgBuf = c.svgBuf[:0]
		c.svgBuf = append(c.svgBuf, `<path d="`...)
		wrote := 0
		for _, ring := range polys {
			if len(ring) < 3 {
				continue
			}
			if wrote > 0 {
				c.svgBuf = append(c.svgBuf, ' ')
			}
			c.svgBuf = append(c.svgBuf, 'M')
			c.svgBuf = strconv.AppendFloat(c.svgBuf, ring[0].X, 'f', 1, 64)
			c.svgBuf = append(c.svgBuf, ',')
			c.svgBuf = strconv.AppendFloat(c.svgBuf, ring[0].Y, 'f', 1, 64)
			for i := 1; i < len(ring); i++ {
				c.svgBuf = append(c.svgBuf, 'L')
				c.svgBuf = strconv.AppendFloat(c.svgBuf, ring[i].X, 'f', 1, 64)
				c.svgBuf = append(c.svgBuf, ',')
				c.svgBuf = strconv.AppendFloat(c.svgBuf, ring[i].Y, 'f', 1, 64)
			}
			c.svgBuf = append(c.svgBuf, 'Z')
			wrote++
		}
		if wrote == 0 {
			return
		}
		c.drawn++
		fillAttr := "none"
		if fill.A > 0 {
			fillAttr = SVGColor(fill)
		}
		c.svgBuf = append(c.svgBuf, `" fill="`...)
		c.svgBuf = append(c.svgBuf, fillAttr...)
		c.svgBuf = append(c.svgBuf, `" fill-rule="evenodd"`...)
		if stroke.A > 0 && strokeW > 0 {
			c.svgBuf = append(c.svgBuf, ` stroke="`...)
			c.svgBuf = append(c.svgBuf, SVGColor(stroke)...)
			c.svgBuf = append(c.svgBuf, `" stroke-width="`...)
			c.svgBuf = strconv.AppendFloat(c.svgBuf, strokeW, 'f', 2, 64)
			c.svgBuf = append(c.svgBuf, `" stroke-linejoin="round"`...)
		}
		c.svgBuf = append(c.svgBuf, `/>`...)
		_, _ = c.svgOut.Write(c.svgBuf)
		return
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	valid := 0
	for _, ring := range polys {
		if len(ring) < 3 {
			continue
		}
		valid++
		for _, p := range ring {
			minX = min(minX, p.X)
			minY = min(minY, p.Y)
			maxX = max(maxX, p.X)
			maxY = max(maxY, p.Y)
		}
	}
	if valid == 0 {
		return
	}
	c.drawn++
	if fill.A > 0 {
		c.rasterizePath(minX-1, minY-1, maxX+1, maxY+1, fill, func(ras *vector.Rasterizer, ox, oy float32) {
			for _, ring := range polys {
				if len(ring) < 3 {
					continue
				}
				ras.MoveTo(float32(ring[0].X*c.scale)-ox, float32(ring[0].Y*c.scale)-oy)
				for i := 1; i < len(ring); i++ {
					ras.LineTo(float32(ring[i].X*c.scale)-ox, float32(ring[i].Y*c.scale)-oy)
				}
				ras.ClosePath()
			}
		})
	}
	if stroke.A > 0 && strokeW > 0 {
		pad := strokeW + 2
		half := (strokeW * c.scale) / 2
		c.rasterizePath(minX-pad, minY-pad, maxX+pad, maxY+pad, stroke, func(ras *vector.Rasterizer, ox, oy float32) {
			for _, ring := range polys {
				n := len(ring)
				if n < 3 {
					continue
				}
				for i := 0; i < n; i++ {
					a, b := ring[i], ring[(i+1)%n]
					x0, y0 := a.X*c.scale-float64(ox), a.Y*c.scale-float64(oy)
					x1, y1 := b.X*c.scale-float64(ox), b.Y*c.scale-float64(oy)
					dx, dy := x1-x0, y1-y0
					dist := math.Hypot(dx, dy)
					if dist < 1e-4 {
						continue
					}
					nx, ny := -dy/dist*half, dx/dist*half
					ras.MoveTo(float32(x0+nx), float32(y0+ny))
					ras.LineTo(float32(x1+nx), float32(y1+ny))
					ras.LineTo(float32(x1-nx), float32(y1-ny))
					ras.LineTo(float32(x0-nx), float32(y0-ny))
					ras.ClosePath()
				}
			}
		})
	}
}

// FillAreaGradient fills a closed polygon with a vertical linear gradient from topY to bottomY.
func (c *Canvas) FillAreaGradient(pts []Pt, topY, bottomY float64, topCol, bottomCol color.NRGBA) {
	if len(pts) < 3 || (topCol.A == 0 && bottomCol.A == 0) {
		return
	}
	c.drawn++
	if c.svg {
		c.gradID++
		gid := fmt.Sprintf("gr%d", c.gradID)
		fmt.Fprintf(&c.svgDef, `<linearGradient id="%s" x1="0" y1="%.2f" x2="0" y2="%.2f" gradientUnits="userSpaceOnUse"><stop offset="0%%" stop-color="#%02x%02x%02x" stop-opacity="%.3f"/><stop offset="100%%" stop-color="#%02x%02x%02x" stop-opacity="%.3f"/></linearGradient>`,
			gid, topY, bottomY,
			topCol.R, topCol.G, topCol.B, float64(topCol.A)/255.0,
			bottomCol.R, bottomCol.G, bottomCol.B, float64(bottomCol.A)/255.0)
		var d strings.Builder
		fmt.Fprintf(&d, "M %.2f %.2f", pts[0].X, pts[0].Y)
		for i := 1; i < len(pts); i++ {
			fmt.Fprintf(&d, " L %.2f %.2f", pts[i].X, pts[i].Y)
		}
		d.WriteString(" Z")
		fmt.Fprintf(&c.svgOut, `<path d="%s" fill="url(#%s)"/>`, d.String(), gid)
		return
	}
	minX, minY, maxX, maxY := polyBounds(pts)
	bounds := c.pixelBounds(minX-1, minY-1, maxX+1, maxY+1)
	if bounds.Empty() {
		return
	}
	c.ras.Reset(bounds.Dx(), bounds.Dy())
	ox, oy := float32(bounds.Min.X), float32(bounds.Min.Y)
	c.ras.MoveTo(float32(pts[0].X*c.scale)-ox, float32(pts[0].Y*c.scale)-oy)
	for i := 1; i < len(pts); i++ {
		c.ras.LineTo(float32(pts[i].X*c.scale)-ox, float32(pts[i].Y*c.scale)-oy)
	}
	c.ras.ClosePath()
	alpha := c.scratchAlpha(bounds.Dx(), bounds.Dy())
	c.ras.Draw(alpha, alpha.Bounds(), image.Opaque, image.Point{})
	compositeVerticalGradient(c.img, bounds, alpha, topY*c.scale, bottomY*c.scale, topCol, bottomCol)
}

func compositeVerticalGradient(dst *image.RGBA, bounds image.Rectangle, mask *image.Alpha, y0, y1 float64, topCol, bottomCol color.NRGBA) {
	span := y1 - y0
	w, h := bounds.Dx(), bounds.Dy()
	for dy := range h {
		t := 0.0
		if span > 0 {
			t = (float64(bounds.Min.Y+dy) - y0) / span
		}
		col := LerpColor(topCol, bottomCol, t)
		if col.A == 0 {
			continue
		}
		mRow := mask.Pix[dy*mask.Stride : dy*mask.Stride+w]
		dOff := dst.PixOffset(bounds.Min.X, bounds.Min.Y+dy)
		blendUniformRowOver(dst.Pix[dOff:dOff+w*4], mRow, col)
	}
}

func blendChannelOver(src16 uint32, dst8 byte, effA, invA uint32) byte {
	v := ((src16*effA)/0xffff + uint32(dst8)*0x101*invA/0xffff) >> 8
	if v > 0xff {
		return 0xff
	}
	return byte(v)
}

func blendAlphaOver(dst8 byte, effA, invA uint32) byte {
	v := (effA + uint32(dst8)*0x101*invA/0xffff) >> 8
	if v > 0xff {
		return 0xff
	}
	return byte(v)
}

func blendUniformRowOver(dstRow, maskRow []byte, col color.NRGBA) {
	sr := uint32(col.R) * 0x101
	sg := uint32(col.G) * 0x101
	sb := uint32(col.B) * 0x101
	sa := uint32(col.A) * 0x101
	for x, ma8 := range maskRow {
		if ma8 == 0 {
			continue
		}
		ma := uint32(ma8) * 0x101
		effA := (sa * ma) / 0xffff
		if effA == 0 {
			continue
		}
		i := x * 4
		invA := 0xffff - effA
		dstRow[i+0] = blendChannelOver(sr, dstRow[i+0], effA, invA)
		dstRow[i+1] = blendChannelOver(sg, dstRow[i+1], effA, invA)
		dstRow[i+2] = blendChannelOver(sb, dstRow[i+2], effA, invA)
		dstRow[i+3] = blendAlphaOver(dstRow[i+3], effA, invA)
	}
}

// MeasureText returns the width of s in logical CSS pixels.
func (c *Canvas) MeasureText(s string, style TextStyle) float64 {
	if s == "" {
		return 0
	}
	f := c.face(style.Family, style.Size)
	if f == nil {
		return float64(len([]rune(s))) * style.Size * 0.58
	}
	adv := font.MeasureString(f, s)
	px := float64(adv) / 64.0
	if c.svg {
		return px
	}
	return px / c.scale
}

// TruncateText shortens s with an ellipsis so its rendered width fits maxWidth.
func (c *Canvas) TruncateText(s string, maxWidth float64, style TextStyle) string {
	if s == "" || maxWidth <= 0 {
		return ""
	}
	if c.MeasureText(s, style) <= maxWidth {
		return s
	}
	ellW := c.MeasureText("…", style)
	if ellW >= maxWidth {
		return ""
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if c.MeasureText(string(runes[:mid]), style)+ellW <= maxWidth {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ""
	}
	return strings.TrimRight(string(runes[:lo]), " ") + "…"
}

// DrawText draws s at baseline y in logical CSS pixels.
func (c *Canvas) DrawText(s string, x, y float64, style TextStyle) {
	if s == "" || style.Color.A == 0 {
		return
	}
	c.drawn++
	if c.svg {
		anchor := "start"
		switch style.Align {
		case AlignLeft:
			anchor = "start"
		case AlignCenter:
			anchor = "middle"
		case AlignRight:
			anchor = "end"
		}
		fam := `system-ui, -apple-system, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif`
		weight := "400"
		switch style.Family {
		case FontRegular:
			weight = "400"
		case FontMedium:
			weight = "500"
		case FontBold:
			weight = "600"
		case FontMono:
			fam = `ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`
		}
		fmt.Fprintf(&c.svgOut, `<text x="%.2f" y="%.2f" fill="%s" font-family="%s" font-size="%.2f" font-weight="%s" text-anchor="%s">%s</text>`,
			x, y, SVGColor(style.Color), fam, style.Size, weight, anchor, escapeXML(s))
		return
	}
	f := c.face(style.Family, style.Size)
	if f == nil {
		return
	}
	clip := c.activeClip()
	if clip.Empty() {
		return
	}
	dst, ok := c.img.SubImage(clip).(draw.Image)
	if !ok {
		return
	}
	adv := font.MeasureString(f, s)
	px := fixed.I(int(math.Round(x * c.scale)))
	switch style.Align {
	case AlignLeft:
		// Left-aligned text starts at px.
	case AlignCenter:
		px -= adv / 2
	case AlignRight:
		px -= adv
	}
	py := fixed.I(int(math.Round(y * c.scale)))
	d := font.Drawer{
		Dst:  dst,
		Src:  c.uniformColor(style.Color),
		Face: f,
		Dot:  fixed.Point26_6{X: px, Y: py},
	}
	d.DrawString(s)
}

// EncodePNG encodes the rasterized canvas to PNG bytes.
func (c *Canvas) EncodePNG() ([]byte, error) {
	if c.img == nil {
		return nil, errors.New("canvas was initialized in SVG mode")
	}
	var buf bytes.Buffer
	buf.Grow(c.cssW * c.cssH / 4)
	enc := png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &sharedPNGBufPool}
	if err := enc.Encode(&buf, c.img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// EncodeSVG returns the self-contained SVG document bytes.
func (c *Canvas) EncodeSVG() []byte {
	var out bytes.Buffer
	out.Grow(c.svgDef.Len() + c.svgOut.Len() + 128)
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`,
		c.cssW, c.cssH, c.cssW, c.cssH)
	if c.svgDef.Len() > 0 {
		out.WriteString("<defs>")
		out.WriteString(c.svgDef.String())
		out.WriteString("</defs>")
	}
	out.WriteString(c.svgOut.String())
	out.WriteString("</svg>")
	return out.Bytes()
}

func (c *Canvas) pixelBounds(minX, minY, maxX, maxY float64) image.Rectangle {
	r := image.Rect(
		int(math.Floor(minX*c.scale)),
		int(math.Floor(minY*c.scale)),
		int(math.Ceil(maxX*c.scale)),
		int(math.Ceil(maxY*c.scale)),
	)
	return r.Intersect(c.activeClip())
}

func (c *Canvas) writeSVGRect(x, y, w, h, r float64, col color.NRGBA) {
	c.svgBuf = c.svgBuf[:0]
	c.svgBuf = append(c.svgBuf, `<rect x="`...)
	c.svgBuf = strconv.AppendFloat(c.svgBuf, x, 'f', 2, 64)
	c.svgBuf = append(c.svgBuf, `" y="`...)
	c.svgBuf = strconv.AppendFloat(c.svgBuf, y, 'f', 2, 64)
	c.svgBuf = append(c.svgBuf, `" width="`...)
	c.svgBuf = strconv.AppendFloat(c.svgBuf, w, 'f', 2, 64)
	c.svgBuf = append(c.svgBuf, `" height="`...)
	c.svgBuf = strconv.AppendFloat(c.svgBuf, h, 'f', 2, 64)
	if r > 0 {
		c.svgBuf = append(c.svgBuf, `" rx="`...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, r, 'f', 2, 64)
		c.svgBuf = append(c.svgBuf, `" ry="`...)
		c.svgBuf = strconv.AppendFloat(c.svgBuf, r, 'f', 2, 64)
	}
	c.svgBuf = append(c.svgBuf, `" fill="`...)
	c.svgBuf = append(c.svgBuf, SVGColor(col)...)
	c.svgBuf = append(c.svgBuf, `"/>`...)
	_, _ = c.svgOut.Write(c.svgBuf)
}

func (c *Canvas) rasterizePath(minX, minY, maxX, maxY float64, col color.NRGBA, build func(*vector.Rasterizer, float32, float32)) {
	bounds := c.pixelBounds(minX, minY, maxX, maxY)
	if bounds.Empty() {
		return
	}
	c.ras.Reset(bounds.Dx(), bounds.Dy())
	build(c.ras, float32(bounds.Min.X), float32(bounds.Min.Y))
	c.ras.Draw(c.img, bounds, c.uniformColor(col), image.Point{})
}

func clampRadius(r, w, h float64) float64 {
	if r < 0 {
		return 0
	}
	m := min(w, h) / 2
	if r > m {
		return m
	}
	return r
}

func addRoundedRectPath(ras *vector.Rasterizer, x, y, w, h, r float64, ccw bool) {
	r = clampRadius(r, w, h)
	k := 0.5522847498 * r
	x0, y0 := float32(x), float32(y)
	x1, y1 := float32(x+w), float32(y+h)
	rf, kf := float32(r), float32(k)
	if !ccw {
		ras.MoveTo(x0+rf, y0)
		ras.LineTo(x1-rf, y0)
		ras.CubeTo(x1-rf+kf, y0, x1, y0+rf-kf, x1, y0+rf)
		ras.LineTo(x1, y1-rf)
		ras.CubeTo(x1, y1-rf+kf, x1-rf+kf, y1, x1-rf, y1)
		ras.LineTo(x0+rf, y1)
		ras.CubeTo(x0+rf-kf, y1, x0, y1-rf+kf, x0, y1-rf)
		ras.LineTo(x0, y0+rf)
		ras.CubeTo(x0, y0+rf-kf, x0+rf-kf, y0, x0+rf, y0)
		ras.ClosePath()
		return
	}
	ras.MoveTo(x0+rf, y0)
	ras.CubeTo(x0+rf-kf, y0, x0, y0+rf-kf, x0, y0+rf)
	ras.LineTo(x0, y1-rf)
	ras.CubeTo(x0, y1-rf+kf, x0+rf-kf, y1, x0+rf, y1)
	ras.LineTo(x1-rf, y1)
	ras.CubeTo(x1-rf+kf, y1, x1, y1-rf+kf, x1, y1-rf)
	ras.LineTo(x1, y0+rf)
	ras.CubeTo(x1, y0+rf-kf, x1-rf+kf, y0, x1-rf, y0)
	ras.LineTo(x0+rf, y0)
	ras.ClosePath()
}

func addCirclePath(ras *vector.Rasterizer, cx, cy, r float64, ccw bool) {
	k := 0.5522847498 * r
	cxf, cyf, rf, kf := float32(cx), float32(cy), float32(r), float32(k)
	if !ccw {
		ras.MoveTo(cxf, cyf-rf)
		ras.CubeTo(cxf+kf, cyf-rf, cxf+rf, cyf-kf, cxf+rf, cyf)
		ras.CubeTo(cxf+rf, cyf+kf, cxf+kf, cyf+rf, cxf, cyf+rf)
		ras.CubeTo(cxf-kf, cyf+rf, cxf-rf, cyf+kf, cxf-rf, cyf)
		ras.CubeTo(cxf-rf, cyf-kf, cxf-kf, cyf-rf, cxf, cyf-rf)
		ras.ClosePath()
		return
	}
	ras.MoveTo(cxf, cyf-rf)
	ras.CubeTo(cxf-kf, cyf-rf, cxf-rf, cyf-kf, cxf-rf, cyf)
	ras.CubeTo(cxf-rf, cyf+kf, cxf-kf, cyf+rf, cxf, cyf+rf)
	ras.CubeTo(cxf+kf, cyf+rf, cxf+rf, cyf+kf, cxf+rf, cyf)
	ras.CubeTo(cxf+rf, cyf-kf, cxf+kf, cyf-rf, cxf, cyf-rf)
	ras.ClosePath()
}

func polyBounds(pts []Pt) (minX, minY, maxX, maxY float64) {
	minX, minY = pts[0].X, pts[0].Y
	maxX, maxY = minX, minY
	for _, p := range pts[1:] {
		minX = min(minX, p.X)
		minY = min(minY, p.Y)
		maxX = max(maxX, p.X)
		maxY = max(maxY, p.Y)
	}
	return
}

// smoothPolyline applies Fritsch-Carlson monotone cubic interpolation so
// smoothed time series curves never overshoot local extrema.
func smoothPolyline(pts []Pt, subdiv int) []Pt {
	n := len(pts)
	if n < 3 {
		return pts
	}
	slopes := make([]float64, n-1)
	dx := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		dx[i] = pts[i+1].X - pts[i].X
		if math.Abs(dx[i]) > 1e-6 {
			slopes[i] = (pts[i+1].Y - pts[i].Y) / dx[i]
		}
	}
	m := make([]float64, n)
	m[0] = slopes[0]
	m[n-1] = slopes[n-2]
	for i := 1; i < n-1; i++ {
		if slopes[i-1]*slopes[i] <= 0 {
			m[i] = 0
		} else {
			m[i] = (slopes[i-1] + slopes[i]) / 2
		}
	}
	for i := 0; i < n-1; i++ {
		if math.Abs(slopes[i]) < 1e-9 {
			m[i], m[i+1] = 0, 0
			continue
		}
		a := m[i] / slopes[i]
		b := m[i+1] / slopes[i]
		if h := math.Hypot(a, b); h > 3 {
			tau := 3 / h
			m[i] = tau * a * slopes[i]
			m[i+1] = tau * b * slopes[i]
		}
	}
	out := make([]Pt, 0, (n-1)*subdiv+1)
	out = append(out, pts[0])
	for i := 0; i < n-1; i++ {
		h := dx[i]
		if math.Abs(h) < 1e-6 {
			out = append(out, pts[i+1])
			continue
		}
		for s := 1; s <= subdiv; s++ {
			t := float64(s) / float64(subdiv)
			t2, t3 := t*t, t*t*t
			h00 := 2*t3 - 3*t2 + 1
			h10 := t3 - 2*t2 + t
			h01 := -2*t3 + 3*t2
			h11 := t3 - t2
			x := pts[i].X + t*h
			y := h00*pts[i].Y + h10*h*m[i] + h01*pts[i+1].Y + h11*h*m[i+1]
			out = append(out, Pt{X: x, Y: y})
		}
	}
	return out
}

// dashPolyline splits a polyline into alternating on/off sub-polylines.
func dashPolyline(pts []Pt, onLen, offLen float64) [][]Pt {
	if len(pts) < 2 || onLen <= 0 {
		return [][]Pt{pts}
	}
	var out [][]Pt
	drawing := true
	rem := onLen
	var cur []Pt
	cur = append(cur, pts[0])
	for i := 0; i < len(pts)-1; i++ {
		a, b := pts[i], pts[i+1]
		segLen := math.Hypot(b.X-a.X, b.Y-a.Y)
		if segLen < 1e-6 {
			continue
		}
		pos := 0.0
		for pos < segLen {
			step := min(rem, segLen-pos)
			nextPos := pos + step
			t := nextPos / segLen
			p := Pt{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
			if drawing {
				cur = append(cur, p)
			}
			rem -= step
			pos = nextPos
			if rem <= 1e-6 {
				if drawing {
					if len(cur) >= 2 {
						out = append(out, cur)
					}
					cur = nil
					drawing = false
					rem = offLen
				} else {
					drawing = true
					rem = onLen
					cur = []Pt{p}
				}
			}
		}
	}
	if drawing && len(cur) >= 2 {
		out = append(out, cur)
	}
	return out
}

func escapeXML(s string) string {
	if !strings.ContainsAny(s, "&<>\"'\t\n\r") {
		return s
	}
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s)) //nolint:errcheck // bytes.Buffer writes never fail
	return b.String()
}
