package render

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

// Theme holds Gamma light or dark design tokens matching
// ui/packages/insights/src/gamma/gamma-theme.module.css and status-tokens.json.
type Theme struct {
	Name string
	Dark bool

	Page       color.NRGBA
	Bg         color.NRGBA
	Surface    color.NRGBA
	Surface2   color.NRGBA
	Border     color.NRGBA
	Ink        color.NRGBA
	Muted      color.NRGBA
	Accent     color.NRGBA
	AccentText color.NRGBA
	AccentSoft color.NRGBA
	Grid       color.NRGBA
	Axis       color.NRGBA
	Empty      color.NRGBA

	StatusOK           color.NRGBA
	StatusOKSoft       color.NRGBA
	StatusOKText       color.NRGBA
	StatusInfo         color.NRGBA
	StatusInfoSoft     color.NRGBA
	StatusInfoText     color.NRGBA
	StatusWarning      color.NRGBA
	StatusWarningSoft  color.NRGBA
	StatusWarningText  color.NRGBA
	StatusCritical     color.NRGBA
	StatusCriticalSoft color.NRGBA
	StatusCriticalText color.NRGBA
	StatusUnknown      color.NRGBA
	StatusUnknownSoft  color.NRGBA
	StatusUnknownText  color.NRGBA

	// Filled status cells: calmer than the marks, so a wall of healthy cells stays quiet.
	CellOK, CellOKOn             color.NRGBA
	CellWarning, CellWarningOn   color.NRGBA
	CellCritical, CellCriticalOn color.NRGBA

	Series [8]color.NRGBA
}

// ThemeFor returns the canonical Gamma theme ("dark" or "light").
func ThemeFor(name string) Theme {
	if strings.EqualFold(name, "light") {
		return lightTheme
	}
	return darkTheme
}

var lightTheme = Theme{
	Name:               "light",
	Dark:               false,
	Page:               mustHex("#f7f7f5"),
	Bg:                 mustHex("#f7f7f5"),
	Surface:            mustHex("#f3f2ef"),
	Surface2:           mustHex("#efeeea"),
	Border:             mustHex("#d2d2d1"),
	Ink:                mustHex("#0f1115"),
	Muted:              mustHex("#5f636b"),
	Accent:             mustHex("#0f1115"),
	AccentText:         mustHex("#2f5e8a"),
	AccentSoft:         mustHex("#e4eef8"),
	Grid:               mustHex("#e2e1de"),
	Axis:               mustHex("#5f636b"),
	Empty:              mustHex("#f1f0ed"),
	StatusOK:           mustHex("#4b9864"),
	StatusOKSoft:       mustHex("#e5f2e8"),
	StatusOKText:       mustHex("#2f6b3f"),
	StatusInfo:         mustHex("#6a63b0"),
	StatusInfoSoft:     mustHex("#e9e8f6"),
	StatusInfoText:     mustHex("#4a438f"),
	StatusWarning:      mustHex("#986111"),
	StatusWarningSoft:  mustHex("#faf5e8"),
	StatusWarningText:  mustHex("#6e4a0d"),
	StatusCritical:     mustHex("#7f0a12"),
	StatusCriticalSoft: mustHex("#fff0ec"),
	StatusCriticalText: mustHex("#7f0a12"),
	StatusUnknown:      mustHex("#5f636b"),
	StatusUnknownSoft:  mustHex("#efeeea"),
	StatusUnknownText:  mustHex("#454a54"),
	CellOK:             mustHex("#d3e4d8"),
	CellOKOn:           mustHex("#0f1115"),
	CellWarning:        mustHex("#e0ad66"),
	CellWarningOn:      mustHex("#0f1115"),
	CellCritical:       mustHex("#9c2f3a"),
	CellCriticalOn:     mustHex("#f7f7f5"),
	Series: [8]color.NRGBA{
		mustHex("#0f1115"), mustHex("#1d5583"), mustHex("#508dc8"), mustHex("#d86a04"),
		mustHex("#21918f"), mustHex("#8d3f85"), mustHex("#fb4124"), mustHex("#8a8a10"),
	},
}

var darkTheme = Theme{
	Name:               "dark",
	Dark:               true,
	Page:               mustHex("#0f1115"),
	Bg:                 mustHex("#0f1115"),
	Surface:            mustHex("#15181e"),
	Surface2:           mustHex("#1f232b"),
	Border:             mustHex("#33363c"),
	Ink:                mustHex("#f2f1ee"),
	Muted:              mustHex("#a3a7af"),
	Accent:             mustHex("#f2f1ee"),
	AccentText:         mustHex("#9dc1e4"),
	AccentSoft:         mustHex("#1b2a3a"),
	Grid:               mustHex("#23272f"),
	Axis:               mustHex("#a3a7af"),
	Empty:              mustHex("#14171c"),
	StatusOK:           mustHex("#498a5c"),
	StatusOKSoft:       mustHex("#1c3126"),
	StatusOKText:       mustHex("#83b69b"),
	StatusInfo:         mustHex("#8f86dc"),
	StatusInfoSoft:     mustHex("#24223c"),
	StatusInfoText:     mustHex("#bdb7f3"),
	StatusWarning:      mustHex("#cb9742"),
	StatusWarningSoft:  mustHex("#352f20"),
	StatusWarningText:  mustHex("#dec48b"),
	StatusCritical:     mustHex("#ffd4cc"),
	StatusCriticalSoft: mustHex("#3c2522"),
	StatusCriticalText: mustHex("#f29c8e"),
	StatusUnknown:      mustHex("#757a83"),
	StatusUnknownSoft:  mustHex("#1f232b"),
	StatusUnknownText:  mustHex("#b9bcc2"),
	CellOK:             mustHex("#1f3a29"),
	CellOKOn:           mustHex("#f2f1ee"),
	CellWarning:        mustHex("#8a6328"),
	CellWarningOn:      mustHex("#f2f1ee"),
	CellCritical:       mustHex("#9c3a45"),
	CellCriticalOn:     mustHex("#f2f1ee"),
	Series: [8]color.NRGBA{
		mustHex("#a1a6b4"), mustHex("#4f8ac2"), mustHex("#9dc1e4"), mustHex("#ea7615"),
		mustHex("#06a19e"), mustHex("#b968b0"), mustHex("#f1593b"), mustHex("#a2a215"),
	},
}

// namedPalettes mirrors NAMED_PALETTES in ui/packages/insights/src/series-palette.ts.
var namedPalettes = map[string][8]color.NRGBA{
	"paprika": {
		mustHex("#b65332"), mustHex("#0c8d9e"), mustHex("#476e04"), mustHex("#6d4ad1"),
		mustHex("#d98219"), mustHex("#c74878"), mustHex("#2d7a9c"), mustHex("#8f6c1a"),
	},
	"ocean": {
		mustHex("#0ea5e9"), mustHex("#06b6d4"), mustHex("#3b82f6"), mustHex("#14b8a6"),
		mustHex("#6366f1"), mustHex("#0284c7"), mustHex("#2dd4bf"), mustHex("#38bdf8"),
	},
	"ember": {
		mustHex("#e86518"), mustHex("#d97706"), mustHex("#e11d48"), mustHex("#f59e0b"),
		mustHex("#b65332"), mustHex("#f97316"), mustHex("#be123c"), mustHex("#fbbf24"),
	},
	"forest": {
		mustHex("#16a34a"), mustHex("#0d9488"), mustHex("#65a30d"), mustHex("#059669"),
		mustHex("#84cc16"), mustHex("#0891b2"), mustHex("#22c55e"), mustHex("#4d7c0f"),
	},
	"vivid": {
		mustHex("#06b6d4"), mustHex("#8b5cf6"), mustHex("#f43f5e"), mustHex("#10b981"),
		mustHex("#f59e0b"), mustHex("#3b82f6"), mustHex("#ec4899"), mustHex("#84cc16"),
	},
	"mono": {
		mustHex("#2563eb"), mustHex("#4f46e5"), mustHex("#64748b"), mustHex("#0f766e"),
		mustHex("#475569"), mustHex("#334155"), mustHex("#0284c7"), mustHex("#94a3b8"),
	},
}

// SeriesColor returns the categorical series color for an index and optional palette name.
func (t Theme) SeriesColor(index int, palette string) color.NRGBA {
	slot := ((index % 8) + 8) % 8
	if p, ok := namedPalettes[strings.ToLower(strings.TrimSpace(palette))]; ok {
		return p[slot]
	}
	return t.Series[slot]
}

// StatusColors returns (mark, softBg, text) for a status token name.
func (t Theme) StatusColors(status string) (mark, soft, text color.NRGBA) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ok", "healthy", "meeting", "fresh", "pass", "passed", "good":
		return t.StatusOK, t.StatusOKSoft, t.StatusOKText
	case "warning", "warn", "at_risk", "degraded", "stale":
		return t.StatusWarning, t.StatusWarningSoft, t.StatusWarningText
	case "critical", "error", "err", "failed", "breaching", "danger", "bad":
		return t.StatusCritical, t.StatusCriticalSoft, t.StatusCriticalText
	case "info":
		return t.StatusInfo, t.StatusInfoSoft, t.StatusInfoText
	default:
		return t.StatusUnknown, t.StatusUnknownSoft, t.StatusUnknownText
	}
}

var rampStops = map[string][]color.NRGBA{
	"viridis":       {mustHex("#440154"), mustHex("#3b528b"), mustHex("#21918c"), mustHex("#5ec962"), mustHex("#fde725")},
	"thermal":       {mustHex("#1a2b4c"), mustHex("#5b3b8c"), mustHex("#c84630"), mustHex("#e98a15"), mustHex("#f6d746")},
	"ocean":         {mustHex("#dbeafe"), mustHex("#60a5fa"), mustHex("#2563eb"), mustHex("#1d4ed8"), mustHex("#0f172a")},
	"emerald":       {mustHex("#d1fae5"), mustHex("#6ee7b7"), mustHex("#10b981"), mustHex("#047857"), mustHex("#064e3b")},
	"plasma":        {mustHex("#0d0887"), mustHex("#7e03a8"), mustHex("#cc4778"), mustHex("#f89540"), mustHex("#f0f921")},
	"paprika-light": {mustHex("#eef4fa"), mustHex("#b4cfe7"), mustHex("#8db4d8"), mustHex("#5689b8"), mustHex("#2f5e8a"), mustHex("#1b3752")},
	"paprika-dark":  {mustHex("#142130"), mustHex("#24405c"), mustHex("#3b6c98"), mustHex("#5f8fbc"), mustHex("#9dc1e4"), mustHex("#e9f2fa")},
}

// SampleRamp samples a smooth color along one of the 6 canonical Insights density ramps.
func (t Theme) SampleRamp(ramp string, ratio float64) color.NRGBA {
	key := strings.ToLower(strings.TrimSpace(ramp))
	if key == "" || key == "paprika" {
		if t.Dark {
			key = "paprika-dark"
		} else {
			key = "paprika-light"
		}
	}
	stops, ok := rampStops[key]
	if !ok {
		if t.Dark {
			stops = rampStops["paprika-dark"]
		} else {
			stops = rampStops["paprika-light"]
		}
	}
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		ratio = 0
	}
	ratio = clamp01(ratio)
	pos := ratio * float64(len(stops)-1)
	lo := int(math.Floor(pos))
	hi := min(len(stops)-1, lo+1)
	return LerpColor(stops[lo], stops[hi], pos-float64(lo))
}

// ParseHexColor parses "#rgb" or "#rrggbb" or "#rrggbbaa".
func ParseHexColor(s string) (color.NRGBA, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "#") {
		return color.NRGBA{}, false
	}
	h := s[1:]
	switch len(h) {
	case 3:
		r, err1 := strconv.ParseUint(h[0:1]+h[0:1], 16, 8)
		g, err2 := strconv.ParseUint(h[1:2]+h[1:2], 16, 8)
		b, err3 := strconv.ParseUint(h[2:3]+h[2:3], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}, true
	case 6:
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{R: uint8((v >> 16) & 0xff), G: uint8((v >> 8) & 0xff), B: uint8(v & 0xff), A: 255}, true
	case 8:
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{R: uint8((v >> 24) & 0xff), G: uint8((v >> 16) & 0xff), B: uint8((v >> 8) & 0xff), A: uint8(v & 0xff)}, true
	default:
		return color.NRGBA{}, false
	}
}

func mustHex(s string) color.NRGBA {
	c, ok := ParseHexColor(s)
	if !ok {
		panic("invalid hex color: " + s)
	}
	return c
}

// WithAlpha returns c with alpha scaled to [0, 1].
func WithAlpha(c color.NRGBA, alpha float64) color.NRGBA {
	a := clamp01(alpha)
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(math.Round(a * 255))}
}

// LerpColor linearly interpolates between two colors.
func LerpColor(a, b color.NRGBA, t float64) color.NRGBA {
	t = clamp01(t)
	lerp := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t))
	}
	return color.NRGBA{R: lerp(a.R, b.R), G: lerp(a.G, b.G), B: lerp(a.B, b.B), A: lerp(a.A, b.A)}
}

// ContrastInk picks high-contrast dark or light ink for text drawn on bg.
func ContrastInk(bg color.NRGBA) color.NRGBA {
	lin := func(ch uint8) float64 {
		v := float64(ch) / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	lum := 0.2126*lin(bg.R) + 0.7152*lin(bg.G) + 0.0722*lin(bg.B)
	if lum > 0.36 {
		return color.NRGBA{R: 16, G: 24, B: 30, A: 255}
	}
	return color.NRGBA{R: 244, G: 248, B: 250, A: 255}
}

const hexDigits = "0123456789abcdef"

// SVGColor formats c for SVG fill/stroke attributes.
func SVGColor(c color.NRGBA) string {
	if c.A == 255 {
		var buf [7]byte
		buf[0] = '#'
		buf[1] = hexDigits[c.R>>4]
		buf[2] = hexDigits[c.R&0x0f]
		buf[3] = hexDigits[c.G>>4]
		buf[4] = hexDigits[c.G&0x0f]
		buf[5] = hexDigits[c.B>>4]
		buf[6] = hexDigits[c.B&0x0f]
		return string(buf[:])
	}
	var buf [32]byte
	b := append(buf[:0], "rgba("...)
	b = strconv.AppendUint(b, uint64(c.R), 10)
	b = append(b, ',')
	b = strconv.AppendUint(b, uint64(c.G), 10)
	b = append(b, ',')
	b = strconv.AppendUint(b, uint64(c.B), 10)
	b = append(b, ',')
	b = strconv.AppendFloat(b, float64(c.A)/255.0, 'f', 3, 64)
	b = append(b, ')')
	return string(b)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
