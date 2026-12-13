# Kubernetes Canary Deployments with Istio and Gateway API

Traffic-weighted canary deployments shift a bounded percentage of live requests (for example 10% -> 25% -> 50% -> 100%) to a candidate workload while automated metric analysis checks error rate, latency, and saturation before advancing.

## Configuring Istio VirtualService Traffic Splits

A minimal Istio `VirtualService` routes between a stable Kubernetes `Service` and a canary `Service`:

```yaml
apiVersion: networking.istio.io/v1beta1
kind: VirtualService
metadata:
  name: payments-vsvc
  namespace: prod
spec:
  hosts:
    - payments.prod.svc.cluster.local
  http:
    - route:
        - destination:
            host: payments-stable
          weight: 90
        - destination:
            host: payments-canary
          weight: 10
```

Simulate traffic weight steps, injected 5xx spikes, and automatic rollback thresholds interactively using the [Canary Rollout Simulator](/paprika/tools/).

## Why Metric Gates Need Real Traffic Denominators

- **Zero-traffic false calm:** An empty 5xx metric series (`no data`) does not prove the canary is healthy; it can mean zero requests hit the canary or Prometheus failed to scrape it. Gate on both observed request volume (`sum(rate(http_requests_total[2m])) > 0`) and error ratio.
- **Session stickiness and tail latency:** Small traffic slices (1–5%) on low-QPS services produce noisy p99 histograms. Require a minimum sample window before promoting or aborting.

## Failure Injection and Rollback Verification

1. Start the canary at 10% traffic and confirm the Prometheus analysis check evaluates fresh samples.
2. Inject deterministic 5xx errors into the canary pod only.
3. Verify the rollout aborts within the configured `timeoutSeconds`, traffic returns to 100% stable / 0% canary, and a durable decision receipt records the exact metric value that triggered rollback.

## Running This in Paprika

Paprika supports both Istio `VirtualService` and Kubernetes Gateway API `HTTPRoute` routers on `Stage.spec.trafficRouter`. Try [Example 02: Istio Canary & Rollback](/paprika/examples/), read the [Canary guide](../../../docs/guides/canary.md), or compare approaches in [Paprika vs Argo Rollouts](/paprika/compare/argo-rollouts/).
