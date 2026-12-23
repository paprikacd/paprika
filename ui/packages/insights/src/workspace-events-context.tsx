"use client"

import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react"
import type { InsightsClient } from "./client"
import type { RecordedEvent } from "./annotation-events"
import {
  filterStoredEvents,
  normalizeStoredEvent,
  sortStoredEvents,
  toRecordedEvents,
  type StoredEvent,
  type StoredEventDraft,
  type WorkspaceEventCategory,
} from "./workspace-events-core"
import { alertRulesToChartEvents } from "./alert-events-bridge"
import type { AlertRule, AlertRuleDraft } from "./alerting"
import type { AlertRuleTestReport } from "./alert-testing"
import { DEFAULT_TARGET_POINTS, queryStep } from "./query-step"
import type { Dashboard, QueryResult } from "./schema"
import type { ObservationWindow } from "./time-window"
import type { ApplicationRef } from "./application-matching"

const LOCAL_EVENTS_FALLBACK_KEY = "paprika-insights-events-fallback-v1"
const LOCAL_ALERTS_FALLBACK_KEY = "paprika-insights-alerts-fallback-v1"

export interface WorkspaceOperationsContextValue {
  events: StoredEvent[]
  /** Events already filtered for the active dashboard (global + dashboard-scoped + firing alert events) and visibility toggle. */
  activeChartEvents: RecordedEvent[]
  showChartEvents: boolean
  setShowChartEvents: (visible: boolean) => void
  hiddenCategories: ReadonlySet<WorkspaceEventCategory>
  toggleCategoryFilter: (category: WorkspaceEventCategory) => void
  saveEvent: (draft: StoredEventDraft) => Promise<StoredEvent>
  deleteEvent: (id: string) => Promise<void>
  alertRules: AlertRule[]
  /** Whether the rules could be read. After a failure `alertRules` is empty, which says nothing about how things stand. */
  alertRulesStatus: "loading" | "ready" | "failed"
  reloadAlertRules: () => void
  firingAlertCount: number
  saveAlertRule: (rule: AlertRule) => Promise<AlertRule>
  deleteAlertRule: (id: string) => Promise<void>
  silenceAlertRule: (id: string, minutes: number | null) => Promise<void>
  evaluateAlertRule: (rule: AlertRule) => Promise<AlertRule>
  testAlertRule: (ruleOrDraft: AlertRule | AlertRuleDraft) => Promise<AlertRuleTestReport>
  evaluateAllAlertRules: () => Promise<void>
  /** What a rule's query read over the last `hours`, from its source. Rejects when the source does. */
  readAlertRulePast: (rule: AlertRule, hours: number, signal?: AbortSignal) => Promise<QueryResult>
  /** Optional dashboard & application metadata plus focus/navigation handlers for chart tooltips & incident cards. */
  dashboards: readonly Dashboard[]
  applications: readonly ApplicationRef[]
  onFocusTimeWindow?: (window: ObservationWindow) => void
  onOpenEventDashboard?: (event: RecordedEvent | StoredEvent, dashboardId?: string) => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
}

const NOOP_CONTEXT: WorkspaceOperationsContextValue = {
  events: [],
  activeChartEvents: [],
  showChartEvents: true,
  setShowChartEvents: () => {},
  hiddenCategories: new Set(),
  toggleCategoryFilter: () => {},
  saveEvent: async (draft) => normalizeStoredEvent(draft),
  deleteEvent: async () => {},
  alertRules: [],
  alertRulesStatus: "ready",
  reloadAlertRules: () => {},
  firingAlertCount: 0,
  saveAlertRule: async (rule) => rule,
  deleteAlertRule: async () => {},
  silenceAlertRule: async () => {},
  evaluateAlertRule: async (rule) => rule,
  testAlertRule: async (ruleOrDraft) => {
    const { evaluateAlertRuleDetailed } = await import("./alert-testing")
    return evaluateAlertRuleDetailed(ruleOrDraft, {}, 1)
  },
  evaluateAllAlertRules: async () => {},
  readAlertRulePast: async () => ({}),
  dashboards: [],
  applications: [],
}

const WorkspaceOperationsContext = createContext<WorkspaceOperationsContextValue | null>(null)

export function useWorkspaceOperations(): WorkspaceOperationsContextValue {
  return useContext(WorkspaceOperationsContext) ?? NOOP_CONTEXT
}

async function readLocalFallbackAsync<T>(key: string, loadSeed: () => Promise<T[]>): Promise<T[]> {
  if (typeof window !== "undefined") {
    try {
      const raw = window.localStorage.getItem(key)
      if (raw) {
        const parsed = JSON.parse(raw)
        if (Array.isArray(parsed)) return parsed as T[]
      }
    } catch {
      // Ignore restricted storage
    }
  }
  return loadSeed()
}

function writeLocalFallback<T>(key: string, items: T[]): void {
  if (typeof window === "undefined") return
  try {
    window.localStorage.setItem(key, JSON.stringify(items))
  } catch {
    // Ignore restricted storage
  }
}

export interface WorkspaceOperationsProviderProps {
  client: InsightsClient
  dashboardId?: string
  coveredApplications?: readonly { namespace: string; name: string }[]
  dashboards?: readonly Dashboard[]
  applications?: readonly ApplicationRef[]
  onFocusTimeWindow?: (window: ObservationWindow) => void
  onOpenEventDashboard?: (event: RecordedEvent | StoredEvent, dashboardId?: string) => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  children: ReactNode
}

function computeActiveChartEvents(
  showChartEvents: boolean,
  events: readonly StoredEvent[],
  alertRules: readonly AlertRule[],
  hiddenCategories: ReadonlySet<WorkspaceEventCategory>,
  dashboardId?: string,
  coveredApplications?: readonly { namespace: string; name: string }[],
): RecordedEvent[] {
  if (!showChartEvents) return []
  const alertEvents = alertRulesToChartEvents(alertRules)
  const combined = [...events, ...alertEvents]
  const visibleCategories = (
    ["deployment", "release", "incident", "alert", "maintenance", "annotation"] as WorkspaceEventCategory[]
  ).filter((cat) => !hiddenCategories.has(cat))
  if (visibleCategories.length === 0) return []
  const filtered = filterStoredEvents(combined, {
    dashboardId,
    coveredApplications,
    categories: visibleCategories,
    includeGlobal: true,
  })
  return toRecordedEvents(filtered)
}

function ScopedWorkspaceOperationsProvider({
  parent,
  dashboardId,
  coveredApplications,
  dashboards,
  applications,
  onFocusTimeWindow,
  onOpenEventDashboard,
  onOpenApplication,
  onOpenAlert,
  children,
}: {
  parent: WorkspaceOperationsContextValue
  dashboardId?: string
  coveredApplications?: readonly { namespace: string; name: string }[]
  dashboards?: readonly Dashboard[]
  applications?: readonly ApplicationRef[]
  onFocusTimeWindow?: (window: ObservationWindow) => void
  onOpenEventDashboard?: (event: RecordedEvent | StoredEvent, dashboardId?: string) => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  children: ReactNode
}) {
  const activeChartEvents = useMemo(
    () =>
      computeActiveChartEvents(
        parent.showChartEvents,
        parent.events,
        parent.alertRules,
        parent.hiddenCategories,
        dashboardId,
        coveredApplications,
      ),
    [parent.showChartEvents, parent.events, parent.alertRules, parent.hiddenCategories, dashboardId, coveredApplications],
  )

  const resolvedDashboards = dashboards && dashboards.length > 0 ? dashboards : parent.dashboards
  const resolvedApplications = applications && applications.length > 0 ? applications : parent.applications
  const resolvedFocusTimeWindow = onFocusTimeWindow ?? parent.onFocusTimeWindow
  const resolvedOpenEventDashboard = onOpenEventDashboard ?? parent.onOpenEventDashboard
  const resolvedOpenApplication = onOpenApplication ?? parent.onOpenApplication
  const resolvedOpenAlert = onOpenAlert ?? parent.onOpenAlert

  const value = useMemo<WorkspaceOperationsContextValue>(
    () => ({
      ...parent,
      activeChartEvents,
      dashboards: resolvedDashboards,
      applications: resolvedApplications,
      onFocusTimeWindow: resolvedFocusTimeWindow,
      onOpenEventDashboard: resolvedOpenEventDashboard,
      onOpenApplication: resolvedOpenApplication,
      onOpenAlert: resolvedOpenAlert,
    }),
    [
      parent,
      activeChartEvents,
      resolvedDashboards,
      resolvedApplications,
      resolvedFocusTimeWindow,
      resolvedOpenEventDashboard,
      resolvedOpenApplication,
      resolvedOpenAlert,
    ],
  )

  return <WorkspaceOperationsContext.Provider value={value}>{children}</WorkspaceOperationsContext.Provider>
}

function RootWorkspaceOperationsProvider({
  client,
  dashboardId,
  coveredApplications,
  dashboards = [],
  applications = [],
  onFocusTimeWindow,
  onOpenEventDashboard,
  onOpenApplication,
  onOpenAlert,
  children,
}: WorkspaceOperationsProviderProps) {
  const [events, setEvents] = useState<StoredEvent[]>([])
  const [alertRules, setAlertRules] = useState<AlertRule[]>([])
  const [alertRulesStatus, setAlertRulesStatus] = useState<"loading" | "ready" | "failed">("loading")
  const [showChartEvents, setShowChartEvents] = useState(true)
  const [hiddenCategories, setHiddenCategories] = useState<Set<WorkspaceEventCategory>>(() => new Set())

  useEffect(() => {
    const controller = new AbortController()
    const loadDefaultEvents = () => import("./workspace-events").then((m) => m.createDefaultWorkspaceEvents())
    const loadDefaultAlerts = () => import("./alerting").then((m) => m.createDefaultAlertRules())
    // Live backend clients (providing listEvents / listAlertRules) never fall back to
    // synthetic demo rules or events when the server returns an empty list or errors.
    const loadEvents = client.listEvents
      ? client.listEvents(controller.signal).catch(() => [])
      : readLocalFallbackAsync(LOCAL_EVENTS_FALLBACK_KEY, loadDefaultEvents)
    const loadAlerts = client.listAlertRules
      ? client.listAlertRules(controller.signal).catch(() => null)
      : readLocalFallbackAsync(LOCAL_ALERTS_FALLBACK_KEY, loadDefaultAlerts)

    void Promise.all([loadEvents, loadAlerts]).then(([loadedEvents, loadedRules]) => {
      if (controller.signal.aborted) return
      setEvents(sortStoredEvents(loadedEvents))
      setAlertRules(loadedRules ?? [])
      setAlertRulesStatus(loadedRules ? "ready" : "failed")
    })

    return () => controller.abort()
  }, [client])

  const reloadAlertRules = useCallback(() => {
    if (!client.listAlertRules) return
    setAlertRulesStatus("loading")
    client.listAlertRules().then(
      (rules) => {
        setAlertRules(rules)
        setAlertRulesStatus("ready")
      },
      () => setAlertRulesStatus("failed"),
    )
  }, [client])

  const saveEvent = useCallback(
    async (draft: StoredEventDraft): Promise<StoredEvent> => {
      const normalized = normalizeStoredEvent(draft)
      let persisted = normalized
      if (client.saveEvent) {
        try {
          persisted = await client.saveEvent(normalized)
        } catch {
          // Keep optimistic local persistence if backend route is not yet mounted
        }
      }
      setEvents((current) => {
        const next = sortStoredEvents([persisted, ...current.filter((item) => item.id !== persisted.id)])
        if (!client.saveEvent) writeLocalFallback(LOCAL_EVENTS_FALLBACK_KEY, next)
        return next
      })
      return persisted
    },
    [client],
  )

  const deleteEvent = useCallback(
    async (id: string): Promise<void> => {
      if (client.deleteEvent) {
        try {
          await client.deleteEvent(id)
        } catch {
          // Proceed with local removal
        }
      }
      setEvents((current) => {
        const next = current.filter((item) => item.id !== id)
        if (!client.deleteEvent) writeLocalFallback(LOCAL_EVENTS_FALLBACK_KEY, next)
        return next
      })
    },
    [client],
  )

  const saveAlertRule = useCallback(
    async (rule: AlertRule): Promise<AlertRule> => {
      // A refused save rejects: a rule that only this page knows would never be checked.
      const persisted = client.saveAlertRule ? await client.saveAlertRule(rule) : rule
      setAlertRules((current) => {
        const idx = current.findIndex((item) => item.id === persisted.id)
        const next =
          idx >= 0
            ? current.map((item) => (item.id === persisted.id ? persisted : item))
            : [persisted, ...current]
        if (!client.saveAlertRule) writeLocalFallback(LOCAL_ALERTS_FALLBACK_KEY, next)
        return next
      })
      return persisted
    },
    [client],
  )

  const deleteAlertRule = useCallback(
    async (id: string): Promise<void> => {
      if (client.deleteAlertRule) await client.deleteAlertRule(id)
      setAlertRules((current) => {
        const next = current.filter((item) => item.id !== id)
        if (!client.deleteAlertRule) writeLocalFallback(LOCAL_ALERTS_FALLBACK_KEY, next)
        return next
      })
    },
    [client],
  )

  const silenceAlertRule = useCallback(
    async (id: string, minutes: number | null): Promise<void> => {
      if (client.silenceAlertRule) {
        const persisted = await client.silenceAlertRule(id, minutes)
        setAlertRules((current) =>
          current.map((item) => (item.id === persisted.id ? persisted : item)),
        )
        return
      }
      const target = alertRules.find((rule) => rule.id === id)
      if (!target) return
      const nowIso = new Date().toISOString()
      const silencedUntil = minutes && minutes > 0 ? new Date(Date.now() + minutes * 60_000).toISOString() : undefined
      const nextState = silencedUntil ? "silenced" : target.firingSince ? "firing" : "normal"
      const historyEntry = {
        id: `hist-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        timestamp: nowIso,
        fromState: target.state,
        toState: nextState as AlertRule["state"],
        value: target.lastValue,
        summary: silencedUntil
          ? `Silenced for ${minutes}m by operator.`
          : "Silence cleared; alert notifications resumed.",
        actor: "ops@paprika.local",
      }
      const updated: AlertRule = {
        ...target,
        silencedUntil,
        state: nextState,
        history: [historyEntry, ...(target.history ?? [])].slice(0, 30),
      }
      await saveAlertRule(updated)
    },
    [client, alertRules, saveAlertRule],
  )

  const evaluateAlertRule = useCallback(
    async (rule: AlertRule): Promise<AlertRule> => {
      if (client.evaluateAlertRule) {
        const persisted = await client.evaluateAlertRule(rule.id)
        setAlertRules((current) => {
          const exists = current.some((item) => item.id === persisted.id)
          return exists
            ? current.map((item) => (item.id === persisted.id ? persisted : item))
            : [persisted, ...current]
        })
        if (persisted.emitChartEvents && client.listEvents) {
          void client.listEvents().then((refreshed) => setEvents(sortStoredEvents(refreshed))).catch(() => {})
        }
        return persisted
      }
      const endSec = Math.floor(Date.now() / 1000)
      const startSec = endSec - 3600
      const controller = new AbortController()
      try {
        const result = await client.query(
          {
            providerId: rule.providerId,
            query: rule.query,
            kind: rule.kind,
            start: startSec,
            end: endSec,
            step: queryStep(endSec - startSec, DEFAULT_TARGET_POINTS),
          },
          controller.signal,
        )
        const { evaluateAlertRuleAgainstResult } = await import("./alerting")
        const outcome = evaluateAlertRuleAgainstResult(rule, result, Date.now())
        const historyEntry = {
          id: `hist-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
          timestamp: outcome.evaluatedAt,
          fromState: rule.state,
          toState: outcome.state,
          value: outcome.value,
          summary: outcome.summary,
          actor: "paprika-evaluator",
        }
        const updated: AlertRule = {
          ...rule,
          state: outcome.state,
          lastValue: outcome.value,
          lastSeries: outcome.seriesName,
          lastEvaluatedAt: outcome.evaluatedAt,
          firingSince: outcome.breached ? outcome.firingSince : undefined,
          lastError: undefined,
          history: [historyEntry, ...(rule.history ?? [])].slice(0, 30),
        }
        return await saveAlertRule(updated)
      } catch (err) {
        const updated: AlertRule = {
          ...rule,
          lastEvaluatedAt: new Date().toISOString(),
          lastError: err instanceof Error ? err.message : "Evaluation failed.",
        }
        return await saveAlertRule(updated)
      }
    },
    [client, saveAlertRule],
  )

  const testAlertRule = useCallback(
    async (ruleOrDraft: AlertRule | AlertRuleDraft): Promise<AlertRuleTestReport> => {
      if (client.testAlertRule) {
        return await client.testAlertRule(ruleOrDraft)
      }
      const endSec = Math.floor(Date.now() / 1000)
      const startSec = endSec - 3600
      const controller = new AbortController()
      const started = typeof performance !== "undefined" ? performance.now() : 0
      try {
        const result = await client.query(
          {
            providerId: ruleOrDraft.providerId,
            query: ruleOrDraft.query,
            kind: ruleOrDraft.kind,
            start: startSec,
            end: endSec,
            step: queryStep(endSec - startSec, DEFAULT_TARGET_POINTS),
          },
          controller.signal,
        )
        const { evaluateAlertRuleDetailed } = await import("./alert-testing")
        const durationMs = typeof performance !== "undefined" ? performance.now() - started : 12
        return evaluateAlertRuleDetailed(ruleOrDraft, result, durationMs, Date.now())
      } catch (err) {
        const { evaluateAlertRuleDetailed } = await import("./alert-testing")
        const durationMs = typeof performance !== "undefined" ? performance.now() - started : 12
        const fallback = evaluateAlertRuleDetailed(ruleOrDraft, {}, durationMs, Date.now())
        return {
          ...fallback,
          error: err instanceof Error ? err.message : "Query test failed.",
        }
      }
    },
    [client],
  )

  const readAlertRulePast = useCallback(
    (rule: AlertRule, hours: number, signal?: AbortSignal) => {
      const end = Math.floor(Date.now() / 1000)
      const start = end - hours * 3600
      return client.query(
        { providerId: rule.providerId, query: rule.query, kind: rule.kind, start, end, step: queryStep(end - start, DEFAULT_TARGET_POINTS) },
        signal ?? new AbortController().signal,
      )
    },
    [client],
  )

  const evaluateAllAlertRules = useCallback(async () => {
    await Promise.all(alertRules.filter((rule) => rule.enabled).map((rule) => evaluateAlertRule(rule)))
  }, [alertRules, evaluateAlertRule])

  const toggleCategoryFilter = useCallback((category: WorkspaceEventCategory) => {
    setHiddenCategories((current) => {
      const next = new Set(current)
      if (next.has(category)) next.delete(category)
      else next.add(category)
      return next
    })
  }, [])

  const activeChartEvents = useMemo<RecordedEvent[]>(
    () =>
      computeActiveChartEvents(
        showChartEvents,
        events,
        alertRules,
        hiddenCategories,
        dashboardId,
        coveredApplications,
      ),
    [showChartEvents, events, alertRules, hiddenCategories, dashboardId, coveredApplications],
  )

  const firingAlertCount = useMemo(
    () => alertRules.filter((rule) => rule.enabled && rule.state === "firing").length,
    [alertRules],
  )

  const value = useMemo<WorkspaceOperationsContextValue>(
    () => ({
      events,
      activeChartEvents,
      showChartEvents,
      setShowChartEvents,
      hiddenCategories,
      toggleCategoryFilter,
      saveEvent,
      deleteEvent,
      alertRules,
      alertRulesStatus,
      reloadAlertRules,
      firingAlertCount,
      saveAlertRule,
      deleteAlertRule,
      silenceAlertRule,
      evaluateAlertRule,
      testAlertRule,
      evaluateAllAlertRules,
      readAlertRulePast,
      dashboards,
      applications,
      onFocusTimeWindow,
      onOpenEventDashboard,
      onOpenApplication,
      onOpenAlert,
    }),
    [
      events,
      activeChartEvents,
      showChartEvents,
      hiddenCategories,
      toggleCategoryFilter,
      saveEvent,
      deleteEvent,
      alertRules,
      alertRulesStatus,
      reloadAlertRules,
      firingAlertCount,
      saveAlertRule,
      deleteAlertRule,
      silenceAlertRule,
      evaluateAlertRule,
      testAlertRule,
      evaluateAllAlertRules,
      readAlertRulePast,
      dashboards,
      applications,
      onFocusTimeWindow,
      onOpenEventDashboard,
      onOpenApplication,
      onOpenAlert,
    ],
  )

  return <WorkspaceOperationsContext.Provider value={value}>{children}</WorkspaceOperationsContext.Provider>
}

export function WorkspaceOperationsProvider(props: WorkspaceOperationsProviderProps) {
  const parent = useContext(WorkspaceOperationsContext)
  if (parent) {
    return (
      <ScopedWorkspaceOperationsProvider
        parent={parent}
        dashboardId={props.dashboardId}
        coveredApplications={props.coveredApplications}
        dashboards={props.dashboards}
        applications={props.applications}
        onFocusTimeWindow={props.onFocusTimeWindow}
        onOpenEventDashboard={props.onOpenEventDashboard}
        onOpenApplication={props.onOpenApplication}
        onOpenAlert={props.onOpenAlert}
      >
        {props.children}
      </ScopedWorkspaceOperationsProvider>
    )
  }
  return <RootWorkspaceOperationsProvider {...props} />
}

/** The sample workspace has no server behind it: its events and rules live in this browser and its queries are samples. */
const sampleClient = {
  query: async (request, signal) => (await import("./repository-workspace")).repositoryWorkspaceQuery(request, signal),
} as InsightsClient

/**
 * Gives a view of the sample workspace sample rules and events in place of the ones the surrounding provider asks a real
 * server for.
 */
export function SampleOperationsProvider({ children }: { children: ReactNode }) {
  const { dashboards, applications, onFocusTimeWindow, onOpenEventDashboard, onOpenApplication, onOpenAlert } = useWorkspaceOperations()
  return (
    <RootWorkspaceOperationsProvider
      client={sampleClient}
      dashboards={dashboards}
      applications={applications}
      onFocusTimeWindow={onFocusTimeWindow}
      onOpenEventDashboard={onOpenEventDashboard}
      onOpenApplication={onOpenApplication}
      onOpenAlert={onOpenAlert}
    >
      {children}
    </RootWorkspaceOperationsProvider>
  )
}
