# Paprika vs Argo CD: Architecture, Tradeoffs, and Decision Framework

Argo CD is a mature, CNCF-graduated GitOps continuous delivery controller with broad ecosystem adoption. Paprika is an early-stage, Apache 2.0 Kubernetes delivery, pipeline, progressive rollout, and observability platform designed to unify pinned release orchestration with live operational visibility.

> **Decision summary:** Choose **Argo CD** today if you need a battle-tested, large-ecosystem GitOps controller for mission-critical production fleets. Evaluate **Paprika** on a non-production cluster if you want unified `Application` + `Pipeline` + `Release` + `Stage` progression alongside native Prometheus/Loki/Tempo dashboards and governed MCP surfaces.

## Evidence-Backed Capability Matrix

| Dimension | Argo CD | Paprika | Paprika Status & Source Evidence |
| --- | --- | --- | --- |
| GitOps architecture | Declarative `Application` & `ApplicationSet` CRDs | `Application`, `ApplicationSet`, `Release`, `Stage`, `Template` CRDs | **Verified** — [api/pipelines/v1alpha1/application_types.go](../../../api/pipelines/v1alpha1/application_types.go) |
| Sync & drift diffing | Live vs desired diff, auto-sync, self-heal, prune | `ScalableDiffEngine` with apiVersion-qualified GVR keys, opt-in prune (`paprika.io/prune: "false"`) | **Verified** — [internal/engine/scalable_diff_test.go](../../../internal/engine/scalable_diff_test.go) |
| Built-in CI/delivery pipelines | Not built in (typically paired with Argo Workflows or GitHub Actions) | First-class `Pipeline` CRD backed by Kubernetes Jobs (opt-in `Sandbox` executor) | **Verified** — [internal/controller/pipelines/pipeline_controller.go](../../../internal/controller/pipelines/pipeline_controller.go) |
| Progressive canary rollouts | Separate project (Argo Rollouts) | Integrated `Stage` canary + `Rollout` controller with Istio/Gateway API traffic routing & decision receipts | **Verified** — [internal/controller/rollouts/](../../../internal/controller/rollouts/) |
| Multi-cluster delivery | Pull/push cluster secrets, ApplicationSets | In-cluster, direct kubeconfig, agent & satellite cluster inventory | **Verified** — [docs/guides/multi-cluster.md](../../../docs/guides/multi-cluster.md) |
| Multi-tenancy & RBAC | `AppProject`, SSO/OIDC, Casbin RBAC | `AppProject` source/destination/kind boundaries, OIDC RBAC, isolated sandbox quotas | **Verified** — [internal/governance/](../../../internal/governance/) |
| UI & observability | Resource tree UI; external Grafana needed for metrics/logs/traces | Light Blueprint Fleet Console + native Paprika Insights (36 charts, PromQL, Loki, Tempo, Pyroscope, OpenCost) | **Verified** — [docs/guides/insights.md](../../../docs/guides/insights.md) |
| Extensibility & plugins | Config Management Plugins, UI extensions | ConnectRPC API, Terraform provider, split-audience `/mcp` & `/observe/mcp` OAuth plugins | **Verified** — [docs/guides/mcp-client-setup.md](../../../docs/guides/mcp-client-setup.md) |
| Production maturity | CNCF Graduated, multi-year production track record | Early-stage (`v1alpha1`), evaluate on non-production clusters first | **Honest boundary** — [docs/guides/production-credibility.md](../../../docs/guides/production-credibility.md) |

## Migration, Coexistence, and Ownership Warnings

- **Do not reconcile the same resource with both controllers.** Argo CD tracks resources via `argocd.argoproj.io/tracking-id` while Paprika uses `app.paprika.io/managed-by=paprika`. Partition by namespace when running both in one cluster.
- **Disable pruning before detaching:** Turn off `syncPolicy.automated.prune` in Argo CD before moving a workload to a Paprika `Application`, and review Paprika's read-only preflight plan before enabling `syncOptions.prune: true`.
- See [GitOps Interoperability with Argo CD and Flux](../../../docs/guides/gitops-interoperability.md) and [Runnable Examples](/paprika/examples/) to test coexistence safely on Kind.
