import type {
  AnomalyEvent,
  ContagionAlert,
  FlightRecorderStats,
  FocusTarget,
  HorizonStats,
  IncidentCapsuleSummary,
  RecordingTriggerRule,
  RolloutGuardStatus,
  SavedStreamQuery,
  StreamRecord,
  WaveBreaker,
} from "@/gen/paprika/stream/v1/stream_pb"
import type { StreamStatus } from "@/lib/resilient-stream"
import type { StreamServerFilter, StreamViewFilters } from "./stream-model"

export interface WorkerRecordsWindow {
  totalBuffered: number
  totalMatched: number
  windowStart: number
  items: StreamRecord[]
}

export interface WorkerTransportStats {
  workerActive: boolean
  gzipActive: boolean
  bufferedRecords: number
  matchedRecords: number
  encodedBytes: number
  decodedBytes: number
}

export type StreamWorkerInMessage =
  | {
      type: "start"
      baseUrl: string
      serverFilter: StreamServerFilter
      clientFilters: StreamViewFilters
      showResolved: boolean
      visible: boolean
      paused: boolean
      viewportStart: number
      viewportCount: number
      bearer: string | null
      identity: string
    }
  | {
      type: "update-server-filter"
      serverFilter: StreamServerFilter
      bearer: string | null
    }
  | {
      type: "update-client-filter"
      clientFilters: StreamViewFilters
      showResolved: boolean
      viewportStart: number
      viewportCount: number
    }
  | {
      type: "set-viewport"
      viewportStart: number
      viewportCount: number
    }
  | {
      type: "set-visible"
      visible: boolean
    }
  | {
      type: "set-paused"
      paused: boolean
      flushPending?: boolean
    }
  | {
      type: "set-auth"
      bearer: string | null
      identity: string
    }
  | {
      type: "reconnect"
      bearer: string | null
      resetCursor?: boolean
    }
  | {
      type: "tab-visibility"
      hidden: boolean
    }
  | {
      type: "upsert-anomaly"
      anomaly: AnomalyEvent
    }
  | {
      type: "upsert-trigger"
      trigger: RecordingTriggerRule
    }
  | {
      type: "remove-trigger"
      triggerId: string
    }
  | {
      type: "upsert-saved-query"
      query: SavedStreamQuery
    }
  | {
      type: "remove-saved-query"
      queryId: string
    }
  | {
      type: "patch-capsule-pin"
      capsuleId: string
      pinned: boolean
    }
  | {
      type: "upsert-breaker"
      breaker: WaveBreaker
    }
  | {
      type: "stop"
    }

export interface StreamWorkerStatePatch {
  recordsWindow?: WorkerRecordsWindow
  anomalies?: AnomalyEvent[]
  focusTargets?: FocusTarget[]
  horizon?: HorizonStats | null
  recorderStats?: FlightRecorderStats | null
  contagions?: ContagionAlert[]
  capsules?: IncidentCapsuleSummary[]
  rolloutGuards?: RolloutGuardStatus[]
  waveBreakers?: WaveBreaker[]
  recordingTriggers?: RecordingTriggerRule[]
  savedQueries?: SavedStreamQuery[]
  observedClusters?: string[]
  observedNamespaces?: string[]
  observedKinds?: string[]
  lastSequence?: bigint
  queuedCount?: number
  resyncRequired?: boolean
  transportStats?: WorkerTransportStats
}

export type StreamWorkerOutMessage =
  | {
      type: "status"
      status: StreamStatus
      error: string | null
    }
  | {
      type: "unauthorized"
      rejectedBearer: string | null
    }
  | {
      type: "patch"
      patch: StreamWorkerStatePatch
    }
