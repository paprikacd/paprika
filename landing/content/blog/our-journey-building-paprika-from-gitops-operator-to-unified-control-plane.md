# Building Paprika: our journey from a GitOps operator to a unified Kubernetes delivery and observability platform

Paprika did not start out as an attempt to build an all-in-one platform. It started with a much narrower frustration: every time we ran Kubernetes deployments across multiple clusters, we could tell *whether manifests had been applied*, but we could not reliably answer the three questions that actually matter in production—**which exact commit is running, whether live resources are healthy or merely synced, and what the service's real telemetry looks like right now**.

Over dozens of releases and months of dogfooding Paprika against our own live VKE cluster (`omega`), every major subsystem in Paprika grew directly out of an operational gap we hit in production. This is the honest engineering story of how a focused Kubernetes operator evolved into a unified delivery, streaming, and observability control plane—including the architectural bets that paid off and the profiling battles that kept it lean.

<Focus eyebrow="Try what we built" badge="27 dashboards · 36 chart types" title="Explore Paprika Insights in the live Demo Explorer" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane" cta="Open Demo Explorer">
Inspect the real Insights console running in fixture mode in your browser—or follow the five-step captured Fleet console tour to see an Application from inventory to pod logs.
</Focus>

## Stage 1: Getting the GitOps primitives honest

Early on, we learned that conflating **desired-state drift** with **workload health** hides real incidents. A Deployment can match Git byte-for-byte while its pods crash-loop; conversely, a healthy service can carry manual `kubectl edit` drift that will silently blow up on the next deploy.

So we anchored Paprika's system of record on explicit Kubernetes CustomResourceDefinitions—`Application`, `Release`, `Stage`, `Template`, `Pipeline`, and `Cluster`—with invariants that we still enforce in every release today:

- **Immutable commit pinning:** Every `Release` stamps the resolved Git commit SHA into its template spec (`stampTemplateSourceIdentity`) so renders and rollbacks are deterministic.
- **Health vs. drift separation:** `ScalableDiffEngine` computes API-group-qualified diffs (distinguishing, for example, a Knative `Service` from a core `v1/Service`) using label selectors and targeted GVR queries rather than scanning entire namespaces, while resource health is assessed directly off the live objects the diff already fetched.
- **Safe opt-in pruning and rollback:** Pruning defaults to `false` (`syncOptions.prune`) and respects `paprika.io/prune: "false"`. Deleting a `Release` is never used to retry a rollout.
- **v1beta1 graduation and durable journals:** In `v0.8.0` and `v0.9.0`, we added a split-plane durable execution journal, automated Kind Helm upgrade/rollback soak gates, and graduated 16 core CRDs to `v1beta1` with lossless dual-version serving.

## Stage 2: Why we built Paprika Insights (with zero charting-library bloat)

Once delivery pipelines, blue-green cutovers, and Istio/Gateway API canaries were working reliably, we hit the second wall: **every time a rollout paused or failed, engineers left Paprika to hunt through external dashboard tools**. Worse, when dashboards broke or metrics stopped scraping, panels silently drew flat zero lines that looked healthy.

We built **Paprika Insights** and the **Observability Gateway** around three engineering constraints:

1. **Zero storage lock-in:** Connect to the Prometheus, Loki, Tempo, OTLP, Grafana Pyroscope, OpenCost, cloud monitoring, and read-only PostgreSQL backends teams already operate, keeping credentials locked in Kubernetes Secrets inside the gateway.
2. **Zero charting-library bloat:** Rather than pulling in heavyweight third-party charting wrappers, we wrote **36 in-tree SVG chart renderers** backed by pure TypeScript data transforms, paired 1:1 with a **pure-Go native renderer** (`internal/insights/render`) so browser views, CLI exports, and MCP snapshots draw the exact same charts with identical tokens and truthfulness rules.
3. **Truthfulness as a contract:** Nine explicit evidence coverage states separate `zero_valued` from `no_data`, `stale`, `partial`, and `failed`. Dashboards declare `covers` selectors binding directly to Kubernetes `Application` resources, and every dashboard write requires an exact ETag with 20-revision history and semantic diffs.

## Stage 3: Split-audience OAuth MCP for humans and AI agents

When Model Context Protocol (MCP) arrived, we saw teams plugging single cluster-admin tokens into chat clients and hoping prompts would behave. That violated everything we care about in production operations.

Instead, we split Paprika's MCP architecture into two independent surfaces on the same hostname with separate OAuth audiences:

- **`/mcp`** for fleet delivery inspection, drift, resource health, stream capsules, and gated release actions.
- **`/observe/mcp`** for bounded telemetry queries (`paprika:observe`) and schema-validated dashboard authoring (`paprika:insights:write`), with both scopes still enforcing the signed-in human's exact Kubernetes RBAC and Insights permissions.

Agents use the same closed verification loop humans do: discover real providers and metric schemas (`get_insights_schema`), author with exact ETags, execute live queries (`query_dashboard`), and visually inspect rendered PNG/SVG snapshots (`render_dashboard`).

## Stage 4: Paprika Stream and the Black-Box Flight Recorder

Even with unified dashboards and MCP, one huge blind spot remained during real incidents: **ephemeral Kubernetes state disappears before anyone looks**. Evicted pods take their last stderr lines with them, Kubernetes Events expire out of etcd, and custom resources flip through transient error states between scrapes.

That pushed us to build **Paprika Stream** (`internal/stream`):

- **Two-tier Kubernetes ingestion:** Always-on protobuf informers for core built-in resources, paired with on-demand `PartialObjectMetadata` watches for CRDs that only promote to full JSON reads through a 24-worker coalescing LRU pool when an entity heats up or matches a CEL trigger.
- **Black-Box Flight Recorder:** Continuously buffers a bounded pre-incident horizon ring (`Hot 5m · Warm 30m`) and freezes pre/post telemetry plus Kubernetes YAML snapshots into a pin-aware, disk-backed gzip LRU (~9.3× compression) whenever an anomaly or OpenAPI v3 CEL trigger fires.
- **100-cluster verification:** Tested against an authentic in-process HTTP/2 TLS Kubernetes API emulator running **100 clusters × 10 CRDs (1,700 real `client-go` SharedInformers)**—bringing 100-cluster attach time down from `10.3 s` to `60–106 ms` and dynamic CRD wire transfer down `335×`.

## Stage 5: Hardening in production with continuous live `pprof`

A unified control plane only earns trust if its own footprint stays small and predictable. Rather than guessing at performance from microbenchmarks alone, we run Paprika continuously on our live Omega VKE cluster and have shipped **six consecutive `pprof`-driven optimization passes** against real production CPU, heap, and allocation profiles.

Some of the concrete wins verified directly in live production profiles and Go benchmarks:

| Subsystem | What live `pprof` revealed | Measured improvement |
| --- | --- | --- |
| **Controller steady-state footprint** | Status echo loops, full Pod metadata lists, and uncached diff/render work | `controller-manager` RSS cut from **`592–732 MiB` → `~177–268 MiB`**; alloc rate cut **`~444 MB/min → ~93 MB/min`** |
| **CEL health checks (`internal/health`)** | Recompiling `cel.Env` + marshaling full `app.Spec`/`app.Status` on every `http.statusCode == 200` probe | **`>100×` faster** (`~184 µs → 0.87–1.55 µs`), **`-98.9%` bytes** (`63.7 KB → 689 B`), **`994 → 5 allocs`** |
| **Diff engine (`internal/engine`)** | `[]string` path allocations, `GetLabels()`/`GetAnnotations()` copies, unconditional NetworkPolicy `DeepCopy`, re-parsing cache selectors | **`0 B/op`, `0 allocs/op`** across Deployment, NetworkPolicy, selector coverage, and ignore checks |
| **Status writes & pinned renders** | Full-object `MergeFrom` double-marshaling on health ticks and repeated repo-server RPCs for unchanged pinned SHAs | Direct RFC 7396 `RawPatch` for health and `ObservedAt` ticks + 5-minute pinned `manifestRenderCache` |
| **Insights query & native PNG renderer** | Duplicate Prometheus JSON unmarshals and per-pixel gradient boxing | Prometheus decode **`-83%` to `-88%` latency / `-99.1%` allocs**; PNG dashboard render **`225,499 → 4,184 allocs` (-98.1%)** |
| **Cluster pod counting & Stream LRU** | `ResourceVersion="0"` bypassing `Limit: 1` pagination, `@rv`-keyed CRD cache retaining stale versions, triple JSON log unmarshaling | Paginated `Limit: 1` + `Table` `includeObject=None` pod counting; 1-slot-per-CRD LRU; **`-59.5%` log ingest allocs** |

## Stage 6: Redesigning the whole console as "One Line"

The final piece was visual and navigational honesty. As Paprika gained pipelines, stages, rollouts, sandboxes, Insights workbenches, and Stream, a traditional sidebar-and-card-grid admin UI started recreating the same cognitive clutter we were trying to eliminate.

So we rebuilt the console and public site around **One Line**: one continuous route from commit to live workload, using our Signal Line tokens (ink, paper, restrained paprika red strictly for what is live), square tooltips, flat marks, and zero decorative card noise. Every page hangs directly off the lifecycle of the system you operate—so moving from a fleet overview to an application, its active release diff, its live stream, and its covering Insights dashboards feels like stepping along one rail rather than changing applications.

<Note title="Still open-source, still evolving in public">
Every architecture claim in this post maps directly to code, tests, and CI contracts in the public repository. Nothing is hidden behind proprietary ingestion pipelines or closed-source enterprise plugins.
</Note>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Blog · Architecture" title="The case for monolith platform orchestration" href="the-case-for-monolith-platform-orchestration.md" cta="Read article">
Why consolidating delivery, streaming, and observability removes tool-sprawl glue.
</Card>
<Card eyebrow="Blog · Stream" title="Paprika Stream, Flight Recorder & CEL CRDs" href="real-time-kubernetes-stream-flight-recorder-cel-crds.md" cta="Read deep dive">
Inside our 100-cluster protobuf streamer, disk-gzip LRU capsules, and Rollout Guardian.
</Card>
<Card eyebrow="Docs · Get Started" title="Deploy your first Application" href="../../../docs/getting-started.md" cta="Follow quickstart">
Install the Paprika CLI and operator on Kind or an existing cluster in minutes.
</Card>
</CardGrid>
