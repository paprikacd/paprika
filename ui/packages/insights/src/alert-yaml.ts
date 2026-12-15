import { parseAllDocuments, stringify } from "yaml"
import {
  ALERT_ICON_NAMES,
  validateAlertRuleDraft,
  type AlertChannel,
  type AlertGroupingConfig,
  type AlertIconName,
  type AlertOperator,
  type AlertRule,
  type AlertSeverity,
  type AlertVisualConfig,
} from "./alerting"
import {
  formatApplicationRef,
  parseApplicationRef,
  type ApplicationRef,
} from "./application-unification"

export const ALERT_YAML_API_VERSION = "insights.paprika.io/v1alpha1"

const VALID_OPERATORS = new Set<AlertOperator>([">", ">=", "<", "<="])
const VALID_SEVERITIES = new Set<AlertSeverity>(["info", "warning", "critical"])
const VALID_CHANNELS = new Set<AlertChannel>(["slack", "pagerduty", "webhook", "email"])
const VALID_ICONS = new Set<string>(ALERT_ICON_NAMES)

export interface AlertYamlManifest {
  apiVersion: string
  kind: "AlertRule"
  metadata: {
    id: string
    name: string
    description?: string
    owner?: string
    tags?: string[]
    labels?: Record<string, string>
  }
  spec: {
    enabled: boolean
    severity: AlertSeverity
    providerId: string
    kind: "metrics" | "records"
    query: string
    visual?: AlertVisualConfig
    condition: {
      operator: AlertOperator
      threshold: number
      unit?: string
      forMinutes: number
    }
    grouping?: AlertGroupingConfig
    runbook?: {
      url?: string
      steps?: string[]
    }
    channels: AlertChannel[]
    emitChartEvents: boolean
    links?: {
      application?: string
      dashboard?: string
      panel?: string
    }
  }
}

export interface AlertYamlParseSuccess {
  ok: true
  rules: AlertRule[]
}

export interface AlertYamlParseFailure {
  ok: false
  errors: string[]
}

export type AlertYamlParseResult = AlertYamlParseSuccess | AlertYamlParseFailure

function cleanVisual(visual?: AlertVisualConfig): AlertVisualConfig | undefined {
  if (!visual) return undefined
  const out: AlertVisualConfig = {}
  if (visual.emoji?.trim()) out.emoji = visual.emoji.trim()
  if (visual.icon && VALID_ICONS.has(visual.icon)) out.icon = visual.icon
  if (visual.imageUrl?.trim()) out.imageUrl = visual.imageUrl.trim()
  return Object.keys(out).length > 0 ? out : undefined
}

function cleanTags(tags?: readonly string[]): string[] | undefined {
  if (!tags || tags.length === 0) return undefined
  const unique = Array.from(
    new Set(tags.map((t) => t.trim().toLowerCase()).filter((t) => t.length > 0)),
  )
  return unique.length > 0 ? unique : undefined
}

export function alertRuleToManifest(rule: AlertRule): AlertYamlManifest {
  const links: NonNullable<AlertYamlManifest["spec"]["links"]> = {}
  if (rule.application) {
    links.application = formatApplicationRef(rule.application)
  }
  if (rule.dashboardId) {
    links.dashboard = rule.dashboardId
  }
  if (rule.dashboardPanelId) {
    links.panel = rule.dashboardPanelId
  }

  const visual = cleanVisual(rule.visual)
  const tags = cleanTags(rule.tags)
  const runbook =
    rule.runbookUrl || (rule.runbookSteps && rule.runbookSteps.length > 0)
      ? {
          ...(rule.runbookUrl ? { url: rule.runbookUrl } : {}),
          ...(rule.runbookSteps && rule.runbookSteps.length > 0 ? { steps: rule.runbookSteps } : {}),
        }
      : undefined
  const grouping =
    rule.grouping && rule.grouping.groupBy.length > 0
      ? {
          groupBy: rule.grouping.groupBy,
          ...(rule.grouping.groupWaitSeconds !== undefined
            ? { groupWaitSeconds: rule.grouping.groupWaitSeconds }
            : {}),
          ...(rule.grouping.repeatIntervalMinutes !== undefined
            ? { repeatIntervalMinutes: rule.grouping.repeatIntervalMinutes }
            : {}),
          ...(rule.grouping.deduplicate !== undefined
            ? { deduplicate: rule.grouping.deduplicate }
            : {}),
        }
      : undefined

  return {
    apiVersion: ALERT_YAML_API_VERSION,
    kind: "AlertRule",
    metadata: {
      id: rule.id,
      name: rule.name,
      ...(rule.description ? { description: rule.description } : {}),
      ...(rule.owner ? { owner: rule.owner } : {}),
      ...(tags ? { tags } : {}),
      ...(Object.keys(rule.labels ?? {}).length > 0 ? { labels: rule.labels } : {}),
    },
    spec: {
      enabled: rule.enabled,
      severity: rule.severity,
      providerId: rule.providerId,
      kind: rule.kind,
      query: rule.query,
      ...(visual ? { visual } : {}),
      condition: {
        operator: rule.operator,
        threshold: rule.threshold,
        ...(rule.unit ? { unit: rule.unit } : {}),
        forMinutes: rule.forMinutes,
      },
      ...(grouping ? { grouping } : {}),
      ...(runbook ? { runbook } : {}),
      channels: rule.channels.length ? rule.channels : ["slack"],
      emitChartEvents: rule.emitChartEvents,
      ...(Object.keys(links).length > 0 ? { links } : {}),
    },
  }
}

/**
 * Serializes a single AlertRule into canonical Paprika Insights YAML (`kind: AlertRule`).
 */
export function serializeAlertRuleToYaml(rule: AlertRule): string {
  return stringify(alertRuleToManifest(rule), {
    lineWidth: 100,
    indent: 2,
  })
}

/**
 * Serializes one or more AlertRules into canonical Paprika Insights YAML
 * (`kind: AlertRule` for a single rule when `forceList` is false, or `kind: AlertRuleList`).
 */
export function serializeAlertRulesToYaml(
  rules: readonly AlertRule[],
  options?: { forceList?: boolean },
): string {
  if (rules.length === 1 && !options?.forceList) {
    return serializeAlertRuleToYaml(rules[0])
  }
  return stringify(
    {
      apiVersion: ALERT_YAML_API_VERSION,
      kind: "AlertRuleList",
      items: rules.map(alertRuleToManifest),
    },
    {
      lineWidth: 100,
      indent: 2,
    },
  )
}

/**
 * Builds a ready-to-edit YAML template for creating a new AlertRule linked to an application and dashboard.
 */
export function createAlertYamlTemplate(options?: {
  application?: ApplicationRef
  dashboardId?: string
  providerId?: string
}): string {
  const app = options?.application
  const appName = app?.name ?? "payments"
  const appRef = app ? formatApplicationRef(app) : "paprika-prod/payments"
  const dashboardId = options?.dashboardId ?? "service-overview"
  const providerId = options?.providerId ?? "example-prometheus"

  const sample: AlertRule = {
    id: `rule-${appName}-error-rate`,
    name: `${appName} 5xx Error Ratio`,
    description: `Monitors HTTP 5xx ratio for ${appRef} with grouped deduplication.`,
    owner: `${appName}-sre`,
    tags: ["slo", "5xx", appName],
    visual: { emoji: "🚨", icon: "flame" },
    providerId,
    query: `100 * sum(rate(http_requests_total{service="${appName}",status=~"5.."}[5m])) / sum(rate(http_requests_total{service="${appName}"}[5m]))`,
    kind: "metrics",
    operator: ">",
    threshold: 1.5,
    unit: "%",
    forMinutes: 5,
    severity: "critical",
    grouping: {
      groupBy: ["service", "cluster", "region"],
      groupWaitSeconds: 30,
      repeatIntervalMinutes: 30,
      deduplicate: true,
    },
    runbookUrl: `https://runbooks.paprika.internal/${appName}/5xx-error-ratio`,
    runbookSteps: [
      `Open linked dashboard (${dashboardId}) and check error breakdown by route and status code.`,
      `Inspect latest Paprika release for ${appRef} and compare rollout timestamp with error onset.`,
      "Roll back or drain unhealthy canary pods if 5xx ratio exceeds 1.5% for 5 minutes.",
    ],
    channels: ["pagerduty", "slack"],
    emitChartEvents: true,
    enabled: true,
    state: "normal",
    application: parseApplicationRef(appRef),
    dashboardId,
    service: appName,
    labels: {
      service: appName,
      managed_by: "paprika-yaml",
    },
  }
  return serializeAlertRuleToYaml(sample)
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null
  return value as Record<string, unknown>
}

function asString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined
  const trimmed = value.trim()
  return trimmed.length > 0 ? trimmed : undefined
}

function parseStringList(raw: unknown): string[] | undefined {
  if (raw === undefined || raw === null) return undefined
  if (Array.isArray(raw)) {
    const items = raw
      .map((item) => (typeof item === "string" || typeof item === "number" ? String(item).trim() : ""))
      .filter((s) => s.length > 0)
    return items.length > 0 ? Array.from(new Set(items)) : undefined
  }
  if (typeof raw === "string") {
    const items = raw
      .split(",")
      .map((s) => s.trim())
      .filter((s) => s.length > 0)
    return items.length > 0 ? Array.from(new Set(items)) : undefined
  }
  return undefined
}

function isSafeImageUrl(url: string): boolean {
  return (
    url.startsWith("https://") ||
    url.startsWith("http://") ||
    url.startsWith("/") ||
    url.startsWith("data:image/")
  )
}

function parseApplicationField(raw: unknown): { ref?: ApplicationRef; error?: string } {
  if (raw === undefined || raw === null || raw === "") return {}
  if (typeof raw === "string") {
    const parsed = parseApplicationRef(raw)
    if (!parsed) {
      return {
        error: `Invalid application reference "${raw}" (expected "namespace/name").`,
      }
    }
    return { ref: parsed }
  }
  const obj = asRecord(raw)
  if (obj) {
    const namespace = asString(obj.namespace)
    const name = asString(obj.name)
    if (!namespace || !name) {
      return {
        error: `Application object must specify both "namespace" and "name".`,
      }
    }
    return { ref: { namespace, name } }
  }
  return { error: `Application reference must be "namespace/name" or { namespace, name }.` }
}

function slugifyId(name: string, index: number): string {
  const slug = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40)
  return `rule-${slug || `custom-${index + 1}`}`
}

function parseSingleRuleObject(
  rawObj: Record<string, unknown>,
  index: number,
  options?: {
    existingById?: ReadonlyMap<string, AlertRule>
    defaultProviderId?: string
    defaultApplication?: ApplicationRef
  },
): { rule?: AlertRule; errors: string[] } {
  const errors: string[] = []
  const prefix = `Rule #${index + 1}`

  const meta = asRecord(rawObj.metadata) ?? {}
  const spec = asRecord(rawObj.spec) ?? rawObj
  const cond = asRecord(spec.condition) ?? spec
  const links = asRecord(spec.links) ?? {}
  const visualObj = asRecord(spec.visual) ?? asRecord(meta.visual) ?? {}
  const runbookObj = asRecord(spec.runbook) ?? asRecord(meta.runbook) ?? {}
  const groupingObj = asRecord(spec.grouping) ?? asRecord(spec.rollup) ?? {}

  const name = asString(meta.name) ?? asString(rawObj.name) ?? asString(spec.name) ?? ""
  const id =
    asString(meta.id) ??
    asString(rawObj.id) ??
    (name ? slugifyId(name, index) : `rule-yaml-${index + 1}`)
  const existing = options?.existingById?.get(id)

  const description =
    asString(meta.description) ?? asString(spec.description) ?? asString(rawObj.description)
  const owner =
    asString(meta.owner) ?? asString(spec.owner) ?? asString(rawObj.owner) ?? existing?.owner

  const rawTags =
    meta.tags !== undefined
      ? meta.tags
      : spec.tags !== undefined
        ? spec.tags
        : rawObj.tags
  const tags =
    rawTags !== undefined
      ? cleanTags(parseStringList(rawTags))
      : existing?.tags

  // Visual badge configuration (emoji / icon / imageUrl)
  const emoji =
    asString(visualObj.emoji) ?? asString(spec.emoji) ?? asString(rawObj.emoji)
  const rawIcon =
    asString(visualObj.icon) ?? asString(spec.icon) ?? asString(rawObj.icon)
  let icon: AlertIconName | undefined
  if (rawIcon) {
    const normalizedIcon = rawIcon.toLowerCase()
    if (!VALID_ICONS.has(normalizedIcon)) {
      errors.push(
        `${prefix}: unsupported visual.icon "${rawIcon}" (expected one of ${ALERT_ICON_NAMES.join(", ")}).`,
      )
    } else {
      icon = normalizedIcon as AlertIconName
    }
  }
  const imageUrl =
    asString(visualObj.imageUrl) ??
    asString(visualObj.image) ??
    asString(spec.imageUrl) ??
    asString(spec.image) ??
    asString(rawObj.imageUrl)
  if (imageUrl && !isSafeImageUrl(imageUrl)) {
    errors.push(
      `${prefix}: visual.imageUrl must start with https://, http://, /, or data:image/.`,
    )
  }
  const hasExplicitVisual =
    spec.visual !== undefined ||
    meta.visual !== undefined ||
    spec.emoji !== undefined ||
    spec.icon !== undefined ||
    spec.imageUrl !== undefined ||
    spec.image !== undefined ||
    rawObj.emoji !== undefined ||
    rawObj.icon !== undefined ||
    rawObj.imageUrl !== undefined
  const visual: AlertVisualConfig | undefined = hasExplicitVisual
    ? cleanVisual({ emoji, icon, imageUrl })
    : existing?.visual

  // Runbook configuration
  const runbookUrl =
    asString(runbookObj.url) ??
    asString(spec.runbookUrl) ??
    asString(meta.runbookUrl) ??
    asString(rawObj.runbookUrl) ??
    existing?.runbookUrl
  const rawRunbookSteps =
    runbookObj.steps !== undefined
      ? runbookObj.steps
      : spec.runbookSteps !== undefined
        ? spec.runbookSteps
        : rawObj.runbookSteps
  const runbookSteps =
    rawRunbookSteps !== undefined
      ? Array.isArray(rawRunbookSteps)
        ? rawRunbookSteps
            .map((s) => (typeof s === "string" ? s.trim() : ""))
            .filter((s) => s.length > 0)
        : typeof rawRunbookSteps === "string"
          ? rawRunbookSteps
              .split("\n")
              .map((s) => s.trim())
              .filter((s) => s.length > 0)
          : undefined
      : existing?.runbookSteps

  // Grouping / rollup policy configuration
  const rawGroupBy =
    groupingObj.groupBy !== undefined
      ? groupingObj.groupBy
      : spec.groupBy !== undefined
        ? spec.groupBy
        : rawObj.groupBy
  const parsedGroupBy = parseStringList(rawGroupBy)
  const rawGroupWait = groupingObj.groupWaitSeconds
  const groupWaitSeconds =
    rawGroupWait !== undefined ? Number(rawGroupWait) : existing?.grouping?.groupWaitSeconds
  if (
    rawGroupWait !== undefined &&
    (!Number.isFinite(groupWaitSeconds) || (groupWaitSeconds ?? 0) < 0 || (groupWaitSeconds ?? 0) > 3600)
  ) {
    errors.push(`${prefix}: grouping.groupWaitSeconds must be between 0 and 3600.`)
  }
  const rawRepeatInterval = groupingObj.repeatIntervalMinutes
  const repeatIntervalMinutes =
    rawRepeatInterval !== undefined
      ? Number(rawRepeatInterval)
      : existing?.grouping?.repeatIntervalMinutes
  if (
    rawRepeatInterval !== undefined &&
    (!Number.isFinite(repeatIntervalMinutes) ||
      (repeatIntervalMinutes ?? 0) < 1 ||
      (repeatIntervalMinutes ?? 0) > 10080)
  ) {
    errors.push(`${prefix}: grouping.repeatIntervalMinutes must be between 1 and 10080.`)
  }
  const deduplicate =
    typeof groupingObj.deduplicate === "boolean"
      ? groupingObj.deduplicate
      : existing?.grouping?.deduplicate
  const hasExplicitGrouping =
    spec.grouping !== undefined ||
    spec.rollup !== undefined ||
    spec.groupBy !== undefined ||
    rawObj.groupBy !== undefined
  const grouping: AlertGroupingConfig | undefined = hasExplicitGrouping
    ? parsedGroupBy && parsedGroupBy.length > 0
      ? {
          groupBy: parsedGroupBy,
          ...(groupWaitSeconds !== undefined && Number.isFinite(groupWaitSeconds)
            ? { groupWaitSeconds }
            : {}),
          ...(repeatIntervalMinutes !== undefined && Number.isFinite(repeatIntervalMinutes)
            ? { repeatIntervalMinutes }
            : {}),
          ...(deduplicate !== undefined ? { deduplicate } : { deduplicate: true }),
        }
      : undefined
    : existing?.grouping

  const providerId =
    asString(spec.providerId) ??
    asString(spec.provider) ??
    existing?.providerId ??
    options?.defaultProviderId ??
    "example-prometheus"

  const rawKind = asString(spec.kind) ?? existing?.kind ?? "metrics"
  const kind: "metrics" | "records" =
    rawKind === "records" || rawKind === "sql" ? "records" : "metrics"

  const query = asString(spec.query) ?? asString(spec.expr) ?? ""

  const rawOperator = asString(cond.operator) ?? asString(spec.operator) ?? ">"
  if (!VALID_OPERATORS.has(rawOperator as AlertOperator)) {
    errors.push(`${prefix}: operator "${rawOperator}" must be one of >, >=, <, <=.`)
  }
  const operator = (
    VALID_OPERATORS.has(rawOperator as AlertOperator) ? rawOperator : ">"
  ) as AlertOperator

  const rawThreshold =
    cond.threshold !== undefined ? cond.threshold : spec.threshold
  const threshold = typeof rawThreshold === "number" ? rawThreshold : Number(rawThreshold)
  if (!Number.isFinite(threshold)) {
    errors.push(`${prefix}: threshold must be a finite number.`)
  }

  const unit = asString(cond.unit) ?? asString(spec.unit)
  const rawForMinutes =
    cond.forMinutes !== undefined
      ? cond.forMinutes
      : spec.forMinutes !== undefined
        ? spec.forMinutes
        : existing?.forMinutes ?? 5
  const forMinutes =
    typeof rawForMinutes === "number" ? rawForMinutes : Number(rawForMinutes)
  if (!Number.isFinite(forMinutes) || forMinutes < 0 || forMinutes > 1440) {
    errors.push(`${prefix}: forMinutes must be between 0 and 1440.`)
  }

  const rawSeverity = asString(spec.severity) ?? existing?.severity ?? "warning"
  if (!VALID_SEVERITIES.has(rawSeverity as AlertSeverity)) {
    errors.push(`${prefix}: severity "${rawSeverity}" must be info, warning, or critical.`)
  }
  const severity = (
    VALID_SEVERITIES.has(rawSeverity as AlertSeverity) ? rawSeverity : "warning"
  ) as AlertSeverity

  let channels: AlertChannel[] = existing?.channels ?? ["slack"]
  if (Array.isArray(spec.channels)) {
    const parsedChannels: AlertChannel[] = []
    for (const item of spec.channels) {
      const ch = asString(item)?.toLowerCase()
      if (!ch || !VALID_CHANNELS.has(ch as AlertChannel)) {
        errors.push(
          `${prefix}: unsupported channel "${String(item)}" (expected slack, pagerduty, webhook, or email).`,
        )
      } else if (!parsedChannels.includes(ch as AlertChannel)) {
        parsedChannels.push(ch as AlertChannel)
      }
    }
    if (parsedChannels.length > 0) channels = parsedChannels
  }

  const enabled =
    typeof spec.enabled === "boolean" ? spec.enabled : existing?.enabled ?? true
  const emitChartEvents =
    typeof spec.emitChartEvents === "boolean"
      ? spec.emitChartEvents
      : existing?.emitChartEvents ?? true

  const rawApp =
    links.application !== undefined
      ? links.application
      : spec.application !== undefined
        ? spec.application
        : rawObj.application
  const appParsed = parseApplicationField(rawApp)
  if (appParsed.error) {
    errors.push(`${prefix}: ${appParsed.error}`)
  }
  const application = appParsed.ref ?? options?.defaultApplication

  const dashboardId =
    asString(links.dashboard) ??
    asString(links.dashboardId) ??
    asString(spec.dashboard) ??
    asString(spec.dashboardId) ??
    asString(rawObj.dashboardId)

  const dashboardPanelId =
    asString(links.panel) ??
    asString(links.widgetId) ??
    asString(spec.dashboardPanelId)

  const rawLabels = asRecord(meta.labels) ?? asRecord(spec.labels) ?? asRecord(rawObj.labels)
  const labels: Record<string, string> = {}
  if (rawLabels) {
    for (const [k, v] of Object.entries(rawLabels)) {
      if (v !== undefined && v !== null) labels[k] = String(v)
    }
  }
  const service =
    asString(spec.service) ??
    asString(labels.service) ??
    application?.name ??
    existing?.service
  if (service && !labels.service) {
    labels.service = service
  }

  const draftError = validateAlertRuleDraft({
    id,
    name,
    description,
    providerId,
    query,
    kind,
    operator,
    threshold,
    unit,
    forMinutes: Number.isFinite(forMinutes) ? forMinutes : 5,
    severity,
    channels,
    emitChartEvents,
    enabled,
    application,
    dashboardId,
    service,
    owner,
    tags,
    visual,
    runbookUrl,
    runbookSteps,
    grouping,
    labels,
  })
  if (draftError) {
    errors.push(`${prefix}: ${draftError}`)
  }

  if (errors.length > 0) {
    return { errors }
  }

  const rule: AlertRule = {
    ...(existing ?? {}),
    id,
    name,
    ...(description ? { description } : {}),
    ...(owner ? { owner } : {}),
    ...(tags ? { tags } : { tags: undefined }),
    ...(visual ? { visual } : { visual: undefined }),
    ...(runbookUrl ? { runbookUrl } : {}),
    ...(runbookSteps && runbookSteps.length > 0 ? { runbookSteps } : {}),
    ...(grouping ? { grouping } : {}),
    providerId,
    query,
    kind,
    operator,
    threshold,
    ...(unit ? { unit } : {}),
    forMinutes,
    severity,
    channels,
    emitChartEvents,
    enabled,
    state: existing?.state ?? "normal",
    ...(application ? { application } : {}),
    ...(dashboardId ? { dashboardId } : {}),
    ...(dashboardPanelId ? { dashboardPanelId } : {}),
    ...(service ? { service } : {}),
    labels,
  }
  return { rule, errors: [] }
}

/**
 * Parses one or more AlertRules from YAML text.
 * Supports:
 * - Single `kind: AlertRule` manifest
 * - `kind: AlertRuleList` with `items: [...]`
 * - `{ rules: [...] }` or top-level YAML array `[...]`
 * - Multi-document YAML separated by `---`
 */
export function parseAlertRulesFromYaml(
  yamlText: string,
  options?: {
    existingRules?: readonly AlertRule[]
    defaultProviderId?: string
    defaultApplication?: ApplicationRef
  },
): AlertYamlParseResult {
  const trimmed = yamlText.trim()
  if (!trimmed) {
    return { ok: false, errors: ["YAML input is empty. Provide at least one AlertRule."] }
  }

  const docs = parseAllDocuments(trimmed)
  const errors: string[] = []
  const rawRuleObjects: Record<string, unknown>[] = []

  for (const [docIdx, doc] of docs.entries()) {
    if (doc.errors.length > 0) {
      for (const err of doc.errors) {
        errors.push(`YAML syntax error (doc #${docIdx + 1}): ${err.message}`)
      }
      continue
    }
    const parsed = doc.toJS() as unknown
    if (parsed === null || parsed === undefined) continue

    if (Array.isArray(parsed)) {
      for (const item of parsed) {
        const rec = asRecord(item)
        if (!rec) {
          errors.push(`Document #${docIdx + 1}: expected each list item to be an object.`)
        } else {
          rawRuleObjects.push(rec)
        }
      }
      continue
    }

    const obj = asRecord(parsed)
    if (!obj) {
      errors.push(`Document #${docIdx + 1}: root YAML value must be a mapping or list.`)
      continue
    }

    if (Array.isArray(obj.items)) {
      for (const item of obj.items) {
        const rec = asRecord(item)
        if (!rec) errors.push(`Document #${docIdx + 1}: every entry under "items" must be an object.`)
        else rawRuleObjects.push(rec)
      }
    } else if (Array.isArray(obj.rules)) {
      for (const item of obj.rules) {
        const rec = asRecord(item)
        if (!rec) errors.push(`Document #${docIdx + 1}: every entry under "rules" must be an object.`)
        else rawRuleObjects.push(rec)
      }
    } else {
      rawRuleObjects.push(obj)
    }
  }

  if (errors.length > 0) {
    return { ok: false, errors }
  }
  if (rawRuleObjects.length === 0) {
    return { ok: false, errors: ["No alert rule definitions found in YAML."] }
  }

  const existingById = new Map((options?.existingRules ?? []).map((rule) => [rule.id, rule]))
  const rules: AlertRule[] = []
  for (let i = 0; i < rawRuleObjects.length; i++) {
    const result = parseSingleRuleObject(rawRuleObjects[i], i, {
      existingById,
      defaultProviderId: options?.defaultProviderId,
      defaultApplication: options?.defaultApplication,
    })
    if (result.errors.length > 0) {
      errors.push(...result.errors)
    } else if (result.rule) {
      rules.push(result.rule)
    }
  }

  if (errors.length > 0) {
    return { ok: false, errors }
  }
  return { ok: true, rules }
}
