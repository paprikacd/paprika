"use client"

import { createPromiseClient, type CallOptions } from "@connectrpc/connect"
import type { PartialMessage } from "@bufbuild/protobuf"

import { StreamService } from "@/gen/paprika/stream/v1/stream_connect"
import type {
  AcknowledgeAnomalyRequest,
  AcknowledgeAnomalyResponse,
  DeleteRecordingTriggerRequest,
  DeleteRecordingTriggerResponse,
  DeleteSavedQueryRequest,
  DeleteSavedQueryResponse,
  GetIncidentCapsuleRequest,
  GetIncidentCapsuleResponse,
  GetRecordingTriggerSchemaRequest,
  GetRecordingTriggerSchemaResponse,
  GetRolloutGuardianRequest,
  GetRolloutGuardianResponse,
  GetStreamSnapshotRequest,
  GetStreamSnapshotResponse,
  ListIncidentCapsulesRequest,
  ListIncidentCapsulesResponse,
  ListRecordingTriggersRequest,
  ListRecordingTriggersResponse,
  ListSavedQueriesRequest,
  ListSavedQueriesResponse,
  OverrideWaveBreakerRequest,
  OverrideWaveBreakerResponse,
  SetCapsulePinRequest,
  SetCapsulePinResponse,
  SetStreamFocusRequest,
  SetStreamFocusResponse,
  StartRolloutGuardRequest,
  StartRolloutGuardResponse,
  TailStreamRequest,
  TailStreamResponse,
  TestRecordingTriggerRequest,
  TestRecordingTriggerResponse,
  TriggerFlightCaptureRequest,
  TriggerFlightCaptureResponse,
  UpsertRecordingTriggerRequest,
  UpsertRecordingTriggerResponse,
  UpsertSavedQueryRequest,
  UpsertSavedQueryResponse,
  WatchStreamRequest,
  WatchStreamResponse,
} from "@/gen/paprika/stream/v1/stream_pb"
import { createTransport } from "@/lib/transport"

export interface StreamClient {
  watchStream: (
    request: PartialMessage<WatchStreamRequest>,
    options?: CallOptions,
  ) => AsyncIterable<WatchStreamResponse>
  getStreamSnapshot: (
    request: PartialMessage<GetStreamSnapshotRequest>,
    options?: CallOptions,
  ) => Promise<GetStreamSnapshotResponse>
  setStreamFocus: (
    request: PartialMessage<SetStreamFocusRequest>,
    options?: CallOptions,
  ) => Promise<SetStreamFocusResponse>
  acknowledgeAnomaly: (
    request: PartialMessage<AcknowledgeAnomalyRequest>,
    options?: CallOptions,
  ) => Promise<AcknowledgeAnomalyResponse>
  listIncidentCapsules?: (
    request: PartialMessage<ListIncidentCapsulesRequest>,
    options?: CallOptions,
  ) => Promise<ListIncidentCapsulesResponse>
  getIncidentCapsule?: (
    request: PartialMessage<GetIncidentCapsuleRequest>,
    options?: CallOptions,
  ) => Promise<GetIncidentCapsuleResponse>
  triggerFlightCapture?: (
    request: PartialMessage<TriggerFlightCaptureRequest>,
    options?: CallOptions,
  ) => Promise<TriggerFlightCaptureResponse>
  setCapsulePin?: (
    request: PartialMessage<SetCapsulePinRequest>,
    options?: CallOptions,
  ) => Promise<SetCapsulePinResponse>
  getRolloutGuardian?: (
    request: PartialMessage<GetRolloutGuardianRequest>,
    options?: CallOptions,
  ) => Promise<GetRolloutGuardianResponse>
  startRolloutGuard?: (
    request: PartialMessage<StartRolloutGuardRequest>,
    options?: CallOptions,
  ) => Promise<StartRolloutGuardResponse>
  overrideWaveBreaker?: (
    request: PartialMessage<OverrideWaveBreakerRequest>,
    options?: CallOptions,
  ) => Promise<OverrideWaveBreakerResponse>
  listRecordingTriggers?: (
    request: PartialMessage<ListRecordingTriggersRequest>,
    options?: CallOptions,
  ) => Promise<ListRecordingTriggersResponse>
  upsertRecordingTrigger?: (
    request: PartialMessage<UpsertRecordingTriggerRequest>,
    options?: CallOptions,
  ) => Promise<UpsertRecordingTriggerResponse>
  deleteRecordingTrigger?: (
    request: PartialMessage<DeleteRecordingTriggerRequest>,
    options?: CallOptions,
  ) => Promise<DeleteRecordingTriggerResponse>
  testRecordingTrigger?: (
    request: PartialMessage<TestRecordingTriggerRequest>,
    options?: CallOptions,
  ) => Promise<TestRecordingTriggerResponse>
  getRecordingTriggerSchema?: (
    request: PartialMessage<GetRecordingTriggerSchemaRequest>,
    options?: CallOptions,
  ) => Promise<GetRecordingTriggerSchemaResponse>
  listSavedQueries?: (
    request: PartialMessage<ListSavedQueriesRequest>,
    options?: CallOptions,
  ) => Promise<ListSavedQueriesResponse>
  upsertSavedQuery?: (
    request: PartialMessage<UpsertSavedQueryRequest>,
    options?: CallOptions,
  ) => Promise<UpsertSavedQueryResponse>
  deleteSavedQuery?: (
    request: PartialMessage<DeleteSavedQueryRequest>,
    options?: CallOptions,
  ) => Promise<DeleteSavedQueryResponse>
  tailStream?: (
    request: PartialMessage<TailStreamRequest>,
    options?: CallOptions,
  ) => Promise<TailStreamResponse>
}

let cachedClient: StreamClient | null = null

export function getStreamClient(): StreamClient {
  if (!cachedClient) {
    // Use compact binary protobuf (application/proto + application/connect+proto)
    // to cut wire payload size by ~50% and bypass JSON/protojson reflection on
    // both the Go server and browser main thread.
    const raw = createPromiseClient(StreamService, createTransport({ useBinaryFormat: true }))
    cachedClient = {
      watchStream: (req, opts) => raw.watchStream(req, opts),
      getStreamSnapshot: (req, opts) => raw.getStreamSnapshot(req, opts),
      setStreamFocus: (req, opts) => raw.setStreamFocus(req, opts),
      acknowledgeAnomaly: (req, opts) => raw.acknowledgeAnomaly(req, opts),
      listIncidentCapsules: (req, opts) => raw.listIncidentCapsules(req, opts),
      getIncidentCapsule: (req, opts) => raw.getIncidentCapsule(req, opts),
      triggerFlightCapture: (req, opts) => raw.triggerFlightCapture(req, opts),
      setCapsulePin: (req, opts) => raw.setCapsulePin(req, opts),
      getRolloutGuardian: (req, opts) => raw.getRolloutGuardian(req, opts),
      startRolloutGuard: (req, opts) => raw.startRolloutGuard(req, opts),
      overrideWaveBreaker: (req, opts) => raw.overrideWaveBreaker(req, opts),
      listRecordingTriggers: (req, opts) => raw.listRecordingTriggers(req, opts),
      upsertRecordingTrigger: (req, opts) => raw.upsertRecordingTrigger(req, opts),
      deleteRecordingTrigger: (req, opts) => raw.deleteRecordingTrigger(req, opts),
      testRecordingTrigger: (req, opts) => raw.testRecordingTrigger(req, opts),
      getRecordingTriggerSchema: (req, opts) => raw.getRecordingTriggerSchema(req, opts),
      listSavedQueries: (req, opts) => raw.listSavedQueries(req, opts),
      upsertSavedQuery: (req, opts) => raw.upsertSavedQuery(req, opts),
      deleteSavedQuery: (req, opts) => raw.deleteSavedQuery(req, opts),
      tailStream: (req, opts) => raw.tailStream(req, opts),
    }
  }
  return cachedClient
}
