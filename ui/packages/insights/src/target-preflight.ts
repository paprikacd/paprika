import {
  analyzeBindingRepairs,
  findSupportedUnitConversion,
  inferUnitFromFieldName,
  normalizeUnitName,
  type ExecutableUnitConversion,
} from "./binding-repair";
import { documentFingerprint } from "./fingerprint";
import {
  dashboardSchema,
  type Dashboard,
  type DataKind,
  type Provider,
  type QueryRequest,
  type QueryResult,
  type SavedQuery,
  type Widget,
} from "./schema";
import { getWidgetDefinition } from "./widget-registry";

/** Exact F17 / #232 bounded sample limits: 5 minutes, maximum 20 series. */
export const PREFLIGHT_SAMPLE_WINDOW_MINUTES = 5;
export const PREFLIGHT_SAMPLE_WINDOW_SECONDS = PREFLIGHT_SAMPLE_WINDOW_MINUTES * 60;
export const PREFLIGHT_MAX_SERIES = 20;

export type PreflightTargetKind = "panel" | "tooltip_query" | "annotation_source";
export type PreflightStaticStatus = "valid" | "invalid";
export type PreflightAuthStatus = "allowed" | "denied" | "unconfigured" | "not_checked";
export type PreflightSampleStatus =
  | "ready"
  | "field_and_unit_review"
  | "incompatible"
  | "query_error"
  | "not_checked";
export type PreflightOverallStatus =
  | "ready"
  | "field_and_unit_review"
  | "denied"
  | "invalid"
  | "error";

export interface PreflightTarget {
  id: string;
  widgetId?: string;
  name: string;
  displayType: string;
  targetKind: PreflightTargetKind;
  providerId: string;
  dataKind: DataKind;
  query: string;
  unit?: string;
  expectedField?: string;
  widget?: Widget;
}

export interface PreflightItemReceipt {
  targetId: string;
  widgetId?: string;
  name: string;
  displayType: string;
  targetKind: PreflightTargetKind;
  providerId: string;
  /** Separate static document validity verdict. */
  staticValidity: PreflightStaticStatus;
  /** Separate provider authorization verdict. */
  authorization: PreflightAuthStatus;
  /** Separate bounded sample compatibility verdict. */
  sampledCompatibility: PreflightSampleStatus;
  status: PreflightOverallStatus;
  expectedField?: string;
  returnedField?: string;
  conversion?: ExecutableUnitConversion | null;
  sampledSeriesCount?: number;
  message: string;
}

/**
 * Target-bound readiness receipt. Never includes credentials, tokens, headers, or private endpoints.
 */
export interface TargetPreflightReceipt {
  bindingFingerprint: string;
  dashboardId: string;
  executedAtUtc: string;
  sampleWindowMinutes: number;
  maxSeries: number;
  items: PreflightItemReceipt[];
  readyCount: number;
  attentionCount: number;
}

export type PreflightSampleFetcher = (
  request: QueryRequest & { maxSeries: number },
  signal: AbortSignal,
) => Promise<QueryResult>;

function resolvedProviderId(sourceProviderId: string, mapping: Record<string, string>): string {
  return mapping[sourceProviderId] ?? sourceProviderId;
}

function widgetDisplayType(widget: Widget): string {
  switch (widget.type) {
    case "timeseries":
      return "Time series";
    case "bar":
      return "Bar chart";
    case "stat":
      return "Stat";
    case "table":
      return "Table";
    case "traces":
      return "Trace list";
    case "heatmap":
      return "Heatmap";
    case "plugin":
      return getWidgetDefinition(widget)?.label ?? widget.pluginId ?? "Plugin";
  }
}

function extractExpectedField(widget: Widget): string | undefined {
  const cfg = widget.config as Record<string, unknown> | undefined;
  if (cfg) {
    for (const key of ["y", "value", "metric", "count"]) {
      if (typeof cfg[key] === "string" && cfg[key].trim()) return cfg[key].trim();
    }
  }
  const match = widget.query.match(/([a-zA-Z_][a-zA-Z0-9_]*)/);
  return match?.[1];
}

/**
 * Extracts every executable target inside an imported dashboard: primary panel queries,
 * tooltip sub-queries, and dashboard/widget annotation sources.
 */
export function extractPreflightTargets(
  dashboard: Dashboard,
  providerMapping: Record<string, string>,
  savedQueries: readonly SavedQuery[] = [],
): PreflightTarget[] {
  const savedById = new Map(savedQueries.map((q) => [q.id, q]));
  const targets: PreflightTarget[] = [];

  for (const widget of dashboard.widgets) {
    const linked = widget.queryRef ? savedById.get(widget.queryRef.id) : undefined;
    const rawProvider = linked?.providerId ?? widget.providerId;
    const rawQuery = linked?.query ?? widget.query;
    const dataKind: DataKind =
      linked?.kind ??
      (widget.type === "traces"
        ? "traces"
        : widget.type === "plugin" && widget.dataKind
          ? widget.dataKind
          : "metrics");

    targets.push({
      id: `panel:${widget.id}`,
      widgetId: widget.id,
      name: widget.title,
      displayType: widgetDisplayType(widget),
      targetKind: "panel",
      providerId: resolvedProviderId(rawProvider, providerMapping),
      dataKind,
      query: rawQuery,
      unit: widget.unit,
      expectedField: extractExpectedField(widget),
      widget,
    });

    // Tooltip sub-widget query target.
    const tipSource = widget.options?.tooltipView?.source;
    if (tipSource?.type === "query") {
      targets.push({
        id: `tooltip:${widget.id}`,
        widgetId: widget.id,
        name: `${widget.title} (tooltip query)`,
        displayType: "Tooltip query",
        targetKind: "tooltip_query",
        providerId: resolvedProviderId(tipSource.providerId, providerMapping),
        dataKind: widget.options?.tooltipView?.type === "traces" ? "traces" : "metrics",
        query: tipSource.query,
        unit: widget.options?.tooltipView?.unit,
      });
    } else if (tipSource?.type === "saved") {
      const tipSaved = savedById.get(tipSource.ref.id);
      targets.push({
        id: `tooltip:${widget.id}`,
        widgetId: widget.id,
        name: `${widget.title} (tooltip saved query)`,
        displayType: "Tooltip query",
        targetKind: "tooltip_query",
        providerId: tipSaved ? resolvedProviderId(tipSaved.providerId, providerMapping) : "",
        dataKind: tipSaved?.kind ?? "metrics",
        query: tipSaved?.query ?? "",
      });
    }

    // Widget-level annotation source.
    if (widget.annotationSource) {
      const annSaved = savedById.get(widget.annotationSource.queryRef.id);
      targets.push({
        id: `annotation:${widget.id}`,
        widgetId: widget.id,
        name: `${widget.title} (annotations)`,
        displayType: "Annotation source",
        targetKind: "annotation_source",
        providerId: annSaved ? resolvedProviderId(annSaved.providerId, providerMapping) : "",
        dataKind: annSaved?.kind ?? "records",
        query: annSaved?.query ?? "",
      });
    }
  }

  // Dashboard-level annotation source.
  if (dashboard.annotationSource) {
    const annSaved = savedById.get(dashboard.annotationSource.queryRef.id);
    targets.push({
      id: `annotation:dashboard`,
      name: `${dashboard.title} (dashboard annotations)`,
      displayType: "Annotation source",
      targetKind: "annotation_source",
      providerId: annSaved ? resolvedProviderId(annSaved.providerId, providerMapping) : "",
      dataKind: annSaved?.kind ?? "records",
      query: annSaved?.query ?? "",
    });
  }

  return targets;
}

/**
 * Deterministic binding fingerprint for receipt invalidation.
 * Any change to dashboard definition, provider mapping, authorization scope, or referenced saved queries
 * changes this fingerprint and invalidates prior receipts.
 */
export function preflightBindingFingerprint(input: {
  dashboard: Dashboard;
  providerMapping: Record<string, string>;
  authorizationScope?: string;
  savedQueries?: readonly SavedQuery[];
}): string {
  const sortedMapping = Object.keys(input.providerMapping)
    .sort()
    .map((k) => [k, input.providerMapping[k]]);
  const sortedQueries = [...(input.savedQueries ?? [])]
    .sort((a, b) => a.id.localeCompare(b.id))
    .map((q) => [q.id, q.providerId, q.kind, q.query]);
  return JSON.stringify({
    dashboard: documentFingerprint(input.dashboard),
    mapping: sortedMapping,
    authScope: input.authorizationScope ?? "",
    queries: sortedQueries,
  });
}

export function isPreflightReceiptCurrent(
  receipt: TargetPreflightReceipt | null | undefined,
  currentFingerprint: string,
): boolean {
  return Boolean(receipt && receipt.bindingFingerprint === currentFingerprint);
}

function isAuthorizationError(error: unknown): boolean {
  const status = (error as { status?: number } | null)?.status;
  if (status === 401 || status === 403) return true;
  const msg = error instanceof Error ? error.message : String(error ?? "");
  return /\b(401|403|denied|forbidden|unauthorized|permission)\b/i.test(msg);
}

function detectSampleMismatch(
  target: PreflightTarget,
  result: QueryResult,
): {
  status: PreflightSampleStatus;
  expectedField?: string;
  returnedField?: string;
  conversion?: ExecutableUnitConversion | null;
  message: string;
} {
  // 1. Plugin record binding check via canonical #219 analyzer.
  if (target.widget?.type === "plugin" && result.records) {
    const def = getWidgetDefinition(target.widget);
    const analysis = analyzeBindingRepairs(
      def,
      target.widget.config as Record<string, unknown> | undefined,
      result,
      undefined,
      target.unit,
    );
    if (!analysis.canApply && analysis.invalidRoles.length > 0) {
      const first = analysis.invalidRoles[0];
      const best = first.candidates.find((c) => c.executable) ?? first.candidates[0];
      return {
        status: "field_and_unit_review",
        expectedField: first.expectedField,
        returnedField: best?.columnKey,
        conversion: best?.conversion ?? null,
        message: best?.conversion
          ? `Expected "${first.expectedField}" vs returned "${best.columnKey}": supported conversion ${best.conversion.label} required (do not relabel).`
          : first.message,
      };
    }
  }

  // 2. Metric or record field name / unit comparison (e.g. expected queue_ms vs returned queue_seconds).
  const expected = target.expectedField;
  const expectedUnit = normalizeUnitName(
    (expected ? inferUnitFromFieldName(expected) : "") || target.unit || "",
  );

  if (result.records && expected) {
    const cols = result.records.columns;
    const exactMatch = cols.find((c) => c.key === expected);
    if (!exactMatch) {
      const numericCol = cols.find((c) => c.type === "number");
      if (numericCol) {
        const returnedUnit = normalizeUnitName(numericCol.unit || inferUnitFromFieldName(numericCol.key));
        const conv =
          expectedUnit && returnedUnit && expectedUnit !== returnedUnit
            ? findSupportedUnitConversion(returnedUnit, expectedUnit)
            : null;
        return {
          status: "field_and_unit_review",
          expectedField: expected,
          returnedField: numericCol.key,
          conversion: conv,
          message: conv
            ? `Expected "${expected}" (${expectedUnit}) vs returned "${numericCol.key}" (${returnedUnit}): supported conversion ${conv.label} required.`
            : `Expected "${expected}" was not returned (found "${numericCol.key}").`,
        };
      }
    }
  }

  if (result.series && result.series.length > 0 && expected) {
    const returnedName =
      result.series[0].labels?.__name__ || result.series[0].name;
    if (returnedName && returnedName !== expected) {
      const returnedUnit = normalizeUnitName(
        result.series[0].labels?.unit || inferUnitFromFieldName(returnedName),
      );
      if (expectedUnit && returnedUnit && expectedUnit !== returnedUnit) {
        const conv = findSupportedUnitConversion(returnedUnit, expectedUnit);
        return {
          status: "field_and_unit_review",
          expectedField: expected,
          returnedField: returnedName,
          conversion: conv,
          message: conv
            ? `Expected "${expected}" (${expectedUnit}) vs returned "${returnedName}" (${returnedUnit}): supported conversion ${conv.label} required (not relabelling).`
            : `Unit mismatch: expected "${expected}" (${expectedUnit}), returned "${returnedName}" (${returnedUnit}).`,
        };
      }
    }
  }

  return {
    status: "ready",
    expectedField: expected,
    returnedField: expected,
    message: "Bounded sample query succeeded and matched expected shape.",
  };
}

/**
 * Executes an explicit, bounded, cancellable target-environment preflight over all panels,
 * tooltip queries, and annotation sources in an imported dashboard (F17 / #232).
 * Never executes foreign code and never includes credentials in receipts.
 */
export async function runTargetPreflight(input: {
  dashboard: Dashboard;
  providers: readonly Provider[];
  providerMapping: Record<string, string>;
  savedQueries?: readonly SavedQuery[];
  authorizationScope?: string;
  fetcher: PreflightSampleFetcher;
  signal: AbortSignal;
  nowMs?: number;
}): Promise<TargetPreflightReceipt> {
  const staticParse = dashboardSchema.safeParse(input.dashboard);
  const staticValid: PreflightStaticStatus = staticParse.success ? "valid" : "invalid";
  const targets = extractPreflightTargets(
    input.dashboard,
    input.providerMapping,
    input.savedQueries,
  );
  const providerById = new Map(input.providers.map((p) => [p.id, p]));
  const nowSec = Math.floor((input.nowMs ?? Date.now()) / 1000);
  const startSec = nowSec - PREFLIGHT_SAMPLE_WINDOW_SECONDS;
  const items: PreflightItemReceipt[] = [];

  for (const target of targets) {
    if (input.signal.aborted) {
      throw new DOMException("Preflight cancelled", "AbortError");
    }

    if (staticValid === "invalid") {
      items.push({
        targetId: target.id,
        widgetId: target.widgetId,
        name: target.name,
        displayType: target.displayType,
        targetKind: target.targetKind,
        providerId: target.providerId,
        staticValidity: "invalid",
        authorization: "not_checked",
        sampledCompatibility: "not_checked",
        status: "invalid",
        expectedField: target.expectedField,
        message: "Dashboard document failed static schema validation.",
      });
      continue;
    }

    const provider = providerById.get(target.providerId);
    if (!provider || !target.query.trim()) {
      items.push({
        targetId: target.id,
        widgetId: target.widgetId,
        name: target.name,
        displayType: target.displayType,
        targetKind: target.targetKind,
        providerId: target.providerId,
        staticValidity: "valid",
        authorization: "unconfigured",
        sampledCompatibility: "not_checked",
        status: "error",
        expectedField: target.expectedField,
        message: !provider
          ? `Target provider "${target.providerId || "(unmapped)"}" is not configured.`
          : "Referenced query is missing.",
      });
      continue;
    }

    if (!provider.capabilities.includes(target.dataKind)) {
      items.push({
        targetId: target.id,
        widgetId: target.widgetId,
        name: target.name,
        displayType: target.displayType,
        targetKind: target.targetKind,
        providerId: provider.id,
        staticValidity: "valid",
        authorization: "allowed",
        sampledCompatibility: "incompatible",
        status: "error",
        expectedField: target.expectedField,
        message: `Provider "${provider.name}" does not support "${target.dataKind}" queries.`,
      });
      continue;
    }

    try {
      const sampleResult = await input.fetcher(
        {
          providerId: provider.id,
          query: target.query,
          kind: target.dataKind,
          start: startSec,
          end: nowSec,
          step: 60,
          maxSeries: PREFLIGHT_MAX_SERIES,
        },
        input.signal,
      );

      const compat = detectSampleMismatch(target, sampleResult);
      items.push({
        targetId: target.id,
        widgetId: target.widgetId,
        name: target.name,
        displayType: target.displayType,
        targetKind: target.targetKind,
        providerId: provider.id,
        staticValidity: "valid",
        authorization: "allowed",
        sampledCompatibility: compat.status,
        status: compat.status === "ready" ? "ready" : compat.status === "field_and_unit_review" ? "field_and_unit_review" : "error",
        expectedField: compat.expectedField,
        returnedField: compat.returnedField,
        conversion: compat.conversion,
        sampledSeriesCount: sampleResult.series ? Math.min(sampleResult.series.length, PREFLIGHT_MAX_SERIES) : undefined,
        message: compat.message,
      });
    } catch (error) {
      if (input.signal.aborted || (error instanceof Error && error.name === "AbortError")) {
        throw error;
      }
      if (isAuthorizationError(error)) {
        items.push({
          targetId: target.id,
          widgetId: target.widgetId,
          name: target.name,
          displayType: target.displayType,
          targetKind: target.targetKind,
          providerId: provider.id,
          staticValidity: "valid",
          authorization: "denied",
          sampledCompatibility: "not_checked",
          status: "denied",
          expectedField: target.expectedField,
          message: "Authorization denied for this target query in the current environment.",
        });
      } else {
        items.push({
          targetId: target.id,
          widgetId: target.widgetId,
          name: target.name,
          displayType: target.displayType,
          targetKind: target.targetKind,
          providerId: provider.id,
          staticValidity: "valid",
          authorization: "allowed",
          sampledCompatibility: "query_error",
          status: "error",
          expectedField: target.expectedField,
          message: error instanceof Error ? error.message : "Bounded sample query failed.",
        });
      }
    }
  }

  const readyCount = items.filter((item) => item.status === "ready").length;
  const attentionCount = items.length - readyCount;

  return {
    bindingFingerprint: preflightBindingFingerprint({
      dashboard: input.dashboard,
      providerMapping: input.providerMapping,
      authorizationScope: input.authorizationScope,
      savedQueries: input.savedQueries,
    }),
    dashboardId: input.dashboard.id,
    executedAtUtc: new Date(input.nowMs ?? Date.now()).toISOString(),
    sampleWindowMinutes: PREFLIGHT_SAMPLE_WINDOW_MINUTES,
    maxSeries: PREFLIGHT_MAX_SERIES,
    items,
    readyCount,
    attentionCount,
  };
}
