/// <reference lib="webworker" />

import {
  AnomalyStatus,
  StreamSeverity,
  type AnomalyEvent,
  type ContagionAlert,
  type FlightRecorderStats,
  type FocusTarget,
  type HorizonStats,
  type IncidentCapsuleSummary,
  type RecordingTriggerRule,
  type RolloutGuardStatus,
  type SavedStreamQuery,
  type StreamRecord,
  type WatchStreamResponse,
  type WaveBreaker,
} from "@/gen/paprika/stream/v1/stream_pb"
import type { StreamStatus } from "@/lib/resilient-stream"
import {
  ConnectStreamError,
  openConnectGzipWatchStream,
  UnauthorizedStreamError,
} from "./connect-gzip-stream"
import {
  buildServerSearchWithAPIVersion,
  compileStreamViewFilters,
  matchesCompiledRecordFilters,
  parseKindFilterValue,
  signalFilterToProtoSignals,
  sortAnomalies,
  type CompiledStreamViewFilters,
  type StreamServerFilter,
  type StreamViewFilters,
} from "./stream-model"
import type {
  StreamWorkerInMessage,
  StreamWorkerOutMessage,
  StreamWorkerStatePatch,
} from "./stream-worker-protocol"

// High-capacity off-main-thread ring buffer (20x larger than main-thread cap,
// zero V8 main-thread GC pressure because only the active viewport window is
// transferred across postMessage).
const MAX_WORKER_RECORDS = 10_000
const MAX_PAUSED_QUEUE = 2_000
const MAX_WORKER_ANOMALIES = 250
const MAX_FACETS = 256
const MAX_CAPSULES = 80
const MAX_FOCUS_TARGETS = 100
const MAX_RECORD_BODY_CHARS = 4_096
const SNAPSHOT_LIMIT = 400
const HEARTBEAT_INTERVAL_SEC = 10
const HEARTBEAT_TIMEOUT_MS = 35_000
const LIVE_COALESCE_MS = 150
const INITIAL_BACKOFF_MS = 400
const MAX_BACKOFF_MS = 12_000
const DEFAULT_VIEWPORT_WINDOW = 80

const DEFAULT_CLIENT_FILTERS: StreamViewFilters = {
  cluster: "",
  namespace: "",
  kind: "",
  signal: "all",
  minSeverity: StreamSeverity.UNSPECIFIED,
  entityKey: "",
  search: "",
}

function post(msg: StreamWorkerOutMessage): void {
  self.postMessage(msg)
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
  cap = MAX_WORKER_RECORDS,
): StreamRecord[] {
  if (incoming.length === 0) return existing as StreamRecord[]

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
  if (sorted.length <= MAX_WORKER_ANOMALIES) return sorted
  const active: AnomalyEvent[] = []
  const resolved: AnomalyEvent[] = []
  for (const ev of sorted) {
    if (ev.status === AnomalyStatus.RESOLVED) resolved.push(ev)
    else active.push(ev)
  }
  if (active.length >= MAX_WORKER_ANOMALIES) return active.slice(0, MAX_WORKER_ANOMALIES)
  return [...active, ...resolved.slice(0, MAX_WORKER_ANOMALIES - active.length)]
}

function upsertAnomaly(existing: readonly AnomalyEvent[], incoming: AnomalyEvent): AnomalyEvent[] {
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
      if (set.size >= MAX_FACETS) break
      set.add(item)
      changed = true
    }
  }
  if (!changed) return prev as string[]
  return [...set].sort()
}

function sameListBy<T>(prev: readonly T[], next: readonly T[], eq: (a: T, b: T) => boolean): boolean {
  if (prev === next) return true
  if (prev.length !== next.length) return false
  for (let i = 0; i < prev.length; i++) {
    if (!eq(prev[i], next[i])) return false
  }
  return true
}

const sameFocusTarget = (a: FocusTarget, b: FocusTarget) =>
  a.key === b.key &&
  a.tier === b.tier &&
  a.pinned === b.pinned &&
  a.score === b.score &&
  a.activeLogTails === b.activeLogTails &&
  a.crdFullPromoted === b.crdFullPromoted &&
  a.anomalyCount === b.anomalyCount &&
  a.topReason === b.topReason

const sameContagion = (a: ContagionAlert, b: ContagionAlert) =>
  a.id === b.id &&
  a.severity === b.severity &&
  a.totalOccurrences === b.totalOccurrences &&
  a.lastSeenMs === b.lastSeenMs &&
  a.affectedClusters.length === b.affectedClusters.length

const sameCapsuleSummary = (a: IncidentCapsuleSummary, b: IncidentCapsuleSummary) =>
  a.id === b.id &&
  a.status === b.status &&
  a.pinned === b.pinned &&
  a.recordCount === b.recordCount &&
  a.compressedBytes === b.compressedBytes &&
  a.sealedAtMs === b.sealedAtMs

const sameRolloutGuard = (a: RolloutGuardStatus, b: RolloutGuardStatus) =>
  a.id === b.id &&
  a.verdict === b.verdict &&
  a.score === b.score &&
  a.canaryWeight === b.canaryWeight &&
  a.updatedAtMs === b.updatedAtMs &&
  a.active === b.active

const sameWaveBreaker = (a: WaveBreaker, b: WaveBreaker) =>
  a.id === b.id &&
  a.state === b.state &&
  a.updatedAtMs === b.updatedAtMs &&
  a.resetBy === b.resetBy

const sameRecordingTrigger = (a: RecordingTriggerRule, b: RecordingTriggerRule) =>
  a.id === b.id &&
  a.enabled === b.enabled &&
  a.hitCount === b.hitCount &&
  a.updatedAtMs === b.updatedAtMs &&
  a.lastTriggeredAtMs === b.lastTriggeredAtMs &&
  a.lastCapsuleId === b.lastCapsuleId &&
  a.lastError === b.lastError &&
  a.expression === b.expression

const sameSavedQuery = (a: SavedStreamQuery, b: SavedStreamQuery) =>
  a.id === b.id &&
  a.name === b.name &&
  a.pinned === b.pinned &&
  a.watchBackground === b.watchBackground &&
  a.updatedAtMs === b.updatedAtMs &&
  a.useCount === b.useCount &&
  a.lastUsedAtMs === b.lastUsedAtMs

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

class StreamWorkerEngine {
  private baseUrl = ""
  private serverFilter: StreamServerFilter = {
    cluster: "",
    namespace: "",
    kind: "",
    signal: "all",
    minSeverity: StreamSeverity.UNSPECIFIED,
    search: "",
  }
  private compiledFilters: CompiledStreamViewFilters = compileStreamViewFilters(DEFAULT_CLIENT_FILTERS)
  private visible = true
  private paused = false
  private tabHidden = false
  private bearer: string | null = null
  private identity = ""
  private viewportStart = 0
  private viewportCount = DEFAULT_VIEWPORT_WINDOW

  private records: StreamRecord[] = []
  private matchedRecords: StreamRecord[] = []
  private pendingPaused: StreamRecord[] = []
  private liveBurst: StreamRecord[] = []
  private recordsDirty = false

  private anomalies: AnomalyEvent[] = []
  private focusTargets: FocusTarget[] = []
  private horizon: HorizonStats | null = null
  private recorderStats: FlightRecorderStats | null = null
  private contagions: ContagionAlert[] = []
  private capsules: IncidentCapsuleSummary[] = []
  private rolloutGuards: RolloutGuardStatus[] = []
  private waveBreakers: WaveBreaker[] = []
  private recordingTriggers: RecordingTriggerRule[] = []
  private savedQueries: SavedStreamQuery[] = []
  private observedClusters: string[] = []
  private observedNamespaces: string[] = []
  private observedKinds: string[] = []
  private lastSequence = 0n
  private resyncRequired = false

  private encodedBytes = 0
  private decodedBytes = 0
  private gzipActive = false

  private running = false
  private replaceSnapshotOnNextHandshake = true
  private generation = 0
  private activeAbort: AbortController | null = null
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private flushTimer: ReturnType<typeof setTimeout> | null = null
  private watchdogTimer: ReturnType<typeof setTimeout> | null = null
  private retryAttempt = 0
  private status: StreamStatus = "connecting"

  handleMessage(msg: StreamWorkerInMessage): void {
    switch (msg.type) {
      case "start":
        this.baseUrl = msg.baseUrl
        this.serverFilter = msg.serverFilter
        this.compiledFilters = compileStreamViewFilters(msg.clientFilters)
        this.visible = msg.visible
        this.paused = msg.paused
        this.viewportStart = Math.max(0, msg.viewportStart)
        this.viewportCount = Math.max(40, msg.viewportCount || DEFAULT_VIEWPORT_WINDOW)
        this.bearer = msg.bearer
        this.identity = msg.identity
        this.running = true
        this.replaceSnapshotOnNextHandshake = true
        this.lastSequence = 0n
        this.connect(true)
        break

      case "update-server-filter":
        this.serverFilter = msg.serverFilter
        this.bearer = msg.bearer
        this.lastSequence = 0n
        this.pendingPaused = []
        this.liveBurst = []
        this.replaceSnapshotOnNextHandshake = true
        if (this.running && !this.tabHidden) {
          this.connect(true)
        }
        break

      case "update-client-filter":
        this.compiledFilters = compileStreamViewFilters(msg.clientFilters)
        this.viewportStart = Math.max(0, msg.viewportStart)
        this.viewportCount = Math.max(40, msg.viewportCount || DEFAULT_VIEWPORT_WINDOW)
        this.recomputeMatched()
        this.postRecordsWindow()
        break

      case "set-viewport": {
        const nextStart = Math.max(0, msg.viewportStart)
        const nextCount = Math.max(40, msg.viewportCount || DEFAULT_VIEWPORT_WINDOW)
        if (nextStart === this.viewportStart && nextCount === this.viewportCount) return
        this.viewportStart = nextStart
        this.viewportCount = nextCount
        this.postRecordsWindow()
        break
      }

      case "set-visible":
        this.visible = msg.visible
        if (this.visible && (this.liveBurst.length > 0 || this.recordsDirty)) {
          this.flushLiveBurst()
        }
        break

      case "set-paused":
        this.paused = msg.paused
        if (!this.paused && msg.flushPending && this.pendingPaused.length > 0) {
          const queued = this.pendingPaused
          this.pendingPaused = []
          this.records = mergeRecordsNewestFirst(this.records, queued, MAX_WORKER_RECORDS)
          this.recomputeMatched()
          post({
            type: "patch",
            patch: {
              queuedCount: 0,
              recordsWindow: this.buildRecordsWindow(),
              lastSequence: this.lastSequence,
              transportStats: this.buildStats(),
            },
          })
        }
        break

      case "set-auth":
        if (msg.identity !== this.identity) {
          this.identity = msg.identity
          this.bearer = msg.bearer
          this.resetIdentityState()
          if (this.running && !this.tabHidden) {
            this.connect(true)
          }
        } else {
          this.bearer = msg.bearer
        }
        break

      case "reconnect":
        this.bearer = msg.bearer
        if (msg.resetCursor) {
          this.lastSequence = 0n
          this.replaceSnapshotOnNextHandshake = true
        }
        this.resyncRequired = false
        if (this.running && !this.tabHidden) {
          this.connect(Boolean(msg.resetCursor))
        }
        break

      case "tab-visibility":
        if (this.tabHidden === msg.hidden) return
        this.tabHidden = msg.hidden
        if (msg.hidden) {
          this.abortActive("hidden")
          this.clearTimers()
          this.emitStatus("paused", null)
        } else if (this.running) {
          this.connect(false)
        }
        break

      case "upsert-anomaly":
        this.anomalies = upsertAnomaly(this.anomalies, msg.anomaly)
        post({ type: "patch", patch: { anomalies: this.anomalies } })
        break

      case "upsert-trigger": {
        const next = this.recordingTriggers.filter((r) => r.id !== msg.trigger.id)
        next.push(msg.trigger)
        next.sort((a, b) => a.name.localeCompare(b.name))
        this.recordingTriggers = next
        post({ type: "patch", patch: { recordingTriggers: this.recordingTriggers } })
        break
      }

      case "remove-trigger":
        this.recordingTriggers = this.recordingTriggers.filter((r) => r.id !== msg.triggerId)
        post({ type: "patch", patch: { recordingTriggers: this.recordingTriggers } })
        break

      case "upsert-saved-query": {
        const next = this.savedQueries.filter((q) => q.id !== msg.query.id)
        next.push(msg.query)
        next.sort((a, b) => {
          if (a.pinned !== b.pinned) return a.pinned ? -1 : 1
          if (a.useCount !== b.useCount) return a.useCount > b.useCount ? -1 : 1
          return a.name.localeCompare(b.name)
        })
        this.savedQueries = next
        post({ type: "patch", patch: { savedQueries: this.savedQueries } })
        break
      }

      case "remove-saved-query":
        this.savedQueries = this.savedQueries.filter((q) => q.id !== msg.queryId)
        post({ type: "patch", patch: { savedQueries: this.savedQueries } })
        break

      case "patch-capsule-pin":
        this.capsules = this.capsules.map((c) => {
          if (c.id !== msg.capsuleId) return c
          return { ...c, pinned: msg.pinned } as IncidentCapsuleSummary
        })
        post({ type: "patch", patch: { capsules: this.capsules } })
        break

      case "upsert-breaker": {
        const next = this.waveBreakers.filter((b) => b.id !== msg.breaker.id)
        next.unshift(msg.breaker)
        this.waveBreakers = next
        post({ type: "patch", patch: { waveBreakers: this.waveBreakers } })
        break
      }

      case "stop":
        this.running = false
        this.abortActive("stopped")
        this.clearTimers()
        break
    }
  }

  private resetIdentityState(): void {
    this.clearFlushTimer()
    this.lastSequence = 0n
    this.records = []
    this.matchedRecords = []
    this.pendingPaused = []
    this.liveBurst = []
    this.anomalies = []
    this.focusTargets = []
    this.horizon = null
    this.recorderStats = null
    this.contagions = []
    this.capsules = []
    this.rolloutGuards = []
    this.waveBreakers = []
    this.recordingTriggers = []
    this.savedQueries = []
    this.resyncRequired = false
    this.replaceSnapshotOnNextHandshake = true
    post({
      type: "patch",
      patch: {
        recordsWindow: this.buildRecordsWindow(),
        anomalies: [],
        focusTargets: [],
        horizon: null,
        recorderStats: null,
        contagions: [],
        capsules: [],
        rolloutGuards: [],
        waveBreakers: [],
        recordingTriggers: [],
        savedQueries: [],
        lastSequence: 0n,
        queuedCount: 0,
        resyncRequired: false,
        transportStats: this.buildStats(),
      },
    })
  }

  private emitStatus(next: StreamStatus, error: string | null): void {
    if (this.status === next && error === null) return
    this.status = next
    post({ type: "status", status: next, error })
  }

  private clearFlushTimer(): void {
    if (this.flushTimer !== null) {
      clearTimeout(this.flushTimer)
      this.flushTimer = null
    }
  }

  private clearTimers(): void {
    this.clearFlushTimer()
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    if (this.watchdogTimer !== null) {
      clearTimeout(this.watchdogTimer)
      this.watchdogTimer = null
    }
  }

  private abortActive(reason: string): void {
    const ctrl = this.activeAbort
    if (!ctrl) return
    this.activeAbort = null
    ctrl.abort(reason)
  }

  private resetWatchdog(gen: number): void {
    if (this.watchdogTimer !== null) clearTimeout(this.watchdogTimer)
    this.watchdogTimer = setTimeout(() => {
      this.watchdogTimer = null
      if (gen !== this.generation || !this.running || this.tabHidden) return
      this.abortActive("heartbeat-timeout")
      this.scheduleReconnect(gen, "Stream heartbeat timed out; reconnecting…")
    }, HEARTBEAT_TIMEOUT_MS)
  }

  private scheduleReconnect(gen: number, errorMsg: string | null): void {
    if (gen !== this.generation || !this.running || this.tabHidden) return
    const exp = Math.min(MAX_BACKOFF_MS, INITIAL_BACKOFF_MS * Math.pow(2, this.retryAttempt))
    const jitter = Math.round(exp * (0.15 + Math.random() * 0.25))
    this.retryAttempt = Math.min(this.retryAttempt + 1, 6)
    this.emitStatus("reconnecting", errorMsg)
    if (this.reconnectTimer !== null) clearTimeout(this.reconnectTimer)
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      if (gen !== this.generation || !this.running || this.tabHidden) return
      this.connect(false)
    }, exp + jitter)
  }

  private connect(initial: boolean): void {
    this.abortActive("reconnect")
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    const gen = ++this.generation
    const ctrl = new AbortController()
    this.activeAbort = ctrl
    this.emitStatus(initial ? "connecting" : "reconnecting", null)
    void this.runStreamLoop(gen, ctrl, initial)
  }

  private buildProtoFilter() {
    const { cluster, namespace, kind, signal, minSeverity, search } = this.serverFilter
    const protoSignals = signalFilterToProtoSignals(signal)
    const parsedKind = parseKindFilterValue(kind)
    const effectiveSearch = buildServerSearchWithAPIVersion(search, parsedKind.apiVersion)
    if (
      !cluster &&
      !namespace &&
      !parsedKind.kind &&
      protoSignals.length === 0 &&
      minSeverity === StreamSeverity.UNSPECIFIED &&
      !effectiveSearch
    ) {
      return undefined
    }
    return {
      clusters: cluster ? [cluster] : [],
      namespaces: namespace ? [namespace] : [],
      kinds: parsedKind.kind ? [parsedKind.kind] : [],
      signals: protoSignals,
      minSeverity,
      search: effectiveSearch,
    }
  }

  private async runStreamLoop(gen: number, ctrl: AbortController, initial: boolean): Promise<void> {
    const afterSeq = initial ? 0n : this.lastSequence
    this.replaceSnapshotOnNextHandshake = afterSeq === 0n
    this.resetWatchdog(gen)

    try {
      const stream = openConnectGzipWatchStream({
        baseUrl: this.baseUrl,
        request: {
          afterSequence: afterSeq,
          filter: this.buildProtoFilter(),
          includeSnapshot: afterSeq === 0n,
          snapshotLimit: SNAPSHOT_LIMIT,
          heartbeatIntervalSeconds: HEARTBEAT_INTERVAL_SEC,
        },
        bearer: this.bearer,
        signal: ctrl.signal,
      })

      for await (const frame of stream) {
        if (gen !== this.generation || ctrl.signal.aborted) return
        this.encodedBytes += frame.encodedBytes
        this.decodedBytes += frame.decodedBytes
        if (frame.compressed) this.gzipActive = true
        this.retryAttempt = 0
        this.resetWatchdog(gen)
        if (this.status !== "live") {
          this.emitStatus("live", null)
        }
        this.applyWatchMessage(frame.message)
      }

      if (gen === this.generation && this.running && !this.tabHidden && !ctrl.signal.aborted) {
        this.scheduleReconnect(gen, null)
      }
    } catch (err) {
      if (gen !== this.generation || ctrl.signal.aborted || !this.running || this.tabHidden) {
        return
      }
      if (err instanceof UnauthorizedStreamError) {
        this.emitStatus("reconnecting", "Renewing session…")
        post({ type: "unauthorized", rejectedBearer: err.rejectedBearer })
        return
      }
      const message =
        err instanceof ConnectStreamError || err instanceof Error
          ? err.message
          : "Stream connection interrupted"
      this.scheduleReconnect(gen, message)
    } finally {
      if (this.watchdogTimer !== null && gen === this.generation) {
        clearTimeout(this.watchdogTimer)
        this.watchdogTimer = null
      }
    }
  }

  private applyWatchMessage(msg: WatchStreamResponse): void {
    switch (msg.payload.case) {
      case "handshake": {
        const hs = msg.payload.value
        const patch: StreamWorkerStatePatch = {}
        if (hs.currentSequence > this.lastSequence) {
          this.lastSequence = hs.currentSequence
          patch.lastSequence = hs.currentSequence
        }
        if (this.resyncRequired !== hs.resyncRequired) {
          this.resyncRequired = hs.resyncRequired
          patch.resyncRequired = hs.resyncRequired
        }
        this.applyHorizon(hs.horizon, patch)
        const nextFocus = hs.focusTargets.slice(0, MAX_FOCUS_TARGETS)
        this.focusTargets = nextFocus
        patch.focusTargets = nextFocus

        this.anomalies = capAnomalies(sortAnomalies(hs.anomalies))
        patch.anomalies = this.anomalies

        if (hs.recorderStats) {
          this.recorderStats = hs.recorderStats
          patch.recorderStats = hs.recorderStats
        }
        this.contagions = hs.contagions
        patch.contagions = hs.contagions

        this.capsules = hs.capsules.slice(0, MAX_CAPSULES)
        patch.capsules = this.capsules

        this.rolloutGuards = hs.rolloutGuards
        patch.rolloutGuards = hs.rolloutGuards

        this.waveBreakers = hs.waveBreakers
        patch.waveBreakers = hs.waveBreakers

        this.recordingTriggers = hs.recordingTriggers
        patch.recordingTriggers = hs.recordingTriggers

        this.savedQueries = hs.savedQueries
        patch.savedQueries = hs.savedQueries

        this.clearFlushTimer()
        this.liveBurst = []

        const shouldReplace = this.replaceSnapshotOnNextHandshake || hs.resyncRequired
        this.replaceSnapshotOnNextHandshake = false
        if (this.paused) {
          this.pendingPaused = mergeRecordsNewestFirst(
            this.pendingPaused,
            hs.snapshotRecords,
            MAX_PAUSED_QUEUE,
          )
          patch.queuedCount = this.pendingPaused.length
        } else if (shouldReplace) {
          this.records = mergeRecordsNewestFirst([], hs.snapshotRecords, MAX_WORKER_RECORDS)
          this.recomputeMatched()
          patch.recordsWindow = this.buildRecordsWindow()
          this.recordsDirty = false
        } else if (hs.snapshotRecords.length > 0) {
          this.records = mergeRecordsNewestFirst(this.records, hs.snapshotRecords, MAX_WORKER_RECORDS)
          this.recomputeMatched()
          if (this.visible) {
            patch.recordsWindow = this.buildRecordsWindow()
            this.recordsDirty = false
          } else {
            this.recordsDirty = true
          }
        }
        patch.transportStats = this.buildStats()
        post({ type: "patch", patch })
        break
      }

      case "batch": {
        const batch = msg.payload.value
        if (batch.latestSequence > this.lastSequence) {
          this.lastSequence = batch.latestSequence
        }
        if (batch.records.length === 0) break
        if (this.paused) {
          this.pendingPaused = mergeRecordsNewestFirst(
            this.pendingPaused,
            batch.records,
            MAX_PAUSED_QUEUE,
          )
          post({ type: "patch", patch: { queuedCount: this.pendingPaused.length } })
          break
        }
        for (let i = 0; i < batch.records.length; i++) {
          this.liveBurst.push(batch.records[i])
        }
        if (this.liveBurst.length > MAX_WORKER_RECORDS * 2) {
          this.liveBurst = mergeRecordsNewestFirst([], this.liveBurst, MAX_WORKER_RECORDS)
        }
        if (!this.visible) {
          this.recordsDirty = true
          break
        }
        if (this.flushTimer === null) {
          this.flushTimer = setTimeout(() => {
            this.flushTimer = null
            this.flushLiveBurst()
          }, LIVE_COALESCE_MS)
        }
        break
      }

      case "anomaly": {
        const ev = msg.payload.value.event
        if (!ev) break
        if (ev.sequence > this.lastSequence) {
          this.lastSequence = ev.sequence
        }
        this.anomalies = upsertAnomaly(this.anomalies, ev)
        post({
          type: "patch",
          patch: { anomalies: this.anomalies, lastSequence: this.lastSequence },
        })
        break
      }

      case "telemetry": {
        const tel = msg.payload.value
        const patch: StreamWorkerStatePatch = {}
        let hasChanges = false

        if (this.applyHorizon(tel.horizon, patch)) hasChanges = true

        const nextFocus = tel.focusTargets.slice(0, MAX_FOCUS_TARGETS)
        if (!sameListBy(this.focusTargets, nextFocus, sameFocusTarget)) {
          this.focusTargets = nextFocus
          patch.focusTargets = nextFocus
          hasChanges = true
        }
        if (tel.recorderStats && !sameRecorderStats(this.recorderStats, tel.recorderStats)) {
          this.recorderStats = tel.recorderStats
          patch.recorderStats = tel.recorderStats
          hasChanges = true
        }
        if (
          (tel.contagions.length > 0 || tel.recorderStats) &&
          !sameListBy(this.contagions, tel.contagions, sameContagion)
        ) {
          this.contagions = tel.contagions
          patch.contagions = tel.contagions
          hasChanges = true
        }
        if (tel.capsules.length > 0 || tel.recorderStats) {
          const nextCaps = tel.capsules.slice(0, MAX_CAPSULES)
          if (!sameListBy(this.capsules, nextCaps, sameCapsuleSummary)) {
            this.capsules = nextCaps
            patch.capsules = nextCaps
            hasChanges = true
          }
        }
        if (
          (tel.rolloutGuards.length > 0 || tel.recorderStats) &&
          !sameListBy(this.rolloutGuards, tel.rolloutGuards, sameRolloutGuard)
        ) {
          this.rolloutGuards = tel.rolloutGuards
          patch.rolloutGuards = tel.rolloutGuards
          hasChanges = true
        }
        if (
          (tel.waveBreakers.length > 0 || tel.recorderStats) &&
          !sameListBy(this.waveBreakers, tel.waveBreakers, sameWaveBreaker)
        ) {
          this.waveBreakers = tel.waveBreakers
          patch.waveBreakers = tel.waveBreakers
          hasChanges = true
        }
        if (
          (tel.recordingTriggers.length > 0 || tel.recorderStats) &&
          !sameListBy(this.recordingTriggers, tel.recordingTriggers, sameRecordingTrigger)
        ) {
          this.recordingTriggers = tel.recordingTriggers
          patch.recordingTriggers = tel.recordingTriggers
          hasChanges = true
        }
        if (
          (tel.savedQueries.length > 0 || tel.recorderStats) &&
          !sameListBy(this.savedQueries, tel.savedQueries, sameSavedQuery)
        ) {
          this.savedQueries = tel.savedQueries
          patch.savedQueries = tel.savedQueries
          hasChanges = true
        }

        if (hasChanges) {
          patch.lastSequence = this.lastSequence
          patch.transportStats = this.buildStats()
          post({ type: "patch", patch })
        }
        break
      }

      case "heartbeat": {
        const hb = msg.payload.value
        if (hb.sequence > this.lastSequence) {
          this.lastSequence = hb.sequence
        }
        if (hb.resyncRequired && !this.resyncRequired) {
          this.resyncRequired = true
          post({ type: "patch", patch: { resyncRequired: true } })
        }
        break
      }

      default:
        break
    }
  }

  private applyHorizon(h: HorizonStats | undefined, patch: StreamWorkerStatePatch): boolean {
    if (!h) return false
    let changed = false
    if (!sameHorizonSummary(this.horizon, h)) {
      this.horizon = h
      patch.horizon = h
      changed = true
    }
    if (h.observedClusters.length > 0) {
      const next = mergeSortedFacets(this.observedClusters, h.observedClusters)
      if (next !== this.observedClusters) {
        this.observedClusters = next
        patch.observedClusters = next
        changed = true
      }
    }
    if (h.observedNamespaces.length > 0) {
      const next = mergeSortedFacets(this.observedNamespaces, h.observedNamespaces)
      if (next !== this.observedNamespaces) {
        this.observedNamespaces = next
        patch.observedNamespaces = next
        changed = true
      }
    }
    if (h.observedKinds.length > 0) {
      const next = mergeSortedFacets(this.observedKinds, h.observedKinds)
      if (next !== this.observedKinds) {
        this.observedKinds = next
        patch.observedKinds = next
        changed = true
      }
    }
    return changed
  }

  private flushLiveBurst(): void {
    this.clearFlushTimer()
    if (this.liveBurst.length > 0) {
      const incoming = this.liveBurst
      this.liveBurst = []
      this.records = mergeRecordsNewestFirst(this.records, incoming, MAX_WORKER_RECORDS)
      this.recomputeMatched()
    }
    this.recordsDirty = false
    if (!this.visible) return
    post({
      type: "patch",
      patch: {
        recordsWindow: this.buildRecordsWindow(),
        lastSequence: this.lastSequence,
        transportStats: this.buildStats(),
      },
    })
  }

  private recomputeMatched(): void {
    const f = this.compiledFilters
    const unfiltered =
      f.signal === "all" &&
      f.minSeverity === StreamSeverity.UNSPECIFIED &&
      !f.cluster &&
      !f.namespace &&
      !f.kind &&
      !f.apiVersion &&
      !f.entityKey &&
      !f.useNeedle
    if (unfiltered) {
      this.matchedRecords = this.records
      return
    }
    const out: StreamRecord[] = []
    for (let i = 0; i < this.records.length; i++) {
      const r = this.records[i]
      if (matchesCompiledRecordFilters(r, f)) {
        out.push(r)
      }
    }
    this.matchedRecords = out
  }

  private buildRecordsWindow() {
    const totalMatched = this.matchedRecords.length
    const clampedStart = Math.max(0, Math.min(this.viewportStart, Math.max(0, totalMatched - 1)))
    const end = Math.min(totalMatched, clampedStart + this.viewportCount)
    return {
      totalBuffered: this.records.length,
      totalMatched,
      windowStart: clampedStart,
      items: this.matchedRecords.slice(clampedStart, end),
    }
  }

  private buildStats() {
    return {
      workerActive: true,
      gzipActive: this.gzipActive,
      bufferedRecords: this.records.length,
      matchedRecords: this.matchedRecords.length,
      encodedBytes: this.encodedBytes,
      decodedBytes: this.decodedBytes,
    }
  }

  private postRecordsWindow(): void {
    post({
      type: "patch",
      patch: {
        recordsWindow: this.buildRecordsWindow(),
        transportStats: this.buildStats(),
      },
    })
  }
}

const engine = new StreamWorkerEngine()

self.addEventListener("message", (event: MessageEvent<StreamWorkerInMessage>) => {
  engine.handleMessage(event.data)
})
