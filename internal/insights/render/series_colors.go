package render

import (
	"encoding/json"
	"image/color"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// seriesRoleSlot mirrors SERIES_ROLE_SLOT in ui/packages/insights/src/series-palette.ts (0-based).
var seriesRoleSlot = map[string]int{
	"traffic":      5,
	"success":      4,
	"client-error": 3,
	"server-error": 6,
	"p50":          2,
	"p95":          0,
	"p99":          1,
}

var (
	wellKnownStatusLabels     = []string{"status", "status_code", "http_status", "http_status_code", "response_code"}
	wellKnownPercentileLabels = []string{"quantile", "percentile"}
	statusClassPattern        = regexp.MustCompile(`^(?i)([245])xx$`)
	percentileNamePattern     = regexp.MustCompile(`^(?i)p(50|95|99)$`)
	genericSeriesPattern      = regexp.MustCompile(`^(Value|Series \d+)$`)
)

// AssignSeriesColors assigns one deterministic color per series using the exact
// algorithm in ui/packages/insights/src/series-colors.ts:
//   - "index" mode: authored rule -> widget color (slot 0) -> palette[index%8]
//   - "name" mode (default): identity-ordered FNV-1a + fmix32 hashing with collision stepping,
//     preceded by authored seriesColors rules, well-known status/percentile label roles,
//     single-series widget color, a lone series and generic series at slot 0.
func AssignSeriesColors(t Theme, w Widget, series []Series) []color.NRGBA {
	if len(series) == 0 {
		return nil
	}
	rules := effectiveSeriesRules(w)
	palette := w.Options.Palette
	widgetCol, hasWidgetCol := ParseHexColor(w.Color)

	mode := w.Options.SeriesColorMode
	if mode == "" {
		mode = "name"
	}

	if mode == "index" {
		out := make([]color.NRGBA, len(series))
		for i, s := range series {
			if col, ok := matchRuleColor(t, s.Labels, rules, palette); ok {
				out[i] = col
				continue
			}
			if i == 0 && hasWidgetCol {
				out[i] = widgetCol
				continue
			}
			out[i] = t.SeriesColor(i, palette)
		}
		return out
	}

	type orderItem struct {
		index    int
		identity string
		labels   string
	}
	order := make([]orderItem, len(series))
	for i, s := range series {
		order[i] = orderItem{
			index:    i,
			identity: seriesIdentity(s),
			labels:   canonicalLabelsJSON(s.Labels),
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].identity != order[j].identity {
			return order[i].identity < order[j].identity
		}
		if order[i].labels != order[j].labels {
			return order[i].labels < order[j].labels
		}
		return order[i].index < order[j].index
	})

	choices := make([]color.NRGBA, len(series))
	assigned := make([]bool, len(series))
	taken := make(map[int]bool, 8)

	// 1. Authored rules and well-known label roles first (reserving their role slot).
	for _, it := range order {
		s := series[it.index]
		if rule, ok := matchingSeriesRule(s.Labels, rules); ok {
			if col, ok := ParseHexColor(rule.Color); ok {
				choices[it.index] = col
				assigned[it.index] = true
				continue
			}
			if slot, ok := seriesRoleSlot[rule.Role]; ok {
				choices[it.index] = t.SeriesColor(slot, "")
				assigned[it.index] = true
				taken[slot] = true
				continue
			}
		}
		if palette == "" {
			if role := wellKnownSeriesRole(s.Labels); role != "" {
				if slot, ok := seriesRoleSlot[role]; ok {
					choices[it.index] = t.SeriesColor(slot, "")
					assigned[it.index] = true
					taken[slot] = true
				}
			}
		}
	}

	// 2. Single-series widget color override.
	if hasWidgetCol && len(series) == 1 && !assigned[0] {
		choices[0] = widgetCol
		assigned[0] = true
	}

	// 3. A lone series is the lead one, so it takes the ink slot whatever its name.
	if len(series) == 1 && !assigned[0] {
		choices[0] = t.SeriesColor(0, palette)
		assigned[0] = true
	}

	// 4. Generic/unlabelled series take slot 0.
	for _, it := range order {
		if assigned[it.index] || !isGenericSeries(series[it.index]) {
			continue
		}
		choices[it.index] = t.SeriesColor(0, palette)
		assigned[it.index] = true
		taken[0] = true
	}

	// 5. Deterministic FNV-1a + fmix32 hash with free-slot stepping.
	for _, it := range order {
		if assigned[it.index] {
			continue
		}
		home := identitySlot(it.identity)
		slot := home
		for step := 0; step < 8 && taken[slot]; step++ {
			slot = (slot + 1) % 8
		}
		if taken[slot] {
			slot = home
		}
		taken[slot] = true
		choices[it.index] = t.SeriesColor(slot, palette)
		assigned[it.index] = true
	}
	return choices
}

func effectiveSeriesRules(w Widget) []SeriesColorRule {
	if rawRules, ok := w.Config["seriesColors"]; ok && rawRules != nil {
		if data, err := json.Marshal(rawRules); err == nil {
			var parsed []SeriesColorRule
			if json.Unmarshal(data, &parsed) == nil && len(parsed) > 0 {
				return parsed
			}
		}
	}
	return w.Options.SeriesColors
}

func matchingSeriesRule(labels map[string]string, rules []SeriesColorRule) (SeriesColorRule, bool) {
	if len(labels) == 0 || len(rules) == 0 {
		return SeriesColorRule{}, false
	}
	for _, rule := range rules {
		if v, ok := labels[rule.Label]; ok && v == rule.Value {
			return rule, true
		}
	}
	return SeriesColorRule{}, false
}

func matchRuleColor(t Theme, labels map[string]string, rules []SeriesColorRule, _ string) (color.NRGBA, bool) {
	rule, ok := matchingSeriesRule(labels, rules)
	if !ok {
		return color.NRGBA{}, false
	}
	if col, ok := ParseHexColor(rule.Color); ok {
		return col, true
	}
	if slot, ok := seriesRoleSlot[rule.Role]; ok {
		return t.SeriesColor(slot, ""), true
	}
	return color.NRGBA{}, false
}

func wellKnownSeriesRole(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	for _, key := range wellKnownStatusLabels {
		if val, ok := labels[key]; ok {
			if m := statusClassPattern.FindStringSubmatch(val); len(m) == 2 {
				switch m[1] {
				case "2":
					return "success"
				case "4":
					return "client-error"
				case "5":
					return "server-error"
				}
			}
		}
	}
	for _, key := range wellKnownPercentileLabels {
		val, ok := labels[key]
		if !ok {
			continue
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
			if key == "quantile" {
				switch f {
				case 0.5:
					return "p50"
				case 0.95:
					return "p95"
				case 0.99:
					return "p99"
				}
			} else {
				switch f {
				case 50:
					return "p50"
				case 95:
					return "p95"
				case 99:
					return "p99"
				}
			}
		}
		if m := percentileNamePattern.FindStringSubmatch(val); len(m) == 2 {
			return "p" + m[1]
		}
	}
	return ""
}

func identityLabelText(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if k != "__name__" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(labels[k])
	}
	return b.String()
}

func seriesIdentity(s Series) string {
	if s.ID != "" {
		return s.ID
	}
	if txt := identityLabelText(s.Labels); txt != "" {
		return txt
	}
	return s.Name
}

func isGenericSeries(s Series) bool {
	if s.ID != "" {
		return false
	}
	if identityLabelText(s.Labels) != "" {
		return false
	}
	return s.Name == "" || genericSeriesPattern.MatchString(s.Name)
}

func canonicalLabelsJSON(labels map[string]string) string {
	if len(labels) == 0 {
		return "[]"
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([][2]string, len(keys))
	for i, k := range keys {
		pairs[i] = [2]string{k, labels[k]}
	}
	raw, err := json.Marshal(pairs)
	if err != nil {
		return ""
	}
	return string(raw)
}

// fnv1a32 matches fnv1a32 in ui/packages/insights/src/series-colors.ts.
func fnv1a32(text string) uint32 {
	var hash uint32 = 0x811c9dc5
	for i := 0; i < len(text); i++ {
		hash ^= uint32(text[i])
		hash *= 0x01000193
	}
	return hash
}

func fmix32(h uint32) uint32 {
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return h
}

func identitySlot(identity string) int {
	return int(fmix32(fnv1a32(identity)) % 8)
}
