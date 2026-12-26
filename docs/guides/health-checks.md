# Health Checks and CEL Probes

Kubernetes pod readiness probes only tell the kubelet whether to send traffic to a container—they do not tell you whether an entire application, its HTTP contract, its Prometheus error budget, or its dependent CustomResources are actually healthy. Paprika layers **three distinct health verification mechanisms** on top of every `Application` and `Stage`.

## Layer 1: Built-in Kubernetes resource health (zero extra API calls)

Whenever `ScalableDiffEngine` fetches live managed resources for an `Application`, Paprika evaluates every live object directly from `DiffResult.Live` (`health.AssessObject`)—never making a wasteful second pass against `kube-apiserver`:

- **Workloads (`Deployment`, `StatefulSet`, `DaemonSet`, `Job`, `CronJob`):** Checks observed generation, replica availability, rollout deadlines, and pod crash conditions.
- **Generic CRDs and unsupported kinds:** Evaluates standard Kubernetes `status.conditions`, replica counters, and `status.phase` generically.
- **Existence-only kinds (`ServiceAccount`, `Role`, `ClusterRole`, `PodDisruptionBudget`, `ConfigMap`, `Secret`):** Assessed as `Healthy` when present rather than noisy `Unknown`.
- **Health vs. Drift separation:** Resource health and desired-state drift (`status.outOfSync`) are always reported separately so a healthy app with manual `kubectl edit` drift never looks synced, and a synced app with crashing pods never looks healthy.

## Layer 2: Custom HTTP and CEL `spec.healthChecks`

Define structured application-level probes right on your `Application` spec using compiled CEL expressions:

```yaml
spec:
  healthChecks:
    - name: checkout-api-ready
      expression: http.statusCode == 200 && http.bodyJson.ok == true
      interval: 30s
      httpProbe:
        url: http://checkout-api.prod-checkout.svc.cluster.local:8080/readyz
        method: GET
        timeout: 5
  selfHeal:
    autoRevertOnHealthFailure: true
    healthFailureThreshold: 3
    cooldown: 5m
```

Key runtime invariants:
- **High-performance evaluation:** Compiled CEL environments and fast-path HTTP status probes (`http.statusCode == 200`) run in under `2 µs` with minimal allocations so frequent intervals stay lightweight on `controller-manager`.
- **Fresh streak tracking:** Only newly executed checks increment `consecutiveFailures` (cached observations never double-count). Missing or stale observations cannot satisfy a `healthFailureThreshold` above `1`, and a passing check resets the streak immediately.
- **Immediate visibility:** The first failed probe can mark the Application `Degraded` immediately while the controller waits for `healthFailureThreshold` consecutive failures before requesting an automatic rollback.
- **Recent releases only:** A failure rolls a release back only within `selfHeal.healthRevertWindow` (10 minutes by default) of the release completing. Later failures mark the Application `Degraded` and leave the release in place.

## Layer 3: Continuous & canary `AnalysisTemplate` checks

For Prometheus SLIs (`5xx` rate, p99 latency), pod metrics (`errorRate`, `latencyP99`, `restartRate`), or parameterized HTTP checks shared across services, attach reusable `AnalysisTemplate` objects:

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: AnalysisTemplate
metadata:
  name: service-error-rate
  namespace: paprika-system
spec:
  checks:
    - type: prometheus
      address: http://prometheus-operated.monitoring:9090
      query: sum(rate(http_server_request_duration_seconds_count{service_name="{{ .application }}",http_response_status_code=~"5.."}[5m])) / sum(rate(http_server_request_duration_seconds_count{service_name="{{ .application }}"}[5m]))
      failureCondition: result[0].value > 0.02
      successCondition: result[0].value < 0.005
```

- **Fail-closed safety:** Empty or unreachable Prometheus queries never pass as `0%` errors.
- **Automatic rollback option:** Setting `onFailure.action: rollback` annotates the active release with `paprika.io/rollback-requested` when a background run fails on a `Complete` release.

## Inspecting health evidence

```sh
kubectl -n prod-checkout get application checkout-api -o json \
  | jq '{phase: .status.phase, health: .status.health, outOfSync: .status.outOfSync, healthChecks: .status.healthChecks, analysis: .status.analysisResults}'
```

## Related guides

- [Analysis Templates](analysis-templates.md)
- [Self-Healing and Thresholded Recovery](self-healing.md)
- [Rollbacks and Recovery](rollbacks.md)
- [Health Checks Beyond Readiness Probes (Blog)](/paprika/blog/health-checks-beyond-readiness-probes/)
