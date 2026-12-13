# Kubernetes Deployment Strategies: Rolling, Blue-Green, and Canary

Choose **RollingUpdate** for stateless services with backward-compatible schemas, **Blue-Green** when instant traffic cutover and full-fleet rollback outweigh 2x peak compute cost, and **Canary** when you need incremental blast-radius control backed by automated error-rate and latency gates.

## Strategy Tradeoffs at a Glance

| Strategy | Peak Compute Overhead | Traffic Control | Blast Radius | Best Fit |
| --- | --- | --- | --- | --- |
| RollingUpdate | `replicas + maxSurge` | Pod readiness only | Proportional to `maxSurge` | Routine backward-compatible deploys |
| Blue-Green | `2 × replicas` | Service selector / ingress switch | Instant 0% -> 100% | Strict atomic cutover & instant rollback |
| Canary | `stable + canary` | Istio `VirtualService` / Gateway API `HTTPRoute` | Bounded (e.g. 10% -> 25% -> 50%) | High-risk releases gated by SLO metrics |

## Tested RollingUpdate Configuration with PDB Safety

Always pair `RollingUpdate` with a `PodDisruptionBudget` and `readinessProbe` so Kubernetes never terminates healthy pods before replacements accept traffic:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: orders-api
  namespace: prod
spec:
  replicas: 4
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxSurge: 1
      maxUnavailable: 0
  selector:
    matchLabels:
      app: orders-api
  template:
    metadata:
      labels:
        app: orders-api
    spec:
      containers:
        - name: api
          image: ghcr.io/example/orders-api:1.14.2
          readinessProbe:
            httpGet:
              path: /readyz
              port: 8080
            initialDelaySeconds: 5
            periodSeconds: 5
          resources:
            requests:
              cpu: 250m
              memory: 256Mi
            limits:
              cpu: "1"
              memory: 512Mi
```

Model surge pods, memory headroom, and PDB safety interactively with the [Capacity & Rollout Surge Calculator](/paprika/tools/).

## Failure Modes and Recovery

- **Silent 5xx regression behind a passing readiness probe:** A pod can return HTTP 200 on `/readyz` while failing real customer writes. Readiness proves container startup, not business-path health.
- **Recovery:** Check `kubectl rollout status deploy/orders-api -n prod`, inspect failing pods with `kubectl describe`, and revert with `kubectl rollout undo deploy/orders-api -n prod` (or bind rollback to an immutable snapshot hash).

## Running This in Paprika

Paprika binds each rollout to a pinned Git commit `Release` and supports native canary progression with Istio and Gateway API traffic routing (`Stage.spec.canary`). Try [Example 02: Istio Canary & Rollback](/paprika/examples/) and read the [Canary deployments guide](../../../docs/guides/canary.md).
