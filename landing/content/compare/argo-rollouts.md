# Paprika vs Argo Rollouts: Progressive Delivery, Traffic Routing, and Release Evidence

Argo Rollouts is a dedicated Kubernetes progressive delivery controller that replaces `Deployment` with a `Rollout` CRD supporting canary, blue-green, experiments, and many ingress/mesh integrations. Paprika integrates canary progression and analysis directly into its `Stage` and `Rollout` delivery model alongside source pinning and release observability.

> **Decision summary:** Choose **Argo Rollouts** if you already standardize on Argo CD and need its broad catalog of ingress/mesh plugins (ALB, NGINX, Traefik, SMI, Contour, Istio, Gateway API) in mature production clusters. Evaluate **Paprika** if you want progressive rollouts tied directly to immutable `Release` snapshots, typed decision receipts, and live Insights dashboards.

## Evidence-Backed Capability Matrix

| Dimension | Argo Rollouts | Paprika | Paprika Status & Source Evidence |
| --- | --- | --- | --- |
| Traffic routers | Istio, Gateway API, NGINX, ALB, Contour, Traefik, Ambassador, Apisix | Istio `VirtualService` & Kubernetes Gateway API `HTTPRoute` | **Verified** (Istio/Gateway API); other ingress controllers **Unsupported** — [api/pipelines/v1alpha1/stage_types.go](../../../api/pipelines/v1alpha1/stage_types.go) |
| Analysis metrics & gates | Prometheus, Datadog, New Relic, Kayenta, Wavefront, Web, Job | HTTP probes, pod metrics (`errorRate`, `latencyP99`, `restartRate`), Prometheus `AnalysisTemplate`/`AnalysisRun` | **Verified** — [internal/controller/pipelines/analysisrun_controller.go](../../../internal/controller/pipelines/analysisrun_controller.go) |
| Rollback binding & receipts | Automatic abort to stable ReplicaSet | Typed `RollbackBinding` bound to exact prior snapshot hash + durable `RolloutDecision` receipts | **Verified** — [internal/engine/rollback_plan_test.go](../../../internal/engine/rollback_plan_test.go) and [internal/engine/rollout_decision_test.go](../../../internal/engine/rollout_decision_test.go) |
| Read-only preflight plan | `kubectl argo rollouts` status & dry-run | Target-aware read-only `DeploymentPreflight` checking cluster readiness, capacity & rollback safety | **Verified** — [internal/engine/deployment_preflight_test.go](../../../internal/engine/deployment_preflight_test.go) |
| Delivery & observability integration | Separate UI / Grafana dashboards | Unified release timeline, live metrics, trace waterfalls, and incident workbenches | **Verified** — [docs/guides/canary.md](../../../docs/guides/canary.md) |
| Production maturity | CNCF Graduated sub-project | Early-stage (`v1alpha1`) | **Honest boundary** — [docs/guides/production-credibility.md](../../../docs/guides/production-credibility.md) |

## Interoperability Warning

Do not point both an Argo `Rollout` and a Paprika `Stage.trafficRouter` at the same Istio `VirtualService` or Gateway API `HTTPRoute`. Assign one controller per traffic route object and test rollback behavior with [Example 02: Istio Canary & Rollback](/paprika/examples/).
