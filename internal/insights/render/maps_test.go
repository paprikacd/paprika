package render

import (
	"bytes"
	"encoding/xml"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestWorldLandOutlineMatchesTypeScriptSource guarantees the embedded Natural Earth
// 1:110m landmass outline in Go never drifts from ui/packages/insights/src/plugins/world-land.ts.
func TestWorldLandOutlineMatchesTypeScriptSource(t *testing.T) {
	tsRaw, err := os.ReadFile(filepath.Join("..", "..", "..", "ui", "packages", "insights", "src", "plugins", "world-land.ts"))
	require.NoError(t, err)
	re := regexp.MustCompile(`export const worldLandPath = "([^"]+)"`)
	m := re.FindSubmatch(tsRaw)
	require.Len(t, m, 2, "worldLandPath literal not found in world-land.ts")
	require.Equal(t, string(m[1]), strings.TrimSpace(worldLandPathRaw),
		"internal/insights/render/world_land.txt drifted from ui/packages/insights/src/plugins/world-land.ts")

	polys := loadWorldLandPolygons()
	require.GreaterOrEqual(t, len(polys), 120, "expected Natural Earth 1:110m land polygons")
}

// TestMapRegionsMatchTypeScriptSource verifies every MapRegionId declared in
// ui/packages/insights/src/map-regions.ts exists in the Go native renderer.
func TestMapRegionsMatchTypeScriptSource(t *testing.T) {
	tsRaw, err := os.ReadFile(filepath.Join("..", "..", "..", "ui", "packages", "insights", "src", "map-regions.ts"))
	require.NoError(t, err)
	re := regexp.MustCompile(`id:\s*"([a-z-]+)"`)
	matches := re.FindAllSubmatch(tsRaw, -1)
	require.NotEmpty(t, matches)
	for _, m := range matches {
		id := string(m[1])
		_, ok := mapRegions[id]
		require.True(t, ok, "map region %q from map-regions.ts is missing from internal/insights/render/maps.go", id)
	}
}

func TestNativeGeographicMapsFullFidelity(t *testing.T) {
	geoRows := [][]any{
		{"Sydney", -33.86, 151.21, 18.4, "ok"},
		{"Melbourne", -37.81, 144.96, 22.1, "ok"},
		{"Frankfurt", 50.11, 8.68, 46.5, "warning"},
		{"London", 51.50, -0.12, 34.0, "ok"},
		{"Virginia", 38.90, -77.04, 29.2, "ok"},
		{"San Francisco", 37.77, -122.42, 41.0, "warning"},
		{"Tokyo", 35.68, 139.69, 58.3, "critical"},
		{"Null Island", 0.0, 0.0, 0.0, "ok"},
		{"Unlocated", nil, nil, 12.0, "unknown"},
	}
	geoCols := []RecordColumn{
		{Key: "location", Type: "string"},
		{Key: "latitude", Type: "number"},
		{Key: "longitude", Type: "number"},
		{Key: "latency_ms", Type: "number"},
		{Key: "status", Type: "string"},
	}

	gridRows := make([][]any, 0, 24)
	for i := 0; i < 24; i++ {
		var val any = float64(10 + i*4)
		if i == 5 {
			val = nil // missing observation stays unknown
		}
		gridRows = append(gridRows, []any{"node-" + string(rune('a'+i)), val})
	}

	trueVal := true
	dash := Dashboard{
		ID:          "maps-full-fidelity",
		Title:       "Geographic Full-Fidelity Showcase",
		Description: "Natural Earth 1:110m land outlines, regional viewports, axial hex bins, honeycomb grids, and density maps.",
		TimeRange:   "6h",
		Widgets: []Widget{
			{
				ID: "conn-editorial", Title: "Global Latency Endpoints (Editorial)", Type: "plugin", PluginID: "connection-map", Unit: "ms",
				Layout: Layout{X: 0, Y: 0, W: 6, H: 5},
				Config: map[string]any{"label": "location", "latitude": "latitude", "longitude": "longitude", "value": "latency_ms", "status": "status", "showGrid": true, "showCoordinates": true},
				Options: WidgetOptions{
					MapStyle: "editorial", MapShowLabels: &trueVal,
					Thresholds: []ThresholdBand{{Value: 0, Status: "ok", Label: "Fast"}, {Value: 40, Status: "warning", Label: "Warm"}, {Value: 55, Status: "critical", Label: "Slow"}},
				},
				Data: WidgetData{State: "ready", Records: &RecordTable{Returned: len(geoRows), Columns: geoCols, Rows: geoRows}},
			},
			{
				ID: "conn-radar-eu", Title: "Europe Edge Mesh (Radar · Europe)", Type: "plugin", PluginID: "connection-map", Unit: "ms",
				Layout:  Layout{X: 6, Y: 0, W: 6, H: 5},
				Config:  map[string]any{"label": "location", "latitude": "latitude", "longitude": "longitude", "value": "latency_ms", "status": "status", "display": "density"},
				Options: WidgetOptions{MapStyle: "radar", MapRegion: "europe", ColorRamp: "viridis"},
				Data:    WidgetData{State: "ready", Records: &RecordTable{Returned: len(geoRows), Columns: geoCols, Rows: geoRows}},
			},
			{
				ID: "hex-global", Title: "Global Latency Hex Bins (Geo Heatmap)", Type: "plugin", PluginID: "geo-heatmap", Unit: "ms",
				Layout:  Layout{X: 0, Y: 5, W: 6, H: 5},
				Config:  map[string]any{"mode": "map", "label": "location", "latitude": "latitude", "longitude": "longitude", "value": "latency_ms", "aggregation": "mean", "radius": 20},
				Options: WidgetOptions{MapStyle: "topo", ColorRamp: "thermal"},
				Data:    WidgetData{State: "ready", Records: &RecordTable{Returned: len(geoRows), Columns: geoCols, Rows: geoRows}},
			},
			{
				ID: "hex-grid", Title: "Fleet Node Honeycomb (Grid Mode)", Type: "plugin", PluginID: "geo-heatmap", Unit: "%",
				Layout:  Layout{X: 6, Y: 5, W: 6, H: 5},
				Config:  map[string]any{"mode": "grid", "label": "node", "value": "util", "gridColumns": 8},
				Options: WidgetOptions{ColorRamp: "cool"},
				Data: WidgetData{State: "ready", Records: &RecordTable{
					Returned: len(gridRows),
					Columns:  []RecordColumn{{Key: "node", Type: "string"}, {Key: "util", Type: "number"}},
					Rows:     gridRows,
				}},
			},
		},
	}

	outDir := os.Getenv("PAPRIKA_WRITE_RENDER_SAMPLES")
	for _, theme := range []string{"dark", "light"} {
		resPNG, err := Render(dash, Request{Theme: theme, Width: 1512, Scale: 2, Chrome: "canvas", Format: "png"})
		require.NoError(t, err)
		require.NotEmpty(t, resPNG.Data)
		img, err := png.Decode(bytes.NewReader(resPNG.Data))
		require.NoError(t, err)
		require.Equal(t, resPNG.PixelWidth, img.Bounds().Dx())
		for _, w := range resPNG.Widgets {
			require.Equal(t, "ready", w.State, "widget %s (%s)", w.ID, theme)
			require.Equal(t, FidelityFull, w.Fidelity, "widget %s (%s)", w.ID, theme)
			require.GreaterOrEqual(t, w.DrawnElements, 4, "widget %s (%s)", w.ID, theme)
		}
		if outDir != "" {
			root, openErr := os.OpenRoot(outDir)
			require.NoError(t, openErr)
			require.NoError(t, root.WriteFile("maps-"+theme+"-2x.png", resPNG.Data, 0o600))
			require.NoError(t, root.Close())
		}

		resSVG, err := Render(dash, Request{Theme: theme, Width: 1512, Scale: 1, Chrome: "canvas", Format: "svg"})
		require.NoError(t, err)
		require.Contains(t, string(resSVG.Data), `fill-rule="evenodd"`, "SVG must emit Natural Earth land paths")
		var doc any
		require.NoError(t, xml.Unmarshal(resSVG.Data, &doc))
	}
}
