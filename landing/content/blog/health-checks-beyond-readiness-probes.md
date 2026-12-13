# Kubernetes Health Checks Beyond Readiness Probes

Kubernetes probes (`startupProbe`, `readinessProbe`, and `livenessProbe`) govern pod lifecycle and endpoint routing, but they only prove a process answers local health checks — never that user traffic succeeds, downstream dependencies are reachable, or error budgets are intact.

## Separation of Health Check Responsibilities

| Signal Layer | What It Measures | Failure Action | Blind Spot |
| --- | --- | --- | --- |
| `startupProbe` | Slow boot completion | Delays liveness/readiness until app initializes | Does not detect runtime deadlocks |
| `readinessProbe` | Safe to receive `Service` traffic | Removes Pod IP from `EndpointSlice` | Passing `/readyz` hides 5xx business errors |
| `livenessProbe` | Process deadlock/unrecoverable state | Kills and restarts container (`kubelet`) | Checking external DBs causes cascading restart storms |
| SLO & Release Analysis | Live 5xx ratio, p99 latency, saturation | Pauses or rolls back release | Requires real scraped traffic & explicit missing-data handling |

## Safe Probe Configuration Example

```yaml
startupProbe:
  httpGet:
    path: /healthz
    port: 8080
  failureThreshold: 30
  periodSeconds: 5
readinessProbe:
  httpGet:
    path: /readyz
    port: 8080
  periodSeconds: 5
  timeoutSeconds: 2
livenessProbe:
  httpGet:
    path: /healthz
    port: 8080
  periodSeconds: 10
  failureThreshold: 3
```

Generate validated probe configurations interactively with the [Deployment YAML Generator](/paprika/tools/).

## Common Failure Mode: Dependency-Coupled Liveness Probes

Never check PostgreSQL, Redis, or an upstream HTTP API inside `livenessProbe`. When the database blips for 10 seconds, kubelet restarts every healthy application pod simultaneously, amplifying a brief dependency hiccup into a cluster-wide cold-start outage. Put dependency checks in `readinessProbe` (with circuit breakers) and evaluate user-facing health via Prometheus SLOs and synthetic probes.

## How Paprika Assesses Workload and Release Health

Paprika assesses Kubernetes object health directly from live diff inventory (`health.AssessObject`) and combines it with Prometheus/HTTP `AnalysisRun` gates and Insights SLO burn-window panels. Read [Kubernetes Release Dashboards](/paprika/blog/kubernetes-release-dashboard/) and [Metrics & Alerts](../../../docs/guides/metrics.md).
