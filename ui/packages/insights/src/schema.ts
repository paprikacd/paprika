import { z } from "zod"
import { pluginSupports } from "./plugins/plugin-capabilities"
import { SERIES_COLOR_MODES, seriesColorRulesSchema } from "./series-colors"
import { SERIES_PALETTE_NAMES } from "./series-palette"
import { statusLevels } from "./status"
import { sloSummaryConfigSchema } from "./slo-config"
import { timeZones } from "./time-zones.generated"
import { parseDocument, stringify } from "yaml"
import type { EvidenceCoverage } from "./evidence-coverage"

export const MAX_WIDGETS = 48
export const MAX_DOCUMENT_BYTES = 256 * 1024
export const timeRanges = {
  "15m": 900,
  "30m": 1800,
  "1h": 3600,
  "6h": 21600,
  "24h": 86400,
  "7d": 604800,
  "30d": 2592000,
} as const
export const widgetTypes = [
  "timeseries",
  "bar",
  "stat",
  "table",
  "traces",
  "heatmap",
  "plugin",
] as const
export const builtinWidgetTypes = [
  "timeseries",
  "bar",
  "stat",
  "table",
  "traces",
  "heatmap",
] as const
const identifier = z
  .string()
  .min(1)
  .max(80)
  .regex(/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/, "Use letters, numbers, hyphens or underscores")

export const MAX_DASHBOARD_VARIABLES = 20
export const MAX_VARIABLE_VALUE_LENGTH = 1024
export const MAX_VARIABLE_OPTIONS = 100
export const variableNameSchema = z
  .string()
  .min(1)
  .max(64)
  .regex(/^[A-Za-z_][A-Za-z0-9_]*$/, "Use a variable name beginning with a letter or underscore")
  .refine(
    (name) => !["__proto__", "prototype", "constructor"].includes(name),
    "This variable name is reserved",
  )
export const variableValueSchema = z.string().max(MAX_VARIABLE_VALUE_LENGTH).refine(
  (value) => value.length <= MAX_VARIABLE_VALUE_LENGTH,
  "Use a variable value of at most 1024 UTF-16 code units",
)
/** The most items a multi-value variable's list holds. */
export const MAX_VARIABLE_LIST_ITEMS = 100
/** Items plus one separator per gap, in UTF-16 units: the budget one string value has. */
export const MAX_VARIABLE_LIST_UNITS = MAX_VARIABLE_VALUE_LENGTH
const VARIABLE_LIST_ERROR = "Use a list of at most 100 unique values, up to 1024 characters in total"
export const variableListSchema = z
  .array(variableValueSchema)
  .max(MAX_VARIABLE_LIST_ITEMS, VARIABLE_LIST_ERROR)
  .superRefine((items, context) => {
    if (new Set(items).size !== items.length)
      context.addIssue({ code: "custom", message: "A list must not repeat a value" })
    const units = items.reduce((total, item) => total + item.length, 0) + Math.max(0, items.length - 1)
    if (units > MAX_VARIABLE_LIST_UNITS) context.addIssue({ code: "custom", message: VARIABLE_LIST_ERROR })
  })
/** A variable value: one string, or a list for a variable with several values. */
export const variableInputSchema = z.union([variableValueSchema, variableListSchema])

export const dashboardVariableSchema = z.strictObject({
  name: variableNameSchema,
  label: z.string().max(80).optional(),
  /** Several values can be picked; the value is then a list. */
  multi: z.boolean().optional(),
  /** Adds All to a multi-value variable. All is an empty list. */
  allowAll: z.boolean().optional(),
  defaultValue: variableInputSchema.optional(),
  options: z.array(variableValueSchema).min(1).max(MAX_VARIABLE_OPTIONS).optional(),
  // Declared later in this file: a lazy reference avoids a use before definition.
  source: z.lazy(() => variableSourceSchema).optional(),
}).superRefine((variable, context) => {
  const seen = new Set<string>()
  variable.options?.forEach((option, index) => {
    if (seen.has(option)) context.addIssue({ code: "custom", path: ["options", index], message: "Variable options must be unique" })
    seen.add(option)
  })
  if (variable.allowAll && !variable.multi)
    context.addIssue({ code: "custom", path: ["allowAll"], message: "Include All needs several values turned on" })
  if (variable.multi && !variable.options && !variable.source)
    context.addIssue({ code: "custom", path: ["multi"], message: "A variable with several values needs options or a source" })
  const fallback = variable.defaultValue
  if (fallback === undefined) return
  if (variable.multi && typeof fallback === "string")
    context.addIssue({ code: "custom", path: ["defaultValue"], message: "Use a list default for a variable with several values" })
  else if (variable.multi && fallback.length === 0 && !variable.allowAll)
    context.addIssue({ code: "custom", path: ["defaultValue"], message: "An empty default means All; turn on Include All" })
  else if (!variable.multi && typeof fallback !== "string")
    context.addIssue({ code: "custom", path: ["defaultValue"], message: "A single-value variable takes a text default" })
})

export const savedQueryParameterSchema = z.strictObject({
  name: variableNameSchema,
  label: z.string().max(80).optional(),
  type: z.enum(["string", "number"]),
  /** A string parameter that takes a list of values. Its default is a list, and an empty list is All. */
  multi: z.boolean().optional(),
  defaultValue: z.union([variableInputSchema, z.number().finite()]).optional(),
}).superRefine((parameter, context) => {
  if (parameter.multi && parameter.type !== "string")
    context.addIssue({ code: "custom", path: ["multi"], message: "Only a string parameter can take several values" })
  const fallback = parameter.defaultValue
  if (fallback === undefined) return
  if (parameter.multi) {
    if (!Array.isArray(fallback))
      context.addIssue({ code: "custom", path: ["defaultValue"], message: "Use a list default for a parameter with several values" })
    return
  }
  if (typeof fallback !== parameter.type)
    context.addIssue({ code: "custom", path: ["defaultValue"], message: `Use a ${parameter.type} default value` })
})
export const MAX_SAVED_QUERY_TAGS = 12
export const MAX_SAVED_QUERY_METADATA = 12
export const savedQueryImageUrlSchema = z.string().min(1).max(2048).refine((value) => {
  if (value.length > 2048) return false
  if (/[\s\u0000-\u001f\u007f\\]/u.test(value)) return false
  if (value.startsWith("/")) return !value.startsWith("//")
  if (!value.startsWith("https://")) return false
  const authority = value.slice(8).split(/[/?#]/, 1)[0]
  if (!authority || authority.includes("@")) return false
  try {
    const url = new URL(value)
    return url.protocol === "https:" && !!url.hostname && !url.username && !url.password
  } catch { return false }
}, "Use an HTTPS image URL or a path beginning with /, without credentials")
export const savedQueryTagSchema = z.string().min(1).max(32).refine(
  (value) => value.length <= 32 && value === value.trim(), "Tags must fit 32 characters without surrounding whitespace",
)
export const savedQueryMetadataKeySchema = z.string().min(1).max(64).refine(
  (value) => value.length <= 64 && value === value.trim() && !["__proto__", "prototype", "constructor"].includes(value),
  "Use a nonempty metadata key without surrounding whitespace or reserved names",
)
export const savedQueryMetadataSchema = z.unknown().superRefine((value, context) => {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    const keys = Object.keys(value)
    if (keys.length > MAX_SAVED_QUERY_METADATA)
      context.addIssue({ code: "custom", message: "Use at most 12 metadata entries" })
    if (keys.some((key) => ["__proto__", "prototype", "constructor"].includes(key)))
      context.addIssue({ code: "custom", message: "This metadata key is reserved" })
  }
}).pipe(z.record(savedQueryMetadataKeySchema, z.string().max(256).refine((value) => value.length <= 256, "Use a metadata value of at most 256 characters")))
export const savedQuerySchema = z.strictObject({
  schemaVersion: z.literal(1),
  id: identifier,
  name: z.string().trim().min(1).max(120),
  description: z.string().max(500).optional(),
  imageUrl: savedQueryImageUrlSchema.optional(),
  tags: z.array(savedQueryTagSchema).max(MAX_SAVED_QUERY_TAGS).optional(),
  metadata: savedQueryMetadataSchema.optional(),
  providerId: identifier,
  kind: z.enum(["metrics", "traces", "records"]),
  query: z.string().trim().min(1).max(8192),
  parameters: z.array(savedQueryParameterSchema).max(MAX_DASHBOARD_VARIABLES).optional(),
}).superRefine((query, context) => {
  const tags = new Set<string>()
  query.tags?.forEach((tag, index) => {
    if (tags.has(tag)) context.addIssue({ code: "custom", path: ["tags", index], message: "Tags must be unique" })
    tags.add(tag)
  })
  const names = new Set<string>()
  query.parameters?.forEach((parameter, index) => {
    if (names.has(parameter.name)) context.addIssue({ code: "custom", path: ["parameters", index, "name"], message: "Parameter names must be unique" })
    names.add(parameter.name)
  })
})
const savedVariableBindingSchema = z.strictObject({
  parameter: variableNameSchema, source: z.literal("variable"), variable: variableNameSchema,
})
const savedConstantBindingSchema = z.strictObject({
  parameter: variableNameSchema, source: z.literal("constant"), value: z.union([variableValueSchema, z.number().finite()]),
})
export const dashboardQueryBindingSchema = z.discriminatedUnion("source", [savedVariableBindingSchema, savedConstantBindingSchema])
export const savedQueryBindingSchema = z.discriminatedUnion("source", [
  savedVariableBindingSchema, savedConstantBindingSchema,
  z.strictObject({ parameter: variableNameSchema, source: z.literal("label"), label: z.string().min(1).max(128) }),
  z.strictObject({ parameter: variableNameSchema, source: z.literal("field"), field: z.enum(["value", "timestamp", "series"]) }),
])
function uniqueQueryBindings(ref: { bindings?: { parameter: string }[] }, context: z.RefinementCtx) {
  const names = new Set<string>()
  ref.bindings?.forEach((binding, index) => {
    if (names.has(binding.parameter)) context.addIssue({ code: "custom", path: ["bindings", index, "parameter"], message: "Bind each saved query parameter once" })
    names.add(binding.parameter)
  })
}
export const savedQueryReferenceSchema = z.strictObject({
  id: identifier,
  bindings: z.array(savedQueryBindingSchema).max(MAX_DASHBOARD_VARIABLES).optional(),
}).superRefine(uniqueQueryBindings)
export const dashboardQueryReferenceSchema = z.strictObject({
  id: identifier,
  bindings: z.array(dashboardQueryBindingSchema).max(MAX_DASHBOARD_VARIABLES).optional(),
}).superRefine(uniqueQueryBindings)

// Mirrors validateDashboardVariableSource in internal/insights/drilldowns.go.
const variableSelectorPlaceholder = /\{\{([^{}]*)\}\}/g
const variableSelectorShape = /^(?:[A-Za-z_:][A-Za-z0-9_:]*)?\{[^{}]*\}$|^[A-Za-z_:][A-Za-z0-9_:]*$/
const variableNamePattern = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/
const selectorBefore = /[\s\[(=~!<>:,|&]/
const selectorAfter = /[\s,})\]|&!<>=:+\-*/%^]/
export const selectorTemplateMessage = "selector placeholders must be complete unquoted literals outside comments"

/** Mirrors validateSavedQueryTemplate in Go: a placeholder must be a whole literal outside quotes and comments. */
export function selectorTemplateIsLiteral(selector: string): boolean {
  let quote: string | null = null
  let comment: "line" | "block" | null = null
  let escaped = false
  for (let index = 0; index < selector.length; index++) {
    const char = selector[index]
    const next = selector[index + 1]
    if (char === "{" && next === "{") {
      const end = selector.indexOf("}}", index + 2)
      if (end === -1 || quote !== null || comment !== null) return false
      const before = selector[index - 1]
      const after = selector[end + 2]
      if (before !== undefined && !selectorBefore.test(before)) return false
      if (after !== undefined && !selectorAfter.test(after)) return false
      index = end + 1
      continue
    }
    if (comment === "line") {
      if (char === "\n" || char === "\r") comment = null
      continue
    }
    if (comment === "block") {
      if (char === "*" && next === "/") {
        comment = null
        index++
      }
      continue
    }
    if (quote !== null) {
      if (quote !== "`" && escaped) escaped = false
      else if (quote !== "`" && char === "\\") escaped = true
      else if (char === quote) quote = null
      continue
    }
    if (char === '"' || char === "'" || char === "`") quote = char
    else if (char === "#" || (char === "/" && next === "/")) comment = "line"
    else if (char === "/" && next === "*") {
      comment = "block"
      index++
    }
  }
  return true
}
export const variableSourceSchema = z.discriminatedUnion("type", [
  z.strictObject({
    type: z.literal("labelValues"),
    providerId: identifier,
    label: z.string().min(1).max(128),
    selector: z.string().min(1).max(1024).optional(),
    limit: z.number().int().min(1).max(100).optional(),
  }).superRefine((source, context) => {
    if (source.selector === undefined) return
    for (const match of source.selector.matchAll(variableSelectorPlaceholder)) {
      if (!variableNamePattern.test(match[1])) context.addIssue({ code: "custom", path: ["selector"], message: "selector placeholders must name a declared variable" })
    }
    const shape = source.selector.replace(variableSelectorPlaceholder, '"x"')
    if (!variableSelectorShape.test(shape)) context.addIssue({ code: "custom", path: ["selector"], message: "selector must be a metric name or one brace-enclosed matcher list" })
    else if (!selectorTemplateIsLiteral(source.selector)) context.addIssue({ code: "custom", path: ["selector"], message: selectorTemplateMessage })
  }),
  z.strictObject({
    type: z.literal("savedQuery"),
    queryRef: dashboardQueryReferenceSchema,
    field: z.string().min(1).max(128),
    limit: z.number().int().min(1).max(100).optional(),
  }),
])
export type VariableSource = z.infer<typeof variableSourceSchema>

/** The variables a source reads: selector placeholders and variable bindings. */
export function variableSourceDependencies(source: VariableSource): string[] {
  if (source.type === "labelValues") {
    return [...(source.selector ?? "").matchAll(variableSelectorPlaceholder)].map((match) => match[1])
  }
  return (source.queryRef.bindings ?? []).flatMap((binding) => (binding.source === "variable" ? [binding.variable] : []))
}

/** Rejects a source that reads an undeclared variable or closes a dependency cycle. */
export function checkVariableSourceGraph(variables: { name: string; source?: VariableSource }[] | undefined, context: z.RefinementCtx) {
  if (!variables) return
  const declared = new Set(variables.map((variable) => variable.name))
  const dependencies = new Map<string, string[]>()
  variables.forEach((variable, index) => {
    if (!variable.source) return
    const refs = variableSourceDependencies(variable.source)
    for (const ref of refs) {
      if (!declared.has(ref)) context.addIssue({ code: "custom", path: [index, "source"], message: `source depends on undeclared variable "${ref}"` })
    }
    dependencies.set(variable.name, refs)
  })
  const state = new Map<string, "visiting" | "done">()
  const visit = (name: string): string | undefined => {
    const current = state.get(name)
    if (current === "visiting") return name
    if (current === "done") return undefined
    state.set(name, "visiting")
    for (const next of dependencies.get(name) ?? []) {
      const found = visit(next)
      if (found !== undefined) return found
    }
    state.set(name, "done")
    return undefined
  }
  for (const variable of variables) {
    const found = visit(variable.name)
    if (found !== undefined) {
      const index = variables.findIndex((item) => item.name === found)
      context.addIssue({ code: "custom", path: [index, "source"], message: "dashboard variable sources must not depend on themselves or form a cycle" })
      return
    }
  }
}
export type SavedQuery = z.infer<typeof savedQuerySchema>
export type SavedQueryParameter = z.infer<typeof savedQueryParameterSchema>
export type SavedQueryBinding = z.infer<typeof savedQueryBindingSchema>
export type SavedQueryReference = z.infer<typeof savedQueryReferenceSchema>
export type DashboardQueryReference = z.infer<typeof dashboardQueryReferenceSchema>
export type SavedQueryEntry = SavedQuery & { etag?: string }
export const drilldownBindingSchema = z
  .strictObject({
    variable: variableNameSchema,
    source: z.enum(["label", "value", "series", "constant"]),
    value: variableValueSchema.optional(),
  })
  .superRefine((binding, context) => {
    if (
      binding.source === "label" &&
      (binding.value === undefined || binding.value.length === 0 || binding.value.length > 128)
    )
      context.addIssue({
        code: "custom",
        path: ["value"],
        message: "Label bindings require a label key of 1–128 characters",
      })
    if (binding.source === "constant" && binding.value === undefined)
      context.addIssue({
        code: "custom",
        path: ["value"],
        message: "Constant bindings require a value",
      })
    if ((binding.source === "value" || binding.source === "series") && binding.value !== undefined)
      context.addIssue({
        code: "custom",
        path: ["value"],
        message: "Value and series bindings do not take a configured value",
      })
  })
export const drilldownSchema = z
  .strictObject({
    id: identifier,
    title: z.string().trim().min(1).max(120),
    dashboardId: identifier,
    carryTimeRange: z.boolean().optional(),
    bindings: z.array(drilldownBindingSchema).max(MAX_DASHBOARD_VARIABLES).optional(),
  })
  .superRefine((drilldown, context) => {
    const names = new Set<string>()
    drilldown.bindings?.forEach((binding, index) => {
      if (names.has(binding.variable))
        context.addIssue({
          code: "custom",
          path: ["bindings", index, "variable"],
          message: "Bind each target variable once",
        })
      names.add(binding.variable)
    })
  })
/** One namespace or name of an application link: a label of the signal, or a fixed value. */
export const applicationValueSchema = z.strictObject({
  source: z.enum(["label", "constant"]),
  value: z.string().min(1).max(253),
})
/** A link that opens the Paprika application page for the namespace and name the signal supplies. */
export const applicationLinkSchema = z.strictObject({
  id: identifier,
  title: z.string().trim().min(1).max(120),
  application: z.strictObject({
    namespace: applicationValueSchema,
    name: applicationValueSchema,
  }),
})
/** A widget link: a dashboard drilldown or an application link. */
export const widgetLinkSchema = z.union([drilldownSchema, applicationLinkSchema])

const hexColor = z.string().regex(/^#[0-9a-fA-F]{6}$/, "Use a six-digit hex color")
/** A threshold names a semantic status, a hex hue override, or both. Mirrored by the Go validator and dashboard.schema.json. */
export const thresholdSchema = z.strictObject({
  value: z.number(),
  status: z.enum(statusLevels).optional(),
  color: hexColor.optional(),
  label: z.string().max(80).optional(),
}).refine((threshold) => threshold.status !== undefined || threshold.color !== undefined, "Name a status or a hex colour")
/** A labelled horizontal rule on a time series. Its value joins the y domain, so it is never clipped. */
export const referenceLineSchema = z.strictObject({
  value: z.number(),
  label: z.string().min(1).max(80).optional(),
  color: hexColor.optional(),
})

// Inspect raw keys before Zod normalizes JSON records (which drops __proto__).
export const pluginConfigSchema = z
  .unknown()
  .superRefine((config, context) => {
    const pending: { value: unknown; depth: number }[] = [{ value: config, depth: 0 }]
    while (pending.length) {
      const { value, depth } = pending.pop()!
      if (depth > 8) {
        context.addIssue({
          code: "custom",
          message: "Plugin configuration nesting exceeds eight levels",
        })
        return
      }
      if (value && typeof value === "object")
        for (const [key, child] of Object.entries(value)) {
          if (["__proto__", "prototype", "constructor"].includes(key)) {
            context.addIssue({
              code: "custom",
              message: "Plugin configuration contains a reserved key",
            })
            return
          }
          pending.push({ value: child, depth: depth + 1 })
        }
    }
    try {
      if (new TextEncoder().encode(JSON.stringify(config)).byteLength > 16 * 1024)
        context.addIssue({
          code: "custom",
          message: "Plugin configuration must be smaller than 16 KiB",
        })
    } catch {
      context.addIssue({
        code: "custom",
        message: "Plugin configuration must contain JSON data",
      })
    }
  })
  .pipe(z.record(z.string(), z.json()))

// An slo-summary widget needs an objective config. Its issues are reported under config, as the Go validator reports them.
function sloConfigIssues(config: unknown, context: z.RefinementCtx) {
  if (config === undefined) {
    context.addIssue({ code: "custom", path: ["config"], message: "SLO summaries require an objective config." });
    return;
  }
  const parsed = sloSummaryConfigSchema.safeParse(config);
  if (!parsed.success)
    for (const issue of parsed.error.issues)
      context.addIssue({ code: "custom", path: ["config", ...issue.path], message: issue.message });
}

// Tooltip query definitions are declarative; only the host may execute them.
// Renderers receive bounded results and cannot nest tooltip definitions.
export const tooltipBindingSchema = z.union([
  z.strictObject({
    variable: variableNameSchema,
    label: z.string().min(1).max(128),
  }),
  z.strictObject({
    variable: variableNameSchema,
    field: z.enum(["value", "timestamp", "series"]),
  }),
])
export const tooltipSourceSchema = z.discriminatedUnion("type", [
  z.strictObject({ type: z.literal("series") }),
  z.strictObject({ type: z.literal("widget") }),
  z.strictObject({ type: z.literal("saved"), ref: savedQueryReferenceSchema }),
  z.strictObject({
    type: z.literal("query"),
    providerId: identifier,
    query: z.string().trim().min(1).max(8192),
    bindings: z.array(tooltipBindingSchema).max(MAX_DASHBOARD_VARIABLES).optional(),
  }).superRefine((source, context) => {
    const names = new Set<string>()
    source.bindings?.forEach((binding, index) => {
      if (names.has(binding.variable)) context.addIssue({
        code: "custom", path: ["bindings", index, "variable"],
        message: "Bind each tooltip variable once",
      })
      names.add(binding.variable)
    })
  }),
])
export const tooltipViewSchema = z.strictObject({
  type: z.enum(widgetTypes),
  height: z.union([z.literal(80), z.literal(120), z.literal(160), z.literal(200), z.literal(320)]).optional(),
  showGrid: z.boolean().optional(),
  showAxis: z.boolean().optional(),
  showLegend: z.boolean().optional(),
  showSparkline: z.boolean().optional(),
  title: z.string().trim().min(1).max(120).optional(),
  unit: z.string().max(24).optional(),
  color: hexColor.optional(),
  decimals: z.number().int().min(0).max(8).optional(),
  source: tooltipSourceSchema.optional(),
  pluginId: identifier.optional(),
  dataKind: z.enum(["metrics", "traces", "records"]).optional(),
  config: pluginConfigSchema.optional(),
}).superRefine((view, context) => {
  if (view.type === "plugin") {
    if (!view.pluginId) context.addIssue({ code: "custom", path: ["pluginId"], message: "Choose a registered tooltip plugin" })
    if (!view.dataKind) context.addIssue({ code: "custom", path: ["dataKind"], message: "Tooltip plugins require their data kind" })
  } else {
    for (const field of ["pluginId", "dataKind", "config"] as const)
      if (view[field] !== undefined) context.addIssue({ code: "custom", path: [field], message: "This field is only available to tooltip plugins" })
  }
  if ((view.type === "traces" || (view.type === "plugin" && (view.dataKind === "traces" || view.dataKind === "records"))) && (!view.source || view.source.type === "series"))
    context.addIssue({ code: "custom", path: ["source"], message: "Trace tooltip widgets require a query data source" })
})

/** A stat's comparison with an earlier window. `good` names which direction reads as better; without it the change is neutral. */
export const statCompareSchema = z.strictObject({
  window: z.enum(["previous", "1d", "7d"]),
  good: z.enum(["up", "down"]).optional(),
});

/** A time series' baseline: an earlier window (or the last samples) that bands the current values. `band` defaults to the observed range. */
export const baselineSchema = z.strictObject({
  window: z.enum(["previous", "1d", "7d", "rolling"]),
  band: z.enum(["range", "p10p90"]).optional(),
});

export const widgetOptionsSchema = z
  .strictObject({
    display: z.enum(["line", "area"]).optional(),
    xAxisLabel: z.string().max(80).optional(),
    yAxisLabel: z.string().max(80).optional(),
    showLegend: z.boolean().optional(),
    showLabels: z.boolean().optional(),
    showValues: z.boolean().optional(),
    showSparkline: z.boolean().optional(),
    showStatBar: z.boolean().optional(),
    sparklinePlacement: z.enum(["background", "side"]).optional(),
    statIcon: z.enum(["arrow-down", "arrow-up", "shield", "network", "activity", "target", "pie"]).optional(),
    showTooltip: z.boolean().optional(),
    tooltipTitle: z.string().max(120).optional(),
    tooltipValueLabel: z.string().max(80).optional(),
    tooltipShowUnit: z.boolean().optional(),
    tooltipDecimals: z.number().int().min(0).max(8).optional(),
    // Observation inspector placement; WP-A3's readTooltipPlacement reads these from options.
    tooltipPlacement: z.enum(["auto", "top", "right", "bottom", "left"]).optional(),
    tooltipOffset: z.number().min(0).max(40).optional(),
    tooltipMaxWidth: z.number().min(220).max(640).optional(),
    tooltipMaxHeight: z.number().min(160).max(800).optional(),
    tooltipView: tooltipViewSchema.optional(),
    showGrid: z.boolean().optional(),
    decimals: z.number().int().min(0).max(8).optional(),
    staleAfterSeconds: z.number().int().min(1).max(2678400).optional(),
    compare: statCompareSchema.optional(),
    baseline: baselineSchema.optional(),
    /** false hides the dashboard's recorded events on this widget. A widget's own source always shows. */
    showEvents: z.boolean().optional(),
    min: z.number().optional(),
    max: z.number().optional(),
    lineWidth: z.number().min(0.5).max(8).optional(),
    seriesColors: seriesColorRulesSchema.optional(),
    // "name" (default, also when absent) keys colours to series identity; "index" keeps the order-based slots.
    seriesColorMode: z.enum(SERIES_COLOR_MODES).optional(),
    fillOpacity: z.number().min(0).max(1).optional(),
    curve: z.enum(["linear", "step", "monotone"]).optional(),
    background: hexColor.optional(),
    textColor: hexColor.optional(),
    thresholds: z.array(thresholdSchema).max(12).optional(),
    // Time-series rendering. gridX and showZeroLine are off by default; timeAxis and axisUnit default to calendar and auto.
    gridX: z.boolean().optional(),
    gridStyle: z.enum(["solid", "dashed", "dotted"]).optional(),
    showPoints: z.boolean().optional(),
    legendStats: z.boolean().optional(),
    palette: z.enum(SERIES_PALETTE_NAMES).optional(),
    barRadius: z.number().min(0).max(12).optional(),
    barGap: z.number().min(0).max(0.8).optional(),
    stacked: z.boolean().optional(),
    cellSize: z.enum(["compact", "comfortable", "spacious"]).optional(),
    maxFields: z.number().int().min(0).max(6).optional(),
    tableDisplay: z.enum(["plain", "gauge", "gradient-gauge", "lcd-gauge", "color-bg"]).optional(),
    recordSparklineStyle: z.enum(["line", "area", "smooth-area"]).optional(),
    recordGaugeMode: z.enum(["basic", "gradient", "lcd", "segments"]).optional(),
    recordStatusStyle: z.enum(["pill", "solid", "dot", "subtle"]).optional(),
    recordCardStyle: z.enum(["editorial", "grid", "compact", "featured"]).optional(),
    recordCardMedia: z.enum(["auto", "emoji", "icon", "image", "none"]).optional(),
    treemapSizeBy: z.enum(["value", "sqrt", "log", "equal"]).optional(),
    colorRamp: z.enum(["paprika", "viridis", "thermal", "ocean", "emerald", "plasma"]).optional(),
    mapStyle: z.enum(["editorial", "radar", "topo", "minimal"]).optional(),
    mapRegion: z.enum(["global", "north-america", "europe", "asia-pacific", "south-america", "africa", "oceania", "us", "ca", "uk", "de", "au", "jp", "in", "br"]).optional(),
    mapZoomEnabled: z.boolean().optional(),
    mapMaxZoom: z.number().min(1).max(16).optional(),
    mapInitialZoom: z.number().min(1).max(8).optional(),
    mapShowCountryBorders: z.boolean().optional(),
    mapShowStateBorders: z.boolean().optional(),
    mapShowLabels: z.boolean().optional(),
    pipelineStyle: z.enum(["editorial", "flow", "compact"]).optional(),
    sloColors: z.strictObject({
      ok: hexColor.optional(),
      warning: hexColor.optional(),
      critical: hexColor.optional(),
      track: hexColor.optional(),
    }).optional(),
    traceView: z.enum(["list", "waterfall"]).optional(),
    traceColorMode: z.enum(["service", "status", "duration"]).optional(),
    traceIconMode: z.enum(["auto", "icons", "favicons", "emoji", "none"]).optional(),
    traceIcons: z.array(
      z.strictObject({
        match: z.string().trim().min(1).max(120),
        target: z.enum(["any", "service", "operation", "host", "attribute"]).optional(),
        attributeKey: z.string().trim().min(1).max(120).optional(),
        kind: z.enum(["favicon", "emoji", "icon"]),
        value: z.string().trim().min(1).max(32768),
        label: z.string().trim().min(1).max(80).optional(),
      }),
    ).max(32).optional(),
    traceFaviconTemplate: z.string().trim().min(1).max(256).optional(),
    resourceLabelTheme: z.enum(["editorial", "mono-terminal", "badge-pills", "high-contrast", "accent-ink", "compact-muted"]).optional(),
    pieHoverRaise: z.boolean().optional(),
    pieCallout: z.boolean().optional(),
    statTone: z.enum(["surface", "subtle-fill", "accent"]).optional(),
    statLabelPosition: z.enum(["top-left", "top-right"]).optional(),
    timeAxis: z.enum(["linear", "calendar"]).optional(),
    axisUnit: z.enum(["auto", "ticks", "caption"]).optional(),
    referenceLines: z.array(referenceLineSchema).max(8).optional(),
    showZeroLine: z.boolean().optional(),
    plotInsetLeft: z.number().min(8).max(240).optional(),
    plotInsetRight: z.number().min(8).max(120).optional(),
  })
  .superRefine((options, context) => {
    if (options.showStatBar && (options.min === undefined || options.max === undefined))
      context.addIssue({ code: "custom", path: ["showStatBar"], message: "A stat bar requires explicit minimum and maximum values" })
    if (options.min !== undefined && options.max !== undefined && options.min >= options.max)
      context.addIssue({
        code: "custom",
        path: ["max"],
        message: "Maximum must be greater than minimum",
      })
    options.thresholds?.forEach((threshold, index, thresholds) => {
      if (index && threshold.value <= thresholds[index - 1].value)
        context.addIssue({
          code: "custom",
          path: ["thresholds", index, "value"],
          message: "Threshold values must be strictly increasing",
        })
    })
  })

export const customTimeRangeSchema = z
  .strictObject({
    from: z.iso.datetime({ offset: true }),
    to: z.iso.datetime({ offset: true }),
  })
  .refine((range) => {
    const duration = Date.parse(range.to) - Date.parse(range.from)
    return Date.parse(range.from) > 0 && duration > 0 && duration <= 31 * 24 * 60 * 60 * 1000
  }, "Choose an increasing time range of at most 31 days, after the Unix epoch")

/**
 * The built-in widget types that accept an event query: time series and stat sparklines. Plugins that draw over time
 * declare `annotations` in plugins/plugin-capabilities.ts. Gauges, tables, records views and calendars are not
 * time-based here. The Go validator reads the same capability list (docs/design/insights/widget-plugins.json).
 */
export const ANNOTATION_WIDGET_TYPES = ["timeseries", "stat"] as const

export function supportsAnnotationSource(type: string, pluginId?: string): boolean {
  if ((ANNOTATION_WIDGET_TYPES as readonly string[]).includes(type)) return true
  return type === "plugin" && pluginSupports(pluginId, "annotations")
}

/** Recorded events from a saved query: where the time, end, label and severity columns are. Widgets and the dashboard share it. */
export const annotationSourceSchema = z.strictObject({
  queryRef: dashboardQueryReferenceSchema,
  timestampColumn: z.string().trim().min(1).max(128),
  endColumn: z.string().trim().min(1).max(128).optional(),
  labelColumn: z.string().trim().min(1).max(128),
  severityColumn: z.string().trim().min(1).max(128).optional(),
});

export const widgetSchema = z
  .strictObject({
    id: identifier,
    title: z.string().trim().min(1).max(120),
    type: z.enum(widgetTypes),
    providerId: identifier,
    query: z.string().trim().min(1).max(8192),
    unit: z.string().max(24),
    queryRef: dashboardQueryReferenceSchema.optional(),
    annotationSource: annotationSourceSchema.optional(),
    description: z.string().max(500).optional(),
    color: hexColor.optional(),
    options: widgetOptionsSchema.optional(),
    pluginId: identifier.optional(),
    dataKind: z.enum(["metrics", "traces", "records"]).optional(),
    config: pluginConfigSchema.optional(),
    drilldowns: z.array(widgetLinkSchema).max(8).optional(),
    selectionBindings: z.array(drilldownBindingSchema).max(MAX_DASHBOARD_VARIABLES).optional(),
    layout: z
      .strictObject({
        x: z.number().int().min(0).max(11),
        y: z.number().int().min(0).max(1000),
        w: z.number().int().min(1).max(12),
        h: z.number().int().min(1).max(12),
      })
      .refine((v) => v.x + v.w <= 12, "Widget must fit within the 12-column canvas"),
  })
  .superRefine((widget, context) => {
    if (widget.options?.compare && widget.type !== "stat")
      context.addIssue({ code: "custom", path: ["options", "compare"], message: "Comparisons are only available on stat widgets" })
    if (widget.options?.baseline && widget.type !== "timeseries")
      context.addIssue({ code: "custom", path: ["options", "baseline"], message: "Baselines are only available on time-series widgets" })
    if (widget.type !== "stat" && widget.layout.h < 2)
      context.addIssue({ code: "custom", path: ["layout", "h"], message: "Only single-value widgets can use one row" })
    if (widget.annotationSource && !supportsAnnotationSource(widget.type, widget.pluginId))
      context.addIssue({ code: "custom", path: ["annotationSource"], message: "Event queries require a time-based widget" })
    const boundVariables = new Set<string>()
    widget.selectionBindings?.forEach((binding, index) => {
      if (boundVariables.has(binding.variable))
        context.addIssue({ code: "custom", path: ["selectionBindings", index, "variable"], message: "Bind each dashboard variable once" })
      boundVariables.add(binding.variable)
    })
    const drilldownIds = new Set<string>()
    widget.drilldowns?.forEach((drilldown, index) => {
      if (drilldownIds.has(drilldown.id))
        context.addIssue({
          code: "custom",
          path: ["drilldowns", index, "id"],
          message: "Drilldown IDs must be unique within the widget",
        })
      drilldownIds.add(drilldown.id)
    })
    if (widget.type === "plugin") {
      if (!widget.pluginId)
        context.addIssue({
          code: "custom",
          path: ["pluginId"],
          message: "Choose a registered plugin",
        })
      if (!widget.dataKind)
        context.addIssue({
          code: "custom",
          path: ["dataKind"],
          message: "Plugin widgets require their data kind",
        })
      if (widget.pluginId === "slo-summary") sloConfigIssues(widget.config, context)
    } else {
      for (const field of ["pluginId", "dataKind", "config"] as const)
        if (widget[field] !== undefined)
          context.addIssue({
            code: "custom",
            path: [field],
            message: "This field is only available to plugin widgets",
          })
    }
  })

// The canonical IANA names, generated from the Go toolchain's tz database (hack/gen-time-zones). The server holds the same list.
const canonicalTimeZoneNames: ReadonlySet<string> = new Set<string>(timeZones)

/** Whether the server accepts `zone` as a dashboard time zone. Matching is exact and case-sensitive. */
export function isCanonicalTimeZone(zone: string): boolean {
  return canonicalTimeZoneNames.has(zone)
}

const formattableTimeZones = new Map<string, boolean>()
/**
 * Whether this runtime can format `zone`. An older browser's ICU data can lack a newer name, so a zone it cannot format
 * falls back at render instead of throwing. This check ignores the canonical list: the list validates saved dashboards,
 * and the viewer's own zone renders whether or not the list holds it.
 */
export function isFormattableTimeZone(zone: string): boolean {
  let formattable = formattableTimeZones.get(zone)
  if (formattable === undefined) {
    try {
      formattable = Boolean(new Intl.DateTimeFormat("en", { timeZone: zone }).resolvedOptions().timeZone)
    } catch {
      formattable = false
    }
    formattableTimeZones.set(zone, formattable)
  }
  return formattable
}

/** A saved dashboard zone this runtime can render: on the canonical list, so a write accepts it, and formattable here. */
export function isValidTimeZone(zone: string): boolean {
  return isCanonicalTimeZone(zone) && isFormattableTimeZone(zone)
}

export const timeZoneSchema = z
  .string()
  .min(1)
  .max(64)
  .refine(isCanonicalTimeZone, "Use an IANA time zone name, such as Europe/London or UTC")
  .describe("IANA time zone name from the canonical list, spelled exactly (for example Europe/London or UTC). It sets the zone of chart axes, metric tooltips, observation inspectors, comparison windows, status history and range labels. Omitted, these displays use the viewer's zone. UTC-based calendar aggregation and raw ISO timestamps are unchanged.")
/**
 * How a stored dashboard reads its zone: any bounded string is kept as saved, so one dashboard's stale or unknown zone
 * never fails a list and rendering falls back to the viewer's zone. A value that is not a bounded string is dropped.
 */
const storedTimeZoneSchema = z.string().max(64).optional().catch(undefined)

const coverageNamePattern = /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/
export const coverageNamespaceSchema = z
  .string()
  .min(1)
  .max(63)
  .regex(coverageNamePattern, "Use lowercase letters, digits, dots or hyphens, starting and ending with a letter or digit")
  .describe("A Kubernetes namespace name: lowercase letters, digits and hyphens, at most 63 characters.")
export const coverageNameSchema = z
  .string()
  .min(1)
  .max(253)
  .regex(coverageNamePattern, "Use lowercase letters, digits, dots or hyphens, starting and ending with a letter or digit")
  .describe("An application name: lowercase letters, digits, dots and hyphens, at most 253 characters.")
export const coverageMatchSchema = z
  .strictObject({
    namespace: coverageNamespaceSchema.optional(),
    name: coverageNameSchema.optional(),
  })
  .describe("One application. An omitted namespace or name matches any value, so an empty object matches every application.")
export const coverageSchema = z
  .strictObject({
    applications: z
      .array(coverageMatchSchema)
      .min(1)
      .max(16)
      .describe("The applications this dashboard covers. The dashboard is listed for an application that matches any entry."),
    variables: z
      .record(variableNameSchema, z.enum(["namespace", "name"]))
      .optional()
      .describe("Maps a declared dashboard variable to the application namespace or name it takes."),
    summaryWidget: identifier
      .optional()
      .describe("The id of the widget shown as the summary on an application page."),
  })
  .describe("The applications this dashboard is for. Application pages list the dashboards whose coverage matches.")
export type DashboardCoverage = z.infer<typeof coverageSchema>

const spanIdSchema = z.string().regex(/^[0-9a-f]{16}$/)
const capturedSpanSchema = z.strictObject({
  spanId: spanIdSchema,
  parentSpanId: spanIdSchema.optional(),
  service: z.string().min(1).max(128),
  operation: z.string().min(1).max(256),
  startTime: z.number().min(0).max(8640000000000000),
  durationMs: z.number().min(0).max(8640000000000000),
  status: z.enum(["ok", "error", "unknown"]),
  httpStatus: z.number().int().min(100).max(599).optional(),
  processId: z.number().int().min(1).max(2147483647).optional(),
  probeOutcome: z.enum(["ready", "connection_refused", "http_error", "timeout", "command_failed"]).optional(),
  exitCode: z.number().int().min(-64).max(255).optional(),
  statusWrite: z.enum(["patched", "stale"]).optional(),
  readiness: z.enum(["ready", "pending"]).optional(),
  desiredPods: z.number().int().min(0).max(12).optional(),
  reconcileWake: z.enum(["pod_watch", "timer"]).optional(),
})
const traceCaptureSchema = z.strictObject({
  traceId: z.string().regex(/^[0-9a-f]{32}$/),
  openOnLoad: z.boolean().optional().describe("Open this recording's waterfall when viewing the dashboard. Only one recording can open on load."),
  source: z.string().min(1).max(120),
  title: z.string().min(1).max(120),
  description: z.string().min(1).max(500),
  spans: z.array(capturedSpanSchema).min(1).max(500),
}).refine(capture => new Set(capture.spans.map(span => span.spanId)).size === capture.spans.length, "A captured span ID must be unique")

export const dashboardSchema = z
  .strictObject({
    schemaVersion: z.literal(1),
    id: identifier,
    title: z.string().trim().min(1).max(120),
    description: z.string().max(500).optional(),
    folder: z
      .string()
      .trim()
      .min(1)
      .max(160)
      .refine(
        (folder) =>
          !/[\u0000-\u001f\u007f\\]/.test(folder) &&
          folder
            .split("/")
            .every(
              (segment) =>
                segment.trim() === segment &&
                segment.length > 0 &&
                segment !== "." &&
                segment !== "..",
            ),
        "Use a folder path without empty, dot, or parent segments",
      )
      .optional(),
    project: z
      .string()
      .trim()
      .min(1)
      .max(63)
      .regex(
        /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/,
        "Use a lowercase project name of 1-63 letters, digits, or hyphens",
      )
      .optional(),
    customTimeRange: customTimeRangeSchema.optional(),
    /** The zone of the calendar axis, observation inspector and window labels. Omitted, they use the viewer's zone. */
    timeZone: timeZoneSchema.optional(),
    covers: coverageSchema.optional(),
    traceCapture: z.union([traceCaptureSchema, z.array(traceCaptureSchema).min(1).max(12)
      .refine(items => new Set(items.map(item => item.traceId)).size === items.length, "Trace IDs must be unique")
      .refine(items => items.filter(item => item.openOnLoad).length <= 1, "Only one recording can open on load")]).optional(),
    /** Recorded events for every time-based widget that does not declare its own source (see showEvents). */
    annotationSource: annotationSourceSchema.optional(),
    variables: z.array(dashboardVariableSchema).max(MAX_DASHBOARD_VARIABLES).optional().superRefine(checkVariableSourceGraph),
    timeRange: z.enum(["15m", "30m", "1h", "6h", "24h", "7d", "30d"]),
    refreshInterval: z.union([z.literal(0), z.literal(15), z.literal(30), z.literal(60)]),
    widgets: z.array(widgetSchema).max(MAX_WIDGETS),
  })
  .superRefine((value, context) => {
    const variableNames = new Set<string>()
    value.variables?.forEach((variable, index) => {
      if (variableNames.has(variable.name))
        context.addIssue({
          code: "custom",
          path: ["variables", index, "name"],
          message: "Dashboard variable names must be unique",
        })
      variableNames.add(variable.name)
    })
    const ids = new Set<string>()
    value.widgets.forEach((widget, i) => {
      if (ids.has(widget.id))
        context.addIssue({
          code: "custom",
          path: ["widgets", i, "id"],
          message: "Widget IDs must be unique",
        })
      ids.add(widget.id)
    })
    if (value.covers) {
      const declared = new Set(value.variables?.map((variable) => variable.name))
      for (const key of Object.keys(value.covers.variables ?? {}))
        if (!declared.has(key))
          context.addIssue({ code: "custom", path: ["covers", "variables", key], message: "Map only declared dashboard variables" })
      const summary = value.covers.summaryWidget
      if (summary !== undefined && !value.widgets.some((widget) => widget.id === summary))
        context.addIssue({ code: "custom", path: ["covers", "summaryWidget"], message: "Name a widget on this dashboard" })
    }
  })

/**
 * A dashboard as the server stores it, for reads. It keeps the same contract as dashboardSchema except for the zone, which is
 * kept as saved. Writes and imports still pass dashboardSchema, so a zone that is not canonical cannot be saved.
 */
export const storedDashboardSchema = dashboardSchema.safeExtend({ timeZone: storedTimeZoneSchema })

/**
 * A stored dashboard in the form a write accepts, for copy and move. A zone the canonical list lacks is unset: it renders
 * exactly as the stale value did, in the viewer's zone, and the server would refuse the stale value on the write.
 */
export function writableDashboard(input: unknown): Dashboard {
  const stored = storedDashboardSchema.parse(input)
  const { timeZone, ...unzoned } = stored
  return dashboardSchema.parse(timeZone === undefined || isCanonicalTimeZone(timeZone) ? stored : unzoned)
}

export type Dashboard = z.infer<typeof dashboardSchema>
export type Widget = z.infer<typeof widgetSchema>
export type WidgetOptions = z.infer<typeof widgetOptionsSchema>
export type TooltipView = z.infer<typeof tooltipViewSchema>
export type TooltipSource = z.infer<typeof tooltipSourceSchema>
export type TooltipQuerySource = Extract<TooltipSource, { type: "query" }>
export type TooltipBinding = z.infer<typeof tooltipBindingSchema>

export function supportsTooltipView(type: Widget["type"], pluginId?: string): boolean {
  return type === "heatmap" || type === "timeseries" || type === "bar" || type === "table" || (type === "plugin" && pluginSupports(pluginId, "tooltipView"))
}
export type Threshold = z.infer<typeof thresholdSchema>
export type DashboardVariable = z.infer<typeof dashboardVariableSchema>
export type ApplicationLink = z.infer<typeof applicationLinkSchema>
export type ApplicationValue = z.infer<typeof applicationValueSchema>
export type WidgetLink = z.infer<typeof widgetLinkSchema>
/** Whether a widget link opens an application page rather than a dashboard. */
export function isApplicationLink(link: WidgetLink): link is ApplicationLink {
  return "application" in link
}
export type Drilldown = z.infer<typeof drilldownSchema>
export type DrilldownBinding = z.infer<typeof drilldownBindingSchema>
export type DataKind = "metrics" | "traces" | "records"

export function widgetKind(widget: Pick<Widget, "type" | "dataKind">): DataKind {
  return widget.type === "plugin"
    ? (widget.dataKind ?? "metrics")
    : widget.type === "traces"
      ? "traces"
      : "metrics"
}
/** The gateway's closed probe states for a shared provider, as its last check reported them. */
export type ProviderState = "OK" | "NotConfigured" | "NotAvailable" | "Error" | "Forbidden"
export interface Provider {
  /** Shared sources retain their canonical Observe identity in configuration only. */
  source?: "observability"
  transport?: "mcp"
  providerRef?: string
  id: string
  name: string
  managed?: boolean
  type: "prometheus" | "tempo" | "postgresql" | "mysql" | "uptime" | "pyroscope" | "opencost" | "loki" | "clickhouse" | "bigquery" | "snowflake" | "elasticsearch" | "mongodb" | "cloudwatch" | "redis" | "kafka" | "datadog" | "influxdb" | "jaeger" | "mock"
  capabilities: DataKind[]
  /** Shared providers only: the last probe's state. Informational; a query is never refused on it. */
  state?: ProviderState
  /** The finest metrics step the server dispatches for this provider, absent when the provider ignores step. Callers
   * plan steps at or above it, so the step is never raised silently. */
  minStepSeconds?: number
}
export interface QueryRequest {
  providerId: string
  query: string
  kind: DataKind
  start: number
  end: number
  step: number
  /** Fetch one trace's spans instead of searching trace summaries. */
  traceId?: string
  /** Authoring reference; the host resolves and removes this before transport. */
  queryRef?: DashboardQueryReference
}
export interface RecordColumn {
  key: string
  label?: string
  type: "string" | "number" | "boolean" | "timestamp"
  unit?: string
}
export interface RecordFrame {
  columns: RecordColumn[]
  rows: (string | number | boolean | null)[][]
  truncated?: boolean
}

const queryTimingSchema = z.number().finite().nonnegative().max(86_400_000)
const queryBoundsSchema = z.object({
  start: z.number().finite(),
  end: z.number().finite(),
  step: z.number().finite().nonnegative(),
})
const queryCountSchema = z.number().int().nonnegative().max(Number.MAX_SAFE_INTEGER)

/** An optional, bounded receipt. It is not part of a persisted dashboard. */
export const queryDiagnosticsSchema = z.object({
  version: z.literal(1),
  executionId: z.string().min(1).max(128).regex(/^[A-Za-z0-9_.-]+$/),
  outcome: z.enum(["success", "partial", "error", "cancelled", "timeout", "capacity"]),
  source: z.object({
    providerId: z.string().min(1).max(256).regex(/^[A-Za-z0-9_./-]+$/),
    providerType: z.string().min(1).max(64).regex(/^[A-Za-z0-9_-]+$/),
    transport: z.enum(["direct", "gateway"]),
  }),
  requested: queryBoundsSchema,
  effective: queryBoundsSchema.partial().extend({
    dispatched: z.boolean(),
    rangeApplied: z.boolean(),
    scope: z.enum(["provider", "gateway"]),
  }),
  phases: z.array(z.object({
    name: z.enum(["admission", "catalog", "cache", "upstream", "normalization", "provider"]),
    owner: z.enum(["insights", "provider"]),
    clock: z.enum(["server-monotonic", "unavailable"]),
    durationMs: queryTimingSchema.nullable(),
    relationship: z.enum(["exclusive", "nested"]),
    parent: z.literal("upstream").optional(),
  })).max(8),
  totalMs: queryTimingSchema,
  counts: z.object({
    series: queryCountSchema,
    points: queryCountSchema,
    traces: queryCountSchema,
    spans: queryCountSchema,
    rows: queryCountSchema,
  }).optional(),
  truncated: z.boolean(),
  truncationReason: z.enum(["row_limit", "partial", "provider_warning"]).optional().catch(undefined),
  // The gateway limit that refused a capacity outcome. Unknown names are dropped, not failed.
  limitScope: z.enum(["edge", "budget", "provider", "queue", "principal"]).optional().catch(undefined),
  /** How the server's result cache answered. Absent when the cache is disabled. A malformed cache object is dropped. */
  cache: z.object({
    status: z.enum(["hit", "joined", "miss", "bypass"]),
    sourceExecutionId: z.string().min(1).max(128).regex(/^[A-Za-z0-9_.-]+$/).optional(),
    ageMs: queryTimingSchema.optional(),
    reason: z.enum(["refresh", "unscoped", "live_edge", "uncacheable"]).optional().catch(undefined),
  }).optional().catch(undefined),
}).superRefine((receipt, context) => {
  if (!receipt.effective.dispatched && (receipt.effective.rangeApplied ||
    receipt.effective.start !== undefined || receipt.effective.end !== undefined || receipt.effective.step !== undefined)) {
    context.addIssue({ code: "custom", path: ["effective"], message: "An undispatched query has no applied bounds" })
  }
  if (receipt.cache && (receipt.cache.status === "hit" || receipt.cache.status === "joined")) {
    // A delivery from the cache made no provider request, so it has no dispatch and no upstream phase.
    if (receipt.effective.dispatched) {
      context.addIssue({ code: "custom", path: ["effective"], message: "A cached delivery made no provider request" })
    }
    if (receipt.phases.some(phase => phase.name === "upstream" || phase.name === "provider")) {
      context.addIssue({ code: "custom", path: ["phases"], message: "A cached delivery has no upstream phase" })
    }
  }
  const seen = new Set<string>()
  let exclusiveMs = 0
  receipt.phases.forEach((phase, index) => {
    const unknownProvider = phase.name === "provider" && phase.owner === "provider" &&
      phase.clock === "unavailable" && phase.durationMs === null &&
      phase.relationship === "nested" && phase.parent === "upstream"
    const measuredService = phase.name !== "provider" && phase.owner === "insights" &&
      phase.clock === "server-monotonic" && phase.durationMs !== null &&
      phase.relationship === "exclusive" && phase.parent === undefined
    if ((!unknownProvider && !measuredService) || seen.has(phase.name)) {
      context.addIssue({ code: "custom", path: ["phases", index], message: "Inconsistent timing ownership or duplicate phase" })
    }
    seen.add(phase.name)
    if (measuredService) exclusiveMs += phase.durationMs!
  })
  if (exclusiveMs - receipt.totalMs > Math.max(0.001, receipt.totalMs * 1e-9)) {
    context.addIssue({ code: "custom", path: ["totalMs"], message: "Exclusive phases exceed service elapsed time" })
  }
})
export type QueryDiagnostics = z.infer<typeof queryDiagnosticsSchema>

/** Strip unknown fields; a malformed optional receipt must not lose valid data. */
export function parseQueryDiagnostics(value: unknown): QueryDiagnostics | undefined {
  const parsed = queryDiagnosticsSchema.safeParse(value)
  return parsed.success ? parsed.data : undefined
}

export interface QueryResult {
  diagnostics?: QueryDiagnostics
  /** Shared evidence coverage and provenance metadata (#216). */
  coverage?: EvidenceCoverage
  /** When the server answered, in Unix seconds, from the response's Date header. The series store settles samples by it, so a wrong browser clock cannot settle a sample early. */
  serverTime?: number
  /** Set by the series store on a merged answer. `step` is in seconds; `settledUntil` is the newest settled grid sample in Unix milliseconds, absent when none is settled. */
  grid?: { step: number; settledUntil?: number }
  records?: RecordFrame
  truncated?: boolean
  /** Why the result is truncated. Absent from older backends; see truncation.ts. */
  truncation?: { reason: string; limit?: number; unit?: string }
  spans?: { spanId: string; parentSpanId?: string; kind?: string; service: string; operation: string; startTime: number; durationMs: number; status: string; attributes?: { key: string; value: string }[]; attributesOmitted?: number }[]
  series?: {
    /** Optional stable semantic identifier distinct from display name and labels (used for identity collisions). */
    id?: string
    name: string
    labels: Record<string, string>
    points: { timestamp: number; value: number | null }[]
  }[]
  traces?: {
    traceId: string
    service: string
    operation: string
    durationMs: number
    startTime: number
    status: string
  }[]
}
export type DocumentFormat = "json" | "yaml"

/** The YAML step of parseDashboard: YAML 1.2 core, unique keys, no merge keys, no aliases. The Go reader in internal/insights/ascode is held to it by the shared conformance fixture. */
export function parseYamlValue(source: string): unknown {
  const document = parseDocument(source, { uniqueKeys: true, merge: false })
  if (document.errors.length) throw new Error(document.errors[0].message)
  return document.toJS({ maxAliasCount: 0 })
}

export function parseDashboard(source: string, format: DocumentFormat): Dashboard {
  if (new TextEncoder().encode(source).byteLength > MAX_DOCUMENT_BYTES)
    throw new Error("Dashboard documents must be smaller than 256 KiB")
  const value: unknown = format === "json" ? JSON.parse(source) : parseYamlValue(source)
  const result = dashboardSchema.safeParse(value)
  if (!result.success)
    throw new Error(
      result.error.issues
        .map((issue) => `${issue.path.join(".") || "dashboard"}: ${issue.message}`)
        .join("\n"),
    )
  return result.data
}

export function serializeDashboard(dashboard: Dashboard, format: DocumentFormat) {
  return format === "json"
    ? JSON.stringify(dashboard, null, 2)
    : stringify(dashboard, { lineWidth: 0 })
}

export function newDashboard(): Dashboard {
  return {
    schemaVersion: 1,
    id: `dashboard-${crypto.randomUUID()}`,
    title: "Untitled dashboard",
    description: "",
    timeRange: "1h",
    refreshInterval: 0,
    widgets: [],
  }
}

/**
 * The default provider for a new widget or query. Order alone must not pick it: the gateway lists providers
 * by a hashed ID, so a synthetic provider can come first. A real provider beats a synthetic one, a real provider
 * whose last check was not OK ranks after a healthy real one, and a synthetic one is used only when nothing else
 * matches. Ties keep the listed order.
 */
export function preferredProvider(
  providers: Provider[],
  accept: (provider: Provider) => boolean,
): Provider | undefined {
  const rank = (provider: Provider) =>
    provider.type === "mock" ? 2 : provider.state && provider.state !== "OK" ? 1 : 0;
  let best: Provider | undefined;
  for (const provider of providers) {
    if (!accept(provider)) continue;
    if (!best || rank(provider) < rank(best)) best = provider;
  }
  return best;
}

/** The title a new widget of this type starts with. An author-renamed title never matches, so it is kept. */
export function defaultWidgetTitle(type: Widget["type"], pluginLabel?: string): string {
  return {
    timeseries: "Time series",
    bar: "Bar chart",
    stat: "Single value",
    table: "Metrics table",
    traces: "Trace explorer",
    heatmap: "Service heatmap",
    plugin: pluginLabel ?? "Plugin widget",
  }[type]
}

/** A starter query as newWidget reads it. The registry's StarterQuery type has the same shape. */
export interface StarterChoice {
  providerTypes: readonly string[]
  query: string
  default?: boolean
}

export function newWidget(
  type: Widget["type"],
  providers: Provider[],
  widgets: Widget[],
  plugin?: {
    id: string
    label: string
    dataKind: DataKind
    defaultOptions?: WidgetOptions
    defaultConfig?: Widget["config"]
  },
  starters?: readonly StarterChoice[],
): Widget {
  if (type === "plugin" && !plugin)
    throw new Error("Choose a registered plugin before adding its widget")
  const kind = type === "plugin" ? plugin!.dataKind : type === "traces" ? "traces" : "metrics"
  const provider = preferredProvider(providers, (p) => p.capabilities.includes(kind))
  // The default starter for the chosen provider's type. Without one, the widget keeps the built-in query.
  const starter = provider ? starters?.find((entry) => entry.default && entry.providerTypes.includes(provider.type)) : undefined
  return {
    id: `widget-${crypto.randomUUID()}`,
    title: defaultWidgetTitle(type, plugin?.label),
    type,
    providerId: provider?.id ?? "unconfigured",
    query: starter?.query ?? (kind === "traces" ? "{}" : "up"),
    unit: "",
    ...(type === "stat" ? { options: { sparklinePlacement: "side" as const } } : {}),
    ...(type === "heatmap"
      ? {
          options: {
            thresholds: [
              { value: 0, status: "critical", label: "Unhealthy" },
              { value: 1, status: "ok", label: "Healthy" },
            ],
            showLegend: true,
            showTooltip: true,
          },
        }
      : {}),
    ...(type === "plugin"
      ? {
          pluginId: plugin!.id,
          dataKind: plugin!.dataKind,
          options: plugin!.defaultOptions,
          ...(plugin!.defaultConfig ? { config: structuredClone(plugin!.defaultConfig) } : {}),
        }
      : {}),
    layout: {
      x: 0,
      y: Math.min(1000, Math.max(0, ...widgets.map((w) => w.layout.y + w.layout.h))),
      w: type === "stat" ? 3 : 6,
      h: type === "stat" ? 2 : 4,
    },
  }
}
