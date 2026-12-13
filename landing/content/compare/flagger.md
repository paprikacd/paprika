# Paprika vs Flagger: Automated Canary Analysis and Rollout Control

Flagger is a Flux ecosystem progressive delivery operator that watches standard Kubernetes `Deployment` or `DaemonSet` workloads and automatically creates primary/canary Services and traffic splits. Paprika models rollouts through explicit `Release`, `Stage`, and `Rollout` records with approval gates, preflight checks, and integrated observability.

> **Decision summary:** Choose **Flagger** if you use Flux and want hands-off, event-driven canary automation over existing `Deployment` manifests with broad service-mesh support. Evaluate **Paprika** if you want explicit promotion rings, human approval gates, typed rollback bindings, and unified delivery + dashboard visibility.

## Evidence-Backed Capability Matrix

| Dimension | Flagger | Paprika | Paprika Status & Source Evidence |
| --- | --- | --- | --- |
| Canary trigger model | Watches `Deployment` spec/ConfigMap/Secret changes | Explicit pinned-SHA `Release` records with ring-based `Stage` progression | **Verified** — [internal/controller/pipelines/release_controller.go](../../../internal/controller/pipelines/release_controller.go) |
| Traffic shifting | Istio, Linkerd, App Mesh, Contour, Gloo, NGINX, Gateway API | Istio `VirtualService` and Gateway API `HTTPRoute` | **Verified** (Istio/Gateway API); Linkerd/App Mesh/Gloo **Unsupported** — [docs/guides/canary.md](../../../docs/guides/canary.md) |
| Approval & promotion gates | Confirm-rollout / confirm-promotion webhooks | Built-in manual, webhook, and Slack approval gates + smoke/duration gates | **Verified** — [api/pipelines/v1alpha1/stage_types.go](../../../api/pipelines/v1alpha1/stage_types.go) |
| Metric analysis | Prometheus, Datadog, CloudWatch, New Relic, InfluxDB, Graphite | Prometheus, HTTP probes, Kubernetes pod metrics + Insights alert dry-runs | **Verified** — [internal/controller/pipelines/analysis_manager.go](../../../internal/controller/pipelines/analysis_manager.go) |
| Rollout visibility & triage | External Prometheus/Grafana dashboards | Built-in Fleet Console + Insights dashboards, trace waterfalls & recovery rehearsal | **Verified** — [docs/guides/insights-workbenches.md](../../../docs/guides/insights-workbenches.md) |
| Production maturity | Mature Flux CNCF ecosystem project | Early-stage (`v1alpha1`) | **Honest boundary** — [docs/guides/production-credibility.md](../../../docs/guides/production-credibility.md) |

## Decision Framework

Use **Flagger** when your team wants Flux-native automation on existing Deployments without adopting a new release CRD. Use **Paprika** when you want release governance, multi-stage approvals, and telemetry verification inside one control plane.
