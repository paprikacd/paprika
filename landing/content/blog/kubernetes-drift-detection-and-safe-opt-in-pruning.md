# Kubernetes GitOps drift detection and safe opt-in pruning: why auto-prune causes production outages

Few GitOps features have caused more accidental production outages than **blind automatic pruning**. A single malformed Helm value file, a conditionally skipped Kustomize overlay, or a renamed resource group renders zero manifests—and an eager controller with auto-prune enabled dutifully deletes live Deployments, Services, `ClusterRole`s, or PersistentVolumeClaims before anyone notices the pull request broke rendering.

Yet turning off drift visibility altogether leaves clusters full of orphaned resources and manual `kubectl edit` mutations that break future upgrades. The right engineering architecture separates **continuous, accurate drift detection** from **explicit, opt-in, previewed pruning**.

<Focus eyebrow="Inspect drift & prune controls" badge="syncOptions.prune: false default" title="Read the Paprika drift detection and opt-in pruning guide" href="../../../docs/guides/drift-and-prune.md" cta="Read drift & prune guide">
Review the exact ownership labels, `paprika.io/prune: "false"` guard annotation, cluster-scoped allowlist rules, and dry-run preview commands.
</Focus>

## How accurate drift detection actually works (`ScalableDiffEngine`)

Fast, trustworthy drift detection in Kubernetes is harder than running a naive YAML diff. Live cluster objects contain server-side defaults, controller-injected annotations, status blocks, and resources that share the same `Kind` across different API groups.

Paprika's `ScalableDiffEngine` solves this with four architectural invariants:

- **Label-scoped discovery (no blind cluster sweeps):** Rather than listing every resource in every namespace, Paprika queries live managed objects via explicit label selectors (`app.paprika.io/managed-by=paprika`, `app.paprika.io/name=<app>`), backed by our three-tier `CachedGVRResolver`.
- **API-group-qualified resource keys:** Every desired and live resource is keyed by its full API version and kind—so a Knative `serving.knative.dev/v1 Service` never collides with a core `v1 Service` of the same name.
- **Health evaluated from the same live fetch:** Workload health is assessed directly from `DiffResult.Live` (`health.AssessObject`) instead of making a second round of API requests, evaluating existence-only kinds (`ServiceAccount`, RBAC, `PodDisruptionBudget`) as `Healthy` when present rather than noisy `Unknown`.
- **Zero-allocation equality checks:** Hardened across our live `pprof` passes, `ScalableDiffEngine` compares `Deployment`, `NetworkPolicy`, selector coverage, and ignore rules at `0 B/op` and `0 allocs/op` on unchanged objects.

## Five guardrails that make opt-in pruning safe

In Paprika, deleting stale resources is **never** an invisible side effect of syncing:

| Safety guardrail | Paprika default & contract | Outage it prevents |
| --- | --- | --- |
| **Opt-in by default** | `SyncOptions.Prune` defaults to **`false`** | Prevents a broken Helm/Kustomize render or partial migration from wiping live workloads |
| **Ownerless & labeled only** | `pruneStaleResources` considers only live objects that are `paprika`-labeled, ownerless, and absent from the desired manifest set | Protects pods/ReplicaSets owned by controllers and workloads managed by Argo CD, Flux, or Helm |
| **Per-resource prune lock** | Any resource annotated **`paprika.io/prune: "false"`** is never pruned | Protects stateful resources (PVCs, databases, secrets, CRDs) even when prune is enabled on the Application |
| **Explicit cluster-scoped allowlist** | Cluster-scoped pruning defaults to `ClusterRole` and `ClusterRoleBinding`; setting a non-empty `SyncOptions.PruneClusterScopedKinds` replaces that default explicitly | Stops accidental deletion of cluster-wide CRDs, StorageClasses, or admission webhooks |
| **Never delete a `Release` to retry** | Every applied resource carries `app.paprika.io/release` so `cleanupManagedResources` cleans up only on deliberate Release deletion | Prevents operators from wiping live resources when troubleshooting a stalled rollout |

## The safe workflow before enabling prune on a live Application

<Steps>
<Step title="Confirm zero unintended drift first">
Leave `syncOptions.prune: false` while onboarding or migrating a service. Inspect the live diff until desired and observed manifests converge cleanly (`0 OutOfSync`).
</Step>
<Step title="Annotate stateful and shared resources">
Add `paprika.io/prune: "false"` to any PVC, `CustomResourceDefinition`, or shared secret that must survive manifest refactors.
</Step>
<Step title="Check the effective cluster-scoped allowlist and preview">
Verify `SyncOptions.PruneClusterScopedKinds` and your management policy, and preview the exact list of stale resources—including any `ClusterRole` or `ClusterRoleBinding`—before applying with `prune: true`.
</Step>
<Step title="Inspect controller logs and live inventory after apply">
Because a prune error can be logged without failing the entire release apply, verify controller logs and the live resource inventory immediately after enabling prune on a production namespace.
</Step>
</Steps>

<Important title="Coexisting with Argo CD or Flux? Keep prune off on both sides during handover">
When migrating a namespace between GitOps controllers, never delete an Argo CD `Application` with prune enabled before removing its finalizers or partitioning ownership—and keep Paprika's `syncOptions.prune: false` until the handover diff is verified clean.
</Important>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Tools · Interactive Diff" title="Preview desired-vs-observed manifest diffs offline" href="/paprika/tools/" cta="Open diff tool">
Paste desired and observed Kubernetes YAML into Paprika's client-side diff tool to flag image changes and replica drift.
</Card>
<Card eyebrow="Blog · Architecture" title="Kubernetes health and drift answer different questions" href="kubernetes-health-vs-drift.md" cta="Read article">
Why conflating desired-state sync with pod readiness hides live outages and manual cluster edits.
</Card>
<Card eyebrow="Docs · Interop" title="Coexist safely with Argo CD and Flux" href="../../../docs/guides/gitops-interoperability.md" cta="Read interop guide">
Exact ownership boundaries and safe handover checklists for multi-controller clusters.
</Card>
</CardGrid>
