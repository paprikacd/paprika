# Control Plane Architecture and Modular Roles

Paprika is engineered as a **modular monolith control plane**: one versioned Go codebase and Helm chart sharing a single Kubernetes CustomResourceDefinition (CRD) model, compiled into one binary and deployed across **six focused, independently scaled Kubernetes Deployments**.

This architecture gives platform teams the schema cohesion, unified RBAC, and zero-glue navigation of a single platform while preserving the failure isolation and independent scaling of separate services.

![Signal Line architectural illustration of six modular control-plane roles united on one shared datum line plugging into open backends](../images/control-plane-six-roles.png)

## Six independently scaled deployment roles

In production (`deploymentMode: split`), Paprika runs six focused roles so high-volume dashboard queries, Git rendering, or webhook bursts never starve Kubernetes reconciliation loops:

| Role | Entrypoint / Mode | Responsibility & isolation boundary |
| --- | --- | --- |
| **`controller-manager`** | `--mode=operator` | Reconciles `Application`, `Release`, `Stage`, `Template`, `Pipeline`, `Cluster`, `AppProject`, `Sandbox`, and policy CRDs with leader election |
| **`repo-server`** | `--mode=repo-server` | Isolates immutable content-addressed Git mirrors, Helm template rendering, and Kustomize builds away from the reconciler |
| **`webhook-receiver`** | `--mode=webhook` | Terminates incoming Git push webhooks at the edge without exposing the operator or API server directly |
| **`api-server`** | `--mode=api` | Serves the compiled One Line web console, Connect-RPC API, durable execution journal, `Paprika Stream` engine, and Fleet `/mcp` |
| **`observability-gateway`** | `--mode=observability-gateway` | Enforces caller-delegated RBAC, server-side Secret credentials, bounded queries, and `/observe/mcp` (plus optional loopback Chromium screenshot worker) |
| **`insights`** | Insights service | Persists validated dashboards, saved queries, 20-revision ETag history, 36 chart schemas, and the 1:1 pure-Go native chart renderer |

## Shared Kubernetes CRD system of record

All delivery and cluster topology state lives cleanly in Kubernetes etcd via versioned CRDs (16 core CRDs graduated to `v1beta1` with lossless dual-version serving):

- **`Application`, `Release`, `Stage`, `Template`, `Pipeline`:** Declarative delivery graph with immutable commit-SHA pinning (`stampTemplateSourceIdentity`) and separate desired-state drift vs. resource health evaluation.
- **`Cluster` and `AppProject`:** Multi-cluster connection modes (`in-cluster`, `direct`, satellite `agent`), live inventory, non-blocking cloud provider enrichment (`vultr`, `gke`, `eks`, `aks`), and namespace/quota boundaries.
- **`ObservabilityProvider`:** Points the gateway at your existing telemetry stores with credentials kept in Kubernetes Secrets labeled `observability.paprika.io/credentials=true`.
- **`Sandbox` and `SandboxRun` (`sandboxes.paprika.io/v1alpha1`):** Opt-in isolated compute execution with `AppProject` egress/spend quotas and lease fencing while keeping native Kubernetes `Job`s as default.

## Open storage and traffic backends (zero lock-in)

Paprika consolidates **control-plane orchestration, RBAC, and navigation** without forcing proprietary storage migration:

- **Telemetry:** Queries existing Prometheus/Mimir, Loki, Tempo, OTLP, Grafana Pyroscope, OpenCost, cloud monitoring, and read-only PostgreSQL stores in place.
- **Traffic routing:** Drives standard Istio `VirtualService` and Kubernetes Gateway API `HTTPRoute` resources.
- **Kubernetes transport:** All Kubernetes clients share `negotiateProtobuf` (`WithProtobufResponses` + `WithRetryTransport`, retrying only idempotent `GET`/`HEAD`/`OPTIONS` on HTTP/2 resets—never mutating requests) and the three-tier `CachedGVRResolver`.

## Production footprint and live hardening

Paprika is continuously profiled with live `pprof` captures on production VKE workloads. Across six hardening passes:
- `controller-manager` steady-state RSS runs around **`165–268 MiB`** (down from `592–732 MiB`) with zero-allocation diff equality (`ScalableDiffEngine`), RFC 7396 `RawPatch` status ticks, cached CEL probes, and `Table` `includeObject=None` pod counting.
- `api-server`, `insights`, `repo-server`, and `webhook-receiver` each run lean (`21–82 MiB` typical steady-state RSS).
- All metrics export via the OpenTelemetry SDK Prometheus exporter on `/metrics`, alongside `/healthz` and `/readyz` readiness probes.

## Related guides

- [Getting Started](../getting-started.md)
- [Multi-Cluster Delivery](multi-cluster.md)
- [Observability Gateway](observability-gateway.md)
- [Disaster Recovery (Velero)](disaster-recovery.md)
- [Production Credibility and CI Matrix](production-credibility.md)
