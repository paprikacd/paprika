# `internal/stream` — Paprika Core Streaming Library

`internal/stream` implements Paprika's activity-driven, bounded-memory real-time streaming engine for Kubernetes events/resources, pod logs, metrics, traces, rollouts, alerts, and online anomaly correlation.

For the full architecture diagram, concurrency proofs, OpenTelemetry metric catalog, and `pprof` benchmark analysis, read [`docs/architecture/stream-engine.md`](../../docs/architecture/stream-engine.md).

## Package Map

| File | Responsibility |
|---|---|
| `types.go` | Core domain types (`Record`, `EntityKey`, `AnomalyEvent`, `FocusTarget`, `HorizonStats`, `Filter`, `Config`), zero-alloc `inferAppFromName`, byte estimation, and defaults. |
| `engine.go` | Top-level `Engine` coordinator wiring `Horizon`, `AttentionController`, `Detector`, `FlightRecorder`, `ContagionTracker`, `RolloutGuardian`, `WaveBreakerManager`, `SubscriptionManager`, bounded `sinkQueue`, proactive `PurgeExpiredCaches()`, struct-keyed `ShardedLRU` query cache, and `Instrumentation`. |
| `flight_recorder.go` | Black-Box Flight Recorder: auto-triggers on anomalies, top-level app failures, Rollout Guardian verdicts, or early contagions (with 60s cooldown `ShardedLRU` and multi-capture `traceCaptureSet`); freezes pre-trigger Horizon history (`-90s`, zero-copy `CollectSince`), acquires refcounted `FocusHot` pins, captures lossless post-trigger evidence (`+120s`), and builds Suspect Changes ("What Changed?"), Causal Edges, and Novel Log Templates. |
| `persistent_lru.go` | Crash-safe persistent disk-backed (or compressed in-memory) LRU capsule store: pooled `gzip.BestSpeed` writers/readers/buffers (`-94% B/op`), atomic `.cap.gz` + `index.json` MRU/LRU manifest, opt-in `SyncWrites`, hot decoded RAM `ShardedLRU`, continuous `MaxDiskBytes`/`MaxCapsules`/`MaxAge` LRU eviction, pinned capsule protection, and restart reload. |
| `contagion.go` | Cross-cluster `ContagionTracker`: 16-shard TTL `ShardedLRU` with zero-alloc `ObserveAnomalyFast` and `O(1)` `AlertByID`, detecting identical normalized failure signatures spreading across `>= 2` clusters with patient-zero ordering, spread velocity (`clusters/min`), and linked capsule IDs. |
| `rollout_guardian.go` | Closed-loop Streaming Rollout Guardian: auto-pins active canaries as `FocusHot`, scores 4-signal Canary-vs-Stable differentials (novel canary-only log templates, K8s/probe/OOM failures, trace latency/error delta, metric z-scores), emits `Healthy`/`Hold`/`Rollback` verdicts directly into `RolloutReconciler`, auto-captures Flight Recorder capsules, and trips fleet Wave Circuit-Breakers. |
| `wave_breaker.go` | Automatic Multi-Cluster Promotion Wave Circuit-Breaker: auto-trips on cross-cluster contagion or Rollout Guardian rollbacks to protect remaining healthy clusters, plugs into `ApplicationReconciler.verifyPromotionGates` via lock-free `ShouldBlockPromotion`, and supports auditable operator overrides/manual trips. |
| `governor.go` | Adaptive fleet `AdmissionGovernor`: pressure-aware severity shedding, 64-shard per-`(cluster, namespace)` fair-share token buckets, 64-shard ingress duplicate coalescing with rollup counts, and lossless `IsCapturing` bypass for active Flight Recorder targets. |
| `horizon.go` | Strictly bounded Hot/Warm/Cold `Horizon` with adaptive windows, hysteresis compaction, subscription-protected eviction, cursor replay (`ReplaySinceQuery`), lock-free `UsedBytes()`/`PressureRatio()`, and `iter.Seq` iteration (`Iter`). |
| `query.go` | Structured Query Horizon DSL parser and zero-alloc `CompiledQuery` matcher (`inLowerSet` stack buffer, `sync.Pool` full-text haystack builder). |
| `subscriptions.go` | Lock-free `SubscriptionManager` (`sync.Map` + copy-on-write `atomic.Pointer` fan-out, cluster fast-reject, live `UpdateFilter`, `ShouldAdmitK8sEvent` ingress noise suppression, `SubscriptionDemand`). |
| `attention.go` | Exponential half-life `AttentionController` (`Cool`/`Warm`/`Hot`/`Pinned` hysteresis, probation `ShardedLRU`, 15% batch hysteresis eviction, `EntityTier` fast-path, `SubscribeUpdates` broadcast listeners). |
| `detector.go` | Online anomaly detector & multi-signal correlator (stateless K8s/Alert/regex pre-evaluation outside `d.mu`, `O(1)` active counts, severity-prioritized anomaly eviction, 5 bounded TTL `ShardedLRU`s). |
| `lru.go` | Generic dual-bounded (entries + bytes) TTL `ShardedLRU[K, V]` with 128-byte cache-line padded shards, per-shard atomic counters, and `unique.Make` string interning (`cloneRecordInterned`). |
| `k8s_streamer.go` | Multi-cluster Kubernetes streamer: protobuf built-in informers (`Limit=500`, `stripBloatedMetadata` trimming), two-tier CRD streaming (`PartialObjectMetadata` protobuf + `ShardedLRU`/`singleflight` full JSON promotion), and single debounced fleet promotion loop. |
| `log_tailer.go` | Activity-driven `PodLogTailer` dynamically attaching/detaching pod log streams for `Hot`/`Pinned` entities within `MaxLogTails`, using pooled scanner buffers. |
| `telemetry_source.go` | Adaptive `TelemetryPoller` for Prometheus metrics, Tempo traces, and Insights alerts paced by `AttentionController.TelemetryCadence`. |
| `telemetry.go` | 20 OpenTelemetry `paprika.stream.*` metrics (including `paprika.stream.records.shed`, `paprika.stream.capsules.{stored,evicted}`, `paprika.stream.rollout.verdicts`, and `paprika.stream.wave.breakers.active`), `paprika.stream` tracing spans, zero-STW `runtime/metrics` `ResourceProfile`, and `DebugSnapshot`. |
| `flight_recorder_test.go` | Unit and integration tests for persistent disk LRU eviction/pinning/restart reload, anomaly & top-level app failure triggers, causal chains, cross-cluster contagion spread, and OTel capsule metric export. |
| `rollout_guardian_test.go` | End-to-end tests for 4-signal Canary-vs-Stable differential scoring, false-positive suppression on known baseline errors, automatic rollback & wave circuit-breaker tripping, operator override audit trail, and OTel rollout/breaker metric export. |
| `leak_soak_test.go` | Race-enabled leak-proof soak tests verifying flat live heap under sustained high-cardinality churn, zero goroutine leaks across 15 full lifecycle teardowns, concurrent Flight Recorder trigger/seal race safety, K8s node/pod deletion cleanup, and 100% idle TTL reclamation. |
| `scale_fleet_test.go` | 30-cluster × 100-namespace (`3,000` namespaces) fleet scale tests, 300-informer live `K8sStreamer` debouncing test, and parallel fleet/governor benchmarks. |

## Quick Start (Embedding `Engine`)

```go
package example

import (
	"context"
	"time"

	"github.com/benebsworth/paprika/internal/stream"
)

func runStream(ctx context.Context, src *stream.ClusterSource) error {
	cfg := stream.DefaultConfig()
	cfg.MaxBytes = 64 << 20   // 64 MiB hard horizon cap
	cfg.MaxRecords = 16384
	cfg.MaxLogTails = 16
	cfg.FlightRecorder.Dir = "/var/lib/paprika/flight-recorder"
	cfg.FlightRecorder.MaxDiskBytes = 128 << 20 // 128 MiB persistent gzip LRU cap
	cfg.FlightRecorder.MaxCapsules = 256

	eng := stream.NewEngine(&cfg)
	defer eng.Close()

	// Attach one or more Kubernetes clusters (protobuf built-ins + two-tier CRDs).
	k8s := stream.NewK8sStreamer(eng)
	if err := k8s.AttachCluster(ctx, src); err != nil {
		return err
	}
	go k8s.RunLogTailer(ctx)

	// Open a cursor-resumable subscription using the Query Horizon DSL.
	sub := eng.Subscribe(&stream.Filter{
		Search: "cluster:prod-eu ns:commerce severity>=warning -ns:kube-system",
	}, 0, true, 100)
	defer sub.Close()

	// Dynamically narrow the live filter without reconnecting.
	sub.UpdateFilter(&stream.Filter{
		Search: "cluster:prod-eu ns:commerce kind:Pod reason:OOMKilled,Unhealthy",
	})

	// Zero-slice chronological iteration over the bounded horizon.
	q := eng.CompileFilter(&stream.Filter{Search: "severity>=error"})
	for rec := range eng.Horizon().Iter(q) {
		_ = rec.Summary
		break
	}

	// Inspect live CPU, heap, cache hit ratio, disk, and subscriber backpressure.
	dbg := eng.DebugSnapshot()
	_ = dbg.Resources.HeapInuseBytes
	_ = time.Duration(dbg.Stats.HotWindow)
	return nil
}
```

## Verification, Benchmarking & Profiling

```sh
# Race-detector test suite (unit, multi-cluster K8s, OTel metrics/spans, LRU, trimming)
go test -race -count=1 ./internal/stream/...

# Verify OTel metric catalog sync with paprika-signals.md
go test -race -count=1 ./internal/metrics/...

# Linting & static analysis
go vet ./internal/stream/...
bin/golangci-lint run ./internal/stream/...

# Benchmarks with allocation counts and CPU/memory/mutex profiles
go test -run=^$ -bench=. -benchmem -benchtime=2s \
  -cpuprofile=/tmp/cpu.out -memprofile=/tmp/mem.out -mutexprofile=/tmp/mutex.out \
  ./internal/stream/...
go tool pprof -top /tmp/cpu.out
go tool pprof -top -alloc_space /tmp/mem.out
```
