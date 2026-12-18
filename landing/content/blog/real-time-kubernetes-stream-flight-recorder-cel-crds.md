# Paprika Stream: Activity-Driven Multi-Cluster Streaming, Black-Box Flight Recorder & Live CRD Triggers

When a canary rollout starts failing across clusters, the evidence you need most disappears first. Evicted pods lose their last stderr lines, transient Kubernetes Events age out of etcd, custom resources like `Certificate` or `Rollout` flip states between polls, and engineers burn the opening ten minutes of an incident running ad-hoc `kubectl` loops across three contexts while correlating alerts, traces, and logs by hand.

Trying to solve this by naively watching every resource and streaming every log line from 100 clusters fails just as fast: dynamic JSON informers saturate API servers, unbounded buffers blow past control-plane memory budgets, and raw JSON streams freeze the browser tab the moment an incident spikes.

**Paprika Stream** (shipping in `v1.1.0`) takes a different approach: an **activity-driven Go streaming engine** (`internal/stream`) that watches built-in Kubernetes types over native protobuf, attaches CustomResourceDefinitions on demand through lightweight metadata watches, freezes pre- and post-incident evidence into a **Black-Box Flight Recorder** triggered by compiled **CEL rules** over live OpenAPI v3 schemas, guards progressive rollouts in real time, and renders in the browser at 60fps through a **Web Worker + native gzip + fixed-DOM slot pool**.

<Focus eyebrow="Architecture & local lab" badge="v1.1.0 · internal/stream" title="Read the architecture specification or run it locally" href="../../../docs/architecture/stream-engine.md" cta="Read Stream Engine Spec">
Explore the complete Go stream engine specification—or run <code>task dev:local</code> on your laptop to test multi-cluster CRD streaming, live CEL triggers, Flight Recorder capsules, and Rollout Guardian against a synthetic fleet.
</Focus>

## Seeing a multi-cluster incident unfold in one stream

Before diving into the internals, here is what operators see in the `/dashboard/stream` console (captured live against Paprika's synthetic multi-cluster `local-dev` stack). One live feed unifies Kubernetes Events, protobuf resource updates, CRD status changes, targeted pod logs, Prometheus metrics, Tempo traces, Insights alerts, and rollout step verdicts—while the right-hand rail correlates multi-signal anomalies with causality hints and direct drilldowns to **App health & metrics**, **Resources & logs**, **Dashboards**, **Alerts**, **Events**, and **Rollouts**.

<Figure title="Paprika Stream · Live Multi-Cluster Feed & Correlated Anomalies" badge="Live Console · Synthetic Multi-Cluster Fleet" caption="Fleet Contagion strip tracking incident spread across clusters, Query Horizon DSL quick filters (wire:proto, wire:crd-meta, wire:crd-full), grouped Cluster CRDs & built-ins selector (92 discovered kinds), and multi-signal anomaly correlation with causality and one-click drilldowns.">

![Paprika Stream console showing a live multi-cluster event and log stream on the left, a Fleet Contagion banner at the top, Query Horizon DSL filter controls with 92 discovered CRDs and kinds, and Surfaced Anomalies on the right linking a 7-signal checkout-api incident directly to rollout revision v2.15.0-rc2](../../../docs/images/stream-live-feed.png)

</Figure>

## Two-tier Kubernetes protobuf + activity-gated CRD streaming

Most multi-cluster Kubernetes streamers hit a wall around 15–30 clusters because they treat every CustomResourceDefinition like a core built-in resource, pulling full unstructured JSON manifests across the wire on every status heartbeat.

Paprika splits Kubernetes ingestion in [`internal/stream/k8s_streamer.go`](../../../internal/stream/k8s_streamer.go) into three explicit tiers over one shared per-cluster HTTP/2 transport:

<Steps>
<Step title="Tier 1: Always-on Kubernetes protobuf for core built-ins">
Core resources (`Pod`, `Event`, `Deployment`, `ReplicaSet`, `Node`, `Service`, `Ingress`) run standard `client-go` SharedInformers negotiated with `application/vnd.kubernetes.protobuf` and Kubernetes 1.37 WatchList bookmarks (`sendInitialEvents=true`), avoiding JSON deserialization overhead on the highest-churn objects.
</Step>
<Step title="Tier 1.5: On-demand PartialObjectMetadata watches for CRDs">
Custom resources—whether `Certificate`, `HTTPRoute`, `ScaledObject`, `ExternalSecret`, CloudNativePG `Cluster`, or Paprika's own `Application` and `Rollout`—never run full JSON list/watches by default. Instead, `K8sStreamer` attaches lightweight protobuf `PartialObjectMetadata` watches **only when demanded** by an active Query Horizon subscription (`crd:`, `api_version:`, `group:`) or a cluster-scoped CEL recording trigger.
</Step>
<Step title="Tier 2: Activity-gated full-object promotion through a coalescing LRU pool">
When `AttentionTracker` marks an entity `HOT` (due to an anomaly, active rollout, pod restarts, or matching CEL trigger), a bounded 24-worker coalescing pool fetches the full CRD JSON on demand through `singleflight` deduplication and caches it in a 16-shard, 4,096-entry [`ShardedLRU`](../../../internal/stream/lru.go). Informer callbacks never block on HTTP calls.
</Step>
</Steps>

<Figure title="Two-Tier Protobuf & Activity-Gated CRD Architecture" badge="Architecture · internal/stream" caption="Core built-ins stream over Kubernetes protobuf while CRDs stay on lightweight PartialObjectMetadata watches until AttentionTracker, a live Query Horizon filter, or a cluster-scoped CEL trigger promotes hot objects through the 24-worker coalescing LRU pool.">

![Architecture diagram of Paprika Stream showing 100 Kubernetes clusters over shared HTTP/2 sending core protobuf informers and on-demand PartialObjectMetadata CRD watches into the Attention Tracker, 24-worker coalescing LRU promotion pool, Bounded Query Horizon, CEL Triggers, Flight Recorder, Rollout Guardian, and gzip ConnectRPC and MCP surfaces](../../../docs/images/stream-architecture-two-tier.svg)

</Figure>

### What 100 clusters × 10 CRDs profiling actually revealed

To validate real `client-go` informer mechanics rather than synthetic channel loops, we built an authentic in-process HTTP/2 TLS multi-cluster Kubernetes API emulator ([`k8s_emulator_test.go`](../../../internal/stream/k8s_emulator_test.go), [`scale_100clusters_test.go`](../../../internal/stream/scale_100clusters_test.go)) serving 100 independent clusters and 10 production CRDs—including an intentional `Kind` collision between CloudNativePG `Cluster` (`postgresql.cnpg.io/v1`) and Paprika `Cluster` (`clusters.paprika.io/v1`)—totalling **1,700 real `client-go` SharedInformers**.

Running `pprof` CPU, heap allocation, and mutex contention profiles against the 100-cluster rig surfaced real production bottlenecks—and even uncovered a subtle real-Kubernetes quirk where `PartialObjectMetadata` wire frames stamp `TypeMeta.Kind = "PartialObjectMetadata"` and `APIVersion = "meta.k8s.io/v1"` instead of the underlying CRD's GVK (resolved cleanly via `SchemaCatalog.KindForGVR`). Eliminating O(N²) attach scans, sharing per-cluster HTTP/2 transports, sharding the change ledger across 16 ring shards, normalizing records outside the Horizon mutex, and caching per-cluster GVR discovery produced the following measured improvements on the in-process emulator:

| 100-Cluster × 10-CRD Benchmark Metric (1,700 Informers) | Baseline | Optimized (`v1.1.0`) | Improvement |
| --- | --- | --- | --- |
| Attach 100 clusters | `10,336 ms` | **`60–106 ms`** | **97–172× faster** |
| All 1,700 HTTP/2 watches connected | `10,336 ms` | **`160–206 ms`** | **50–65× faster** |
| Total startup + burst wall time | `10.64 s` | **`0.33–0.39 s`** | **27–32× faster** |
| Dynamic CRD JSON bytes transferred | `105.3 MiB` | **`313.9 KiB`** | **335× smaller** |
| `pprof` CPU samples | `37.68 s` | **`1.67 s`** | **22.6× less CPU** |
| `pprof` total `alloc_space` | `6,175.7 MB` | **`323.0 MB`** | **19.1× fewer allocs** |

## Activity Focus, Query Horizon DSL & bounded memory

Instead of treating every namespace equally, Paprika maintains a continuously decaying **Attention Score (0–100)** per workload in [`internal/stream/attention.go`](../../../internal/stream/attention.go) paired with a memory-aware [`Governor`](../../../internal/stream/governor.go) and bounded [`Horizon`](../../../internal/stream/horizon.go) ring (default `Hot 5m · Warm 30m` window, `32 MiB` memory ceiling).

- **Dynamic pod log tailing:** `PodLogTailer` only attaches streaming pod logs to entities that cross into `HOT` attention (or are pinned by an operator), automatically detaching tails when workloads cool down.
- **Adaptive shedding under pressure:** When fleet bursts push heap or horizon occupancy past pressure thresholds, the governor sheds low-severity cold noise first while preserving critical anomalies, active rollout entities, and CEL-watched CRDs.
- **Structured Query Horizon DSL:** Operators and agents slice the fleet with zero-allocation compiled filters—including full CRD group and version disambiguation:

```text
crd:Certificate@cert-manager.io/v1 severity>=warn -ns:kube-system
group:gateway.networking.k8s.io cluster:prod-eu-west wire:crd-full
api_version:postgresql.cnpg.io/v1 kind:Cluster severity>=error
```

Selecting any CRD from the console's grouped **Cluster CRDs / Kubernetes built-ins** dropdown automatically forwards `Kind@apiVersion` to the server's `SubscriptionManager`, which resolves the exact GVR on the matching cluster(s) and attaches a `PartialObjectMetadata` watch on demand without touching unrelated clusters.

<Figure title="Activity Focus & Bounded Query Horizon Telemetry" badge="Live Console · Focus & Horizon Tab" caption="Live dynamic attention scores (HOT entities with active log tails and promoted crd-full state) beside real-time bounded horizon memory pressure, watcher counts (proto, crd-meta, crd-full, log tails), LRU hit rate, heap, disk, and GC telemetry.">

![Paprika Stream Focus and Horizon view showing five HOT dynamic attention targets scored 95 to 100 with active log tails and crd-full promotion on the left, and bounded horizon telemetry showing 1.79 MiB of 32 MiB budget, watcher counts, 75 percent LRU cache hit rate, heap, disk, and goroutine counts on the right](../../../docs/images/stream-focus-horizon.png)

</Figure>

## Black-Box Flight Recorder & CEL CRD triggers

Streaming telemetry in real time helps while you are staring at the screen—but most serious incidents happen at 3 a.m. or finish crashing before anyone opens a terminal. That is why Paprika pairs the stream engine with a **Black-Box Flight Recorder** ([`flight_recorder.go`](../../../internal/stream/flight_recorder.go), [`persistent_lru.go`](../../../internal/stream/persistent_lru.go)) and a **CEL Recording Trigger** engine ([`trigger_rules.go`](../../../internal/stream/trigger_rules.go), [`trigger_fastpath.go`](../../../internal/stream/trigger_fastpath.go)).

<Figure title="Black-Box Flight Recorder & Two-Stage CEL Capture Window" badge="Mechanism · Pre/Post Forensic Capture" caption="When a CEL trigger or anomaly fires at T0, the recorder retroactively copies the pre-incident horizon window, attaches post-incident pod logs and K8s YAML snapshots, compresses the bundle with gzip (~9.3x), and stores it in a pin-aware persistent disk LRU.">

![Timeline diagram of the Paprika Black-Box Flight Recorder illustrating a pre-window ring buffer from T0 minus 120 seconds to T0, a two-stage O(1) fast-path and compiled CEL trigger gate at T0, post-window canary log tailing and K8s YAML enrichment up to T0 plus 60 seconds, and sealed gzip capsule storage in a bounded pin-aware persistent disk LRU](../../../docs/images/stream-flight-recorder-timeline.svg)

</Figure>

Every trigger rule executes in two stages so complex CRD expressions never slow down the ingest hot path:

1. **Zero-allocation fast-path index (`trigger_fastpath.go`):** Rejects 99%+ of incoming records in `O(1)` using pre-extracted `Signal`, `Kind`, `APIVersion`, `Cluster`, `Namespace`, and minimum `Severity` keys.
2. **Compiled CEL AST evaluation:** Only candidate records invoke the compiled `cel-go` program, supporting deep nested CRD fields (`status.conditions.exists(c, c.type == "Ready" && c.status == "False")`), annotations, trace spans, metric thresholds, and log substring predicates.

### Live Kubernetes OpenAPI v3 CRD discovery & 1-click "Watch CRD"

Writing CEL expressions blind against custom resources is painful when every operator invents its own `spec` and `status` schema. Paprika's [`SchemaCatalog`](../../../internal/stream/schema_catalog.go) discovers live API groups, built-in types, and CustomResourceDefinitions directly from each attached cluster's Kubernetes Discovery and OpenAPI v3 endpoints (`schema_discovery_k8s.go`)—exposing field paths, value types, and array-of-object helpers inside both the **Visual builder** and **CEL code + autocomplete** editor.

Even better: filtering the live stream to any CRD—such as `Certificate (cert-manager.io/v1)`—reveals a 1-click **Watch CRD** action that opens the rule builder pre-scoped to that CRD, lets you dry-run the CEL expression against the live horizon buffer in sub-millisecond time (`0.07 ms` across 1,000 buffered records below), and immediately attaches lightweight cluster-scoped CRD watchers when saved.

<Figure title="CEL Recording Trigger Builder with Live Kubernetes OpenAPI v3 Schema & Dry-Run" badge="Live Console · 27 CRDs · 64 Built-ins Discovered" caption="Discovering 19 OpenAPI v3 fields directly from cert-manager.io/v1 Certificate across prod-eu-west and staging-apac, validating the CEL rule and matching 14 of 1,000 live buffered records in 0.07 ms before saving.">

![Paprika Stream CEL Recording Trigger editor showing Certificate (cert-manager.io/v1) selected with 19 discovered K8s OpenAPI v3 schema fields, the CEL expression kind == Certificate && api_version == cert-manager.io/v1 && severity_level >= 2, and live dry-run results matching 14 of 1000 buffered records in 0.07 milliseconds](../../../docs/images/stream-cel-crd-builder.png)

</Figure>

Once saved, active CRD triggers display a **`watching Certificate (cert-manager.io/v1)`** badge proving the informer is wired on target clusters, and every firing writes a compressed forensic capsule into the bounded disk-gzip LRU (`PAPRIKA_STREAM_CAPTURE_DIR`, `PAPRIKA_STREAM_CAPTURE_MAX_MB`, `PAPRIKA_STREAM_CAPTURE_MAX_CAPSULES`). Operators can **Keep** (pin) high-value capsules so automatic LRU eviction only reclaims older unpinned captures when the byte or capsule cap is reached.

<Figure title="Saved CRD Triggers & Persistent Disk-Gzip LRU Incident Capsules" badge="Live Console · Flight Recorder" caption="Active CEL rules (showing the watching Certificate badge) right above the persistent disk-gzip LRU panel (9.3x compression ratio, active CAPTURING and SEALED capsules with pre/post counts, ranked root-cause suspects, Keep pinning, and Inspect forensic drawer).">

![Paprika Stream Recorder and Triggers tab showing active CEL rules including Certificate CRD degraded or failed with a watching Certificate (cert-manager.io/v1) badge above the Incident Capsules persistent disk gzip LRU list showing 9.3x compression, capturing and sealed capsules, pre and post record counts, suspect ranking, Keep pin buttons, and Inspect controls](../../../docs/images/stream-flight-recorder-capsule.png)

</Figure>

## Streaming Rollout Guardian, Fleet Contagion Radar & Wave Circuit-Breakers

Traditional canary analysis polls Prometheus every 30–60 seconds and only sees the metrics you remembered to query beforehand. Paprika's **Streaming Rollout Guardian** ([`rollout_guardian.go`](../../../internal/stream/rollout_guardian.go)) evaluates live canary pods directly against their stable baseline continuously inside the stream engine and feeds real-time safety verdicts into `internal/controller/rollouts/rollout_controller.go`:

- **Novel canary-only error templates:** Fingerprints streaming error logs to detect brand-new failure signatures appearing only in canary pods (`3 novel templates: 232 canary errors vs 0 stable`).
- **Kubernetes & probe deltas:** Flags container crashes, OOMKills, and probe failures isolated to canary ReplicaSets.
- **Trace latency & metric Z-score differentials:** Highlights canary tail latency spikes (`640ms vs 82ms — 7.8×`) and statistical metric deviations (`2.5σ vs 4.5σ`) in one unified guard score (`0/100`).
- **Fleet Contagion Radar & Wave Circuit-Breakers ([`contagion.go`](../../../internal/stream/contagion.go), [`wave_breaker.go`](../../../internal/stream/wave_breaker.go)):** When the same failure signature spreads across multiple clusters (`local-k8s → prod-eu-west` at `1.4 clusters/min`), Paprika automatically trips a Wave Circuit-Breaker to **shield untouched healthy clusters** (`staging-apac`), attaches the corresponding Flight Recorder capsule, and keeps an explicit **Override & resume** control for human operators.

<Figure title="Streaming Rollout Guardian & Multi-Cluster Wave Circuit-Breakers" badge="Live Console · Rollout Guard Tab" caption="Two tripped Fleet Wave Circuit-Breakers halting cross-cluster promotion to shield staging-apac, alongside an AUTO-ROLLBACK verdict on commerce/checkout-api v2.15.0-rc2 driven by novel canary error templates, probe failures, and 7.8x trace latency regression.">

![Paprika Stream Rollout Guardian view showing two tripped Wave Circuit-Breakers halting promotion across local-k8s and prod-eu-west to shield staging-apac, and an AUTO-ROLLBACK card for commerce/checkout-api v2.15.0-rc2 with guard score 0 out of 100, novel canary logs, K8s probe failures, 640ms vs 82ms trace latency, and metric Z-scores](../../../docs/images/stream-rollout-guardian.png)

</Figure>

## Zero-jank 60fps browser streaming: Web Worker + native gzip + fixed-DOM slot pool

A fast Go backend means little if opening the Stream tab during an incident locks up the browser's main thread. Rather than streaming uncompressed JSON directly into React state, Paprika splits browser ingestion across three layers ([`stream-feed.worker.ts`](../../../ui/src/app/dashboard/stream/stream-feed.worker.ts), [`connect-gzip-stream.ts`](../../../ui/src/app/dashboard/stream/connect-gzip-stream.ts), [`virtual-stream-list.tsx`](../../../ui/src/app/dashboard/stream/virtual-stream-list.tsx)):

<Figure title="Browser Streaming Acceleration Pipeline" badge="Verified Chromium Profile · 60fps" caption="Comparing naive main-thread JSON streaming against Paprika's ConnectRPC gzip framing, off-thread Web Worker with C++ DecompressionStream('gzip') and 10,000-record ring buffer, and RecyclerView-style slot-pooled fixed-DOM virtualizer.">

![Comparison diagram contrasting naive main-thread JSON streaming with dropped frames against Paprika Stream's accelerated pipeline: ConnectRPC gzip (42.4 KB wire, 39.4x smaller), dedicated Web Worker running native C++ DecompressionStream gzip and a 10,000-record off-thread ring buffer, viewport-only postMessage of ~22 rows, and a slot-pooled fixed-DOM virtualizer verified at 9.2 ms p95 frame time and 8.80 MB post-GC JS heap](../../../docs/images/stream-browser-pipeline.svg)

</Figure>

In our Chromium performance harness against real gzip-compressed ConnectRPC streams (`connect.WithCompressMinBytes(512)`):

- **Wire payload dropped 39.4×:** `1,672.2 KB` uncompressed JSON baseline down to **`42.4 KB`** gzipped binary protobuf.
- **Zero main-thread parse/filter jank:** Native C++ `DecompressionStream("gzip")`, protobuf decoding, the 10,000-record ring buffer, and client-side Query Horizon DSL filtering all run inside the Web Worker. Off-tab visibility gating drops worker-to-DOM record `postMessage` traffic to zero while viewing other tabs.
- **Fixed DOM ceiling:** `VirtualStreamRecordList` recycles a RecyclerView-style free list of mounted row slots—capping DOM rows at **`<= 22`**, holding scroll and burst **p95 frame time at `9.2 ms`** (0 dropped frames), and keeping post-GC JS heap at **`8.80 MB`**.

## Full parity for AI agents over Fleet MCP

Because Paprika is built for human operators and AI agents to share the same contracts, every Stream, CRD schema discovery, and CEL trigger workflow is also exposed on the authenticated Fleet `/mcp` endpoint ([`internal/api/mcp/tools_stream.go`](../../../internal/api/mcp/tools_stream.go)):

<Columns cols="2">
<Column title="Read & discovery tools (paprika:fleet)">
- `query_stream` — Filter the live horizon with `query`, `clusters`, `namespaces`, `kinds`, `api_version`, `group`, `crd`, `signals`, and `min_severity`.
- `stream_horizon_status` — Inspect watcher counts, governor pressure, hot targets, and Flight Recorder disk budget.
- `get_trigger_schema` — Discover live Kubernetes built-in and CRD OpenAPI v3 fields per cluster.
- `list_recording_triggers` & `test_recording_trigger` — Inspect active rules and dry-run CEL expressions against the live horizon without mutating state.
</Column>
<Column title="Rule management tools (write-gated)">
- `upsert_recording_trigger` — Create or update CEL recording triggers (automatically attaching cluster-scoped CRD watches on matching clusters).
- `delete_recording_trigger` — Remove a trigger rule cleanly.

All calls obey caller-delegated OAuth + Kubernetes RBAC—never a shared admin bypass.
</Column>
</Columns>

```json
{
  "tool": "query_stream",
  "arguments": {
    "crd": "Certificate@cert-manager.io/v1",
    "signals": ["k8s_resource"],
    "min_severity": "warn",
    "limit": 20
  }
}
```

<Note title="What real-time streaming and Flight Recorder capsules cannot replace">
Paprika Stream's bounded horizon and persistent disk-gzip LRU capsules are built to capture high-signal pre-/post-incident forensic evidence without OOMing your control plane—they are **not** a substitute for long-term compliance log archives or multi-month metric retention. Similarly, a passing Rollout Guardian score verifies observed stream differentials rather than business-logic correctness or Git desired-state parity. Finally, the console captures above were recorded against Paprika's real UI and Go stream engine running on a local synthetic multi-cluster fleet (`task dev:local`), and the 100-cluster informer benchmarks were measured on an in-process HTTP/2 TLS Kubernetes emulator without WAN packet loss.
</Note>

## Where to go next

Ready to inspect the implementation or try it against your own clusters? Start with the architecture specification, explore how Stream fits into Paprika's broader AI-first control plane, or review our practical rollout debugging guide:

<CardGrid cols="3">
<Card eyebrow="Architecture · Source" title="Stream Engine specification" href="../../../docs/architecture/stream-engine.md" cta="Read specification">
Deep dive into informer lifecycle, sharded LRU internals, governor pressure states, and OTel metrics.
</Card>
<Card eyebrow="Blog · Architecture" title="AI-first orchestration & dashboards" href="ai-first-dashboarding-and-infrastructure-orchestration.md" cta="Read article">
How Paprika separates `/mcp` and `/observe/mcp` with caller-delegated RBAC and closed-loop verification.
</Card>
<Card eyebrow="Blog · Operations" title="Debugging stuck Kubernetes rollouts" href="debugging-stuck-kubernetes-rollouts.md" cta="Read article">
A systematic five-step diagnostic checklist across scheduling, image pulls, crashes, and PDB deadlocks.
</Card>
</CardGrid>
