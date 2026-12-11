import { inferUnitFromFieldName, normalizeUnitName } from "./binding-repair";
import { exactMetric } from "./chart-data";
import { builtinWidgetTypes, type DataKind, type QueryResult, type SavedQuery } from "./schema";
import { getWidgetDefinition, getWidgetPlugins, type WidgetDefinition } from "./widget-registry";

function allWidgetDefinitions(): WidgetDefinition[] {
  const builtIns = builtinWidgetTypes
    .map((type) => getWidgetDefinition(type))
    .filter((d): d is WidgetDefinition => d !== undefined);
  return [...builtIns, ...getWidgetPlugins()];
}

export type FactProvenance = "provider_fact" | "user_assertion" | "inference";

export interface PrometheusMetricInfo {
  metric: string;
  type: "counter" | "gauge" | "histogram" | "summary" | "info" | "stateset" | "gaugehistogram" | "unknown";
  unit?: string;
  help?: string;
}

export interface InspectedSourceField {
  name: string;
  sourceType: "string" | "number" | "boolean" | "timestamp";
  unit: string;
  unitProvenance: FactProvenance;
  grainRole: "bucket_upper_bound" | "dimension" | "measure" | "timestamp";
  grainRoleLabel: string;
  meaning: string;
  requiresExplicitParsing?: boolean;
  sampleValues: string[];
}

export type VisualizationCompatibilityStatus =
  | "compatible"
  | "needs_mapping"
  | "needs_derived_query"
  | "unavailable";

export interface VisualizationCompatibilityEntry {
  id: string;
  label: string;
  widgetType: WidgetDefinition["type"];
  pluginId?: string;
  status: VisualizationCompatibilityStatus;
  reasons: string[];
  derivedQueryHint?: string;
  suggestedConfig?: Record<string, unknown>;
}

export interface SourceCompatibilityReport {
  providerId: string;
  providerKind: string;
  dataKind: DataKind;
  metricName?: string;
  representation: string;
  representationProvenance: FactProvenance;
  sourceUnit: string;
  sourceUnitProvenance: FactProvenance;
  inspectedSeries: number;
  inspectionScope: "bounded sample";
  globalCardinality: "unknown";
  truncated: boolean;
  fields: InspectedSourceField[];
  sampleRows: Record<string, string>[];
  compatibility: VisualizationCompatibilityEntry[];
}

export interface PanelHandoffPayload {
  query: SavedQuery;
  widgetType: WidgetDefinition["type"];
  pluginId?: string;
  config?: Record<string, unknown>;
  unit?: string;
}

export function detectMetricName(query: string, result: QueryResult): string | undefined {
  const fromLabel = result.series?.[0]?.labels?.__name__;
  if (fromLabel) return fromLabel;
  const fromName = result.series?.[0]?.name;
  if (fromName && /^[a-zA-Z_:][a-zA-Z0-9_:]*$/.test(fromName)) return fromName;
  const match = query.match(/([a-zA-Z_:][a-zA-Z0-9_:]*)\s*(?:\{|\(|$)/);
  return match?.[1];
}

function detectMetricUnit(
  metricName: string | undefined,
  metricInfo?: PrometheusMetricInfo,
  userAssertedUnit?: string,
): { unit: string; provenance: FactProvenance } {
  if (userAssertedUnit?.trim()) {
    return { unit: userAssertedUnit.trim(), provenance: "user_assertion" };
  }
  if (metricInfo?.unit?.trim()) {
    return { unit: metricInfo.unit.trim(), provenance: "provider_fact" };
  }
  if (metricName) {
    const base = metricName.replace(/(?:_bucket|_sum|_count|_total)$/, "");
    const inferred = inferUnitFromFieldName(base);
    if (inferred) {
      return { unit: inferred === "s" ? "seconds" : inferred, provenance: "inference" };
    }
  }
  return { unit: "unknown", provenance: "inference" };
}

/**
 * Analyzes an actual scoped QueryResult (plus optional observed Prometheus /api/v1/metadata)
 * against the registered widget definitions to produce field semantics, bounded-sample cardinality
 * disclosures, and explicit visualization compatibility diagnostics (F04 / #220).
 */
export function buildSourceCompatibilityReport(input: {
  providerId: string;
  providerKind: string;
  dataKind: DataKind;
  query: string;
  result: QueryResult;
  metricInfo?: PrometheusMetricInfo;
  userAssertedUnit?: string;
  inspectedSeriesOverride?: number;
  definitions?: readonly WidgetDefinition[];
}): SourceCompatibilityReport {
  const definitions = input.definitions ?? allWidgetDefinitions();
  const metricName = input.dataKind === "metrics" ? detectMetricName(input.query, input.result) : undefined;
  const series = input.result.series ?? [];
  const inspectedSeries = input.inspectedSeriesOverride ?? series.length;
  const truncated = Boolean(input.result.truncated || input.result.records?.truncated);

  const hasLeLabel = series.some((s) => Object.prototype.hasOwnProperty.call(s.labels ?? {}, "le"));
  const isHistogramBuckets =
    input.dataKind === "metrics" &&
    (input.metricInfo?.type === "histogram" ||
      Boolean(metricName?.endsWith("_bucket")) ||
      hasLeLabel);
  const queryComputesQuantile = /\bhistogram_quantile\s*\(/i.test(input.query);

  let representation = "Time series observations";
  let representationProvenance: FactProvenance = "inference";
  if (input.dataKind === "metrics") {
    if (isHistogramBuckets && !queryComputesQuantile) {
      representation = "Cumulative histogram buckets";
      representationProvenance = input.metricInfo?.type === "histogram" ? "provider_fact" : "inference";
    } else if (input.metricInfo?.type && input.metricInfo.type !== "unknown") {
      representation = input.metricInfo.type;
      representationProvenance = "provider_fact";
    } else if (queryComputesQuantile) {
      representation = "Derived quantile series";
      representationProvenance = "inference";
    }
  } else if (input.dataKind === "records") {
    representation = "Typed tabular records";
    representationProvenance = "provider_fact";
  } else if (input.dataKind === "traces") {
    representation = "Distributed trace spans";
    representationProvenance = "provider_fact";
  }

  const unitInfo =
    input.dataKind === "metrics"
      ? detectMetricUnit(metricName, input.metricInfo, input.userAssertedUnit)
      : { unit: "per-column", provenance: "provider_fact" as FactProvenance };

  const fields: InspectedSourceField[] = [];
  const sampleRows: Record<string, string>[] = [];

  if (input.dataKind === "metrics") {
    const labelSamples = new Map<string, Set<string>>();
    for (const entry of series.slice(0, 200)) {
      for (const [k, v] of Object.entries(entry.labels ?? {})) {
        if (k === "__name__") continue;
        let set = labelSamples.get(k);
        if (!set) {
          set = new Set();
          labelSamples.set(k, set);
        }
        if (set.size < 6) set.add(v);
      }
    }

    for (const [labelName, values] of [...labelSamples.entries()].sort(([a], [b]) =>
      a === "le" ? -1 : b === "le" ? 1 : a.localeCompare(b),
    )) {
      if (labelName === "le" && isHistogramBuckets) {
        fields.push({
          name: "le",
          sourceType: "string",
          unit: unitInfo.unit,
          unitProvenance: unitInfo.provenance,
          grainRole: "bucket_upper_bound",
          grainRoleLabel: "Bucket upper bound",
          meaning: "Bucket upper bound (string label); a numeric view requires explicit parsing.",
          requiresExplicitParsing: true,
          sampleValues: [...values],
        });
      } else {
        fields.push({
          name: labelName,
          sourceType: "string",
          unit: "—",
          unitProvenance: "provider_fact",
          grainRole: "dimension",
          grainRoleLabel: "Dimension",
          meaning: `Observed string label on returned series (${values.size} sampled distinct values).`,
          sampleValues: [...values],
        });
      }
    }

    fields.push({
      name: "value",
      sourceType: "number",
      unit: isHistogramBuckets && !queryComputesQuantile ? "count" : unitInfo.unit,
      unitProvenance: isHistogramBuckets && !queryComputesQuantile ? "inference" : unitInfo.provenance,
      grainRole: "measure",
      grainRoleLabel: isHistogramBuckets && !queryComputesQuantile ? "Measure (cumulative count)" : "Measure",
      meaning:
        isHistogramBuckets && !queryComputesQuantile
          ? "Cumulative observation count up to upper bound le."
          : "Observed numeric sample value.",
      sampleValues: series
        .slice(0, 4)
        .map((s) => {
          const last = s.points[s.points.length - 1];
          return last?.value !== null && last?.value !== undefined ? exactMetric(last.value, "") : "null";
        }),
    });

    for (const entry of series.slice(0, 6)) {
      const last = entry.points[entry.points.length - 1];
      const row: Record<string, string> = {};
      for (const f of fields) {
        if (f.name === "value") {
          row[f.name] = last?.value !== null && last?.value !== undefined ? exactMetric(last.value, "") : "—";
        } else {
          row[f.name] = entry.labels?.[f.name] ?? "—";
        }
      }
      sampleRows.push(row);
    }
  } else if (input.dataKind === "records" && input.result.records) {
    const frame = input.result.records;
    frame.columns.forEach((col, idx) => {
      const samples = frame.rows
        .slice(0, 5)
        .map((r) => (r[idx] === null || r[idx] === undefined ? "—" : String(r[idx])));
      const colUnit = col.unit || inferUnitFromFieldName(col.key) || "unknown";
      const colProv: FactProvenance = col.unit ? "provider_fact" : colUnit === "unknown" ? "inference" : "inference";
      fields.push({
        name: col.key,
        sourceType: col.type,
        unit: colUnit,
        unitProvenance: colProv,
        grainRole: col.type === "timestamp" ? "timestamp" : col.type === "number" ? "measure" : "dimension",
        grainRoleLabel: col.type === "timestamp" ? "Timestamp" : col.type === "number" ? "Measure" : "Dimension",
        meaning: `Observed ${col.type} column from query result.`,
        sampleValues: samples,
      });
    });

    for (const r of frame.rows.slice(0, 6)) {
      const obj: Record<string, string> = {};
      frame.columns.forEach((col, idx) => {
        obj[col.key] = r[idx] === null || r[idx] === undefined ? "—" : String(r[idx]);
      });
      sampleRows.push(obj);
    }
  }

  const compatibility = evaluateVisualizationCompatibility({
    dataKind: input.dataKind,
    fields,
    isHistogramBuckets,
    queryComputesQuantile,
    metricName,
    sourceUnit: unitInfo.unit,
    definitions,
  });

  return {
    providerId: input.providerId,
    providerKind: input.providerKind,
    dataKind: input.dataKind,
    metricName,
    representation,
    representationProvenance,
    sourceUnit: unitInfo.unit,
    sourceUnitProvenance: unitInfo.provenance,
    inspectedSeries,
    inspectionScope: "bounded sample",
    globalCardinality: "unknown",
    truncated,
    fields,
    sampleRows,
    compatibility,
  };
}

function evaluateVisualizationCompatibility(input: {
  dataKind: DataKind;
  fields: readonly InspectedSourceField[];
  isHistogramBuckets: boolean;
  queryComputesQuantile: boolean;
  metricName?: string;
  sourceUnit: string;
  definitions: readonly WidgetDefinition[];
}): VisualizationCompatibilityEntry[] {
  const entries: VisualizationCompatibilityEntry[] = [];
  const hasNumeric = input.fields.some((f) => f.sourceType === "number");
  const hasCategory = input.fields.some((f) => f.sourceType === "string" || f.sourceType === "timestamp");
  const hasTimestamp = input.fields.some((f) => f.sourceType === "timestamp");

  // Explicit histogram p95 latency diagnostic required by F04 / #220.
  if (input.dataKind === "metrics" && input.isHistogramBuckets && !input.queryComputesQuantile) {
    const metricExpr = input.metricName ?? "metric_bucket";
    entries.push({
      id: "timeseries-p95",
      label: "p95 latency (Time series)",
      widgetType: "timeseries",
      status: "needs_derived_query",
      reasons: [
        "Returned series are cumulative histogram buckets (le is a string upper bound), not a latency quantile.",
        "Requires an actual derived histogram_quantile(0.95, ...) query rather than renaming a bucket field.",
      ],
      derivedQueryHint: `histogram_quantile(0.95, sum by (le) (rate(${metricExpr}[5m])))`,
    });
  }

  const configKeysOf = (def: WidgetDefinition): Set<string> => {
    const keys = new Set<string>();
    if (def.type !== "plugin") return keys;
    for (const f of def.configFields ?? []) keys.add(f.key);
    const schema = def.configSchema as { shape?: Record<string, unknown> } | undefined;
    if (schema?.shape) {
      for (const k of Object.keys(schema.shape)) keys.add(k);
    }
    return keys;
  };

  for (const def of input.definitions) {
    const id = def.type === "plugin" ? def.id : def.type;
    const keys = configKeysOf(def);
    const isBucketHeatmap = def.type === "plugin" && def.dataKind === "metrics" && keys.has("bucketLabel");
    const isXYRecordPlot = def.type === "plugin" && def.dataKind === "records" && keys.has("x") && keys.has("y");
    const isBucketRecordPlot = def.type === "plugin" && def.dataKind === "records" && (keys.has("bins") || keys.has("bucket"));
    const isBuiltIn = def.type !== "plugin";
    if (!isBuiltIn && !isBucketHeatmap && !isXYRecordPlot && !isBucketRecordPlot && def.dataKind !== input.dataKind) {
      continue;
    }

    if (def.dataKind !== input.dataKind) {
      entries.push({
        id,
        label: def.label,
        widgetType: def.type,
        pluginId: def.type === "plugin" ? def.id : undefined,
        status: "unavailable",
        reasons: [`Requires ${def.dataKind} data; current source returned ${input.dataKind}.`],
      });
      continue;
    }

    if (isBucketHeatmap) {
      if (input.isHistogramBuckets) {
        entries.push({
          id,
          label: def.label,
          widgetType: def.type,
          pluginId: def.id,
          status: "compatible",
          reasons: ["Observed cumulative histogram buckets with le upper-bound label."],
          suggestedConfig: { bucketLabel: "le" },
        });
      } else {
        entries.push({
          id,
          label: def.label,
          widgetType: def.type,
          pluginId: def.id,
          status: "unavailable",
          reasons: ["Requires histogram bucket series with an le upper-bound label (grain mismatch)."],
        });
      }
      continue;
    }

    if (isXYRecordPlot) {
      const reasons: string[] = [];
      if (!hasNumeric) reasons.push("Missing required numeric value column (y role).");
      if (!hasCategory) reasons.push("Missing required category or timestamp column (x role).");
      if (!hasTimestamp && !hasCategory) {
        reasons.push("Chart needs an ordered or categorical x-axis column.");
      }
      entries.push({
        id,
        label: def.label,
        widgetType: def.type,
        pluginId: def.id,
        status: reasons.length ? "unavailable" : "needs_mapping",
        reasons: reasons.length
          ? reasons
          : ["Compatible column types found; confirm x and y role bindings in the panel editor."],
        suggestedConfig: reasons.length
          ? undefined
          : {
              x: input.fields.find((f) => f.sourceType === "timestamp" || f.sourceType === "string")?.name,
              y: input.fields.find((f) => f.sourceType === "number")?.name,
            },
      });
      continue;
    }

    if (isBucketRecordPlot) {
      const hasBucket = input.fields.some((f) => /bucket|le|bound/i.test(f.name));
      const hasCount = input.fields.some((f) => f.sourceType === "number");
      entries.push({
        id,
        label: def.label,
        widgetType: def.type,
        pluginId: def.id,
        status: hasBucket && hasCount ? "needs_mapping" : "unavailable",
        reasons:
          hasBucket && hasCount
            ? ["Bucket and count columns present; map bucket and count roles explicitly."]
            : ["Requires bucket and numeric count columns (missing required roles)."],
      });
      continue;
    }

    const extraReasons: string[] = [];
    if (input.dataKind === "metrics" && input.sourceUnit === "unknown") {
      extraReasons.push("Source unit is unknown; confirm display unit before publishing.");
    }
    if (id === "timeseries" && input.isHistogramBuckets && !input.queryComputesQuantile) {
      extraReasons.push("Plots raw cumulative bucket counts (not latency percentiles).");
    }

    entries.push({
      id,
      label: def.label,
      widgetType: def.type,
      pluginId: def.type === "plugin" ? def.id : undefined,
      status: "compatible",
      reasons: extraReasons.length ? extraReasons : [`Compatible with returned ${input.dataKind} shape.`],
    });
  }

  return entries;
}

/**
 * Creates a canonical panel handoff transferring source/query and valid bindings without saving any dashboard.
 */
export function buildPanelHandoff(
  baseQuery: SavedQuery,
  entry: VisualizationCompatibilityEntry,
  unit?: string,
): PanelHandoffPayload {
  const effectiveQuery: SavedQuery =
    entry.status === "needs_derived_query" && entry.derivedQueryHint
      ? { ...baseQuery, query: entry.derivedQueryHint }
      : baseQuery;
  const normalizedUnit = unit && unit !== "unknown" && unit !== "per-column" ? normalizeUnitName(unit) : "";
  return {
    query: effectiveQuery,
    widgetType: entry.widgetType,
    pluginId: entry.pluginId,
    config: entry.suggestedConfig,
    unit: normalizedUnit || undefined,
  };
}
