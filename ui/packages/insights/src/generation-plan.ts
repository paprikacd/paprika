import { analyzeBindingRepairs, type BindingRepairAnalysis } from "./binding-repair";
import { GRID_COLUMNS, pixelsToRows } from "./grid-geometry";
import { canvasLayout } from "./responsive-layout";
import {
  dashboardSchema,
  type Dashboard,
  type DataKind,
  type Provider,
  type QueryResult,
  type Widget,
  type WidgetOptions,
} from "./schema";
import { getWidgetDefinition } from "./widget-registry";

export type SourceAvailabilityState =
  | "available"
  | "missing_provider"
  | "capability_mismatch";

export interface PanelCapabilityAssessment {
  panelId: string;
  sourceAvailability: SourceAvailabilityState;
  rendererSupport: "registered" | "unregistered";
  hostOwnedInteractions: string[];
  proposedCapabilities: string[];
  droppedUnsupportedKeys: string[];
}

export interface GenerationDegradedStates {
  noData: string;
  stale: string;
  partial: string;
  failed: string;
}

export interface GenerationPanelPlan {
  id: string;
  title: string;
  description?: string;
  type: Widget["type"];
  pluginId?: string;
  dataKind?: DataKind;
  providerId: string;
  query: string;
  unit: string;
  /** Optional explicit unit binding metadata recorded for review. */
  unitBinding?: { expectedUnit: string; sourceUnit?: string };
  /** Explicit stable color rule or hex for identity continuity (#257). */
  stableIdentityColor?: string;
  showSparkline?: boolean;
  /** Preserves explicitly authored "background"; ordinary KPI generation defaults to "side". */
  sparklinePlacement?: "side" | "background";
  /** Lower number renders earlier on narrow 390px viewports. */
  responsivePriority: number;
  layout?: Partial<Widget["layout"]>;
  config?: Record<string, unknown>;
  /** Raw authored options; unsupported or proposed keys are filtered before compilation. */
  options?: Record<string, unknown>;
  /** Proposed capabilities noted in the review plan but never emitted into saved JSON. */
  proposedCapabilities?: string[];
}

export interface DashboardGenerationPlan {
  id: string;
  title: string;
  description?: string;
  primaryQuestion: string;
  comparisonPopulation: string;
  authoritativeTime: {
    timeRange: Dashboard["timeRange"];
    timeZone: string;
    refreshInterval?: number;
  };
  evidenceDestination: "docked_inspector" | "panel_inline";
  degradedStates: GenerationDegradedStates;
  panels: GenerationPanelPlan[];
}

export interface CompiledGenerationResult {
  dashboard: Dashboard;
  capabilities: PanelCapabilityAssessment[];
  responsive390Order: string[];
  validationIssues: { panelId: string; analysis: BindingRepairAnalysis }[];
  valid: boolean;
}

const HOST_OWNED_INTERACTIONS: Record<Widget["type"], string[]> = {
  timeseries: ["docked_inspector", "shared_time_cursor", "reading_pause", "exact_data_table", "time_window_lens"],
  bar: ["docked_inspector", "exact_data_table", "reading_pause"],
  stat: ["reading_pause", "observation_tooltip"],
  table: ["exact_data_table", "reading_pause"],
  traces: ["trace_waterfall", "span_inspector", "related_log_correlation"],
  heatmap: ["observation_tooltip", "reading_pause"],
  plugin: ["docked_inspector", "reading_pause"],
};

const SUPPORTED_OPTION_KEYS = new Set([
  "background",
  "textColor",
  "decimals",
  "display",
  "curve",
  "lineWidth",
  "fillOpacity",
  "showLegend",
  "showLabels",
  "showValues",
  "showGrid",
  "gridX",
  "showZeroLine",
  "showSparkline",
  "showStatBar",
  "sparklinePlacement",
  "statIcon",
  "statLabelPosition",
  "statTone",
  "palette",
  "colorRamp",
  "seriesColors",
  "seriesColorMode",
  "gridStyle",
  "stacked",
  "showPoints",
  "barRadius",
  "barGap",
  "min",
  "max",
  "legendStats",
  "cellSize",
  "tableDisplay",
  "recordSparklineStyle",
  "recordGaugeMode",
  "recordStatusStyle",
  "recordCardStyle",
  "recordCardMedia",
  "treemapSizeBy",
  "mapStyle",
  "mapRegion",
  "mapShowCountryBorders",
  "mapShowStateBorders",
  "mapShowLabels",
  "pipelineStyle",
  "sloColors",
  "traceView",
  "traceColorMode",
  "traceIconMode",
  "traceIcons",
  "resourceLabelTheme",
  "pieCallout",
  "xAxisLabel",
  "yAxisLabel",
  "axisUnit",
  "plotInsetLeft",
  "plotInsetRight",
  "thresholds",
  "referenceLines",
  "showTooltip",
  "staleAfterSeconds",
  "timeAxis",
  "baseline",
  "compare",
  "tooltipView",
  "tooltipDecimals",
  "tooltipShowUnit",
]);

function inferPanelDataKind(panel: GenerationPanelPlan): DataKind {
  if (panel.dataKind) return panel.dataKind;
  if (panel.type === "traces") return "traces";
  if (panel.type === "plugin" && panel.pluginId) {
    const def = getWidgetDefinition("plugin", panel.pluginId);
    if (def) return def.dataKind;
  }
  return "metrics";
}

function minimumHeightRowsForPanel(panel: GenerationPanelPlan, def: ReturnType<typeof getWidgetDefinition>): number {
  if (panel.type === "stat") {
    // Avoid internal scrollbars on short KPI cards: ordinary KPIs need at least h=2 (h=3 if description or stat bar).
    const hasExtra = Boolean(panel.description) || Boolean(panel.options?.showStatBar);
    return hasExtra ? 3 : 2;
  }
  if (def?.sizing?.minHeightFor) {
    const px = def.sizing.minHeightFor(panel.config as Widget["config"]);
    if (px) return Math.max(2, pixelsToRows(px));
  }
  if (def?.sizing?.minHeight) {
    return Math.max(2, pixelsToRows(def.sizing.minHeight));
  }
  if (panel.type === "timeseries" || panel.type === "traces") return 5;
  return 4;
}

/**
 * Compiles a review-side DashboardGenerationPlan into a canonical, schema-validated Dashboard document (#259).
 * - Emits explicit sparklinePlacement: "side" on ordinary KPI generation while preserving authored "background".
 * - Classifies source availability, renderer registration, host-owned interactions, and proposed capabilities.
 * - Strips unsupported/proposed properties before dashboardSchema.parse.
 * - Uses maintained widget sizing metadata so short KPI cards never overflow into internal scrollbars.
 * - Produces explicit 390px responsive reading priority order.
 */
export function compileGenerationPlan(input: {
  plan: DashboardGenerationPlan;
  providers: readonly Provider[];
  sampleResults?: Readonly<Record<string, QueryResult>>;
}): CompiledGenerationResult {
  const providerById = new Map(input.providers.map((p) => [p.id, p]));
  const capabilities: PanelCapabilityAssessment[] = [];
  const validationIssues: { panelId: string; analysis: BindingRepairAnalysis }[] = [];
  const widgets: Widget[] = [];

  let cursorX = 0;
  let cursorY = 0;
  let rowHeight = 0;

  for (const panel of input.plan.panels) {
    const def =
      panel.type === "plugin"
        ? panel.pluginId
          ? getWidgetDefinition("plugin", panel.pluginId)
          : undefined
        : getWidgetDefinition(panel.type);

    const dataKind = inferPanelDataKind(panel);
    const provider = providerById.get(panel.providerId);
    const sourceAvailability: SourceAvailabilityState = !provider
      ? "missing_provider"
      : provider.capabilities.includes(dataKind)
        ? "available"
        : "capability_mismatch";

    // Filter out any unsupported/proposed option keys so invalid properties never enter saved JSON.
    const cleanOptions: Record<string, unknown> = {};
    const droppedUnsupportedKeys: string[] = [];
    for (const [key, value] of Object.entries(panel.options ?? {})) {
      if (SUPPORTED_OPTION_KEYS.has(key)) {
        cleanOptions[key] = value;
      } else {
        droppedUnsupportedKeys.push(key);
      }
    }

    // Explicit side-sparkline placement on new ordinary KPI generation when sparkline is enabled,
    // while strictly preserving deliberately authored "background" placement.
    if (panel.type === "stat") {
      const sparklineOn = panel.showSparkline ?? cleanOptions.showSparkline === true;
      if (panel.showSparkline !== undefined) {
        cleanOptions.showSparkline = panel.showSparkline;
      }
      const authoredPlacement = panel.sparklinePlacement ?? (cleanOptions.sparklinePlacement as "side" | "background" | undefined);
      if (authoredPlacement) {
        cleanOptions.sparklinePlacement = authoredPlacement;
      } else if (sparklineOn) {
        cleanOptions.sparklinePlacement = "side";
      }
    }

    const defaultW = panel.type === "stat" ? 4 : panel.type === "timeseries" || panel.type === "traces" ? 12 : 6;
    const minH = minimumHeightRowsForPanel(panel, def);
    const w = Math.max(2, Math.min(GRID_COLUMNS, panel.layout?.w ?? defaultW));
    const h = Math.max(minH, panel.layout?.h ?? minH);

    let x = panel.layout?.x;
    let y = panel.layout?.y;
    if (x === undefined || y === undefined) {
      if (cursorX + w > GRID_COLUMNS) {
        cursorX = 0;
        cursorY += rowHeight;
        rowHeight = 0;
      }
      x = cursorX;
      y = cursorY;
      cursorX += w;
      rowHeight = Math.max(rowHeight, h);
    }

    const widget: Widget = {
      id: panel.id,
      title: panel.title,
      ...(panel.description ? { description: panel.description } : {}),
      type: panel.type,
      ...(panel.type === "plugin" && panel.pluginId ? { pluginId: panel.pluginId, dataKind } : {}),
      providerId: panel.providerId,
      query: panel.query,
      unit: panel.unit,
      ...(panel.stableIdentityColor ? { color: panel.stableIdentityColor } : {}),
      ...(Object.keys(cleanOptions).length > 0 ? { options: cleanOptions as WidgetOptions } : {}),
      ...(panel.config ? { config: panel.config as Widget["config"] } : {}),
      layout: { x, y, w, h },
    };

    widgets.push(widget);

    capabilities.push({
      panelId: panel.id,
      sourceAvailability,
      rendererSupport: def ? "registered" : "unregistered",
      hostOwnedInteractions: [...HOST_OWNED_INTERACTIONS[panel.type]],
      proposedCapabilities: [...(panel.proposedCapabilities ?? [])],
      droppedUnsupportedKeys,
    });

    const sample = input.sampleResults?.[panel.id];
    if (sample && def) {
      const analysis = analyzeBindingRepairs(def, panel.config, sample, undefined, panel.unit);
      if (!analysis.canApply) {
        validationIssues.push({ panelId: panel.id, analysis });
      }
    }
  }

  const rawDashboard = {
    schemaVersion: 1 as const,
    id: input.plan.id,
    title: input.plan.title,
    description: input.plan.description ?? input.plan.primaryQuestion,
    timeRange: input.plan.authoritativeTime.timeRange,
    timeZone: input.plan.authoritativeTime.timeZone,
    refreshInterval: input.plan.authoritativeTime.refreshInterval ?? 0,
    widgets,
  };

  // Enforce canonical Insights dashboard schema mechanically so unsupported properties cannot persist.
  const dashboard = dashboardSchema.parse(rawDashboard);

  // Explicit 390px priority order (sorted by responsivePriority asc, ties broken by desktop order).
  const responsive390Order = [...input.plan.panels]
    .sort((a, b) => a.responsivePriority - b.responsivePriority)
    .map((p) => p.id);

  // Also verify stacked 390px canvasLayout projection produces valid non-overlapping positions.
  canvasLayout(dashboard.widgets, "stacked", 390);

  return {
    dashboard,
    capabilities,
    responsive390Order,
    validationIssues,
    valid:
      validationIssues.length === 0 &&
      capabilities.every((c) => c.rendererSupport === "registered"),
  };
}
