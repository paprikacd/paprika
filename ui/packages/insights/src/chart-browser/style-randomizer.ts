import type { Threshold, Widget, WidgetOptions } from "../schema"
import { COLOR_RAMP_NAMES, type ColorRampName } from "../density-palette"
import { MAP_REGION_OPTIONS, type MapRegionId } from "../map-regions"
import { SERIES_PALETTE_NAMES, seriesHex, type SeriesPaletteName } from "../series-palette"
import type { TraceIconMode, TraceIconRule } from "../trace-icons"

type ReferenceLine = NonNullable<WidgetOptions["referenceLines"]>[number]

export type GridStyleOption = "solid" | "dashed" | "dotted"
export type StatToneOption = "surface" | "subtle-fill" | "accent"
export type CurveOption = "linear" | "step" | "monotone"
export type CellSizeOption = "compact" | "comfortable" | "spacious"
export type TableDisplayOption = "plain" | "gauge" | "gradient-gauge" | "lcd-gauge" | "color-bg"
export type MapStyleOption = "editorial" | "radar" | "topo" | "minimal"
export type MapRegionOption = MapRegionId
export type PipelineStyleOption = "editorial" | "flow" | "compact"
export type TraceViewOption = "list" | "waterfall"
export type TraceColorModeOption = "service" | "status" | "duration"
export type TraceIconModeOption = TraceIconMode
export type RecordSparklineStyleOption = "line" | "area" | "smooth-area"
export type RecordGaugeModeOption = "basic" | "gradient" | "lcd" | "segments"
export type RecordStatusStyleOption = "pill" | "solid" | "dot" | "subtle"
export type RecordCardStyleOption = "editorial" | "grid" | "compact" | "featured"
export type RecordCardMediaOption = "auto" | "emoji" | "icon" | "image" | "none"
export type TreemapSizeByOption = "value" | "sqrt" | "log" | "equal"
export type ResourceLabelThemeOption =
  | "editorial"
  | "mono-terminal"
  | "badge-pills"
  | "high-contrast"
  | "accent-ink"
  | "compact-muted"
export type PlacementGroupByOption = "zone" | "node" | "namespace" | "deployment"
export type PlacementColorByOption = "namespace" | "node" | "pod" | "pressure"

export const RESOURCE_LABEL_THEME_OPTIONS: readonly { readonly value: ResourceLabelThemeOption; readonly label: string }[] = [
  { value: "editorial", label: "Editorial" },
  { value: "mono-terminal", label: "Terminal" },
  { value: "badge-pills", label: "Badges" },
  { value: "high-contrast", label: "Contrast" },
  { value: "accent-ink", label: "Accent" },
  { value: "compact-muted", label: "Compact" },
]

export { MAP_REGION_OPTIONS }

export interface SloColorSet {
  readonly ok: string
  readonly warning: string
  readonly critical: string
  readonly track?: string
}

export interface ThresholdColorScheme {
  readonly id: string
  readonly label: string
  readonly ok: string
  readonly warning: string
  readonly critical: string
  readonly info?: string
}

export const THRESHOLD_COLOR_SCHEMES: readonly ThresholdColorScheme[] = [
  { id: "classic", label: "Classic", ok: "#238651", warning: "#c98219", critical: "#c43d2d", info: "#2867b9" },
  { id: "emerald-rose", label: "Emerald / Rose", ok: "#059669", warning: "#d97706", critical: "#e11d48", info: "#0284c7" },
  { id: "teal-coral", label: "Teal / Coral", ok: "#0d9488", warning: "#ea580c", critical: "#dc2626", info: "#2563eb" },
  { id: "cobalt-magenta", label: "Cobalt / Magenta", ok: "#2563eb", warning: "#9333ea", critical: "#db2777", info: "#0891b2" },
  { id: "sage-rust", label: "Sage / Rust", ok: "#4d7c0f", warning: "#b45309", critical: "#991b1b", info: "#4338ca" },
]

export interface SloColorPreset {
  readonly id: string
  readonly label: string
  readonly colors: SloColorSet
}

export const SLO_COLOR_PRESETS: readonly SloColorPreset[] = [
  { id: "emerald", label: "Emerald / Rose", colors: { ok: "#059669", warning: "#d97706", critical: "#e11d48", track: "#d1fae5" } },
  { id: "teal", label: "Teal / Amber", colors: { ok: "#0d9488", warning: "#f59e0b", critical: "#dc2626", track: "#ccfbf1" } },
  { id: "cobalt", label: "Cobalt / Magenta", colors: { ok: "#2563eb", warning: "#8b5cf6", critical: "#db2777", track: "#dbeafe" } },
  { id: "forest", label: "Forest / Rust", colors: { ok: "#15803d", warning: "#ca8a04", critical: "#b91c1c", track: "#dcfce7" } },
  { id: "slate", label: "Cyan / Crimson", colors: { ok: "#0891b2", warning: "#ea580c", critical: "#be123c", track: "#cffafe" } },
]

export const COLOR_RAMP_OPTIONS: readonly { readonly value: ColorRampName; readonly label: string }[] = [
  { value: "paprika", label: "Paprika" },
  { value: "viridis", label: "Viridis" },
  { value: "thermal", label: "Thermal" },
  { value: "ocean", label: "Ocean" },
  { value: "emerald", label: "Emerald" },
  { value: "plasma", label: "Plasma" },
]

export interface WidgetStylePatch {
  palette?: SeriesPaletteName
  display?: "line" | "area"
  curve?: CurveOption
  lineWidth?: number
  fillOpacity?: number
  showPoints?: boolean
  showGrid?: boolean
  gridX?: boolean
  gridStyle?: GridStyleOption
  showLegend?: boolean
  legendStats?: boolean
  showLabels?: boolean
  showValues?: boolean
  showTooltip?: boolean
  barRadius?: number
  barGap?: number
  stacked?: boolean
  cellSize?: CellSizeOption
  maxFields?: number
  tableDisplay?: TableDisplayOption
  colorRamp?: ColorRampName
  mapStyle?: MapStyleOption
  mapRegion?: MapRegionOption
  mapZoomEnabled?: boolean
  mapMaxZoom?: number
  mapInitialZoom?: number
  mapShowCountryBorders?: boolean
  mapShowStateBorders?: boolean
  mapShowLabels?: boolean
  pipelineStyle?: PipelineStyleOption
  sloColors?: SloColorSet | null
  traceView?: TraceViewOption
  traceColorMode?: TraceColorModeOption
  traceIconMode?: TraceIconModeOption
  traceIcons?: TraceIconRule[] | null
  traceFaviconTemplate?: string | null
  resourceLabelTheme?: ResourceLabelThemeOption
  recordSparklineStyle?: RecordSparklineStyleOption
  recordGaugeMode?: RecordGaugeModeOption
  recordStatusStyle?: RecordStatusStyleOption
  recordCardStyle?: RecordCardStyleOption
  recordCardMedia?: RecordCardMediaOption
  treemapSizeBy?: TreemapSizeByOption
  pieHoverRaise?: boolean
  pieCallout?: boolean
  xAxisLabel?: string
  yAxisLabel?: string
  statTone?: StatToneOption
  statLabelPosition?: "top-left" | "top-right"
  showSparkline?: boolean
  sparklinePlacement?: "background" | "side"
  thresholds?: Threshold[] | null
  referenceLines?: ReferenceLine[] | null
  color?: string | null
  configPatch?: Record<string, unknown>
}

export interface StyleLook {
  readonly id: string
  readonly label: string
  readonly summary: string
  readonly patch: WidgetStylePatch
}

export const PALETTE_OPTIONS: readonly { readonly value: SeriesPaletteName; readonly label: string }[] = [
  { value: "paprika", label: "Paprika" },
  { value: "ocean", label: "Ocean" },
  { value: "ember", label: "Ember" },
  { value: "forest", label: "Forest" },
  { value: "vivid", label: "Vivid" },
  { value: "mono", label: "Mono" },
]

export const STYLE_LOOKS: readonly StyleLook[] = [
  {
    id: "editorial",
    label: "Editorial",
    summary: "Smooth gradient area, dashed grid, inline legend stats",
    patch: {
      palette: "paprika",
      display: "area",
      curve: "monotone",
      lineWidth: 2,
      fillOpacity: 0.22,
      showPoints: false,
      showGrid: true,
      gridX: false,
      gridStyle: "dashed",
      showLegend: true,
      legendStats: true,
      barRadius: 4,
      barGap: 0.22,
      statTone: "subtle-fill",
      showSparkline: true,
      sparklinePlacement: "background",
      mapStyle: "editorial",
      pipelineStyle: "editorial",
      colorRamp: "paprika",
    },
  },
  {
    id: "telemetry-ops",
    label: "Telemetry Ops",
    summary: "Crisp stepped lines, vivid palette, radar maps & flow pipes",
    patch: {
      palette: "vivid",
      display: "line",
      curve: "step",
      lineWidth: 2,
      fillOpacity: 0.14,
      showPoints: false,
      showGrid: true,
      gridX: true,
      gridStyle: "dotted",
      showLegend: true,
      legendStats: true,
      barRadius: 2,
      barGap: 0.12,
      statTone: "accent",
      showSparkline: true,
      sparklinePlacement: "background",
      mapStyle: "radar",
      pipelineStyle: "flow",
      colorRamp: "plasma",
    },
  },
  {
    id: "ocean-glow",
    label: "Ocean Area",
    summary: "Cool marine ramp, soft curve, rounded bars, topo atlas",
    patch: {
      palette: "ocean",
      display: "area",
      curve: "monotone",
      lineWidth: 2.5,
      fillOpacity: 0.28,
      showPoints: false,
      showGrid: true,
      gridX: false,
      gridStyle: "solid",
      showLegend: true,
      legendStats: true,
      barRadius: 6,
      barGap: 0.28,
      statTone: "subtle-fill",
      showSparkline: true,
      sparklinePlacement: "background",
      mapStyle: "topo",
      pipelineStyle: "flow",
      colorRamp: "ocean",
    },
  },
  {
    id: "ember-points",
    label: "Ember Points",
    summary: "Warm terracotta & amber, thermal ramp, explicit markers",
    patch: {
      palette: "ember",
      display: "line",
      curve: "linear",
      lineWidth: 2,
      fillOpacity: 0.18,
      showPoints: true,
      showGrid: true,
      gridX: false,
      gridStyle: "dashed",
      showLegend: true,
      legendStats: false,
      barRadius: 8,
      barGap: 0.34,
      statTone: "accent",
      showSparkline: true,
      sparklinePlacement: "side",
      mapStyle: "editorial",
      pipelineStyle: "editorial",
      colorRamp: "thermal",
    },
  },
  {
    id: "forest-clean",
    label: "Forest Clean",
    summary: "Calm emerald ramp, minimal grid, quiet KPI surface",
    patch: {
      palette: "forest",
      display: "area",
      curve: "monotone",
      lineWidth: 1.75,
      fillOpacity: 0.16,
      showPoints: false,
      showGrid: true,
      gridX: false,
      gridStyle: "dotted",
      showLegend: true,
      legendStats: true,
      barRadius: 3,
      barGap: 0.18,
      statTone: "surface",
      showSparkline: true,
      sparklinePlacement: "side",
      mapStyle: "topo",
      pipelineStyle: "compact",
      colorRamp: "emerald",
    },
  },
  {
    id: "mono-print",
    label: "Mono Print",
    summary: "Ink-on-paper grayscale hierarchy, blueprint maps & crisp bars",
    patch: {
      palette: "mono",
      display: "line",
      curve: "linear",
      lineWidth: 1.75,
      fillOpacity: 0.12,
      showPoints: false,
      showGrid: true,
      gridX: false,
      gridStyle: "solid",
      showLegend: true,
      legendStats: true,
      barRadius: 0,
      barGap: 0.1,
      statTone: "surface",
      showSparkline: true,
      sparklinePlacement: "side",
      mapStyle: "minimal",
      pipelineStyle: "compact",
      colorRamp: "viridis",
    },
  },
  {
    id: "postgres-dba",
    label: "Postgres DBA",
    summary: "Deep ocean lines, Viridis latency heatmaps, LCD pool gauges & duration traces",
    patch: {
      palette: "ocean",
      display: "line",
      curve: "step",
      lineWidth: 2,
      fillOpacity: 0.16,
      showPoints: false,
      showGrid: true,
      gridX: false,
      gridStyle: "dashed",
      showLegend: true,
      legendStats: true,
      barRadius: 3,
      barGap: 0.18,
      statTone: "subtle-fill",
      showSparkline: true,
      sparklinePlacement: "background",
      mapStyle: "topo",
      pipelineStyle: "flow",
      colorRamp: "viridis",
      tableDisplay: "lcd-gauge",
      recordGaugeMode: "lcd",
      recordSparklineStyle: "smooth-area",
      recordStatusStyle: "pill",
      traceView: "waterfall",
      traceColorMode: "duration",
      traceIconMode: "auto",
    },
  },
  {
    id: "frontend-rum",
    label: "Frontend RUM",
    summary: "Vivid CWV curves, Plasma LCP heatmaps, gradient gauges & editorial geo",
    patch: {
      palette: "vivid",
      display: "area",
      curve: "monotone",
      lineWidth: 2.25,
      fillOpacity: 0.2,
      showPoints: false,
      showGrid: true,
      gridX: false,
      gridStyle: "dotted",
      showLegend: true,
      legendStats: true,
      barRadius: 5,
      barGap: 0.24,
      statTone: "subtle-fill",
      showSparkline: true,
      sparklinePlacement: "background",
      mapStyle: "editorial",
      pipelineStyle: "editorial",
      colorRamp: "plasma",
      tableDisplay: "gradient-gauge",
      recordGaugeMode: "gradient",
      recordSparklineStyle: "smooth-area",
      recordStatusStyle: "pill",
      traceView: "waterfall",
      traceColorMode: "service",
      traceIconMode: "auto",
    },
  },
  {
    id: "k8s-ops",
    label: "K8s Ops",
    summary: "Forest telemetry, terminal resource labels, segmented gauges & radar maps",
    patch: {
      palette: "forest",
      display: "line",
      curve: "linear",
      lineWidth: 2,
      fillOpacity: 0.14,
      showPoints: false,
      showGrid: true,
      gridX: true,
      gridStyle: "dashed",
      showLegend: true,
      legendStats: true,
      barRadius: 2,
      barGap: 0.14,
      statTone: "surface",
      showSparkline: true,
      sparklinePlacement: "side",
      mapStyle: "radar",
      pipelineStyle: "flow",
      colorRamp: "emerald",
      resourceLabelTheme: "mono-terminal",
      recordGaugeMode: "segments",
      recordStatusStyle: "dot",
      recordCardStyle: "compact",
      traceView: "waterfall",
      traceColorMode: "status",
      traceIconMode: "auto",
    },
  },
]

const CURVES: readonly CurveOption[] = ["linear", "monotone", "step"]
const DISPLAYS: readonly ("line" | "area")[] = ["line", "area"]
const GRID_STYLES: readonly GridStyleOption[] = ["solid", "dashed", "dotted"]
const STAT_TONES: readonly StatToneOption[] = ["surface", "subtle-fill", "accent"]
const STAT_LABEL_POSITIONS: readonly ("top-left" | "top-right")[] = ["top-left", "top-right"]
const SPARKLINE_PLACEMENTS: readonly ("background" | "side")[] = ["background", "side"]
const BAR_RADII: readonly number[] = [0, 3, 6, 9]
const BAR_GAPS: readonly number[] = [0.06, 0.16, 0.28, 0.44]
const LINE_WIDTHS: readonly number[] = [1.5, 2, 2.5, 3]
const FILL_OPACITIES: readonly number[] = [0.14, 0.2, 0.26, 0.34]
const CELL_SIZES: readonly CellSizeOption[] = ["compact", "comfortable", "spacious"]
const TABLE_DISPLAYS: readonly TableDisplayOption[] = ["gauge", "gradient-gauge", "lcd-gauge", "color-bg", "plain"]
const MAP_STYLES: readonly MapStyleOption[] = ["editorial", "radar", "topo", "minimal"]
const MAP_REGIONS_RANDOM: readonly MapRegionOption[] = ["global", "north-america", "europe", "asia-pacific", "us", "au"]
const PIPELINE_STYLES: readonly PipelineStyleOption[] = ["editorial", "flow", "compact"]
const TRACE_VIEWS: readonly TraceViewOption[] = ["waterfall", "list"]
const TRACE_COLOR_MODES: readonly TraceColorModeOption[] = ["service", "status", "duration"]
const TRACE_ICON_MODES: readonly TraceIconModeOption[] = ["auto", "icons", "favicons", "emoji"]
const RECORD_SPARKLINE_STYLES: readonly RecordSparklineStyleOption[] = ["line", "area", "smooth-area"]
const RECORD_GAUGE_MODES: readonly RecordGaugeModeOption[] = ["basic", "gradient", "lcd", "segments"]
const RECORD_STATUS_STYLES: readonly RecordStatusStyleOption[] = ["pill", "solid", "dot", "subtle"]
const RECORD_CARD_STYLES: readonly RecordCardStyleOption[] = ["editorial", "grid", "compact", "featured"]
const RECORD_CARD_MEDIAS: readonly RecordCardMediaOption[] = ["auto", "emoji", "icon", "image"]
const TREEMAP_SIZES: readonly TreemapSizeByOption[] = ["value", "sqrt", "log", "equal"]
const GAUGE_DISPLAYS: readonly ("linear" | "segmented" | "radial")[] = ["linear", "segmented", "radial"]
const GAUGE_SEGMENTS: readonly number[] = [12, 20, 28, 36]
const HEX_RADII: readonly number[] = [12, 16, 22, 28]
const RESOURCE_LABEL_THEMES_LIST: readonly ResourceLabelThemeOption[] = [
  "editorial",
  "mono-terminal",
  "badge-pills",
  "high-contrast",
  "accent-ink",
  "compact-muted",
]
const PLACEMENT_GROUPS_LIST: readonly PlacementGroupByOption[] = ["zone", "node", "namespace", "deployment"]
const PLACEMENT_COLORS_LIST: readonly PlacementColorByOption[] = ["namespace", "node", "pod", "pressure"]

export function widgetKindId(widget: Widget): string {
  return widget.type === "plugin" && widget.pluginId ? widget.pluginId : widget.type
}

function createSeededRng(seed: number): () => number {
  let state = (Math.floor(seed) ^ 0x9e3779b9) >>> 0
  if (state === 0) state = 0x6d2b79f5
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = Math.imul(state ^ (state >>> 15), 1 | state)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

function pick<T>(rng: () => number, items: readonly T[]): T {
  return items[Math.floor(rng() * items.length) % items.length]
}

function pickDifferent<T>(rng: () => number, items: readonly T[], current: T | undefined): T {
  const candidates = items.filter((item) => item !== current)
  if (!candidates.length) return items[0]
  return pick(rng, candidates)
}

/** Recolors existing thresholds (or synthesizes scenario-appropriate thresholds) using a curated hex scheme. */
export function buildThresholdsForScheme(widget: Widget, scheme: ThresholdColorScheme): Threshold[] {
  const existing = widget.options?.thresholds
  if (existing && existing.length > 0) {
    return existing.map((item, idx) => {
      const status = item.status
      let color = scheme.ok
      if (status === "critical") color = scheme.critical
      else if (status === "warning") color = scheme.warning
      else if (status === "info") color = scheme.info ?? scheme.ok
      else if (status === "ok") color = scheme.ok
      else if (existing.length === 2) color = idx === 0 ? scheme.ok : scheme.critical
      else if (existing.length >= 3) color = idx === 0 ? scheme.ok : idx === existing.length - 1 ? scheme.critical : scheme.warning
      return { ...item, color }
    })
  }
  const kind = widgetKindId(widget)
  const unit = (widget.unit ?? "").toLowerCase()
  if (kind === "traces") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Fast" },
      { value: 180, status: "warning", color: scheme.warning, label: "Slow" },
      { value: 380, status: "critical", color: scheme.critical, label: "Critical" },
    ]
  }
  if (kind === "distribution-heatmap") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Low density" },
      { value: 5, status: "warning", color: scheme.warning, label: "Elevated" },
      { value: 20, status: "critical", color: scheme.critical, label: "Hotspot" },
    ]
  }
  if (kind === "geo-heatmap" || kind === "connection-map" || kind === "pipeline-topology") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Normal" },
      { value: 150, status: "warning", color: scheme.warning, label: "Busy" },
      { value: 500, status: "critical", color: scheme.critical, label: "Hot" },
    ]
  }
  if (unit === "ms") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Fast" },
      { value: 45, status: "warning", color: scheme.warning, label: "Elevated" },
      { value: 80, status: "critical", color: scheme.critical, label: "Slow" },
    ]
  }
  if (unit === "%") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Healthy" },
      { value: 70, status: "warning", color: scheme.warning, label: "Elevated" },
      { value: 90, status: "critical", color: scheme.critical, label: "Critical" },
    ]
  }
  if (kind === "incident-calendar") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Clear" },
      { value: 1, status: "warning", color: scheme.warning, label: "Minor" },
      { value: 3, status: "critical", color: scheme.critical, label: "Major" },
    ]
  }
  if (kind === "record-matrix") {
    return [
      { value: -1, status: "critical", color: scheme.critical, label: "Negative" },
      { value: 0, status: "warning", color: scheme.warning, label: "Neutral" },
      { value: 0.5, status: "ok", color: scheme.ok, label: "Positive" },
    ]
  }
  if (kind === "record-treemap") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Low" },
      { value: 45, status: "warning", color: scheme.warning, label: "Medium" },
      { value: 75, status: "critical", color: scheme.critical, label: "High" },
    ]
  }
  if (kind === "record-table" || kind === "record-list") {
    return [
      { value: 0, status: "ok", color: scheme.ok, label: "Nominal" },
      { value: 50, status: "warning", color: scheme.warning, label: "Elevated" },
      { value: 80, status: "critical", color: scheme.critical, label: "Critical" },
    ]
  }
  if (kind === "status-grid" || kind === "heatmap" || kind === "status-history" || kind === "uptime-calendar" || kind === "uptime-timeline") {
    return [
      { value: 0, status: "critical", color: scheme.critical, label: "Down" },
      { value: 0.5, status: "warning", color: scheme.warning, label: "Degraded" },
      { value: 1, status: "ok", color: scheme.ok, label: "Healthy" },
    ]
  }
  return [
    { value: 0, status: "ok", color: scheme.ok, label: "Nominal" },
    { value: 50, status: "warning", color: scheme.warning, label: "Warning" },
    { value: 85, status: "critical", color: scheme.critical, label: "Critical" },
  ]
}

/** Synthesizes realistic static threshold/reference lines scaled to a chart's unit & scenario. */
export function buildStaticReferenceLines(widget: Widget, scheme: ThresholdColorScheme): ReferenceLine[] {
  const existing = widget.options?.referenceLines
  if (existing && existing.length > 0) {
    return existing.map((line, idx) => ({
      ...line,
      color: idx === 0 ? scheme.warning : scheme.critical,
    }))
  }
  const kind = widgetKindId(widget)
  const unit = (widget.unit ?? "").toLowerCase()
  const title = widget.title.toLowerCase()

  if (kind === "directional-traffic") {
    if (unit.includes("mw") || title.includes("battery")) {
      return [
        { value: 250, label: "Export cap", color: scheme.warning },
        { value: -250, label: "Import cap", color: scheme.critical },
      ]
    }
    return [
      { value: 400, label: "Inbound limit", color: scheme.warning },
      { value: -300, label: "Outbound limit", color: scheme.critical },
    ]
  }
  if (unit === "ms") {
    return [
      { value: 250, label: "Warning 250ms", color: scheme.warning },
      { value: 450, label: "SLO breach", color: scheme.critical },
    ]
  }
  if (unit === "%") {
    return [
      { value: 75, label: "Target 75%", color: scheme.warning },
      { value: 90, label: "Limit 90%", color: scheme.critical },
    ]
  }
  if (unit.includes("req/s") || unit.includes("rps")) {
    return [
      { value: 900, label: "Capacity warn", color: scheme.warning },
      { value: 1200, label: "Peak ceiling", color: scheme.critical },
    ]
  }
  if (unit.includes("mw") || unit.includes("gw")) {
    return [
      { value: 1200, label: "Reserve target", color: scheme.warning },
      { value: 1600, label: "Peak threshold", color: scheme.critical },
    ]
  }
  return [
    { value: 60, label: "Warning line", color: scheme.warning },
    { value: 90, label: "Critical line", color: scheme.critical },
  ]
}

/** Applies a style patch onto a widget while preserving non-style options and schema validity. */
export function applyWidgetStylePatch(widget: Widget, patch: WidgetStylePatch): Widget {
  const nextOptions: WidgetOptions = { ...(widget.options ?? {}) }
  const setOpt = <K extends keyof WidgetOptions>(key: K, value: WidgetOptions[K] | undefined) => {
    if (value !== undefined) nextOptions[key] = value
  }
  const kind = widgetKindId(widget)

  setOpt("palette", patch.palette)
  setOpt("showTooltip", patch.showTooltip)
  setOpt("showLegend", patch.showLegend)
  setOpt("showGrid", patch.showGrid)
  setOpt("gridStyle", patch.gridStyle)
  setOpt("showLabels", patch.showLabels)
  setOpt("showValues", patch.showValues)

  if (patch.xAxisLabel !== undefined) {
    if (patch.xAxisLabel === "") delete nextOptions.xAxisLabel
    else nextOptions.xAxisLabel = patch.xAxisLabel
  }
  if (patch.yAxisLabel !== undefined) {
    if (patch.yAxisLabel === "") delete nextOptions.yAxisLabel
    else nextOptions.yAxisLabel = patch.yAxisLabel
  }
  if (patch.thresholds === null) {
    delete nextOptions.thresholds
  } else if (patch.thresholds !== undefined) {
    nextOptions.thresholds = patch.thresholds
  }
  if (patch.referenceLines === null) {
    delete nextOptions.referenceLines
  } else if (patch.referenceLines !== undefined) {
    nextOptions.referenceLines = patch.referenceLines
  }
  if (patch.sloColors === null) {
    delete nextOptions.sloColors
  } else if (patch.sloColors !== undefined) {
    nextOptions.sloColors = patch.sloColors
  }

  if (kind === "timeseries" || kind === "stacked-timeseries" || kind === "directional-traffic" || kind === "records-line" || kind === "small-multiples" || widget.type === "plugin") {
    setOpt("display", patch.display)
    setOpt("curve", patch.curve)
    setOpt("lineWidth", patch.lineWidth)
    setOpt("fillOpacity", patch.fillOpacity)
    setOpt("showPoints", patch.showPoints)
    setOpt("gridX", patch.gridX)
    setOpt("legendStats", patch.legendStats)
  }
  if (kind === "bar" || kind === "records-bar" || widget.type === "plugin") {
    setOpt("barRadius", patch.barRadius)
    setOpt("barGap", patch.barGap)
    setOpt("stacked", patch.stacked)
  }
  if (kind === "stat") {
    setOpt("statTone", patch.statTone)
    setOpt("statLabelPosition", patch.statLabelPosition)
    setOpt("showSparkline", patch.showSparkline)
    setOpt("sparklinePlacement", patch.sparklinePlacement)
  }
  if (kind === "table" || kind === "heatmap" || kind === "status-grid" || kind === "record-table" || kind === "record-matrix") {
    setOpt("cellSize", patch.cellSize)
  }
  if (kind === "status-grid") {
    setOpt("maxFields", patch.maxFields)
  }
  if (kind === "table") {
    setOpt("tableDisplay", patch.tableDisplay)
  }
  if (
    kind === "distribution-heatmap" ||
    kind === "geo-heatmap" ||
    kind === "record-treemap" ||
    kind === "record-matrix" ||
    kind === "incident-calendar" ||
    kind === "kubernetes-throttle-matrix"
  ) {
    setOpt("colorRamp", patch.colorRamp)
  }
  if (kind === "connection-map" || kind === "geo-heatmap") {
    setOpt("mapStyle", patch.mapStyle)
    setOpt("mapRegion", patch.mapRegion)
    setOpt("mapZoomEnabled", patch.mapZoomEnabled)
    setOpt("mapMaxZoom", patch.mapMaxZoom)
    setOpt("mapInitialZoom", patch.mapInitialZoom)
    setOpt("mapShowCountryBorders", patch.mapShowCountryBorders)
    setOpt("mapShowStateBorders", patch.mapShowStateBorders)
    setOpt("mapShowLabels", patch.mapShowLabels)
  }
  if (kind === "pipeline-topology") {
    setOpt("pipelineStyle", patch.pipelineStyle)
  }
  if (kind === "traces") {
    setOpt("traceView", patch.traceView)
    setOpt("traceColorMode", patch.traceColorMode)
    setOpt("traceIconMode", patch.traceIconMode)
    if (patch.traceIcons === null || (Array.isArray(patch.traceIcons) && patch.traceIcons.length === 0)) {
      delete nextOptions.traceIcons
    } else if (patch.traceIcons !== undefined) {
      nextOptions.traceIcons = patch.traceIcons
    }
    if (patch.traceFaviconTemplate === null || (typeof patch.traceFaviconTemplate === "string" && patch.traceFaviconTemplate.trim() === "")) {
      delete nextOptions.traceFaviconTemplate
    } else if (patch.traceFaviconTemplate !== undefined) {
      nextOptions.traceFaviconTemplate = patch.traceFaviconTemplate.trim()
    }
  }
  if (kind === "pie") {
    setOpt("pieHoverRaise", patch.pieHoverRaise)
    setOpt("pieCallout", patch.pieCallout)
  }
  if (kind === "record-table") {
    setOpt("recordSparklineStyle", patch.recordSparklineStyle)
    setOpt("recordGaugeMode", patch.recordGaugeMode)
    setOpt("recordStatusStyle", patch.recordStatusStyle)
  }
  if (kind === "record-list") {
    setOpt("recordCardStyle", patch.recordCardStyle)
    setOpt("recordCardMedia", patch.recordCardMedia)
  }
  if (kind === "record-treemap") {
    setOpt("treemapSizeBy", patch.treemapSizeBy)
  }
  if (kind === "kubernetes-resource-bars") {
    setOpt("resourceLabelTheme", patch.resourceLabelTheme)
  }

  const next: Widget = {
    ...widget,
    options: nextOptions,
  }
  if (patch.configPatch && widget.type === "plugin") {
    const existingConfig = (widget.config && typeof widget.config === "object" && !Array.isArray(widget.config))
      ? (widget.config as Record<string, unknown>)
      : {}
    next.config = { ...existingConfig, ...patch.configPatch } as Widget["config"]
  }
  if (patch.color === null) {
    delete next.color
  } else if (patch.color !== undefined) {
    next.color = patch.color
  }
  return next
}

/** Applies a curated preset look to a widget, syncing stat accent colors to the look's palette. */
export function applyStyleLook(widget: Widget, look: StyleLook): Widget {
  const palette = look.patch.palette ?? "paprika"
  const color = widget.type === "stat" ? seriesHex(0, "light", palette) : undefined
  return applyWidgetStylePatch(widget, { ...look.patch, ...(color ? { color } : {}) })
}

/**
 * Generates a deterministic, schema-valid, scenario-aware randomized style variation for ANY widget or plugin type.
 */
export function randomizeWidgetStyle(widget: Widget, seed: number): Widget {
  const rng = createSeededRng(seed)
  const currentOptions = widget.options ?? {}
  const kind = widgetKindId(widget)
  const palette = pickDifferent(rng, SERIES_PALETTE_NAMES, currentOptions.palette)
  const thresholdScheme = pick(rng, THRESHOLD_COLOR_SCHEMES)

  if (kind === "timeseries" || kind === "stacked-timeseries" || kind === "directional-traffic" || kind === "records-line") {
    const display = pick(rng, DISPLAYS)
    const curve = pick(rng, CURVES)
    const gridStyle = pick(rng, GRID_STYLES)
    const showPoints = kind === "timeseries" || kind === "records-line" ? rng() > 0.58 : false
    const legendStats = rng() > 0.28
    const gridX = rng() > 0.55
    const lineWidth = pick(rng, LINE_WIDTHS)
    const fillOpacity = pick(rng, FILL_OPACITIES)
    const includeRefLines = rng() > 0.25
    return applyWidgetStylePatch(widget, {
      palette,
      display,
      curve,
      lineWidth,
      fillOpacity,
      showPoints,
      showGrid: true,
      gridX,
      gridStyle,
      showLegend: true,
      legendStats,
      referenceLines: includeRefLines ? buildStaticReferenceLines(widget, thresholdScheme) : null,
    })
  }

  if (kind === "bar" || kind === "records-bar") {
    const stacked = rng() > 0.5
    return applyWidgetStylePatch(widget, {
      palette,
      stacked,
      barGap: pickDifferent(rng, BAR_GAPS, currentOptions.barGap),
      barRadius: pickDifferent(rng, BAR_RADII, currentOptions.barRadius),
      gridStyle: pick(rng, GRID_STYLES),
      showGrid: rng() > 0.15,
      showLegend: rng() > 0.2,
      showValues: rng() > 0.35,
      ...(kind === "records-bar" ? { referenceLines: rng() > 0.55 ? buildStaticReferenceLines(widget, thresholdScheme) : null } : {}),
    })
  }

  if (kind === "pie") {
    const existingCfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
    return applyWidgetStylePatch(widget, {
      palette,
      pieHoverRaise: rng() > 0.2,
      pieCallout: rng() > 0.25,
      showTooltip: rng() > 0.35,
      configPatch: { donut: existingCfg.donut === undefined ? rng() > 0.45 : !existingCfg.donut },
    })
  }

  if (kind === "stat") {
    const slotIndex = Math.floor(rng() * 6)
    return applyWidgetStylePatch(widget, {
      palette,
      statTone: pickDifferent(rng, STAT_TONES, currentOptions.statTone),
      statLabelPosition: pickDifferent(rng, STAT_LABEL_POSITIONS, currentOptions.statLabelPosition),
      showSparkline: true,
      sparklinePlacement: pickDifferent(rng, SPARKLINE_PLACEMENTS, currentOptions.sparklinePlacement),
      color: seriesHex(slotIndex, "light", palette),
      ...(currentOptions.thresholds?.length ? { thresholds: buildThresholdsForScheme(widget, thresholdScheme) } : {}),
    })
  }

  if (kind === "table") {
    const xAxisChoices = ["Reading", "Metric", "Latest", ""]
    const yAxisChoices = ["Service", "Entity", "Target", ""]
    return applyWidgetStylePatch(widget, {
      palette,
      tableDisplay: pickDifferent(rng, TABLE_DISPLAYS, currentOptions.tableDisplay),
      cellSize: pickDifferent(rng, CELL_SIZES, currentOptions.cellSize),
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
      xAxisLabel: pick(rng, xAxisChoices),
      yAxisLabel: pick(rng, yAxisChoices),
    })
  }

  if (kind === "heatmap") {
    const xAxisChoices = ["Services", "Endpoints", "Clusters", ""]
    const yAxisChoices = ["State", "Health", "Availability", ""]
    return applyWidgetStylePatch(widget, {
      palette,
      cellSize: pickDifferent(rng, CELL_SIZES, currentOptions.cellSize),
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
      showLegend: rng() > 0.15,
      showLabels: rng() > 0.2,
      showValues: rng() > 0.25,
      xAxisLabel: pick(rng, xAxisChoices),
      yAxisLabel: pick(rng, yAxisChoices),
    })
  }

  if (kind === "status-grid") {
    return applyWidgetStylePatch(widget, {
      cellSize: pickDifferent(rng, CELL_SIZES, currentOptions.cellSize),
      maxFields: pickDifferent(rng, [0, 1, 2, 3], currentOptions.maxFields),
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
      showLegend: true,
    })
  }

  if (kind === "threshold-gauge") {
    const existingCfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
    const nextDisplay = pickDifferent(rng, GAUGE_DISPLAYS, existingCfg.display as "linear" | "segmented" | "radial" | undefined)
    return applyWidgetStylePatch(widget, {
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
      configPatch: {
        display: nextDisplay,
        ...(nextDisplay === "segmented" ? { segments: pick(rng, GAUGE_SEGMENTS) } : {}),
        showThresholds: rng() > 0.15,
      },
    })
  }

  if (kind === "slo-summary") {
    const currentOk = currentOptions.sloColors?.ok
    const preset = pickDifferent(rng, SLO_COLOR_PRESETS, SLO_COLOR_PRESETS.find((item) => item.colors.ok === currentOk))
    return applyWidgetStylePatch(widget, {
      sloColors: { ...preset.colors },
    })
  }

  if (kind === "traces") {
    const traceView = pickDifferent(rng, TRACE_VIEWS, currentOptions.traceView)
    const traceColorMode = pickDifferent(rng, TRACE_COLOR_MODES, currentOptions.traceColorMode)
    const traceIconMode = pickDifferent(rng, TRACE_ICON_MODES, currentOptions.traceIconMode)
    return applyWidgetStylePatch(widget, {
      palette,
      traceView,
      traceColorMode,
      traceIconMode,
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
    })
  }

  if (kind === "distribution-heatmap") {
    const useThresholds = rng() > 0.55
    const nextRamp = pickDifferent(rng, COLOR_RAMP_NAMES, currentOptions.colorRamp)
    return applyWidgetStylePatch(widget, {
      colorRamp: nextRamp,
      thresholds: useThresholds ? buildThresholdsForScheme(widget, thresholdScheme) : null,
      configPatch: { colorScale: rng() > 0.4 ? "logarithmic" : "linear" },
    })
  }

  if (kind === "connection-map") {
    const existingCfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
    const nextMapStyle = pickDifferent(rng, MAP_STYLES, currentOptions.mapStyle)
    const nextDisplay = existingCfg.display === "density" ? "markers" : "density"
    const nextRegion: MapRegionOption = rng() > 0.45 ? "global" : pickDifferent(rng, MAP_REGIONS_RANDOM, currentOptions.mapRegion)
    return applyWidgetStylePatch(widget, {
      palette,
      mapStyle: nextMapStyle,
      mapRegion: nextRegion,
      mapZoomEnabled: rng() > 0.15,
      mapShowCountryBorders: rng() > 0.15,
      mapShowStateBorders: nextRegion === "us" || nextRegion === "north-america" || nextRegion === "au" || rng() > 0.5,
      mapShowLabels: rng() > 0.35,
      thresholds: rng() > 0.35 ? buildThresholdsForScheme(widget, thresholdScheme) : null,
      configPatch: {
        display: nextDisplay,
        showGrid: rng() > 0.25,
        showCoordinates: rng() > 0.4,
      },
    })
  }

  if (kind === "geo-heatmap") {
    const existingCfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
    const nextMapStyle = pickDifferent(rng, MAP_STYLES, currentOptions.mapStyle)
    const nextRamp = pickDifferent(rng, COLOR_RAMP_NAMES, currentOptions.colorRamp)
    const useThresholds = rng() > 0.62
    const nextMode = rng() > 0.72 ? "grid" : "map"
    const nextRegion: MapRegionOption = rng() > 0.45 ? "global" : pickDifferent(rng, MAP_REGIONS_RANDOM, currentOptions.mapRegion)
    return applyWidgetStylePatch(widget, {
      mapStyle: nextMapStyle,
      mapRegion: nextRegion,
      mapZoomEnabled: rng() > 0.15,
      mapShowCountryBorders: rng() > 0.15,
      mapShowStateBorders: nextRegion === "us" || nextRegion === "north-america" || nextRegion === "au" || rng() > 0.55,
      mapShowLabels: rng() > 0.4,
      colorRamp: nextRamp,
      thresholds: useThresholds ? buildThresholdsForScheme(widget, thresholdScheme) : null,
      configPatch: {
        mode: nextMode,
        radius: pickDifferent(rng, HEX_RADII, existingCfg.radius as number | undefined),
      },
    })
  }

  if (kind === "pipeline-topology") {
    const nextPipelineStyle = pickDifferent(rng, PIPELINE_STYLES, currentOptions.pipelineStyle)
    return applyWidgetStylePatch(widget, {
      palette,
      pipelineStyle: nextPipelineStyle,
      thresholds: rng() > 0.45 ? buildThresholdsForScheme(widget, thresholdScheme) : null,
    })
  }

  if (kind === "incident-calendar") {
    const useThresholds = rng() > 0.4
    return applyWidgetStylePatch(widget, {
      colorRamp: pickDifferent(rng, COLOR_RAMP_NAMES, currentOptions.colorRamp),
      thresholds: useThresholds ? buildThresholdsForScheme(widget, thresholdScheme) : null,
      showLegend: true,
      configPatch: { colorMode: useThresholds ? "thresholds" : "intensity" },
    })
  }

  if (kind === "status-history" || kind === "uptime-calendar" || kind === "uptime-timeline") {
    return applyWidgetStylePatch(widget, {
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
      showLegend: true,
    })
  }

  if (kind === "record-table") {
    return applyWidgetStylePatch(widget, {
      palette,
      cellSize: pickDifferent(rng, CELL_SIZES, currentOptions.cellSize),
      recordSparklineStyle: pickDifferent(rng, RECORD_SPARKLINE_STYLES, currentOptions.recordSparklineStyle),
      recordGaugeMode: pickDifferent(rng, RECORD_GAUGE_MODES, currentOptions.recordGaugeMode),
      recordStatusStyle: pickDifferent(rng, RECORD_STATUS_STYLES, currentOptions.recordStatusStyle),
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
    })
  }

  if (kind === "record-list") {
    return applyWidgetStylePatch(widget, {
      palette,
      recordCardStyle: pickDifferent(rng, RECORD_CARD_STYLES, currentOptions.recordCardStyle),
      recordCardMedia: pickDifferent(rng, RECORD_CARD_MEDIAS, currentOptions.recordCardMedia),
      thresholds: buildThresholdsForScheme(widget, thresholdScheme),
    })
  }

  if (kind === "record-treemap") {
    const useThresholds = rng() > 0.65
    return applyWidgetStylePatch(widget, {
      palette,
      treemapSizeBy: pickDifferent(rng, TREEMAP_SIZES, currentOptions.treemapSizeBy),
      colorRamp: pickDifferent(rng, COLOR_RAMP_NAMES, currentOptions.colorRamp),
      thresholds: useThresholds ? buildThresholdsForScheme(widget, thresholdScheme) : null,
    })
  }

  if (kind === "record-matrix") {
    const useThresholds = rng() > 0.65
    return applyWidgetStylePatch(widget, {
      palette,
      cellSize: pickDifferent(rng, CELL_SIZES, currentOptions.cellSize),
      colorRamp: pickDifferent(rng, COLOR_RAMP_NAMES, currentOptions.colorRamp),
      thresholds: useThresholds ? buildThresholdsForScheme(widget, thresholdScheme) : null,
    })
  }

  if (kind === "kubernetes-throttle-matrix") {
    return applyWidgetStylePatch(widget, {
      colorRamp: pickDifferent(rng, COLOR_RAMP_NAMES, currentOptions.colorRamp),
    })
  }

  if (kind === "kubernetes-placement") {
    const existingCfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
    const nextResource = existingCfg.resource === "memory" ? "cpu" : "memory"
    const nextGroupBy = pickDifferent(rng, PLACEMENT_GROUPS_LIST, existingCfg.groupBy as PlacementGroupByOption | undefined)
    const nextColorBy = pickDifferent(rng, PLACEMENT_COLORS_LIST, existingCfg.colorBy as PlacementColorByOption | undefined)
    return applyWidgetStylePatch(widget, {
      palette,
      configPatch: {
        resource: nextResource,
        groupBy: nextGroupBy,
        colorBy: nextColorBy,
        showPods: true,
      },
    })
  }

  if (kind === "kubernetes-resource-bars") {
    const existingCfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
    const currentTheme = (currentOptions.resourceLabelTheme ?? existingCfg.labelTheme) as ResourceLabelThemeOption | undefined
    const nextTheme = pickDifferent(rng, RESOURCE_LABEL_THEMES_LIST, currentTheme)
    return applyWidgetStylePatch(widget, {
      palette,
      resourceLabelTheme: nextTheme,
      configPatch: {
        labelTheme: nextTheme,
        showLimits: rng() > 0.2,
        showValues: true,
      },
    })
  }

  if (kind === "kubernetes-resource-trend") {
    return applyWidgetStylePatch(widget, {
      palette,
    })
  }

  // Fallback for remaining plugins (small-multiples, etc.)
  const display = pick(rng, DISPLAYS)
  return applyWidgetStylePatch(widget, {
    palette,
    display,
    curve: pick(rng, CURVES),
    lineWidth: pick(rng, LINE_WIDTHS),
    fillOpacity: display === "area" ? pick(rng, FILL_OPACITIES) : undefined,
    showPoints: rng() > 0.6,
    showGrid: true,
    gridStyle: pick(rng, GRID_STYLES),
    showLegend: true,
    legendStats: rng() > 0.35,
    barRadius: pick(rng, BAR_RADII),
    color: widget.color ? seriesHex(Math.floor(rng() * 6), "light", palette) : undefined,
  })
}

/** Concise tokens summarizing the currently active style choices on a widget. */
export function describeWidgetStyle(widget: Widget): string[] {
  const options = widget.options ?? {}
  const cfg = (widget.config && typeof widget.config === "object" ? widget.config : {}) as Record<string, unknown>
  const kind = widgetKindId(widget)
  const parts: string[] = []
  if (options.palette) {
    const label = PALETTE_OPTIONS.find((item) => item.value === options.palette)?.label ?? options.palette
    parts.push(`${label} palette`)
  }
  if (kind === "timeseries" || kind === "stacked-timeseries" || kind === "directional-traffic" || kind === "records-line") {
    if (options.display) parts.push(options.display === "area" ? "Area fill" : "Line")
    if (options.curve) parts.push(`${options.curve} curve`)
    if (options.referenceLines?.length) parts.push(`${options.referenceLines.length} threshold lines`)
    if (options.showPoints) parts.push("Sample points")
    if (options.legendStats) parts.push("Legend stats")
    if (options.gridStyle) parts.push(`${options.gridStyle} grid`)
  } else if (kind === "bar" || kind === "records-bar") {
    if (options.stacked) parts.push("Stacked")
    if (options.barGap !== undefined) parts.push(`Gap ${Math.round(options.barGap * 100)}%`)
    if (options.barRadius !== undefined) parts.push(`Radius ${options.barRadius}px`)
    if (options.gridStyle) parts.push(`${options.gridStyle} grid`)
    if (options.showValues) parts.push("Value labels")
  } else if (kind === "pie") {
    if (cfg.donut) parts.push("Donut")
    if (options.pieHoverRaise !== false) parts.push("Hover raise")
    if (options.pieCallout !== false) parts.push("Outside callout")
    if (options.showTooltip === false) parts.push("No tooltip")
  } else if (kind === "stat") {
    if (options.statTone) parts.push(`${options.statTone} tone`)
    if (options.statLabelPosition === "top-right") parts.push("Label top-right")
    if (options.showSparkline !== false) parts.push(`Sparkline (${options.sparklinePlacement ?? "side"})`)
  } else if (kind === "table") {
    if (options.tableDisplay) {
      parts.push(
        options.tableDisplay === "gradient-gauge"
          ? "Gradient gauge"
          : options.tableDisplay === "lcd-gauge"
            ? "LCD gauge"
            : options.tableDisplay === "color-bg"
              ? "Color cells"
              : options.tableDisplay === "gauge"
                ? "Basic gauge"
                : "Plain",
      )
    }
    if (options.cellSize) parts.push(options.cellSize)
  } else if (kind === "record-table") {
    if (options.recordGaugeMode) parts.push(`${options.recordGaugeMode} gauge`)
    if (options.recordSparklineStyle) parts.push(`${options.recordSparklineStyle} sparkline`)
    if (options.recordStatusStyle) parts.push(`${options.recordStatusStyle} status`)
    if (options.cellSize) parts.push(options.cellSize)
  } else if (kind === "record-list") {
    if (options.recordCardStyle) parts.push(`${options.recordCardStyle} cards`)
    if (options.recordCardMedia && options.recordCardMedia !== "auto") parts.push(`${options.recordCardMedia} visuals`)
  } else if (kind === "record-treemap") {
    if (options.treemapSizeBy) parts.push(`${options.treemapSizeBy} sizing`)
    if (cfg.value) parts.push(`size: ${cfg.value}`)
    if (options.thresholds?.length) parts.push("Thresholds")
    else if (options.colorRamp) parts.push(`${options.colorRamp} ramp`)
  } else if (kind === "record-matrix") {
    if (options.cellSize) parts.push(options.cellSize)
    if (options.thresholds?.length) parts.push("Thresholds")
    else if (options.colorRamp) parts.push(`${options.colorRamp} ramp`)
  } else if (kind === "heatmap" || kind === "status-grid") {
    if (options.cellSize) parts.push(options.cellSize)
    if (kind === "status-grid" && options.maxFields !== undefined) parts.push(options.maxFields === 0 ? "Dots" : `${options.maxFields} fields`)
    if (options.thresholds?.length) parts.push("Custom thresholds")
  } else if (kind === "threshold-gauge") {
    if (cfg.display) parts.push(String(cfg.display))
    if (options.thresholds?.length) parts.push("Custom thresholds")
  } else if (kind === "slo-summary") {
    if (options.sloColors) parts.push("Custom SLO colors")
  } else if (kind === "traces") {
    if (options.traceView) parts.push(options.traceView === "waterfall" ? "Waterfall view" : "List view")
    if (options.traceColorMode) parts.push(`Color by ${options.traceColorMode}`)
    if (options.traceIconMode && options.traceIconMode !== "auto") {
      parts.push(options.traceIconMode === "none" ? "Icons off" : `${options.traceIconMode} icons`)
    }
    if (options.traceIcons?.length) {
      parts.push(`${options.traceIcons.length} custom ${options.traceIcons.length === 1 ? "icon" : "icons"}`)
    }
  } else if (kind === "distribution-heatmap" || kind === "kubernetes-throttle-matrix") {
    if (options.thresholds?.length) parts.push("Threshold bands")
    else if (options.colorRamp) parts.push(`${options.colorRamp} ramp`)
  } else if (kind === "incident-calendar") {
    if (cfg.colorMode === "thresholds" || options.thresholds?.length) parts.push("Thresholds")
    else if (options.colorRamp) parts.push(`${options.colorRamp} ramp`)
  } else if (kind === "connection-map") {
    if (options.mapRegion && options.mapRegion !== "global") {
      parts.push(MAP_REGION_OPTIONS.find((r) => r.id === options.mapRegion)?.label ?? options.mapRegion)
    }
    if (options.mapStyle) parts.push(`${options.mapStyle} map`)
    if (options.mapShowStateBorders) parts.push("States")
    if (options.mapShowLabels) parts.push("Labels")
    if (options.mapZoomEnabled === false) parts.push("Zoom locked")
    if (cfg.display) parts.push(String(cfg.display))
  } else if (kind === "geo-heatmap") {
    if (options.mapRegion && options.mapRegion !== "global") {
      parts.push(MAP_REGION_OPTIONS.find((r) => r.id === options.mapRegion)?.label ?? options.mapRegion)
    }
    if (cfg.mode) parts.push(cfg.mode === "grid" ? "Honeycomb" : "World map")
    if (options.mapStyle) parts.push(`${options.mapStyle} map`)
    if (options.mapShowStateBorders) parts.push("States")
    if (options.mapShowLabels) parts.push("Labels")
    if (options.mapZoomEnabled === false) parts.push("Zoom locked")
    if (options.thresholds?.length) parts.push("Thresholds")
    else if (options.colorRamp) parts.push(`${options.colorRamp} ramp`)
  } else if (kind === "pipeline-topology") {
    if (options.pipelineStyle) parts.push(`${options.pipelineStyle} style`)
    if (options.thresholds?.length) parts.push("Threshold edges")
  } else if (kind === "kubernetes-placement") {
    parts.push(cfg.resource === "memory" ? "Memory" : "CPU")
    if (cfg.groupBy) parts.push(`by ${String(cfg.groupBy)}`)
    if (cfg.colorBy) parts.push(`color: ${String(cfg.colorBy)}`)
  } else if (kind === "kubernetes-resource-bars") {
    const theme = options.resourceLabelTheme ?? (typeof cfg.labelTheme === "string" ? cfg.labelTheme : undefined)
    if (theme) {
      const label = RESOURCE_LABEL_THEME_OPTIONS.find((item) => item.value === theme)?.label ?? theme
      parts.push(`${label} labels`)
    }
    if (typeof cfg.groupLabel === "string") parts.push(`by ${cfg.groupLabel}`)
  }
  return parts
}
