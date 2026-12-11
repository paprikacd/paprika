import { diffJSON, type FieldChange, type JSONObject, type JSONValue } from "./dashboard-diff"
import { dashboardAsSent } from "./layout-compaction"
import type { Dashboard, Provider, Widget } from "./schema"

export type RevisionChangeCategory = "Data" | "Appearance"

export type RevisionChangeDomain =
  | "Time window"
  | "Source"
  | "Query"
  | "Variables"
  | "Bindings"
  | "Unit"
  | "Thresholds"
  | "Layout"
  | "Presentation"
  | "Widget"
  | "Dashboard"

export interface SemanticRevisionChange {
  id: string
  category: RevisionChangeCategory
  domain: RevisionChangeDomain
  field: string
  path: string
  kind: FieldChange["kind"]
  beforeText: string
  afterText: string
  widgetId?: string
  widgetTitle?: string
}

export interface SemanticRevisionDiff {
  entries: SemanticRevisionChange[]
  totalChanges: number
  dataChanges: number
  appearanceChanges: number
  truncated: boolean
}

export interface SchematicWidgetPreview {
  id: string
  title: string
  type: string
  providerId: string
  layout: Widget["layout"]
}

export interface RevisionDefinitionSummary {
  title: string
  timeRangeLabel: string
  refreshLabel: string
  widgetCount: number
  variableCount: number
  providerIds: string[]
  widgets: SchematicWidgetPreview[]
}

const MAX_VALUE_LENGTH = 200

const TIME_RANGE_LABELS: Record<string, string> = {
  "15m": "15 minutes",
  "30m": "30 minutes",
  "1h": "60 minutes",
  "6h": "6 hours",
  "24h": "24 hours",
  "7d": "7 days",
  "30d": "30 days",
}

const APPEARANCE_OPTION_KEYS = new Set([
  "seriesColors",
  "palette",
  "colorRamp",
  "thresholds",
  "referenceLines",
  "decimals",
  "showLegend",
  "showLabels",
  "showValues",
  "showSparkline",
  "sparklinePlacement",
  "gridStyle",
  "fillOpacity",
  "lineWidth",
  "barRadius",
  "curve",
  "stacked",
  "scale",
  "min",
  "max",
  "axisLabel",
  "legendPosition",
  "tooltipMode",
  "pipelineStyle",
  "sloColors",
  "traceIcons",
  "sparkline",
  "compact",
  "orientation",
  "sort",
])

const APPEARANCE_CONFIG_KEYS = new Set([
  "palette",
  "colorRamp",
  "showLabels",
  "showValues",
  "showLegend",
  "decimals",
  "thresholds",
  "colors",
  "barRadius",
  "orientation",
  "compact",
  "displayMode",
])

function formatScalar(value: JSONValue | undefined, path: string): string {
  if (value === undefined) return "none"
  if (typeof value === "string") {
    if (path === "timeRange" && TIME_RANGE_LABELS[value]) return TIME_RANGE_LABELS[value]
    return value.length > MAX_VALUE_LENGTH ? `${value.slice(0, MAX_VALUE_LENGTH)}…` : value
  }
  if (typeof value === "number" || typeof value === "boolean" || value === null) {
    if (path === "refreshInterval" && typeof value === "number") return value === 0 ? "Off" : `${value}s`
    return String(value)
  }
  const encoded = JSON.stringify(value)
  return encoded.length > MAX_VALUE_LENGTH ? `${encoded.slice(0, MAX_VALUE_LENGTH)}…` : encoded
}

interface Classification {
  category: RevisionChangeCategory
  domain: RevisionChangeDomain
  field: string
  widgetId?: string
  widgetTitle?: string
}

function classifyWidgetField(
  subPath: string,
  kind: FieldChange["kind"],
  widgetId: string,
  widgetTitle: string,
): Classification {
  if (!subPath) {
    return {
      category: "Data",
      domain: "Widget",
      field: kind === "add" ? `Added panel · ${widgetTitle}` : kind === "remove" ? `Removed panel · ${widgetTitle}` : `Panel · ${widgetTitle}`,
      widgetId,
      widgetTitle,
    }
  }
  if (subPath === "providerId") {
    return { category: "Data", domain: "Source", field: `${widgetTitle} · Data source`, widgetId, widgetTitle }
  }
  if (subPath === "query") {
    return { category: "Data", domain: "Query", field: `${widgetTitle} · Query`, widgetId, widgetTitle }
  }
  if (subPath === "queryRef" || subPath.startsWith("queryRef.")) {
    const isBinding = subPath.includes("bindings")
    return {
      category: "Data",
      domain: isBinding ? "Bindings" : "Query",
      field: isBinding ? `${widgetTitle} · Query bindings` : `${widgetTitle} · Saved query`,
      widgetId,
      widgetTitle,
    }
  }
  if (subPath === "unit") {
    return { category: "Data", domain: "Unit", field: `${widgetTitle} · Unit`, widgetId, widgetTitle }
  }
  if (subPath === "type" || subPath === "pluginId" || subPath === "dataKind") {
    return { category: "Data", domain: "Widget", field: `${widgetTitle} · Visualization`, widgetId, widgetTitle }
  }
  if (subPath === "annotationSource" || subPath.startsWith("annotationSource.")) {
    return { category: "Data", domain: "Query", field: `${widgetTitle} · Event source`, widgetId, widgetTitle }
  }
  if (subPath === "drilldowns" || subPath.startsWith("drilldowns") || subPath === "selectionBindings" || subPath.startsWith("selectionBindings")) {
    return { category: "Data", domain: "Bindings", field: `${widgetTitle} · Links & bindings`, widgetId, widgetTitle }
  }
  if (subPath === "config" || subPath.startsWith("config.")) {
    const key = subPath.slice("config.".length).split(/[.[]/)[0] ?? ""
    if (key === "thresholds") {
      return { category: "Appearance", domain: "Thresholds", field: `${widgetTitle} · Thresholds`, widgetId, widgetTitle }
    }
    if (APPEARANCE_CONFIG_KEYS.has(key)) {
      return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · ${key}`, widgetId, widgetTitle }
    }
    return { category: "Data", domain: "Bindings", field: key ? `${widgetTitle} · Config (${key})` : `${widgetTitle} · Config`, widgetId, widgetTitle }
  }
  if (subPath === "layout" || subPath.startsWith("layout.")) {
    return { category: "Appearance", domain: "Layout", field: `${widgetTitle} · Layout`, widgetId, widgetTitle }
  }
  if (subPath === "color") {
    return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · Series color`, widgetId, widgetTitle }
  }
  if (subPath === "title" || subPath === "description") {
    return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · ${subPath === "title" ? "Title" : "Description"}`, widgetId, widgetTitle }
  }
  if (subPath === "options" || subPath.startsWith("options.")) {
    const rest = subPath.slice("options.".length)
    const optionKey = rest.split(/[.[]/)[0] ?? ""
    if (optionKey === "thresholds" || optionKey === "referenceLines") {
      return {
        category: "Appearance",
        domain: "Thresholds",
        field: optionKey === "thresholds" ? `${widgetTitle} · Thresholds` : `${widgetTitle} · Reference lines`,
        widgetId,
        widgetTitle,
      }
    }
    if (optionKey === "seriesColors") {
      return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · Series color`, widgetId, widgetTitle }
    }
    if (optionKey === "compare" || optionKey === "baseline") {
      return {
        category: "Data",
        domain: "Query",
        field: optionKey === "compare" ? `${widgetTitle} · Comparison window` : `${widgetTitle} · Baseline band`,
        widgetId,
        widgetTitle,
      }
    }
    if (optionKey === "tooltipView") {
      if (rest.includes(".source") || rest === "tooltipView.source") {
        return { category: "Data", domain: "Query", field: `${widgetTitle} · Tooltip query`, widgetId, widgetTitle }
      }
      return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · Tooltip view`, widgetId, widgetTitle }
    }
    if (APPEARANCE_OPTION_KEYS.has(optionKey)) {
      return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · ${optionKey}`, widgetId, widgetTitle }
    }
    return { category: "Appearance", domain: "Presentation", field: optionKey ? `${widgetTitle} · ${optionKey}` : `${widgetTitle} · Options`, widgetId, widgetTitle }
  }
  return { category: "Appearance", domain: "Presentation", field: `${widgetTitle} · ${subPath}`, widgetId, widgetTitle }
}

function classifyChange(
  change: FieldChange,
  widgetTitles: ReadonlyMap<string, string>,
): Classification {
  const widgetMatch = /^widgets\[id=([^\]]+)\](?:\.(.*))?$/.exec(change.path)
  if (widgetMatch) {
    const widgetId = widgetMatch[1]
    const subPath = widgetMatch[2] ?? ""
    const widgetTitle = widgetTitles.get(widgetId) ?? widgetId
    return classifyWidgetField(subPath, change.kind, widgetId, widgetTitle)
  }
  if (change.path === "widgets") {
    return { category: "Appearance", domain: "Layout", field: "Panel order" }
  }
  if (change.path === "timeRange" || change.path === "customTimeRange" || change.path.startsWith("customTimeRange.")) {
    return { category: "Data", domain: "Time window", field: "Global window" }
  }
  if (change.path === "timeZone") {
    return { category: "Data", domain: "Time window", field: "Time zone" }
  }
  if (change.path === "refreshInterval") {
    return { category: "Data", domain: "Time window", field: "Auto refresh" }
  }
  if (change.path === "variables" || change.path.startsWith("variables")) {
    const varMatch = /^variables\[name=([^\]]+)\]/.exec(change.path)
    return {
      category: "Data",
      domain: "Variables",
      field: varMatch ? `Variable · ${varMatch[1]}` : "Dashboard variables",
    }
  }
  if (change.path === "annotationSource" || change.path.startsWith("annotationSource.")) {
    return { category: "Data", domain: "Query", field: "Recorded events source" }
  }
  if (change.path === "covers" || change.path.startsWith("covers.")) {
    return { category: "Data", domain: "Bindings", field: "Covered applications" }
  }
  if (change.path === "title") {
    return { category: "Appearance", domain: "Dashboard", field: "Dashboard title" }
  }
  if (change.path === "description") {
    return { category: "Appearance", domain: "Dashboard", field: "Dashboard description" }
  }
  if (change.path === "folder") {
    return { category: "Appearance", domain: "Dashboard", field: "Folder" }
  }
  return { category: "Appearance", domain: "Dashboard", field: change.path }
}

/**
 * Semantic revision diff between two canonical dashboard definitions, classifying each change into Data vs
 * Appearance with domain metadata and panel identity so callers can inspect or focus affected panels.
 */
export function diffRevisions(from: Dashboard, to: Dashboard): SemanticRevisionDiff {
  const before = dashboardAsSent(from) as unknown as JSONObject
  const after = dashboardAsSent(to) as unknown as JSONObject
  const raw = diffJSON(before, after)

  const widgetTitles = new Map<string, string>()
  for (const w of from.widgets) widgetTitles.set(w.id, w.title || w.id)
  for (const w of to.widgets) widgetTitles.set(w.id, w.title || w.id)

  const entries: SemanticRevisionChange[] = raw.changes.map((change, index) => {
    const info = classifyChange(change, widgetTitles)
    return {
      id: `${change.path}-${index}`,
      category: info.category,
      domain: info.domain,
      field: info.field,
      path: change.path,
      kind: change.kind,
      beforeText: formatScalar(change.before, change.path),
      afterText: formatScalar(change.after, change.path),
      ...(info.widgetId ? { widgetId: info.widgetId, widgetTitle: info.widgetTitle } : {}),
    }
  })

  let dataChanges = 0
  let appearanceChanges = 0
  for (const entry of entries) {
    if (entry.category === "Data") dataChanges++
    else appearanceChanges++
  }

  return {
    entries,
    totalChanges: raw.totalChanges,
    dataChanges,
    appearanceChanges,
    truncated: raw.truncated,
  }
}

/** Provider IDs referenced by a revision that are not present in the workspace's configured providers. */
export function missingRevisionProviders(revision: Dashboard, providers: readonly Pick<Provider, "id">[]): string[] {
  const available = new Set(providers.map((provider) => provider.id))
  const referenced = collectRevisionProviderIds(revision)
  return referenced.filter((id) => !available.has(id))
}

/** Deduplicated sorted provider IDs referenced anywhere in a dashboard definition. */
export function collectRevisionProviderIds(dashboard: Dashboard): string[] {
  const ids = new Set<string>()
  for (const variable of dashboard.variables ?? []) {
    if (variable.source?.type === "labelValues" && variable.source.providerId) ids.add(variable.source.providerId)
  }
  for (const widget of dashboard.widgets) {
    if (widget.providerId) ids.add(widget.providerId)
    const tipSource = widget.options?.tooltipView?.source
    if (tipSource && tipSource.type === "query" && tipSource.providerId) ids.add(tipSource.providerId)
  }
  return [...ids].sort()
}

/** Deduplicated sorted saved-query IDs referenced anywhere in a dashboard definition. */
export function referencedRevisionSavedQueries(dashboard: Dashboard): string[] {
  const ids = new Set<string>()
  if (dashboard.annotationSource?.queryRef?.id) ids.add(dashboard.annotationSource.queryRef.id)
  for (const variable of dashboard.variables ?? []) {
    if (variable.source?.type === "savedQuery" && variable.source.queryRef.id) ids.add(variable.source.queryRef.id)
  }
  for (const widget of dashboard.widgets) {
    if (widget.queryRef?.id) ids.add(widget.queryRef.id)
    if (widget.annotationSource?.queryRef?.id) ids.add(widget.annotationSource.queryRef.id)
    const tipSource = widget.options?.tooltipView?.source
    if (tipSource && tipSource.type === "saved" && tipSource.ref.id) ids.add(tipSource.ref.id)
  }
  return [...ids].sort()
}

/** Compact schematic summary of a dashboard definition (not historical telemetry). */
export function summarizeRevisionDefinition(dashboard: Dashboard): RevisionDefinitionSummary {
  const timeRangeLabel = dashboard.customTimeRange
    ? `${dashboard.customTimeRange.from} → ${dashboard.customTimeRange.to}`
    : (TIME_RANGE_LABELS[dashboard.timeRange] ?? dashboard.timeRange)
  const refreshLabel = dashboard.customTimeRange
    ? "Paused (fixed window)"
    : dashboard.refreshInterval === 0
      ? "Off"
      : `${dashboard.refreshInterval}s`
  return {
    title: dashboard.title,
    timeRangeLabel,
    refreshLabel,
    widgetCount: dashboard.widgets.length,
    variableCount: dashboard.variables?.length ?? 0,
    providerIds: collectRevisionProviderIds(dashboard),
    widgets: dashboard.widgets.map((widget) => ({
      id: widget.id,
      title: widget.title || widget.id,
      type: widget.type === "plugin" && widget.pluginId ? widget.pluginId : widget.type,
      providerId: widget.providerId,
      layout: widget.layout,
    })),
  }
}
