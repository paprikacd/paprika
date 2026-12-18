import type {
  TriggerSchemaField,
  TriggerSchemaRuntimeValues,
  TriggerSchemaType,
} from "@/gen/paprika/stream/v1/stream_pb"

export type CustomFieldValueType = "string" | "int" | "double" | "bool" | "map" | "list"

export type BuilderOperator =
  | "=="
  | "!="
  | "contains"
  | "startsWith"
  | "endsWith"
  | "matches"
  | ">="
  | ">"
  | "<="
  | "<"
  | "in"
  | "is_true"
  | "is_false"
  | "has_key"
  | "map_eq"
  | "map_contains"
  | "list_non_empty"
  | "list_size_gte"
  | "list_contains"

export type BuilderLogic = "and" | "or"

export interface BuilderCondition {
  id: string
  fieldExpr: string
  operator: BuilderOperator
  value: string
  mapKey?: string
  customValueType?: CustomFieldValueType
}

export interface BuilderState {
  targetTypeId: string
  customKind?: string
  customApiVersion?: string
  logic: BuilderLogic
  conditions: BuilderCondition[]
}

export interface OperatorOption {
  value: BuilderOperator
  label: string
  needsValue: boolean
  needsMapKey?: boolean
}

export interface CELCompletionItem {
  label: string
  insertText: string
  detail: string
  description?: string
  kind: "field" | "value" | "operator" | "function" | "type"
  cursorOffsetBack?: number
}

export interface CELCompletionResult {
  replaceStart: number
  replaceEnd: number
  items: CELCompletionItem[]
}

const STRING_OPERATORS: readonly OperatorOption[] = [
  { value: "==", label: "equals (==)", needsValue: true },
  { value: "!=", label: "not equals (!=)", needsValue: true },
  { value: "contains", label: "contains", needsValue: true },
  { value: "startsWith", label: "starts with", needsValue: true },
  { value: "endsWith", label: "ends with", needsValue: true },
  { value: "matches", label: "matches regex", needsValue: true },
  { value: "in", label: "in list (a, b)", needsValue: true },
]

const NUMERIC_OPERATORS: readonly OperatorOption[] = [
  { value: ">=", label: "at least (>=)", needsValue: true },
  { value: ">", label: "greater than (>)", needsValue: true },
  { value: "<=", label: "at most (<=)", needsValue: true },
  { value: "<", label: "less than (<)", needsValue: true },
  { value: "==", label: "equals (==)", needsValue: true },
  { value: "!=", label: "not equals (!=)", needsValue: true },
  { value: "in", label: "in list (a, b)", needsValue: true },
]

const BOOL_OPERATORS: readonly OperatorOption[] = [
  { value: "is_true", label: "is true", needsValue: false },
  { value: "is_false", label: "is false", needsValue: false },
]

const MAP_OPERATORS: readonly OperatorOption[] = [
  { value: "map_eq", label: "key equals value", needsValue: true, needsMapKey: true },
  { value: "map_contains", label: "key value contains", needsValue: true, needsMapKey: true },
  { value: "has_key", label: "has key", needsValue: false, needsMapKey: true },
]

const LIST_OPERATORS: readonly OperatorOption[] = [
  { value: "list_non_empty", label: "is not empty", needsValue: false },
  { value: "list_size_gte", label: "item count >=", needsValue: true },
  { value: "list_contains", label: "contains value", needsValue: true },
]

export function operatorsForFieldType(valueType?: string): readonly OperatorOption[] {
  switch (valueType) {
    case "int":
    case "double":
      return NUMERIC_OPERATORS
    case "bool":
      return BOOL_OPERATORS
    case "map":
      return MAP_OPERATORS
    case "list":
      return LIST_OPERATORS
    default:
      return STRING_OPERATORS
  }
}

export function defaultOperatorForField(
  field?: Pick<TriggerSchemaField, "valueType" | "celExpr">,
): BuilderOperator {
  switch (field?.valueType) {
    case "int":
    case "double":
      return ">="
    case "bool":
      return "is_true"
    case "map":
      return "map_eq"
    case "list":
      return "list_non_empty"
    default:
      if (field?.celExpr === "summary" || field?.celExpr === "body") {
        return "contains"
      }
      return "=="
  }
}

export function escapeCELString(value: string): string {
  return value.replaceAll("\\", "\\\\").replaceAll('"', '\\"')
}

export function isDynamicObjectPath(expr: string): boolean {
  return (
    expr.startsWith("status.") ||
    expr.startsWith("spec.") ||
    expr.startsWith("object.") ||
    expr.startsWith("metadata.")
  )
}

const CEL_RESERVED_IDENTIFIERS = new Set([
  "as",
  "break",
  "const",
  "continue",
  "else",
  "false",
  "for",
  "function",
  "if",
  "import",
  "in",
  "let",
  "loop",
  "namespace",
  "null",
  "package",
  "return",
  "true",
  "var",
  "void",
  "while",
])

function isSafeCELIdentifier(seg: string): boolean {
  return /^[A-Za-z_][A-Za-z0-9_]*$/.test(seg) && !CEL_RESERVED_IDENTIFIERS.has(seg)
}

export function buildSafeAccessAndGuards(
  rawExpr: string,
  requiresHas: boolean,
): { accessExpr: string; guards: string[] } {
  const segments = rawExpr.split(".").filter(Boolean)
  if (segments.length === 0) return { accessExpr: rawExpr, guards: [] }
  if (segments.length === 1) return { accessExpr: segments[0], guards: [] }

  let acc = segments[0]
  const guards: string[] = []
  for (let i = 1; i < segments.length; i++) {
    const seg = segments[i]
    if (isSafeCELIdentifier(seg)) {
      const next = `${acc}.${seg}`
      if (requiresHas) guards.push(`has(${next})`)
      acc = next
    } else {
      const quoted = `"${escapeCELString(seg)}"`
      if (requiresHas) guards.push(`${quoted} in ${acc}`)
      acc = `${acc}[${quoted}]`
    }
  }
  return { accessExpr: acc, guards }
}

function formatNumericLiteral(raw: string, valueType: string): string {
  const trimmed = raw.trim()
  const num = Number(trimmed)
  if (!Number.isFinite(num)) {
    return valueType === "double" ? "0.0" : "0"
  }
  if (valueType === "double") {
    return Number.isInteger(num) ? `${num}.0` : String(num)
  }
  return String(Math.trunc(num))
}

function formatScalarPredicate(
  rawExpr: string,
  operator: BuilderOperator,
  value: string,
  mapKey: string | undefined,
  valType: string,
  requiresHas: boolean,
): string | null {
  const { accessExpr: expr, guards } = buildSafeAccessAndGuards(rawExpr, requiresHas)
  let core: string | null = null

  switch (operator) {
    case "is_true":
      core = `${expr} == true`
      break
    case "is_false":
      core = `${expr} == false`
      break
    case "list_non_empty":
      core = `size(${expr}) > 0`
      break
    case "list_size_gte": {
      const n = formatNumericLiteral(value || "1", "int")
      core = `size(${expr}) >= ${n}`
      break
    }
    case "list_contains": {
      const v = value.trim()
      if (!v) return null
      core = `"${escapeCELString(v)}" in ${expr}`
      break
    }
    case "has_key": {
      const k = (mapKey ?? value).trim()
      if (!k) return null
      core = `"${escapeCELString(k)}" in ${expr}`
      break
    }
    case "map_eq": {
      const k = (mapKey ?? "").trim()
      const v = value.trim()
      if (!k || !v) return null
      core = `"${escapeCELString(k)}" in ${expr} && ${expr}["${escapeCELString(k)}"] == "${escapeCELString(v)}"`
      break
    }
    case "map_contains": {
      const k = (mapKey ?? "").trim()
      const v = value.trim()
      if (!k || !v) return null
      core = `"${escapeCELString(k)}" in ${expr} && ${expr}["${escapeCELString(k)}"].contains("${escapeCELString(v)}")`
      break
    }
    case "contains":
    case "startsWith":
    case "endsWith":
    case "matches": {
      const v = value.trim()
      if (!v) return null
      core = `${expr}.${operator}("${escapeCELString(v)}")`
      break
    }
    case "in": {
      const items = value
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean)
      if (items.length === 0) return null
      const formatted = items.map((item) =>
        valType === "int" || valType === "double"
          ? formatNumericLiteral(item, valType)
          : `"${escapeCELString(item)}"`,
      )
      core = `${expr} in [${formatted.join(", ")}]`
      break
    }
    case "==":
    case "!=":
    case ">=":
    case ">":
    case "<=":
    case "<": {
      const v = value.trim()
      if (!v) return null
      if (valType === "int" || valType === "double") {
        core = `${expr} ${operator} ${formatNumericLiteral(v, valType)}`
      } else if (valType === "bool") {
        core = `${expr} ${operator} ${v.toLowerCase() === "false" ? "false" : "true"}`
      } else {
        core = `${expr} ${operator} "${escapeCELString(v)}"`
      }
      break
    }
  }

  if (!core) return null
  if (guards.length === 0) return core
  return `${guards.join(" && ")} && ${core}`
}

export function splitArrayFieldPath(expr: string): { arrayPath: string; itemFieldPath: string } | null {
  const idx = expr.indexOf("[].")
  if (idx <= 0) return null
  return {
    arrayPath: expr.slice(0, idx),
    itemFieldPath: expr.slice(idx + 3),
  }
}

export function targetPredicateForState(
  state: Pick<BuilderState, "targetTypeId" | "customKind" | "customApiVersion">,
  types: readonly TriggerSchemaType[],
): string | null {
  if (state.targetTypeId === "custom:crd") {
    const kind = (state.customKind ?? "").trim()
    const apiVer = (state.customApiVersion ?? "").trim()
    const parts: string[] = []
    if (kind) parts.push(`kind == "${escapeCELString(kind)}"`)
    if (apiVer) parts.push(`api_version == "${escapeCELString(apiVer)}"`)
    return parts.length > 0 ? parts.join(" && ") : null
  }
  const type = types.find((t) => t.id === state.targetTypeId)
  if (!type || type.id === "signal:any") return null
  if (type.category === "stream_signal") {
    return type.signalHint ? `signal == "${escapeCELString(type.signalHint)}"` : null
  }
  if (type.kind === "Event" && type.category === "k8s_builtin") {
    return 'signal == "k8s_event"'
  }
  if (type.kind) {
    return `kind == "${escapeCELString(type.kind)}"`
  }
  return null
}

export function buildCELExpression(
  state: BuilderState,
  types: readonly TriggerSchemaType[],
): string {
  const targetType = types.find((t) => t.id === state.targetTypeId)
  const fieldsByExpr = new Map<string, TriggerSchemaField>()
  for (const f of targetType?.fields ?? []) {
    fieldsByExpr.set(f.celExpr, f)
  }

  const targetClause = targetPredicateForState(state, types)
  const clauses: string[] = []

  // When combining conditions with AND, group multiple conditions targeting
  // items of the SAME CRD array (e.g. `status.conditions[].type == "Ready"` +
  // `status.conditions[].status == "False"`) into ONE `.exists(item, ...)` so
  // both criteria match the same array element!
  const groupedArrayPredicates = new Map<string, string[]>()
  const arrayOrder: string[] = []

  for (const cond of state.conditions) {
    const expr = cond.fieldExpr.trim()
    if (!expr) continue
    const schemaField = fieldsByExpr.get(expr)
    const valType = schemaField?.valueType ?? cond.customValueType ?? "string"
    const arrParts = splitArrayFieldPath(expr)

    if (arrParts) {
      const itemExpr = `item.${arrParts.itemFieldPath}`
      const inner = formatScalarPredicate(
        itemExpr,
        cond.operator,
        cond.value,
        cond.mapKey,
        valType,
        true,
      )
      if (!inner) continue
      if (state.logic === "and") {
        if (!groupedArrayPredicates.has(arrParts.arrayPath)) {
          groupedArrayPredicates.set(arrParts.arrayPath, [])
          arrayOrder.push(arrParts.arrayPath)
        }
        groupedArrayPredicates.get(arrParts.arrayPath)!.push(inner)
      } else {
        const arrAccess = buildSafeAccessAndGuards(arrParts.arrayPath, true)
        const prefix = arrAccess.guards.length > 0 ? `${arrAccess.guards.join(" && ")} && ` : ""
        clauses.push(`${prefix}${arrAccess.accessExpr}.exists(item, ${inner})`)
      }
      continue
    }

    const requiresHas = schemaField ? schemaField.requiresHasCheck : isDynamicObjectPath(expr)
    const built = formatScalarPredicate(
      expr,
      cond.operator,
      cond.value,
      cond.mapKey,
      valType,
      requiresHas,
    )
    if (built) clauses.push(built)
  }

  for (const arrayPath of arrayOrder) {
    const inners = groupedArrayPredicates.get(arrayPath) ?? []
    if (inners.length === 0) continue
    const arrAccess = buildSafeAccessAndGuards(arrayPath, true)
    const prefix = arrAccess.guards.length > 0 ? `${arrAccess.guards.join(" && ")} && ` : ""
    clauses.push(`${prefix}${arrAccess.accessExpr}.exists(item, ${inners.join(" && ")})`)
  }

  if (clauses.length === 0) {
    return targetClause ?? ""
  }
  const joiner = state.logic === "or" ? " || " : " && "
  const joined = clauses.join(joiner)
  if (!targetClause) {
    return joined
  }
  if (state.logic === "or" && clauses.length > 1) {
    return `${targetClause} && (${joined})`
  }
  return `${targetClause} && ${joined}`
}

export function suggestMapKeysForField(
  fieldExpr: string,
  runtimeValues?: TriggerSchemaRuntimeValues | null,
): string[] {
  if (!runtimeValues) return []
  if (fieldExpr === "annotations" || fieldExpr.endsWith(".annotations")) {
    return [...runtimeValues.annotationKeys]
  }
  if (fieldExpr === "labels" || fieldExpr.endsWith(".labels")) {
    return [...runtimeValues.labelKeys]
  }
  return []
}

export function suggestValuesForField(
  field: TriggerSchemaField | undefined,
  runtimeValues?: TriggerSchemaRuntimeValues | null,
  allTypes?: readonly TriggerSchemaType[],
): string[] {
  const ordered = new Set<string>()
  const addAll = (vals?: readonly string[]) => {
    for (const v of vals ?? []) {
      if (v) ordered.add(v)
    }
  }

  addAll(field?.enumValues)
  addAll(field?.exampleValues)

  const expr = field?.celExpr ?? ""
  if (runtimeValues) {
    if (expr === "ns" || expr === "record.namespace" || expr === "metadata.namespace") {
      addAll(runtimeValues.namespaces)
    } else if (expr === "app" || expr === "application") {
      addAll(runtimeValues.applications)
    } else if (expr === "cluster") {
      addAll(runtimeValues.clusters)
    } else if (expr === "metric.name") {
      addAll(runtimeValues.metricNames)
    } else if (expr === "reason") {
      addAll(runtimeValues.reasons)
    } else if (expr === "source") {
      addAll(runtimeValues.sources)
    } else if (expr === "kind") {
      addAll(runtimeValues.kinds)
      for (const t of allTypes ?? []) {
        if (t.category !== "stream_signal" && t.kind) ordered.add(t.kind)
      }
    } else if (expr === "labels" || expr.endsWith(".labels")) {
      addAll(runtimeValues.labelKeys)
    } else if (expr === "annotations" || expr.endsWith(".annotations")) {
      addAll(runtimeValues.annotationKeys)
    }
  }
  return [...ordered]
}

export function buildInsertSnippetForField(field: TriggerSchemaField): {
  text: string
  cursorOffsetBack?: number
} {
  const arr = splitArrayFieldPath(field.celExpr)
  if (arr) {
    const arrAccess = buildSafeAccessAndGuards(arr.arrayPath, true)
    const itemAccess = buildSafeAccessAndGuards(`item.${arr.itemFieldPath}`, true)
    const prefix = arrAccess.guards.length > 0 ? `${arrAccess.guards.join(" && ")} && ` : ""
    const innerPrefix = itemAccess.guards.length > 0 ? `${itemAccess.guards.join(" && ")} && ` : ""
    if (field.valueType === "int" || field.valueType === "double") {
      return { text: `${prefix}${arrAccess.accessExpr}.exists(item, ${innerPrefix}${itemAccess.accessExpr} >= 0)` }
    }
    if (field.valueType === "bool") {
      return { text: `${prefix}${arrAccess.accessExpr}.exists(item, ${innerPrefix}${itemAccess.accessExpr} == true)` }
    }
    return {
      text: `${prefix}${arrAccess.accessExpr}.exists(item, ${innerPrefix}${itemAccess.accessExpr} == "")`,
      cursorOffsetBack: 2,
    }
  }
  if (field.valueType === "map") {
    const mapAccess = buildSafeAccessAndGuards(field.celExpr, field.requiresHasCheck)
    const prefix = mapAccess.guards.length > 0 ? `${mapAccess.guards.join(" && ")} && ` : ""
    return {
      text: `${prefix}"" in ${mapAccess.accessExpr} && ${mapAccess.accessExpr}[""] == ""`,
      cursorOffsetBack: 2,
    }
  }
  const safe = buildSafeAccessAndGuards(field.celExpr, field.requiresHasCheck)
  if (safe.guards.length > 0) {
    return { text: `${safe.guards.join(" && ")} && ${safe.accessExpr}` }
  }
  return { text: safe.accessExpr }
}

const STRING_METHODS: readonly CELCompletionItem[] = [
  { label: "contains(substr)", insertText: 'contains("")', detail: "bool", description: "Substring match", kind: "function", cursorOffsetBack: 2 },
  { label: "startsWith(prefix)", insertText: 'startsWith("")', detail: "bool", description: "Prefix match", kind: "function", cursorOffsetBack: 2 },
  { label: "endsWith(suffix)", insertText: 'endsWith("")', detail: "bool", description: "Suffix match", kind: "function", cursorOffsetBack: 2 },
  { label: "lowerAscii()", insertText: "lowerAscii()", detail: "string", description: "Lowercase ASCII copy", kind: "function" },
  { label: "matches(regex)", insertText: 'matches("")', detail: "bool", description: "RE2 regex match", kind: "function", cursorOffsetBack: 2 },
]

const ROOT_KEYWORDS: readonly CELCompletionItem[] = [
  { label: "has(path)", insertText: "has()", detail: "macro", description: "Check if optional CRD/status/spec/custom field exists", kind: "function", cursorOffsetBack: 1 },
  { label: "status.", insertText: "status.", detail: "map", description: "Kubernetes resource / CRD status fields", kind: "field" },
  { label: "spec.", insertText: "spec.", detail: "map", description: "Kubernetes resource / CRD spec fields", kind: "field" },
  { label: "metadata.", insertText: "metadata.", detail: "map", description: "Kubernetes ObjectMeta (name, namespace, labels, annotations)", kind: "field" },
  { label: "object.", insertText: "object.", detail: "map", description: "Full sanitized Kubernetes / CRD object", kind: "field" },
  { label: "annotations[key]", insertText: 'annotations[""]', detail: "map<string,string>", description: "Kubernetes object annotations map", kind: "field", cursorOffsetBack: 2 },
  { label: "labels[key]", insertText: 'labels[""]', detail: "map<string,string>", description: "Record labels map lookup", kind: "field", cursorOffsetBack: 2 },
  { label: "metric.", insertText: "metric.", detail: "map", description: "Prometheus metric sample (name, value, baseline, z_score)", kind: "field" },
]

const MAX_GLOBAL_AUTOCOMPLETE_FIELDS = 200

function collectCandidateFields(
  selectedType: TriggerSchemaType | undefined,
  allTypes: readonly TriggerSchemaType[],
): { field: TriggerSchemaField; owner?: string }[] {
  const seen = new Map<string, { field: TriggerSchemaField; owner?: string }>()
  if (selectedType) {
    for (const f of selectedType.fields) {
      seen.set(f.celExpr, { field: f, owner: selectedType.kind })
    }
  }
  const anySignal = allTypes.find((t) => t.id === "signal:any")
  for (const f of anySignal?.fields ?? []) {
    if (!seen.has(f.celExpr)) {
      seen.set(f.celExpr, { field: f })
    }
  }
  // When a specific Kind/CRD/Signal is selected, keep autocomplete focused on its
  // fields + core signal:any variables instead of scanning 14,500+ fields across all
  // cluster types on every keystroke.
  if (selectedType && selectedType.id !== "signal:any") {
    return [...seen.values()]
  }
  let extra = 0
  for (const t of allTypes) {
    if (t.id === selectedType?.id || t.id === "signal:any") continue
    for (const f of t.fields) {
      if (!seen.has(f.celExpr)) {
        seen.set(f.celExpr, { field: f, owner: t.kind })
        extra++
        if (extra >= MAX_GLOBAL_AUTOCOMPLETE_FIELDS) {
          return [...seen.values()]
        }
      }
    }
  }
  return [...seen.values()]
}

export function getCELCompletions(
  expression: string,
  cursorPos: number,
  selectedType: TriggerSchemaType | undefined,
  allTypes: readonly TriggerSchemaType[],
  runtimeValues?: TriggerSchemaRuntimeValues | null,
): CELCompletionResult {
  const before = expression.slice(0, Math.max(0, Math.min(cursorPos, expression.length)))
  const candidates = collectCandidateFields(selectedType, allTypes)

  // 1a. Inside `annotations["` or `metadata.annotations["`
  const annKeyMatch = /annotations\["([A-Za-z0-9_./-]*)$/.exec(before)
  if (annKeyMatch) {
    const prefix = annKeyMatch[1]
    const replaceStart = before.length - prefix.length
    const items: CELCompletionItem[] = (runtimeValues?.annotationKeys ?? [])
      .filter((k) => k.toLowerCase().includes(prefix.toLowerCase()))
      .slice(0, 14)
      .map((k) => ({
        label: k,
        insertText: k,
        detail: "annotation key",
        description: "Observed Kubernetes object annotation key",
        kind: "value",
      }))
    return { replaceStart, replaceEnd: cursorPos, items }
  }

  // 1b. Inside `labels["` or `metadata.labels["`
  const labelKeyMatch = /labels\["([A-Za-z0-9_./-]*)$/.exec(before)
  if (labelKeyMatch) {
    const prefix = labelKeyMatch[1]
    const replaceStart = before.length - prefix.length
    const items: CELCompletionItem[] = (runtimeValues?.labelKeys ?? [])
      .filter((k) => k.toLowerCase().includes(prefix.toLowerCase()))
      .slice(0, 14)
      .map((k) => ({
        label: k,
        insertText: k,
        detail: "label key",
        description: "Observed label key in cluster stream",
        kind: "value",
      }))
    return { replaceStart, replaceEnd: cursorPos, items }
  }

  // 1c. Inside a double-quoted value after `field == "` (including inside `.exists(item, item.type == "`)
  const valueMatch = /([A-Za-z_][A-Za-z0-9_.]*)\s*(?:==|!=)\s*"([^"]*)$/.exec(before)
  if (valueMatch) {
    const lhs = valueMatch[1]
    const prefix = valueMatch[2]
    const replaceStart = before.length - prefix.length
    const resolvedField = resolveLHSFieldForCompletion(before, lhs, candidates)
    const values = suggestValuesForField(
      resolvedField ??
        ({ celExpr: lhs, path: lhs, valueType: "string", enumValues: [], exampleValues: [] } as unknown as TriggerSchemaField),
      runtimeValues,
      allTypes,
    )
    const items: CELCompletionItem[] = values
      .filter((v) => v.toLowerCase().includes(prefix.toLowerCase()))
      .slice(0, 14)
      .map((v) => ({
        label: `"${v}"`,
        insertText: v,
        detail: resolvedField?.enumValues?.includes(v) ? "CRD enum" : "live value",
        description: `Value for ${lhs}`,
        kind: "value",
      }))
    return { replaceStart, replaceEnd: cursorPos, items }
  }

  // 2. Inside `.exists(varName, varName.` or `.all(varName, varName.` -> autocomplete array item fields!
  const existsItemMatch = /([A-Za-z_][A-Za-z0-9_.]*)\.(?:exists|all|filter)\(\s*([A-Za-z_][A-Za-z0-9_]*)\s*,[^)]*\b([A-Za-z_][A-Za-z0-9_]*)\.([A-Za-z0-9_]*)$/.exec(
    before,
  )
  if (existsItemMatch && existsItemMatch[2] === existsItemMatch[3]) {
    const arrayPath = existsItemMatch[1]
    const propPrefix = existsItemMatch[4]
    const replaceStart = before.length - propPrefix.length
    const prefixKey = `${arrayPath}[].`
    const items: CELCompletionItem[] = []
    for (const { field, owner } of candidates) {
      if (!field.celExpr.startsWith(prefixKey)) continue
      const sub = field.celExpr.slice(prefixKey.length)
      if (!sub.toLowerCase().startsWith(propPrefix.toLowerCase())) continue
      items.push({
        label: `${existsItemMatch[2]}.${sub}`,
        insertText: sub,
        detail: owner ? `${field.valueType} · ${owner}` : field.valueType,
        description: field.description,
        kind: "field",
      })
    }
    if (items.length > 0) {
      return { replaceStart, replaceEnd: cursorPos, items: items.slice(0, 14) }
    }
  }

  // 3. Dot-path completion (`status.`, `spec.str`, `status.conditions.`, `metric.v`, `summary.con`)
  const dotMatch = /([A-Za-z_][A-Za-z0-9_.]*)\.([A-Za-z0-9_]*)$/.exec(before)
  if (dotMatch) {
    const base = dotMatch[1]
    const propPrefix = dotMatch[2]
    const fullPrefix = `${base}.${propPrefix}`
    const replaceStart = before.length - propPrefix.length
    const items: CELCompletionItem[] = []
    const added = new Set<string>()

    // If base is a list field (e.g. `status.conditions.`), suggest `.exists(item, ...)` using its item subfields!
    const baseField = candidates.find((c) => c.field.celExpr === base)?.field
    if (baseField?.valueType === "list") {
      const itemSubfields = candidates
        .filter((c) => c.field.celExpr.startsWith(`${base}[].`))
        .map((c) => c.field.celExpr.slice(base.length + 3))
      const firstSub = itemSubfields[0]
      const existsSnippet = firstSub
        ? `exists(item, has(item.${firstSub}) && item.${firstSub} == "")`
        : 'exists(item, item == "")'
      const listHelpers: CELCompletionItem[] = [
        {
          label: `exists(item, …)`,
          insertText: existsSnippet,
          detail: "bool · array macro",
          description: firstSub ? `Match any element (fields: ${itemSubfields.slice(0, 4).join(", ")})` : "Match any array element",
          kind: "function",
          cursorOffsetBack: 2,
        },
        {
          label: `all(item, …)`,
          insertText: firstSub ? `all(item, has(item.${firstSub}) && item.${firstSub} == "")` : 'all(item, item == "")',
          detail: "bool · array macro",
          description: "Require every element in the array to match",
          kind: "function",
          cursorOffsetBack: 2,
        },
      ]
      for (const h of listHelpers) {
        if (h.label.toLowerCase().startsWith(propPrefix.toLowerCase())) {
          items.push(h)
        }
      }
    }

    for (const { field, owner } of candidates) {
      if (!field.celExpr.startsWith(`${base}.`) || field.celExpr.includes("[].")) continue
      const remainder = field.celExpr.slice(base.length + 1)
      if (!remainder.toLowerCase().startsWith(propPrefix.toLowerCase())) continue
      if (added.has(remainder)) continue
      added.add(remainder)
      items.push({
        label: field.celExpr,
        insertText: remainder,
        detail: owner ? `${field.valueType} · ${owner}` : field.valueType,
        description: field.description,
        kind: "field",
      })
    }

    if (!baseField || baseField.valueType === "string") {
      for (const method of STRING_METHODS) {
        if (method.label.toLowerCase().startsWith(propPrefix.toLowerCase())) {
          items.push(method)
        }
      }
    }

    if (items.length === 0) {
      for (const { field, owner } of candidates) {
        if (field.celExpr.includes("[].")) continue
        if (field.celExpr.toLowerCase().includes(fullPrefix.toLowerCase())) {
          items.push({
            label: field.celExpr,
            insertText: field.celExpr.slice(base.length + 1),
            detail: owner ? `${field.valueType} · ${owner}` : field.valueType,
            description: field.description,
            kind: "field",
          })
        }
      }
    }

    return { replaceStart, replaceEnd: cursorPos, items: items.slice(0, 14) }
  }

  // 4. Top-level identifier prefix completion
  const wordMatch = /([A-Za-z_][A-Za-z0-9_]*)$/.exec(before)
  const prefix = wordMatch ? wordMatch[1] : ""
  const replaceStart = before.length - prefix.length
  const lower = prefix.toLowerCase()

  const items: CELCompletionItem[] = []
  const seenLabels = new Set<string>()
  const pushUnique = (item: CELCompletionItem) => {
    if (seenLabels.has(item.label)) return
    seenLabels.add(item.label)
    items.push(item)
  }

  if (selectedType) {
    for (const f of selectedType.fields) {
      if (f.celExpr.includes("[].")) continue
      if (!lower || f.celExpr.toLowerCase().includes(lower) || f.path.toLowerCase().includes(lower)) {
        pushUnique({
          label: f.celExpr,
          insertText: f.celExpr,
          detail: `${f.valueType} · ${selectedType.kind}`,
          description: f.description,
          kind: "field",
        })
      }
    }
  }

  for (const kw of ROOT_KEYWORDS) {
    if (!lower || kw.label.toLowerCase().startsWith(lower)) {
      pushUnique(kw)
    }
  }

  for (const { field, owner } of candidates) {
    if (field.celExpr.includes("[].")) continue
    if (!lower || field.celExpr.toLowerCase().includes(lower)) {
      pushUnique({
        label: field.celExpr,
        insertText: field.celExpr,
        detail: owner ? `${field.valueType} · ${owner}` : field.valueType,
        description: field.description,
        kind: "field",
      })
    }
    if (items.length >= 16) break
  }

  return { replaceStart, replaceEnd: cursorPos, items: items.slice(0, 14) }
}

function resolveLHSFieldForCompletion(
  before: string,
  lhs: string,
  candidates: readonly { field: TriggerSchemaField; owner?: string }[],
): TriggerSchemaField | undefined {
  const direct = candidates.find((c) => c.field.celExpr === lhs)?.field
  if (direct) return direct
  // Resolve `item.type` inside `status.conditions.exists(item, item.type == "`
  const dotIdx = lhs.indexOf(".")
  if (dotIdx > 0) {
    const varName = lhs.slice(0, dotIdx)
    const subPath = lhs.slice(dotIdx + 1)
    const macroRe = new RegExp(`([A-Za-z_][A-Za-z0-9_.]*)\\.(?:exists|all|filter)\\(\\s*${varName}\\s*,`)
    const m = macroRe.exec(before)
    if (m) {
      const arrayItemExpr = `${m[1]}[].${subPath}`
      return candidates.find((c) => c.field.celExpr === arrayItemExpr)?.field
    }
  }
  return undefined
}
