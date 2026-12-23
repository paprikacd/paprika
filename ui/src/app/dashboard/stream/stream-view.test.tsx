import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(),
}))

import {
  AcknowledgeAnomalyResponse,
  AnomalyEvent,
  AnomalyEventUpdate,
  AnomalyEvidence,
  AnomalyStatus,
  CapsuleStatus,
  CaptureTriggerKind,
  CausalEdge,
  ContagionAlert,
  ContagionClusterHit,
  DeleteRecordingTriggerResponse,
  DeleteSavedQueryResponse,
  DrilldownKind,
  DrilldownLink,
  FlightRecorderStats,
  FocusTarget,
  FocusTier,
  GetIncidentCapsuleResponse,
  GetRecordingTriggerSchemaResponse,
  HorizonStats,
  IncidentCapsule,
  IncidentCapsuleSummary,
  MetricReading,
  NovelLogSignature,
  OverrideWaveBreakerResponse,
  PersistentStoreStats,
  RecordingTriggerRule,
  RolloutGuardStatus,
  RolloutSignalDelta,
  RolloutVerdict,
  SavedStreamQuery,
  SetCapsulePinResponse,
  SetStreamFocusResponse,
  StreamEntity,
  StreamFilter,
  StreamHandshake,
  StreamRecord,
  StreamRecordBatch,
  StreamSeverity,
  StreamSignalKind,
  StreamWireEncoding,
  SuspectChange,
  TestRecordingTriggerResponse,
  TriggerFlightCaptureResponse,
  TriggerSchemaField,
  TriggerSchemaRuntimeValues,
  TriggerSchemaType,
  UpsertRecordingTriggerResponse,
  UpsertSavedQueryResponse,
  type WatchStreamRequest,
  WatchStreamResponse,
  WaveBreaker,
  WaveBreakerState,
} from "@/gen/paprika/stream/v1/stream_pb"
import type { StreamClient } from "@/lib/stream-client"
import { StreamView } from "./stream-view"

interface PushableStream<T> {
  iterable: AsyncIterable<T>
  push: (item: T) => void
  close: () => void
}

function createPushableStream<T>(): PushableStream<T> {
  const queue: T[] = []
  let resolveNext: ((result: IteratorResult<T>) => void) | null = null
  let closed = false

  const iterable: AsyncIterable<T> = {
    [Symbol.asyncIterator]() {
      return {
        next() {
          if (queue.length > 0) {
            return Promise.resolve({ value: queue.shift()!, done: false })
          }
          if (closed) {
            return Promise.resolve({ value: undefined as unknown as T, done: true })
          }
          return new Promise<IteratorResult<T>>((resolve) => {
            resolveNext = resolve
          })
        },
        return() {
          closed = true
          return Promise.resolve({ value: undefined as unknown as T, done: true })
        },
      }
    },
  }

  return {
    iterable,
    push(item: T) {
      if (closed) return
      if (resolveNext) {
        const r = resolveNext
        resolveNext = null
        r({ value: item, done: false })
      } else {
        queue.push(item)
      }
    },
    close() {
      closed = true
      if (resolveNext) {
        const r = resolveNext
        resolveNext = null
        r({ value: undefined as unknown as T, done: true })
      }
    },
  }
}

function makeFixtureHandshake(): WatchStreamResponse {
  const now = BigInt(Date.now())
  return new WatchStreamResponse({
    payload: {
      case: "handshake",
      value: new StreamHandshake({
        currentSequence: 12n,
        oldestSequence: 1n,
        resyncRequired: false,
        horizon: new HorizonStats({
          maxBytes: 33_554_432n,
          usedBytes: 4_194_304n,
          maxRecords: 8192,
          bufferedRecords: 24,
          hotWindowSeconds: 300,
          warmWindowSeconds: 1800,
          oldestSequence: 1n,
          latestSequence: 12n,
          evictedCount: 0n,
          coalescedCount: 5n,
          droppedCount: 0n,
          ingestRatePerSec: 4.2,
          hotEntities: 1,
          warmEntities: 2,
          activeLogTails: 2,
          maxLogTails: 12,
          protobufWatchers: 4,
          crdMetadataWatchers: 4,
          crdFullPromotions: 1,
          activeAnomalies: 1,
          memoryPressureRatio: 0.125,
          activeSubscriptions: 2,
          filteredIngressCount: 19n,
          observedClusters: ["local-k8s", "prod-eu-west", "staging-apac"],
          observedNamespaces: ["commerce", "kube-system", "ml-inference", "payments"],
          observedKinds: ["Application", "Node", "Pod"],
          heapInuseBytes: 18_874_368n,
          cacheBytes: 524_288n,
          diskBytes: 65_536n,
          cpuUtilizationPct: 3.4,
          streamCpuSeconds: 0.142,
          cacheHitRatio: 0.94,
          goroutines: 42n,
          gcCycles: 7n,
        }),
        focusTargets: [
          new FocusTarget({
            key: "local-k8s/commerce/checkout-api",
            cluster: "local-k8s",
            namespace: "commerce",
            application: "checkout-api",
            score: 48.5,
            tier: FocusTier.HOT,
            pinned: false,
            activeLogTails: 2,
            crdFullPromoted: true,
            anomalyCount: 1,
            lastActivityMs: now,
            topReason: "OOMKilled",
          }),
        ],
        anomalies: [
          new AnomalyEvent({
            id: "anom-1",
            sequence: 12n,
            fingerprint: "fp-checkout-oom",
            title: "Correlated incident on commerce/checkout-api",
            summary: "OOMKilled pod restarts correlated with 5xx surge and p99 latency spike",
            detector: "correlated_incident",
            severity: StreamSeverity.CRITICAL,
            confidence: 0.96,
            status: AnomalyStatus.ESCALATING,
            firstSeenMs: now - 60_000n,
            lastSeenMs: now,
            occurrenceCount: 4,
            entity: new StreamEntity({
              cluster: "local-k8s",
              namespace: "commerce",
              application: "checkout-api",
              kind: "Pod",
              pod: "checkout-api-7d9f8-xk2p1",
            }),
            affectedSignals: [
              StreamSignalKind.K8S_EVENT,
              StreamSignalKind.LOG,
              StreamSignalKind.METRIC,
              StreamSignalKind.TRACE,
            ],
            evidence: [
              new AnomalyEvidence({
                timestampMs: now - 30_000n,
                signal: StreamSignalKind.K8S_EVENT,
                severity: StreamSeverity.CRITICAL,
                summary: "OOMKilled container checkout",
                detail: "ExitCode 137 memory limit 512Mi",
                source: "k8s-event-informer",
              }),
            ],
            metadata: { reason: "OOMKilled", wire: "k8s_protobuf" },
            causalityHint: "Follows recent rollout on commerce/checkout-api (v2.14.3)",
            drilldowns: [
              new DrilldownLink({
                kind: DrilldownKind.DASHBOARD,
                label: "Dashboard",
                href: "/dashboard/insights/?dashboard=checkout-api-overview",
                targetId: "checkout-api-overview",
              }),
              new DrilldownLink({
                kind: DrilldownKind.APPLICATION,
                label: "App health",
                href: "/dashboard/application/?namespace=commerce&name=checkout-api&tab=health",
                targetId: "commerce/checkout-api",
              }),
              new DrilldownLink({
                kind: DrilldownKind.ALERTS,
                label: "Alerts",
                href: "/dashboard/insights/?panel=alerts&app=commerce/checkout-api",
                targetId: "commerce/checkout-api",
              }),
              // Unsafe external link must be rejected by safeDrilldownHref
              new DrilldownLink({
                kind: DrilldownKind.TRACE,
                label: "External Unsafe",
                href: "https://evil.example/phish",
                targetId: "bad",
              }),
            ],
          }),
        ],
        snapshotRecords: [
          new StreamRecord({
            sequence: 11n,
            id: "rec-k8s-11",
            timestampMs: now - 10_000n,
            signal: StreamSignalKind.K8S_EVENT,
            severity: StreamSeverity.CRITICAL,
            entity: new StreamEntity({
              cluster: "local-k8s",
              namespace: "commerce",
              application: "checkout-api",
              kind: "Pod",
              name: "checkout-api-7d9f8-xk2p1",
              pod: "checkout-api-7d9f8-xk2p1",
            }),
            source: "k8s-event-informer",
            wireEncoding: StreamWireEncoding.K8S_PROTOBUF,
            summary: "OOMKilled: container checkout exceeded 512Mi limit",
            body: "Back-off restarting failed container checkout in pod checkout-api-7d9f8-xk2p1",
            labels: { reason: "OOMKilled" },
            anomalyId: "anom-1",
          }),
          new StreamRecord({
            sequence: 10n,
            id: "rec-metric-10",
            timestampMs: now - 15_000n,
            signal: StreamSignalKind.METRIC,
            severity: StreamSeverity.WARNING,
            entity: new StreamEntity({
              cluster: "local-k8s",
              namespace: "commerce",
              application: "payments-api",
              kind: "Service",
              name: "payments-api",
            }),
            source: "prometheus-poller",
            wireEncoding: StreamWireEncoding.TELEMETRY,
            summary: "http_5xx_ratio jumped to 4.2%",
            metric: new MetricReading({
              metricName: "http_5xx_ratio",
              value: 4.2,
              baselineMean: 0.3,
              zScore: 5.4,
              unit: "%",
            }),
          }),
        ],
      }),
    },
  })
}

describe("StreamView", () => {
  let pushable: PushableStream<WatchStreamResponse>
  let client: StreamClient
  let watchStreamSpy: ReturnType<typeof vi.fn<StreamClient["watchStream"]>>
  let setStreamFocus: ReturnType<typeof vi.fn<StreamClient["setStreamFocus"]>>
  let acknowledgeAnomaly: ReturnType<typeof vi.fn<StreamClient["acknowledgeAnomaly"]>>

  beforeEach(() => {
    pushable = createPushableStream<WatchStreamResponse>()
    watchStreamSpy = vi.fn<StreamClient["watchStream"]>().mockImplementation(() => pushable.iterable)
    setStreamFocus = vi.fn<StreamClient["setStreamFocus"]>().mockImplementation(async (req) => {
      return new SetStreamFocusResponse({
        focusTargets: [
          new FocusTarget({
            key: "local-k8s/commerce/checkout-api",
            cluster: req.cluster || "local-k8s",
            namespace: req.namespace || "commerce",
            application: req.application || "checkout-api",
            score: 88.0,
            tier: req.pinned ? FocusTier.PINNED : FocusTier.HOT,
            pinned: Boolean(req.pinned),
            activeLogTails: 3,
            crdFullPromoted: true,
            anomalyCount: 1,
            topReason: "OOMKilled",
          }),
        ],
        horizon: new HorizonStats({
          maxBytes: 33_554_432n,
          usedBytes: 4_194_304n,
          maxRecords: 8192,
          bufferedRecords: 24,
          hotWindowSeconds: req.hotWindowSeconds || 300,
          warmWindowSeconds: 1800,
          oldestSequence: 1n,
          latestSequence: 12n,
          activeLogTails: 3,
          maxLogTails: 12,
          protobufWatchers: 4,
          crdMetadataWatchers: 4,
          crdFullPromotions: 1,
          activeAnomalies: 1,
          memoryPressureRatio: 0.125,
          activeSubscriptions: 2,
          filteredIngressCount: 19n,
          observedClusters: ["local-k8s", "prod-eu-west", "staging-apac"],
          observedNamespaces: ["commerce", "kube-system", "ml-inference", "payments"],
          observedKinds: ["Application", "Node", "Pod"],
          heapInuseBytes: 18_874_368n,
          cacheBytes: 524_288n,
          diskBytes: 65_536n,
          cpuUtilizationPct: 3.4,
          streamCpuSeconds: 0.142,
          cacheHitRatio: 0.94,
          goroutines: 42n,
          gcCycles: 7n,
        }),
      })
    })
    acknowledgeAnomaly = vi.fn<StreamClient["acknowledgeAnomaly"]>().mockImplementation(async (req) => {
      const base = makeFixtureHandshake().payload
      const anom = base.case === "handshake" ? base.value.anomalies[0].clone() : new AnomalyEvent({ id: req.anomalyId })
      anom.status = req.resolve ? AnomalyStatus.RESOLVED : AnomalyStatus.ACKNOWLEDGED
      return new AcknowledgeAnomalyResponse({ event: anom })
    })
    client = {
      watchStream: (req, opts) => watchStreamSpy(req, opts),
      getStreamSnapshot: vi.fn(),
      setStreamFocus,
      acknowledgeAnomaly,
    }
  })

  it("renders handshake focus targets, query horizon telemetry, records, and safe anomaly drilldowns", async () => {
    const user = userEvent.setup()
    render(<StreamView client={client} />)

    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })

    expect(await screen.findByText("Correlated incident on commerce/checkout-api")).toBeInTheDocument()
    expect(screen.getByText("Everything the fleet reports, as it happens. About 252 signals a minute. One thing is unusual.")).toBeInTheDocument()
    expect(screen.getByText(/OOMKilled: container checkout exceeded 512Mi limit/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "What we know" }))
    expect(screen.getByText(/Follows recent rollout/)).toBeInTheDocument()

    // Safe drilldown links are rendered (next/link strips the trailing slash
    // before `?` in jsdom; `trailingSlash: true` restores it in static export).
    const normalizeHref = (href: string | null) => (href ?? "").replace(/\/\?/, "?")
    expect(normalizeHref(screen.getByRole("link", { name: /Dashboard/ }).getAttribute("href"))).toBe(
      "/dashboard/insights?dashboard=checkout-api-overview",
    )
    expect(normalizeHref(screen.getByRole("link", { name: /App health/ }).getAttribute("href"))).toBe(
      "/dashboard/application?namespace=commerce&name=checkout-api&tab=health",
    )
    expect(normalizeHref(screen.getByRole("link", { name: /Alerts/ }).getAttribute("href"))).toBe(
      "/dashboard/insights?panel=alerts&app=commerce/checkout-api",
    )
    expect(screen.queryByRole("link", { name: /External Unsafe/ })).not.toBeInTheDocument()

    // What the stream reads and what that costs is one press away.
    await user.click(screen.getByRole("button", { name: "Watched closely" }))
    const reads = await screen.findByRole("region", { name: "What it reads" })
    expect(reads).toHaveTextContent(/Kubernetes' own kinds4/)
    expect(reads).toHaveTextContent(/names only4/)
    expect(reads).toHaveTextContent(/in full1/)
    const costs = screen.getByRole("region", { name: "What it costs" })
    expect(costs).toHaveTextContent(/18\.00 MiB/)
    expect(costs).toHaveTextContent(/answers 94% of reads/)
    expect(costs).toHaveTextContent(/3\.4%/)
  })

  it("queues live batches when paused and flushes them on Jump to live", async () => {
    const user = userEvent.setup()
    render(<StreamView client={client} />)

    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })
    expect(await screen.findByText(/OOMKilled: container checkout/)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Pause" }))
    expect(screen.getByText(/^The stream is paused\. /)).toBeInTheDocument()

    await act(async () => {
      pushable.push(
        new WatchStreamResponse({
          payload: {
            case: "batch",
            value: new StreamRecordBatch({
              latestSequence: 13n,
              records: [
                new StreamRecord({
                  sequence: 13n,
                  id: "rec-log-13",
                  timestampMs: BigInt(Date.now()),
                  signal: StreamSignalKind.LOG,
                  severity: StreamSeverity.ERROR,
                  entity: new StreamEntity({
                    cluster: "local-k8s",
                    namespace: "commerce",
                    application: "checkout-api",
                    pod: "checkout-api-7d9f8-xk2p1",
                  }),
                  source: "pod-log-tailer",
                  wireEncoding: StreamWireEncoding.K8S_PROTOBUF,
                  summary: "ERROR stripe gateway connection reset by peer",
                }),
              ],
            }),
          },
        }),
      )
    })

    // Queued record is not rendered yet while paused
    expect(screen.queryByText(/stripe gateway connection reset/)).not.toBeInTheDocument()
    expect(await screen.findByText(/paused, and 1 new signal waits/)).toBeInTheDocument()
    const jumpBtn = screen.getByRole("button", { name: "Show 1 new" })
    await user.click(jumpBtn)

    expect(await screen.findByText(/stripe gateway connection reset/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Pause" })).toBeInTheDocument()
    expect(screen.queryByText(/The stream is paused/)).not.toBeInTheDocument()
  })

  it("filters by signal tab and invokes Pin focus, Horizon window, Ack, and Resolve RPCs", async () => {
    const user = userEvent.setup()
    render(<StreamView client={client} />)

    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })
    expect(await screen.findByText(/http_5xx_ratio jumped to 4\.2%/)).toBeInTheDocument()

    // Filter stream to Metrics only
    await user.click(screen.getByRole("button", { name: "Metrics" }))
    expect(screen.getByText(/http_5xx_ratio jumped to 4\.2%/)).toBeInTheDocument()
    expect(screen.queryByText(/OOMKilled: container checkout/)).not.toBeInTheDocument()

    // Expand metric record to inspect z-score and baseline
    await user.click(screen.getByText(/http_5xx_ratio jumped to 4\.2%/))
    expect(screen.getByText("5.40σ")).toBeInTheDocument()

    // Adjust hot query horizon window to 15m (900s)
    await user.click(screen.getByRole("button", { name: "Filters" }))
    await user.click(screen.getByRole("button", { name: "15 min" }))
    await waitFor(() => expect(setStreamFocus).toHaveBeenCalledWith({ hotWindowSeconds: 900 }))

    // Expand evidence & acknowledge then resolve anomaly
    const anomalyBoard = screen.getByRole("region", { name: "Unusual now" })
    await user.click(within(anomalyBoard).getByRole("button", { name: "What we know" }))
    expect(within(anomalyBoard).getByText(/ExitCode 137 memory limit 512Mi/)).toBeInTheDocument()

    await user.click(within(anomalyBoard).getByRole("button", { name: /^Mark .* as seen$/ }))
    await waitFor(() =>
      expect(acknowledgeAnomaly).toHaveBeenCalledWith({ anomalyId: "anom-1", resolve: false }),
    )

    await user.click(within(anomalyBoard).getByRole("button", { name: /^Resolve / }))
    await waitFor(() =>
      expect(acknowledgeAnomaly).toHaveBeenCalledWith({ anomalyId: "anom-1", resolve: true }),
    )

    // Active tab hides resolved anomaly until switched to All
    await waitFor(() =>
      expect(screen.queryByText("Correlated incident on commerce/checkout-api")).not.toBeInTheDocument(),
    )
    await user.click(within(anomalyBoard).getByRole("button", { name: /^All ?1$/ }))
    expect(screen.getByText("Correlated incident on commerce/checkout-api")).toBeInTheDocument()

    // Pin focus target via SetStreamFocus RPC from the Focus & horizon tab
    await user.click(screen.getByRole("button", { name: "Watched closely" }))
    await user.click(await screen.findByRole("button", { name: "Pin commerce/checkout-api" }))
    await waitFor(() =>
      expect(setStreamFocus).toHaveBeenCalledWith(
        expect.objectContaining({
          cluster: "local-k8s",
          namespace: "commerce",
          application: "checkout-api",
          pinned: true,
        }),
      ),
    )

    // Return to Live stream and verify incoming live anomaly appears immediately
    await user.click(screen.getByRole("button", { name: "Back to the stream" }))

    // Incoming live anomaly update appears immediately
    await act(async () => {
      pushable.push(
        new WatchStreamResponse({
          payload: {
            case: "anomaly",
            value: new AnomalyEventUpdate({
              event: new AnomalyEvent({
                id: "anom-2",
                sequence: 14n,
                title: "ImagePullBackOff on commerce/catalog-api",
                summary: "Failed to pull ghcr.io/demo/catalog:v9",
                detector: "k8s_image_pull",
                severity: StreamSeverity.ERROR,
                confidence: 0.91,
                status: AnomalyStatus.ACTIVE,
                occurrenceCount: 2,
                entity: new StreamEntity({
                  cluster: "local-k8s",
                  namespace: "commerce",
                  application: "catalog-api",
                }),
              }),
            }),
          },
        }),
      )
    })
    expect(await screen.findByText("ImagePullBackOff on commerce/catalog-api")).toBeInTheDocument()
  })

  it("populates multi-cluster and namespace facets and opens server-filtered WatchStream subscriptions", async () => {
    const user = userEvent.setup()
    render(<StreamView client={client} />)

    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })
    await user.click(screen.getByRole("button", { name: "Filters" }))
    expect(await screen.findByText("All 3 clusters")).toBeInTheDocument()
    expect(screen.getByText("All 4 namespaces")).toBeInTheDocument()

    // Select a specific cluster -> re-subscribes with clusters: ["prod-eu-west"]
    await user.selectOptions(screen.getByLabelText("Cluster"), "prod-eu-west")
    await waitFor(() =>
      expect(watchStreamSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          filter: expect.objectContaining({ clusters: ["prod-eu-west"] }),
        }),
        expect.anything(),
      ),
    )

    // Select namespace -> re-subscribes with clusters + namespaces
    await user.selectOptions(screen.getByLabelText("Namespace"), "payments")
    await waitFor(() =>
      expect(watchStreamSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          filter: expect.objectContaining({
            clusters: ["prod-eu-west"],
            namespaces: ["payments"],
          }),
        }),
        expect.anything(),
      ),
    )

    // Toggle Query DSL chip -> passes -ns:kube-system to Query Horizon server filter
    await user.click(screen.getByRole("button", { name: "Not kube-system" }))
    await waitFor(() =>
      expect(watchStreamSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          filter: expect.objectContaining({
            clusters: ["prod-eu-west"],
            namespaces: ["payments"],
            search: "-ns:kube-system",
          }),
        }),
        expect.anything(),
      ),
    )
  })

  it("renders Fleet Contagion Radar, persistent LRU Flight Recorder stats, pinning, inspector drawer, and manual capture", async () => {
    const user = userEvent.setup()
    const now = BigInt(Date.now())

    const capsuleSummary = new IncidentCapsuleSummary({
      id: "cap-oom-9f8e7d6c",
      title: "OOMKilled on commerce/checkout-api",
      triggerKind: CaptureTriggerKind.ANOMALY,
      status: CapsuleStatus.SEALED,
      severity: StreamSeverity.CRITICAL,
      entity: new StreamEntity({
        cluster: "prod-eu-west",
        namespace: "commerce",
        application: "checkout-api",
      }),
      triggeredAtMs: now - 30_000n,
      windowStartMs: now - 120_000n,
      windowEndMs: now - 5_000n,
      sealedAtMs: now - 5_000n,
      recordCount: 2,
      preTriggerCount: 1,
      postTriggerCount: 1,
      compressedBytes: 4096n,
      uncompressedBytes: 16_384n,
      pinned: false,
      brief: "OOMKilled followed rollout v2.14.3 by 45s across checkout-api",
      suspectChanges: [
        new SuspectChange({
          timestampMs: now - 75_000n,
          kind: "Rollout",
          summary: "checkout-api promoted to v2.14.3",
          revision: "v2.14.3",
          leadSeconds: 45,
          confidence: 0.92,
        }),
      ],
    })

    const fullCapsule = new IncidentCapsule({
      summary: capsuleSummary,
      records: [
        new StreamRecord({
          sequence: 100n,
          id: "rec-pre-1",
          timestampMs: now - 60_000n,
          signal: StreamSignalKind.ROLLOUT,
          severity: StreamSeverity.INFO,
          summary: "Rollout v2.14.3 started on checkout-api",
        }),
        new StreamRecord({
          sequence: 101n,
          id: "rec-post-2",
          timestampMs: now - 10_000n,
          signal: StreamSignalKind.LOG,
          severity: StreamSeverity.CRITICAL,
          summary: "fatal error: runtime: out of memory in cart serializer",
          traceId: "abcdef1234567890",
        }),
      ],
      causalEdges: [
        new CausalEdge({
          fromStage: "change",
          toStage: "symptom",
          description: "Rollout v2.14.3 preceded OOMKilled by 45s",
          confidence: 0.92,
        }),
      ],
      novelLogTemplates: [
        new NovelLogSignature({
          hash: "tpl-oom-1",
          sample: "fatal error: runtime: out of memory in cart serializer",
          count: 7,
          firstSeenMs: now - 12_000n,
        }),
      ],
      drilldowns: [
        new DrilldownLink({
          kind: DrilldownKind.APPLICATION,
          label: "Inspect checkout-api",
          href: "/dashboard/application/?namespace=commerce&name=checkout-api",
        }),
      ],
    })

    const getIncidentCapsule = vi.fn().mockResolvedValue(new GetIncidentCapsuleResponse({ capsule: fullCapsule }))
    const setCapsulePin = vi.fn().mockImplementation(async (req) => {
      const updated = capsuleSummary.clone()
      updated.pinned = Boolean(req.pinned)
      return new SetCapsulePinResponse({ capsule: updated })
    })
    const triggerFlightCapture = vi.fn().mockResolvedValue(
      new TriggerFlightCaptureResponse({
        capsule: new IncidentCapsuleSummary({
          id: "cap-manual-11223344",
          title: "Manual black-box capture",
          triggerKind: CaptureTriggerKind.MANUAL,
          status: CapsuleStatus.CAPTURING,
          severity: StreamSeverity.INFO,
          entity: new StreamEntity({ cluster: "local-k8s", namespace: "commerce", application: "checkout-api" }),
          triggeredAtMs: now,
          recordCount: 4,
          preTriggerCount: 4,
          postTriggerCount: 0,
          compressedBytes: 2048n,
        }),
      }),
    )

    client = {
      ...client,
      getIncidentCapsule,
      setCapsulePin,
      triggerFlightCapture,
    }

    const baseHandshake = makeFixtureHandshake()
    if (baseHandshake.payload.case === "handshake") {
      baseHandshake.payload.value.recorderStats = new FlightRecorderStats({
        activeCaptures: 1,
        totalTriggered: 14n,
        store: new PersistentStoreStats({
          persistent: true,
          storedCapsules: 3,
          pinnedCapsules: 1,
          maxCapsules: 64,
          usedDiskBytes: 2_097_152n,
          maxDiskBytes: 33_554_432n,
          compressionRatio: 4.2,
          evictedCount: 5n,
        }),
      })
      baseHandshake.payload.value.capsules = [capsuleSummary]
      baseHandshake.payload.value.contagions = [
        new ContagionAlert({
          id: "contagion-1",
          signature: "oomkilled:checkout-api",
          title: "OOMKilled spreading across 2 clusters",
          severity: StreamSeverity.CRITICAL,
          firstSeenMs: now - 90_000n,
          lastSeenMs: now - 10_000n,
          spreadVelocityPerMin: 2.5,
          totalOccurrences: 9,
          affectedClusters: [
            new ContagionClusterHit({ cluster: "prod-eu-west", occurrences: 6 }),
            new ContagionClusterHit({ cluster: "prod-us-east", occurrences: 3 }),
          ],
          capsuleIds: ["cap-oom-9f8e7d6c"],
        }),
      ]
    }

    render(<StreamView client={client} />)

    await act(async () => {
      pushable.push(baseHandshake)
    })

    // Fleet Contagion Radar renders cross-cluster spread and velocity
    const contagionRegion = await screen.findByRole("region", { name: "Spreading between clusters" })
    expect(within(contagionRegion).getByText("OOMKilled spreading across 2 clusters")).toBeInTheDocument()
    expect(within(contagionRegion).getByText("prod-eu-west 6 times, then prod-us-east 3 times. It reaches 2.5 clusters a minute.")).toBeInTheDocument()

    // Switch to Recorder & triggers tab for Flight Recorder board
    await user.click(screen.getByRole("button", { name: "Recordings" }))

    // Persistent Disk LRU telemetry & capsule list render
    const recorderBoard = await screen.findByRole("region", { name: "Recordings" })
    expect(within(recorderBoard).getByText(/ on disk/)).toBeInTheDocument()
    expect(within(recorderBoard).getByText(/packed 4\.2 times smaller/)).toBeInTheDocument()
    expect(within(recorderBoard).getByText(/Likely cause: Rollout v2\.14\.3, 92% sure/)).toBeInTheDocument()

    // Pinning a capsule invokes SetCapsulePin and protects it from LRU eviction
    await user.click(within(recorderBoard).getByRole("button", { name: /^Keep /, pressed: false }))
    await waitFor(() =>
      expect(setCapsulePin).toHaveBeenCalledWith({ capsuleId: "cap-oom-9f8e7d6c", pinned: true }),
    )
    expect(await within(recorderBoard).findByRole("button", { name: /^Keep /, pressed: true })).toBeInTheDocument()

    // Inspecting capsule loads full drawer with Brief, Suspect Changes, Causal Chain, Novel Templates & Pre/Post filter
    await user.click(within(recorderBoard).getByRole("button", { expanded: false }))
    await waitFor(() =>
      expect(getIncidentCapsule).toHaveBeenCalledWith(
        { capsuleId: "cap-oom-9f8e7d6c" },
        expect.objectContaining({ signal: expect.any(AbortSignal) }),
      ),
    )

    const drawer = await screen.findByRole("region", { name: "Recording" })
    expect(within(drawer).getByText("OOMKilled followed rollout v2.14.3 by 45s across checkout-api")).toBeInTheDocument()
    expect(within(drawer).getByText(/Rollout v2\.14\.3 preceded OOMKilled by 45s/)).toBeInTheDocument()
    expect(within(drawer).getByText("7 times").closest("li")).toHaveTextContent(/^fatal error: runtime: out of memory/)

    // Scrubber toggles between Pre-crash and Post-crash lossless records
    const timeline = within(drawer).getByRole("list", { name: "Everything recorded" })
    await user.click(within(drawer).getByRole("button", { name: /^Before ?1$/ }))
    expect(within(timeline).getByText("Rollout v2.14.3 started on checkout-api")).toBeInTheDocument()
    expect(within(timeline).queryByText("fatal error: runtime: out of memory in cart serializer")).not.toBeInTheDocument()

    await user.click(within(drawer).getByRole("button", { name: /^After ?1$/ }))
    expect(within(timeline).getByText("fatal error: runtime: out of memory in cart serializer")).toBeInTheDocument()
    expect(within(timeline).queryByText("Rollout v2.14.3 started on checkout-api")).not.toBeInTheDocument()

    // Triggering manual black-box capture invokes RPC and prepends CAPTURING capsule
    await user.click(screen.getByRole("button", { name: "Record now" }))
    await waitFor(() => expect(triggerFlightCapture).toHaveBeenCalledTimes(1))
    expect(await within(recorderBoard).findByText("Manual black-box capture")).toBeInTheDocument()
  })

  it("renders Streaming Rollout Guardian canary-vs-stable differential and multi-cluster Wave Circuit-Breaker override", async () => {
    const user = userEvent.setup()
    const now = BigInt(Date.now())

    const initialBreaker = new WaveBreaker({
      id: "wb-checkout-1",
      scopeKey: "commerce/checkout-api",
      namespace: "commerce",
      application: "checkout-api",
      state: WaveBreakerState.TRIPPED,
      triggerSource: "rollout_guardian",
      reason: "Rollout Guardian ROLLBACK on commerce/checkout-api (rev-42)",
      affectedClusters: ["prod-eu-west"],
      protectedClusters: ["prod-us-east", "prod-ap-south"],
      capsuleId: "cap-oom-9f8e7d6c",
      updatedAtMs: now - 5_000n,
    })

    const overrideWaveBreaker = vi.fn().mockImplementation(async (req) => {
      const updated = initialBreaker.clone()
      updated.state = req.trip ? WaveBreakerState.TRIPPED : WaveBreakerState.OVERRIDDEN
      updated.resetBy = "sre@paprika.io"
      updated.resetReason = req.reason || "Cleared"
      return new OverrideWaveBreakerResponse({ breaker: updated })
    })

    client = { ...client, overrideWaveBreaker }

    const hs = makeFixtureHandshake()
    if (hs.payload.case === "handshake") {
      hs.payload.value.rolloutGuards = [
        new RolloutGuardStatus({
          id: "guard-checkout",
          cluster: "prod-eu-west",
          namespace: "commerce",
          rolloutName: "checkout-api",
          application: "checkout-api",
          canaryRevision: "rev-42",
          canaryWeight: 25,
          verdict: RolloutVerdict.ROLLBACK,
          score: 32,
          reasons: ["2 novel canary-only error template(s) (0 on stable)", "Canary latency 480ms vs stable 82ms (5.9x)"],
          delta: new RolloutSignalDelta({
            canaryLogErrors: 9,
            stableLogErrors: 0,
            novelCanaryLogTemplates: [
              new NovelLogSignature({ hash: "tpl-1", sample: "panic: nil pointer", count: 9 }),
            ],
            canaryK8sFailures: 2,
            stableK8sFailures: 0,
            canaryTraceLatencyMs: 480,
            stableTraceLatencyMs: 82,
            canaryTraceErrors: 4,
            stableTraceErrors: 0,
            canaryMetricMaxZ: 5.2,
            stableMetricMaxZ: 0.4,
          }),
          capsuleId: "cap-oom-9f8e7d6c",
          active: true,
        }),
      ]
      hs.payload.value.waveBreakers = [initialBreaker]
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(hs)
    })

    await user.click(screen.getByRole("button", { name: "Rollout guard" }))
    const board = await screen.findByRole("region", { name: "Stopped rollouts" })
    const guard = screen.getByRole("region", { name: "checkout-api in commerce" })
    expect(within(guard).getByText("Sending it back")).toBeInTheDocument()
    expect(within(guard).getByText("32 of 100")).toBeInTheDocument()
    expect(within(guard).getByRole("row", { name: "Failures in Kubernetes 2 0" })).toBeInTheDocument()
    expect(within(guard).getByText("panic: nil pointer")).toBeInTheDocument()
    expect(within(board).getByText("Stopped", { selector: "span" })).toBeInTheDocument()
    expect(within(board).getByText(/Kept away from prod-us-east, prod-ap-south\./)).toBeInTheDocument()

    await user.click(within(board).getByRole("button", { name: "Let it go on" }))
    await waitFor(() =>
      expect(overrideWaveBreaker).toHaveBeenCalledWith(
        expect.objectContaining({ breakerId: "wb-checkout-1", trip: false }),
      ),
    )
    expect(await within(board).findByText("Let go on")).toBeInTheDocument()
  })

  it("creates, dry-run tests, toggles, and deletes CEL recording triggers", async () => {
    const user = userEvent.setup()
    const now = BigInt(Date.now())

    const existingRule = new RecordingTriggerRule({
      id: "trig-oom-1",
      name: "Pod OOMKilled capture",
      description: "Capture pre/post crash window on OOMKilled events",
      expression: 'reason == "OOMKilled"',
      enabled: true,
      namespace: "commerce",
      cooldownSeconds: 60,
      hitCount: 3n,
      lastTriggeredAtMs: now - 30_000n,
      lastCapsuleId: "cap-cel-12345678",
    })

    const upsertRecordingTrigger = vi.fn().mockImplementation(async (req) => {
      const incoming = req.trigger
      return new UpsertRecordingTriggerResponse({
        trigger: new RecordingTriggerRule({
          id: incoming?.id || "trig-new-2",
          name: incoming?.name || "",
          description: incoming?.description || "",
          expression: incoming?.expression || "",
          enabled: Boolean(incoming?.enabled),
          cluster: incoming?.cluster || "",
          namespace: incoming?.namespace || "",
          application: incoming?.application || "",
          cooldownSeconds: incoming?.cooldownSeconds || 60,
          hitCount: incoming?.id === existingRule.id ? existingRule.hitCount : 0n,
        }),
      })
    })
    const deleteRecordingTrigger = vi.fn().mockResolvedValue(new DeleteRecordingTriggerResponse({ deleted: true }))
    const testRecordingTrigger = vi.fn().mockResolvedValue(
      new TestRecordingTriggerResponse({
        valid: true,
        evaluatedCount: 42,
        matchedCount: 2,
        evalDurationMicros: 380n,
        matchedRecords: [
          new StreamRecord({
            sequence: 20n,
            id: "rec-match-1",
            timestampMs: now - 5_000n,
            signal: StreamSignalKind.TRACE,
            severity: StreamSeverity.WARNING,
            entity: new StreamEntity({ namespace: "search", application: "search-indexer" }),
            summary: "Trace GET /api/v2/search shard-3 stall (620ms)",
            spanDurationMs: 620,
          }),
        ],
      }),
    )

    client = {
      ...client,
      upsertRecordingTrigger,
      deleteRecordingTrigger,
      testRecordingTrigger,
    }

    const hs = makeFixtureHandshake()
    if (hs.payload.case === "handshake") {
      hs.payload.value.recordingTriggers = [existingRule]
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(hs)
    })

    // Navigate to Recorder & triggers tab
    await user.click(screen.getByRole("button", { name: "Recordings" }))
    const triggerBoard = await screen.findByRole("region", { name: "Recorded when" })
    expect(within(triggerBoard).getByText("Pod OOMKilled capture")).toBeInTheDocument()
    expect(within(triggerBoard).getByText('reason == "OOMKilled"')).toBeInTheDocument()
    expect(within(triggerBoard).getByText("Open the last recording")).toBeInTheDocument()

    // Open composer, choose preset, dry-run test, and save new trigger
    await user.click(within(triggerBoard).getByRole("button", { name: "New rule" }))
    const editor = screen.getByRole("form", { name: "Recording rule" })
    await user.click(within(editor).getByRole("button", { name: "Slow trace" }))
    expect(await within(editor).findByLabelText("The rule in CEL")).toHaveValue(
      'signal == "trace" && span_duration_ms >= 500.0',
    )

    await user.click(within(editor).getByRole("button", { name: "Try it on what is here" }))
    await waitFor(() => expect(testRecordingTrigger).toHaveBeenCalledTimes(1))
    expect(await within(editor).findByText(/It matches 2 of the 42 signals kept now/)).toBeInTheDocument()
    expect(within(editor).getByText(/Trace GET \/api\/v2\/search shard-3 stall/)).toBeInTheDocument()

    await user.click(within(editor).getByRole("button", { name: "Save rule" }))
    await waitFor(() => expect(upsertRecordingTrigger).toHaveBeenCalledTimes(1))
    expect(await within(triggerBoard).findByText("A trace takes over 500 ms")).toBeInTheDocument()

    // Delete newly created trigger
    await user.click(within(triggerBoard).getByRole("button", { name: "Delete A trace takes over 500 ms" }))
    await waitFor(() => expect(deleteRecordingTrigger).toHaveBeenCalledWith({ triggerId: "trig-new-2" }))
    await waitFor(() => expect(within(triggerBoard).queryByText("A trace takes over 500 ms")).not.toBeInTheDocument())
  })

  it("constructs CEL recording rules visually from discovered cluster CRDs with field and enum autocomplete", async () => {
    const user = userEvent.setup()

    const getRecordingTriggerSchema = vi.fn().mockResolvedValue(
      new GetRecordingTriggerSchemaResponse({
        types: [
          new TriggerSchemaType({
            id: "signal:any",
            kind: "Any Signal",
            category: "stream_signal",
            fields: [
              new TriggerSchemaField({ path: "severity_level", celExpr: "severity_level", valueType: "int" }),
            ],
          }),
          new TriggerSchemaType({
            id: "crd:rollouts.paprika.io/v1alpha1/Rollout",
            kind: "Rollout",
            apiVersion: "rollouts.paprika.io/v1alpha1",
            group: "rollouts.paprika.io",
            version: "v1alpha1",
            resource: "rollouts",
            category: "cluster_crd",
            description: "Progressive canary rollout CRD",
            clusters: ["local-k8s"],
            namespaced: true,
            signalHint: "rollout",
            fields: [
              new TriggerSchemaField({
                path: "status.phase",
                celExpr: "status.phase",
                valueType: "string",
                description: "Current rollout phase",
                enumValues: ["Healthy", "Progressing", "Paused", "Degraded"],
                requiresHasCheck: true,
              }),
              new TriggerSchemaField({
                path: "status.currentWeight",
                celExpr: "status.currentWeight",
                valueType: "int",
                description: "Canary traffic weight percent",
                requiresHasCheck: true,
              }),
            ],
          }),
        ],
        runtimeValues: new TriggerSchemaRuntimeValues({
          clusters: ["local-k8s"],
          namespaces: ["commerce", "payments"],
          applications: ["checkout-api"],
          metricNames: ["http_5xx_ratio"],
          reasons: ["OOMKilled"],
          labelKeys: ["role"],
        }),
      }),
    )

    const upsertRecordingTrigger = vi.fn().mockImplementation(async (req) => {
      return new UpsertRecordingTriggerResponse({
        trigger: new RecordingTriggerRule({
          id: "trig-crd-1",
          name: req.trigger?.name || "",
          expression: req.trigger?.expression || "",
          enabled: true,
        }),
      })
    })

    client = {
      ...client,
      getRecordingTriggerSchema,
      upsertRecordingTrigger,
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })

    await user.click(screen.getByRole("button", { name: "Recordings" }))
    await waitFor(() => expect(getRecordingTriggerSchema).toHaveBeenCalled())

    const triggerBoard = await screen.findByRole("region", { name: "Recorded when" })
    await user.click(within(triggerBoard).getByRole("button", { name: "New rule" }))
    const editor = screen.getByRole("form", { name: "Recording rule" })

    // Pick discovered cluster CRD "Rollout" from the visual target selector
    await user.click(within(editor).getByRole("button", { name: "Choose what to look at" }))
    await user.click(within(editor).getByRole("option", { name: /Rollout/ }))

    // Select "Paused" from CRD OpenAPI v3 enum autocomplete on condition 1
    const valInput = within(editor).getByLabelText("Condition 1 value")
    await user.clear(valInput)
    await user.click(valInput)
    await user.click(within(editor).getByRole("option", { name: /Paused/ }))

    expect(within(editor).getByLabelText("The rule in CEL")).toHaveTextContent(
      'kind == "Rollout" && has(status.phase) && status.phase == "Paused"',
    )

    // Save the constructed CRD rule
    await user.type(within(editor).getByLabelText("Name"), "Paused rollout capture")
    await user.click(within(editor).getByRole("button", { name: "Save rule" }))
    await waitFor(() =>
      expect(upsertRecordingTrigger).toHaveBeenCalledWith(
        expect.objectContaining({
          trigger: expect.objectContaining({
            name: "Paused rollout capture",
            expression: 'kind == "Rollout" && has(status.phase) && status.phase == "Paused"',
          }),
        }),
      ),
    )
  })

  it("supports grouped CRD array-of-object predicates and arbitrary custom CRD/field paths in the visual builder", async () => {
    const user = userEvent.setup()

    const getRecordingTriggerSchema = vi.fn().mockResolvedValue(
      new GetRecordingTriggerSchemaResponse({
        types: [
          new TriggerSchemaType({
            id: "crd:cert-manager.io/v1/Certificate",
            kind: "Certificate",
            apiVersion: "cert-manager.io/v1",
            group: "cert-manager.io",
            version: "v1",
            resource: "certificates",
            category: "cluster_crd",
            clusters: ["prod-eu"],
            namespaced: true,
            fields: [
              new TriggerSchemaField({
                path: "status.conditions[].type",
                celExpr: "status.conditions[].type",
                valueType: "string",
                enumValues: ["Ready", "Issuing"],
                requiresHasCheck: true,
              }),
              new TriggerSchemaField({
                path: "status.conditions[].status",
                celExpr: "status.conditions[].status",
                valueType: "string",
                enumValues: ["True", "False"],
                requiresHasCheck: true,
              }),
            ],
          }),
        ],
        runtimeValues: new TriggerSchemaRuntimeValues({
          clusters: ["prod-eu"],
          namespaces: ["edge"],
          annotationKeys: ["owner"],
        }),
      }),
    )

    client = {
      ...client,
      getRecordingTriggerSchema,
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })

    await user.click(screen.getByRole("button", { name: "Recordings" }))
    await waitFor(() => expect(getRecordingTriggerSchema).toHaveBeenCalled())

    const triggerBoard = await screen.findByRole("region", { name: "Recorded when" })
    await user.click(within(triggerBoard).getByRole("button", { name: "New rule" }))
    const editor = screen.getByRole("form", { name: "Recording rule" })

    // Pick Certificate CRD (auto-populates condition 1 with status.conditions[].type == "Ready")
    await user.click(within(editor).getByRole("button", { name: "Choose what to look at" }))
    await user.click(within(editor).getByRole("option", { name: /Certificate/ }))

    // Add condition 2 (auto-picks status.conditions[].status) and pick "False"
    await user.click(within(editor).getByRole("button", { name: "Add a condition" }))
    const cond2Val = within(editor).getByLabelText("Condition 2 value")
    await user.clear(cond2Val)
    await user.type(cond2Val, "False")

    // Both array conditions on status.conditions[] must be grouped into a single .exists(item, ...) call!
    expect(within(editor).getByLabelText("The rule in CEL")).toHaveTextContent(
      'kind == "Certificate" && has(status.conditions) && status.conditions.exists(item, has(item.type) && item.type == "Ready" && has(item.status) && item.status == "False")',
    )

    // Now switch to + Custom CRD / Kind and define an arbitrary custom nested numeric field path
    await user.click(within(editor).getByRole("button", { name: "Choose what to look at" }))
    await user.type(within(editor).getByLabelText("Find a kind or a signal"), "PaymentPolicy")
    await user.click(within(editor).getByRole("option", { name: /^Use PaymentPolicy/ }))

    await user.type(within(editor).getByLabelText("API version"), "billing.acme.io/v1")

    const cond1Field = within(editor).getByLabelText("Condition 1 field")
    await user.clear(cond1Field)
    await user.type(cond1Field, "spec.customBudget.maxRetries")

    await user.selectOptions(within(editor).getByLabelText("Condition 1 custom field type"), "int")
    await user.selectOptions(within(editor).getByLabelText("Condition 1 operator"), ">=")
    await user.type(within(editor).getByLabelText("Condition 1 value"), "3")

    expect(within(editor).getByLabelText("The rule in CEL")).toHaveTextContent(
      'kind == "PaymentPolicy" && api_version == "billing.acme.io/v1" && has(spec.customBudget) && has(spec.customBudget.maxRetries) && spec.customBudget.maxRetries >= 3',
    )
  })

  it("lazily loads compact schema directory (omitFields: true) and hydrates Kind OpenAPI fields on selection", async () => {
    const user = userEvent.setup()

    const getRecordingTriggerSchema = vi.fn().mockImplementation(async (req: { omitFields?: boolean; kind?: string }) => {
      if (req.omitFields) {
        return new GetRecordingTriggerSchemaResponse({
          types: [
            new TriggerSchemaType({
              id: "signal:any",
              kind: "Any Signal",
              category: "stream_signal",
              fieldCount: 1,
              fields: [],
            }),
            new TriggerSchemaType({
              id: "crd:rollouts.paprika.io/v1alpha1/Rollout",
              kind: "Rollout",
              apiVersion: "rollouts.paprika.io/v1alpha1",
              category: "cluster_crd",
              fieldCount: 2,
              fields: [],
            }),
          ],
          runtimeValues: new TriggerSchemaRuntimeValues({
            clusters: ["local-k8s"],
            namespaces: ["commerce"],
          }),
        })
      }
      if (req.kind === "Rollout") {
        return new GetRecordingTriggerSchemaResponse({
          types: [
            new TriggerSchemaType({
              id: "crd:rollouts.paprika.io/v1alpha1/Rollout",
              kind: "Rollout",
              apiVersion: "rollouts.paprika.io/v1alpha1",
              category: "cluster_crd",
              fieldCount: 2,
              fields: [
                new TriggerSchemaField({
                  path: "status.phase",
                  celExpr: "status.phase",
                  valueType: "string",
                  enumValues: ["Paused", "Degraded"],
                  requiresHasCheck: true,
                }),
                new TriggerSchemaField({
                  path: "status.currentWeight",
                  celExpr: "status.currentWeight",
                  valueType: "int",
                  requiresHasCheck: true,
                }),
              ],
            }),
          ],
        })
      }
      return new GetRecordingTriggerSchemaResponse({
        types: [
          new TriggerSchemaType({
            id: "signal:any",
            kind: "Any Signal",
            category: "stream_signal",
            fieldCount: 1,
            fields: [
              new TriggerSchemaField({ path: "severity_level", celExpr: "severity_level", valueType: "int" }),
            ],
          }),
        ],
      })
    })

    client = { ...client, getRecordingTriggerSchema }
    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })

    await user.click(screen.getByRole("button", { name: "Recordings" }))
    await waitFor(() =>
      expect(getRecordingTriggerSchema).toHaveBeenCalledWith(
        expect.objectContaining({ omitFields: true }),
        expect.anything(),
      ),
    )

    const triggerBoard = await screen.findByRole("region", { name: "Recorded when" })
    await user.click(within(triggerBoard).getByRole("button", { name: "New rule" }))
    const editor = screen.getByRole("form", { name: "Recording rule" })

    await user.click(within(editor).getByRole("button", { name: "Choose what to look at" }))
    const rolloutOption = within(editor).getByRole("option", { name: /Rollout/ })
    expect(rolloutOption).toHaveTextContent("2 fields")
    await user.click(rolloutOption)

    await waitFor(() =>
      expect(getRecordingTriggerSchema).toHaveBeenCalledWith(
        { kind: "Rollout" },
        expect.anything(),
      ),
    )

    await waitFor(() =>
      expect(within(editor).getByLabelText("The rule in CEL")).toHaveTextContent(
        'kind == "Rollout" && has(status.phase) && status.phase == "Paused"',
      ),
    )
  })

  it("virtualizes live stream DOM rows strictly below 25 mounted elements across 120+ buffered records", async () => {
    const now = BigInt(Date.now())
    const manyRecords: StreamRecord[] = Array.from({ length: 120 }, (_, i) => {
      const seq = BigInt(200 - i)
      return new StreamRecord({
        sequence: seq,
        id: `rec-bulk-${seq}`,
        timestampMs: now - BigInt(i * 1000),
        signal: StreamSignalKind.LOG,
        severity: StreamSeverity.INFO,
        entity: new StreamEntity({
          cluster: "local-k8s",
          namespace: "commerce",
          application: "checkout-api",
        }),
        summary: `Bulk stream log line #${seq}`,
      })
    })

    const hs = makeFixtureHandshake()
    if (hs.payload.case === "handshake") {
      hs.payload.value.snapshotRecords = manyRecords
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(hs)
    })

    const streamBoard = await screen.findByRole("region", { name: "The stream" })
    const mounted = within(streamBoard).getAllByText(/Bulk stream log line #/)
    expect(mounted.length).toBeGreaterThan(10)
    expect(mounted.length).toBeLessThanOrEqual(25)
    expect(within(streamBoard).getByText("120 of 120 signals kept here")).toBeInTheDocument()
  })

  it("preserves buffered stream records across tab visibility hide/show resume handshakes", async () => {
    const secondStream = createPushableStream<WatchStreamResponse>()
    let openCount = 0
    watchStreamSpy.mockImplementation(() => {
      openCount += 1
      return openCount === 1 ? pushable.iterable : secondStream.iterable
    })

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })
    expect(await screen.findByText(/OOMKilled: container checkout exceeded 512Mi limit/)).toBeInTheDocument()

    // Simulate switching away to another browser tab and returning (resumes with afterSequence > 0n)
    await act(async () => {
      Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" })
      document.dispatchEvent(new Event("visibilitychange"))
    })
    await act(async () => {
      Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" })
      document.dispatchEvent(new Event("visibilitychange"))
    })

    await waitFor(() => expect(openCount).toBe(2))
    // Resume handshake arrives with empty snapshotRecords (since includeSnapshot=false for afterSeq>0)
    await act(async () => {
      secondStream.push(
        new WatchStreamResponse({
          payload: {
            case: "handshake",
            value: new StreamHandshake({
              currentSequence: 12n,
              oldestSequence: 1n,
              resyncRequired: false,
              snapshotRecords: [],
            }),
          },
        }),
      )
    })

    // Existing buffered records MUST remain visible (not wiped!)
    expect(screen.getByText(/OOMKilled: container checkout exceeded 512Mi limit/)).toBeInTheDocument()
    expect(screen.getByText(/http_5xx_ratio jumped to 4\.2%/)).toBeInTheDocument()
  })

  it("filters live records via compiled WeakMap haystack and bails out unchanged telemetry updates", async () => {
    const user = userEvent.setup()
    const hs = makeFixtureHandshake()
    const telemetryFocus = hs.payload.case === "handshake" ? hs.payload.value.focusTargets : []

    const { unmount } = render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(hs)
    })

    const streamBoard = await screen.findByRole("region", { name: "The stream" })
    expect(within(streamBoard).getByText(/OOMKilled: container checkout exceeded 512Mi limit/)).toBeInTheDocument()

    // Search via compiled filter haystack (matches label/summary/body case-insensitively)
    const searchInput = screen.getByLabelText("Search the stream")
    await user.type(searchInput, "http_5xx_ratio")
    expect(within(streamBoard).getByText(/http_5xx_ratio jumped to 4\.2%/)).toBeInTheDocument()
    expect(within(streamBoard).queryByText(/OOMKilled: container checkout exceeded 512Mi limit/)).not.toBeInTheDocument()

    // Push an unchanged telemetry heartbeat (same focus targets) — UI remains stable & responsive
    await act(async () => {
      pushable.push(
        new WatchStreamResponse({
          payload: {
            case: "telemetry",
            value: {
              focusTargets: telemetryFocus,
              contagions: [],
              capsules: [],
              rolloutGuards: [],
              waveBreakers: [],
              recordingTriggers: [],
            },
          },
        }),
      )
    })
    expect(within(streamBoard).getByText(/http_5xx_ratio jumped to 4\.2%/)).toBeInTheDocument()

    // Clean unmount tears down shared RelativeAge clock subscribers without throwing
    unmount()
  })

  it("buffers background live records while on another tab and flushes them on returning to Live stream", async () => {
    const user = userEvent.setup()
    render(<StreamView client={client} />)

    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })
    expect(await screen.findByText(/OOMKilled: container checkout exceeded 512Mi limit/)).toBeInTheDocument()

    // Switch to Recorder tab (suspends live record React commits while off-tab)
    await user.click(screen.getByRole("button", { name: "Recordings" }))
    expect(await screen.findByRole("region", { name: "Recorded when" })).toBeInTheDocument()

    // Push a live batch while operator is working on the Recorder tab
    await act(async () => {
      pushable.push(
        new WatchStreamResponse({
          payload: {
            case: "batch",
            value: new StreamRecordBatch({
              latestSequence: 14n,
              records: [
                new StreamRecord({
                  sequence: 14n,
                  id: "rec-bg-14",
                  timestampMs: BigInt(Date.now()),
                  signal: StreamSignalKind.LOG,
                  severity: StreamSeverity.ERROR,
                  entity: new StreamEntity({
                    cluster: "local-k8s",
                    namespace: "commerce",
                    application: "checkout-api",
                  }),
                  summary: "Background-buffered record #14 flushed on tab return",
                }),
              ],
            }),
          },
        }),
      )
    })

    // Switch back to Live stream -> buffered record flushes immediately
    await user.click(screen.getByRole("button", { name: "Back to the stream" }))
    expect(
      await screen.findByText(/Background-buffered record #14 flushed on tab return/),
    ).toBeInTheDocument()
  })

  it("filters live stream by CRD/kind, forwards kinds + api_version to WatchStream, and opens a CRD-watching trigger draft", async () => {
    const user = userEvent.setup()
    const watchRequests: WatchStreamRequest[] = []
    const origWatch = client.watchStream
    const getRecordingTriggerSchema = vi.fn(async () =>
      new GetRecordingTriggerSchemaResponse({
        types: [
          new TriggerSchemaType({
            id: "crd:cert-manager.io/v1/Certificate",
            kind: "Certificate",
            apiVersion: "cert-manager.io/v1",
            group: "cert-manager.io",
            version: "v1",
            resource: "certificates",
            category: "cluster_crd",
            fieldCount: 4,
          }),
          new TriggerSchemaType({
            id: "crd:postgresql.cnpg.io/v1/Cluster",
            kind: "Cluster",
            apiVersion: "postgresql.cnpg.io/v1",
            group: "postgresql.cnpg.io",
            version: "v1",
            resource: "clusters",
            category: "cluster_crd",
            fieldCount: 6,
          }),
        ],
        runtimeValues: new TriggerSchemaRuntimeValues({
          clusters: ["prod-eu"],
          namespaces: ["commerce"],
        }),
      }),
    )

    client = {
      ...client,
      getRecordingTriggerSchema,
      watchStream: (req, opts) => {
        watchRequests.push(req as WatchStreamRequest)
        return origWatch(req, opts)
      },
    }

    const hs = makeFixtureHandshake()
    if (hs.payload.case === "handshake") {
      hs.payload.value.horizon!.observedKinds = ["Certificate", "Pod", "Rollout"]
      hs.payload.value.snapshotRecords = [
        ...hs.payload.value.snapshotRecords,
        new StreamRecord({
          sequence: 99n,
          id: "rec-cert-99",
          timestampMs: BigInt(Date.now()),
          signal: StreamSignalKind.K8S_RESOURCE,
          severity: StreamSeverity.WARNING,
          entity: new StreamEntity({
            cluster: "prod-eu",
            namespace: "commerce",
            application: "checkout-api",
            kind: "Certificate",
            apiVersion: "cert-manager.io/v1",
            name: "checkout-edge-tls",
          }),
          summary: "Certificate commerce/checkout-edge-tls: ACME challenge pending",
        }),
      ]
      hs.payload.value.recordingTriggers = [
        ...hs.payload.value.recordingTriggers,
        new RecordingTriggerRule({
          id: "trig-cert-watch",
          name: "Certificate renewal failure",
          expression: 'kind == "Certificate" && api_version == "cert-manager.io/v1" && severity_level >= 2',
          enabled: true,
          severity: StreamSeverity.WARNING,
          hitCount: 2n,
        }),
      ]
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(hs)
    })

    await user.click(screen.getByRole("button", { name: "Filters" }))
    const kindSelect = await screen.findByLabelText("Kind of resource")
    // Focusing loads discovered CRD schema directory so options include apiVersion disambiguation
    fireEvent.focus(kindSelect)
    await waitFor(() =>
      expect(within(kindSelect).getByRole("option", { name: "Certificate (cert-manager.io/v1)" })).toBeInTheDocument(),
    )

    await user.selectOptions(kindSelect, "Certificate@cert-manager.io/v1")

    // Filtered live stream shows only the Certificate record and forwards kinds + api_version to WatchStream
    expect(await screen.findByText(/Certificate commerce\/checkout-edge-tls: ACME challenge pending/)).toBeInTheDocument()
    expect(screen.queryByText(/OOMKilled: container checkout exceeded 512Mi limit/)).not.toBeInTheDocument()

    await waitFor(() => {
      const lastReq = watchRequests.at(-1)
      expect(lastReq?.filter?.kinds).toEqual(["Certificate"])
      expect(lastReq?.filter?.search).toContain("api_version:cert-manager.io/v1")
    })

    // Click "Watch CRD" -> jumps to Recorder & triggers pre-filled for Certificate@cert-manager.io/v1
    const watchBtn = screen.getByRole("button", { name: "Record when this kind has trouble" })
    await user.click(watchBtn)

    const triggerBoard = await screen.findByRole("region", { name: "Recorded when" })
    expect(within(triggerBoard).getByText(/watches Certificate \(cert-manager\.io\/v1\)/)).toBeInTheDocument()
    const editor = screen.getByRole("form", { name: "Recording rule" })
    expect(within(editor).getByLabelText("Name")).toHaveValue("Watch Certificate (cert-manager.io/v1)")
    await waitFor(() =>
      expect(within(editor).getByLabelText("The rule in CEL")).toHaveValue(
        'kind == "Certificate" && api_version == "cert-manager.io/v1" && severity_level >= 2',
      ),
    )
  })

  it("applies, saves, promotes, and deletes reusable saved stream queries", async () => {
    const user = userEvent.setup()

    const seededView = new SavedStreamQuery({
      id: "cert-manager-crds",
      name: "Cert-Manager CRDs",
      description: "Watch cert-manager.io/v1 Certificate CRDs across clusters",
      tags: ["crd", "tls"],
      pinned: true,
      watchBackground: true,
      hotWindowSeconds: 900,
      useCount: 4n,
      filter: new StreamFilter({
        kinds: ["Certificate"],
        apiVersions: ["cert-manager.io/v1"],
        minSeverity: StreamSeverity.WARNING,
      }),
    })

    const upsertSavedQuery = vi.fn().mockImplementation(async (req) => {
      const q = req.query
      return new UpsertSavedQueryResponse({
        query: new SavedStreamQuery({
          id: q?.id || "checkout-errors",
          name: q?.name || "",
          description: q?.description || "",
          tags: q?.tags ?? [],
          pinned: Boolean(q?.pinned),
          watchBackground: Boolean(q?.watchBackground),
          hotWindowSeconds: q?.hotWindowSeconds ?? 300,
          filter: q?.filter,
        }),
      })
    })
    const deleteSavedQuery = vi.fn().mockResolvedValue(new DeleteSavedQueryResponse({ deleted: true }))
    const setStreamFocus = vi.fn().mockResolvedValue(new SetStreamFocusResponse())

    client = {
      ...client,
      setStreamFocus,
      upsertSavedQuery,
      deleteSavedQuery,
    }

    const hs = makeFixtureHandshake()
    if (hs.payload.case === "handshake") {
      hs.payload.value.savedQueries = [seededView]
      hs.payload.value.snapshotRecords = [
        ...hs.payload.value.snapshotRecords,
        new StreamRecord({
          sequence: 90n,
          id: "rec-cert-saved-1",
          timestampMs: BigInt(Date.now()),
          signal: StreamSignalKind.K8S_RESOURCE,
          severity: StreamSeverity.WARNING,
          entity: new StreamEntity({
            cluster: "prod-eu",
            namespace: "commerce",
            application: "checkout-api",
            kind: "Certificate",
            apiVersion: "cert-manager.io/v1",
            name: "checkout-edge-tls",
          }),
          summary: "Certificate commerce/checkout-edge-tls renewal pending",
        }),
      ]
    }

    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(hs)
    })

    // 1. Pinned saved view renders in the Views bar and applies CRD + severity filters on click
    const viewsBar = screen.getByRole("region", { name: "Saved searches" })
    const certViewBtn = within(viewsBar).getByRole("button", { name: "Cert-Manager CRDs" })
    await user.click(certViewBtn)

    expect(await screen.findByText(/Certificate commerce\/checkout-edge-tls renewal pending/)).toBeInTheDocument()
    expect(screen.queryByText(/OOMKilled: container checkout exceeded 512Mi limit/)).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Filters 2" }))
    expect(screen.getByLabelText("Severity")).toHaveValue(String(StreamSeverity.WARNING))
    expect(window.location.search).toContain("view=cert-manager-crds")

    // 2. Open "Saved views" library, copy MCP & CLI tail snippets, and delete saved query cleanly
    await user.click(within(viewsBar).getByRole("button", { name: "About Cert-Manager CRDs" }))
    expect(within(viewsBar).getByText("cert-manager-crds")).toBeInTheDocument()
    expect(within(viewsBar).getByText("Its custom kinds are watched all the time")).toBeInTheDocument()

    await user.click(within(viewsBar).getByRole("button", { name: "Copy for an agent" }))
    expect(await within(viewsBar).findByText("Copied")).toBeInTheDocument()

    await user.click(within(viewsBar).getByRole("button", { name: "Copy the command" }))
    await waitFor(() => expect(within(viewsBar).queryByRole("button", { name: "Copy the command" })).not.toBeInTheDocument())

    await user.click(within(viewsBar).getByRole("button", { name: "Delete Cert-Manager CRDs" }))
    await waitFor(() => expect(deleteSavedQuery).toHaveBeenCalledWith({ queryId: "cert-manager-crds" }))
    await waitFor(() => expect(window.location.search).not.toContain("view=cert-manager-crds"))

    // 3. Save a new reusable filter view from the toolbar
    await user.click(screen.getByRole("button", { name: "Save this search" }))
    const form = screen.getByRole("form", { name: "Save this search" })
    await user.clear(within(form).getByLabelText("Name"))
    await user.type(within(form).getByLabelText("Name"), "Checkout Errors")
    await user.clear(within(form).getByLabelText("Tags, with commas between"))
    await user.type(within(form).getByLabelText("Tags, with commas between"), "canary, commerce")
    await user.click(within(form).getByRole("button", { name: "Save" }))

    await waitFor(() =>
      expect(upsertSavedQuery).toHaveBeenCalledWith(
        expect.objectContaining({
          query: expect.objectContaining({
            name: "Checkout Errors",
            tags: ["canary", "commerce"],
            pinned: true,
          }),
        }),
      ),
    )
    expect(await within(viewsBar).findByRole("button", { name: "Checkout Errors" })).toBeInTheDocument()
  })

  it("keeps the open view in the address and follows Back", async () => {
    const user = userEvent.setup()
    window.history.replaceState(null, "", "/dashboard/stream/")
    render(<StreamView client={client} />)
    await act(async () => {
      pushable.push(makeFixtureHandshake())
    })

    await user.click(screen.getByRole("button", { name: "Recordings" }))
    expect(screen.getByRole("heading", { level: 1, name: "Recordings" })).toBeInTheDocument()
    expect(window.location.search).toBe("?tab=recorder")

    await act(async () => {
      window.history.replaceState(null, "", "/dashboard/stream/")
      window.dispatchEvent(new PopStateEvent("popstate"))
    })
    expect(screen.getByRole("heading", { level: 1, name: "Stream" })).toBeInTheDocument()
  })
})
