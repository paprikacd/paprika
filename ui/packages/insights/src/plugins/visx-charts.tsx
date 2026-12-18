import { lazy } from "react"
import { BarChart3, ChartScatter, GitFork, SlidersHorizontal, Waves } from "lucide-react"
import { getWidgetDefinition, registerWidgetPlugin, type WidgetPlugin } from "../widget-registry"
import {
  boxPlotConfig,
  histogramConfig,
  lockTreeConfig,
  scatterQuadrantConfig,
  streamgraphConfig,
} from "./visx-charts-schema"

const loadView = () => import("./visx-charts-view")
const DistributionHistogram = lazy(() => loadView().then((m) => ({ default: m.DistributionHistogram })))
const BoxPlotChart = lazy(() => loadView().then((m) => ({ default: m.BoxPlotChart })))
const ScatterQuadrantChart = lazy(() => loadView().then((m) => ({ default: m.ScatterQuadrantChart })))
const LockTreeChart = lazy(() => loadView().then((m) => ({ default: m.LockTreeChart })))
const StreamgraphChart = lazy(() => loadView().then((m) => ({ default: m.StreamgraphChart })))

export function visxChartPluginEntries(): WidgetPlugin[] {
  return [
    {
      id: "histogram",
      label: "Distribution histogram",
      description: "Bucketed distribution bars with p50/p95/p99 quantile markers, SLA tail shading, and prior-period baseline overlay",
      dataKind: "records",
      render: DistributionHistogram,
      configSchema: histogramConfig,
      sizing: { mode: "fill", minHeight: 220 },
      icon: BarChart3,
      defaultConfig: { bucket: "bucket", count: "count", showQuantiles: true, showBaseline: true },
      styleControls: ["unit", "decimals", "color", "grid", "tooltips"],
      configFields: [
        { key: "bucket", label: "Bucket label field", kind: "text" },
        { key: "count", label: "Count / frequency field", kind: "text" },
        { key: "lower", label: "Lower bound field", kind: "text" },
        { key: "upper", label: "Upper bound field", kind: "text" },
        { key: "baseline", label: "Prior-period baseline field", kind: "text" },
        { key: "slaThreshold", label: "SLA cutoff value", kind: "number" },
        { key: "slaLabel", label: "SLA line label", kind: "text" },
        { key: "showQuantiles", label: "Show p50 / p95 / p99 markers", kind: "boolean" },
        { key: "showBaseline", label: "Show baseline curve", kind: "boolean" },
      ],
    },
    {
      id: "box-plot",
      label: "Box & whisker plot",
      description: "Compare distribution quartiles (min, Q1, median, Q3, max), means, and outliers across tables or services",
      dataKind: "records",
      render: BoxPlotChart,
      configSchema: boxPlotConfig,
      sizing: { mode: "fill", minHeight: 220 },
      icon: SlidersHorizontal,
      defaultConfig: { category: "category", min: "min", q1: "q1", median: "median", q3: "q3", max: "max" },
      styleControls: ["unit", "decimals", "grid", "tooltips"],
      configFields: [
        { key: "category", label: "Category field", kind: "text" },
        { key: "min", label: "Minimum whisker field", kind: "text" },
        { key: "q1", label: "Q1 (25th percentile) field", kind: "text" },
        { key: "median", label: "Median (50th) field", kind: "text" },
        { key: "q3", label: "Q3 (75th percentile) field", kind: "text" },
        { key: "max", label: "Maximum whisker field", kind: "text" },
        { key: "mean", label: "Mean marker field", kind: "text" },
        { key: "outliers", label: "Outliers list field", kind: "text" },
        { key: "slaThreshold", label: "SLA reference line", kind: "number" },
      ],
    },
    {
      id: "scatter-quadrant",
      label: "Scatter & bubble quadrant",
      description: "Plot two signals on linear or log axes with bubble sizing, priority quadrant shading, and click-to-filter",
      dataKind: "records",
      render: ScatterQuadrantChart,
      configSchema: scatterQuadrantConfig,
      sizing: { mode: "fill", minHeight: 240 },
      icon: ChartScatter,
      defaultConfig: { label: "label", x: "x", y: "y", xScale: "linear", yScale: "linear" },
      styleControls: ["unit", "decimals", "grid", "tooltips"],
      configFields: [
        { key: "label", label: "Point label field", kind: "text" },
        { key: "x", label: "X-axis field", kind: "text" },
        { key: "y", label: "Y-axis field", kind: "text" },
        { key: "size", label: "Bubble size field", kind: "text" },
        { key: "color", label: "Status / color signal field", kind: "text" },
        { key: "group", label: "Group / schema field", kind: "text" },
        { key: "xScale", label: "X-axis scale", kind: "select", options: [{ value: "linear", label: "Linear" }, { value: "log", label: "Logarithmic" }] },
        { key: "yScale", label: "Y-axis scale", kind: "select", options: [{ value: "linear", label: "Linear" }, { value: "log", label: "Logarithmic" }] },
      ],
    },
    {
      id: "lock-tree",
      label: "Lock-chain hierarchy tree",
      description: "Visualise blocking wait chains and parent-child hierarchies with curved Bézier links and chain highlighting",
      dataKind: "records",
      render: LockTreeChart,
      configSchema: lockTreeConfig,
      sizing: { mode: "fill", minHeight: 240 },
      icon: GitFork,
      defaultConfig: { id: "id", parent: "parent", label: "label" },
      styleControls: ["unit", "decimals", "grid", "tooltips"],
      configFields: [
        { key: "id", label: "Node ID field", kind: "text" },
        { key: "parent", label: "Parent / blocker ID field", kind: "text" },
        { key: "label", label: "Node label field", kind: "text" },
        { key: "mode", label: "Lock mode / tag field", kind: "text" },
        { key: "value", label: "Wait / duration field", kind: "text" },
        { key: "table", label: "Table / resource field", kind: "text" },
        { key: "detail", label: "Detail / query snippet field", kind: "text" },
        { key: "status", label: "Severity status field", kind: "text" },
      ],
    },
    {
      id: "streamgraph",
      label: "Streamgraph flow",
      description: "Organic centered stacked flow of metric series over time with live scrubber breakdown and layer isolation",
      dataKind: "metrics",
      render: StreamgraphChart,
      configSchema: streamgraphConfig,
      sizing: { mode: "fill", minHeight: 220 },
      icon: Waves,
      defaultConfig: { offset: "silhouette", maxSeries: 8 },
      styleControls: ["unit", "decimals", "grid", "legend", "tooltips"],
      configFields: [
        { key: "offset", label: "Stack layout", kind: "select", options: [{ value: "silhouette", label: "Centered silhouette" }, { value: "wiggle", label: "Organic wiggle" }, { value: "expand", label: "100% normalized" }] },
        { key: "maxSeries", label: "Maximum layers", kind: "number", min: 2, max: 16 },
        { key: "labelField", label: "Series label field", kind: "text" },
      ],
    },
  ]
}

export function registerVisxChartPlugins() {
  for (const entry of visxChartPluginEntries()) {
    if (!getWidgetDefinition("plugin", entry.id)) registerWidgetPlugin(entry)
  }
}
