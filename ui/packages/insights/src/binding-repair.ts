import type { QueryFields } from "./query-connections";
import type { Dashboard, QueryResult, RecordFrame, Widget } from "./schema";
import { effectiveFieldBinding, type WidgetDefinition, type WidgetRecordType } from "./widget-registry";

export interface ExecutableUnitConversion {
  id: string;
  operation: "multiply";
  factor: number;
  fromUnit: string;
  toUnit: string;
  label: string;
}

const CANONICAL_UNITS: Record<string, string> = {
  s: "s",
  sec: "s",
  secs: "s",
  second: "s",
  seconds: "s",
  ms: "ms",
  msec: "ms",
  millisecond: "ms",
  milliseconds: "ms",
  us: "us",
  µs: "us",
  microsecond: "us",
  microseconds: "us",
  b: "B",
  byte: "B",
  bytes: "B",
  kib: "KiB",
  mib: "MiB",
  gib: "GiB",
  ratio: "ratio",
  "%": "%",
  percent: "%",
};

/**
 * Only unit conversions the canonical owner can actually execute mathematically.
 * Never advertise a suffix relabel or an unexecutable transform as a valid repair.
 */
export const SUPPORTED_UNIT_CONVERSIONS: readonly ExecutableUnitConversion[] = [
  { id: "s_to_ms", operation: "multiply", factor: 1000, fromUnit: "s", toUnit: "ms", label: "×1000 (s → ms)" },
  { id: "ms_to_s", operation: "multiply", factor: 0.001, fromUnit: "ms", toUnit: "s", label: "×0.001 (ms → s)" },
  { id: "us_to_ms", operation: "multiply", factor: 0.001, fromUnit: "us", toUnit: "ms", label: "×0.001 (µs → ms)" },
  { id: "B_to_MiB", operation: "multiply", factor: 1 / (1024 * 1024), fromUnit: "B", toUnit: "MiB", label: "÷1,048,576 (B → MiB)" },
  { id: "KiB_to_MiB", operation: "multiply", factor: 1 / 1024, fromUnit: "KiB", toUnit: "MiB", label: "÷1,024 (KiB → MiB)" },
  { id: "GiB_to_MiB", operation: "multiply", factor: 1024, fromUnit: "GiB", toUnit: "MiB", label: "×1,024 (GiB → MiB)" },
  { id: "ratio_to_percent", operation: "multiply", factor: 100, fromUnit: "ratio", toUnit: "%", label: "×100 (ratio → %)" },
  { id: "percent_to_ratio", operation: "multiply", factor: 0.01, fromUnit: "%", toUnit: "ratio", label: "×0.01 (% → ratio)" },
];

export function normalizeUnitName(unit?: string): string {
  if (!unit) return "";
  return CANONICAL_UNITS[unit.trim().toLowerCase()] ?? unit.trim();
}

export function inferUnitFromFieldName(fieldName: string): string {
  const lower = fieldName.trim().toLowerCase();
  if (/(?:_seconds|_secs|_sec|_s)$/.test(lower)) return "s";
  if (/(?:_milliseconds|_millis|_ms)$/.test(lower)) return "ms";
  if (/(?:_microseconds|_us)$/.test(lower)) return "us";
  if (/(?:_bytes|_b)$/.test(lower)) return "B";
  if (/(?:_mib)$/.test(lower)) return "MiB";
  if (/(?:_gib)$/.test(lower)) return "GiB";
  if (/(?:_pct|_percent)$/.test(lower)) return "%";
  if (/(?:_ratio)$/.test(lower)) return "ratio";
  return "";
}

export function findSupportedUnitConversion(
  fromUnit: string,
  toUnit: string,
): ExecutableUnitConversion | null {
  const normFrom = normalizeUnitName(fromUnit);
  const normTo = normalizeUnitName(toUnit);
  if (!normFrom || !normTo || normFrom === normTo) return null;
  return (
    SUPPORTED_UNIT_CONVERSIONS.find(
      (conv) => conv.fromUnit === normFrom && conv.toUnit === normTo,
    ) ?? null
  );
}

/**
 * Executes a supported numeric conversion with floating-point precision cleanup
 * so 0.210 s * 1000 produces exact 210 ms and 0.940 s * 1000 produces exact 940 ms.
 */
export function executeUnitConversion(
  values: readonly (number | null)[],
  conversion: ExecutableUnitConversion,
): (number | null)[] {
  return values.map((v) => {
    if (v === null || !Number.isFinite(v)) return null;
    const raw = v * conversion.factor;
    return Number(raw.toPrecision(12));
  });
}

/**
 * Executes a binding repair (field remap + optional supported unit conversion) over a RecordFrame,
 * returning a transformed frame without mutating the source frame.
 */
export function applyBindingRepairToFrame(
  frame: RecordFrame,
  repair: {
    sourceColumn: string;
    targetColumn?: string;
    conversion?: ExecutableUnitConversion | null;
  },
): RecordFrame {
  const colIdx = frame.columns.findIndex((c) => c.key === repair.sourceColumn);
  if (colIdx < 0) return frame;

  const targetKey = repair.targetColumn ?? repair.sourceColumn;
  const nextColumns = frame.columns.map((col, idx) =>
    idx === colIdx
      ? {
          ...col,
          key: targetKey,
          unit: repair.conversion ? repair.conversion.toUnit : col.unit,
        }
      : col,
  );

  const nextRows = frame.rows.map((row) =>
    row.map((cell, idx) => {
      if (idx !== colIdx || !repair.conversion) return cell;
      if (typeof cell !== "number" || !Number.isFinite(cell)) return cell;
      return Number((cell * repair.conversion.factor).toPrecision(12));
    }),
  );

  return { ...frame, columns: nextColumns, rows: nextRows };
}

export interface BindingRepairPreviewSample {
  sourceLabel: string;
  sourceValue: number | null;
  sourceUnit: string;
  convertedValue: number | null;
  resultUnit: string;
}

export interface BindingRepairCandidate {
  columnKey: string;
  columnType: string;
  sourceUnit: string;
  targetUnit: string;
  conversion: ExecutableUnitConversion | null;
  executable: boolean;
  reason: string;
  previewSamples: BindingRepairPreviewSample[];
}

export interface BindingRoleDiagnosis {
  roleKey: string;
  roleLabel: string;
  expectedField: string;
  expectedTypes: readonly WidgetRecordType[];
  expectedUnit: string;
  status: "valid" | "missing_field" | "type_mismatch" | "unit_mismatch";
  message: string;
  candidates: BindingRepairCandidate[];
}

export interface BindingRepairAnalysis {
  roles: BindingRoleDiagnosis[];
  invalidRoles: BindingRoleDiagnosis[];
  canApply: boolean;
}

/**
 * Analyzes a widget's field bindings against loaded query results (or field snapshots),
 * discovering repair candidates and executable conversions supported by the canonical owner.
 */
export function analyzeBindingRepairs(
  definition: WidgetDefinition | undefined,
  config: Record<string, unknown> | undefined,
  result: QueryResult | undefined,
  queryFields?: QueryFields,
  widgetUnit?: string,
): BindingRepairAnalysis {
  if (!definition || !config) {
    return { roles: [], invalidRoles: [], canApply: true };
  }

  const columns = result?.records
    ? result.records.columns.map((c) => ({ key: c.key, type: c.type, unit: c.unit }))
    : queryFields?.recordColumns?.map((c) => ({ key: c.name, type: c.type, unit: undefined }));

  const frame = result?.records;
  const fields = definition.configFields ?? [];
  const roles: BindingRoleDiagnosis[] = [];

  // Build synthetic role descriptors when a registered record plugin uses configSchema without configFields (e.g. records-bar / records-line).
  const fallbackRoles: Array<{ key: string; label: string; types: readonly WidgetRecordType[]; values: string[] }> = [];
  if (fields.length === 0 && definition.dataKind === "records") {
    for (const [key, types, label] of [
      ["x", ["string", "timestamp", "number"] as const, "X axis"],
      ["y", ["number"] as const, "Value"],
      ["value", ["number"] as const, "Value"],
      ["label", ["string"] as const, "Label"],
    ] as const) {
      const raw = config[key];
      if (typeof raw === "string" && raw.trim()) {
        fallbackRoles.push({ key, label, types, values: [raw.trim()] });
      } else if (Array.isArray(raw)) {
        const strs = raw.filter((item): item is string => typeof item === "string" && item.trim().length > 0);
        if (strs.length) fallbackRoles.push({ key, label, types, values: strs });
      }
    }
  }

  for (const fallback of fallbackRoles) {
    for (const expectedField of fallback.values) {
      const expectedUnit = normalizeUnitName(inferUnitFromFieldName(expectedField) || widgetUnit || "");
      if (!columns) continue;
      const chosen = columns.find((c) => c.key === expectedField);
      if (chosen) continue;
      const candidates: BindingRepairCandidate[] = [];
      for (const col of columns) {
        if (!fallback.types.includes(col.type as WidgetRecordType)) continue;
        const colUnit = normalizeUnitName(col.unit || inferUnitFromFieldName(col.key));
        const conv =
          expectedUnit && colUnit && colUnit !== expectedUnit
            ? findSupportedUnitConversion(colUnit, expectedUnit)
            : null;
        candidates.push(buildCandidate(col, expectedUnit || colUnit, conv, frame));
      }
      roles.push({
        roleKey: fallback.key,
        roleLabel: fallback.label,
        expectedField,
        expectedTypes: fallback.types,
        expectedUnit,
        status: "missing_field",
        message: `Expected field "${expectedField}" is not in the returned result.`,
        candidates,
      });
    }
  }

  for (const field of fields) {
    if (field.kind === "select" || field.kind === "boolean") continue;
    const binding = effectiveFieldBinding(field);
    if (!binding) continue;

    const rawValue = config[field.key];
    const expectedField = typeof rawValue === "string" ? rawValue.trim() : "";
    const acceptedUnits = binding.acceptedUnits ?? (binding.unit ? [binding.unit] : []);
    const expectedUnit = normalizeUnitName(
      acceptedUnits[0] || inferUnitFromFieldName(expectedField) || widgetUnit || "",
    );

    if (!expectedField) {
      if (!binding.optional) {
        roles.push({
          roleKey: field.key,
          roleLabel: field.label,
          expectedField: "",
          expectedTypes: binding.types,
          expectedUnit,
          status: "missing_field",
          message: `Role "${field.label}" requires a source field.`,
          candidates: [],
        });
      }
      continue;
    }

    if (!columns) {
      roles.push({
        roleKey: field.key,
        roleLabel: field.label,
        expectedField,
        expectedTypes: binding.types,
        expectedUnit,
        status: "valid",
        message: "Waiting for loaded result columns.",
        candidates: [],
      });
      continue;
    }

    const chosen = columns.find((c) => c.key === expectedField);
    if (chosen) {
      const typeOk = binding.types.length >= 4 || binding.types.includes(chosen.type as WidgetRecordType);
      const chosenUnit = normalizeUnitName(chosen.unit || inferUnitFromFieldName(chosen.key));
      const unitOk =
        !expectedUnit ||
        !chosenUnit ||
        chosenUnit === expectedUnit ||
        acceptedUnits.some((u) => normalizeUnitName(u) === chosenUnit);

      if (!typeOk) {
        roles.push({
          roleKey: field.key,
          roleLabel: field.label,
          expectedField,
          expectedTypes: binding.types,
          expectedUnit,
          status: "type_mismatch",
          message: `"${chosen.key}" is ${chosen.type}; expected ${binding.types.join(" or ")}.`,
          candidates: [],
        });
        continue;
      }
      if (!unitOk) {
        const conv = findSupportedUnitConversion(chosenUnit, expectedUnit);
        roles.push({
          roleKey: field.key,
          roleLabel: field.label,
          expectedField,
          expectedTypes: binding.types,
          expectedUnit,
          status: "unit_mismatch",
          message: `"${chosen.key}" uses ${chosenUnit}; expected ${expectedUnit}.`,
          candidates: [buildCandidate(chosen, expectedUnit, conv, frame)],
        });
        continue;
      }

      roles.push({
        roleKey: field.key,
        roleLabel: field.label,
        expectedField,
        expectedTypes: binding.types,
        expectedUnit,
        status: "valid",
        message: `"${chosen.key}" matches role requirements.`,
        candidates: [],
      });
      continue;
    }

    // Expected field is missing in current result — evaluate compatible repair candidates.
    const candidates: BindingRepairCandidate[] = [];
    for (const col of columns) {
      const typeOk = binding.types.length >= 4 || binding.types.includes(col.type as WidgetRecordType);
      if (!typeOk) continue;

      const colUnit = normalizeUnitName(col.unit || inferUnitFromFieldName(col.key));
      if (!expectedUnit || !colUnit || colUnit === expectedUnit) {
        candidates.push(buildCandidate(col, expectedUnit || colUnit, null, frame));
      } else {
        const conv = findSupportedUnitConversion(colUnit, expectedUnit);
        candidates.push(buildCandidate(col, expectedUnit, conv, frame));
      }
    }

    roles.push({
      roleKey: field.key,
      roleLabel: field.label,
      expectedField,
      expectedTypes: binding.types,
      expectedUnit,
      status: "missing_field",
      message: `Expected field "${expectedField}" is not in the returned result.`,
      candidates,
    });
  }

  const invalidRoles = roles.filter((r) => r.status !== "valid");
  return {
    roles,
    invalidRoles,
    canApply: invalidRoles.length === 0,
  };
}

function buildCandidate(
  col: { key: string; type: string; unit?: string },
  targetUnit: string,
  conversion: ExecutableUnitConversion | null,
  frame?: RecordFrame,
): BindingRepairCandidate {
  const sourceUnit = normalizeUnitName(col.unit || inferUnitFromFieldName(col.key));
  const needsConversion = Boolean(targetUnit && sourceUnit && sourceUnit !== targetUnit);
  const executable = !needsConversion || conversion !== null;

  const previewSamples: BindingRepairPreviewSample[] = [];
  if (frame) {
    const colIdx = frame.columns.findIndex((c) => c.key === col.key);
    const labelIdx = frame.columns.findIndex((c) => c.type === "string" && c.key !== col.key);
    if (colIdx >= 0) {
      for (let i = 0; i < Math.min(5, frame.rows.length); i++) {
        const row = frame.rows[i];
        const raw = row[colIdx];
        const numeric = typeof raw === "number" && Number.isFinite(raw) ? raw : null;
        const converted =
          numeric === null
            ? null
            : conversion
              ? executeUnitConversion([numeric], conversion)[0]
              : numeric;
        const sourceLabel =
          labelIdx >= 0 && row[labelIdx] !== null && row[labelIdx] !== undefined
            ? String(row[labelIdx])
            : `row-${i + 1}`;
        previewSamples.push({
          sourceLabel,
          sourceValue: numeric,
          sourceUnit: sourceUnit || "unitless",
          convertedValue: executable ? converted : null,
          resultUnit: targetUnit || sourceUnit || "unitless",
        });
      }
    }
  }

  return {
    columnKey: col.key,
    columnType: col.type,
    sourceUnit,
    targetUnit,
    conversion,
    executable,
    reason: !needsConversion
      ? `Compatible ${col.type} field${sourceUnit ? ` (${sourceUnit})` : ""}.`
      : conversion
        ? `Requires supported conversion ${conversion.label}.`
        : `Unit mismatch (${sourceUnit} → ${targetUnit}): no supported executable conversion; repair remains unresolved.`,
    previewSamples,
  };
}

/**
 * Determines whether editing `prev` -> `next` changes only presentation (title, options, layout)
 * so the host can reuse cached query results without re-querying any provider.
 */
export function isPresentationOnlyEdit(prev: Widget, next: Widget): boolean {
  return (
    prev.type === next.type &&
    prev.pluginId === next.pluginId &&
    prev.dataKind === next.dataKind &&
    prev.providerId === next.providerId &&
    prev.query === next.query &&
    JSON.stringify(prev.queryRef ?? null) === JSON.stringify(next.queryRef ?? null) &&
    JSON.stringify(prev.config ?? null) === JSON.stringify(next.config ?? null)
  );
}

export interface SaveConflictDiffItem {
  area: "title" | "description" | "widget";
  widgetId?: string;
  remoteChange?: string;
  localChange?: string;
  resolution: "keep_remote" | "keep_local" | "merged";
}

export interface SaveConflictReconciliation {
  baseRevision: number;
  remoteRevision: number;
  nextRevision: number;
  mergedDashboard: Dashboard;
  changes: SaveConflictDiffItem[];
}

/**
 * Explicit save-conflict reconciliation (F05 / #219):
 * Given a simulated or live revision conflict (e.g. r7 -> r8 where remote updated dashboard title
 * while local repaired a widget binding), preserves the newer remote metadata and untouched widgets
 * while retaining local widget binding repairs, ready to save conditionally as r9.
 */
export function reconcileSaveConflict(input: {
  baseRevision: number;
  remoteRevision: number;
  baseDashboard: Dashboard;
  localDashboard: Dashboard;
  remoteDashboard: Dashboard;
  repairedWidgetId?: string;
}): SaveConflictReconciliation {
  const changes: SaveConflictDiffItem[] = [];
  const mergedTitle =
    input.remoteDashboard.title !== input.baseDashboard.title
      ? input.remoteDashboard.title
      : input.localDashboard.title;

  if (input.remoteDashboard.title !== input.baseDashboard.title) {
    changes.push({
      area: "title",
      remoteChange: `Title updated to "${input.remoteDashboard.title}" in r${input.remoteRevision}`,
      localChange:
        input.localDashboard.title !== input.baseDashboard.title
          ? `Local title "${input.localDashboard.title}"`
          : undefined,
      resolution: "keep_remote",
    });
  }

  const mergedDescription =
    input.remoteDashboard.description !== input.baseDashboard.description
      ? input.remoteDashboard.description
      : input.localDashboard.description;

  const baseWidgets = new Map(input.baseDashboard.widgets.map((w) => [w.id, w]));
  const localWidgets = new Map(input.localDashboard.widgets.map((w) => [w.id, w]));

  const mergedWidgets: Widget[] = input.remoteDashboard.widgets.map((remoteWidget) => {
    const baseWidget = baseWidgets.get(remoteWidget.id);
    const localWidget = localWidgets.get(remoteWidget.id);
    if (!localWidget) return remoteWidget;

    const localModified =
      !baseWidget || JSON.stringify(localWidget) !== JSON.stringify(baseWidget);
    const isExplicitRepair = input.repairedWidgetId === remoteWidget.id;

    if (localModified || isExplicitRepair) {
      changes.push({
        area: "widget",
        widgetId: remoteWidget.id,
        remoteChange:
          baseWidget && JSON.stringify(remoteWidget) !== JSON.stringify(baseWidget)
            ? `Updated in r${input.remoteRevision}`
            : undefined,
        localChange: `Retained local binding repair on "${localWidget.title}"`,
        resolution: "keep_local",
      });
      return localWidget;
    }
    return remoteWidget;
  });

  // Include any newly added local widgets not yet in remote.
  for (const localWidget of input.localDashboard.widgets) {
    if (!input.remoteDashboard.widgets.some((w) => w.id === localWidget.id)) {
      mergedWidgets.push(localWidget);
      changes.push({
        area: "widget",
        widgetId: localWidget.id,
        localChange: `Added widget "${localWidget.title}"`,
        resolution: "keep_local",
      });
    }
  }

  return {
    baseRevision: input.baseRevision,
    remoteRevision: input.remoteRevision,
    nextRevision: input.remoteRevision + 1,
    mergedDashboard: {
      ...input.remoteDashboard,
      title: mergedTitle,
      description: mergedDescription,
      widgets: mergedWidgets,
    },
    changes,
  };
}
