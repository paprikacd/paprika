# Paprika vs Flux CD: GitOps Reconciliation, Pipelines, and Operational Visibility

Flux CD is a CNCF-graduated, toolkit-based GitOps system built around composable controllers (`source-controller`, `kustomize-controller`, `helm-controller`). Paprika combines declarative source resolution and reconciliation with explicit pinned `Release` promotion, optional in-cluster `Pipeline` jobs, and a built-in web console and Insights observability suite.

> **Decision summary:** Choose **Flux CD** if you prefer a headless, CLI/CRD-first CNCF-graduated toolkit with minimal UI footprint and mature HelmRelease automation. Evaluate **Paprika** if you want explicit release records, staged promotion gates, integrated canary analysis, and built-in observability dashboards without assembling separate UI and rollout stacks.

## Evidence-Backed Capability Matrix

| Dimension | Flux CD | Paprika | Paprika Status & Source Evidence |
| --- | --- | --- | --- |
| Source & reconciliation | `GitRepository`, `OCIRepository`, `Kustomization`, `HelmRelease` | `Application` + immutable commit-SHA `Release` records with Helm SDK & Kustomize renderers | **Verified** — [internal/source/](../../../internal/source/) and [internal/engine/helm_sdk_renderer.go](../../../internal/engine/helm_sdk_renderer.go) |
| Drift & pruning | Server-side apply drift detection & GC pruning | `ScalableDiffEngine` desired/live diff + opt-in `prune` with explicit cluster-scoped allowlist | **Verified** — [internal/controller/pipelines/sync_options_test.go](../../../internal/controller/pipelines/sync_options_test.go) |
| Pipelines & pre-deploy jobs | External CI required | Built-in `Pipeline` CRD backed by Kubernetes Jobs + opt-in `Sandbox` execution | **Verified** — [docs/guides/pipelines.md](../../../docs/guides/pipelines.md) |
| Canary rollouts | Separate tool (Flagger) | Built-in `Rollout` controller + `Stage` canary + Prometheus/HTTP analysis | **Verified** — [docs/guides/canary.md](../../../docs/guides/canary.md) |
| Web UI & fleet dashboards | Headless core (third-party UIs such as Weave GitOps / Headlamp) | Built-in Fleet Console + Paprika Insights (36 in-tree SVG chart types) | **Verified** — [docs/frontend.md](../../../docs/frontend.md) |
| Multi-tenancy | Namespace-scoped service account impersonation | `AppProject` allowlists, OIDC RBAC, per-project sandbox quotas & credential isolation | **Verified** — [internal/sandboxes/policy.go](../../../internal/sandboxes/policy.go) |
| Production maturity | CNCF Graduated, proven at large scale | Early-stage (`v1alpha1`), evaluate on non-production clusters | **Honest boundary** — [docs/guides/production-credibility.md](../../../docs/guides/production-credibility.md) |

## Interoperability & Migration Notes

- Keep Flux `Kustomization` and `HelmRelease` targets in platform namespaces (`flux-system`, `monitoring`, `ingress`) while testing Paprika in dedicated application namespaces.
- Set `spec.prune: false` on a Flux `Kustomization` before removing an application from Flux so Flux does not delete live Deployments during handover. Read [GitOps Interoperability](../../../docs/guides/gitops-interoperability.md) for the full checklist.
