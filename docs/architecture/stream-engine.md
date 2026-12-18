# Paprika Stream Engine Architecture & Performance Analysis

Paprika Stream (`internal/stream`) is an embedded, activity-driven real-time streaming library that unifies Kubernetes events and resources, pod logs, metrics, traces, rollouts, and alerts into a strictly bounded in-memory Query Horizon with inline anomaly detection, cross-signal correlation, and resumable ConnectRPC delivery (`paprika.stream.v1.StreamService`).

For Go package usage, file map, and quick-start snippets, see [`internal/stream/README.md`](../../internal/stream/README.md).

---

## 1. Design Goals & Invariants

1. **Strictly bounded memory under burst traffic**: `Horizon` enforces dual hard caps (`MaxBytes`, default `32 MiB`, and `MaxRecords`, default `8,192`) with adaptive Hot/Warm windows, low-severity coalescing, and deterministic cold eviction.
2. **Activity-driven streaming budgets**: Instead of blindly tailing every pod or watching full JSON bodies for every CRD across a fleet, an `AttentionController` tracks exponential-decay signal velocity and allocates bounded `MaxLogTails` and `MaxCRDFullPromotions` slots only to Hot, Pinned, or actively subscribed entities.
3. **Optimal Kubernetes wire protocol**:
   - Built-in core/apps/batch/networking informers negotiate `application/vnd.kubernetes.protobuf` in both directions with chunked `LIST` pagination (`Limit=500`) and aggressive in-place informer object trimming.
   - CustomResourceDefinitions use a two-tier strategy: lightweight protobuf `meta.k8s.io/v1` `PartialObjectMetadata` watches (Tier 1) promoted to targeted full JSON `GET`s (Tier 2) only when an entity is Hot/Pinned or changes `metadata.generation`, protected by a TTL `ShardedLRU` cache and `singleflight.Group`.
4. **Lock-free read & fan-out hot paths**: Subscriber delivery, K8s informer ingress filtering (`ShouldAdmitK8sEvent`), cold-cluster attention checks (`IsHotOrPinned`), telemetry cadence lookups, and facet reads execute without global mutexes via `sync.Map`, copy-on-write `atomic.Pointer`, and cache-line padded sharded structures.
5. **First-class observability with zero STW overhead**: All 20 `paprika.stream.*` metrics are exported via the OpenTelemetry SDK Prometheus bridge alongside OTel spans and zero-STW `runtime/metrics` heap/CPU/GC/goroutine profiling.
6. **Multi-cluster fleet resilience (30+ clusters × 100+ namespaces)**: An `AdmissionGovernor` enforces pressure-aware severity shedding, 64-shard per-`(cluster, namespace)` fair-share token buckets, and ingress duplicate coalescing with periodic rollup counts, while a single debounced fleet promotion loop replaces per-cluster thundering herds.
7. **Always-on Black-Box Flight Recorder & Persistent Disk LRU**: Critical/Error anomalies, top-level `Application`/`Rollout`/`Release` failures, cross-cluster contagions, or operator/MCP triggers automatically freeze pre-trigger Horizon history (`-90s`), capture lossless post-trigger evidence (`+120s`) with refcounted `FocusHot` elevation and live K8s Pod/Node snapshots, attribute ranked Suspect Changes ("What Changed?"), and persist gzip-compressed capsules into a crash-safe persistent disk LRU that continuously evicts to stay strictly within `MaxDiskBytes`, `MaxCapsules`, and `MaxAge`.
8. **Closed-Loop Streaming Rollout Guardian & Multi-Cluster Wave Circuit-Breakers**: Active canary/blue-green rollouts are auto-pinned as `FocusHot` and scored live across 4 differential Canary-vs-Stable signals (novel canary-only log templates, K8s/probe/OOM failures, trace latency/error delta, metric z-score spikes). `Hold`/`Rollback` verdicts directly pause or abort `RolloutReconciler`, auto-capture Flight Recorder capsules, and trip fleet `WaveBreaker`s that gate `ApplicationReconciler.verifyPromotionGates` to shield remaining healthy clusters until explicitly cleared with an auditable operator override.
9. **Leak-proof memory, goroutine & disk invariants**: Verified under `-race` soak tests (`internal/stream/leak_soak_test.go`) with bounded TTL `ShardedLRU`s across every cache, proactive idle `PurgeExpiredCaches()`, pooled gzip writers/readers/buffers (`-94% B/op`), refcounted pin accounting, and zero goroutine or disk-file leaks across full lifecycle teardowns.

---

## 2. System Architecture

```mermaid
flowchart LR
    subgraph Sources["Fleet Signal Sources"]
        K8sBuiltin["K8s Built-in Informers\n(Protobuf + Trimming + Limit=500)"]
        K8sCRDT1["CRD Metadata Informers\n(Tier-1 PartialObjectMetadata Protobuf)"]
        K8sCRDT2["CRD Full JSON GET\n(Tier-2 ShardedLRU + singleflight)"]
        LogTail["Dynamic PodLogTailer\n(Hot/Pinned Pods, sync.Pool)"]
        Poller["Adaptive TelemetryPoller\n(PromQL / Tempo / Alerts)"]
    end

    subgraph Core["internal/stream Engine"]
        Ingress["ShouldAdmitK8sEvent / Signal\n(Lock-Free Ingress + Governor Peek)"]
        Governor["AdmissionGovernor\n(64-Shard Fair-Share + Pressure + Dedup)"]
        Detector["Online Detector & Correlator\n(Stateless Pre-Eval + O(1) Active Counts)"]
        Horizon["Bounded Query Horizon\n(Hot/Warm/Cold + Compaction + Iter)"]
        Attention["Attention Controller\n(Half-Life + Probation LRU + Capture Pins)"]
        Subs["SubscriptionManager\n(sync.Map + atomic.Pointer Fan-Out)"]
        QCache["Query Cache\n(ShardedLRU[queryCacheKey])"]
        Contagion["Fleet Contagion Radar\n(Cross-Cluster Spread Velocity)"]
        Recorder["Black-Box Flight Recorder\n(Change Ledger + Causal Chain)"]
        DiskLRU["Persistent Disk LRU Store\n(Atomic .cap.gz + Pooled Gzip)"]
        Guardian["Streaming Rollout Guardian\n(4-Signal Canary vs Stable Judge)"]
        Breakers["Wave Circuit-Breakers\n(Multi-Cluster Promotion Gate)"]
    end

    subgraph Controllers["Closed-Loop K8s Controllers"]
        RolloutCtrl["RolloutReconciler\n(Pause / Auto-Abort Seam)"]
        PromoCtrl["ApplicationReconciler\n(verifyPromotionGates Seam)"]
    end

    subgraph Surface["API, MCP, UI & Telemetry"]
        RPC["ConnectRPC StreamService\n(11 RPCs: Watch / Capsules / Guardian)"]
        MCP["MCP Tools\n(5 tools: capsules, guardian, breaker)"]
        OTel["OTel Metrics & Tracing\n(20 metrics + runtime/metrics)"]
        UI["Operations Console\n(/dashboard/stream/ + Boards 01-05)"]
    end

    K8sBuiltin --> Ingress
    Ingress --> Governor
    K8sCRDT1 -->|"Hot or Gen Changed"| K8sCRDT2
    K8sCRDT1 --> Governor
    K8sCRDT2 --> Governor
    LogTail --> Governor
    Poller --> Governor
    Governor -->|"Admitted / Rollup"| Detector

    Detector -->|"Record + Derived Anomaly"| Horizon
    Detector -->|"AnomalyEvent"| Contagion
    Contagion -->|"Early Spread"| Recorder
    Detector -->|"Error/Critical Anomaly"| Recorder
    K8sCRDT2 -->|"App/Rollout Failure + Pod/Node Enrich"| Recorder
    Horizon -->|"Freeze -90s Pre-Crash"| Recorder
    Horizon -->|"Canary vs Stable Stream"| Guardian
    Guardian -->|"Hold/Rollback Auto-Capture"| Recorder
    Guardian -->|"Refcounted FocusHot Pin"| Attention
    Guardian -->|"Rollback Trip"| Breakers
    Guardian -->|"Pause / Abort Verdict"| RolloutCtrl
    Contagion -->|"Spread >= 2 Clusters"| Breakers
    Breakers -->|"Block Healthy Waves"| PromoCtrl
    Recorder -->|"Refcounted FocusHot Pin"| Attention
    Recorder -->|"Lossless IsCapturing Bypass"| Governor
    Recorder -->|"Atomic gzip + LRU Evict"| DiskLRU
    Horizon --> Attention
    Horizon --> Subs
    Detector --> Subs

    Attention -->|"SubscribeUpdates() Broadcast"| LogTail
    Attention -->|"Promotion Plan"| K8sCRDT2
    Attention -->|"5s / 20s / 60s Cadence"| Poller

    Subs -->|"SubscriptionDemand"| Attention
    Subs -->|"HasActiveInterest Protection"| Horizon

    RPC --> QCache
    RPC --> DiskLRU
    RPC --> Contagion
    RPC --> Recorder
    RPC --> Guardian
    RPC --> Breakers
    MCP --> RPC
    QCache --> Horizon
    Subs --> RPC
    RPC --> UI
    Core --> OTel
```

### Ingest Pipeline Order (`Engine.Ingest`)

Every normalized record flows through a single deterministic pipeline:

1. **Adaptive admission governing (`AdmissionGovernor.Evaluate`)**: Evaluates lock-free horizon pressure, ingress duplicate coalescing, and per-`(cluster, namespace)` fair-share token buckets *before* cloning or locking. Records shed here return immediately (`0` detector/horizon work) and increment `paprika.stream.records.shed{reason,severity}`; periodic coalesced rollup frames stamp their combined `CoalescedCount`.
2. **Single-pass clone & interning (`cloneRecordInterned`)**: Copies `Record`, canonicalizes repeated metadata strings (`Cluster`, `Namespace`, `Application`, `Kind`, `Container`, `APIVersion`, `Source`, label keys/values, metric name/unit) via Go's stdlib `unique.Make`, allocating at most one `Labels` map.
3. **Inline anomaly detection (`Detector.Process`)**: Evaluates fast lock-free rejections (routine logs/alerts) and pure stateless K8s/Alert rules *outside* `Detector.mu`, pre-normalizes severe log regex templates outside the lock, updates bounded `ShardedLRU` baselines, and returns an optional correlated `AnomalyEvent` with evidence and drilldown links.
4. **Bounded horizon append (`Horizon.appendOwned`)**: Takes ownership of the interned record by pointer without re-cloning, stamps a monotonic `Sequence`, computes deterministic `EstimatedBytes`, updates the EWMA ingest rate, enforces compaction/eviction budgets, and publishes lock-free atomic `UsedBytes()` / `PressureRatio()`.
5. **Attention scoring (`AttentionController.Observe`)**: Applies a severity-weighted impulse (absorbing high-cardinality cold noise in a bounded probation LRU when at capacity), evaluates `Cool ↔ Warm ↔ Hot` hysteresis transitions, performs 15% batch hysteresis eviction on overflow, and broadcasts coalesced updates on tier change.
6. **Derived anomaly persistence, contagion, flight capture & wave circuit-breaking (if surfaced)**: Records an OTel `stream.detector.surface_anomaly` span, updates the single entity's anomaly count in `O(1)` (`SetEntityAnomalyCount`), boosts attention, runs zero-alloc `ContagionTracker.ObserveAnomalyFast` (fetching `AlertByID` in `O(1)` only when a new cluster joins or severity crosses up to `Error+` to trip `WaveBreakerManager.TripFromContagion`), triggers or extends `FlightRecorder.OnAnomalyFast` (guarded by a 60s per-entity/anomaly `ShardedLRU` cooldown), and appends a `WireDerived` `SignalAnomaly` record into the horizon.
7. **Active Flight Recorder & Rollout Guardian observation (`FlightRecorder.ObserveRecord`, `RolloutGuardian.ObserveRecord`)**: Records rollouts, releases, and resource mutations into the bounded `changeLedger`, routes matching entity/trace/node records into active captures in `O(1)` (`1.75 ns/op, 0 allocs` when idle), and evaluates live Canary-vs-Stable differential cohorts for any actively guarded rollout (`0` overhead when no rollout is guarded).
8. **Lock-free fan-out (`SubscriptionManager.FanOut`)**: Iterates the copy-on-write `activeSnap` slice, evaluates each subscriber's pre-compiled `CompiledQuery`, and performs non-blocking per-subscriber channel sends (signaling `Overflow` and incrementing `paprika.stream.subscriber.drops` on slow consumers). Anomaly callbacks execute through a bounded `sinkQueue` (`cap 128`) and single worker goroutine rather than unbounded per-event goroutines.

---

## 3. Core Subsystems & Concurrency Model

### Synchronization & Language Feature Matrix

| Subsystem | Read / Hot Path | Write / Rare Path | Go Runtime & Performance Primitives |
|---|---|---|---|
| `Engine` | Zero mutexes; `atomic.Pointer` for watcher stats, clusters, anomaly sink, CRD stats | `watcherMu` only for watcher count RMW | `atomic.Pointer`, `atomic.Bool`, struct-keyed `ShardedLRU` |
| `AdmissionGovernor` | 64-shard `ShardedLRU` buckets & dedups (comparable value struct keys, 0 allocs); lock-free `Stats()` | Per-bucket / per-dedup tiny mutex (zero cross-namespace contention) | 64-shard 128B padded `ShardedLRU`, lock-free `Horizon.PressureRatio()` |
| `SubscriptionManager` | Lock-free `activeSnap`, `demandSnap`, `hasScopedSubs` + cluster fast-reject; per-sub `sendMu.RLock()` | `writeMu` + `sync.Map` on register/unregister/update | `sync.Map`, `atomic.Pointer`, `atomic.Bool`, stack-allocated `[64]byte` `inLowerSet` |
| `AttentionController` | Lock-free `hotCount` fast-path (`EntityTier`), `sync.Map.Load`, per-entity `atomic.Pointer[entityState]` | Per-entity `trackedEntity.mu`; 32-shard probation `ShardedLRU`; 15% batch hysteresis eviction | `sync.Map`, `atomic.Pointer`, `atomic.Int64`, probation `ShardedLRU`, broadcast `listeners` |
| `Detector` | Stateless K8s/Alert/regex pre-evaluation outside `d.mu`; lock-free `ActiveTotal()` | `d.mu` only for stateful baselines & correlation; all 5 state maps bounded by `ShardedLRU` | 5× TTL `ShardedLRU`, `atomic.Int64`, severity-prioritized anomaly eviction |
| `ShardedLRU[K, V]` | Per-shard `sh.mu` on 128-byte cache-line padded shards (default 32 shards); lock-free `Stats()` | Same per-shard lock; intrusive doubly-linked list | Generics, 128B cache-line padding (`_ [24]byte`), per-shard atomic telemetry counters |
| `Horizon` | `sync.RWMutex` read lock (`Query`, `ReplaySinceQuery`, `Iter`); lock-free `facetsCache`, `UsedBytes()`, `PressureRatio()` | `sync.RWMutex` write lock (`appendOwned`) | `unique.Make` string interning, `iter.Seq[Record]`, reusable `compactScratch` + `clear()` |
| `CompiledQuery` | Immutable after compile; zero heap allocs for predicate scanning | Constructed once per unique DSL query | `sync.Pool` (`haystackBuilderPool`), stack `[64]byte` `m[string(buf[:n])]` lookup |
| `K8sStreamer` / `PodLogTailer` | `sync.Map` cluster/pod/node/CRD/tail maps; `atomic.Pointer[map[string]bool]` promotion set | Single debounced fleet promotion loop (`40ms` debounce) + `singleflight.Group` | `sync.Map`, `atomic.Pointer`, `context.AfterFunc`, `singleflight`, `sync.Pool` |
| `FlightRecorder` / `ContagionTracker` | Lock-free `IsCapturing` (`activeCount` + `sync.Map`); `O(1)` focusKey, `traceCaptureSet`, & `AlertByID` dispatch | Atomic `LoadOrStore` activation + per-capture `ac.mu` + 60s cooldown `ShardedLRU`; `MaxActiveCaptures=16` | `sync.Map`, `atomic.Pointer`, `atomic.Int64`, 16-shard `ShardedLRU` contagion buckets, `Horizon.CollectSince` |
| `PersistentCapsuleStore` | Hot decoded RAM `ShardedLRU` + lock-free `UsedDiskBytes()` | `writeMu` serializing disk I/O + `s.mu` for doubly-linked MRU/LRU order + `sealedStatusGuard` | Pooled `*gzip.Writer`/`*gzip.Reader`/`*bytes.Buffer` (`gzip.BestSpeed`), POSIX-atomic `CreateTemp` + `Rename`, opt-in `SyncWrites` |
| `RolloutGuardian` | Lock-free `activeCount` fast-path (`0` allocs when idle); `sync.Map` watch lookup by focusKey/ID | Per-watch `w.mu` + refcounted `FocusHot` pins; bounded `maxActiveRolloutWatches=64` | `sync.Map`, `atomic.Int64`, `atomic.Pointer`, bounded novel log signature & EWMA differential state |
| `WaveBreakerManager` | Lock-free `trippedCount.Load() <= 0` fast-path in `ShouldBlockPromotion` | `writeMu` → `ShardedLRU` → `mu` strict lock hierarchy (zero deadlock/race) | 8-shard TTL `ShardedLRU` (`256` max), `atomic.Int64`, auditable operator override state |

### Query Horizon Tiers & Memory Hysteresis

`Horizon` maintains records strictly ordered by monotonic `Sequence` in a bounded ring slice:

- **Adaptive Hot Window**: Starts at `Config.HotWindow` (default `5m`, clamped to `[MinHotWindow=30s, MaxHotWindow=30m]`). When budget pressure (`max(usedBytes/MaxBytes, len/MaxRecords)`) reaches `HighWatermarkRatio` (`0.75`), `effectiveHotWindow` shrinks by `25%` per cycle down to `MinHotWindow`; when pressure drops below `0.375`, it gradually recovers by `15%` up to `HotWindow`.
- **Warm Coalescing with Hysteresis Stride**: Compaction triggers at `pressure >= HighWatermarkRatio`, rate-limited by a stride of `max(MaxRecords/16, 32)` appends (or immediately at `hardEvictRatio = 0.95`) so steady-state appends never re-scan the entire slice every write. Eligible `SeverityInfo` records outside the Hot window (or all `SeverityInfo` records above `0.88` pressure) sharing `(cluster, namespace, app, signal, fingerprint)` fold into a single coalesced rollup (`CoalescedCount++`) with `Body` trimmed to 240 bytes.
- **Zero-Allocation Compaction Loop**: `Horizon` reuses `compactScratch []Record` and `compactSeen map[compactKey]int` (cleared via Go's `clear()` builtin) and swaps slice backing arrays after clearing evicted slots for GC safety.
- **Demand-Aware Retention Protection**: Before compacting or evicting any record, `Horizon` consults `retentionProtector` (`SubscriptionManager.HasActiveInterest`). Records matching an active scoped operator subscription are skipped during warm compaction and during eviction Pass 1 (`Info → Warning → Critical` on unwatched scopes), only being reclaimed in Pass 2 if hard `MaxBytes`/`MaxRecords` limits still require headroom (evicting down to `80%` target to create hysteresis headroom).
- **Cursor Watermarks & Resync**: `ReplaySinceQuery(afterSeq, q, limit)` binary-searches `Sequence > afterSeq` (`O(log N)`). If `afterSeq > latestSeq` (engine restart) or `afterSeq + 1 < oldestSeq` (cursor fell behind cold eviction), `ResyncRequired = true` tells the caller to re-hydrate from a fresh snapshot.
- **Zero-Slice Iteration**: `Horizon.Iter(q *CompiledQuery) iter.Seq[Record]` yields chronological matching records via Go's range-over-func protocol without allocating an output slice, supporting early `break` (5.2x faster and 90.5% fewer bytes than a full snapshot when taking the first 10 matches).

### Query Horizon DSL & Ingress Filtering

`Filter` combines structured RPC fields with a Google/Lucene-style DSL parsed inside `Filter.Search` and cached in `Engine.queryCache` (`ShardedLRU[queryCacheKey, *CompiledQuery]`):

| DSL Syntax | Aliases | Semantics | Example |
|---|---|---|---|
| `cluster:<csv>` / `-cluster:<csv>` | — | Include/exclude cluster(s) | `cluster:prod-eu,prod-us` |
| `namespace:<csv>` / `-ns:<csv>` | `ns` | Include/exclude namespace(s) | `ns:commerce -ns:kube-system` |
| `app:<csv>` / `-app:<csv>` | `application` | Match application (or inferred pod app) | `app:checkout-api` |
| `kind:<csv>` / `-kind:<csv>` | — | Match Kubernetes resource kind | `kind:Pod,Deployment` |
| `reason:<csv>` / `-reason:<csv>` | — | Match K8s Event `reason` or anomaly detector | `reason:OOMKilled,Unhealthy` |
| `signal:<csv>` / `-signal:<csv>` | `type` | Match signal domain (`k8s`, `events`, `logs`, `metrics`, `traces`, `alerts`, `rollouts`, `anomalies`) | `signal:k8s,logs` |
| `wire:<csv>` / `-wire:<csv>` | — | Match wire encoding (`proto`, `crd-meta`, `crd-full`, `tel`, `derived`) | `wire:crd-full` |
| `severity>=<lvl>` / `severity><lvl>` / `severity<=<lvl>` / `-sev:<lvl>` | `sev` | Severity threshold or exclusion (`info`, `warn`, `err`, `crit`) | `severity>=warning` |
| `pod:<csv>` | — | Substring match against pod or entity name | `pod:checkout-api-6d8f` |
| `source:<csv>` | — | Substring match against record source | `source:k8s/events` |
| `trace:<csv>` | `trace_id` | Substring match against trace ID | `trace:4bf92f35` |
| `label:<k>=<v>` | `labels` | Case-insensitive label match (`*` for key existence) | `label:tier=payments` |
| `<term>` / `"<phrase>"` / `-<term>` | — | Case-insensitive full-text include/exclude across summary, body, entity, labels | `"connection refused" -healthz` |

#### Intelligent K8s Event Ingress Suppression (`ShouldAdmitK8sEvent`)

Healthy clusters emit thousands of routine `Normal` events (`Scheduled`, `Pulling`, `Pulled`, `Created`, `Started`, `SuccessfulCreate`, `SuccessfulDelete`, `ScalingReplicaSet`, `EnsuringLoadBalancer`, `EnsuredLoadBalancer`, `NoPods`, `Completed`, `SawCompletedJob`, `SandboxChanged`, `Killing`). Before a routine Normal event enters the horizon:

1. If `Severity >= SeverityWarning` → **Admit**.
2. If `AttentionController.IsHotOrPinned(entity)` → **Admit** (with an `O(1)` zero-alloc fast-path check on `hotCount == 0` for quiet clusters).
3. If `reason` is not in `routineK8sNormalReasons` (zero-alloc stack `[64]byte` lookup) → **Admit**.
4. If any active subscriber's `CompiledQuery.MatchesK8sIngress(...)` matches → **Admit**.
5. Otherwise → **Suppress at informer ingress**, increment `filteredIngress` + `paprika.stream.k8s.ingress.filtered{reason=...}`.

#### Adaptive Fleet Admission Governor (`internal/stream/governor.go`)

At 30+ clusters × 100+ namespaces (`3,000+` namespaces), routine K8s reason filtering alone is not enough — a single misbehaving namespace or cluster-wide rolling deploy can still emit tens of thousands of non-routine `Info`/`Warning` records per second and starve the rest of the fleet. `AdmissionGovernor` enforces three adaptive defenses while guaranteeing high-priority incident survival:

1. **Pressure-Aware Severity Gating** (reads lock-free `Horizon.PressureRatio()`):
   - Above `PressureInfoThreshold` (`0.70`): sheds `SeverityInfo` records from **Cool, unwatched** entities before allocating buckets or cloning (`ShedPressureInfo`).
   - Above `PressureWarnThreshold` (`0.88`): sheds `SeverityWarning` records from **Cool, unwatched** entities (`ShedPressureWarning`).
   - **Priority bypass**: `SignalAnomaly`, `SeverityError`, `SeverityCritical`, `Pinned` entities, `Hot` entities, and actively `Subscribed` scopes bypass pressure shedding.
2. **Per-`(cluster, namespace)` Fair-Share Token Buckets** (64-shard `ShardedLRU`, default `4,096` buckets):
   - Default `NamespaceBurst = 96`, `NamespaceRatePerSec = 25` tokens/s; tightens dynamically to `50%` at pressure `>= 0.70` and `25%` at pressure `>= 0.88`.
   - Subscribed scopes receive **4x** headroom, Hot entities receive **2x**, Errors pay only `0.25` tokens/event, Warnings `0.50`, Info `1.0`. `Critical` and `Pinned` always bypass quota.
   - `K8sStreamer` calls read-only `ShouldAdmitSignal` (`PeekFast`) before allocating `fmt.Sprintf` summaries or `Labels` maps.
3. **Ingress Duplicate Coalescing** (64-shard `ShardedLRU`, default `8,192` fingerprints):
   - Passes the first `DuplicateBurst = 4` identical events in a `DuplicateWindow = 2s` window (expanding 3x under pressure; 2x burst for subscribed, 4x for Critical) so burst detectors always fire, then suppresses duplicates (`ShedDuplicateCoalesced`) and emits periodic rollup frames every `16` suppressed copies with `CoalescedCount` stamped accurately. Numeric `SignalMetric` and `SignalRollout` bypass duplicate coalescing.

### Attention Controller Mechanics

Each tracked entity key (`cluster/namespace/app`) holds an exponentially decaying activity score in `[0, 100]` with configurable `HalfLife` (default `90s`):

$$\text{score}(t) = \text{score}(t_0) \cdot 0.5^{(t - t_0) / T_{1/2}}$$

- **Signal Impulse Weights**: `Critical` = `+34`, `Anomaly` = `+28` (`+48` Critical / `+36` Error / `+14` Warning via `ObserveAnomaly`), `Error` = `+18`, `Warning` = `+9`, `Info Rollout` = `+6`, `Info` = `+1`.
- **Probation LRU & Batch Hysteresis Eviction**: Once `entityCount >= MaxTrackedEntities`, low-weight `Info` impulses from untracked entities accumulate in a bounded 32-shard probation `ShardedLRU` (`4 × MaxTrackedEntities` entries, `2m` TTL) and promote into `entities` only after crossing `warmPromoteThreshold`. Overflow eviction reclaims `15%` coldest unpinned entities in one batch pass rather than scanning `O(N)` per insert.
- **Centralized Debounced Fleet Promotion**: `K8sStreamer` runs **one** fleet-wide promotion loop (`40ms` debounce) instead of one goroutine per cluster, eliminating `O(clusters)` thundering herds across 30+ clusters.
- **Hysteresis Tier Thresholds**:
  - `FocusPinned`: explicit operator pin (never evicted or auto-demoted).
  - `FocusHot`: promotes at `score >= 25.0`, stays Hot until `score < 12.0`.
  - `FocusWarm`: promotes at `score >= 6.0`, stays Warm until `score < 3.0`.
  - `FocusCool`: `score < 3.0`.
- **Budget Allocation (`Plan`)**: Ranks `Pinned → Tier → Score → Key`, allocating up to `MaxLogTails` (default `12`) and `MaxCRDFullPromotions` (default `8`) strictly among `Hot` and `Pinned` targets.
- **Adaptive Telemetry Cadence (`TelemetryCadence`)**: `5s` for `Hot`/`Pinned`, `20s` for `Warm`, `60s` for `Cool`.
- **Broadcast Wakeups**: `SubscribeUpdates()` gives each `K8sStreamer` cluster runner and `PodLogTailer` its own buffered channel so consumers never steal wakeup notifications from each other.

### Online Anomaly Detector & Correlator

`Detector.Process` detects and correlates issues into deduplicated `AnomalyEvent` objects (bounded by `MaxAnomalies = 256` with **severity-prioritized eviction**: `Resolved → Info → Warning → Error → Critical → oldest LastSeen`, evidence capped at 12 items, correlated within `CorrelationWindow = 10m`, and all 5 internal baseline/window/rollout maps bounded by TTL `ShardedLRU`s):

- **Kubernetes Event & Resource Rules**: `k8s_oomkill`, `k8s_crashloop`, `k8s_image_pull`, `k8s_scheduling`, `k8s_node_pressure`, `k8s_probe_failure`, `k8s_rollout_stall`, and generic `k8s_error_event`.
- **Online Metric Z-Score (`metric_zscore_spike`)**: Welford streaming mean/variance stored in a `ShardedLRU` (`512` series, `30m` TTL). Warmup is 5 samples; triggers at `|z| >= 3.0` (`Warning` `>=3σ`, `Error` `>=4.5σ`, `Critical` `>=6σ`) with a unit-aware `metricStddevFloor` (`%`: `max(8%·|μ|, 0.25)`, `ms`: `max(8%·|μ|, 15.0)`, `s`/default: `max(8%·|μ|, 0.05)`) preventing false positives on steady baselines.
- **Log Error Burst & Novel Signatures**: Tracks 2-minute sliding error windows + EWMA rate per focus key (`log_error_burst` at `>= 3` errors and `>= 2x` EWMA) and normalizes UUIDs/hex/IPs/digits into a `ShardedLRU` of seen exception templates (`log_novel_error`).
- **Trace Latency Tail & Errors**: Per-entity EWMA latency baseline in a `ShardedLRU`; fires `trace_error_burst` on error spans or `trace_latency_tail` when `dur >= 450ms` and `dur >= 2.6 × EWMA` (or `>= 1200ms`).
- **Cross-Signal Correlation & Causality Hints**: Multiple distinct signals on the same entity within `CorrelationWindow` merge into a single `correlated_incident` (raising confidence by `+0.06` per new signal domain up to `0.99`), attach recent rollout causality (`Started ~Nm after rollout revision ...` within `15m`), and generate typed `DrilldownLink` targets (Application Health, Resources & Logs, Insights Dashboard, Alerts, Events, Rollouts, Clusters).

### Black-Box Flight Recorder, Persistent Disk LRU & Fleet Contagion Radar

Designed for high-leverage incident forensics without retaining unbounded raw streams, three tightly integrated components turn transient anomalies and top-level application failures into permanent, queryable **Incident Capsules**:

#### 1. Flight Recorder Lifecycle (`internal/stream/flight_recorder.go`)
- **Four Trigger Paths**:
  1. *Anomaly Auto-Trigger*: Any `AnomalyEvent` with `Severity >= MinTriggerSeverity` (default `SeverityError`).
  2. *Top-Level Application / Rollout Failure*: Automatic trigger via `K8sStreamer` whenever a Tier-2 promoted `Application`, `Rollout`, or `Release` CRD degrades/fails, or programmatically via `Engine.NotifyApplicationHealth(&entity, phase, health, reason, detail)`.
  3. *Early Cross-Cluster Contagion*: Warning-level anomalies newly infecting clusters `2` or `3` of a spreading contagion pattern (capped at `<= 3` so fleet-wide warning waves never open hundreds of captures).
  4. *Manual On-Demand*: `TriggerFlightCapture` RPC, `trigger_flight_capture` MCP tool, or the **"Capture black-box now"** button on `/dashboard/stream/`.
- **Pre-Crash Freeze + Lossless Post-Crash Recording**:
  - Immediately freezes the preceding `PreTriggerWindow` (default `90s`) of relevant records (same focus key, shared `TraceID`, or cluster-wide degraded `Node` events) out of the `Horizon` ring before cold eviction can drop them.
  - Acquires a refcounted `FocusHot` capture pin in `AttentionController` (`AcquireCapturePin` / `ReleaseCapturePin`), immediately engaging `PodLogTailer`, Tier-2 CRD full JSON inspection, and `5s` telemetry polling **without displacing human `FocusPinned` pins**.
  - Sets `AdmissionContext.IsCapturing = true` so the `AdmissionGovernor` bypasses pressure, quota, and duplicate shedding for the captured entity during `PostTriggerWindow` (default `120s`, extendable up to `MaxCaptureDuration = 5m`).
  - Pulls zero-round-trip live Pod and degraded Node states via `K8sStreamer.enrichCapsuleEntity` (`CaptureEnricher`), capturing container exit codes, restart counts, and node pressure before pods are evicted or restarted.
  - Caps concurrent live recordings at `MaxActiveCaptures = 16`; if saturated during a fleet storm, automatic triggers seal immediately as frozen pre-crash snapshots so critical evidence is never dropped.
- **Change Ledger ("What Changed?") & Causal Attribution**:
  - A bounded 512-entry `changeLedger` indexes rollouts, releases, deployments, applications, CRDs, and node state changes over a `15m` lookback window.
  - Every capsule ranks top `SuspectChanges` by scope specificity (same workload > node > same namespace) plus exponential temporal proximity (`0.20 * exp(-leadSec / 240)`), derives typed `CausalEdges` (`change → symptom → propagation → failure → alert`), extracts deduplicated `NovelLogTemplates`, and formats a concise one-line `Brief` for human operators and AI agents.

#### 2. Persistent Disk-Backed LRU Store (`internal/stream/persistent_lru.go`)
- **Storage Layout** (when `FlightRecorderConfig.Dir` is configured via `PAPRIKA_STREAM_CAPTURE_DIR`):
  - `<dir>/capsules/<capsule-id>.cap.gz`: Gzip-compressed (`gzip.BestSpeed`, typically `4–10×` compression) JSON capsule payloads written atomically via `os.CreateTemp → Write → Sync → Close → os.Rename`.
  - `<dir>/index.json`: Atomic manifest preserving exact MRU → LRU order and lightweight `IncidentCapsuleSummary` metadata so `List` never decompresses disk payloads.
  - When `Dir == ""`, the store transparently runs as a gzip-compressed in-memory dual-bounded LRU with identical eviction semantics.
- **Two-Tier Read Path**: `Get(id)` checks the hot decoded RAM `ShardedLRU` (`16 MiB` / `32` capsules) first, falling back to `.cap.gz` decompression on miss, and promotes the accessed capsule to MRU.
- **Continuous Deterministic LRU Eviction**: Every `Put` and periodic maintenance sweep enforces `MaxAge` (default `24h`), `MaxCapsules` (default `256`), and `MaxDiskBytes` (default `128 MiB`):
  - Pass 1: Evicts TTL-expired unpinned sealed capsules.
  - Pass 2: Evicts least-recently-used unpinned capsules from tail to head until strictly within both `MaxCapsules` and `MaxDiskBytes`.
  - Pass 3: Only if pinned capsules alone exceed the hard threshold, reclaims oldest pinned capsules so disk caps are never breached.
  - Operators can protect forensic evidence from routine eviction via `SetCapsulePin` (UI **"Keep" / "Pinned"** toggle).
- **Crash-Safe Restart Reload**: On startup, `loadFromDiskLocked` rebuilds the MRU→LRU linked list from `index.json`, reconciles actual `.cap.gz` file sizes on disk, prunes orphan `.tmp`/unindexed files, and re-enforces configured thresholds.
- **Runtime Configuration (`cmd/main.go`)**: `PAPRIKA_STREAM_CAPTURE_DIR`, `PAPRIKA_STREAM_CAPTURE_MAX_MB`, and `PAPRIKA_STREAM_CAPTURE_MAX_CAPSULES`.

#### 3. Fleet Contagion Radar (`internal/stream/contagion.go`)
- Normalizes every Warning+ `AnomalyEvent` into a cluster-independent failure signature (`detector:reason` or normalized log/metric pattern) inside a 16-shard bounded TTL `ShardedLRU` (`1,024` signatures, `15m` window, max 128 clusters per bucket).
- Whenever a signature appears across **`>= 2` distinct clusters**, `ContagionTracker` surfaces a live `ContagionAlert` recording patient-zero chronological cluster order, spread velocity (`clusters/min`), total occurrences, affected namespaces/apps, and linked Flight Recorder `CapsuleIDs`.
- Uses zero-allocation `ObserveAnomalyFast` + `O(1)` `AlertByID` on the hot ingest path so already-active contagions never allocate or sort alert snapshots per event.

#### 4. Sub-Second Streaming Rollout Guardian (`internal/stream/rollout_guardian.go`)
- **Closed-Loop Canary Judge**: Plugs directly into `RolloutReconciler.StreamGuardian` (`internal/controller/rollouts/rollout_controller.go`), sharing one `Engine` instance wired in `cmd/main_operator.go` / `cmd/main_controllers.go`.
- **Auto-Pinning**: While a canary or blue-green rollout is progressing (or on `SignalRollout` ingestion / `StartRolloutGuard` RPC), `RolloutGuardian` acquires a refcounted `FocusHot` pin (`AcquireCapturePin`) so `PodLogTailer`, Tier-2 CRD promotion, and `5s` telemetry polling focus immediately on the canary workload — and deterministically releases the pin on `CompleteRolloutWatch` or TTL expiry.
- **4-Signal Canary vs. Stable Differential Scoring**: Separates incoming records into `canary` vs `stable` cohorts via pod/revision labels (`role=canary`, `track=canary`, `revision=<canaryRev>`, or `CanarySelector`) and computes a live `[0, 100]` health score:
  1. **Novel Canary-Only Log Templates**: Normalizes error log signatures and subtracts templates already seen on `stable` pods — pre-existing baseline errors produce zero false positives, while brand-new canary panics penalize immediately.
  2. **K8s / Probe / OOM Failures**: Penalizes canary-exclusive `OOMKilled`, `CrashLoopBackOff`, `Unhealthy`, `ImagePullBackOff`, and `BackOff` failures (`>= 2` canary K8s failures vs `0` on stable triggers immediate `Rollback`).
  3. **Trace Latency & Error Delta**: Compares canary vs stable EWMA span duration (`>= 250ms` and `>= 2.2×` stable) and trace error counts.
  4. **Metric Z-Score Divergence**: Compares canary max `|z|` against stable baseline (`>= 4.0σ` vs `< 2.5σ`).
- **Closed-Loop Actions**:
  - `Healthy` (`score >= 70`): Rollout proceeds normally.
  - `Hold` (`45 <= score < 70`): `RolloutReconciler` switches to `ActionPause` and auto-captures a Flight Recorder capsule.
  - `Rollback` (`score < 45` or `>= 2` canary-only K8s failures): `RolloutReconciler` sets `Abort=true` (`ActionAbort`), auto-captures a Critical Flight Recorder capsule, and automatically trips a fleet **Wave Circuit-Breaker** protecting remaining healthy clusters.

#### 5. Automatic Multi-Cluster Promotion Wave Circuit-Breaker (`internal/stream/wave_breaker.go`)
- **Fleet Blast-Radius Shield**: Automatically trips whenever a cross-cluster contagion hits `>= 2` clusters at `Error`/`Critical` (`>= 3` at `Warning`) or `RolloutGuardian` issues a `Rollback` verdict, computing `ProtectedClusters = AttachedClusters \ AffectedClusters`.
- **Closed-Loop Promotion Gate**: Plugs directly into `ApplicationReconciler.WaveBreaker` (`internal/controller/pipelines/application_promotion.go`, `verifyPromotionGates`) with an `O(1)` lock-free fast-path (`trippedCount.Load() <= 0`) when no breakers are tripped.
- **Auditable Operator Controls**: Operators and AI agents can manually halt fleet waves (`manual_trip`) or clear a tripped breaker with an auditable `actor` + `reason` (`OverrideWaveBreaker` RPC / `override_wave_breaker` MCP tool / Board 05 UI), respecting explicit overrides until a brand-new incident ID arrives.

---

## 4. Kubernetes Client, Wire Optimization & Informer Trimming

`K8sStreamer` (`internal/stream/k8s_streamer.go`) optimizes both API server serialization cost and local Go heap footprint:

1. **Tuned REST Clients (`tuneStreamRestConfig` + `prepareClusterClients`)**:
   - Defaults `QPS = 50`, `Burst = 100`, `UserAgent = "paprika-stream/v1"`, gzip compression enabled (`DisableCompression = false`).
   - Wraps clients in `kube.WithRetryTransport` (retries safe `GET`/`HEAD`/`OPTIONS` up to 3x on HTTP/2 stream resets/EOF).
   - Built-in typed client negotiates `kube.WithProtobufBothWays`; metadata and dynamic clients negotiate `kube.WithProtobufResponses`.
2. **Chunked LIST Pagination**: All built-in and CRD metadata informers configure `Limit = 500` via `WithTweakListOptions` to prevent large single-response memory spikes during initial cluster sync or resync (`10m` resync interval).
3. **In-Place Informer Object Trimming (`stripBloatedMetadata`)**: Runs as `informers.WithTransform` before objects enter the client-go informer cache:
   - Drops `metadata.managedFields` and `kubectl.kubernetes.io/last-applied-configuration` on every object.
   - `Pod`: preserves `Spec.NodeName`, `Spec.ServiceAccountName`, and minimal `{Name, Image}` container stubs; strips volumes, env vars, probes, tolerations, and affinity rules.
   - `Deployment`: strips `Spec.Template` (retaining replica counts, strategy, selector, and status conditions).
   - `Node`: strips `Status.Images` (often 50–150 cached image digests per node).
   - **Measured Footprint Reduction** (`TestInformerTrimming_MeasuredFootprintReduction`):
     - Realistic `Pod` (2 containers, 20 env vars, 8 volumes, `managedFields`, `last-applied-configuration`): **`7,431 B → 431 B` (`94.2% smaller`)**.
     - Realistic `Node` (80 cached container images, `managedFields`, `last-applied-configuration`): **`17,811 B → 403 B` (`97.7% smaller`)**.
4. **Two-Tier CRD Streaming**:
   - Default watched Paprika CRDs (`DefaultPaprikaCRDGVRs`): `applications`, `releases`, `rollouts`, `pipelines`, `clusters`, `observabilityproviders` (plus optional `ClusterSource.ExtraCRDs`).
   - Tier 1 watches `PartialObjectMetadata` over protobuf and emits `WireCRDMetadataProto` records on metadata/generation changes.
   - Tier 2 promotes only Hot/Pinned entities or generation changes via `Dynamic.Get(...)`, deduplicated across concurrent callers with `singleflight.Group` keyed by `cluster/gvr/ns/name@rv` and cached for `30s` in a `ShardedLRU` (`512` entries, `4 MiB` max).

---

## 5. Protobuf / ConnectRPC & MCP Wire Contract

Defined in [`proto/paprika/stream/v1/stream.proto`](../../proto/paprika/stream/v1/stream.proto), served by `internal/api/stream_handler.go`, and exposed to AI agents via `internal/api/mcp/tools_stream.go`:

| RPC | Kind | Purpose |
|---|---|---|
| `WatchStream` | Server streaming | Resumable live stream delivering `StreamHandshake`, `StreamRecordBatch`, `AnomalyEventUpdate`, `FocusTelemetryUpdate` (including live `recorder_stats`, `contagions`, `capsules`, `rollout_guards`, and `wave_breakers`), and `StreamHeartbeat` frames. Supports `after_sequence` cursor replay and signals `resync_required` if the cursor fell behind eviction. |
| `GetStreamSnapshot` | Unary | Point-in-time query returning filtered `records`, `anomalies`, `focus_targets`, `horizon` stats, and cursor watermarks. |
| `SetStreamFocus` | Unary | Pins/unpins an entity in `AttentionController` and/or tunes `hot_window_seconds` within `[MinHotWindow, MaxHotWindow]`. |
| `AcknowledgeAnomaly` | Unary | Marks an anomaly `acknowledged` or `resolved` and broadcasts `AnomalyEventUpdate` to all matching live subscribers. |
| `ListIncidentCapsules` | Unary | Lists Flight Recorder capsule summaries (filtered by Query Horizon DSL), live cross-cluster `ContagionAlert`s, and persistent disk LRU stats without decompressing disk payloads. |
| `GetIncidentCapsule` | Unary | Retrieves a complete frozen (or live capturing) `IncidentCapsule` by ID — pre/post-crash timeline, Suspect Changes, Causal Edges, Novel Log Templates, K8s Resource Snapshots, and drilldowns — promoting it to MRU. |
| `TriggerFlightCapture` | Unary | Opens or extends an on-demand lossless Black-Box Flight Recorder capture for a cluster/namespace/application (with optional `seal_immediately`). |
| `SetCapsulePin` | Unary | Pins or unpins a capsule in the persistent disk LRU to protect forensic evidence from routine eviction. |
| `GetRolloutGuardian` | Unary | Returns active `RolloutGuardStatus` canary-vs-stable differential evaluations and fleet `WaveBreaker` circuit-breaker states. |
| `StartRolloutGuard` | Unary | Explicitly registers or updates a `RolloutGuardian` canary watch (auto-pinning the workload as `FocusHot`). |
| `OverrideWaveBreaker` | Unary | Clears a tripped multi-cluster `WaveBreaker` with an auditable operator reason, or manually trips a fleet promotion halt (`manual_trip=true`). |

### MCP Tools (`internal/api/mcp/tools_stream.go`)

Routed over the same in-process ConnectRPC auth, RBAC, and audit interceptor stack:
- `list_incident_capsules` (`ScopeRead`) — lists capsules, active cross-cluster contagion alerts, and persistent LRU storage stats.
- `get_incident_capsule` (`ScopeRead`) — fetches a full incident capsule by `capsule_id` for root-cause analysis.
- `trigger_flight_capture` (`ScopeWrite`) — triggers an on-demand black-box capture for any fleet target.
- `get_rollout_guardian` (`ScopeRead`) — inspects live 4-signal Canary-vs-Stable rollout guardian scores/verdicts and multi-cluster wave circuit-breakers.
- `override_wave_breaker` (`ScopeWrite`) — resets a tripped wave circuit-breaker with an auditable reason or manually halts a fleet promotion wave.

---

## 6. OpenTelemetry Instrumentation & Resource Profiling

`internal/stream/telemetry.go` exports **20 OpenTelemetry instruments** on the `"paprika"` meter (exposed at `/metrics` via the OTel Prometheus bridge and validated against `.agents/skills/paprika-dashboard-design/references/paprika-signals.md` by `TestSignalsReferenceMatchesDefinedMetrics`):

### Synchronous Counters & Histograms

| OTel Instrument Name | Type | Unit | Attributes | Purpose |
|---|---|---|---|---|
| `paprika.stream.records.ingested` | Counter | `1` | `signal`, `wire`, `severity` | Ingest volume by signal domain, wire encoding, and severity |
| `paprika.stream.records.shed` | Counter | `1` | `reason`, `severity` | Records adaptively shed or duplicate-coalesced by `AdmissionGovernor` |
| `paprika.stream.ingest.duration` | Histogram | `s` | — | End-to-end `Engine.Ingest` processing latency (`50µs..5s` buckets) |
| `paprika.stream.query.duration` | Histogram | `s` | `op` (`snapshot`, `replay`) | Query Horizon read/replay execution latency |
| `paprika.stream.k8s.ingress.filtered` | Counter | `1` | `reason` | Noisy routine Normal K8s events suppressed before entering horizon |
| `paprika.stream.crd.promotions` | Counter | `1` | `outcome` (`cache_hit`, `fetch`, `error`) | Tier-2 full CRD JSON promotion cache efficiency |
| `paprika.stream.anomalies.surfaced` | Counter | `1` | `detector`, `severity` | Anomalies surfaced or escalated by detector |
| `paprika.stream.subscriber.drops` | Counter | `1` | — | Frames dropped due to slow subscriber backpressure |
| `paprika.stream.capsules.evicted` | Counter | `1` | `reason` (`lru_disk_bytes`, `lru_count`, `expired`) | Flight Recorder capsules evicted by the persistent LRU store |
| `paprika.stream.rollout.verdicts` | Counter | `1` | `verdict` (`healthy`, `hold`, `rollback`) | Streaming Rollout Guardian canary verdicts issued by outcome |

### Zero-STW Observable Gauges

| OTel Instrument Name | Type | Unit | Attributes | Purpose |
|---|---|---|---|---|
| `paprika.stream.horizon.memory` | Int64Gauge | `By` | `component` (`horizon`, `cache`, `heap_inuse`) | Memory breakdown across horizon records, LRU caches, and Go heap |
| `paprika.stream.horizon.records` | Int64Gauge | `{record}` | — | Current buffered record count |
| `paprika.stream.horizon.pressure` | Float64Gauge | `1` | — | `max(usedBytes/MaxBytes, len/MaxRecords)` in `[0, 1]` |
| `paprika.stream.cpu.usage` | Float64Gauge | `s` | `scope` (`stream_pipeline`, `process_user`, `process_gc`) | Cumulative CPU seconds for stream pipeline vs process user/GC |
| `paprika.stream.disk.usage` | Int64Gauge | `By` | — | Persistent Flight Recorder LRU disk bytes (plus optional spill directory) |
| `paprika.stream.cache.hit` | Float64Gauge | `1` | `cache` (`query`, `crd`, `detector`) | Hit ratio per `ShardedLRU` cache |
| `paprika.stream.subscriptions.active` | Int64Gauge | `{subscription}` | — | Live subscriber count |
| `paprika.stream.watchers.active` | Int64Gauge | `{watcher}` | `kind` (`k8s_protobuf`, `crd_meta`, `crd_full`, `log_tail`) | Active Kubernetes watcher and log tail counts |
| `paprika.stream.capsules.stored` | Int64Gauge | `{capsule}` | `status` (`capturing`, `sealed`, `pinned`) | Live Flight Recorder capsule inventory by status |
| `paprika.stream.wave.breakers.active` | Int64Gauge | `{breaker}` | — | Currently tripped multi-cluster promotion wave circuit breakers |

### Tracing Spans & Runtime Profiler

- **Tracing (`paprika.stream` tracer)**: `stream.k8s.attach_cluster`, `stream.crd.promote_full`, and `stream.detector.surface_anomaly`.
- **Zero-STW Resource Profiler (`Engine.ResourceProfile` / `Engine.DebugSnapshot`)**: Uses Go's `runtime/metrics` (`/memory/classes/heap/{objects,free,released}:bytes`, `/gc/cycles/total:gc-cycles`, `/sched/goroutines:goroutines`, `/cpu/classes/{user,gc/total}:cpu-seconds`) instead of `runtime.ReadMemStats` to avoid stop-the-world pauses, and feeds live CPU, heap, cache, disk, goroutine, and cache-hit metrics directly into `HorizonStats` and Board 01 of `/dashboard/stream/`.

---

## 7. Profiling & Performance Analysis

All benchmarks below were measured with `go test -run=^$ -bench=. -benchmem -benchtime=2s ./internal/stream/...` on **Apple M5 Max (`darwin/arm64`, 18 cores, Go 1.26 / toolchain go1.27.5)** across three measured optimization passes:

- **Pre-Hardening**: Initial mutex-based implementation with eager compaction on every high-watermark write.
- **Pass 1 (Hardening)**: `sync.Map` + `atomic.Pointer` lock-free paths, `ShardedLRU`, `unique.Make` interning, compaction hysteresis stride (`MaxRecords/16`), and 20% eviction headroom.
- **Pass 2 (`pprof`-Driven Deep Optimization)**: Guided directly by CPU (`cpu.out`), allocation (`mem.out`), and mutex (`mutex.out`) profiles.

### Measured Benchmark Progression

| Benchmark | Pre-Hardening | Pass 1 (Hardening) | Pass 2 (`pprof`-Optimized) | Net Improvement |
|---|---|---|---|---|
| `BenchmarkHorizon_Append` (`8,192` cap, steady pressure) | `162,917 ns/op` | `1,585 ns/op` (`5,109 B`, `17 allocs`) | **`743.1 ns/op` (`731 B`, `7 allocs`)** | **219x faster** than initial; **-85.7% B/op**, **-58.8% allocs** vs Pass 1 |
| `BenchmarkEngine_IngestFanOut16Subscribers` (16 live subs) | `2,290,652 ns/op` | `17,380 ns/op` (`19,396 B`, `67 allocs`) | **`5.8–8.5 µs/op` (`231 B`, `5 allocs`)** | **270–394x faster** than initial; **-98.8% B/op**, **-92.5% allocs** vs Pass 1 |
| `BenchmarkShouldAdmitK8sEvent_LockFree` (18-core parallel) | — | `66.66 ns/op` (`88 B`, `4 allocs`) | **`31.57 ns/op` (`0 B`, `0 allocs`)** | **2.11x faster**, **0 B/op, 0 allocs/op** (>31M checks/sec) |
| `BenchmarkHorizon_CompiledQuerySnapshot` (`2,000` recs, 4 predicates, top 50) | — | `53,921 ns/op` (`36,432 B`, `201 allocs`) | **`32.8–36.5 µs/op` (`35,232 B`, `101 allocs`)** | **~1.5x faster**, **-49.8% allocs** (zero scan allocs; only 50 cloned matches + slice) |
| `BenchmarkShardedLRU_ParallelGetPut` (16 shards, 18-core) | — | `91.28 ns/op` (`0 B`, `0 allocs`) | **`68.4–72.6 ns/op` (`0 B`, `0 allocs`)** | **-25% latency** (128B cache-line padding + per-shard counters) |
| `BenchmarkShardedLRU_ParallelGetPut32` (32 shards default, 18-core) | — | — | **`43.8–49.3 ns/op` (`0 B`, `0 allocs`)** | **~2.0x faster** than 16-shard unpadded (`>20M ops/sec`) |
| `BenchmarkQueryCache_ColdVsHotDSL` (Cold vs Hot LRU hit) | — | — | Cold: `1,420 ns` (`2,224 B`, `41 allocs`)<br>**Hot: `153.2 ns` (`0 B`, `0 allocs`)** | **9.27x faster**, **100% zero-alloc** on cached DSL hits |
| `BenchmarkHorizon_IterEarlyBreak` (first 10 matches via `iter.Seq`) | — | — | **`5.8–7.0 µs/op` (`3,360 B`, `20 allocs`)** | **5.2x faster**, **-90.5% B/op** vs full Snapshot |
| `BenchmarkFleetScale_30Clusters100Namespaces_Ingest` (**30 clusters × 100 ns = 3,000 ns**, 4 live subs + Flight Recorder + Contagion + Guardian + Wave Breakers) | — | `617.9 ns/op` (`311 B`, `3 allocs`) | **`268.6 ns/op` (`221 B`, `3 allocs`)** | **3.72M events/sec** with full Flight Recorder, Contagion Radar, Rollout Guardian, and Wave Circuit-Breakers active (`AlertByID` O(1) + 60s cooldown + pooled gzip) |
| `BenchmarkGovernor_AdmitParallel_3000Namespaces` (18-core parallel across 3,000 ns) | — | `112.8 ns/op` (`0 B`, `0 allocs`) | **`91.45 ns/op` (`0 B`, `0 allocs`)** | **10.93M decisions/sec**, **0 B/op, 0 allocs/op** (64-shard `ShardedLRU`) |
| `BenchmarkFlightRecorder_ObserveRecord_NoActiveCapture` (idle fast-path) | — | — | **`1.749 ns/op` (`0 B`, `0 allocs`)** | **572M checks/sec**, **0 B/op, 0 allocs/op** |
| `BenchmarkFlightRecorder_ObserveRecord_ActiveCapture` (active lossless capture) | — | — | **`431.6 ns/op` (`0 allocs`)** | **2.32M records/sec** into active capsule |
| `BenchmarkPersistentCapsuleStore_PutAndLRUEvict_Disk` (gzip + atomic rename + LRU eviction) | — | `864 KiB/op` (unpooled gzip) | **`309.6 µs/op` (`50.5 KiB`, `43 allocs`)** | **-94.0% B/op** (`3,230 capsules/sec` to disk with pooled `*gzip.Writer`/`*bytes.Buffer`) |
| `BenchmarkPersistentCapsuleStore_Get_HotRAMHit` (hot decoded RAM LRU hit) | — | — | **`386.9 ns/op` (`1,040 B`, `3 allocs`)** | **2.58M reads/sec** without disk decompression |

### Leak-Proof Soak & Concurrency Verification (`internal/stream/leak_soak_test.go`)

Verified continuously under `-race`:
- **`TestLeakProof_LongHorizonChurnAndHeapPlateau`**: Runs 10 waves (25,000 high-cardinality events across 6 clusters × 400 namespaces × 800 services with rollouts, metrics, errors, traces, OOMKills, and enrichment drift) — live heap plateaus (`-0.52 MiB` to `-1.58 MiB` delta after warmup), zero drift in `Detector.ActiveTotal()` / `byEntity` / `anomalyFocusKey`, zero orphaned `fr.active`/`fr.activeByID`/`fr.activeTrace` entries, zero orphan `.tmp` or unindexed `.cap.gz` files on disk, and 100% idle TTL reclamation (`0` query/detector/capsule/contagion/guardian/breaker entries and `0` capturePins after `+2h` `PurgeExpiredCaches()`).
- **`TestLeakProof_GoroutineZeroLeakAcrossFullLifecycle`**: Runs 15 full stack create→attach→subscribe→capture→teardown cycles (`Engine` + `FlightRecorder` + `AnomalySink` + `K8sStreamer` + `PodLogTailer` + `TelemetryPoller` + subscriptions) with **zero leaked goroutines**.
- **`TestLeakProof_ConcurrentFlightRecorderTriggerAndSealRace`**: 32 concurrent goroutines hammering identical `focusKey` + `TraceID` triggers, observations, seals, and restarts under `-race` with zero races and 100% disk restart parity.
- **`TestLeakProof_K8sStreamerNodeAndPodDeletionCleanup`** & **`TestLeakProof_TelemetryPollerBoundedCaches`**: Verify `nodeStates` / `podStates` / `seenTraces` / `seenAlerts` never grow unboundedly across pod/node churn.

### 30-Cluster × 100-Namespace (`3,000` Namespaces) Fleet Scale Test Results

Verified continuously in [`internal/stream/scale_fleet_test.go`](../../internal/stream/scale_fleet_test.go):

- **`TestFleetScale_30Clusters100Namespaces_AdaptiveSheddingAndSurvival`** (`30` concurrent cluster goroutines, `3,000` namespaces, `9,000` workloads, `72,366` raw events including `30,000` noisy-neighbor storm events, `300` warning probe failures, `30` Critical OOMKills across every cluster, 3 live operator subscriptions, and 1 pinned entity):
  - **Throughput**: **`2.35M events/sec`** (`31 ms` wall time; **`214k+ events/sec`** under `-race`).
  - **Adaptive Shedding**: `29,980` cold routine K8s events suppressed at informer ingress + `36,427` storm records governed (`6,553` `pressure_info`, `15,818` `namespace_quota`, `14,056` `duplicate_coalesced`).
  - **Noisy-Neighbor Isolation**: 2 runaway storm namespaces generated >41% of non-routine ingest yet occupied only **`2.07%` (`130 / 6,289`)** of the Horizon.
  - **100% Critical, Watched & Pinned Survival**: All `30 / 30` Critical OOMKill K8s events, `30 / 30` derived anomaly records, `30 / 30` active Detector anomalies (despite 300 Warning anomalies overflowing `MaxAnomalies=256`), `24 / 24` watched operator namespace events, and `12 / 12` pinned entity events survived.
  - **Memory Footprint**: Horizon stayed at **`2.61 MiB / 32 MiB`** (`evicted=0`), `AttentionController` stayed bounded at `465 / 512` entities, and steady-state `inuse_space` across the 3,000-namespace parallel benchmark was **`8.0 MiB`**.
- **`TestFleetScale_30Clusters_LiveK8sStreamerInformersAndDebouncedPromotions`**:
  - Attached **30 live `K8sStreamer` clusters** (`120` protobuf built-in informers + `180` CRD metadata informers = **`300` live SharedInformers**).
  - A burst of `30` simultaneous Critical tier promotions across all 30 clusters coalesced into **`1`** centralized fleet reconcile (down from `30 × 30 = 900`), allocating exactly `MaxCRDFullPromotions = 8`, with clean zero-leak teardown on `streamer.Close()`.

Steady-state `inuse_space` across the entire core benchmark suite sits at **`5.1 MiB`** (`8.0 MiB` under the 3,000-namespace fleet benchmark).

### Top `pprof` Bottlenecks Discovered & Eliminated

1. **`compactWarmInfoLocked` heap escape (`7.26 GB`, `20.3M` allocs) & slice churn (`4.11 GB`)**:
   - *Root cause*: Allocating a fresh `[]Record` (~2.4 MiB) + `map[compactKey]int` per compaction, plus copying `rec := h.records[i]` and passing `&rec` to the indirect function pointer `h.isProtected(&rec, now)` caused Go escape analysis to heap-allocate every 300-byte `Record` struct on every iteration!
   - *Fix*: Reused `compactScratch` and `compactSeen` (cleared with `clear()`), used zero-alloc `entityScope(&rec.Entity)` in `compactKey`, and passed `&h.records[i]` directly. Result: `compactWarmInfoLocked` vanished completely from `pprof -alloc_space` (`7.26 GB → ~0 B`), dropping `Engine_IngestFanOut16Subscribers` from `19,396 B/op` to **`231 B/op`**.
2. **`inferAppFromName` string splitting (`1.62 GB`, `58.8M` objects — 55.6% of Pass 1 `alloc_objects`)**:
   - *Root cause*: `strings.ToLower(kind)` + `strings.Split(name, "-")` + `strings.Join(...)` allocated a slice and string on every pod name inference.
   - *Fix*: Replaced with `strings.EqualFold` + reverse `strings.LastIndexByte(name, '-')` returning a zero-copy prefix slice `name[:prev]`. Result: **0 allocs**.
3. **Unconditional `strings.ToLower` in `CompiledQuery` & `ShouldAdmitK8sEvent`**:
   - *Root cause*: Evaluating `CompiledQuery.MatchesRecord` and `routineK8sNormalReasons[strings.ToLower(reason)]` heap-allocated lowercased strings on mixed-case fields (`"Pod"`, `"Unhealthy"`, `"Scheduled"`) even for empty filter dimensions.
   - *Fix*: Guarded every dimension by `len(set) > 0` and introduced `inLowerSet` using a stack-allocated `[64]byte` buffer (`set[string(buf[:n])]`, which the Go compiler optimizes to zero heap allocations), plus `hotCount == 0` fast-path on `AttentionController.IsHotOrPinned`. Result: `ShouldAdmitK8sEvent_LockFree` dropped from `88 B/op, 4 allocs/op` to **`0 B/op, 0 allocs/op`**; `Horizon.Query` cut allocations by **50%**.
4. **Quadruple `Record.Clone()` + `fmt.Sprintf` on `Ingest → Append`**:
   - *Root cause*: `Engine.Ingest` cloned once, `Horizon.Append` cloned again, `internRecord` allocated a third `Labels` map, `Append` cloned on return, and `defaultRecordFingerprint` used `fmt.Sprintf`.
   - *Fix*: Single-pass `cloneRecordInterned`, internal `Horizon.appendOwned`, and direct string concatenation for fingerprints.
5. **Cross-core atomic contention & cache-line false sharing in `ShardedLRU`**:
   - *Root cause*: Global `c.hits`/`c.bytes` atomic counters and 56-byte unpadded `lruShard` structs caused adjacent shards and all 18 cores to bounce L1 cache lines.
   - *Fix*: Moved counters into each `lruShard` (updated under `sh.mu` with atomic stores, aggregated lock-free in `Stats()`), padded `lruShard` to **128 bytes**, and raised `defaultLRUShards` to `32`.
6. **`filterCacheKey` string concatenation (`1.47 GB`, `14M` allocs)**:
   - *Root cause*: Concatenating `f.MinSeverity.String() + "|" + f.Search` on every `Engine.CompileFilter` lookup.
   - *Fix*: Keyed `queryCache` directly by a comparable value struct `queryCacheKey{minSeverity, search}` with custom `HashFn`. Result: cached DSL lookup dropped from `112 B/op, 1 alloc/op` to **`0 B/op, 0 allocs/op`**.
7. **Lock-free fast-path rejection in `Detector.Process`**:
   - *Root cause*: Routine `SeverityInfo`/`SeverityWarning` pod logs acquired `Detector.mu` and allocated `FocusKey()` before immediately returning `nil`.
   - *Fix*: Early lock-free signal/severity pre-check before acquiring `d.mu`.

### Reproducing Profiles Locally

```sh
# Run race-enabled unit and multi-cluster tests
go test -race -count=1 ./internal/stream/...

# Run benchmarks with CPU, memory, and mutex profiling
mkdir -p /tmp/stream-pprof
go test -run=^$ -bench=. -benchmem -benchtime=2s \
  -cpuprofile=/tmp/stream-pprof/cpu.out \
  -memprofile=/tmp/stream-pprof/mem.out \
  -mutexprofile=/tmp/stream-pprof/mutex.out \
  ./internal/stream/...

# Inspect top hot spots
go tool pprof -top -nodecount=15 /tmp/stream-pprof/cpu.out
go tool pprof -top -alloc_space -nodecount=15 /tmp/stream-pprof/mem.out
go tool pprof -top -inuse_space -nodecount=15 /tmp/stream-pprof/mem.out
go tool pprof -top -nodecount=15 /tmp/stream-pprof/mutex.out
```

---

## 8. Configuration & Production Sizing

`DefaultConfig()` provides safe bounded defaults suitable for single-cluster or small-fleet deployments:

| Field | Default | Recommended Small Cluster | Recommended Multi-Cluster Fleet (5–20 clusters) | Notes |
|---|---|---|---|---|
| `MaxBytes` | `32 MiB` | `32 MiB` | `64–128 MiB` | Hard upper bound for `Horizon.UsedBytes` |
| `MaxRecords` | `8,192` | `8,192` | `16,384–32,768` | Compaction hysteresis stride scales automatically (`MaxRecords/16`) |
| `HotWindow` | `5m` | `5m` | `5m–10m` | Adapts dynamically within `[MinHotWindow=30s, MaxHotWindow=30m]` |
| `WarmWindow` | `30m` | `30m` | `30m–60m` | Cold cutoff for `Severity < Error` records |
| `HighWatermarkRatio` | `0.75` | `0.75` | `0.75` | Triggers Hot window shrink + warm coalescing |
| `HalfLife` | `90s` | `90s` | `60s–120s` | Attention score decay half-life |
| `MaxTrackedEntities` | `512` | `512` | `1,024–2,048` | Evicts coldest unpinned entity on overflow |
| `MaxLogTails` | `12` | `8–12` | `16–24` | Concurrent Kubernetes pod log streams across Hot/Pinned targets |
| `MaxCRDFullPromotions` | `8` | `8` | `12–16` | Concurrent Hot/Pinned Tier-2 CRD promotion targets |
| `SubscriberBuffer` | `256` | `256` | `512` | Per-subscriber channel buffer before overflow signaling |
| `DiskSpillDir` | `""` | `""` | optional path | Monitored for `paprika.stream.disk.usage` (5s cached scan) |
