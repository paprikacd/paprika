# Migrating from Argo CD and Argo Rollouts to Paprika

Teams rarely migrate off Argo CD, Argo Rollouts, and Grafana glue in a single weekend—and they shouldn't. The safest migration path is **read-path-first coexistence**: connect Paprika's Observability Gateway, Insights, and Stream to your live clusters while Argo CD keeps reconciling workloads, then hand over delivery **one namespace or pilot service at a time** with strict single-owner boundaries.

<Focus eyebrow="Compare architectures first" badge="Evidence-Backed Tradeoffs" title="Read Paprika vs Argo CD and Paprika vs Argo Rollouts" href="/paprika/compare/argocd/" cta="Compare Paprika vs Argo CD">
Review a factual comparison across GitOps sync, diffing, built-in pipelines, progressive delivery, observability, and maturity before planning your migration.
</Focus>

## Concept mapping: Argo CD + Argo Rollouts + Grafana → Paprika

| Existing stack concept | Paprika equivalent | Key architectural difference |
| --- | --- | --- |
| **Argo CD `Application`** | `Application` + `Release` + `Template` (`pipelines.paprika.io/v1beta1`) | Separates immutable SHA-pinned `Release` history from desired-state drift and live resource health |
| **Argo CD `AppProject`** | `AppProject` | Governs allowed clusters, namespaces, repos, and optional `Sandbox` egress/spend quotas |
| **Argo Rollouts `Rollout`** | `Stage` + `Release` (Rolling, Blue-Green, Canary) | Drives standard Kubernetes `Deployment` + Istio `VirtualService` / Gateway API `HTTPRoute` without a separate rollout operator |
| **Argo Rollouts `AnalysisTemplate`** | `AnalysisTemplate` + `AnalysisRun` + `spec.healthChecks` | Fail-closed Prometheus/CEL/HTTP checks plus live streaming `RolloutGuardian` |
| **Argo Workflows (delivery jobs)** | `Pipeline` (`Job` default + opt-in `Sandbox`) | Native Job-backed delivery steps integrated directly into promotion rings and execution journals |
| **Argo CD Grafana annotation URLs** | Declarative Insights `covers` selector rules | Resolves covering dashboards automatically per `Application` with 9 explicit coverage states (no fake zeroes) |
| **External log/event race on crash** | `Paprika Stream` + Black-Box Flight Recorder | Buffers `T0 - 120s` pre-window events, stderr logs, and YAML into pin-safe gzip capsules before eviction |

## Phase 1: Coexist read-only (zero workload changes)

Install Paprika alongside Argo CD without creating a single Paprika `Application` that targets an Argo-managed namespace:

1. Register your existing Prometheus, Loki, Tempo, Pyroscope, and OpenCost backends via `ObservabilityProvider` resources (keeping credentials in `observability.paprika.io/credentials=true` Secrets).
2. Enable **Paprika Stream** and **Black-Box Flight Recorder** in read-only mode on your cluster so on-call engineers immediately get evicted-pod forensics and OpenAPI v3 CEL CRD triggers.
3. Connect developer assistants to `/observe/mcp` (`paprika:observe`) for read-only triage.

## Phase 2: Hand over one pilot namespace safely (no dual-reconcilers)

<Warning title="Never run two GitOps reconcilers against the same Kubernetes object">
Pointing both Argo CD and Paprika at the same Deployment causes continuous diff/apply thrash and label fights. Always partition strictly by namespace (or remove the workload from Argo CD first).
</Warning>

Follow this exact sequence for each pilot service or namespace:

<Steps>
<Step title="Disable auto-sync and pruning on the departing Argo CD Application">
Before touching the Argo CD `Application`, set `automated: null` (or disable `prune` and `selfHeal`) so Argo CD cannot revert changes or delete live pods during handover.
</Step>
<Step title="Delete the Argo CD Application non-cascading (preserve live workloads)">
Remove the Argo CD `Application` **without** cascade deletion (`kubectl patch application <name> -n argocd --type=json -p='[{"op":"remove","path":"/metadata/finalizers"}]'` followed by `kubectl delete application <name> -n argocd --cascade=orphan` or via the Argo CLI with `--cascade=false`) so every live Deployment, Service, ConfigMap, and PVC stays running untouched.
</Step>
<Step title="Create the Paprika Application with syncOptions.prune: false">
Apply the matching Paprika `Application` targeting the same Git repo and path with `syncOptions.prune: false` (Paprika's safe default). Verify `ScalableDiffEngine` converges to `status.outOfSync == 0` and `status.health == Healthy`.
</Step>
<Step title="Attach covers dashboards and test a canary or rollback">
Add a `covers` rule on the service's Insights dashboard matching the migrated `Application`, then validate a real deployment and deterministic rollback in staging before moving the next namespace.
</Step>
</Steps>

## Phase 3: Replace Argo Rollouts and Grafana glue cleanly

- **Replacing Argo Rollouts:** Convert `Rollout` traffic steps to standard Kubernetes `Deployment` manifests paired with Paprika `Stage` canary steps targeting Istio `VirtualService` or Gateway API `HTTPRoute`, and move Prometheus checks into Paprika `AnalysisTemplate` resources (which fail closed on empty queries).
- **Retiring Grafana deep-link annotations:** Remove `link.argocd.argoproj.io/*` annotations once the service's Insights dashboards declare `covers` selectors and pass `query_dashboard` / `ui/e2e/insights-service-overview.e2e.mjs` coverage checks.

## When to keep Argo CD in place

If specific namespaces depend on custom Argo Rollouts third-party traffic-router plugins without Gateway API or Istio equivalents, or organizational policy requires keeping an existing Argo CD instance for legacy workloads, use [GitOps Interoperability](gitops-interoperability.md) to run Paprika and Argo CD side by side cleanly across partitioned namespaces.

## Related guides

- [GitOps Interoperability (Argo CD & Flux Coexistence)](gitops-interoperability.md)
- [Drift Detection and Safe Opt-In Pruning](drift-and-prune.md)
- [Linking Dashboards to Applications](linking-dashboards.md)
- [The Tool-Sprawl Consolidation Playbook](/paprika/blog/platform-engineering-tool-sprawl-consolidation-playbook/)
