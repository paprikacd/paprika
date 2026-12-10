import {
  ArrowUpDown, Boxes, CalendarCheck, CalendarX, ChartArea, ChartBarStacked, ChartColumn, ChartColumnIncreasing, ChartGantt, ChartLine, ChartPie, ChartScatter, ChartSpline, Cpu, Flame,
  Gauge, GitFork, Grid2X2, Grid3X3, Grip, Hash, Hexagon, LayoutDashboard, LayoutGrid, List, ListTree, MapPin, Rows3, Scale, Shapes, SlidersHorizontal, Table2, TableProperties, Target,
  TrendingUp, Waves, Workflow, type LucideIcon,
} from "lucide-react"

/**
 * One icon for each chart type, so the chart selector can be scanned by shape. The widget library gives several
 * plugins the same icon; here no two chart types share one. chart-icons.test.ts checks both.
 */
export const CHART_ICONS: Readonly<Record<string, LucideIcon>> = {
  timeseries: ChartLine,
  "stacked-timeseries": ChartArea,
  "small-multiples": LayoutGrid,
  "directional-traffic": ArrowUpDown,
  "records-line": ChartSpline,
  streamgraph: Waves,
  stat: Hash,
  "threshold-gauge": Gauge,
  "slo-summary": Target,
  bar: ChartColumn,
  pie: ChartPie,
  "records-bar": ChartBarStacked,
  "record-treemap": LayoutDashboard,
  "record-matrix": Grid3X3,
  "scatter-quadrant": ChartScatter,
  "distribution-heatmap": Flame,
  histogram: ChartColumnIncreasing,
  "box-plot": SlidersHorizontal,
  heatmap: Grid2X2,
  "status-grid": Grip,
  "status-history": Rows3,
  "uptime-calendar": CalendarCheck,
  "uptime-timeline": ChartGantt,
  "incident-calendar": CalendarX,
  table: Table2,
  "record-table": TableProperties,
  "record-list": List,
  traces: ListTree,
  "geo-heatmap": Hexagon,
  "connection-map": MapPin,
  "pipeline-topology": Workflow,
  "lock-tree": GitFork,
  "kubernetes-placement": Boxes,
  "kubernetes-resource-bars": Scale,
  "kubernetes-throttle-matrix": Cpu,
  "kubernetes-resource-trend": TrendingUp,
}

/** The icon of a chart type, or a neutral one for a type this list does not know yet. */
export function chartIcon(id: string): LucideIcon {
  return CHART_ICONS[id] ?? Shapes
}
