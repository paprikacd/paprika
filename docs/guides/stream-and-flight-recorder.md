# Paprika Stream and Black-Box Flight Recorder

**Paprika Stream** (`internal/stream`) is an activity-driven, multi-cluster Kubernetes event, resource, CRD, and pod-log streaming engine built into the Paprika control plane. Instead of forcing on-call engineers to race pod evictions with `kubectl logs --previous`, Paprika continuously buffers a bounded pre-incident horizon and automatically freezes forensic **Black-Box Flight Recorder** capsules whenever an anomaly or CEL trigger fires.

![Signal Line illustration showing Kubernetes workload blocks streaming into a bounded ring buffer and freezing a sealed Flight Recorder capsule on anomaly](../images/stream-flight-recorder-flow.png)

## Two-tier Kubernetes ingestion

Watching dozens of clusters and dozens of CustomResourceDefinitions via full JSON informers exhausts apiserver bandwidth and controller memory. Paprika Stream splits ingestion into two tiers:

| Tier | Watched resources | Wire format & memory behavior |
| --- | --- | --- |
| **Tier 1 (Always-on protobuf)** | Core built-in Kubernetes types (`Pod`, `Event`, `Deployment`, `ReplicaSet`, `Node`, `Service`, `Ingress`) | Native Kubernetes protobuf over `negotiateProtobuf`, decoded into interned records |
| **Tier 2 (On-demand CRD metadata)** | Live CRDs discovered via cluster OpenAPI v3 schemas (`Certificate`, `HTTPRoute`, `ExternalSecret`, `Application`, `Release`, etc.) | Lightweight `PartialObjectMetadata` watches; promoted to full JSON via a 24-worker coalescing LRU pool (1 slot per CRD object identity) only when an entity heats up or matches a CEL trigger |

## Activity Horizon and targeted pod log tailing

Every workload entity is scored continuously (`0–100`) by `AttentionTracker`:

- **Quiet (`COLD` / `WARM`):** Healthy pods and unchanged resources stay lightweight in the horizon without attaching noisy log tails.
- **Active (`HOT`):** Crash loops (`CrashLoopBackOff`), `OOMKilled` exits, rollout stalls, warning events, or error spikes push the entity into `HOT` attention, automatically attaching targeted pod log tailing with zero-alloc severity classification and trace-ID extraction.

## OpenAPI v3 CEL recording triggers

Operators can define declarative **CEL recording triggers** in the console, CLI, or MCP with schema-aware autocomplete discovered directly from each attached cluster's Kubernetes OpenAPI v3 CRD definitions.

Triggers evaluate through a two-stage pipeline:
1. **Fast-path index (`O(1)`):** Filters by cluster, namespace, kind, or severity before touching the CEL VM.
2. **Compiled `cel-go` AST:** Evaluates structured fields across both built-in resources and custom CRD specs/statuses.

## Black-Box Flight Recorder capsules

Whenever an anomaly, CEL trigger, or rollout divergence fires:

<Steps>
<Step title="Freeze the pre-incident ring buffer">
Paprika locks the bounded pre-incident window (`T0 - 120s` across the `Hot 5m · Warm 30m` horizon ring) containing recent Kubernetes Events, resource status transitions, and stderr logs that would otherwise vanish when a pod is evicted.
</Step>
<Step title="Capture post-incident evidence and YAML snapshots">
The recorder appends post-trigger events, final container logs, and full Kubernetes object YAML snapshots into one self-contained forensic capsule.
</Step>
<Step title="Store in a pin-aware, disk-backed gzip LRU">
Sealed capsules are compressed (~9.3× gzip ratio) and retained in a bounded disk LRU. Operators can pin critical incident capsules so eviction never deletes active postmortem evidence.
</Step>
</Steps>

## Streaming Rollout Guardian and Fleet Contagion Radar

- **Rollout Guardian:** Compares canary and stable pod cohorts directly on the live stream during progressive deployments, surfacing error-signature or restart-rate divergence before lagging 5-minute scrape windows complete.
- **Fleet Contagion Radar:** Correlates simultaneous anomalies across clusters and namespaces and can trip a **wave circuit-breaker** before downstream promotion rings start.

## Console, CLI/TUI, and MCP access

You can inspect live streams, saved filters, and sealed Flight Recorder capsules across every Paprika surface:

- **Web Console:** Open **Stream** (`/dashboard/stream`) for a 60fps Web Worker–accelerated feed with anomaly drilldowns straight to the owning `Application`, active `Release` diff, and covering Insights dashboards.
- **Terminal TUI:** Run the interactive colorized stream TUI from the Paprika CLI with direct drilldowns into application health and logs.
- **MCP (`/mcp`):** Authenticated agents can list saved queries, inspect active anomalies, and retrieve sealed capsules (`stream_list_capsules`, `stream_get_capsule`) under the signed-in human's RBAC.

## Next steps

- Follow the [Unified Incident Triage Workflow](incident-triage-workflow.md) to pair Flight Recorder capsules with Insights workbenches.
- Read [Canary Rollouts](canary.md) and [Self-Healing and Recovery](self-healing.md) to configure automated rollout halts and deterministic rollbacks.
