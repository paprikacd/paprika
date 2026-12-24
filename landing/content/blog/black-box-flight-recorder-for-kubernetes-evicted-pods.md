# A Black-Box Flight Recorder for Kubernetes: why evicted pods and disappearing Events blind on-call teams

Every Kubernetes engineer knows the sinking feeling of running `kubectl logs --previous` two minutes too late. A container hit an `OOMKilled` ceiling or panicked during a canary traffic shift, the ReplicaSet scaled down or a node evicted the pod, and the exact stack trace that explained the outage evaporated along with the container filesystem. Meanwhile, Kubernetes `Event` objects expire out of etcd after one hour by default, leaving tomorrow's postmortem team staring at a blank timeline.

Shipping every line of stdout from every healthy pod across thirty clusters into a central log index is expensive—and still misses transient Kubernetes resource status transitions and CRD state flips. What Kubernetes operations actually needs is the same primitive aviation figured out decades ago: a **Black-Box Flight Recorder** that keeps a lightweight rolling pre-incident buffer in memory and freezes a complete forensic capsule the instant something goes wrong.

![Signal Line illustration showing Kubernetes workload blocks streaming into a bounded ring buffer and freezing a sealed Flight Recorder capsule on anomaly](../../../docs/images/stream-flight-recorder-flow.png)

<Focus eyebrow="Read the full reference" badge="internal/stream · OpenAPI v3 CEL" title="Configure Paprika Stream and Black-Box Flight Recorder" href="../../../docs/guides/stream-and-flight-recorder.md" cta="Read Stream guide">
See how two-tier protobuf/CRD watching, AttentionTracker scoring, CEL triggers, and disk-backed gzip LRU capsules work in production.
</Focus>

## Why standard log shipping and `kubectl` fail during fast Kubernetes crashes

Three properties of Kubernetes make ephemeral evidence disappear right when you need it most:

1. **Pod evictions and ReplicaSet churn:** When a canary aborts or a HorizontalPodAutoscaler scales in, terminated pods are garbage-collected before an on-call responder finishes switching kubeconfigs.
2. **One-hour etcd Event TTL:** `Warning` events (`FailedScheduling`, `FailedMount`, `Unhealthy`, `Evicted`) are ephemeral by design—if nobody scrapes them into an external store or buffers them in flight, they vanish.
3. **CRD status blind spots:** Modern Kubernetes outages frequently happen inside CustomResources (`Certificate`, `HTTPRoute`, `ExternalSecret`, `Application`) whose transient `.status.conditions` flip back before a human inspects `kubectl describe`.

## How Paprika's Black-Box Flight Recorder captures what matters

Inside **Paprika Stream** (`internal/stream`), the Flight Recorder avoids paying central-ingestion costs for quiet workloads while guaranteeing zero lost forensics on failing ones:

<Steps>
<Step title="Score workload activity continuously over native protobuf">
`Paprika Stream` watches core Kubernetes resources over native protobuf informers and scores every workload (`0–100`) in `AttentionTracker`. Healthy pods stay quiet; warning events, restart spikes, or crash loops immediately promote the workload into `HOT` attention and attach targeted pod log tailing.
</Step>
<Step title="Trigger on live CRDs with OpenAPI v3 CEL expressions">
Instead of polling full JSON for every CRD in the cluster, Paprika watches CRDs via lightweight `PartialObjectMetadata` and evaluates two-stage **CEL recording triggers** (`O(1)` fast-path index + compiled `cel-go` AST) with autocomplete discovered directly from live cluster OpenAPI v3 schemas.
</Step>
<Step title="Freeze pre-window + post-window evidence into a pin-safe gzip LRU">
The moment an anomaly or CEL trigger fires, Paprika freezes the rolling pre-incident ring (`T0 - 120s` from the `Hot 5m · Warm 30m` horizon), appends post-incident stderr logs and full Kubernetes YAML snapshots, and seals the capsule into a disk-backed gzip LRU (~9.3× compression). Responders can pin active incident capsules so LRU eviction never drops postmortem evidence.
</Step>
</Steps>

## From forensic capsule directly to Release diff and rollback

Because every sealed capsule carries the exact shared `EntityKey` used by Paprika's delivery controller and Insights, opening a capsule in the **Stream** console, CLI/TUI, or `/mcp` (`stream_list_capsules`, `stream_get_capsule`) links straight to the owning `Application`, its active SHA-pinned `Release`, its live desired-state diff, and its `covers`-bound Insights dashboards.

<CardGrid cols="3">
<Card eyebrow="Docs · Stream" title="Paprika Stream & Flight Recorder guide" href="../../../docs/guides/stream-and-flight-recorder.md" cta="Read guide">
Full configuration and architecture reference for protobuf streaming, CEL triggers, and capsules.
</Card>
<Card eyebrow="Blog · Incident Response" title="Cutting TTD and TTR by removing navigation tax" href="reducing-ttd-and-ttr-in-kubernetes-by-consolidating-navigation.md" cta="Read article">
How freezing pre-incident evidence and unifying navigation compresses incident timelines.
</Card>
<Card eyebrow="Blog · Deep Dive" title="100-cluster protobuf streaming & Rollout Guardian" href="real-time-kubernetes-stream-flight-recorder-cel-crds.md" cta="Read deep dive">
Scale benchmarks across 100 emulated clusters and 1,700 live SharedInformers.
</Card>
</CardGrid>
