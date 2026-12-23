"use client"

import { useEffect, useMemo, useState } from "react"
import { ListFilter, Plus } from "lucide-react"
import { AlertDetailView } from "./alert-detail-view"
import { collectAlertTagCounts, groupAlertRules, type AlertGroupByMode } from "./alert-grouping"
import type { AlertRuleTestReport } from "./alert-testing"
import { isAlertSilenced, type AlertRule, type AlertSeverity } from "./alerting"
import { alertsSentence, SEVERITY_WORDS, standingOf, viewOf, type AlertStanding, type AlertView } from "./alerts/alert-words"
import { AlertPastView } from "./alerts/alert-past-view"
import { AlertRuleForm } from "./alerts/alert-rule-form"
import { AlertTable } from "./alerts/alert-table"
import { AlertYamlView } from "./alerts/alert-yaml-view"
import { RuleCloser } from "./alerts/rule-closer"
import {
  alertRuleMatchesApplication,
  formatApplicationRef,
  parseApplicationRef,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "./application-unification"
import { GammaActionMenu, type GammaActionMenuItem } from "./gamma/action-menu"
import { GammaButton } from "./gamma/button"
import { GammaConfirmation, useConfirmation } from "./gamma/confirmation"
import { computeIncidentFocusWindow } from "./incident-focus"
import { CountedTabs, LineRule, LineState, PageBody, PageHead } from "./page/page"
import { Field, Fields } from "./page/parts"
import { isBuiltInSample } from "./sample-workspace"
import type { Dashboard, Provider } from "./schema"
import type { ObservationWindow } from "./time-window"
import { SampleOperationsProvider, useWorkspaceOperations } from "./workspace-events-context"
import "./lazy-style-boundary.css?alerts"
import styles from "./alerts/alerts.module.css"

const GROUPINGS: { value: AlertGroupByMode; label: string }[] = [
  { value: "none", label: "Not grouped" },
  { value: "application", label: "By application" },
  { value: "severity", label: "By how much it matters" },
  { value: "team", label: "By owner" },
  { value: "tag", label: "By tag" },
]

const STANDINGS: { value: AlertStanding; label: string }[] = [
  { value: "firing", label: "Firing" },
  { value: "close", label: "Close to firing" },
  { value: "failed", label: "Can't be checked" },
  { value: "fine", label: "Fine" },
  { value: "quiet", label: "Quiet" },
  { value: "off", label: "Off" },
]

const NO_FILTER = { application: "all", tag: "all", severity: "all", standing: "all" }

/** What the view shows: the list, or one of the pages that opens from it. */
type Page = { kind: "list" } | { kind: "form"; ruleId?: string } | { kind: "yaml"; ruleId?: string } | { kind: "past"; ruleId?: string }

export interface AlertingViewProps {
  providers: Provider[]
  applications?: readonly ApplicationRef[]
  applicationSummaries?: readonly PaprikaApplicationSummary[]
  dashboards?: readonly Dashboard[]
  initialApplicationFilter?: ApplicationRef | null
  initialSelectedAlertId?: string | null
  onSelectedAlertChange?: (alertId: string | null) => void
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
  onClose?: () => void
}

export function AlertingView(props: AlertingViewProps) {
  if (!isBuiltInSample(props.providers)) return <Alerts {...props} />
  return (
    <SampleOperationsProvider>
      <Alerts {...props} />
    </SampleOperationsProvider>
  )
}

function Alerts({
  providers,
  applications = [],
  applicationSummaries,
  dashboards = [],
  initialApplicationFilter,
  initialSelectedAlertId,
  onSelectedAlertChange,
  onOpenApplication,
  onOpenDashboard,
  onClose,
}: AlertingViewProps) {
  const {
    alertRules,
    alertRulesStatus,
    reloadAlertRules,
    deleteAlertRule,
    silenceAlertRule,
    evaluateAlertRule,
    testAlertRule,
    evaluateAllAlertRules,
  } = useWorkspaceOperations()
  const confirmation = useConfirmation()

  const [selectedRuleId, setSelectedRuleId] = useState<string | null>(initialSelectedAlertId ?? null)
  const [prevInitialSelectedAlertId, setPrevInitialSelectedAlertId] = useState(initialSelectedAlertId)
  if (initialSelectedAlertId !== prevInitialSelectedAlertId) {
    setPrevInitialSelectedAlertId(initialSelectedAlertId)
    setSelectedRuleId(initialSelectedAlertId ?? null)
  }
  useEffect(() => {
    onSelectedAlertChange?.(selectedRuleId)
  }, [selectedRuleId, onSelectedAlertChange])

  const [page, setPage] = useState<Page>({ kind: "list" })
  const [view, setView] = useState<AlertView>("all")
  const [search, setSearch] = useState("")
  const [filter, setFilter] = useState(() => ({
    ...NO_FILTER,
    application: initialApplicationFilter ? formatApplicationRef(initialApplicationFilter) : "all",
  }))
  const [filterOpen, setFilterOpen] = useState(Boolean(initialApplicationFilter))
  const [groupBy, setGroupBy] = useState<AlertGroupByMode>("none")
  const [openId, setOpenId] = useState<string | null>(null)
  const [reports, setReports] = useState<Record<string, AlertRuleTestReport>>({})
  const [readingId, setReadingId] = useState<string | null>(null)
  const [checkingAll, setCheckingAll] = useState(false)
  const [problem, setProblem] = useState("")
  const [nowMs, setNowMs] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNowMs(Date.now()), 30_000)
    return () => window.clearInterval(timer)
  }, [])
  // A rule that was read after the last tick would otherwise lie in the future.
  const now = Math.max(nowMs, ...alertRules.map((rule) => Date.parse(rule.lastEvaluatedAt ?? "") || 0))

  const tags = useMemo(() => collectAlertTagCounts(alertRules), [alertRules])
  const filtersOn = Object.values(filter).filter((value) => value !== "all").length
  const found = useMemo(() => {
    const needle = search.trim().toLowerCase()
    const application = filter.application === "all" ? undefined : parseApplicationRef(filter.application)
    return alertRules.filter((rule) => {
      if (application && !alertRuleMatchesApplication(rule, application)) return false
      if (filter.tag !== "all" && !(rule.tags ?? []).includes(filter.tag)) return false
      if (filter.severity !== "all" && rule.severity !== filter.severity) return false
      if (filter.standing !== "all" && standingOf(rule, now) !== filter.standing) return false
      if (!needle) return true
      return [
        rule.name,
        rule.description,
        rule.owner,
        rule.service,
        rule.application && formatApplicationRef(rule.application),
        rule.query,
        providers.find((p) => p.id === rule.providerId)?.name ?? rule.providerId,
        SEVERITY_WORDS[rule.severity],
        ...(rule.tags ?? []),
        ...rule.channels,
      ].join(" ").toLowerCase().includes(needle)
    })
  }, [alertRules, filter, now, providers, search])
  const inView = (candidate: AlertView) => found.filter((rule) => candidate === "all" || viewOf(standingOf(rule, now)) === candidate)
  const views = [
    { value: "all" as const, label: "All", count: found.length },
    { value: "needs" as const, label: "Needs you", count: inView("needs").length },
    { value: "fine" as const, label: "Fine", count: inView("fine").length },
    { value: "quiet" as const, label: "Quiet", count: inView("quiet").length },
    { value: "unchecked" as const, label: "Not checked yet", count: inView("unchecked").length },
  ].filter((option) => option.value !== "unchecked" || option.count > 0)
  const groups = groupAlertRules(inView(view), groupBy, now)

  const openPage = (next: Page) => {
    setSelectedRuleId(null)
    setPage(next)
  }
  const ruleById = (id?: string) => alertRules.find((rule) => rule.id === id)

  /** Runs one act on a rule and says so in plain words when it is refused. */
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

  async function read(rule: AlertRule) {
    setReadingId(rule.id)
    await attempt(`${rule.name} could not be read.`, async () => {
      const report = await testAlertRule(rule)
      setReports((current) => ({ ...current, [rule.id]: report }))
    })
    setReadingId(null)
  }

  function lookCloser(rule: AlertRule) {
    setOpenId((current) => (current === rule.id ? null : rule.id))
    if (openId !== rule.id && !reports[rule.id]) void read(rule)
  }

  function openDashboardFor(rule: AlertRule) {
    if (!rule.dashboardId) return
    onOpenDashboard?.(rule.dashboardId, rule.application, {
      window: computeIncidentFocusWindow(rule.firingSince ?? rule.lastEvaluatedAt),
      service: rule.service,
    })
  }

  async function remove(rule: AlertRule) {
    const yes = await confirmation.ask({
      title: `Delete ${rule.name}?`,
      description: "The rule and its record of firings go. Nobody is told about this signal any more.",
      action: "Delete the rule",
    })
    if (yes) await attempt("The rule was not deleted.", () => deleteAlertRule(rule.id))
  }

  function menuFor(rule: AlertRule): GammaActionMenuItem[] {
    const quiet = isAlertSilenced(rule, now) || rule.state === "silenced"
    return [
      { id: "closer", label: openId === rule.id ? "Close it" : "Look closer", onSelect: () => lookCloser(rule) },
      { id: "check", label: "Check it now", onSelect: () => void attempt("The rule was not checked.", () => evaluateAlertRule(rule)) },
      {
        id: "quiet",
        label: quiet ? "End the quiet" : "Quiet for 1 hour",
        onSelect: () => void attempt("The quiet was not changed.", () => silenceAlertRule(rule.id, quiet ? null : 60)),
      },
      { id: "past", label: "Try it on the past", onSelect: () => openPage({ kind: "past", ruleId: rule.id }) },
      { id: "edit", label: "Change the rule", onSelect: () => openPage({ kind: "form", ruleId: rule.id }) },
      { id: "yaml", label: "Edit as YAML", onSelect: () => openPage({ kind: "yaml", ruleId: rule.id }) },
      ...(rule.application && onOpenApplication ? [{ id: "app", label: "Open the application", onSelect: () => onOpenApplication(rule.application!) }] : []),
      ...(rule.dashboardId && onOpenDashboard ? [{ id: "dashboard", label: "Open the dashboard", onSelect: () => openDashboardFor(rule) }] : []),
      { id: "delete", label: "Delete the rule", danger: true, onSelect: () => void remove(rule) },
    ]
  }

  const selectedRule = ruleById(selectedRuleId ?? undefined)
  if (selectedRule) {
    return (
      <AlertDetailView
        rule={selectedRule}
        providers={providers}
        dashboards={dashboards}
        applicationSummaries={applicationSummaries}
        initialReport={reports[selectedRule.id]}
        onBack={() => {
          setSelectedRuleId(null)
          setFilter(NO_FILTER)
        }}
        onEditRule={(rule) => openPage({ kind: "form", ruleId: rule.id })}
        onOpenYaml={(rule) => openPage({ kind: "yaml", ruleId: rule.id })}
        onOpenDryRun={(rule) => openPage({ kind: "past", ruleId: rule.id })}
        onOpenApplication={onOpenApplication}
        onOpenDashboard={onOpenDashboard}
      />
    )
  }

  const back = () => setPage({ kind: "list" })
  const filterApplication = filter.application === "all" ? undefined : filter.application
  if (page.kind === "form") {
    return (
      <section aria-label="Alerting and notification rules">
        <AlertRuleForm
          key={page.ruleId ?? "new"}
          rule={ruleById(page.ruleId)}
          providers={providers}
          applications={applications}
          dashboards={dashboards}
          application={filterApplication}
          report={page.ruleId ? reports[page.ruleId] : undefined}
          onCancel={back}
          onSaved={(rule) => {
            back()
            void attempt("The rule is saved, but it could not be checked.", () => evaluateAlertRule(rule))
          }}
        />
      </section>
    )
  }
  if (page.kind === "yaml") {
    return (
      <section aria-label="Alert YAML configuration">
        <AlertYamlView
          key={page.ruleId ?? "all"}
          ruleId={page.ruleId}
          providers={providers}
          dashboards={dashboards}
          application={(filterApplication ? parseApplicationRef(filterApplication) : undefined) ?? applications[0]}
          onBack={back}
        />
      </section>
    )
  }
  if (page.kind === "past") {
    return (
      <section aria-label="Alerting and notification rules">
        <AlertPastView ruleId={page.ruleId} providers={providers} onBack={back} />
      </section>
    )
  }

  const unknown = alertRulesStatus !== "ready"
  return (
    <section aria-label="Alerting and notification rules">
      <GammaConfirmation request={confirmation.request} onResolve={confirmation.resolve} />
      <PageHead
        title="Alerts"
        line={false}
        say={alertRulesStatus === "loading" ? "Reading the rules." : unknown ? "The rules can't be read right now, so this says nothing about what is firing." : alertsSentence(alertRules, now)}
        actions={
          <>
            {onClose ? <GammaButton variant="quiet" onClick={onClose}>Dashboards</GammaButton> : null}
            <GammaButton variant="quiet" disabled={alertRules.length === 0} onClick={() => setPage({ kind: "past" })}>Try a rule on the past</GammaButton>
            <GammaActionMenu
              label="More for alerts"
              items={[
                {
                  id: "check-all",
                  label: checkingAll ? "Checking every rule" : "Check every rule now",
                  disabled: checkingAll || alertRules.length === 0,
                  onSelect: () => {
                    setCheckingAll(true)
                    void attempt("Not every rule was checked.", evaluateAllAlertRules).finally(() => setCheckingAll(false))
                  },
                },
                { id: "yaml", label: "Edit as YAML", onSelect: () => setPage({ kind: "yaml" }) },
              ]}
            />
            <GammaButton variant="primary" onClick={() => setPage({ kind: "form" })}>
              <Plus size={16} aria-hidden="true" /> New rule
            </GammaButton>
          </>
        }
      />
      {unknown || alertRules.length === 0 ? (
        <div style={{ marginTop: 24 }}>
          {alertRulesStatus === "loading" ? (
            <LineState kind="loading" entry title="Reading the rules" />
          ) : unknown ? (
            <LineState kind="failed" entry title="The line stops here" actions={<GammaButton onClick={reloadAlertRules}>Try again</GammaButton>}>
              Paprika can&apos;t list your rules right now. If the server is up, it keeps checking them and people still get told.
            </LineState>
          ) : (
            <LineState
              kind="empty"
              entry
              title="No rules yet"
              actions={
                <>
                  <GammaButton onClick={() => setPage({ kind: "form" })}>Write one</GammaButton>
                  <GammaButton variant="quiet" onClick={() => setPage({ kind: "yaml" })}>Paste YAML</GammaButton>
                </>
              }
            >
              A rule watches one signal and tells people when it passes a limit.
            </LineState>
          )}
        </div>
      ) : (
        <>
          <div className={styles.bar}>
            <CountedTabs label="Alert views" value={view} options={views} onChange={setView} />
            <div className={styles.tools}>
              <GammaButton variant="quiet" aria-expanded={filterOpen} onClick={() => setFilterOpen((open) => !open)}>
                <ListFilter size={16} aria-hidden="true" /> {filtersOn ? `Filter, ${filtersOn} on` : "Filter"}
              </GammaButton>
              <select aria-label="Group alert rules" value={groupBy} onChange={(e) => setGroupBy(e.target.value as AlertGroupByMode)}>
                {GROUPINGS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
              </select>
              <input type="search" aria-label="Find alert rules" placeholder="Name, tag, owner or query" value={search} onChange={(e) => setSearch(e.target.value)} />
            </div>
          </div>
          {filterOpen ? (
            <div className={styles.filters}>
              <Fields>
                <Field label="Application">
                  <select aria-label="Filter by application" value={filter.application} onChange={(e) => setFilter({ ...filter, application: e.target.value })}>
                    <option value="all">All of them</option>
                    {[...new Set([
                      ...applications.map(formatApplicationRef),
                      ...alertRules.flatMap((rule) => (rule.application ? [formatApplicationRef(rule.application)] : [])),
                      ...(filterApplication ? [filterApplication] : []),
                    ])].sort().map((key) => <option key={key} value={key}>{key}</option>)}
                  </select>
                </Field>
                <Field label="State">
                  <select aria-label="Filter by state" value={filter.standing} onChange={(e) => setFilter({ ...filter, standing: e.target.value })}>
                    <option value="all">Any</option>
                    {STANDINGS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                  </select>
                </Field>
                <Field label="Matters">
                  <select aria-label="Filter by how much it matters" value={filter.severity} onChange={(e) => setFilter({ ...filter, severity: e.target.value })}>
                    <option value="all">Any</option>
                    {(["critical", "warning", "info"] satisfies AlertSeverity[]).map((severity) => <option key={severity} value={severity}>{SEVERITY_WORDS[severity]}</option>)}
                  </select>
                </Field>
                <Field label="Tag">
                  <select aria-label="Filter by tag" value={filter.tag} onChange={(e) => setFilter({ ...filter, tag: e.target.value })}>
                    <option value="all">Any</option>
                    {tags.map((item) => <option key={item.tag} value={item.tag}>{item.tag} ({item.count})</option>)}
                  </select>
                </Field>
              </Fields>
            </div>
          ) : null}
          <LineRule className={styles.line} />
          {problem ? <p className={styles.problem} role="alert" style={{ marginTop: 14 }}>{problem}</p> : null}
          <PageBody style={{ paddingTop: 0 }}>
            {inView(view).length === 0 ? (
              <div style={{ paddingTop: 28 }} className={styles.stack}>
                <p className={styles.plain}>{filtersOn || search.trim() ? "No rule matches." : "No rule is here now."}</p>
                <div>
                  <GammaButton
                    onClick={() => {
                      setView("all")
                      setSearch("")
                      setFilter(NO_FILTER)
                    }}
                  >
                    Show all
                  </GammaButton>
                </div>
              </div>
            ) : (
              <AlertTable
                groups={groups}
                grouped={groupBy !== "none"}
                nowMs={now}
                openId={openId}
                onOpen={(rule) => setSelectedRuleId(rule.id)}
                menuFor={menuFor}
                closer={(rule) => (
                  <RuleCloser
                    rule={rule}
                    source={providers.find((p) => p.id === rule.providerId)?.name ?? rule.providerId}
                    dashboard={rule.dashboardId && (dashboards.find((d) => d.id === rule.dashboardId)?.title ?? rule.dashboardId)}
                    report={reports[rule.id]}
                    reading={readingId === rule.id}
                    onRead={() => void read(rule)}
                    onTryPast={() => setPage({ kind: "past", ruleId: rule.id })}
                    onOpenApplication={onOpenApplication}
                    onOpenDashboard={onOpenDashboard ? () => openDashboardFor(rule) : undefined}
                    onTag={(tag) => {
                      setFilter({ ...filter, tag })
                      setFilterOpen(true)
                    }}
                  />
                )}
              />
            )}
            <div className={styles.foot}>
              <p>Paprika sends to Slack and to a webhook once their addresses are set on the server. PagerDuty and email are only noted on a rule.</p>
              <button type="button" className={styles.link} onClick={() => setPage({ kind: "yaml" })}>Edit as YAML</button>
            </div>
          </PageBody>
        </>
      )}
    </section>
  )
}
