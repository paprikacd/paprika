"use client"

import {
  Activity,
  Disc,
  Pause,
  Play,
  Radio,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  X,
} from "lucide-react"
import { useSearchParams } from "next/navigation"
import {
  lazy,
  Suspense,
  useCallback,
  useDeferredValue,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { EmptyState } from "@/components/ui/empty-state"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
  type MorphTabDirection,
} from "@/components/ui/morph-tabs"
import { SearchField } from "@/components/ui/search-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  AnomalyStatus,
  StreamSeverity,
  WaveBreakerState,
  type AnomalyEvent,
  type FocusTarget,
  type SavedStreamQuery,
  type StreamRecord,
} from "@/gen/paprika/stream/v1/stream_pb"
import { getStreamClient, type StreamClient } from "@/lib/stream-client"
import { cn } from "@/lib/utils"
import { PageBand, PageBody } from "../rollouts/rollout-chrome"
import { ContagionRadarStrip } from "./contagion-radar-strip"
import {
  SavedQueriesBar,
  savedQueryToKindValue,
  savedQueryToSignalFilter,
  type ActiveStreamFilterDraft,
  type SaveStreamQueryInput,
} from "./saved-queries-bar"
import {
  AnomalyEventCard,
  FocusTargetStrip,
  HorizonBudgetPanel,
} from "./stream-components"
import {
  buildCRDTriggerDraft,
  buildTriggerDraftFromRecord,
  compileStreamViewFilters,
  connectionLabel,
  connectionTone,
  HORIZON_WINDOW_PRESETS,
  matchesCompiledAnomalyFilters,
  parseKindFilterValue,
  QUICK_QUERY_CHIPS,
  queryContainsToken,
  SIGNAL_FILTER_OPTIONS,
  toggleQueryToken,
  type RecordingTriggerDraft,
  type SignalFilterKey,
  type StreamServerFilter,
  type StreamViewFilters,
} from "./stream-model"
import { useStreamFeed } from "./use-stream-feed"
import { VirtualStreamRecordList } from "./virtual-stream-list"

const loadRecordingTriggersPanel = () =>
  import("./recording-triggers-panel").then((m) => ({ default: m.RecordingTriggersPanel }))
const loadFlightRecorderBoard = () =>
  import("./flight-recorder-panel").then((m) => ({ default: m.FlightRecorderBoard }))
const loadRolloutGuardianBoard = () =>
  import("./rollout-guardian-panel").then((m) => ({ default: m.RolloutGuardianBoard }))

const LazyRecordingTriggersPanel = lazy(loadRecordingTriggersPanel)
const LazyFlightRecorderBoard = lazy(loadFlightRecorderBoard)
const LazyRolloutGuardianBoard = lazy(loadRolloutGuardianBoard)

let secondaryPanelsPrefetched = false
function prefetchSecondaryPanels() {
  if (secondaryPanelsPrefetched) return
  secondaryPanelsPrefetched = true
  void loadRecordingTriggersPanel()
  void loadFlightRecorderBoard()
  void loadRolloutGuardianBoard()
}

const SCROLL_PANE_STYLE = Object.freeze({
  contain: "layout style",
  textRendering: "optimizeSpeed",
} as const)

function TabPanelFallback({ label }: { label: string }) {
  return (
    <div className="border border-rule bg-card px-4 py-6 font-mono text-meta text-muted-foreground">
      Loading {label}…
    </div>
  )
}

type StreamWorkspaceTab = "stream" | "recorder" | "rollouts" | "horizon"

const TAB_ORDER: readonly StreamWorkspaceTab[] = ["stream", "recorder", "rollouts", "horizon"]

const SEVERITY_SELECT_OPTIONS: readonly { value: StreamSeverity; label: string }[] = [
  { value: StreamSeverity.UNSPECIFIED, label: "All severities" },
  { value: StreamSeverity.WARNING, label: "Warning+" },
  { value: StreamSeverity.ERROR, label: "Error+" },
  { value: StreamSeverity.CRITICAL, label: "Critical only" },
]

function parseInitialSignal(raw: string | null): SignalFilterKey {
  if (!raw) return "all"
  const match = SIGNAL_FILTER_OPTIONS.find((opt) => opt.key === raw)
  return match ? match.key : "all"
}

function parseInitialTab(raw: string | null): StreamWorkspaceTab {
  if (raw === "recorder" || raw === "rollouts" || raw === "horizon") {
    return raw
  }
  return "stream"
}

function syncSavedViewURLParam(viewId: string | null) {
  if (typeof window === "undefined" || typeof window.history?.replaceState !== "function") return
  try {
    const url = new URL(window.location.href)
    if (viewId) {
      url.searchParams.set("view", viewId)
    } else {
      url.searchParams.delete("view")
    }
    window.history.replaceState(
      window.history.state,
      "",
      `${url.pathname}${url.search}${url.hash}`,
    )
  } catch {
    // Ignore non-hierarchical test URLs.
  }
}

export function StreamView({ client }: { client?: StreamClient } = {}) {
  const hasCustomClient = client !== undefined
  const effectiveClient = useMemo(() => client ?? getStreamClient(), [client])
  const params = useSearchParams()

  const [activeTab, setActiveTab] = useState<StreamWorkspaceTab>(() => parseInitialTab(params.get("tab")))
  const [tabDirection, setTabDirection] = useState<MorphTabDirection>("right")
  const [pendingTriggerDraft, setPendingTriggerDraft] = useState<RecordingTriggerDraft | null>(null)

  const [clusterFilter, setClusterFilter] = useState<string>(() => params.get("cluster") ?? "")
  const [namespaceFilter, setNamespaceFilter] = useState<string>(() => params.get("namespace") ?? "")
  const [kindFilter, setKindFilter] = useState<string>(() => params.get("crd") ?? params.get("kind") ?? "")
  const [signalFilter, setSignalFilter] = useState<SignalFilterKey>(() =>
    parseInitialSignal(params.get("signal")),
  )
  const [minSeverity, setMinSeverity] = useState<StreamSeverity>(StreamSeverity.UNSPECIFIED)
  const [entityKey, setEntityKey] = useState<string>(() => params.get("app") ?? "")
  const [search, setSearch] = useState<string>(() => params.get("q") ?? "")
  const [activeSavedQueryId, setActiveSavedQueryId] = useState<string | null>(() => params.get("view"))
  const appliedInitialViewRef = useRef(false)
  const [debouncedServerSub, setDebouncedServerSub] = useState(() => ({
    signal: parseInitialSignal(params.get("signal")),
    minSeverity: StreamSeverity.UNSPECIFIED,
    search: params.get("q") ?? "",
  }))
  const [showResolvedAnomalies, setShowResolvedAnomalies] = useState(false)
  const [highlightedAnomalyId, setHighlightedAnomalyId] = useState<string | null>(null)
  const [jumpToLiveToken, setJumpToLiveToken] = useState(0)

  const deferredSearch = useDeferredValue(search)

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedServerSub((prev) =>
        prev.signal === signalFilter && prev.minSeverity === minSeverity && prev.search === search
          ? prev
          : { signal: signalFilter, minSeverity, search },
      )
    }, 180)
    return () => window.clearTimeout(timer)
  }, [minSeverity, search, signalFilter])

  const activeTabRef = useRef(activeTab)
  useEffect(() => {
    activeTabRef.current = activeTab
  }, [activeTab])

  const switchTab = useCallback((next: StreamWorkspaceTab) => {
    const prev = activeTabRef.current
    if (next === prev) return
    const prevIdx = TAB_ORDER.indexOf(prev)
    const nextIdx = TAB_ORDER.indexOf(next)
    setTabDirection(nextIdx >= prevIdx ? "right" : "left")
    setActiveTab(next)
  }, [])

  const serverFilter: StreamServerFilter = useMemo(
    () => ({
      cluster: clusterFilter,
      namespace: namespaceFilter,
      kind: kindFilter,
      signal: debouncedServerSub.signal,
      minSeverity: debouncedServerSub.minSeverity,
      search: debouncedServerSub.search,
    }),
    [clusterFilter, debouncedServerSub, kindFilter, namespaceFilter],
  )

  const clientFilters: StreamViewFilters = useMemo(
    () => ({
      cluster: clusterFilter,
      namespace: namespaceFilter,
      kind: kindFilter,
      signal: signalFilter,
      minSeverity,
      entityKey,
      search: deferredSearch,
    }),
    [clusterFilter, deferredSearch, entityKey, kindFilter, minSeverity, namespaceFilter, signalFilter],
  )

  const feed = useStreamFeed(effectiveClient, serverFilter, {
    liveStreamVisible: activeTab === "stream",
    useWorker: !hasCustomClient,
    clientFilters,
    showResolved: showResolvedAnomalies,
  })
  const {
    loadTriggerSchema,
    loadingTriggerSchema,
    triggerSchema,
    pinFocus,
    acknowledgeAnomaly,
    jumpToLive,
    inspectCapsule,
    loadKindSchema,
    toggleCapsulePin,
    overrideWaveBreaker,
    triggerCapture,
    upsertSavedQuery,
    deleteSavedQuery,
    setHotWindow,
  } = feed

  useEffect(() => {
    if (activeTab === "recorder" && !triggerSchema && !loadingTriggerSchema) {
      void loadTriggerSchema(false)
    }
  }, [activeTab, loadTriggerSchema, loadingTriggerSchema, triggerSchema])

  const compiledFilters = useMemo(
    () => compileStreamViewFilters(clientFilters),
    [clientFilters],
  )

  const clusterOptions = useMemo(() => {
    const set = new Set(feed.observedClusters)
    if (clusterFilter) set.add(clusterFilter)
    return [...set].sort()
  }, [feed.observedClusters, clusterFilter])

  const namespaceOptions = useMemo(() => {
    const set = new Set(feed.observedNamespaces)
    if (namespaceFilter) set.add(namespaceFilter)
    return [...set].sort()
  }, [feed.observedNamespaces, namespaceFilter])

  // Build grouped CRD & built-in resource options from live Horizon observedKinds
  // enriched with discovered cluster CRDs when schema directory has been loaded.
  const kindOptionGroups = useMemo(() => {
    const crdItems: Array<{ value: string; label: string }> = []
    const builtinItems: Array<{ value: string; label: string }> = []
    const seen = new Set<string>()
    const seenKinds = new Set<string>()

    const schemaTypes = feed.triggerSchema?.types ?? []
    // Count how many discovered types share the same Kind (e.g. Cluster in
    // clusters.paprika.io/v1 vs postgresql.cnpg.io/v1) so we disambiguate with Kind@apiVersion.
    const kindFreq = new Map<string, number>()
    for (const t of schemaTypes) {
      if (t.category === "stream_signal" || !t.kind) continue
      const low = t.kind.toLowerCase()
      kindFreq.set(low, (kindFreq.get(low) ?? 0) + 1)
    }

    for (const t of schemaTypes) {
      if (t.category === "stream_signal" || !t.kind) continue
      const needsDisambig = (kindFreq.get(t.kind.toLowerCase()) ?? 0) > 1 && Boolean(t.apiVersion)
      const value = needsDisambig || t.category === "cluster_crd"
        ? (t.apiVersion ? `${t.kind}@${t.apiVersion}` : t.kind)
        : t.kind
      const key = value.toLowerCase()
      if (seen.has(key)) continue
      seen.add(key)
      seenKinds.add(t.kind.toLowerCase())
      const label = t.apiVersion ? `${t.kind} (${t.apiVersion})` : t.kind
      if (t.category === "cluster_crd") {
        crdItems.push({ value, label })
      } else {
        builtinItems.push({ value, label })
      }
    }

    const builtinNames = new Set([
      "pod", "event", "deployment", "node", "service", "statefulset",
      "daemonset", "job", "cronjob", "replicaset", "ingress", "configmap",
      "secret", "namespace", "persistentvolumeclaim",
    ])
    for (const k of feed.observedKinds) {
      const low = k.toLowerCase()
      if (!k || seen.has(low) || seenKinds.has(low)) continue
      seen.add(low)
      seenKinds.add(low)
      if (builtinNames.has(low)) {
        builtinItems.push({ value: k, label: k })
      } else {
        crdItems.push({ value: k, label: k })
      }
    }

    if (kindFilter && !seen.has(kindFilter.toLowerCase())) {
      const parsed = parseKindFilterValue(kindFilter)
      const label = parsed.apiVersion ? `${parsed.kind} (${parsed.apiVersion})` : parsed.kind
      crdItems.unshift({ value: kindFilter, label })
    }

    crdItems.sort((a, b) => a.label.localeCompare(b.label))
    builtinItems.sort((a, b) => a.label.localeCompare(b.label))
    return {
      crds: crdItems,
      builtins: builtinItems,
      total: crdItems.length + builtinItems.length,
    }
  }, [feed.observedKinds, feed.triggerSchema, kindFilter])

  const ensureSchemaDirectoryLoaded = useCallback(() => {
    if (!triggerSchema && !loadingTriggerSchema) {
      void loadTriggerSchema(false)
    }
  }, [loadTriggerSchema, loadingTriggerSchema, triggerSchema])

  const handleWatchSelectedCRDWithTrigger = useCallback(() => {
    const parsed = parseKindFilterValue(kindFilter)
    if (!parsed.kind) return
    setPendingTriggerDraft(
      buildCRDTriggerDraft(parsed.kind, parsed.apiVersion || undefined, {
        cluster: clusterFilter,
        namespace: namespaceFilter,
      }),
    )
    switchTab("recorder")
  }, [clusterFilter, kindFilter, namespaceFilter, switchTab])

  const handleApplySavedQuery = useCallback(
    (q: SavedStreamQuery) => {
      const f = q.filter
      setActiveSavedQueryId(q.id)
      syncSavedViewURLParam(q.id)
      setClusterFilter(f?.clusters[0] ?? "")
      setNamespaceFilter(f?.namespaces[0] ?? "")
      setKindFilter(savedQueryToKindValue(q))
      const nextSignal = savedQueryToSignalFilter(q)
      setSignalFilter(nextSignal)
      const nextSev = f?.minSeverity ?? StreamSeverity.UNSPECIFIED
      setMinSeverity(nextSev)
      setEntityKey("")
      const nextSearch = f?.search ?? ""
      setSearch(nextSearch)
      setDebouncedServerSub({ signal: nextSignal, minSeverity: nextSev, search: nextSearch })
      if (q.hotWindowSeconds > 0) {
        void setHotWindow(q.hotWindowSeconds)
      }
      switchTab("stream")
    },
    [setHotWindow, switchTab],
  )

  const handleClearActiveSavedQuery = useCallback(() => {
    setActiveSavedQueryId(null)
    syncSavedViewURLParam(null)
    setClusterFilter("")
    setNamespaceFilter("")
    setKindFilter("")
    setSignalFilter("all")
    setMinSeverity(StreamSeverity.UNSPECIFIED)
    setEntityKey("")
    setSearch("")
    setDebouncedServerSub({ signal: "all", minSeverity: StreamSeverity.UNSPECIFIED, search: "" })
  }, [])

  const handleSaveSavedQuery = useCallback(
    (input: SaveStreamQueryInput) => upsertSavedQuery(input),
    [upsertSavedQuery],
  )

  const handleDeleteSavedQuery = useCallback(
    async (queryId: string) => {
      const ok = await deleteSavedQuery(queryId)
      if (ok) {
        setActiveSavedQueryId((cur) => {
          if (cur === queryId) {
            syncSavedViewURLParam(null)
            return null
          }
          return cur
        })
      }
      return ok
    },
    [deleteSavedQuery],
  )

  const handlePromoteSavedQueryToTrigger = useCallback(
    (q: SavedStreamQuery) => {
      const f = q.filter
      const kind = f?.kinds[0] ?? ""
      const apiVersion = f?.apiVersions[0] ?? ""
      if (kind) {
        setPendingTriggerDraft(
          buildCRDTriggerDraft(kind, apiVersion || undefined, {
            cluster: f?.clusters[0] ?? "",
            namespace: f?.namespaces[0] ?? "",
          }),
        )
      } else {
        const clauses: string[] = []
        const sevNum =
          f?.minSeverity === StreamSeverity.CRITICAL
            ? 4
            : f?.minSeverity === StreamSeverity.ERROR
              ? 3
              : f?.minSeverity === StreamSeverity.WARNING
                ? 2
                : 2
        clauses.push(`severity_level >= ${sevNum}`)
        if (f?.search) {
          const clean = f.search.replace(/\\/g, "\\\\").replace(/"/g, '\\"')
          clauses.push(`summary.contains("${clean}")`)
        }
        setPendingTriggerDraft({
          name: `Record: ${q.name}`,
          description: q.description || `Auto-record black-box capsules for saved view ${q.id}.`,
          expression: clauses.join(" && "),
          enabled: true,
          cluster: f?.clusters[0] ?? "",
          namespace: f?.namespaces[0] ?? "",
          application: f?.applications[0] ?? "",
          severity: f?.minSeverity || StreamSeverity.WARNING,
          preWindowSeconds: 120,
          postWindowSeconds: 60,
          cooldownSeconds: 60,
          sealImmediately: false,
        })
      }
      switchTab("recorder")
    },
    [switchTab],
  )

  useEffect(() => {
    if (appliedInitialViewRef.current || !activeSavedQueryId || feed.savedQueries.length === 0) return
    const match = feed.savedQueries.find((q) => q.id === activeSavedQueryId)
    if (match) {
      appliedInitialViewRef.current = true
      queueMicrotask(() => handleApplySavedQuery(match))
    }
  }, [activeSavedQueryId, feed.savedQueries, handleApplySavedQuery])

  const currentFilterDraft = useMemo<ActiveStreamFilterDraft>(
    () => ({
      cluster: clusterFilter,
      namespace: namespaceFilter,
      kind: kindFilter,
      signal: signalFilter,
      minSeverity,
      search,
      hotWindowSeconds: feed.horizon?.hotWindowSeconds ?? 300,
    }),
    [clusterFilter, feed.horizon?.hotWindowSeconds, kindFilter, minSeverity, namespaceFilter, search, signalFilter],
  )

  const multiClusterActive = clusterOptions.length > 1

  const filterResetKey = `${clusterFilter}|${namespaceFilter}|${kindFilter}|${signalFilter}|${minSeverity}|${entityKey}|${debouncedServerSub.search}`

  const visibleAnomalies = useMemo(
    () => feed.anomalies.filter((a) => matchesCompiledAnomalyFilters(a, compiledFilters, showResolvedAnomalies)),
    [feed.anomalies, compiledFilters, showResolvedAnomalies],
  )

  const activeAnomalyCount = useMemo(
    () => feed.anomalies.filter((a) => a.status !== AnomalyStatus.RESOLVED).length,
    [feed.anomalies],
  )

  const enabledTriggerCount = useMemo(
    () => feed.recordingTriggers.filter((t) => t.enabled).length,
    [feed.recordingTriggers],
  )

  const trippedBreakerCount = useMemo(
    () => feed.waveBreakers.filter((b) => b.state === WaveBreakerState.TRIPPED).length,
    [feed.waveBreakers],
  )

  const workspaceTabs = useMemo<readonly MorphTab<StreamWorkspaceTab>[]>(() => {
    const recorderSuffix =
      feed.recordingTriggers.length > 0 || feed.capsules.length > 0
        ? ` (${feed.recordingTriggers.length} · ${feed.capsules.length})`
        : ""
    const rolloutSuffix =
      trippedBreakerCount > 0
        ? ` (${feed.rolloutGuards.length} · ${trippedBreakerCount} halted)`
        : feed.rolloutGuards.length > 0
          ? ` (${feed.rolloutGuards.length})`
          : ""
    const horizonSuffix = feed.focusTargets.length > 0 ? ` (${feed.focusTargets.length})` : ""
    return [
      {
        id: "stream",
        label: activeAnomalyCount > 0 ? `Live stream (${activeAnomalyCount})` : "Live stream",
      },
      { id: "recorder", label: `Recorder & triggers${recorderSuffix}` },
      { id: "rollouts", label: `Rollout guard${rolloutSuffix}` },
      { id: "horizon", label: `Focus & horizon${horizonSuffix}` },
    ]
  }, [
    activeAnomalyCount,
    feed.capsules.length,
    feed.focusTargets.length,
    feed.recordingTriggers.length,
    feed.rolloutGuards.length,
    trippedBreakerCount,
  ])

  const handleTogglePinTarget = useCallback(
    (target: FocusTarget) => {
      void pinFocus({
        cluster: target.cluster,
        namespace: target.namespace,
        application: target.application,
        pinned: !target.pinned,
      })
    },
    [pinFocus],
  )

  const handlePinFromRecord = useCallback(
    (record: StreamRecord) => {
      void pinFocus({
        cluster: record.entity?.cluster,
        namespace: record.entity?.namespace,
        application: record.entity?.application || record.entity?.name,
        pinned: true,
      })
    },
    [pinFocus],
  )

  const handleCreateTriggerFromRecord = useCallback(
    (record: StreamRecord) => {
      setPendingTriggerDraft(buildTriggerDraftFromRecord(record))
      switchTab("recorder")
    },
    [switchTab],
  )

  const handleInspectAnomaly = useCallback(
    (anomalyId: string) => {
      setHighlightedAnomalyId(anomalyId)
      setShowResolvedAnomalies(true)
      switchTab("stream")
      const el = typeof document !== "undefined" ? document.getElementById(`anomaly-${anomalyId}`) : null
      el?.scrollIntoView({ behavior: "smooth", block: "nearest" })
    },
    [switchTab],
  )

  const handleAckAnomaly = useCallback(
    (anomalyId: string) => {
      void acknowledgeAnomaly(anomalyId, false)
    },
    [acknowledgeAnomaly],
  )

  const handleResolveAnomaly = useCallback(
    (anomalyId: string) => {
      void acknowledgeAnomaly(anomalyId, true)
    },
    [acknowledgeAnomaly],
  )

  const handlePinAnomaly = useCallback(
    (anom: AnomalyEvent) => {
      void pinFocus({
        cluster: anom.entity?.cluster,
        namespace: anom.entity?.namespace,
        application: anom.entity?.application || anom.entity?.name,
        pinned: true,
      })
    },
    [pinFocus],
  )

  const handleJumpToLive = useCallback(() => {
    jumpToLive()
    setJumpToLiveToken((n) => n + 1)
  }, [jumpToLive])

  const handleInspectCapsule = useCallback(
    (capsuleId: string) => {
      switchTab("recorder")
      void inspectCapsule(capsuleId)
    },
    [inspectCapsule, switchTab],
  )

  const handleInspectCapsuleDirect = useCallback(
    (capsuleId: string) => {
      void inspectCapsule(capsuleId)
    },
    [inspectCapsule],
  )

  const handleRefreshSchema = useCallback(() => {
    void loadTriggerSchema(true)
  }, [loadTriggerSchema])

  const handleSelectKindSchema = useCallback(
    (kind: string, typeId?: string) => {
      void loadKindSchema(kind, typeId)
    },
    [loadKindSchema],
  )

  const handleToggleCapsulePin = useCallback(
    (id: string, pinned: boolean) => {
      void toggleCapsulePin(id, pinned)
    },
    [toggleCapsulePin],
  )

  const handleResetBreaker = useCallback(
    (id: string) => {
      void overrideWaveBreaker({
        breakerId: id,
        trip: false,
        reason: "Cleared by operator in Stream console",
      })
    },
    [overrideWaveBreaker],
  )

  const scopeRef = useRef({ clusterFilter, namespaceFilter, entityKey })
  useEffect(() => {
    scopeRef.current = { clusterFilter, namespaceFilter, entityKey }
  }, [clusterFilter, namespaceFilter, entityKey])

  const handleTriggerCapture = useCallback(() => {
    const { clusterFilter: cf, namespaceFilter: nf, entityKey: ek } = scopeRef.current
    const parts = ek ? ek.split("/") : []
    const app = parts.length >= 3 ? parts[2] : parts.length === 2 ? parts[1] : ""
    const ns = nf || (parts.length >= 2 ? parts[parts.length - 2] : "")
    const cl = cf || (parts.length >= 3 ? parts[0] : "")
    switchTab("recorder")
    void triggerCapture({
      cluster: cl,
      namespace: ns,
      application: app,
      reason: app
        ? `Manual black-box capture on ${ns}/${app}`
        : ns
          ? `Manual black-box capture on namespace ${ns}`
          : "Manual fleet black-box capture",
    })
  }, [switchTab, triggerCapture])

  const handleTripManualBreaker = useCallback(() => {
    const { namespaceFilter: nf, entityKey: ek } = scopeRef.current
    void overrideWaveBreaker({
      trip: true,
      namespace: nf,
      application: ek ? ek.split("/").pop() : "",
      reason: "Manual fleet wave halt from Stream console",
    })
  }, [overrideWaveBreaker])

  const handleSelectEntityFromHorizon = useCallback(
    (key: string) => {
      setEntityKey(key)
      if (key) {
        switchTab("stream")
      }
    },
    [switchTab],
  )

  const clearPendingDraft = useCallback(() => {
    setPendingTriggerDraft(null)
  }, [])

  const connTone = feed.paused ? "degraded" : connectionTone(feed.status)
  const connLabel = connectionLabel(feed.status, feed.paused)
  const hotWindowSeconds = feed.horizon?.hotWindowSeconds ?? 300
  const panelId = `stream-workspace-panel-${activeTab}`

  return (
    <div className="min-w-0">
      <PageBand
        breadcrumb="Fleet / Stream"
        title="Stream"
        badge={<StatusPill tone={connTone} label={connLabel} />}
        subline={
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1 tabular-nums">
            <span>
              <strong className="text-foreground">{activeAnomalyCount}</strong>{" "}
              {activeAnomalyCount === 1 ? "anomaly" : "anomalies"}
            </span>
            {feed.horizon ? (
              <>
                <span aria-hidden>·</span>
                <span>
                  <strong className="text-foreground">
                    {feed.horizon.ingestRatePerSec.toFixed(1)}
                  </strong>{" "}
                  rec/s
                </span>
              </>
            ) : null}
            <span aria-hidden>·</span>
            <span>
              <strong className="text-foreground">{enabledTriggerCount}</strong> active{" "}
              {enabledTriggerCount === 1 ? "trigger" : "triggers"}
            </span>
            <span aria-hidden>·</span>
            <span>
              <strong className="text-foreground">{feed.capsules.length}</strong>{" "}
              {feed.capsules.length === 1 ? "capsule" : "capsules"}
            </span>
          </span>
        }
        actions={
          <>
            <div
              className="inline-flex border border-rule bg-inset p-0.5"
              role="group"
              aria-label="Hot query horizon window"
            >
              {HORIZON_WINDOW_PRESETS.map((preset) => {
                const active = Math.abs(hotWindowSeconds - preset.seconds) < 60
                return (
                  <button
                    key={preset.seconds}
                    type="button"
                    disabled={feed.busyAction === `window:${preset.seconds}`}
                    onClick={() => void feed.setHotWindow(preset.seconds)}
                    aria-pressed={active}
                    className={cn(
                      "h-[26px] cursor-pointer px-2 font-mono text-meta font-medium tabular-nums",
                      active
                        ? "bg-card text-foreground shadow-2xs"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {preset.label}
                  </button>
                )
              })}
            </div>

            <ConsoleButton
              tone={feed.paused ? "primary" : "secondary"}
              onClick={feed.togglePaused}
            >
              {feed.paused ? <Play className="size-3.5" /> : <Pause className="size-3.5" />}
              {feed.paused ? "Resume" : "Pause"}
            </ConsoleButton>

            {feed.paused && feed.queuedCount > 0 ? (
              <ConsoleButton tone="primary" onClick={handleJumpToLive}>
                <Radio className="size-3.5" />
                Jump to live (+{feed.queuedCount})
              </ConsoleButton>
            ) : null}

            <ConsoleButton
              tone="secondary"
              disabled={feed.busyAction === "capture:trigger"}
              onClick={handleTriggerCapture}
            >
              <Disc className="size-3.5 text-status-failed-text" />
              Record now
            </ConsoleButton>

            {feed.status === "failed" || feed.resyncRequired ? (
              <ConsoleButton tone="secondary" onClick={feed.reconnect}>
                <RefreshCw className="size-3.5" />
                Resync
              </ConsoleButton>
            ) : null}
          </>
        }
      />

      <PageBody>
        {feed.statusError ? (
          <div
            role="status"
            className="flex flex-wrap items-center justify-between gap-2 border border-status-degraded-line bg-status-degraded-fill px-3.5 py-2 font-mono text-meta text-status-degraded-text"
          >
            <span>Stream transport notice: {feed.statusError}</span>
            <button
              type="button"
              onClick={feed.reconnect}
              className="cursor-pointer font-semibold underline"
            >
              Reconnect now
            </button>
          </div>
        ) : null}

        {feed.actionError ? (
          <div
            role="alert"
            className="border border-status-failed-line bg-status-failed-fill px-3.5 py-2 font-mono text-meta text-status-failed-text"
          >
            {feed.actionError}
          </div>
        ) : null}

        <ContagionRadarStrip
          contagions={feed.contagions}
          onInspectCapsule={handleInspectCapsule}
        />

        <div
          className="border border-rule bg-card"
          onMouseEnter={prefetchSecondaryPanels}
          onFocus={prefetchSecondaryPanels}
        >
          <MorphTabList
            tabs={workspaceTabs}
            value={activeTab}
            onValueChange={switchTab}
            label="Stream workspace views"
            idPrefix="stream-tab"
            panelId={panelId}
            className="border-b-0 px-1"
          />
        </div>

        <MorphTabPanel
          key={activeTab}
          id={panelId}
          labelledBy={`stream-tab-${activeTab}`}
          direction={tabDirection}
          className="space-y-4"
        >
          {activeTab === "stream" ? (
            <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,1.35fr)_minmax(22rem,1fr)]">
              {/* Live Multi-Signal Stream */}
              <Blueprint aria-label="Live multi-signal stream" className="min-w-0">
                <BoardHeader
                  title="Live stream"
                  meta={`${feed.recordsWindow.totalMatched} of ${feed.recordsWindow.totalBuffered}`}
                />

                <SavedQueriesBar
                  queries={feed.savedQueries}
                  activeQueryId={activeSavedQueryId}
                  currentFilter={currentFilterDraft}
                  busyAction={feed.busyAction}
                  onApplyQuery={handleApplySavedQuery}
                  onClearActiveQuery={handleClearActiveSavedQuery}
                  onSaveQuery={handleSaveSavedQuery}
                  onDeleteQuery={handleDeleteSavedQuery}
                  onPromoteToTrigger={handlePromoteSavedQueryToTrigger}
                />

                {/* Quiet Filter Toolbar */}
                <div className="flex flex-col gap-2.5 border-b border-rule bg-inset/35 px-3.5 py-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div
                      className="inline-flex flex-wrap items-center gap-0.5 bg-inset p-0.5"
                      role="tablist"
                      aria-label="Signal filter"
                    >
                      {SIGNAL_FILTER_OPTIONS.map((opt) => {
                        const active = signalFilter === opt.key
                        return (
                          <button
                            key={opt.key}
                            type="button"
                            role="tab"
                            aria-selected={active}
                            onClick={() => setSignalFilter(opt.key)}
                            className={cn(
                              "h-7 cursor-pointer px-2.5 font-cond text-meta font-medium transition-colors",
                              active
                                ? "bg-card text-foreground shadow-2xs"
                                : "text-muted-foreground hover:text-foreground",
                            )}
                          >
                            {opt.label}
                          </button>
                        )
                      })}
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5" aria-label="Quick query horizon filters">
                      <span className="font-mono text-[10px] text-muted-foreground uppercase tracking-[0.05em]">
                        Quick:
                      </span>
                      {QUICK_QUERY_CHIPS.map((chip) => {
                        const active = queryContainsToken(search, chip.token)
                        return (
                          <button
                            key={chip.token}
                            type="button"
                            title={chip.title}
                            aria-pressed={active}
                            onClick={() => setSearch((prev) => toggleQueryToken(prev, chip.token))}
                            className={cn(
                              "cursor-pointer rounded-xs px-1.5 py-0.5 font-mono text-[11px] transition-colors",
                              active
                                ? "bg-steel-700 font-semibold text-ink-on"
                                : "bg-inset/80 text-neutral-700 hover:bg-inset hover:text-foreground",
                            )}
                          >
                            {chip.label}
                          </button>
                        )
                      })}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <select
                      aria-label="Filter by cluster"
                      value={clusterFilter}
                      onChange={(e) => setClusterFilter(e.target.value)}
                      className="h-8 border border-rule bg-card px-2 font-mono text-meta text-foreground"
                    >
                      <option value="">All clusters ({clusterOptions.length})</option>
                      {clusterOptions.map((cl) => (
                        <option key={cl} value={cl}>
                          {cl}
                        </option>
                      ))}
                    </select>

                    <select
                      aria-label="Filter by namespace"
                      value={namespaceFilter}
                      onChange={(e) => setNamespaceFilter(e.target.value)}
                      className="h-8 border border-rule bg-card px-2 font-mono text-meta text-foreground"
                    >
                      <option value="">All namespaces ({namespaceOptions.length})</option>
                      {namespaceOptions.map((ns) => (
                        <option key={ns} value={ns}>
                          {ns}
                        </option>
                      ))}
                    </select>

                    <select
                      aria-label="Filter by CRD or resource kind"
                      value={kindFilter}
                      onFocus={ensureSchemaDirectoryLoaded}
                      onMouseEnter={ensureSchemaDirectoryLoaded}
                      onChange={(e) => setKindFilter(e.target.value)}
                      className="h-8 max-w-[16rem] border border-rule bg-card px-2 font-mono text-meta text-foreground"
                    >
                      <option value="">
                        All CRDs &amp; kinds ({kindOptionGroups.total})
                      </option>
                      {kindOptionGroups.crds.length > 0 ? (
                        <optgroup label={`Cluster CRDs (${kindOptionGroups.crds.length})`}>
                          {kindOptionGroups.crds.map((opt) => (
                            <option key={opt.value} value={opt.value}>
                              {opt.label}
                            </option>
                          ))}
                        </optgroup>
                      ) : null}
                      {kindOptionGroups.builtins.length > 0 ? (
                        <optgroup label={`Kubernetes built-ins (${kindOptionGroups.builtins.length})`}>
                          {kindOptionGroups.builtins.map((opt) => (
                            <option key={opt.value} value={opt.value}>
                              {opt.label}
                            </option>
                          ))}
                        </optgroup>
                      ) : null}
                    </select>

                    {kindFilter ? (
                      <button
                        type="button"
                        onClick={handleWatchSelectedCRDWithTrigger}
                        aria-label="Create recording trigger watching selected CRD"
                        title="Create a CEL Flight Recorder trigger that dynamically watches this CRD across clusters"
                        className="inline-flex h-8 cursor-pointer items-center gap-1 border border-steel-700 bg-card px-2 font-cond text-meta font-medium text-steel-800 hover:bg-inset"
                      >
                        <Sparkles className="size-3.5 flex-none" />
                        Watch CRD
                      </button>
                    ) : null}

                    <select
                      aria-label="Minimum severity"
                      value={minSeverity}
                      onChange={(e) => setMinSeverity(Number(e.target.value) as StreamSeverity)}
                      className="h-8 border border-rule bg-card px-2 font-mono text-meta text-foreground"
                    >
                      {SEVERITY_SELECT_OPTIONS.map((opt) => (
                        <option key={opt.value} value={opt.value}>
                          {opt.label}
                        </option>
                      ))}
                    </select>

                    <div className="min-w-[13rem] flex-1">
                      <SearchField
                        label="Query horizon DSL or search"
                        hideLabel
                        variant="field"
                        placeholder="Filter stream or Query DSL (e.g. ns:commerce severity>=error)…"
                        value={search}
                        onChange={setSearch}
                      />
                    </div>

                    {entityKey ? (
                      <button
                        type="button"
                        onClick={() => setEntityKey("")}
                        className="inline-flex h-8 cursor-pointer items-center gap-1.5 border border-steel-700 bg-card px-2.5 font-mono text-meta text-steel-800 hover:bg-inset"
                        title="Clear entity focus filter"
                      >
                        <span className="max-w-[14rem] truncate">entity: {entityKey}</span>
                        <X className="size-3.5 flex-none" />
                      </button>
                    ) : null}
                  </div>
                </div>

                {/* Stream List */}
                {feed.recordsWindow.totalMatched === 0 ? (
                  <EmptyState
                    compact
                    icon={Activity}
                    title={
                      feed.recordsWindow.totalBuffered === 0
                        ? "Listening for live cluster signals"
                        : "No stream records match the current filters"
                    }
                    description={
                      feed.recordsWindow.totalBuffered === 0
                        ? "Kubernetes protobuf events, CRD metadata changes, hot pod logs, metrics, and traces appear here as they arrive."
                        : "Clear the search term, severity floor, or entity filter to see the full query horizon."
                    }
                    action={
                      feed.recordsWindow.totalBuffered > 0 ||
                      clusterFilter ||
                      namespaceFilter ||
                      kindFilter ||
                      signalFilter !== "all" ||
                      search ? (
                        <ConsoleButton
                          onClick={() => {
                            setClusterFilter("")
                            setNamespaceFilter("")
                            setKindFilter("")
                            setSignalFilter("all")
                            setMinSeverity(StreamSeverity.UNSPECIFIED)
                            setEntityKey("")
                            setSearch("")
                          }}
                        >
                          Reset filters
                        </ConsoleButton>
                      ) : undefined
                    }
                  />
                ) : (
                  <VirtualStreamRecordList
                    totalMatched={feed.recordsWindow.totalMatched}
                    totalBuffered={feed.recordsWindow.totalBuffered}
                    windowStart={feed.recordsWindow.windowStart}
                    records={feed.recordsWindow.items}
                    showClusterBadge={multiClusterActive}
                    resetKey={filterResetKey}
                    jumpToken={jumpToLiveToken}
                    workerActive={feed.transportStats.workerActive}
                    gzipActive={feed.transportStats.gzipActive}
                    encodedBytes={feed.transportStats.encodedBytes}
                    decodedBytes={feed.transportStats.decodedBytes}
                    onRequestViewport={feed.requestViewport}
                    onFilterEntity={setEntityKey}
                    onFilterToken={(token) => setSearch((prev) => toggleQueryToken(prev, token))}
                    onPinEntity={handlePinFromRecord}
                    onInspectAnomaly={handleInspectAnomaly}
                    onCreateTrigger={handleCreateTriggerFromRecord}
                  />
                )}
              </Blueprint>

              {/* Surfaced Anomalies */}
              <Blueprint aria-label="Surfaced events and anomalies" className="min-w-0">
                <BoardHeader
                  title="Surfaced anomalies"
                  meta={`${visibleAnomalies.length} shown`}
                  actions={
                    <div className="inline-flex border border-rule bg-inset p-0.5">
                      <button
                        type="button"
                        aria-pressed={!showResolvedAnomalies}
                        onClick={() => setShowResolvedAnomalies(false)}
                        className={cn(
                          "h-6 cursor-pointer px-2 font-cond text-meta font-medium",
                          !showResolvedAnomalies
                            ? "bg-card text-foreground"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        Active ({activeAnomalyCount})
                      </button>
                      <button
                        type="button"
                        aria-pressed={showResolvedAnomalies}
                        onClick={() => setShowResolvedAnomalies(true)}
                        className={cn(
                          "h-6 cursor-pointer px-2 font-cond text-meta font-medium",
                          showResolvedAnomalies
                            ? "bg-card text-foreground"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        All ({feed.anomalies.length})
                      </button>
                    </div>
                  }
                />

                {visibleAnomalies.length === 0 ? (
                  <EmptyState
                    compact
                    icon={ShieldAlert}
                    title="No anomalies surfaced"
                    description="OOMKills, crash loops, log error bursts, Welford metric z-score spikes, slow trace tails, and correlated multi-signal incidents bubble up here automatically."
                  />
                ) : (
                  <div style={SCROLL_PANE_STYLE} className="max-h-[46rem] overflow-y-auto">
                    {visibleAnomalies.map((anom) => (
                      <AnomalyEventCard
                        key={anom.id}
                        anomaly={anom}
                        highlighted={highlightedAnomalyId === anom.id}
                        busy={feed.busyAction === `anomaly:${anom.id}`}
                        onAcknowledge={handleAckAnomaly}
                        onResolve={handleResolveAnomaly}
                        onPinEntity={handlePinAnomaly}
                        onFilterEntity={setEntityKey}
                      />
                    ))}
                  </div>
                )}
              </Blueprint>
            </div>
          ) : null}

          {activeTab === "recorder" ? (
            <Suspense fallback={<TabPanelFallback label="recorder and CEL triggers" />}>
              <LazyRecordingTriggersPanel
                triggers={feed.recordingTriggers}
                schema={feed.triggerSchema}
                loadingSchema={feed.loadingTriggerSchema}
                loadingKindSchema={feed.loadingKindSchema}
                onRefreshSchema={handleRefreshSchema}
                onSelectKindSchema={handleSelectKindSchema}
                clusterOptions={clusterOptions}
                namespaceOptions={namespaceOptions}
                busyAction={feed.busyAction}
                pendingDraft={pendingTriggerDraft}
                onClearPendingDraft={clearPendingDraft}
                onSaveTrigger={feed.upsertRecordingTrigger}
                onDeleteTrigger={feed.deleteRecordingTrigger}
                onTestExpression={feed.testRecordingTrigger}
                onInspectCapsule={handleInspectCapsuleDirect}
              />

              <LazyFlightRecorderBoard
                stats={feed.recorderStats}
                capsules={feed.capsules}
                activeCapsule={feed.activeCapsule}
                loadingCapsuleId={feed.loadingCapsuleId}
                busyAction={feed.busyAction}
                onTriggerCapture={handleTriggerCapture}
                onInspectCapsule={handleInspectCapsuleDirect}
                onCloseCapsule={feed.closeCapsule}
                onTogglePin={handleToggleCapsulePin}
              />
            </Suspense>
          ) : null}

          {activeTab === "rollouts" ? (
            <Suspense fallback={<TabPanelFallback label="rollout guardian" />}>
              <LazyRolloutGuardianBoard
                guards={feed.rolloutGuards}
                breakers={feed.waveBreakers}
                busyAction={feed.busyAction}
                onInspectCapsule={handleInspectCapsule}
                onResetBreaker={handleResetBreaker}
                onTripManualBreaker={handleTripManualBreaker}
              />
            </Suspense>
          ) : null}

          {activeTab === "horizon" ? (
            <Blueprint aria-label="Activity focus and query horizon">
              <BoardHeader
                title="Activity focus & query horizon"
                meta={
                  feed.horizon
                    ? `${feed.horizon.protobufWatchers} proto · ${feed.horizon.crdMetadataWatchers} crd-meta · ${feed.horizon.crdFullPromotions} crd-full`
                    : "Connecting"
                }
              />
              <div className="grid grid-cols-1 divide-y divide-rule lg:grid-cols-[minmax(0,1.4fr)_minmax(20rem,1fr)] lg:divide-x lg:divide-y-0">
                <div className="min-w-0">
                  <div className="flex items-center justify-between border-b border-rule bg-inset/50 px-3.5 py-1.5 font-mono text-meta text-muted-foreground uppercase tracking-[0.06em]">
                    <span>Dynamic attention targets</span>
                    <span>{feed.focusTargets.length} tracked</span>
                  </div>
                  <FocusTargetStrip
                    targets={feed.focusTargets}
                    activeEntityKey={entityKey}
                    showClusterBadge={multiClusterActive}
                    busyAction={feed.busyAction}
                    onSelectEntity={handleSelectEntityFromHorizon}
                    onTogglePin={handleTogglePinTarget}
                  />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center justify-between border-b border-rule bg-inset/50 px-3.5 py-1.5 font-mono text-meta text-muted-foreground uppercase tracking-[0.06em]">
                    <span>Bounded horizon telemetry</span>
                    <span>seq #{feed.lastSequence.toString()}</span>
                  </div>
                  <HorizonBudgetPanel horizon={feed.horizon} />
                </div>
              </div>
            </Blueprint>
          ) : null}
        </MorphTabPanel>
      </PageBody>
    </div>
  )
}
