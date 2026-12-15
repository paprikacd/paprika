import {
  resolveDashboardVariables,
  resolveDrilldown,
  type DashboardNavigation,
  type DrilldownContext,
  type VariableValues,
} from "./drilldown"
import { isApplicationLink, type Dashboard, type Drilldown, type Widget, type WidgetLink } from "./schema"

/**
 * Computes the destination time bounds (in Unix seconds) for a contextual drilldown.
 * When the user pinned a specific sample (`timestampMs`) inside a window wider than 30 minutes,
 * focuses onto a 30-minute (±15m) inspection window centered on that sample (clamped within
 * `currentBounds`) so the clicked spike or incident sits right in the center of the target chart.
 */
export function computeDrilldownTimeBounds(
  currentBounds: { start: number; end: number } | undefined,
  timestampMs?: number,
): { start: number; end: number } | undefined {
  if (!currentBounds) return undefined
  const { start, end } = currentBounds
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return currentBounds
  if (timestampMs === undefined || !Number.isFinite(timestampMs)) return currentBounds

  const tsSec = Math.floor(timestampMs / 1000)
  const totalSpan = end - start
  const focusHalfWindow = 900 // 15 minutes each side = 30m focused inspection window

  if (totalSpan <= focusHalfWindow * 2) return currentBounds
  if (tsSec < start || tsSec > end) return currentBounds

  let focusedStart = tsSec - focusHalfWindow
  let focusedEnd = tsSec + focusHalfWindow

  if (focusedStart < start) {
    focusedStart = start
    focusedEnd = Math.min(end, start + focusHalfWindow * 2)
  } else if (focusedEnd > end) {
    focusedEnd = end
    focusedStart = Math.max(start, end - focusHalfWindow * 2)
  }

  return { start: focusedStart, end: focusedEnd }
}

const VARIABLE_LABEL_ALIASES: Readonly<Record<string, readonly string[]>> = {
  service: ["service", "app", "workload", "component"],
  namespace: ["namespace", "ns"],
  workload: ["workload", "service", "deployment", "app"],
  region: ["region", "zone"],
  cluster: ["cluster"],
  instance: ["instance", "pod"],
}

function findMatchingVariableValue(
  variableName: string,
  context: DrilldownContext,
  sourceVariables?: VariableValues,
): string | string[] | undefined {
  const aliases = VARIABLE_LABEL_ALIASES[variableName] ?? [variableName]

  if (context.labels) {
    for (const key of aliases) {
      if (Object.hasOwn(context.labels, key) && context.labels[key]) {
        return context.labels[key]
      }
    }
  }

  if (sourceVariables) {
    for (const key of aliases) {
      if (Object.hasOwn(sourceVariables, key)) {
        const val = sourceVariables[key]
        if (typeof val === "string" && val.length > 0) return val
        if (Array.isArray(val) && val.length > 0) return val
      }
    }
  }

  return undefined
}

/**
 * Resolves a dashboard drilldown while automatically carrying over:
 * 1. Explicit `link.bindings`
 * 2. Focused time window around the pinned observation (`from` / `to`)
 * 3. Any matching declared variables on `target` (e.g. `service`, `region`, `namespace`)
 *    derived from the pinned observation's labels or the active source dashboard's variables.
 */
export function resolveContextualDrilldown(
  link: Drilldown,
  context: DrilldownContext,
  target: Dashboard,
  sourceVariables?: VariableValues,
  currentBounds?: { start: number; end: number },
): DashboardNavigation {
  const focusedBounds = computeDrilldownTimeBounds(currentBounds, context.timestamp)
  const base = resolveDrilldown(link, context, target, focusedBounds)

  const explicitVars = new Set((link.bindings ?? []).map((b) => b.variable))
  const mergedOverrides: VariableValues = { ...(base.variables ?? {}) }

  for (const definition of target.variables ?? []) {
    if (explicitVars.has(definition.name)) continue
    const carried = findMatchingVariableValue(definition.name, context, sourceVariables)
    if (carried === undefined) continue

    // If the target variable is single-select and source carried a list, pick the first value.
    const candidate =
      !definition.multi && Array.isArray(carried) ? carried[0] : carried
    if (candidate === undefined) continue

    mergedOverrides[definition.name] = candidate
  }

  let resolvedVars = base.variables
  try {
    resolvedVars = resolveDashboardVariables(target, mergedOverrides)
  } catch {
    // Keep base resolved variables if a carried value doesn't fit the target's variable schema.
  }

  return {
    ...base,
    ...(resolvedVars && Object.keys(resolvedVars).length > 0 ? { variables: resolvedVars } : {}),
  }
}

/**
 * Ensures an embedded widget (e.g. inside the Paprika Application detail view) always exposes
 * a primary drilldown into its associated dashboard plus any configured widget drilldowns,
 * without duplicating links to the same dashboard.
 */
export function ensureEmbeddedWidgetDrilldowns(
  widget: Widget,
  parentDashboard: Pick<Dashboard, "id" | "title">,
): WidgetLink[] {
  const existing = widget.drilldowns ?? []
  const alreadyLinksParent = existing.some(
    (link) => !isApplicationLink(link) && link.dashboardId === parentDashboard.id,
  )
  if (alreadyLinksParent) {
    return existing
  }
  const primaryLink: Drilldown = {
    id: `inspect-${parentDashboard.id}`,
    title: `Inspect in ${parentDashboard.title}`,
    dashboardId: parentDashboard.id,
    carryTimeRange: true,
  }
  return [primaryLink, ...existing]
}

/**
 * Formats a concise human-readable summary of the pinned observation's fields and timestamp
 * that will be carried into the destination dashboard on drilldown.
 */
export function formatDrilldownContextSummary(context: DrilldownContext): string {
  const parts: string[] = []
  const service = context.labels?.service ?? context.labels?.workload ?? context.labels?.app
  if (service) parts.push(`service=${service}`)
  const namespace = context.labels?.namespace
  if (namespace) parts.push(`ns=${namespace}`)
  if (context.timestamp !== undefined && Number.isFinite(context.timestamp)) {
    const start = new Date(context.timestamp - 15 * 60 * 1000)
    const end = new Date(context.timestamp + 15 * 60 * 1000)
    const fmt = (d: Date) =>
      `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`
    parts.push(`window ${fmt(start)}–${fmt(end)}`)
  }
  return parts.join(" · ")
}
