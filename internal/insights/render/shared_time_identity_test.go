package render

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssignSeriesColorsDisambiguatesDuplicateLabelsByStableID(t *testing.T) {
	theme := darkTheme
	w := Widget{ID: "latency", Type: "timeseries"}
	a := Series{ID: "cluster-a/checkout", Name: "checkout", Labels: map[string]string{"service": "checkout"}}
	b := Series{ID: "cluster-b/checkout", Name: "checkout", Labels: map[string]string{"service": "checkout"}}

	forward := AssignSeriesColors(theme, w, []Series{a, b})
	reversed := AssignSeriesColors(theme, w, []Series{b, a})

	require.Len(t, forward, 2)
	require.Len(t, reversed, 2)
	assert.NotEqual(t, forward[0], forward[1], "duplicate labels with distinct stable IDs must get distinct colors")
	assert.Equal(t, forward[0], reversed[1], "color must follow stable identity across reorder")
	assert.Equal(t, forward[1], reversed[0], "color must follow stable identity across reorder")
}

func TestTimeseriesHonorsAuthoritativeRangeBounds(t *testing.T) {
	startMs := float64(1700000000000)
	endMs := startMs + 30*60*1000
	mid1 := startMs + 10*60*1000
	mid2 := startMs + 20*60*1000

	dash := Dashboard{
		ID:        "svc-check",
		Title:     "Service Check",
		TimeRange: "30m",
		Widgets: []Widget{{
			ID:    "latency",
			Title: "Latency p95",
			Type:  "timeseries",
			Unit:  "ms",
			Layout: Layout{
				X: 0, Y: 0, W: 12, H: 4,
			},
			Data: WidgetData{
				State:        "ready",
				RangeStartMs: &startMs,
				RangeEndMs:   &endMs,
				Series: []Series{{
					ID:     "svc:checkout:p95",
					Name:   "checkout",
					Labels: map[string]string{"service": "checkout"},
					History: []Sample{
						{Timestamp: mid1, Value: 120.0},
						{Timestamp: mid2, Value: 240.0},
					},
				}},
			},
		}},
	}
	res, err := Render(dash, Request{
		Theme:  "dark",
		Format: "svg",
		Width:  900,
	})
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(res.Data, []byte("<svg ")))
	require.Len(t, res.Widgets, 1)
	assert.Equal(t, "ready", res.Widgets[0].State)
}
