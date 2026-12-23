import { isAlertSilenced, type AlertChannel, type AlertOperator, type AlertRule, type AlertSeverity, type AlertState } from "../alerting"

/** How a rule stands, in the reader's terms. `failed`: its last check could not be read. */
export type AlertStanding = "firing" | "close" | "failed" | "fine" | "quiet" | "off" | "unchecked"
export type AlertView = "all" | "needs" | "fine" | "quiet" | "unchecked"

const MINUTE = 60_000
/** The server keeps this many changes for a rule, so a full list says nothing about what came before it. */
const HISTORY_LIMIT = 30

export const CHANNEL_WORDS: Record<AlertChannel, string> = {
  slack: "Slack",
  pagerduty: "PagerDuty",
  webhook: "Webhook",
  email: "Email",
}

/** Paprika's evaluator posts to these two; the others are only noted on the rule. */
export const DELIVERED_CHANNELS: readonly AlertChannel[] = ["slack", "webhook"]

export const SEVERITY_WORDS: Record<AlertSeverity, string> = { critical: "Critical", warning: "Warning", info: "Notice" }

const STATE_WORDS: Record<AlertState, string> = { normal: "Fine", pending: "Over, waiting", firing: "Firing", silenced: "Quiet" }
export const stateWord = (state: AlertState): string => STATE_WORDS[state]

const LIMIT_WORDS: Record<AlertOperator, string> = { ">": "Over", ">=": "At least", "<": "Under", "<=": "At most" }

export function withUnit(value: number, unit?: string): string {
  const text = value.toLocaleString("en-US", { maximumFractionDigits: 2 })
  if (!unit) return text
  return unit === "%" ? `${text}%` : `${text} ${unit}`
}

export function limitWords(rule: Pick<AlertRule, "operator" | "threshold" | "unit">): string {
  return `${LIMIT_WORDS[rule.operator]} ${withUnit(rule.threshold, rule.unit)}`
}

export function conditionWords(rule: Pick<AlertRule, "operator" | "threshold" | "unit" | "forMinutes">): string {
  return rule.forMinutes > 0 ? `${limitWords(rule)} for ${rule.forMinutes} min` : limitWords(rule)
}

export function durationWords(ms: number): string {
  const minutes = Math.max(0, Math.round(ms / MINUTE))
  if (minutes < 1) return "less than a minute"
  if (minutes < 60) return `${minutes} min`
  if (minutes < 48 * 60) {
    const hours = Math.floor(minutes / 60)
    return minutes % 60 ? `${hours} h ${minutes % 60} min` : `${hours} h`
  }
  return `${Math.round(minutes / 1440)} days`
}

/** The clock time, with the day in front when it is not today. */
export function clock(value: string | number, nowMs = Date.now()): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return "an unknown time"
  const time = date.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" })
  if (date.toDateString() === new Date(nowMs).toDateString()) return time
  return `${date.toLocaleDateString("en-GB", { day: "numeric", month: "short" })}, ${time}`
}

export function standingOf(rule: AlertRule, nowMs = Date.now()): AlertStanding {
  if (!rule.enabled) return "off"
  if (isAlertSilenced(rule, nowMs) || rule.state === "silenced") return "quiet"
  if (rule.state === "firing") return "firing"
  if (rule.state === "pending") return "close"
  if (rule.lastError) return "failed"
  return rule.lastEvaluatedAt ? "fine" : "unchecked"
}

export function viewOf(standing: AlertStanding): Exclude<AlertView, "all"> {
  if (standing === "fine" || standing === "unchecked") return standing
  return standing === "quiet" || standing === "off" ? "quiet" : "needs"
}

/** When the present state began: the newest change into it from another state. */
function stateBegan(rule: AlertRule, state: AlertState): string | undefined {
  for (const entry of newestFirst(rule)) {
    if (entry.toState !== state) return undefined
    if (entry.fromState !== state) return entry.timestamp
  }
  return undefined
}

function newestFirst(rule: AlertRule) {
  return [...(rule.history ?? [])].sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp))
}

/** When it began firing. The server's `firingSince` is when the reading first crossed the limit, before the wait. */
export function firingBegan(rule: AlertRule): string | undefined {
  return stateBegan(rule, "firing") ?? rule.firingSince
}

export function standingWords(rule: AlertRule, nowMs = Date.now()): string {
  const stale = rule.lastError ? ", last check failed" : ""
  switch (standingOf(rule, nowMs)) {
    case "off":
      return "Off"
    case "quiet":
      return rule.silencedUntil && isAlertSilenced(rule, nowMs) ? `Quiet until ${clock(rule.silencedUntil, nowMs)}` : "Quiet until the next check"
    case "firing": {
      const began = Date.parse(firingBegan(rule) ?? "")
      return (Number.isFinite(began) ? `Firing for ${durationWords(nowMs - began)}` : "Firing") + stale
    }
    case "close": {
      const crossed = Date.parse(rule.firingSince ?? "")
      if (!Number.isFinite(crossed)) return `Over the limit${stale}`
      const left = crossed + rule.forMinutes * MINUTE - nowMs
      return (left > 0 ? `Could fire in ${durationWords(left)}` : "Could fire at the next check") + stale
    }
    case "failed":
      return "Can't be checked"
    case "unchecked":
      return "Not checked yet"
    case "fine": {
      const since = stateBegan(rule, "normal")
      return since ? `Fine since ${clock(since, nowMs)}` : "Fine"
    }
  }
}

const rules = (n: number) => `${n} rule${n === 1 ? "" : "s"}`

/** The sentence under the name. It counts only what the rules themselves report. */
export function alertsSentence(list: readonly AlertRule[], nowMs = Date.now()): string {
  if (list.length === 0) return "No rules yet, so nothing here would tell you."
  const count = (standing: AlertStanding) => list.filter((rule) => standingOf(rule, nowMs) === standing).length
  const firing = count("firing")
  const close = count("close")
  const failed = count("failed")
  const parts: string[] = []
  if (firing && close) parts.push(`${rules(firing)} ${firing === 1 ? "is" : "are"} firing and ${close} ${close === 1 ? "is" : "are"} close.`)
  else if (firing) parts.push(`${rules(firing)} ${firing === 1 ? "is" : "are"} firing.`)
  else if (close) parts.push(`Nothing is firing, and ${rules(close)} ${close === 1 ? "is" : "are"} close.`)
  else parts.push("Nothing is firing.")
  if (failed) parts.push(`${rules(failed)} can't be checked.`)
  const checked = Math.max(...list.map((rule) => Date.parse(rule.lastEvaluatedAt ?? "")).filter(Number.isFinite))
  parts.push(Number.isFinite(checked) ? `${rules(list.length)}, last checked at ${clock(checked, nowMs)}.` : `${rules(list.length)}, none checked yet.`)
  return parts.join(" ")
}

export interface AlertSpan {
  state: Exclude<AlertState, "normal">
  startMs: number
  endMs: number
}

/**
 * The parts of a window in which a rule was not fine, from its recorded changes. `knownFromMs` is where the record
 * starts: everything, unless the record is full and its oldest change lies inside the window, or there was never a check.
 */
export function alertSpans(rule: AlertRule, fromMs: number, toMs: number): { spans: AlertSpan[]; knownFromMs: number | null } {
  const entries = newestFirst(rule).reverse().filter((entry) => Number.isFinite(Date.parse(entry.timestamp)))
  if (entries.length === 0) return { spans: [], knownFromMs: rule.lastEvaluatedAt ? fromMs : null }
  const first = Date.parse(entries[0]!.timestamp)
  const full = entries.length >= HISTORY_LIMIT
  const steps = entries.map((entry) => ({ state: entry.toState, at: Date.parse(entry.timestamp) }))
  if (!full) steps.unshift({ state: entries[0]!.fromState, at: Math.min(fromMs, first) })
  const spans: AlertSpan[] = []
  steps.forEach((step, index) => {
    const startMs = Math.max(fromMs, step.at)
    const endMs = Math.min(toMs, steps[index + 1]?.at ?? toMs)
    if (step.state === "normal" || endMs <= startMs) return
    const last = spans[spans.length - 1]
    if (last && last.state === step.state && last.endMs === startMs) last.endMs = endMs
    else spans.push({ state: step.state, startMs, endMs })
  })
  return { spans, knownFromMs: full ? Math.min(toMs, Math.max(fromMs, first)) : fromMs }
}
