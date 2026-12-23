import {
  savedQueryParameterValue,
  validateSavedQueryTemplate,
} from "./saved-queries";
import {
  savedQuerySchema,
  type Provider,
  type SavedQuery,
  type SavedQueryParameter,
  type Widget,
} from "./schema";
import { EXPLORER_PREVIEW_WIDGET_ID } from "./series-display";

export interface ParameterDraft {
  name: string;
  label: string;
  /** "list" is a text parameter that takes several values. */
  type: "string" | "number" | "list";
  hasDefault: boolean;
  defaultText: string;
}
export interface Draft {
  query: SavedQuery;
  parameters: ParameterDraft[];
}
export function fromQuery(query: SavedQuery): Draft {
  return {
    query,
    parameters: (query.parameters ?? []).map((parameter) => ({
      name: parameter.name,
      label: parameter.label ?? "",
      type: parameter.multi ? "list" : parameter.type,
      hasDefault: parameter.defaultValue !== undefined,
      defaultText:
        parameter.defaultValue === undefined
          ? ""
          : Array.isArray(parameter.defaultValue)
            ? parameter.defaultValue.join(", ")
            : String(parameter.defaultValue),
    })),
  };
}
export function readDraft(draft: Draft): SavedQuery {
  const parameters = draft.parameters.map((parameter) => {
    const list = parameter.type === "list";
    const base: SavedQueryParameter = {
      name: parameter.name,
      ...(parameter.label ? { label: parameter.label } : {}),
      type: parameter.type === "number" ? "number" : "string",
      ...(list ? { multi: true } : {}),
    };
    if (!parameter.hasDefault) return base;
    // A list default is comma-separated; an empty one is All.
    const fallback = list
      ? parameter.defaultText.split(",").map((item) => item.trim()).filter((item) => item !== "")
      : parameter.defaultText;
    return {
      ...base,
      defaultValue: savedQueryParameterValue(base, fallback),
    };
  });
  const query = savedQuerySchema.parse({ ...draft.query, parameters });
  validateSavedQueryTemplate(query);
  return query;
}
export function fingerprint(value: unknown): string {
  return JSON.stringify(value, (_key, child) =>
    child && typeof child === "object" && !Array.isArray(child)
      ? Object.fromEntries(
          Object.keys(child)
            .sort()
            .map((key) => [key, child[key]]),
        )
      : child,
  );
}
export function newQuery(provider?: Provider): SavedQuery {
  return {
    schemaVersion: 1,
    id: `query-${crypto.randomUUID()}`,
    name: "",
    providerId: provider?.id ?? "",
    kind: provider?.capabilities.includes("records") ? "records" : provider?.capabilities.includes("metrics") ? "metrics" : "traces",
    query: "",
    parameters: [],
  };
}
export function message(error: unknown) {
  if (
    error &&
    typeof error === "object" &&
    "issues" in error &&
    Array.isArray(error.issues)
  )
    return error.issues
      .map((issue) => `${issue.path?.join(" → ") || "Query"}: ${issue.message}`)
      .join(". ");
  return error instanceof Error
    ? error.message
    : "The request failed. Try again.";
}
export const METRIC_VIEWS = [
  { value: "timeseries", label: "Lines" },
  { value: "bar", label: "Bars" },
  { value: "stat", label: "One number" },
  { value: "table", label: "Table" },
  { value: "heatmap", label: "Status grid" },
];
export const RECORD_VIEWS = [
  { value: "record-table", label: "Records table" },
  { value: "record-list", label: "Record cards" },
  { value: "record-treemap", label: "Treemap" },
  { value: "record-matrix", label: "Matrix" },
  { value: "records-line", label: "Record line chart" },
  { value: "records-bar", label: "Record bar chart" },
];
export function defaultView(kind: SavedQuery["kind"]) { return kind === "records" ? "record-table" : "timeseries"; }
export function recordPreviewFields(type: string): { key: string; label: string; numeric?: boolean }[] {
  switch (type) {
    case "record-list": return [{ key: "title", label: "Title column" }];
    case "record-treemap": return [{ key: "label", label: "Label column" }, { key: "value", label: "Value column", numeric: true }];
    case "record-matrix": return [{ key: "x", label: "X column" }, { key: "y", label: "Y column" }, { key: "value", label: "Value column", numeric: true }];
    case "records-line":
    case "records-bar": return [{ key: "x", label: "X column" }, { key: "y", label: "Value column", numeric: true }];
    default: return [];
  }
}
export function isRecordView(type: string) { return /^(record-|records-)/.test(type); }
export function resultWidget(query: SavedQuery, type: string, config?: Widget["config"]): Widget {
  return {
    id: EXPLORER_PREVIEW_WIDGET_ID,
    title: query.name || "Query results",
    providerId: query.providerId,
    query: query.query,
    type: query.kind === "traces" ? "traces" : query.kind === "records" ? "plugin" : type as Widget["type"],
    ...(query.kind === "records" ? { pluginId: isRecordView(type) ? type : "record-table", dataKind: "records" as const, config } : {}),
    unit: "",
    layout: { x: 0, y: 0, w: 12, h: 6 },
  };
}
