"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import {
  AnomalyStatus,
  GetRecordingTriggerSchemaResponse,
  StreamSeverity,
  type AnomalyEvent,
  type ContagionAlert,
  type FlightRecorderStats,
  type FocusTarget,
  type HorizonStats,
  type IncidentCapsule,
  type IncidentCapsuleSummary,
  type RecordingTriggerRule,
  type RolloutGuardStatus,
  type SavedStreamQuery,
  type StreamRecord,
  type TestRecordingTriggerResponse,
  type TriggerSchemaField,
  type WatchStreamResponse,
  type WaveBreaker,
} from "@/gen/paprika/stream/v1/stream_pb"
import {
  ensureValidSession,
  recoverUnauthorized,
  subscribeSession,
} from "@/lib/browser-session"
import {
  createResilientStream,
  type ResilientStreamHandle,
  type StreamStatus,
} from "@/lib/resilient-stream"
import { redirectToLogin, sessionIdentity } from "@/lib/session-request"
import { getStreamClient, type StreamClient } from "@/lib/stream-client"
import {
  buildServerSearchWithAPIVersion,
  compileStreamViewFilters,
  matchesCompiledRecordFilters,
  parseKindFilterValue,
  signalFilterToProtoSignals,
  sortAnomalies,
  type StreamServerFilter,
  type StreamViewFilters,
} from "./stream-model"
import type {
  StreamWorkerInMessage,
  StreamWorkerOutMessage,
  StreamWorkerStatePatch,
  WorkerRecordsWindow,
  WorkerTransportStats,
} from "./stream-worker-protocol"

const MAX_CLIENT_RECORDS = 500
const MAX_PAUSED_QUEUE = 300
const MAX_CLIENT_ANOMALIES = 120
const MAX_CLIENT_FACETS = 256
const MAX_CLIENT_CAPSULES = 80
const MAX_CLIENT_FOCUS_TARGETS = 100
const MAX_RECORD_BODY_CHARS = 4_096
const MAX_CACHED_KIND_SCHEMAS = 12
const LIVE_BATCH_COALESCE_MS = 150
const SNAPSHOT_FALLBACK_DELAY_MS = 180
const SNAPSHOT_LIMIT = 240
const HEARTBEAT_INTERVAL_SEC = 10
const HEARTBEAT_TIMEOUT_MS = 35_000

const DEFAULT_SERVER_FILTER: StreamServerFilter = {
  cluster: "",
  namespace: "",
  kind: "",
  signal: "all",
  minSeverity: StreamSeverity.UNSPECIFIED,
  search: "",
}

function trimOversizedRecord(rec: StreamRecord): StreamRecord {
  if (rec.body && rec.body.length > MAX_RECORD_BODY_CHARS) {
    rec.body = `${rec.body.slice(0, MAX_RECORD_BODY_CHARS)}… [truncated]`
  }
  return rec
}

function compareRecordsNewestFirst(a: StreamRecord, b: StreamRecord): number {
  if (a.sequence !== b.sequence) return a.sequence > b.sequence ? -1 : 1
  if (a.timestampMs !== b.timestampMs) return a.timestampMs > b.timestampMs ? -1 : 1
  return b.id.localeCompare(a.id)
}

function mergeRecordsNewestFirst(
  existing: readonly StreamRecord[],
  incoming: readonly StreamRecord[],
  cap = MAX_CLIENT_RECORDS,
): StreamRecord[] {
  if (incoming.length === 0) return existing as StreamRecord[]

  // O(k) fast path: when incoming records are strictly newer than existing[0],
  // avoid allocating a 500-entry Map and running an O(N log N) full sort on every batch.
  if (existing.length > 0 && existing[0].sequence > 0n) {
    const newestExistingSeq = existing[0].sequence
    let allStrictlyNewer = true
    let hasDupes = false
    let prevSeq = 0n
    for (let i = 0; i < incoming.length; i++) {
      const seq = incoming[i].sequence
      if (seq <= newestExistingSeq) {
        allStrictlyNewer = false
        break
      }
      if (i > 0 && seq === prevSeq) {
        hasDupes = true
        break
      }
      prevSeq = seq
    }
    if (allStrictlyNewer && !hasDupes) {
      const sortedIncoming =
        incoming.length === 1
          ? [trimOversizedRecord(incoming[0])]
          : incoming.map(trimOversizedRecord).sort(compareRecordsNewestFirst)
      const combined = new Array<StreamRecord>(Math.min(cap, sortedIncoming.length + existing.length))
      let idx = 0
      for (let i = 0; i < sortedIncoming.length && idx < combined.length; i++) {
        combined[idx++] = sortedIncoming[i]
      }
      for (let i = 0; i < existing.length && idx < combined.length; i++) {
        combined[idx++] = existing[i]
      }
      return combined
    }
  }

  const byKey = new Map<string, StreamRecord>()
  for (const r of existing) {
    byKey.set(r.sequence > 0n ? `seq:${r.sequence}` : `id:${r.id}`, r)
  }
  for (const r of incoming) {
    byKey.set(r.sequence > 0n ? `seq:${r.sequence}` : `id:${r.id}`, trimOversizedRecord(r))
  }
  const merged = [...byKey.values()].sort(compareRecordsNewestFirst)
  return merged.length > cap ? merged.slice(0, cap) : merged
}

function capAnomalies(sorted: AnomalyEvent[]): AnomalyEvent[] {
  if (sorted.length <= MAX_CLIENT_ANOMALIES) return sorted
  // Always keep active/escalating anomalies first, evicting oldest resolved entries.
  const active: AnomalyEvent[] = []
  const resolved: AnomalyEvent[] = []
  for (const ev of sorted) {
    if (ev.status === AnomalyStatus.RESOLVED) resolved.push(ev)
    else active.push(ev)
  }
  if (active.length >= MAX_CLIENT_ANOMALIES) return active.slice(0, MAX_CLIENT_ANOMALIES)
  return [...active, ...resolved.slice(0, MAX_CLIENT_ANOMALIES - active.length)]
}

function upsertAnomaly(
  existing: readonly AnomalyEvent[],
  incoming: AnomalyEvent,
): AnomalyEvent[] {
  const next = existing.filter((ev) => ev.id !== incoming.id)
  next.push(incoming)
  return capAnomalies(sortAnomalies(next))
}

function mergeSortedFacets(prev: readonly string[], incoming: readonly string[]): string[] {
  if (incoming.length === 0) return prev as string[]
  const set = new Set(prev)
  let changed = false
  for (const item of incoming) {
    if (item && !set.has(item)) {
      if (set.size >= MAX_CLIENT_FACETS) break
      set.add(item)
      changed = true
    }
  }
  if (!changed) return prev as string[]
  return [...set].sort()
}

function sameListBy<T>(
  prev: readonly T[],
  next: readonly T[],
  eq: (a: T, b: T) => boolean,
): boolean {
  if (prev === next) return true
  if (prev.length !== next.length) return false
  for (let i = 0; i < prev.length; i++) {
    if (!eq(prev[i], next[i])) return false
  }
  return true
}

function sameFocusTarget(a: FocusTarget, b: FocusTarget): boolean {
  return (
    a.key === b.key &&
    a.tier === b.tier &&
    a.pinned === b.pinned &&
    a.score === b.score &&
    a.activeLogTails === b.activeLogTails &&
    a.crdFullPromoted === b.crdFullPromoted &&
    a.anomalyCount === b.anomalyCount &&
    a.topReason === b.topReason
  )
}

function sameContagion(a: ContagionAlert, b: ContagionAlert): boolean {
  return (
    a.id === b.id &&
    a.severity === b.severity &&
    a.totalOccurrences === b.totalOccurrences &&
    a.lastSeenMs === b.lastSeenMs &&
    a.affectedClusters.length === b.affectedClusters.length
  )
}

function sameCapsuleSummary(a: IncidentCapsuleSummary, b: IncidentCapsuleSummary): boolean {
  return (
    a.id === b.id &&
    a.status === b.status &&
    a.pinned === b.pinned &&
    a.recordCount === b.recordCount &&
    a.compressedBytes === b.compressedBytes &&
    a.sealedAtMs === b.sealedAtMs
  )
}

function sameRolloutGuard(a: RolloutGuardStatus, b: RolloutGuardStatus): boolean {
  return (
    a.id === b.id &&
    a.verdict === b.verdict &&
    a.score === b.score &&
    a.canaryWeight === b.canaryWeight &&
    a.updatedAtMs === b.updatedAtMs &&
    a.active === b.active
  )
}

function sameWaveBreaker(a: WaveBreaker, b: WaveBreaker): boolean {
  return (
    a.id === b.id &&
    a.state === b.state &&
    a.updatedAtMs === b.updatedAtMs &&
    a.resetBy === b.resetBy
  )
}

function sameSavedQuery(a: SavedStreamQuery, b: SavedStreamQuery): boolean {
  return (
    a.id === b.id &&
    a.name === b.name &&
    a.pinned === b.pinned &&
    a.watchBackground === b.watchBackground &&
    a.updatedAtMs === b.updatedAtMs &&
    a.useCount === b.useCount &&
    a.lastUsedAtMs === b.lastUsedAtMs
  )
}

function sortSavedQueries(list: readonly SavedStreamQuery[]): SavedStreamQuery[] {
  return [...list].sort((a, b) => {
    if (a.pinned !== b.pinned) return a.pinned ? -1 : 1
    if (a.useCount !== b.useCount) return a.useCount > b.useCount ? -1 : 1
    return a.name.localeCompare(b.name)
  })
}

function sameHorizonSummary(a: HorizonStats | null, b: HorizonStats): boolean {
  if (a === b) return true
  if (!a) return false
  return (
    a.usedBytes === b.usedBytes &&
    a.maxBytes === b.maxBytes &&
    a.bufferedRecords === b.bufferedRecords &&
    a.hotWindowSeconds === b.hotWindowSeconds &&
    a.warmWindowSeconds === b.warmWindowSeconds &&
    a.oldestSequence === b.oldestSequence &&
    a.latestSequence === b.latestSequence &&
    a.evictedCount === b.evictedCount &&
    a.coalescedCount === b.coalescedCount &&
    a.droppedCount === b.droppedCount &&
    a.ingestRatePerSec === b.ingestRatePerSec &&
    a.activeSubscriptions === b.activeSubscriptions &&
    a.activeLogTails === b.activeLogTails &&
    a.protobufWatchers === b.protobufWatchers &&
    a.crdMetadataWatchers === b.crdMetadataWatchers &&
    a.crdFullPromotions === b.crdFullPromotions &&
    a.filteredIngressCount === b.filteredIngressCount &&
    a.heapInuseBytes === b.heapInuseBytes &&
    a.cacheBytes === b.cacheBytes &&
    a.cpuUtilizationPct === b.cpuUtilizationPct &&
    a.goroutines === b.goroutines &&
    a.gcCycles === b.gcCycles
  )
}

function sameRecorderStats(a: FlightRecorderStats | null, b: FlightRecorderStats): boolean {
  if (a === b) return true
  if (!a) return false
  return (
    a.activeCaptures === b.activeCaptures &&
    a.totalTriggered === b.totalTriggered &&
    a.totalSealed === b.totalSealed &&
    a.store?.storedCapsules === b.store?.storedCapsules &&
    a.store?.usedDiskBytes === b.store?.usedDiskBytes &&
    a.store?.pinnedCapsules === b.store?.pinnedCapsules &&
    a.store?.evictedCount === b.store?.evictedCount
  )
}

function sameRecordingTrigger(a: RecordingTriggerRule, b: RecordingTriggerRule): boolean {
  return (
    a.id === b.id &&
    a.enabled === b.enabled &&
    a.hitCount === b.hitCount &&
    a.updatedAtMs === b.updatedAtMs &&
    a.lastTriggeredAtMs === b.lastTriggeredAtMs &&
    a.lastCapsuleId === b.lastCapsuleId &&
    a.lastError === b.lastError &&
    a.expression === b.expression
  )
}

function abortAndClear(ref: { current: AbortController | null }, reason: string) {
  const ctrl = ref.current
  if (!ctrl) return
  ref.current = null
  ctrl.abort(reason)
}

function hydrateSchemaWithKindCache(
  base: GetRecordingTriggerSchemaResponse,
  cache: Map<string, TriggerSchemaField[]>,
  directoryMode: boolean,
): GetRecordingTriggerSchemaResponse {
  if (cache.size === 0 && !directoryMode) return base
  let changed = false
  const nextTypes = base.types.map((t) => {
    const cached = cache.get(t.id)
    if (cached) {
      if (t.fields === cached) return t
      changed = true
      const cloned = t.clone()
      cloned.fields = cached
      if (cloned.fieldCount === 0) cloned.fieldCount = cached.length
      return cloned
    }
    if (directoryMode && t.fields.length > 0) {
      changed = true
      const cloned = t.clone()
      if (cloned.fieldCount === 0) cloned.fieldCount = t.fields.length
      cloned.fields = []
      return cloned
    }
    return t
  })
  if (!changed) return base
  const next = base.clone()
  next.types = nextTypes
  return next
}

const DEFAULT_CLIENT_FILTERS: StreamViewFilters = {
  cluster: "",
  namespace: "",
  kind: "",
  signal: "all",
  minSeverity: StreamSeverity.UNSPECIFIED,
  entityKey: "",
  search: "",
}

const EMPTY_RECORDS_WINDOW: WorkerRecordsWindow = {
  totalBuffered: 0,
  totalMatched: 0,
  windowStart: 0,
  items: [],
}

const INITIAL_TRANSPORT_STATS: WorkerTransportStats = {
  workerActive: false,
  gzipActive: false,
  bufferedRecords: 0,
  matchedRecords: 0,
  encodedBytes: 0,
  decodedBytes: 0,
}

const WORKER_VIEWPORT_WINDOW_SIZE = 80

export interface StreamFeedState {
  status: StreamStatus
  statusError: string | null
  paused: boolean
  queuedCount: number
  resyncRequired: boolean
  lastSequence: bigint
  records: StreamRecord[]
  recordsWindow: WorkerRecordsWindow
  transportStats: WorkerTransportStats
  anomalies: AnomalyEvent[]
  focusTargets: FocusTarget[]
  horizon: HorizonStats | null
  recorderStats: FlightRecorderStats | null
  contagions: ContagionAlert[]
  capsules: IncidentCapsuleSummary[]
  rolloutGuards: RolloutGuardStatus[]
  waveBreakers: WaveBreaker[]
  recordingTriggers: RecordingTriggerRule[]
  savedQueries: SavedStreamQuery[]
  triggerSchema: GetRecordingTriggerSchemaResponse | null
  loadingTriggerSchema: boolean
  loadingKindSchema: string | null
  activeCapsule: IncidentCapsule | null
  loadingCapsuleId: string | null
  observedClusters: string[]
  observedNamespaces: string[]
  observedKinds: string[]
  busyAction: string | null
  actionError: string | null
  requestViewport: (startIndex: number, count: number) => void
  togglePaused: () => void
  jumpToLive: () => void
  reconnect: () => void
  pinFocus: (target: { cluster?: string; namespace?: string; application?: string; pinned: boolean }) => Promise<void>
  setHotWindow: (seconds: number) => Promise<void>
  acknowledgeAnomaly: (anomalyId: string, resolve: boolean) => Promise<void>
  inspectCapsule: (capsuleId: string) => Promise<void>
  closeCapsule: () => void
  triggerCapture: (target: {
    cluster?: string
    namespace?: string
    application?: string
    reason?: string
    sealImmediately?: boolean
  }) => Promise<void>
  toggleCapsulePin: (capsuleId: string, pinned: boolean) => Promise<void>
  overrideWaveBreaker: (opts: {
    breakerId?: string
    trip?: boolean
    namespace?: string
    application?: string
    reason?: string
  }) => Promise<void>
  upsertRecordingTrigger: (rule: {
    id?: string
    name: string
    description?: string
    expression: string
    enabled: boolean
    cluster?: string
    namespace?: string
    application?: string
    severity?: StreamSeverity
    preWindowSeconds?: number
    postWindowSeconds?: number
    cooldownSeconds?: number
    sealImmediately?: boolean
  }) => Promise<RecordingTriggerRule | null>
  deleteRecordingTrigger: (triggerId: string) => Promise<boolean>
  upsertSavedQuery: (input: {
    id?: string
    name: string
    description?: string
    tags?: string[]
    pinned?: boolean
    watchBackground?: boolean
    hotWindowSeconds?: number
    cluster?: string
    namespace?: string
    kind?: string
    apiVersion?: string
    signal?: StreamServerFilter["signal"]
    minSeverity?: StreamSeverity
    search?: string
  }) => Promise<SavedStreamQuery | null>
  deleteSavedQuery: (queryId: string) => Promise<boolean>
  testRecordingTrigger: (req: {
    expression: string
    cluster?: string
    namespace?: string
    application?: string
    limit?: number
  }) => Promise<TestRecordingTriggerResponse | null>
  loadTriggerSchema: (refresh?: boolean) => Promise<void>
  loadKindSchema: (kind: string, typeId?: string) => Promise<void>
}

export interface UseStreamFeedOptions {
  /**
   * When false (e.g. operator is viewing Recorder / Rollouts / Horizon tabs),
   * incoming live record batches are buffered off-screen without triggering
   * React state commits until the Live stream tab becomes visible again.
   */
  liveStreamVisible?: boolean
  /**
   * Run WatchStream fetch, native C++ DecompressionStream("gzip") decompression,
   * binary protobuf decoding, 10,000-record ring buffering, and client-side
   * filtering in a dedicated Web Worker (enabled automatically for real
   * browser clients; falls back to in-process StreamClient in tests/SSR).
   */
  useWorker?: boolean
  clientFilters?: StreamViewFilters
  showResolved?: boolean
}

export function useStreamFeed(
  client: StreamClient = getStreamClient(),
  serverFilter: StreamServerFilter = DEFAULT_SERVER_FILTER,
  options?: UseStreamFeedOptions,
): StreamFeedState {
  const liveStreamVisible = options?.liveStreamVisible ?? true
  const clientFilters = options?.clientFilters ?? DEFAULT_CLIENT_FILTERS
  const showResolved = options?.showResolved ?? false
  const [workerFailed, setWorkerFailed] = useState(false)
  const workerEnabled =
    Boolean(options?.useWorker) && !workerFailed && typeof Worker !== "undefined" && typeof window !== "undefined"

  const [status, setStatus] = useState<StreamStatus>("connecting")
  const [statusError, setStatusError] = useState<string | null>(null)
  const [paused, setPaused] = useState(false)
  const [queuedCount, setQueuedCount] = useState(0)
  const [resyncRequired, setResyncRequired] = useState(false)
  const [lastSequence, setLastSequence] = useState<bigint>(0n)
  const [records, setRecords] = useState<StreamRecord[]>([])
  const [workerRecordsWindow, setWorkerRecordsWindow] = useState<WorkerRecordsWindow>(EMPTY_RECORDS_WINDOW)
  const [transportStats, setTransportStats] = useState<WorkerTransportStats>(INITIAL_TRANSPORT_STATS)
  const [anomalies, setAnomalies] = useState<AnomalyEvent[]>([])
  const [focusTargets, setFocusTargets] = useState<FocusTarget[]>([])
  const [horizon, setHorizon] = useState<HorizonStats | null>(null)
  const [recorderStats, setRecorderStats] = useState<FlightRecorderStats | null>(null)
  const [contagions, setContagions] = useState<ContagionAlert[]>([])
  const [capsules, setCapsules] = useState<IncidentCapsuleSummary[]>([])
  const [rolloutGuards, setRolloutGuards] = useState<RolloutGuardStatus[]>([])
  const [waveBreakers, setWaveBreakers] = useState<WaveBreaker[]>([])
  const [recordingTriggers, setRecordingTriggers] = useState<RecordingTriggerRule[]>([])
  const [savedQueries, setSavedQueries] = useState<SavedStreamQuery[]>([])
  const [triggerSchema, setTriggerSchema] = useState<GetRecordingTriggerSchemaResponse | null>(null)
  const [loadingTriggerSchema, setLoadingTriggerSchema] = useState(false)
  const [loadingKindSchema, setLoadingKindSchema] = useState<string | null>(null)
  const [activeCapsule, setActiveCapsule] = useState<IncidentCapsule | null>(null)
  const [loadingCapsuleId, setLoadingCapsuleId] = useState<string | null>(null)
  const [observedClusters, setObservedClusters] = useState<string[]>([])
  const [observedNamespaces, setObservedNamespaces] = useState<string[]>([])
  const [observedKinds, setObservedKinds] = useState<string[]>([])
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)

  const workerRef = useRef<Worker | null>(null)
  const workerStartedRef = useRef(false)
  const viewportRef = useRef({ start: 0, count: WORKER_VIEWPORT_WINDOW_SIZE })
  const serverFilterRef = useRef(serverFilter)
  const clientFiltersRef = useRef(clientFilters)
  const showResolvedRef = useRef(showResolved)

  const pausedRef = useRef(false)
  const liveStreamVisibleRef = useRef(liveStreamVisible)

  useEffect(() => {
    serverFilterRef.current = serverFilter
    clientFiltersRef.current = clientFilters
    showResolvedRef.current = showResolved
    liveStreamVisibleRef.current = liveStreamVisible
  }, [clientFilters, liveStreamVisible, serverFilter, showResolved])
  const lastSeqRef = useRef<bigint>(0n)
  const pendingRecordsRef = useRef<StreamRecord[]>([])
  const liveBurstRef = useRef<StreamRecord[]>([])
  const liveFlushTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const liveFlushRafRef = useRef<number | null>(null)
  const handleRef = useRef<ResilientStreamHandle | null>(null)
  const isInitialFilterMountRef = useRef(true)
  const mountedRef = useRef(true)
  const replaceSnapshotOnHandshakeRef = useRef(true)
  const kindSchemaCacheRef = useRef<Map<string, TriggerSchemaField[]>>(new Map())
  const schemaDirectoryModeRef = useRef(false)
  const schemaAbortRef = useRef<AbortController | null>(null)
  const kindSchemaAbortRef = useRef<AbortController | null>(null)
  const capsuleAbortRef = useRef<AbortController | null>(null)
  const testAbortRef = useRef<AbortController | null>(null)

  const { cluster, namespace, kind = "", signal, minSeverity, search } = serverFilter

  const cancelLiveFlush = useCallback(() => {
    if (liveFlushTimerRef.current !== null) {
      clearTimeout(liveFlushTimerRef.current)
      liveFlushTimerRef.current = null
    }
    if (liveFlushRafRef.current !== null && typeof window !== "undefined") {
      window.cancelAnimationFrame(liveFlushRafRef.current)
      liveFlushRafRef.current = null
    }
    liveBurstRef.current = []
  }, [])

  useEffect(() => {
    mountedRef.current = true
    const kindSchemaCache = kindSchemaCacheRef.current
    return () => {
      mountedRef.current = false
      cancelLiveFlush()
      pendingRecordsRef.current = []
      kindSchemaCache.clear()
      schemaDirectoryModeRef.current = false
      abortAndClear(schemaAbortRef, "unmounted")
      abortAndClear(kindSchemaAbortRef, "unmounted")
      abortAndClear(capsuleAbortRef, "unmounted")
      abortAndClear(testAbortRef, "unmounted")
    }
  }, [cancelLiveFlush])

  const flushLiveBurst = useCallback(() => {
    if (liveFlushTimerRef.current !== null) {
      clearTimeout(liveFlushTimerRef.current)
      liveFlushTimerRef.current = null
    }
    if (liveFlushRafRef.current !== null && typeof window !== "undefined") {
      window.cancelAnimationFrame(liveFlushRafRef.current)
      liveFlushRafRef.current = null
    }
    if (!mountedRef.current || liveBurstRef.current.length === 0) return
    const batch = liveBurstRef.current
    liveBurstRef.current = []
    setRecords((prev) => mergeRecordsNewestFirst(prev, batch))
    const seq = lastSeqRef.current
    setLastSequence((prev) => (prev === seq ? prev : seq))
  }, [])

  const scheduleFrameAlignedFlush = useCallback(() => {
    liveFlushTimerRef.current = null
    if (!mountedRef.current || liveBurstRef.current.length === 0) return
    if (
      typeof window !== "undefined" &&
      typeof window.requestAnimationFrame === "function" &&
      (typeof document === "undefined" || document.visibilityState !== "hidden")
    ) {
      if (liveFlushRafRef.current === null) {
        liveFlushRafRef.current = window.requestAnimationFrame(() => {
          liveFlushRafRef.current = null
          flushLiveBurst()
        })
      }
      return
    }
    flushLiveBurst()
  }, [flushLiveBurst])

  useEffect(() => {
    if (liveStreamVisible && liveBurstRef.current.length > 0 && !pausedRef.current) {
      flushLiveBurst()
    }
  }, [flushLiveBurst, liveStreamVisible])

  const scheduleLiveRecords = useCallback(
    (incoming: readonly StreamRecord[]) => {
      if (incoming.length === 0) return
      const buf = liveBurstRef.current
      for (let i = 0; i < incoming.length; i++) {
        buf.push(incoming[i])
      }
      // Compact in-memory buffer only if an off-tab or high-rate burst grows > 2x cap.
      if (buf.length > MAX_CLIENT_RECORDS * 2) {
        liveBurstRef.current = mergeRecordsNewestFirst([], buf, MAX_CLIENT_RECORDS)
      }
      if (!liveStreamVisibleRef.current) {
        return
      }
      if (liveFlushTimerRef.current === null && liveFlushRafRef.current === null) {
        liveFlushTimerRef.current = setTimeout(scheduleFrameAlignedFlush, LIVE_BATCH_COALESCE_MS)
      }
    },
    [scheduleFrameAlignedFlush],
  )

  const flushPending = useCallback(() => {
    if (pendingRecordsRef.current.length === 0) return
    const queued = pendingRecordsRef.current
    pendingRecordsRef.current = []
    setQueuedCount(0)
    setRecords((prev) => mergeRecordsNewestFirst(prev, queued))
  }, [])

  const applyHorizonFacets = useCallback((h?: HorizonStats) => {
    if (!h) return
    setHorizon((prev) => (sameHorizonSummary(prev, h) ? prev : h))
    if (h.observedClusters.length > 0) {
      setObservedClusters((prev) => mergeSortedFacets(prev, h.observedClusters))
    }
    if (h.observedNamespaces.length > 0) {
      setObservedNamespaces((prev) => mergeSortedFacets(prev, h.observedNamespaces))
    }
    if (h.observedKinds.length > 0) {
      setObservedKinds((prev) => mergeSortedFacets(prev, h.observedKinds))
    }
  }, [])

  const applyMessage = useCallback(
    (msg: WatchStreamResponse) => {
      switch (msg.payload.case) {
        case "handshake": {
          const hs = msg.payload.value
          if (hs.currentSequence > lastSeqRef.current) {
            lastSeqRef.current = hs.currentSequence
            setLastSequence(hs.currentSequence)
          }
          setResyncRequired(hs.resyncRequired)
          applyHorizonFacets(hs.horizon)
          setFocusTargets(hs.focusTargets.slice(0, MAX_CLIENT_FOCUS_TARGETS))
          setAnomalies(capAnomalies(sortAnomalies(hs.anomalies)))
          if (hs.recorderStats) setRecorderStats(hs.recorderStats)
          setContagions(hs.contagions)
          setCapsules(hs.capsules.slice(0, MAX_CLIENT_CAPSULES))
          setRolloutGuards(hs.rolloutGuards)
          setWaveBreakers(hs.waveBreakers)
          setRecordingTriggers(hs.recordingTriggers)
          setSavedQueries(hs.savedQueries)
          cancelLiveFlush()
          const shouldReplaceSnapshot = replaceSnapshotOnHandshakeRef.current || hs.resyncRequired
          replaceSnapshotOnHandshakeRef.current = false
          if (pausedRef.current) {
            pendingRecordsRef.current = mergeRecordsNewestFirst(
              pendingRecordsRef.current,
              hs.snapshotRecords,
              MAX_PAUSED_QUEUE,
            )
            setQueuedCount(pendingRecordsRef.current.length)
          } else if (shouldReplaceSnapshot) {
            // Authoritative snapshot on initial mount, filter change, or server resync.
            setRecords(mergeRecordsNewestFirst([], hs.snapshotRecords))
          } else if (hs.snapshotRecords.length > 0) {
            // Resuming after tab visibility/reconnect (afterSeq > 0): merge new records
            // without wiping existing buffered records off screen.
            setRecords((prev) => mergeRecordsNewestFirst(prev, hs.snapshotRecords))
          }
          break
        }
        case "batch": {
          const batch = msg.payload.value
          if (batch.latestSequence > lastSeqRef.current) {
            lastSeqRef.current = batch.latestSequence
          }
          if (batch.records.length === 0) break
          if (pausedRef.current) {
            pendingRecordsRef.current = mergeRecordsNewestFirst(
              pendingRecordsRef.current,
              batch.records,
              MAX_PAUSED_QUEUE,
            )
            setQueuedCount(pendingRecordsRef.current.length)
          } else {
            scheduleLiveRecords(batch.records)
          }
          break
        }
        case "anomaly": {
          const ev = msg.payload.value.event
          if (ev) {
            if (ev.sequence > lastSeqRef.current) {
              lastSeqRef.current = ev.sequence
            }
            setAnomalies((prev) => upsertAnomaly(prev, ev))
          }
          break
        }
        case "telemetry": {
          const tel = msg.payload.value
          applyHorizonFacets(tel.horizon)
          const latestSeq = lastSeqRef.current
          setLastSequence((prev) => (prev === latestSeq ? prev : latestSeq))
          const nextFocus = tel.focusTargets.slice(0, MAX_CLIENT_FOCUS_TARGETS)
          setFocusTargets((prev) => (sameListBy(prev, nextFocus, sameFocusTarget) ? prev : nextFocus))
          if (tel.recorderStats) {
            const nextStats = tel.recorderStats
            setRecorderStats((prev) => (sameRecorderStats(prev, nextStats) ? prev : nextStats))
          }
          if (tel.contagions.length > 0 || tel.recorderStats) {
            setContagions((prev) => (sameListBy(prev, tel.contagions, sameContagion) ? prev : tel.contagions))
          }
          if (tel.capsules.length > 0 || tel.recorderStats) {
            const nextCaps = tel.capsules.slice(0, MAX_CLIENT_CAPSULES)
            setCapsules((prev) => (sameListBy(prev, nextCaps, sameCapsuleSummary) ? prev : nextCaps))
          }
          if (tel.rolloutGuards.length > 0 || tel.recorderStats) {
            setRolloutGuards((prev) =>
              sameListBy(prev, tel.rolloutGuards, sameRolloutGuard) ? prev : tel.rolloutGuards,
            )
          }
          if (tel.waveBreakers.length > 0 || tel.recorderStats) {
            setWaveBreakers((prev) =>
              sameListBy(prev, tel.waveBreakers, sameWaveBreaker) ? prev : tel.waveBreakers,
            )
          }
          if (tel.recordingTriggers.length > 0 || tel.recorderStats) {
            setRecordingTriggers((prev) =>
              sameListBy(prev, tel.recordingTriggers, sameRecordingTrigger) ? prev : tel.recordingTriggers,
            )
          }
          if (tel.savedQueries.length > 0 || tel.recorderStats) {
            setSavedQueries((prev) =>
              sameListBy(prev, tel.savedQueries, sameSavedQuery) ? prev : tel.savedQueries,
            )
          }
          break
        }
        case "heartbeat": {
          const hb = msg.payload.value
          if (hb.sequence > lastSeqRef.current) {
            lastSeqRef.current = hb.sequence
          }
          if (hb.resyncRequired) {
            setResyncRequired(true)
          }
          break
        }
        default:
          break
      }
    },
    [applyHorizonFacets, cancelLiveFlush, scheduleLiveRecords],
  )

  const postToWorker = useCallback((msg: StreamWorkerInMessage) => {
    workerRef.current?.postMessage(msg)
  }, [])

  const applyWorkerPatch = useCallback((patch: StreamWorkerStatePatch) => {
    if (patch.recordsWindow !== undefined) {
      setWorkerRecordsWindow(patch.recordsWindow)
      setRecords(patch.recordsWindow.items)
    }
    if (patch.anomalies !== undefined) setAnomalies(patch.anomalies)
    if (patch.focusTargets !== undefined) setFocusTargets(patch.focusTargets)
    if (patch.horizon !== undefined) setHorizon(patch.horizon)
    if (patch.recorderStats !== undefined) setRecorderStats(patch.recorderStats)
    if (patch.contagions !== undefined) setContagions(patch.contagions)
    if (patch.capsules !== undefined) setCapsules(patch.capsules)
    if (patch.rolloutGuards !== undefined) setRolloutGuards(patch.rolloutGuards)
    if (patch.waveBreakers !== undefined) setWaveBreakers(patch.waveBreakers)
    if (patch.recordingTriggers !== undefined) setRecordingTriggers(patch.recordingTriggers)
    if (patch.savedQueries !== undefined) setSavedQueries(patch.savedQueries)
    if (patch.observedClusters !== undefined) setObservedClusters(patch.observedClusters)
    if (patch.observedNamespaces !== undefined) setObservedNamespaces(patch.observedNamespaces)
    if (patch.observedKinds !== undefined) setObservedKinds(patch.observedKinds)
    if (patch.lastSequence !== undefined) {
      lastSeqRef.current = patch.lastSequence
      setLastSequence(patch.lastSequence)
    }
    if (patch.queuedCount !== undefined) setQueuedCount(patch.queuedCount)
    if (patch.resyncRequired !== undefined) setResyncRequired(patch.resyncRequired)
    if (patch.transportStats !== undefined) setTransportStats(patch.transportStats)
  }, [])

  // Dedicated Web Worker transport lifecycle (binary protobuf + native C++ gzip decompression
  // + 10,000-record off-main-thread ring buffer + off-thread filtering & telemetry diffing).
  useEffect(() => {
    if (!workerEnabled) return
    let worker: Worker
    try {
      worker = new Worker(new URL("./stream-feed.worker.ts", import.meta.url), { type: "module" })
    } catch {
      queueMicrotask(() => {
        if (mountedRef.current) setWorkerFailed(true)
      })
      return
    }
    workerRef.current = worker
    workerStartedRef.current = false
    let disposed = false

    const handleWorkerMessage = (event: MessageEvent<StreamWorkerOutMessage>) => {
      if (disposed || !mountedRef.current) return
      const msg = event.data
      if (msg.type === "status") {
        setStatus(msg.status)
        setStatusError(msg.error)
      } else if (msg.type === "patch") {
        applyWorkerPatch(msg.patch)
      } else if (msg.type === "unauthorized") {
        void recoverUnauthorized(msg.rejectedBearer)
          .then((renewed) => {
            if (disposed) return
            if (!renewed) {
              redirectToLogin()
              return
            }
            worker.postMessage({
              type: "reconnect",
              bearer: renewed,
            } satisfies StreamWorkerInMessage)
          })
          .catch(() => {})
      }
    }

    const handleWorkerError = () => {
      if (disposed) return
      worker.terminate()
      if (workerRef.current === worker) {
        workerRef.current = null
        workerStartedRef.current = false
      }
      setWorkerFailed(true)
    }

    worker.addEventListener("message", handleWorkerMessage)
    worker.addEventListener("error", handleWorkerError)

    const onVisibilityChange = () => {
      if (disposed) return
      worker.postMessage({
        type: "tab-visibility",
        hidden: document.visibilityState === "hidden",
      } satisfies StreamWorkerInMessage)
    }
    document.addEventListener("visibilitychange", onVisibilityChange)

    const unsubSession = subscribeSession(() => {
      if (disposed || !workerStartedRef.current) return
      void ensureValidSession()
        .then((bearer) => {
          if (disposed) return
          worker.postMessage({
            type: "set-auth",
            bearer,
            identity: sessionIdentity(),
          } satisfies StreamWorkerInMessage)
        })
        .catch(() => {})
    })

    void ensureValidSession()
      .catch(() => null)
      .then((bearer) => {
        if (disposed) return
        workerStartedRef.current = true
        worker.postMessage({
          type: "start",
          baseUrl: window.location.origin,
          serverFilter: serverFilterRef.current,
          clientFilters: clientFiltersRef.current,
          showResolved: showResolvedRef.current,
          visible: liveStreamVisibleRef.current,
          paused: pausedRef.current,
          viewportStart: viewportRef.current.start,
          viewportCount: viewportRef.current.count,
          bearer,
          identity: sessionIdentity(),
        } satisfies StreamWorkerInMessage)
      })

    return () => {
      disposed = true
      document.removeEventListener("visibilitychange", onVisibilityChange)
      unsubSession()
      worker.removeEventListener("message", handleWorkerMessage)
      worker.removeEventListener("error", handleWorkerError)
      try {
        worker.postMessage({ type: "stop" } satisfies StreamWorkerInMessage)
      } catch {
        // Ignore terminated worker errors.
      }
      worker.terminate()
      if (workerRef.current === worker) {
        workerRef.current = null
        workerStartedRef.current = false
      }
    }
  }, [applyWorkerPatch, workerEnabled])

  // Sync server-side filter scope updates into the running Worker.
  useEffect(() => {
    if (!workerEnabled || !workerStartedRef.current || !workerRef.current) return
    const nextFilter: StreamServerFilter = { cluster, namespace, kind, signal, minSeverity, search }
    viewportRef.current = { start: 0, count: WORKER_VIEWPORT_WINDOW_SIZE }
    void ensureValidSession()
      .catch(() => null)
      .then((bearer) => {
        if (!workerRef.current || !workerStartedRef.current) return
        workerRef.current.postMessage({
          type: "update-server-filter",
          serverFilter: nextFilter,
          bearer,
        } satisfies StreamWorkerInMessage)
      })
  }, [cluster, kind, minSeverity, namespace, search, signal, workerEnabled])

  const {
    cluster: cfCluster,
    entityKey: cfEntityKey,
    kind: cfKind,
    minSeverity: cfMinSeverity,
    namespace: cfNamespace,
    search: cfSearch,
    signal: cfSignal,
  } = clientFilters

  // Sync client-side search / entity / signal / CRD kind filters into the Worker off-thread filter index.
  useEffect(() => {
    if (!workerEnabled || !workerStartedRef.current || !workerRef.current) return
    viewportRef.current = { start: 0, count: WORKER_VIEWPORT_WINDOW_SIZE }
    workerRef.current.postMessage({
      type: "update-client-filter",
      clientFilters: {
        cluster: cfCluster,
        entityKey: cfEntityKey,
        kind: cfKind,
        minSeverity: cfMinSeverity,
        namespace: cfNamespace,
        search: cfSearch,
        signal: cfSignal,
      },
      showResolved,
      viewportStart: 0,
      viewportCount: WORKER_VIEWPORT_WINDOW_SIZE,
    } satisfies StreamWorkerInMessage)
  }, [
    cfCluster,
    cfEntityKey,
    cfKind,
    cfMinSeverity,
    cfNamespace,
    cfSearch,
    cfSignal,
    showResolved,
    workerEnabled,
  ])

  // Sync off-tab visibility gating into the Worker so non-stream tabs get 0 record postMessages.
  useEffect(() => {
    if (!workerEnabled || !workerStartedRef.current || !workerRef.current) return
    workerRef.current.postMessage({
      type: "set-visible",
      visible: liveStreamVisible,
    } satisfies StreamWorkerInMessage)
  }, [liveStreamVisible, workerEnabled])

  const requestViewport = useCallback(
    (startIndex: number, count: number) => {
      const nextStart = Math.max(0, startIndex)
      const nextCount = Math.max(60, count)
      viewportRef.current = { start: nextStart, count: nextCount }
      if (workerRef.current && workerStartedRef.current) {
        workerRef.current.postMessage({
          type: "set-viewport",
          viewportStart: nextStart,
          viewportCount: nextCount,
        } satisfies StreamWorkerInMessage)
      }
    },
    [],
  )

  useEffect(() => {
    if (workerEnabled) return
    // Reset cursor when the server-side Query Horizon subscription scope changes
    // so the fresh handshake returns the authoritative filtered snapshot.
    if (!isInitialFilterMountRef.current) {
      lastSeqRef.current = 0n
      pendingRecordsRef.current = []
    }
    isInitialFilterMountRef.current = false

    const protoSignals = signalFilterToProtoSignals(signal)
    const parsedKind = parseKindFilterValue(kind)
    const effectiveSearch = buildServerSearchWithAPIVersion(search, parsedKind.apiVersion)
    const protoFilter =
      cluster ||
      namespace ||
      parsedKind.kind ||
      protoSignals.length > 0 ||
      minSeverity !== StreamSeverity.UNSPECIFIED ||
      effectiveSearch
        ? {
            clusters: cluster ? [cluster] : [],
            namespaces: namespace ? [namespace] : [],
            kinds: parsedKind.kind ? [parsedKind.kind] : [],
            signals: protoSignals,
            minSeverity,
            search: effectiveSearch,
          }
        : undefined

    // Only fall back to unary GetStreamSnapshot if WatchStream's initial
    // handshake has not arrived within SNAPSHOT_FALLBACK_DELAY_MS; avoids
    // transferring the full 240-record snapshot twice on every mount/filter.
    let snapController: AbortController | null = null
    let sawLiveHandshake = false
    let snapFallbackTimer: ReturnType<typeof setTimeout> | null = null
    if (typeof client.getStreamSnapshot === "function") {
      snapFallbackTimer = setTimeout(() => {
        snapFallbackTimer = null
        if (sawLiveHandshake || !mountedRef.current) return
        snapController = new AbortController()
        const signalRef = snapController.signal
        void Promise.resolve(
          client.getStreamSnapshot(
            { filter: protoFilter, limit: SNAPSHOT_LIMIT },
            { signal: signalRef },
          ),
        )
          .then((snap) => {
            if (!snap || signalRef.aborted || sawLiveHandshake || !mountedRef.current) return
            if (snap.currentSequence > lastSeqRef.current) {
              lastSeqRef.current = snap.currentSequence
              setLastSequence(snap.currentSequence)
            }
            applyHorizonFacets(snap.horizon)
            if (snap.focusTargets.length > 0) setFocusTargets(snap.focusTargets.slice(0, MAX_CLIENT_FOCUS_TARGETS))
            if (snap.anomalies.length > 0) setAnomalies(capAnomalies(sortAnomalies(snap.anomalies)))
            if (snap.records.length > 0 && !pausedRef.current) {
              setRecords((prev) => (prev.length === 0 ? mergeRecordsNewestFirst([], snap.records) : prev))
            }
          })
          .catch(() => {})
      }, SNAPSHOT_FALLBACK_DELAY_MS)
    }

    const stream = createResilientStream<WatchStreamResponse>({
      open: ({ signal: abortSignal, reason }) => {
        const afterSeq = reason === "initial" ? 0n : lastSeqRef.current
        replaceSnapshotOnHandshakeRef.current = afterSeq === 0n
        return client.watchStream(
          {
            afterSequence: afterSeq,
            filter: protoFilter,
            includeSnapshot: afterSeq === 0n,
            snapshotLimit: SNAPSHOT_LIMIT,
            heartbeatIntervalSeconds: HEARTBEAT_INTERVAL_SEC,
          },
          { signal: abortSignal },
        )
      },
      onMessage: (msg) => {
        if (msg.payload.case === "handshake") {
          sawLiveHandshake = true
          if (snapFallbackTimer !== null) {
            clearTimeout(snapFallbackTimer)
            snapFallbackTimer = null
          }
          if (snapController) {
            const ctrl = snapController
            snapController = null
            ctrl.abort("handshake")
          }
        }
        applyMessage(msg)
      },
      isHeartbeat: (msg) => msg.payload.case === "heartbeat",
      onStatusChange: (next, detail) => {
        setStatus(next)
        setStatusError(detail?.error ?? null)
      },
      onIdentityReset: () => {
        cancelLiveFlush()
        lastSeqRef.current = 0n
        pendingRecordsRef.current = []
        kindSchemaCacheRef.current.clear()
        schemaDirectoryModeRef.current = false
        setLastSequence(0n)
        setQueuedCount(0)
        setRecords([])
        setAnomalies([])
        setFocusTargets([])
        setHorizon(null)
        setRecorderStats(null)
        setContagions([])
        setCapsules([])
        setRecordingTriggers([])
        setSavedQueries([])
        setTriggerSchema(null)
        setActiveCapsule(null)
      },
      reconnectOnEOF: true,
      pauseWhenHidden: true,
      heartbeatTimeoutMs: HEARTBEAT_TIMEOUT_MS,
    })

    handleRef.current = stream
    stream.start()
    return () => {
      cancelLiveFlush()
      if (snapFallbackTimer !== null) {
        clearTimeout(snapFallbackTimer)
        snapFallbackTimer = null
      }
      if (snapController) {
        const ctrl = snapController
        snapController = null
        ctrl.abort("cleanup")
      }
      stream.stop()
      handleRef.current = null
    }
  }, [applyHorizonFacets, applyMessage, cancelLiveFlush, client, cluster, kind, namespace, signal, minSeverity, search, workerEnabled])

  const togglePaused = useCallback(() => {
    setPaused((prev) => {
      const next = !prev
      pausedRef.current = next
      if (workerRef.current && workerStartedRef.current) {
        workerRef.current.postMessage({
          type: "set-paused",
          paused: next,
          flushPending: !next,
        } satisfies StreamWorkerInMessage)
      } else if (!next) {
        flushPending()
      }
      return next
    })
  }, [flushPending])

  const jumpToLive = useCallback(() => {
    pausedRef.current = false
    setPaused(false)
    if (workerRef.current && workerStartedRef.current) {
      workerRef.current.postMessage({
        type: "set-paused",
        paused: false,
        flushPending: true,
      } satisfies StreamWorkerInMessage)
      if (resyncRequired) {
        setResyncRequired(false)
        void ensureValidSession()
          .catch(() => null)
          .then((bearer) => {
            workerRef.current?.postMessage({
              type: "reconnect",
              bearer,
              resetCursor: true,
            } satisfies StreamWorkerInMessage)
          })
      }
      return
    }
    flushPending()
    if (resyncRequired) {
      lastSeqRef.current = 0n
      setResyncRequired(false)
      handleRef.current?.reconnectNow()
    }
  }, [flushPending, resyncRequired])

  const reconnect = useCallback(() => {
    setResyncRequired(false)
    if (workerRef.current && workerStartedRef.current) {
      void ensureValidSession()
        .catch(() => null)
        .then((bearer) => {
          workerRef.current?.postMessage({
            type: "reconnect",
            bearer,
            resetCursor: false,
          } satisfies StreamWorkerInMessage)
        })
      return
    }
    handleRef.current?.reconnectNow()
  }, [])

  const pinFocus = useCallback(
    async (target: { cluster?: string; namespace?: string; application?: string; pinned: boolean }) => {
      const key = `focus:${target.namespace ?? ""}/${target.application ?? target.cluster ?? ""}`
      setBusyAction(key)
      setActionError(null)
      try {
        const resp = await client.setStreamFocus({
          cluster: target.cluster ?? "",
          namespace: target.namespace ?? "",
          application: target.application ?? "",
          pinned: target.pinned,
        })
        applyHorizonFacets(resp.horizon)
        if (resp.focusTargets.length > 0) setFocusTargets(resp.focusTargets)
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to update stream focus")
      } finally {
        setBusyAction(null)
      }
    },
    [applyHorizonFacets, client],
  )

  const setHotWindow = useCallback(
    async (seconds: number) => {
      setBusyAction(`window:${seconds}`)
      setActionError(null)
      try {
        const resp = await client.setStreamFocus({ hotWindowSeconds: seconds })
        applyHorizonFacets(resp.horizon)
        if (resp.focusTargets.length > 0) setFocusTargets(resp.focusTargets)
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to adjust horizon window")
      } finally {
        setBusyAction(null)
      }
    },
    [applyHorizonFacets, client],
  )

  const acknowledgeAnomaly = useCallback(
    async (anomalyId: string, resolve: boolean) => {
      setBusyAction(`anomaly:${anomalyId}`)
      setActionError(null)
      try {
        const resp = await client.acknowledgeAnomaly({ anomalyId, resolve })
        if (resp.event) {
          setAnomalies((prev) => upsertAnomaly(prev, resp.event!))
          postToWorker({ type: "upsert-anomaly", anomaly: resp.event })
        }
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to update anomaly status")
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const inspectCapsule = useCallback(
    async (capsuleId: string) => {
      if (!client.getIncidentCapsule) return
      abortAndClear(capsuleAbortRef, "superseded")
      const ctrl = new AbortController()
      capsuleAbortRef.current = ctrl
      setLoadingCapsuleId(capsuleId)
      setActionError(null)
      try {
        const resp = await client.getIncidentCapsule({ capsuleId }, { signal: ctrl.signal })
        if (!mountedRef.current || ctrl.signal.aborted) return
        if (resp.capsule) {
          setActiveCapsule(resp.capsule)
        }
      } catch (err) {
        if (!mountedRef.current || ctrl.signal.aborted) return
        setActionError(err instanceof Error ? err.message : "Failed to load incident capsule")
      } finally {
        if (capsuleAbortRef.current === ctrl) {
          capsuleAbortRef.current = null
          if (mountedRef.current) {
            setLoadingCapsuleId(null)
          }
        }
      }
    },
    [client],
  )

  const closeCapsule = useCallback(() => {
    abortAndClear(capsuleAbortRef, "closed")
    setActiveCapsule(null)
  }, [])

  const triggerCapture = useCallback(
    async (target: {
      cluster?: string
      namespace?: string
      application?: string
      reason?: string
      sealImmediately?: boolean
    }) => {
      if (!client.triggerFlightCapture) return
      setBusyAction("capture:trigger")
      setActionError(null)
      try {
        const resp = await client.triggerFlightCapture({
          cluster: target.cluster ?? "",
          namespace: target.namespace ?? "",
          application: target.application ?? "",
          reason: target.reason ?? "Operator-triggered Black-Box capture",
          severity: StreamSeverity.ERROR,
          sealImmediately: target.sealImmediately ?? false,
        })
        if (resp.stats) setRecorderStats(resp.stats)
        if (resp.capsule) {
          setCapsules((prev) => [resp.capsule!, ...prev.filter((c) => c.id !== resp.capsule!.id)])
          if (client.getIncidentCapsule) {
            const full = await client.getIncidentCapsule({ capsuleId: resp.capsule.id })
            if (full.capsule) setActiveCapsule(full.capsule)
          }
        }
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to trigger Flight Recorder capture")
      } finally {
        setBusyAction(null)
      }
    },
    [client],
  )

  const toggleCapsulePin = useCallback(
    async (capsuleId: string, pinned: boolean) => {
      if (!client.setCapsulePin) return
      setBusyAction(`capsule-pin:${capsuleId}`)
      setActionError(null)
      try {
        const resp = await client.setCapsulePin({ capsuleId, pinned })
        if (resp.stats) setRecorderStats(resp.stats)
        if (resp.capsule) {
          setCapsules((prev) => prev.map((c) => (c.id === capsuleId ? resp.capsule! : c)))
          postToWorker({ type: "patch-capsule-pin", capsuleId, pinned: resp.capsule.pinned })
          setActiveCapsule((prev) => {
            if (!prev || prev.summary?.id !== capsuleId) return prev
            return Object.assign(Object.create(Object.getPrototypeOf(prev)), prev, {
              summary: resp.capsule,
            }) as IncidentCapsule
          })
        }
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to update capsule pin")
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const overrideWaveBreaker = useCallback(
    async (opts: {
      breakerId?: string
      trip?: boolean
      namespace?: string
      application?: string
      reason?: string
    }) => {
      if (!client.overrideWaveBreaker) return
      const key = opts.trip ? "wave:trip" : `wave-reset:${opts.breakerId ?? ""}`
      setBusyAction(key)
      setActionError(null)
      try {
        const resp = await client.overrideWaveBreaker({
          breakerId: opts.breakerId ?? "",
          trip: Boolean(opts.trip),
          namespace: opts.namespace ?? "",
          application: opts.application ?? "",
          reason: opts.reason ?? (opts.trip ? "Manual operator wave halt" : "Cleared by operator in Stream console"),
        })
        if (resp.breaker) {
          setWaveBreakers((prev) => [resp.breaker!, ...prev.filter((b) => b.id !== resp.breaker!.id)])
          postToWorker({ type: "upsert-breaker", breaker: resp.breaker })
        }
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to update wave circuit-breaker")
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const upsertRecordingTrigger = useCallback(
    async (rule: {
      id?: string
      name: string
      description?: string
      expression: string
      enabled: boolean
      cluster?: string
      namespace?: string
      application?: string
      severity?: StreamSeverity
      preWindowSeconds?: number
      postWindowSeconds?: number
      cooldownSeconds?: number
      sealImmediately?: boolean
    }) => {
      if (!client.upsertRecordingTrigger) return null
      setBusyAction(rule.id ? `trigger:save:${rule.id}` : "trigger:save:new")
      setActionError(null)
      try {
        const resp = await client.upsertRecordingTrigger({
          trigger: {
            id: rule.id ?? "",
            name: rule.name,
            description: rule.description ?? "",
            expression: rule.expression,
            enabled: rule.enabled,
            cluster: rule.cluster ?? "",
            namespace: rule.namespace ?? "",
            application: rule.application ?? "",
            severity: rule.severity ?? StreamSeverity.UNSPECIFIED,
            preWindowSeconds: rule.preWindowSeconds ?? 0,
            postWindowSeconds: rule.postWindowSeconds ?? 0,
            cooldownSeconds: rule.cooldownSeconds ?? 60,
            sealImmediately: Boolean(rule.sealImmediately),
          },
        })
        if (resp.trigger) {
          const saved = resp.trigger
          setRecordingTriggers((prev) => {
            const exists = prev.some((t) => t.id === saved.id)
            return exists ? prev.map((t) => (t.id === saved.id ? saved : t)) : [...prev, saved]
          })
          postToWorker({ type: "upsert-trigger", trigger: saved })
          return saved
        }
        return null
      } catch (err) {
        const message = err instanceof Error ? err.message : "Failed to save CEL recording trigger"
        setActionError(message)
        throw err
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const deleteRecordingTrigger = useCallback(
    async (triggerId: string) => {
      if (!client.deleteRecordingTrigger) return false
      setBusyAction(`trigger:delete:${triggerId}`)
      setActionError(null)
      try {
        const resp = await client.deleteRecordingTrigger({ triggerId })
        if (resp.deleted) {
          setRecordingTriggers((prev) => prev.filter((t) => t.id !== triggerId))
          postToWorker({ type: "remove-trigger", triggerId })
        }
        return resp.deleted
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to delete recording trigger")
        return false
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const upsertSavedQuery = useCallback(
    async (input: {
      id?: string
      name: string
      description?: string
      tags?: string[]
      pinned?: boolean
      watchBackground?: boolean
      hotWindowSeconds?: number
      cluster?: string
      namespace?: string
      kind?: string
      apiVersion?: string
      signal?: StreamServerFilter["signal"]
      minSeverity?: StreamSeverity
      search?: string
    }) => {
      if (!client.upsertSavedQuery) return null
      setBusyAction(input.id ? `saved-query:save:${input.id}` : "saved-query:save:new")
      setActionError(null)
      try {
        const parsedKind = parseKindFilterValue(input.kind ?? "")
        const apiVersion = (input.apiVersion ?? parsedKind.apiVersion ?? "").trim()
        const signals = input.signal ? signalFilterToProtoSignals(input.signal) : []
        const resp = await client.upsertSavedQuery({
          query: {
            id: input.id ?? "",
            name: input.name,
            description: input.description ?? "",
            tags: input.tags ?? [],
            pinned: Boolean(input.pinned),
            watchBackground: Boolean(input.watchBackground),
            hotWindowSeconds: input.hotWindowSeconds ?? 0,
            filter: {
              clusters: input.cluster ? [input.cluster] : [],
              namespaces: input.namespace ? [input.namespace] : [],
              kinds: parsedKind.kind ? [parsedKind.kind] : [],
              apiVersions: apiVersion ? [apiVersion] : [],
              signals,
              minSeverity: input.minSeverity ?? StreamSeverity.UNSPECIFIED,
              search: (input.search ?? "").trim(),
            },
          },
        })
        if (resp.query) {
          const saved = resp.query
          setSavedQueries((prev) => sortSavedQueries([...prev.filter((q) => q.id !== saved.id), saved]))
          postToWorker({ type: "upsert-saved-query", query: saved })
          return saved
        }
        return null
      } catch (err) {
        const message = err instanceof Error ? err.message : "Failed to save stream query"
        setActionError(message)
        throw err
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const deleteSavedQuery = useCallback(
    async (queryId: string) => {
      if (!client.deleteSavedQuery) return false
      setBusyAction(`saved-query:delete:${queryId}`)
      setActionError(null)
      try {
        const resp = await client.deleteSavedQuery({ queryId })
        if (resp.deleted) {
          setSavedQueries((prev) => prev.filter((q) => q.id !== queryId))
          postToWorker({ type: "remove-saved-query", queryId })
        }
        return resp.deleted
      } catch (err) {
        setActionError(err instanceof Error ? err.message : "Failed to delete saved stream query")
        return false
      } finally {
        setBusyAction(null)
      }
    },
    [client, postToWorker],
  )

  const testRecordingTrigger = useCallback(
    async (req: {
      expression: string
      cluster?: string
      namespace?: string
      application?: string
      limit?: number
    }) => {
      if (!client.testRecordingTrigger) return null
      abortAndClear(testAbortRef, "superseded")
      const ctrl = new AbortController()
      testAbortRef.current = ctrl
      setBusyAction("trigger:test")
      setActionError(null)
      try {
        const resp = await client.testRecordingTrigger(
          {
            expression: req.expression,
            cluster: req.cluster ?? "",
            namespace: req.namespace ?? "",
            application: req.application ?? "",
            limit: req.limit ?? 1000,
          },
          { signal: ctrl.signal },
        )
        if (!mountedRef.current || ctrl.signal.aborted) return null
        return resp
      } catch (err) {
        if (!mountedRef.current || ctrl.signal.aborted) return null
        setActionError(err instanceof Error ? err.message : "Failed to test CEL expression")
        return null
      } finally {
        if (testAbortRef.current === ctrl) {
          testAbortRef.current = null
          if (mountedRef.current) {
            setBusyAction(null)
          }
        }
      }
    },
    [client],
  )

  const loadTriggerSchema = useCallback(
    async (refresh = false) => {
      if (!client.getRecordingTriggerSchema) return
      abortAndClear(schemaAbortRef, "superseded")
      const ctrl = new AbortController()
      schemaAbortRef.current = ctrl
      if (refresh) {
        kindSchemaCacheRef.current.clear()
      }
      setLoadingTriggerSchema(true)
      try {
        // Fetch compact type directory first (~35KB vs 1.3MB full cluster catalog);
        // individual Kind/CRD OpenAPI v3 fields are lazily hydrated on selection.
        const resp = await client.getRecordingTriggerSchema(
          { refresh, omitFields: true },
          { signal: ctrl.signal },
        )
        if (!mountedRef.current || ctrl.signal.aborted || !resp) return
        // Detect whether the server responded in compact directory mode (fields omitted)
        // vs full-payload mode (e.g. legacy servers or unit-test mocks).
        const isDirectoryMode = resp.types.some((t) => t.fields.length === 0 && t.fieldCount > 0)
        schemaDirectoryModeRef.current = isDirectoryMode
        const hydrated = hydrateSchemaWithKindCache(resp, kindSchemaCacheRef.current, isDirectoryMode)
        setTriggerSchema(hydrated)
        // Hydrate signal:any fields upfront if omitted so the default visual builder is ready.
        const anyType = hydrated.types.find((t) => t.id === "signal:any")
        if (anyType && anyType.fields.length === 0) {
          await client
            .getRecordingTriggerSchema({ kind: anyType.kind }, { signal: ctrl.signal })
            .then((anyResp) => {
              if (!mountedRef.current || ctrl.signal.aborted || !anyResp) return
              const fetched = anyResp.types.find((t) => t.id === "signal:any") ?? anyResp.types[0]
              if (!fetched || fetched.fields.length === 0) return
              kindSchemaCacheRef.current.set(fetched.id, fetched.fields)
              setTriggerSchema((prev) =>
                prev
                  ? hydrateSchemaWithKindCache(
                      prev,
                      kindSchemaCacheRef.current,
                      schemaDirectoryModeRef.current,
                    )
                  : prev,
              )
            })
            .catch(() => {})
        }
      } catch {
        // Best-effort schema discovery; manual CEL input always stays available.
      } finally {
        if (schemaAbortRef.current === ctrl) {
          schemaAbortRef.current = null
          if (mountedRef.current) {
            setLoadingTriggerSchema(false)
          }
        }
      }
    },
    [client],
  )

  const loadKindSchema = useCallback(
    async (kind: string, typeId?: string) => {
      if (!client.getRecordingTriggerSchema || !kind.trim()) return
      if (typeId && kindSchemaCacheRef.current.has(typeId)) {
        // Promote hit to MRU in our bounded 12-kind LRU cache.
        const cached = kindSchemaCacheRef.current.get(typeId)!
        kindSchemaCacheRef.current.delete(typeId)
        kindSchemaCacheRef.current.set(typeId, cached)
        setTriggerSchema((prev) =>
          prev
            ? hydrateSchemaWithKindCache(
                prev,
                kindSchemaCacheRef.current,
                schemaDirectoryModeRef.current,
              )
            : prev,
        )
        return
      }
      abortAndClear(kindSchemaAbortRef, "superseded")
      const ctrl = new AbortController()
      kindSchemaAbortRef.current = ctrl
      setLoadingKindSchema(kind)
      try {
        const resp = await client.getRecordingTriggerSchema(
          { kind: kind.trim() },
          { signal: ctrl.signal },
        )
        if (!mountedRef.current || ctrl.signal.aborted || !resp || resp.types.length === 0) return
        const cache = kindSchemaCacheRef.current
        for (const t of resp.types) {
          if (t.fields.length === 0) continue
          cache.delete(t.id)
          cache.set(t.id, t.fields)
          while (cache.size > MAX_CACHED_KIND_SCHEMAS) {
            // Evict the oldest non-signal:any entry so global stream fields stay warm.
            let evicted = false
            for (const candidateKey of cache.keys()) {
              if (candidateKey === "signal:any") continue
              cache.delete(candidateKey)
              evicted = true
              break
            }
            if (!evicted) break
          }
        }
        setTriggerSchema((prev) => {
          if (!prev) return resp
          return hydrateSchemaWithKindCache(prev, cache, schemaDirectoryModeRef.current)
        })
      } catch {
        // Best-effort lazy field load.
      } finally {
        if (kindSchemaAbortRef.current === ctrl) {
          kindSchemaAbortRef.current = null
          if (mountedRef.current) {
            setLoadingKindSchema(null)
          }
        }
      }
    },
    [client],
  )

  const fallbackCompiledFilters = useMemo(
    () =>
      workerEnabled
        ? null
        : compileStreamViewFilters({
            cluster: cfCluster,
            entityKey: cfEntityKey,
            kind: cfKind,
            minSeverity: cfMinSeverity,
            namespace: cfNamespace,
            search: cfSearch,
            signal: cfSignal,
          }),
    [
      cfCluster,
      cfEntityKey,
      cfKind,
      cfMinSeverity,
      cfNamespace,
      cfSearch,
      cfSignal,
      workerEnabled,
    ],
  )

  const recordsWindow = useMemo<WorkerRecordsWindow>(() => {
    if (workerEnabled) return workerRecordsWindow
    if (!fallbackCompiledFilters) return EMPTY_RECORDS_WINDOW
    const matched = records.filter((r) => matchesCompiledRecordFilters(r, fallbackCompiledFilters))
    return {
      totalBuffered: records.length,
      totalMatched: matched.length,
      windowStart: 0,
      items: matched,
    }
  }, [fallbackCompiledFilters, records, workerEnabled, workerRecordsWindow])

  return {
    status,
    statusError,
    paused,
    queuedCount,
    resyncRequired,
    lastSequence,
    records,
    recordsWindow,
    transportStats,
    anomalies,
    focusTargets,
    horizon,
    recorderStats,
    contagions,
    capsules,
    rolloutGuards,
    waveBreakers,
    recordingTriggers,
    savedQueries,
    triggerSchema,
    loadingTriggerSchema,
    loadingKindSchema,
    activeCapsule,
    loadingCapsuleId,
    observedClusters,
    observedNamespaces,
    observedKinds,
    busyAction,
    actionError,
    requestViewport,
    togglePaused,
    jumpToLive,
    reconnect,
    pinFocus,
    setHotWindow,
    acknowledgeAnomaly,
    inspectCapsule,
    closeCapsule,
    triggerCapture,
    toggleCapsulePin,
    overrideWaveBreaker,
    upsertRecordingTrigger,
    deleteRecordingTrigger,
    upsertSavedQuery,
    deleteSavedQuery,
    testRecordingTrigger,
    loadTriggerSchema,
    loadKindSchema,
  }
}
