package render

import (
	"slices"
	"sort"
)

// ChartPaintFunc draws a single widget's body inside the card's interior rect and returns
// its observed render state ("ready", "empty", or "error").
type ChartPaintFunc func(c *Canvas, t Theme, w Widget, body Rect) string

// ChartSpec declares one registered chart type in the native Go rendering framework.
// Every built-in widget type (6) and every built-in plugin (30) must have an explicit
// ChartSpec entry — enforced at test time against docs/design/insights/dashboard.schema.json,
// widget-plugins.json, and widget-plugin-configs.schema.json.
type ChartSpec struct {
	// ID is the canonical widget type (for BuiltIn=true) or pluginId (for BuiltIn=false).
	ID string
	// BuiltIn distinguishes the 6 core dashboard widget types from the 30 built-in plugins.
	BuiltIn bool
	// DataKind is the expected normalized input kind ("metrics", "records", "traces", or "any").
	// For plugins, conformance_test.go verifies this equals x-dataKind in widget-plugin-configs.schema.json.
	DataKind string
	// Fidelity declares whether this chart has a full native painter or a structured visual summary.
	Fidelity RenderFidelity
	// SupportedOptions lists the dashboard.schema.json options.* fields honored by Paint.
	SupportedOptions []string
	// SupportedConfigKeys lists the plugin config.* properties honored by Paint.
	// conformance_test.go verifies every listed key exists in $defs/<ID>/properties.
	SupportedConfigKeys []string
	// Paint draws the visualization.
	Paint ChartPaintFunc
}

var chartRegistry = map[string]ChartSpec{}

func registerChart(spec ChartSpec) {
	if _, exists := chartRegistry[spec.ID]; exists {
		panic("duplicate native chart renderer registration: " + spec.ID)
	}
	chartRegistry[spec.ID] = spec
}

// LookupChartSpec resolves the registered native renderer for a widget type or plugin ID.
func LookupChartSpec(kind string) (ChartSpec, bool) {
	spec, ok := chartRegistry[kind]
	return spec, ok
}

// AllChartSpecs returns all registered native chart specifications sorted by ID.
func AllChartSpecs() []ChartSpec {
	out := make([]ChartSpec, 0, len(chartRegistry))
	for _, spec := range chartRegistry {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RegisteredChartIDs returns sorted IDs of every registered native chart renderer.
func RegisteredChartIDs() []string {
	specs := AllChartSpecs()
	ids := make([]string, len(specs))
	for i, s := range specs {
		ids[i] = s.ID
	}
	return ids
}

// BuiltInWidgetTypes returns the sorted IDs of the 6 core built-in widget types.
func BuiltInWidgetTypes() []string {
	var ids []string
	for _, s := range AllChartSpecs() {
		if s.BuiltIn {
			ids = append(ids, s.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// RegisteredPluginIDs returns the sorted IDs of every registered built-in plugin renderer.
func RegisteredPluginIDs() []string {
	var ids []string
	for _, s := range AllChartSpecs() {
		if !s.BuiltIn {
			ids = append(ids, s.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func init() {
	// --- 6 Built-in Widget Types ---
	registerChart(ChartSpec{
		ID: "stat", BuiltIn: true, DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions: []string{"background", "textColor", "decimals", "showSparkline", "showStatBar", "sparklinePlacement", "statIcon", "statLabelPosition", "statTone", "palette", "min", "max", "thresholds"},
		Paint:            drawStatWidget,
	})
	registerChart(ChartSpec{
		ID: "timeseries", BuiltIn: true, DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions: []string{"background", "textColor", "decimals", "display", "curve", "lineWidth", "fillOpacity", "showLegend", "legendStats", "showValues", "showGrid", "gridX", "showZeroLine", "gridStyle", "palette", "seriesColors", "seriesColorMode", "stacked", "showPoints", "min", "max", "thresholds", "referenceLines", "xAxisLabel", "yAxisLabel", "axisUnit", "plotInsetLeft", "plotInsetRight"},
		Paint:            drawTimeseriesWidget,
	})
	registerChart(ChartSpec{
		ID: "bar", BuiltIn: true, DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions: []string{"background", "textColor", "decimals", "palette", "seriesColors", "seriesColorMode", "gridStyle", "showGrid", "showValues", "barRadius", "barGap", "min", "max", "thresholds", "resourceLabelTheme"},
		Paint:            drawBarWidget,
	})
	registerChart(ChartSpec{
		ID: "table", BuiltIn: true, DataKind: "any", Fidelity: FidelityFull,
		SupportedOptions: []string{"background", "textColor", "decimals", "cellSize", "tableDisplay", "recordStatusStyle", "colorRamp"},
		Paint:            drawTableWidget,
	})
	registerChart(ChartSpec{
		ID: "traces", BuiltIn: true, DataKind: "traces", Fidelity: FidelityFull,
		SupportedOptions: []string{"background", "textColor", "palette", "colorRamp", "traceView", "traceColorMode", "traceIconMode", "traceIcons"},
		Paint:            drawTracesWidget,
	})
	registerChart(ChartSpec{
		ID: "heatmap", BuiltIn: true, DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions: []string{"background", "textColor", "decimals", "colorRamp", "showValues"},
		Paint:            drawHeatmapWidget,
	})

	// --- 30 Built-in Plugins (1:1 with docs/design/insights/widget-plugins.json) ---
	registerChart(ChartSpec{
		ID: "box-plot", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "gridStyle", "showGrid"},
		SupportedConfigKeys: []string{"category", "min", "q1", "median", "q3", "max", "mean", "outliers", "slaThreshold", "slaLabel", "status"},
		Paint:               drawBoxPlotWidget,
	})
	registerChart(ChartSpec{
		ID: "connection-map", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "colorRamp", "thresholds", "showLegend", "mapStyle", "mapRegion", "mapShowLabels"},
		SupportedConfigKeys: []string{"latitude", "longitude", "label", "value", "status", "showLocations", "maxPoints", "display", "showGrid", "showCoordinates"},
		Paint:               drawConnectionMapWidget,
	})
	registerChart(ChartSpec{
		ID: "directional-traffic", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "curve", "lineWidth", "fillOpacity", "gridStyle", "showGrid", "showLegend"},
		SupportedConfigKeys: []string{"directionLabel", "outboundValue", "symmetricAxis", "maxSeries"},
		Paint:               drawDirectionalTrafficWidget,
	})
	registerChart(ChartSpec{
		ID: "distribution-heatmap", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "colorRamp"},
		SupportedConfigKeys: []string{"bucketLabel", "maxBuckets", "maxColumns"},
		Paint:               drawHeatmapWidget,
	})
	registerChart(ChartSpec{
		ID: "geo-heatmap", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "colorRamp", "palette", "mapStyle", "mapRegion", "mapShowLabels"},
		SupportedConfigKeys: []string{"mode", "latitude", "longitude", "label", "value", "aggregation", "radius", "gridColumns", "maxRecords"},
		Paint:               drawGeoHeatmapWidget,
	})
	registerChart(ChartSpec{
		ID: "histogram", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "barRadius", "gridStyle", "showGrid"},
		SupportedConfigKeys: []string{"bucket", "count", "lower", "upper", "baseline", "showBaseline", "showQuantiles", "slaThreshold", "slaLabel", "xLabel", "yLabel"},
		Paint:               drawHistogramWidget,
	})
	registerChart(ChartSpec{
		ID: "incident-calendar", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "colorRamp"},
		SupportedConfigKeys: []string{"date", "endDate", "value", "label", "status", "months", "colorMode"},
		Paint:               drawCalendarWidget,
	})
	registerChart(ChartSpec{
		ID: "kubernetes-placement", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "colorRamp"},
		SupportedConfigKeys: []string{"groupBy", "resource", "colorBy", "maxNodes", "showPods"},
		Paint:               drawKubernetesPlacementWidget,
	})
	registerChart(ChartSpec{
		ID: "kubernetes-resource-bars", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "barRadius", "thresholds"},
		SupportedConfigKeys: []string{"displayMode", "groupLabel", "maxGroups", "scaleMaxPercent", "showLimits", "showValues"},
		Paint:               drawBarWidget,
	})
	registerChart(ChartSpec{
		ID: "kubernetes-resource-trend", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "display", "curve", "lineWidth", "fillOpacity", "gridStyle", "showGrid", "showLegend", "thresholds", "referenceLines"},
		SupportedConfigKeys: []string{"fill", "showNetwork", "showRequested"},
		Paint:               drawTimeseriesWidget,
	})
	registerChart(ChartSpec{
		ID: "kubernetes-throttle-matrix", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "colorRamp"},
		SupportedConfigKeys: []string{"groupLabel", "rows", "ceiling"},
		Paint:               drawHeatmapWidget,
	})
	registerChart(ChartSpec{
		ID: "lock-tree", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette"},
		SupportedConfigKeys: []string{"id", "parent", "label", "value", "status", "table", "detail", "valueLabel"},
		Paint:               drawLockTreeWidget,
	})
	registerChart(ChartSpec{
		ID: "pie", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "seriesColors", "seriesColorMode", "pieCallout", "showLegend"},
		SupportedConfigKeys: []string{"donut"},
		Paint:               drawPieWidget,
	})
	registerChart(ChartSpec{
		ID: "pipeline-topology", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "pipelineStyle"},
		SupportedConfigKeys: []string{"source", "target", "value", "status", "maxNodes", "maxEdges"},
		Paint:               drawPipelineTopologyWidget,
	})
	registerChart(ChartSpec{
		ID: "record-list", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "recordCardStyle", "recordCardMedia"},
		SupportedConfigKeys: []string{"title", "subtitle", "body", "metric", "status"},
		Paint:               drawRecordListWidget,
	})
	registerChart(ChartSpec{
		ID: "record-matrix", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "colorRamp"},
		SupportedConfigKeys: []string{"x", "y", "value", "min", "max"},
		Paint:               drawRecordMatrixWidget,
	})
	registerChart(ChartSpec{
		ID: "record-table", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "cellSize", "tableDisplay", "recordGaugeMode", "recordStatusStyle", "colorRamp"},
		SupportedConfigKeys: []string{"columns", "density", "pageSize", "rank", "showRowNumbers"},
		Paint:               drawTableWidget,
	})
	registerChart(ChartSpec{
		ID: "record-treemap", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "colorRamp", "treemapSizeBy"},
		SupportedConfigKeys: []string{"label", "value", "group", "colorField", "colorMin", "colorMax"},
		Paint:               drawTreemapWidget,
	})
	registerChart(ChartSpec{
		ID: "records-bar", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "barRadius", "barGap", "gridStyle", "showGrid"},
		SupportedConfigKeys: []string{"x", "y", "group"},
		Paint:               drawBarWidget,
	})
	registerChart(ChartSpec{
		ID: "records-line", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "display", "curve", "lineWidth", "fillOpacity", "gridStyle", "showGrid", "showLegend", "showPoints", "referenceLines"},
		SupportedConfigKeys: []string{"x", "y", "group"},
		Paint:               drawTimeseriesWidget,
	})
	registerChart(ChartSpec{
		ID: "scatter-quadrant", DataKind: "records", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "colorRamp", "gridStyle", "showGrid"},
		SupportedConfigKeys: []string{"x", "y", "size", "label", "group", "color", "xSplit", "ySplit", "xLabel", "yLabel", "quadrantLabels"},
		Paint:               drawScatterQuadrantWidget,
	})
	registerChart(ChartSpec{
		ID: "slo-summary", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions: []string{"decimals", "sloColors"},
		Paint:            drawSLOSummaryWidget,
	})
	registerChart(ChartSpec{
		ID: "small-multiples", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "curve", "lineWidth", "fillOpacity", "min", "max"},
		SupportedConfigKeys: []string{"columns", "maxSeries", "maxPoints"},
		Paint:               drawSmallMultiplesWidget,
	})
	registerChart(ChartSpec{
		ID: "stacked-timeseries", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "curve", "lineWidth", "fillOpacity", "gridStyle", "showGrid", "showLegend", "stacked", "min", "max", "thresholds", "referenceLines"},
		SupportedConfigKeys: []string{"display", "maxSeries", "maxPoints"},
		Paint:               drawTimeseriesWidget,
	})
	registerChart(ChartSpec{
		ID: "status-grid", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "thresholds", "colorRamp"},
		SupportedConfigKeys: []string{"maxSeries"},
		Paint:               drawStatusGridWidget,
	})
	registerChart(ChartSpec{
		ID: "status-history", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "thresholds"},
		SupportedConfigKeys: []string{"labelField", "segmented", "maxSeries", "showTimeAxis"},
		Paint:               drawStatusHistoryWidget,
	})
	registerChart(ChartSpec{
		ID: "streamgraph", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "curve", "fillOpacity", "showLegend"},
		SupportedConfigKeys: []string{"labelField", "maxSeries", "offset"},
		Paint:               drawTimeseriesWidget,
	})
	registerChart(ChartSpec{
		ID: "threshold-gauge", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "palette", "recordGaugeMode", "min", "max", "thresholds"},
		SupportedConfigKeys: []string{"display", "orientation", "segments", "showStatus", "showThresholds", "maxSeries", "label", "columns"},
		Paint:               drawThresholdGaugeWidget,
	})
	registerChart(ChartSpec{
		ID: "uptime-calendar", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "thresholds", "colorRamp"},
		SupportedConfigKeys: []string{"maxDays", "maxSeries"},
		Paint:               drawCalendarWidget,
	})
	registerChart(ChartSpec{
		ID: "uptime-timeline", DataKind: "metrics", Fidelity: FidelityFull,
		SupportedOptions:    []string{"decimals", "thresholds"},
		SupportedConfigKeys: []string{"maxDays", "maxSeries"},
		Paint:               drawStatusHistoryWidget,
	})
}
