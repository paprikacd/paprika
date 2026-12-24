"use client"

import { useEffect, useMemo, useState } from "react"
import { AlertApplication } from "./alerts/alert-application"
import {
  CHANNEL_WORDS,
  clock,
  conditionWords,
  DELIVERED_CHANNELS,
  durationWords,
  firingBegan,
  SEVERITY_WORDS,
  standingOf,
  standingWords,
  stateWord,
  withUnit,
} from "./alerts/alert-words"
import { RuleFacts } from "./alerts/rule-closer"
import { MarkOnCharts, RuleMessage } from "./alerts/rule-message"
import { reportReadings, RuleReading } from "./alerts/rule-reading"
import { SignalLine, type SignalNote } from "./alerts/signal-line"
import type { AlertRuleTestReport } from "./alert-testing"
import { compareAlertThreshold, isAlertSilenced, type AlertRule } from "./alerting"
import { AlertVisualBadge } from "./alert-visual"
import {
  buildApplicationObservabilitySummary,
  createSeededPaprikaApplications,
  eventMatchesApplication,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "./application-unification"
import { GammaActionMenu } from "./gamma/action-menu"
import { GammaButton } from "./gamma/button"
import { computeIncidentFocusWindow } from "./incident-focus"
import { Facts, LineState, PageBody, PageHead } from "./page/page"
import { Columns, StateMark, TabbedSection, type MarkKind } from "./page/parts"
import { isSampleWorkspace } from "./sample-workspace"
import type { Dashboard, Provider } from "./schema"
import type { ObservationWindow } from "./time-window"
import { useWorkspaceOperations } from "./workspace-events-context"
import "./lazy-style-boundary.css?alerts"
import styles from "./alerts/alerts.module.css"

const STATE_MARKS: Record<AlertRule["state"], MarkKind> = { firing: "fail", pending: "warn", normal: "ok", silenced: "wait" }

export interface AlertDetailViewProps {
  rule: AlertRule
  providers: Provider[]
  dashboards: readonly Dashboard[]
  applicationSummaries?: readonly PaprikaApplicationSummary[]
  initialReport?: AlertRuleTestReport
  onBack: () => void
  onEditRule: (rule: AlertRule) => void
  onOpenYaml: (rule: AlertRule) => void
  onOpenDryRun: (rule: AlertRule) => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenDashboard?: (
    dashboardId: string,
    app?: ApplicationRef,
    options?: {
      window?: ObservationWindow
      extraVariables?: Record<string, string>
      service?: string
    },
  ) => void
}

/** The dashboards that show this rule's signal: the one it names, then those that cover its application. */
function dashboardsFor(rule: AlertRule, dashboards: readonly Dashboard[]) {
  const bound = rule.application ? buildApplicationObservabilitySummary(rule.application, dashboards, [], []).dashboards : []
  const items = bound.map(({ dashboard, variables }) => ({ id: dashboard.id, title: dashboard.title, charts: dashboard.widgets.length, variables }))
  if (!rule.dashboardId) return items
  const named = dashboards.find((d) => d.id === rule.dashboardId)
  return [
    {
      id: rule.dashboardId,
      title: named?.title ?? rule.dashboardId,
      charts: named?.widgets.length,
      variables: items.find((item) => item.id === rule.dashboardId)?.variables ?? {},
    },
    ...items.filter((item) => item.id !== rule.dashboardId),
  ]
}

export function AlertDetailView({
  rule,
  providers,
  dashboards,
  applicationSummaries,
  initialReport,
  onBack,
  onEditRule,
  onOpenYaml,
  onOpenDryRun,
  onOpenApplication,
  onOpenDashboard,
}: AlertDetailViewProps) {
  const { events, evaluateAlertRule, silenceAlertRule, testAlertRule } = useWorkspaceOperations()
  const [read, setRead] = useState<{ ruleId: string; report?: AlertRuleTestReport; failed?: string }>({ ruleId: rule.id, report: initialReport })
  const [done, setDone] = useState<Record<string, boolean>>({})
  const [checking, setChecking] = useState(false)
  const [copied, setCopied] = useState(false)
  const [problem, setProblem] = useState("")
  if (read.ruleId !== rule.id) {
    setRead({ ruleId: rule.id, report: initialReport })
    setDone({})
    setProblem("")
  }
  const { report } = read
  const unread = !report && !read.failed
  useEffect(() => {
    if (!unread) return
    let left = false
    testAlertRule(rule).then(
      (next) => {
        if (!left) setRead({ ruleId: rule.id, report: next })
      },
      (error: unknown) => {
        if (!left) setRead({ ruleId: rule.id, failed: error instanceof Error && error.message ? error.message : "The source did not answer." })
      },
    )
    return () => {
      left = true
    }
  }, [unread, rule, testAlertRule])

  const [nowMs, setNowMs] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNowMs(Date.now()), 30_000)
    return () => window.clearInterval(timer)
  }, [])

  const standing = standingOf(rule, nowMs)
  const quiet = isAlertSilenced(rule, nowMs) || rule.state === "silenced"
  const source = providers.find((p) => p.id === rule.providerId)?.name ?? rule.providerId
  const boards = useMemo(() => dashboardsFor(rule, dashboards), [dashboards, rule])
  const focus = computeIncidentFocusWindow(rule.firingSince ?? rule.lastEvaluatedAt)
  const openBoard = (id: string, window: ObservationWindow | undefined = focus, extraVariables?: Record<string, string>, service = rule.service) =>
    onOpenDashboard?.(id, rule.application, { window, service, ...(extraVariables ? { extraVariables } : {}) })

  // Only the sample workspace may fall back on sample applications.
  const application = useMemo(() => {
    const pool = applicationSummaries?.length ? applicationSummaries : isSampleWorkspace(providers) ? createSeededPaprikaApplications() : []
    return pool.find((app) => app.namespace === rule.application?.namespace && app.name === rule.application?.name)
  }, [applicationSummaries, providers, rule.application])

  async function attempt(what: string, act: () => Promise<unknown>) {
    setProblem("")
    try {
      await act()
    } catch (error) {
      setProblem(`${what}${error instanceof Error && error.message ? ` ${error.message}` : ""}`)
    } finally {
      setNowMs(Date.now())
    }
  }

  async function check() {
    setChecking(true)
    await attempt("The rule was not checked.", async () => {
      await evaluateAlertRule(rule)
      setRead({ ruleId: rule.id, report: await testAlertRule(rule) })
    })
    setChecking(false)
  }

  const readings = report && !report.error ? reportReadings(report) : []
  const drawn = readings.length > 1
  const history = [...(rule.history ?? [])].sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp))
  const appEvents = rule.application ? events.filter((event) => eventMatchesApplication(event, rule.application!)) : []
  const from = readings[0]?.timestampMs ?? Number.POSITIVE_INFINITY
  const to = readings.at(-1)?.timestampMs ?? Number.NEGATIVE_INFINITY
  const notes: SignalNote[] = [
    ...history.filter((h) => h.fromState !== h.toState).map((h) => ({ id: h.id, atMs: Date.parse(h.timestamp), text: `${stateWord(h.toState)}` })),
    ...appEvents.map((event) => ({ id: event.id, atMs: Date.parse(event.timestamp), text: event.title })),
  ]
    .filter((note) => note.atMs >= from && note.atMs <= to)
    .sort((a, b) => b.atMs - a.atMs)
    .slice(0, 4)

  const value = report?.outcome.value ?? rule.lastValue
  const past = value !== undefined && compareAlertThreshold(value, rule.operator, rule.threshold)
  const crossed = Date.parse(rule.firingSince ?? "")
  const pastFor = past && Number.isFinite(crossed) ? durationWords(nowMs - crossed) : null
  const extreme = readings.reduce<(typeof readings)[number] | null>(
    (best, r) => (r.value !== null && (!best || (rule.operator.startsWith(">") ? r.value > best.value! : r.value < best.value!)) ? r : best),
    null,
  )
  const began = firingBegan(rule)
  const say = `${SEVERITY_WORDS[rule.severity]}. ${
    standing === "firing" && began ? `Firing since ${clock(began, nowMs)}` : standingWords(rule, nowMs)
  }${rule.lastEvaluatedAt ? `, checked at ${clock(rule.lastEvaluatedAt, nowMs)}` : ""}.`
  const occurrences = rule.occurrences ?? []

  return (
    <section aria-label={`Alert details for ${rule.name}`}>
      <PageHead
        line={false}
        title={
          <span className={styles.titled}>
            {rule.visual ? <AlertVisualBadge visual={rule.visual} severity={rule.severity} state={quiet ? "silenced" : rule.state} size="lg" /> : null}
            {rule.name}
          </span>
        }
        say={say}
        actions={
          <>
            <GammaButton variant="quiet" onClick={onBack}>All alerts</GammaButton>
            <GammaButton variant="quiet" onClick={() => onOpenDryRun(rule)}>Try it on the past</GammaButton>
            <GammaButton onClick={() => void attempt("The quiet was not changed.", () => silenceAlertRule(rule.id, quiet ? null : 60))}>
              {quiet ? "End the quiet" : "Quiet for 1 hour"}
            </GammaButton>
            {boards[0] && onOpenDashboard ? (
              <GammaButton variant="primary" title={boards[0].title} onClick={() => openBoard(boards[0]!.id)}>See the dashboard</GammaButton>
            ) : null}
            <GammaActionMenu
              label="More for this alert"
              items={[
                { id: "check", label: checking ? "Checking" : "Check it now", disabled: checking, onSelect: () => void check() },
                { id: "edit", label: "Change the rule", onSelect: () => onEditRule(rule) },
                { id: "yaml", label: "Edit as YAML", onSelect: () => onOpenYaml(rule) },
                ...(rule.application && onOpenApplication
                  ? [{ id: "app", label: `Open ${rule.application.name}`, onSelect: () => onOpenApplication(rule.application!) }]
                  : []),
              ]}
            />
          </>
        }
      />
      {problem ? <p className={styles.problem} role="alert" style={{ marginTop: 14 }}>{problem}</p> : null}
      {drawn ? (
        <>
          <div className={styles.standing}>
            <b>{pastFor ? pastFor.replace(/ .*$/, "") : value === undefined ? "?" : value.toLocaleString("en-US", { maximumFractionDigits: 2 })}</b>
            <p>
              <span>{pastFor ? `${pastFor.replace(/^\S+ /, "").replace(/^min$/, "minutes")} past the limit` : `${rule.unit ?? ""} now`.trim()}</span>
              <span>
                {value === undefined
                  ? "No reading now"
                  : pastFor
                    ? `${withUnit(value, rule.unit)} now. It fires ${conditionWords(rule).toLowerCase()}`
                    : `It fires ${conditionWords(rule).toLowerCase()}`}
              </span>
              {extreme ? <span>{rule.operator.startsWith(">") ? "Highest" : "Lowest"} at {clock(extreme.timestampMs, nowMs)}, {withUnit(extreme.value!, rule.unit)}</span> : null}
            </p>
          </div>
          <SignalLine
            entry
            live={standing === "firing"}
            readings={readings}
            limit={rule.threshold}
            operator={rule.operator}
            unit={rule.unit}
            notes={notes}
            label={`${rule.name} over the last hour, against its limit`}
          />
        </>
      ) : (
        <div style={{ marginTop: 24 }}>
          {unread ? (
            <LineState kind="loading" entry title={`Asking ${source}`} />
          ) : (
            <LineState
              kind={read.failed || report?.error ? "failed" : "unknown"}
              entry
              title={read.failed || report?.error ? `${source} did not answer` : "Nothing to draw"}
              actions={<GammaButton loading={checking} onClick={() => void check()}>Check it now</GammaButton>}
            >
              {read.failed ?? report?.error ?? "The query answered, but with no readings over the last hour."}
            </LineState>
          )}
        </div>
      )}

      <PageBody>
        <Columns widths="minmax(0, 1.2fr) minmax(0, 1fr) minmax(0, 1fr)" style={{ marginTop: 8 }}>
          <TabbedSection
            label="What is firing and what happened"
            tabs={[
              {
                id: "together",
                label: "Firing together",
                count: occurrences.length,
                content: occurrences.length ? (
                  <>
                    <ul className={styles.list}>
                      {occurrences.map((occ) => (
                        <li key={occ.id}>
                          <span>
                            <StateMark kind={STATE_MARKS[occ.state]}><span className={styles.code}>{occ.instance}</span></StateMark>
                            <small>
                              {stateWord(occ.state)}. Seen {occ.count === 1 ? "once" : `${occ.count} times`}, {occ.suppressedCount ?? Math.max(0, occ.count - 1)} not sent again.
                              Last at {clock(occ.lastSeenAt, nowMs)}
                            </small>
                            {Object.keys(occ.labels).length ? <small>{Object.entries(occ.labels).map(([key, label]) => `${key}=${label}`).join(", ")}</small> : null}
                          </span>
                          <span className={styles.figure}>{withUnit(occ.value, rule.unit)}</span>
                          {boards[0] && onOpenDashboard ? (
                            <button
                              type="button"
                              className={styles.link}
                              aria-label={`See ${occ.instance} on ${boards[0].title}`}
                              onClick={() => openBoard(boards[0]!.id, computeIncidentFocusWindow(occ.lastSeenAt), { ...occ.labels, instance: occ.instance }, occ.labels.service ?? rule.service)}
                            >
                              See it
                            </button>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                  </>
                ) : (
                  <p className={styles.quiet}>No series is past the limit.</p>
                ),
              },
              {
                id: "history",
                label: "What happened",
                count: history.length,
                content: history.length ? (
                  <ul className={styles.list}>
                    {history.map((entry) => {
                      const ended = entry.durationMinutes ? new Date(Date.parse(entry.timestamp) + entry.durationMinutes * 60_000).toISOString() : undefined
                      const window = computeIncidentFocusWindow(entry.timestamp, ended)
                      return (
                        <li key={entry.id}>
                          <span>
                            <StateMark kind={STATE_MARKS[entry.toState]}>
                              {entry.fromState === entry.toState ? `Still ${stateWord(entry.toState).toLowerCase()}` : `${stateWord(entry.fromState)} to ${stateWord(entry.toState).toLowerCase()}`}
                              {entry.value === undefined ? "" : `, ${withUnit(entry.value, rule.unit)}`}
                              {entry.durationMinutes === undefined ? "" : `, after ${entry.durationMinutes} min`}
                            </StateMark>
                            <small>{entry.summary}</small>
                            <small>{clock(entry.timestamp, nowMs)}{entry.actor ? `, ${entry.actor}` : ""}</small>
                          </span>
                          {boards[0] && onOpenDashboard && window ? (
                            <button type="button" className={styles.link} aria-label={`See ${clock(entry.timestamp, nowMs)} on ${boards[0].title}`} onClick={() => openBoard(boards[0]!.id, window)}>
                              See it
                            </button>
                          ) : null}
                        </li>
                      )
                    })}
                  </ul>
                ) : (
                  <p className={styles.quiet}>No change on record. It has stayed as it is since the rule was written.</p>
                ),
              },
              {
                id: "reading",
                label: "Each series",
                content: report ? <RuleReading report={report} rule={rule} /> : <p className={styles.quiet}>Not read yet.</p>,
              },
              {
                id: "labels",
                label: "Labels",
                content: Object.keys(rule.labels).length ? (
                  <Facts items={Object.entries(rule.labels).map(([label, text]) => ({ label, value: text }))} />
                ) : (
                  <p className={styles.quiet}>The rule carries no labels.</p>
                ),
              },
            ]}
          />

          <TabbedSection
            label="Who is told"
            tabs={[
              {
                id: "told",
                label: "Who is told",
                content: (
                  <>
                    <ul className={styles.list}>
                      {rule.channels.map((channel) => (
                        <li key={channel}>
                          <strong>{CHANNEL_WORDS[channel]}</strong>
                          <span className={styles.quiet}>{DELIVERED_CHANNELS.includes(channel) ? "If set on the server" : "Only noted, not sent"}</span>
                        </li>
                      ))}
                      <li>
                        <strong>Charts</strong>
                        <span className={styles.quiet}>{rule.emitChartEvents ? "Marked when it fires" : "Not marked"}</span>
                        <MarkOnCharts key={rule.id} rule={rule} />
                      </li>
                    </ul>
                    <p className={styles.quiet} style={{ marginTop: 12 }}>
                      Paprika does not keep whether a message arrived. Quiet for 1 hour stops the messages; checks and history go on.
                    </p>
                  </>
                ),
              },
              { id: "message", label: "The message", content: <RuleMessage key={rule.id} rule={rule} /> },
            ]}
          />

          <TabbedSection
            label="Look into it"
            tabs={[
              {
                id: "look",
                label: "Look into it",
                content: (
                  <ul className={styles.list}>
                    {boards.map((board) => (
                      <li key={board.id}>
                        <span>
                          <strong>{board.title}</strong>
                          <small>
                            {board.charts === undefined ? "Not in this workspace" : `${board.charts} charts`}
                            {board.id === rule.dashboardId && rule.dashboardPanelId ? `, chart ${rule.dashboardPanelId}` : ""}
                            {Object.entries(board.variables).map(([key, text]) => `, ${key}=${text}`).join("")}
                          </small>
                        </span>
                        {onOpenDashboard ? <button type="button" className={styles.link} aria-label={`Open ${board.title}`} onClick={() => openBoard(board.id)}>Open</button> : null}
                      </li>
                    ))}
                    {appEvents.slice(0, 5).map((event) => {
                      const board = event.dashboardId ?? boards[0]?.id
                      return (
                        <li key={event.id}>
                          <span>
                            {event.title}
                            <small>{clock(event.timestamp, nowMs)}, {event.category}{event.tags.length ? `, ${event.tags.slice(0, 4).join(", ")}` : ""}</small>
                          </span>
                          {board && onOpenDashboard ? (
                            <button
                              type="button"
                              className={styles.link}
                              aria-label={`See ${event.title} on a dashboard`}
                              onClick={() => onOpenDashboard(board, event.application ?? rule.application, { window: computeIncidentFocusWindow(event.timestamp, event.endTimestamp), service: event.service ?? rule.service })}
                            >
                              See it
                            </button>
                          ) : null}
                        </li>
                      )
                    })}
                    {boards.length + appEvents.length === 0 ? <li className={styles.quiet}>No dashboard shows this signal, and nothing was recorded near it.</li> : null}
                  </ul>
                ),
              },
              {
                id: "todo",
                label: "What to do",
                count: rule.runbookSteps?.length ?? 0,
                content: (
                  <div className={styles.stack}>
                    {rule.runbookSteps?.length ? (
                      <ol className={styles.steps}>
                        {rule.runbookSteps.map((step, index) => (
                          <li key={`${index}-${step}`}>
                            <label>
                              <input type="checkbox" checked={Boolean(done[index])} onChange={(e) => setDone({ ...done, [index]: e.target.checked })} />
                              <span>{step}</span>
                            </label>
                          </li>
                        ))}
                      </ol>
                    ) : (
                      <p className={styles.quiet}>No steps are written down for this rule.</p>
                    )}
                    {rule.runbookUrl ? (
                      <div className={styles.actions}>
                        <a href={rule.runbookUrl} target="_blank" rel="noreferrer" className={styles.code}>{rule.runbookUrl}</a>
                        <GammaButton
                          size="sm"
                          onClick={() => {
                            void navigator.clipboard?.writeText(rule.runbookUrl!).then(() => {
                              setCopied(true)
                              window.setTimeout(() => setCopied(false), 1500)
                            })
                          }}
                        >
                          {copied ? "Copied" : "Copy"}
                        </GammaButton>
                      </div>
                    ) : null}
                  </div>
                ),
              },
              {
                id: "rule",
                label: "The rule",
                content: (
                  <>
                    {rule.lastError ? <p className={styles.problem} style={{ marginBottom: 12 }}>The last check failed. {rule.lastError}</p> : null}
                    <RuleFacts
                      rule={rule}
                      source={source}
                      dashboard={rule.dashboardId && boards[0]?.title}
                      onOpenApplication={onOpenApplication}
                      onOpenDashboard={onOpenDashboard && rule.dashboardId ? () => openBoard(rule.dashboardId!) : undefined}
                    />
                    <p className={styles.quiet} style={{ marginTop: 12 }}>Kept as <span className={styles.code}>{rule.id}</span></p>
                  </>
                ),
              },
              ...(rule.application
                ? [{
                    id: "application",
                    label: "Application",
                    content: application ? (
                      <AlertApplication app={application} />
                    ) : (
                      <p className={styles.quiet}>How {rule.application.name} stands was not reported here. Open the application to see it.</p>
                    ),
                  }]
                : []),
            ]}
          />
        </Columns>
      </PageBody>
    </section>
  )
}
