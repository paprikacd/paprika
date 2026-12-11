package render

import (
	"strings"
	"testing"
)

func TestMemoryRequestLedgerNativeRender(t *testing.T) {
	const mib = 1024 * 1024
	const ts = 1794393000000.0
	dash := Dashboard{
		ID:    "study-07",
		Title: "Memory request comparison",
		Widgets: []Widget{
			{
				ID:       "w-mem",
				Title:    "Memory request comparison",
				Type:     "plugin",
				PluginID: "kubernetes-resource-bars",
				Layout:   Layout{X: 0, Y: 0, W: 12, H: 8},
				Config: map[string]any{
					"displayMode":     "memory-request-ledger",
					"scaleMaxPercent": 500,
				},
				Data: WidgetData{
					State: "ready",
					Series: []Series{
						{
							Name:   "memory-usage",
							Labels: map[string]string{"signal": "memory-usage", "pod": "telemetry-exporter-78d94f86c5-k2v9x", "namespace": "observability"},
							Last:   &Sample{Timestamp: ts, Value: 942 * mib},
						},
						{
							Name:   "memory-request",
							Labels: map[string]string{"signal": "memory-request", "pod": "telemetry-exporter-78d94f86c5-k2v9x", "namespace": "observability"},
							Last:   &Sample{Timestamp: ts, Value: 200 * mib},
						},
						{
							Name:   "memory-usage",
							Labels: map[string]string{"signal": "memory-usage", "pod": "idle-worker-648f9d87b6-t5n2v", "namespace": "commerce"},
							Last:   &Sample{Timestamp: ts, Value: 0},
						},
						{
							Name:   "memory-request",
							Labels: map[string]string{"signal": "memory-request", "pod": "idle-worker-648f9d87b6-t5n2v", "namespace": "commerce"},
							Last:   &Sample{Timestamp: ts, Value: 400 * mib},
						},
						{
							Name:   "memory-usage",
							Labels: map[string]string{"signal": "memory-usage", "pod": "queue-runner-5c9f86d7d8-p7m3q", "namespace": "jobs"},
							Last:   &Sample{Timestamp: ts, Value: 304 * mib},
						},
						{
							Name:   "memory-usage",
							Labels: map[string]string{"signal": "memory-usage", "pod": "batch-worker-76c8b97f46-v2k9m", "namespace": "jobs"},
							Last:   &Sample{Timestamp: ts, Value: 128 * mib},
						},
						{
							Name:   "memory-request",
							Labels: map[string]string{"signal": "memory-request", "pod": "batch-worker-76c8b97f46-v2k9m", "namespace": "jobs"},
							Last:   &Sample{Timestamp: ts, Value: 0},
						},
						{
							Name:   "memory-request",
							Labels: map[string]string{"signal": "memory-request", "pod": "cache-reader-55b9f7846d-h6w2n", "namespace": "cache"},
							Last:   &Sample{Timestamp: ts, Value: 256 * mib},
						},
					},
				},
			},
		},
	}

	res, err := Render(dash, Request{Format: "svg", Width: 960, Height: 480, Theme: "light"})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	svg := string(res.Data)
	for _, want := range []string{
		"Request is not a memory limit",
		"471.0%",
		"0.0%",
		"Above request",
		"Observed zero",
		"Request absent",
		"Zero request",
		"Usage unavailable",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("expected native SVG to contain %q", want)
		}
	}
}
