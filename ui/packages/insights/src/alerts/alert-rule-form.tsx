import { useState, type FormEvent } from "react"
import type { AlertRuleTestReport } from "../alert-testing"
import {
  ALERT_ICON_NAMES,
  validateAlertRuleDraft,
  type AlertChannel,
  type AlertIconName,
  type AlertOperator,
  type AlertRule,
  type AlertRuleDraft,
  type AlertSeverity,
  type AlertVisualConfig,
} from "../alerting"
import { ALERT_EMOJI_PRESETS, ALERT_ICON_LABELS, AlertVisualBadge } from "../alert-visual"
import { formatApplicationRef, parseApplicationRef, type ApplicationRef } from "../application-unification"
import { GammaButton } from "../gamma/button"
import { PageBody, PageHead, Section } from "../page/page"
import { Field, Fields, Segments } from "../page/parts"
import type { Dashboard, Provider } from "../schema"
import { useWorkspaceOperations } from "../workspace-events-context"
import { CHANNEL_WORDS, SEVERITY_WORDS } from "./alert-words"
import { RuleReading } from "./rule-reading"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

const CHANNELS = Object.keys(CHANNEL_WORDS) as AlertChannel[]
type VisualMode = "emoji" | "icon" | "image"

interface FormValues {
  name: string
  description: string
  owner: string
  tags: string
  visualMode: VisualMode
  emoji: string
  icon: AlertIconName
  imageUrl: string
  runbookUrl: string
  runbookSteps: string
  groupBy: string
  repeatMinutes: string
  deduplicate: boolean
  providerId: string
  kind: "metrics" | "records"
  query: string
  operator: AlertOperator
  threshold: string
  unit: string
  forMinutes: string
  severity: AlertSeverity
  service: string
  application: string
  dashboardId: string
  channels: AlertChannel[]
  emitChartEvents: boolean
}

function startingValues(rule: AlertRule | undefined, providers: readonly Provider[], application: string): FormValues {
  const visual = rule?.visual
  return {
    name: rule?.name ?? "",
    description: rule?.description ?? "",
    owner: rule?.owner ?? "",
    tags: (rule?.tags ?? []).join(", "),
    visualMode: visual?.imageUrl ? "image" : visual?.emoji ? "emoji" : "icon",
    emoji: visual?.emoji ?? "",
    icon: visual?.icon ?? "bell",
    imageUrl: visual?.imageUrl ?? "",
    runbookUrl: rule?.runbookUrl ?? "",
    runbookSteps: (rule?.runbookSteps ?? []).join("\n"),
    groupBy: (rule?.grouping?.groupBy ?? []).join(", "),
    repeatMinutes: String(rule?.grouping?.repeatIntervalMinutes ?? 60),
    deduplicate: rule?.grouping?.deduplicate !== false,
    providerId: rule?.providerId ?? providers[0]?.id ?? "",
    kind: rule?.kind ?? (providers[0]?.capabilities.includes("metrics") === false ? "records" : "metrics"),
    query: rule?.query ?? "",
    operator: rule?.operator ?? ">",
    threshold: rule ? String(rule.threshold) : "",
    unit: rule?.unit ?? "",
    forMinutes: String(rule?.forMinutes ?? 5),
    severity: rule?.severity ?? "warning",
    service: rule?.service ?? parseApplicationRef(application)?.name ?? "",
    application: rule ? (rule.application ? formatApplicationRef(rule.application) : "") : application,
    dashboardId: rule?.dashboardId ?? "",
    channels: rule?.channels.length ? rule.channels : ["slack"],
    emitChartEvents: rule?.emitChartEvents ?? true,
  }
}

const words = (text: string, separator: string) => [...new Set(text.split(separator).map((part) => part.trim()).filter(Boolean))]

function visualOf(values: FormValues): AlertVisualConfig {
  if (values.visualMode === "image" && values.imageUrl.trim()) return { imageUrl: values.imageUrl.trim(), icon: values.icon }
  if (values.visualMode === "emoji" && values.emoji.trim()) return { emoji: values.emoji.trim() }
  return { icon: values.icon }
}

function draftOf(values: FormValues, id?: string): AlertRuleDraft {
  const groupBy = words(values.groupBy, ",")
  const tags = words(values.tags, ",").map((tag) => tag.toLowerCase().replace(/^#/, ""))
  const steps = words(values.runbookSteps, "\n")
  return {
    id,
    name: values.name.trim(),
    description: values.description.trim() || undefined,
    owner: values.owner.trim() || undefined,
    tags: tags.length ? tags : undefined,
    visual: visualOf(values),
    runbookUrl: values.runbookUrl.trim() || undefined,
    runbookSteps: steps.length ? steps : undefined,
    grouping: groupBy.length
      ? { groupBy, repeatIntervalMinutes: Math.max(1, Number(values.repeatMinutes) || 60), deduplicate: values.deduplicate }
      : undefined,
    providerId: values.providerId,
    kind: values.kind,
    query: values.query.trim(),
    operator: values.operator,
    threshold: values.threshold.trim() ? Number(values.threshold) : Number.NaN,
    unit: values.unit.trim() || undefined,
    forMinutes: Number(values.forMinutes),
    severity: values.severity,
    channels: values.channels.length ? values.channels : ["slack"],
    emitChartEvents: values.emitChartEvents,
    application: parseApplicationRef(values.application) ?? undefined,
    dashboardId: values.dashboardId || undefined,
    service: values.service.trim() || parseApplicationRef(values.application)?.name,
  }
}

export interface AlertRuleFormProps {
  /** The rule to change; without one the form writes a new rule. */
  rule?: AlertRule
  providers: readonly Provider[]
  applications: readonly ApplicationRef[]
  dashboards: readonly Dashboard[]
  /** Application a new rule starts with, as `namespace/name`. */
  application?: string
  report?: AlertRuleTestReport
  onCancel: () => void
  /** Resolves once the rule is saved. */
  onSaved: (rule: AlertRule) => void
}

export function AlertRuleForm({ rule, providers, applications, dashboards, application = "", report, onCancel, onSaved }: AlertRuleFormProps) {
  const { saveAlertRule, testAlertRule } = useWorkspaceOperations()
  const [values, setValues] = useState(() => startingValues(rule, providers, application))
  const [problem, setProblem] = useState("")
  const [busy, setBusy] = useState<"" | "trying" | "saving">("")
  const [reading, setReading] = useState<AlertRuleTestReport | null>(report ?? null)
  const set = <K extends keyof FormValues>(key: K, value: FormValues[K]) => setValues((current) => ({ ...current, [key]: value }))

  async function run(step: "trying" | "saving", draft: AlertRuleDraft, act: () => Promise<void>) {
    const invalid = validateAlertRuleDraft(draft)
    setProblem(invalid ?? "")
    if (invalid) return
    setBusy(step)
    try {
      await act()
    } catch (error) {
      const reason = error instanceof Error && error.message ? ` ${error.message}` : ""
      setProblem(step === "saving" ? `The rule was not saved.${reason}` : `The rule could not be tried.${reason}`)
    } finally {
      setBusy("")
    }
  }

  function tryIt() {
    const draft = draftOf(values, rule?.id)
    void run("trying", { ...draft, name: draft.name || "Draft rule" }, async () => setReading(await testAlertRule(draft)))
  }

  function save(event: FormEvent) {
    event.preventDefault()
    const draft = draftOf(values, rule?.id)
    void run("saving", draft, async () => {
      const labels = { ...(rule?.labels ?? {}), ...(values.service.trim() ? { service: values.service.trim() } : {}) }
      onSaved(
        await saveAlertRule({
          ...(rule ?? {}),
          ...draft,
          id: rule?.id ?? `rule-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
          enabled: rule?.enabled ?? true,
          state: rule?.state ?? "normal",
          labels,
        }),
      )
    })
  }

  return (
    <form onSubmit={save} aria-label={rule ? "Change the rule" : "New rule"}>
      <PageHead
        title={rule ? "Change the rule" : "New rule"}
        say={rule ? rule.name : "Say what to read, where the limit is, and who should know."}
        actions={
          <>
            <GammaButton variant="quiet" onClick={onCancel}>Cancel</GammaButton>
            <GammaButton loading={busy === "trying"} onClick={tryIt}>Try it now</GammaButton>
            <GammaButton variant="primary" type="submit" loading={busy === "saving"}>Save the rule</GammaButton>
          </>
        }
      />
      <PageBody>
        {problem ? <p className={styles.problem} role="alert">{problem}</p> : null}
        <Section title="What it reads">
          <Fields>
            <Field label="Name">
              <input aria-label="Alert rule name" placeholder="The API answers too slowly" value={values.name} required onChange={(e) => set("name", e.target.value)} />
            </Field>
            <Field label="Source">
              <select
                aria-label="Alert data source"
                value={values.providerId}
                onChange={(e) => {
                  const provider = providers.find((p) => p.id === e.target.value)
                  setValues((current) => ({ ...current, providerId: e.target.value, kind: provider?.capabilities.includes("metrics") ? "metrics" : "records" }))
                }}
              >
                {providers.length === 0 ? <option value="">No source yet</option> : null}
                {providers.map((p) => (
                  <option key={p.id} value={p.id}>{p.name} ({p.type})</option>
                ))}
              </select>
            </Field>
            <Field wide label={values.kind === "metrics" ? "Query, in PromQL" : "Query, in SQL"}>
              <textarea aria-label="Alert query" value={values.query} required spellCheck={false} onChange={(e) => set("query", e.target.value)} />
            </Field>
            <Field wide label="What it means">
              <input aria-label="Alert description" placeholder="What breaks for people when this fires" value={values.description} onChange={(e) => set("description", e.target.value)} />
            </Field>
          </Fields>
        </Section>

        <Section title="When it fires">
          <Fields>
            <Field label="When it is">
              <select aria-label="Alert operator" value={values.operator} onChange={(e) => set("operator", e.target.value as AlertOperator)}>
                <option value=">">Over</option>
                <option value=">=">At least</option>
                <option value="<">Under</option>
                <option value="<=">At most</option>
              </select>
            </Field>
            <Field label="This limit">
              <input type="number" step="any" aria-label="Alert threshold" value={values.threshold} required onChange={(e) => set("threshold", e.target.value)} />
            </Field>
            <Field label="Unit">
              <input aria-label="Alert unit" placeholder="ms, %, requests" value={values.unit} onChange={(e) => set("unit", e.target.value)} />
            </Field>
            <Field label="For this many minutes">
              <input type="number" min={0} max={1440} aria-label="Alert pending duration" value={values.forMinutes} onChange={(e) => set("forMinutes", e.target.value)} />
            </Field>
            <Field label="How much it matters">
              <select aria-label="Alert severity" value={values.severity} onChange={(e) => set("severity", e.target.value as AlertSeverity)}>
                {(["critical", "warning", "info"] as const).map((severity) => (
                  <option key={severity} value={severity}>{SEVERITY_WORDS[severity]}</option>
                ))}
              </select>
            </Field>
          </Fields>
          {reading ? (
            <div style={{ marginTop: 20 }}>
              <RuleReading report={reading} rule={{ operator: values.operator, threshold: Number(values.threshold), unit: values.unit.trim() || undefined }} />
            </div>
          ) : null}
        </Section>

        <Section title="Who is told">
          <div className={styles.stack}>
            <fieldset className={styles.checks} aria-label="Notification channels">
              {CHANNELS.map((channel) => (
                <label key={channel}>
                  <input
                    type="checkbox"
                    checked={values.channels.includes(channel)}
                    onChange={() => set("channels", values.channels.includes(channel) ? values.channels.filter((c) => c !== channel) : [...values.channels, channel])}
                  />
                  {CHANNEL_WORDS[channel]}
                </label>
              ))}
              <label>
                <input type="checkbox" checked={values.emitChartEvents} onChange={(e) => set("emitChartEvents", e.target.checked)} />
                Mark the charts when it fires
              </label>
            </fieldset>
            <p className={styles.quiet}>
              Paprika sends to Slack and to a webhook once their addresses are set on the server. PagerDuty and email are only noted on the rule.
            </p>
            <Fields>
              <Field label="One message for each" hint="Labels, with commas between them">
                <input aria-label="Rollup group by labels" placeholder="service, cluster" value={values.groupBy} onChange={(e) => set("groupBy", e.target.value)} />
              </Field>
              <Field label="Say it again after, in minutes" hint="While it keeps firing">
                <input type="number" min={1} max={10080} aria-label="Repeat notification interval minutes" value={values.repeatMinutes} onChange={(e) => set("repeatMinutes", e.target.value)} />
              </Field>
            </Fields>
            <fieldset className={styles.checks} aria-label="Repeats">
              <label>
                <input type="checkbox" checked={values.deduplicate} onChange={(e) => set("deduplicate", e.target.checked)} />
                Count repeats as one
              </label>
            </fieldset>
          </div>
        </Section>

        <Section title="What it belongs to">
          <Fields>
            <Field label="Service">
              <input aria-label="Alert service" value={values.service} onChange={(e) => set("service", e.target.value)} />
            </Field>
            {applications.length > 0 ? (
              <Field label="Application">
                <select
                  aria-label="Alert Paprika application"
                  value={values.application}
                  onChange={(e) => {
                    const chosen = parseApplicationRef(e.target.value)
                    setValues((current) => ({ ...current, application: e.target.value, service: chosen?.name ?? current.service }))
                  }}
                >
                  <option value="">None</option>
                  {applications.map(formatApplicationRef).map((key) => <option key={key} value={key}>{key}</option>)}
                </select>
              </Field>
            ) : null}
            {dashboards.length > 0 ? (
              <Field label="Dashboard">
                <select aria-label="Alert linked dashboard" value={values.dashboardId} onChange={(e) => set("dashboardId", e.target.value)}>
                  <option value="">None</option>
                  {dashboards.map((d) => <option key={d.id} value={d.id}>{d.title}</option>)}
                </select>
              </Field>
            ) : null}
            <Field label="Owner">
              <input aria-label="Alert owner" placeholder="A team or a person" value={values.owner} onChange={(e) => set("owner", e.target.value)} />
            </Field>
            <Field label="Tags" hint="With commas between them">
              <input aria-label="Alert tags" value={values.tags} onChange={(e) => set("tags", e.target.value)} />
            </Field>
          </Fields>
        </Section>

        <Section title="What to do when it fires">
          <Fields>
            <Field wide label="Runbook address">
              <input aria-label="Runbook URL" value={values.runbookUrl} onChange={(e) => set("runbookUrl", e.target.value)} />
            </Field>
            <Field wide label="Steps, one on each line">
              <textarea aria-label="Runbook steps" value={values.runbookSteps} onChange={(e) => set("runbookSteps", e.target.value)} />
            </Field>
          </Fields>
        </Section>

        <Section
          title="Its picture"
          actions={
            <>
              <AlertVisualBadge visual={visualOf(values)} severity={values.severity} />
              <Segments
                label="Visual badge type"
                value={values.visualMode}
                options={[{ value: "icon", label: "Icon" }, { value: "emoji", label: "Emoji" }, { value: "image", label: "Image" }]}
                onChange={(mode) => set("visualMode", mode)}
              />
            </>
          }
        >
          {values.visualMode === "emoji" ? (
            <Fields>
              <Field label="Emoji">
                <input aria-label="Alert visual emoji" value={values.emoji} onChange={(e) => set("emoji", e.target.value)} />
              </Field>
              <div className={styles.emojis} role="group" aria-label="Common emoji">
                {ALERT_EMOJI_PRESETS.map((emoji) => (
                  <button key={emoji} type="button" aria-pressed={values.emoji === emoji} onClick={() => set("emoji", emoji)}>{emoji}</button>
                ))}
              </div>
            </Fields>
          ) : values.visualMode === "image" ? (
            <Fields>
              <Field wide label="Image address" hint="https://, a path on this site, or data:image/">
                <input aria-label="Alert visual image URL" value={values.imageUrl} onChange={(e) => set("imageUrl", e.target.value)} />
              </Field>
            </Fields>
          ) : (
            <Fields>
              <Field label="Icon">
                <select aria-label="Alert visual icon" value={values.icon} onChange={(e) => set("icon", e.target.value as AlertIconName)}>
                  {ALERT_ICON_NAMES.map((icon) => <option key={icon} value={icon}>{ALERT_ICON_LABELS[icon]}</option>)}
                </select>
              </Field>
            </Fields>
          )}
        </Section>
      </PageBody>
    </form>
  )
}
