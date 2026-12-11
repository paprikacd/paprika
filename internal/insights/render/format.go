package render

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// FormatValue formats a numeric reading according to its Insights unit and optional decimals.
func FormatValue(v float64, unit string, decimals *int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	u := strings.TrimSpace(unit)
	abs := math.Abs(v)

	switch u {
	case "%", "percent":
		d := autoDecimals(abs, decimals, 1)
		return fmt.Sprintf("%.*f%%", d, v)
	case "ms":
		if abs >= 1000 {
			return fmt.Sprintf("%.*f s", autoDecimals(abs/1000, decimals, 2), v/1000)
		}
		if abs > 0 && abs < 1 {
			return fmt.Sprintf("%.*f µs", autoDecimals(abs*1000, decimals, 0), v*1000)
		}
		return fmt.Sprintf("%.*f ms", autoDecimals(abs, decimals, 1), v)
	case "s", "sec", "seconds":
		if abs > 0 && abs < 1 {
			return fmt.Sprintf("%.*f ms", autoDecimals(abs*1000, decimals, 1), v*1000)
		}
		return fmt.Sprintf("%.*f s", autoDecimals(abs, decimals, 2), v)
	case "us", "µs", "μs":
		if abs >= 1000 {
			return fmt.Sprintf("%.*f ms", autoDecimals(abs/1000, decimals, 1), v/1000)
		}
		return fmt.Sprintf("%.*f µs", autoDecimals(abs, decimals, 0), v)
	case "ns":
		if abs >= 1e6 {
			return fmt.Sprintf("%.*f ms", autoDecimals(abs/1e6, decimals, 1), v/1e6)
		}
		if abs >= 1e3 {
			return fmt.Sprintf("%.*f µs", autoDecimals(abs/1e3, decimals, 1), v/1e3)
		}
		return fmt.Sprintf("%.*f ns", autoDecimals(abs, decimals, 0), v)
	case "B", "bytes", "B/s", "bytes/s":
		suffix := ""
		if strings.HasSuffix(u, "/s") {
			suffix = "/s"
		}
		units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
		idx := 0
		val := v
		for math.Abs(val) >= 1024 && idx < len(units)-1 {
			val /= 1024
			idx++
		}
		return fmt.Sprintf("%.*f %s%s", autoDecimals(math.Abs(val), decimals, 1), val, units[idx], suffix)
	case "KiB", "MiB", "GiB", "TiB":
		units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
		idx := 0
		for i, name := range units {
			if name == u {
				idx = i
				break
			}
		}
		val := v
		for math.Abs(val) >= 1024 && idx < len(units)-1 {
			val /= 1024
			idx++
		}
		return fmt.Sprintf("%.*f %s", autoDecimals(math.Abs(val), decimals, 1), val, units[idx])
	}

	// Rate or count scaling (e.g. req/s, ops/s, /s, or plain counts).
	scaled, prefix := scaleCount(v)
	d := autoDecimals(math.Abs(scaled), decimals, 1)
	if prefix == "" && decimals == nil && math.Abs(v-math.Round(v)) < 1e-6 && abs < 1000 {
		d = 0
	}
	num := formatWithCommas(scaled, d)
	if u == "" {
		return num + prefix
	}
	if strings.HasPrefix(u, "/") {
		return num + prefix + u
	}
	if prefix != "" {
		return num + prefix + " " + u
	}
	return num + " " + u
}

// FormatAxisTick returns a compact label suitable for Y-axis ticks.
func FormatAxisTick(v float64, unit string) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if math.Abs(v) < 1e-12 {
		v = 0
	}
	u := strings.TrimSpace(unit)
	switch u {
	case "%", "percent":
		if math.Abs(v-math.Round(v)) < 1e-4 {
			return fmt.Sprintf("%.0f%%", v)
		}
		return fmt.Sprintf("%.1f%%", v)
	case "ms":
		if math.Abs(v) >= 1000 {
			return trimZeros(fmt.Sprintf("%.1f", v/1000)) + "s"
		}
		return trimZeros(fmt.Sprintf("%.1f", v)) + "ms"
	case "s", "sec", "seconds":
		if math.Abs(v) > 0 && math.Abs(v) < 1 {
			return trimZeros(fmt.Sprintf("%.0f", v*1000)) + "ms"
		}
		return trimZeros(fmt.Sprintf("%.1f", v)) + "s"
	case "B", "bytes", "B/s", "bytes/s":
		suffix := ""
		if strings.HasSuffix(u, "/s") {
			suffix = "/s"
		}
		units := []string{"B", "K", "M", "G", "T"}
		idx := 0
		val := v
		for math.Abs(val) >= 1024 && idx < len(units)-1 {
			val /= 1024
			idx++
		}
		return trimZeros(fmt.Sprintf("%.1f", val)) + units[idx] + suffix
	}
	scaled, prefix := scaleCount(v)
	return trimZeros(fmt.Sprintf("%.1f", scaled)) + prefix
}

// FormatTimestamp renders a concise X-axis time tick for a Unix millisecond timestamp.
func FormatTimestamp(ms float64, spanMs float64) string {
	t := time.UnixMilli(int64(ms)).UTC()
	switch {
	case spanMs > 36*3600*1000:
		return t.Format("Jan 02")
	case spanMs > 18*3600*1000:
		return t.Format("01/02 15:04")
	case spanMs <= 5*60*1000:
		return t.Format("15:04:05")
	default:
		return t.Format("15:04")
	}
}

// NiceTicks computes clean round axis bounds and ticks using Heckbert's nice-number algorithm.
func NiceTicks(minV, maxV float64, targetTicks int) (float64, float64, []float64) {
	if targetTicks < 2 {
		targetTicks = 4
	}
	if math.IsNaN(minV) || math.IsInf(minV, 0) {
		minV = 0
	}
	if math.IsNaN(maxV) || math.IsInf(maxV, 0) {
		maxV = 1
	}
	if minV > maxV {
		minV, maxV = maxV, minV
	}
	if math.Abs(maxV-minV) < 1e-12 {
		if minV == 0 {
			maxV = 1
		} else {
			pad := math.Abs(minV) * 0.2
			minV -= pad
			maxV += pad
		}
	}
	rng := niceNum(maxV-minV, false)
	step := niceNum(rng/float64(targetTicks-1), true)
	niceMin := math.Floor(minV/step) * step
	niceMax := math.Ceil(maxV/step) * step
	if niceMin > minV {
		niceMin -= step
	}
	if niceMax < maxV {
		niceMax += step
	}
	var ticks []float64
	for v := niceMin; v <= niceMax+step*0.25; v += step {
		if math.Abs(v) < step*1e-9 {
			v = 0
		}
		ticks = append(ticks, v)
		if len(ticks) > 12 {
			break
		}
	}
	return niceMin, niceMax, ticks
}

func niceNum(x float64, round bool) float64 {
	if x <= 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return 1
	}
	exp := math.Floor(math.Log10(x))
	f := x / math.Pow(10, exp)
	var nf float64
	if round {
		switch {
		case f < 1.5:
			nf = 1
		case f < 3:
			nf = 2
		case f < 7:
			nf = 5
		default:
			nf = 10
		}
	} else {
		switch {
		case f <= 1:
			nf = 1
		case f <= 2:
			nf = 2
		case f <= 5:
			nf = 5
		default:
			nf = 10
		}
	}
	return nf * math.Pow(10, exp)
}

func scaleCount(v float64) (float64, string) {
	abs := math.Abs(v)
	switch {
	case abs >= 1e12:
		return v / 1e12, "T"
	case abs >= 1e9:
		return v / 1e9, "B"
	case abs >= 1e6:
		return v / 1e6, "M"
	case abs >= 1e4:
		return v / 1e3, "K"
	default:
		return v, ""
	}
}

func autoDecimals(abs float64, explicit *int, fallback int) int {
	if explicit != nil {
		return min(max(*explicit, 0), 6)
	}
	switch {
	case abs == 0:
		return 0
	case abs >= 100:
		return 0
	case abs >= 10:
		return min(fallback, 1)
	case abs >= 1:
		return max(fallback, 1)
	default:
		return 2
	}
}

func formatWithCommas(v float64, decimals int) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	whole, frac, hasFrac := strings.Cut(s, ".")
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	for i, ch := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(ch)
	}
	if hasFrac {
		out.WriteByte('.')
		out.WriteString(frac)
	}
	return out.String()
}

func trimZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}

func formatCell(v any, unit string) string {
	if v == nil {
		return "—"
	}
	switch x := v.(type) {
	case float64:
		if unit != "" {
			return FormatValue(x, unit, nil)
		}
		if math.Abs(x-math.Round(x)) < 1e-6 && math.Abs(x) < 1e7 {
			return formatWithCommas(x, 0)
		}
		return FormatValue(x, "", nil)
	case int:
		return formatWithCommas(float64(x), 0)
	case int64:
		return formatWithCommas(float64(x), 0)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
