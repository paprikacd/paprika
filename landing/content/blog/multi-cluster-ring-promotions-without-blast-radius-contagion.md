# Multi-cluster Kubernetes ring promotions: shipping one pinned SHA across clusters without fleet-wide contagion

Shipping a change simultaneously to every production Kubernetes cluster is the fastest way to turn a regional bug into a global outage. Yet the opposite extreme—maintaining separate Git branches per cluster and hand-editing Helm values across `dev`, `staging`, `prod-us`, and `prod-eu`—creates silent revision skew where nobody can be certain that what passed staging is actually what landed in production.

**Ring-based multi-cluster promotion** solves both halves of the problem: pin the exact resolved Git commit SHA **once**, advance that identical immutable artifact sequentially through isolated failure domains (`Ring 0 → Ring 1 → Ring 2`), and arm automated wave circuit-breakers that stop contagion before downstream clusters are touched.

<Focus eyebrow="Multi-cluster transport guide" badge="in-cluster · direct · satellite agent" title="Review Paprika's multi-cluster delivery architecture" href="../../../docs/guides/multi-cluster.md" cta="Read multi-cluster guide">
Compare direct API targets and satellite agent topologies, cluster inventory sync, and cloud provider enrichment across Vultr, GKE, EKS, and AKS.
</Focus>

## Why branch-per-cluster GitOps creates promotion drift

When teams use `dev`, `staging`, and `main` Git branches (or copy-pasted directory overlays) to promote across clusters, three subtle failure modes creep in:

- **Mutable branch resolution:** Between the time `staging` passes and `prod` syncs, another commit lands on the branch or a floating container tag (`:latest` or `:v1`) shifts underneath the manifest.
- **Blind simultaneous fan-out:** A single Git push triggers ten cluster reconcilers concurrently. If the release triggers a slow memory leak or a regional dependency timeout, all ten clusters degrade at the exact same minute.
- **No cross-cluster anomaly correlation:** Each cluster's monitoring stack alerts in isolation, forcing on-call engineers to notice manually that three clusters are failing with the same stack trace.

## Pin once, promote sequentially across failure domains

Paprika models multi-cluster delivery with three explicit Kubernetes CRDs—**`Cluster`**, **`Stage`**, and **`Release`**—working alongside `Paprika Stream`:

<Steps>
<Step title="Stamp the immutable commit SHA on Release creation">
When Paprika resolves a Git source, `stampTemplateSourceIdentity` pins the exact resolved commit SHA into the `Release` template spec. Promoting that `Release` from Ring 0 (`staging`) to Ring 1 (`prod-eu`) and Ring 2 (`prod-us`) renders the **exact same pinned commit**—never re-resolving a moving branch ref. (Never force-push over commits a release has pinned; immutable commit provenance is what guarantees reproducible renders and rollbacks.)
</Step>
<Step title="Connect clusters via direct or satellite agent transport">
Each `Stage` targets a registered `Cluster` CR (defaulting to the in-cluster target when omitted) using either `direct` Kubernetes API access or a reachable satellite apply `agent`. The cluster controller populates `status.inventory` (nodes, pods, namespaces, topology) automatically and detects the cloud provider (`vultr`, `gke`, `eks`, `aks`) from node `providerID` prefixes—keeping optional provider API enrichment (`status.provider.state`) strictly isolated so a cloud API outage never flips a healthy cluster's phase.
</Step>
<Step title="Enforce tenancy boundaries and arm Fleet Contagion Radar">
`AppProject` policies bound which namespaces and clusters each team can target. As Wave A deploys, `Paprika Stream` watches built-in protobuf resources and on-demand CRDs across up to 100 clusters; if **Fleet Contagion Radar** detects correlated crash loops, error-log spikes, or canary divergences across pods or clusters, the **wave circuit-breaker** halts downstream promotion rings before Ring 2 ever starts.
</Step>
</Steps>

## Designing practical promotion rings

| Ring | Target clusters | Gate requirements before advancing | Blast radius if broken |
| --- | --- | --- | --- |
| **Ring 0 (Canary / Staging)** | Internal staging or dogfood cluster (e.g. `omega`) | `0 OutOfSync` drift, healthy pods, CEL + Prometheus SLO gates, smoke tests | Zero external customer traffic |
| **Ring 1 (Prod Wave A)** | Single low-volume production region or shard | Progressive Istio / Gateway API canary (`10% → 50% → 100%`) + soak window + `RolloutGuardian` clean | Isolated to one regional shard |
| **Ring 2 (Prod Fleet)** | Remaining production clusters across VKE, GKE, EKS, or AKS | Ring 1 soak clean + Fleet Contagion Radar quiet + optional manual approval gate | Halted automatically if Ring 1 trips breaker |

<Important title="Never let cloud-provider metadata break delivery">
Multi-cloud fleets routinely hit transient IAM, billing, or provider API rate limits. In Paprika, cloud enrichment credentials (`credentialsSecretRef` or ambient IRSA / GKE Workload Identity / Azure WI) enrich inventory metadata asynchronously and report sanitized state in `status.provider.state`—they never alter the cluster's delivery phase or leak credential details into status reasons.
</Important>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Blog · Progressive Delivery" title="Automated canary rollbacks with Gateway API & Istio" href="canary-rollback-automation-gateway-api-istio-prometheus.md" cta="Read article">
Combine fail-closed Prometheus analysis with streaming `RolloutGuardian` inside every production ring.
</Card>
<Card eyebrow="Blog · Topology" title="Multi-cluster Kubernetes topologies & failure isolation" href="multi-cluster-kubernetes-deployments.md" cta="Read architecture">
Compare hub-and-spoke, direct-access, and satellite agent topologies in depth.
</Card>
<Card eyebrow="Examples · Kind" title="Run multi-cluster recovery locally on Kind" href="/paprika/examples/" cta="Try Kind example">
Test `04-multi-cluster-recovery` and `03-github-actions-promote` reproducibly in a local Kind lab.
</Card>
</CardGrid>
