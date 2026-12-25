# Example 02: Istio / Gateway API Canary Promotion and Rollback

**Pinned versions:** Kind `v0.32.0`, Istio `1.24.0`, Paprika `pipelines.paprika.io/v1alpha1`.

## Before you start

You need Paprika and Istio on the cluster, Prometheus at `http://prometheus.istio-system:9090`, and in the
`paprika-canary` namespace a `VirtualService` named `payments-vsvc`, services `payments-stable` and
`payments-canary`, and a `Template` named `payments-api` that renders your app. The
[canary guide](../../../docs/guides/canary.md) shows each of them.

## Apply

```sh
kubectl create namespace paprika-canary
kubectl apply -f demo/paprika-examples/02-canary-istio-rollback/stage-canary.yaml
```

## Expected Output

```text
stage.pipelines.paprika.io/prod-canary created
# Each Release into this stage moves 10% -> 25% -> 50% -> 100%, and only while the error rate stays under 1%
```

## Failure Injection & Automatic Rollback

```sh
# Release a version of payments-api that answers more than 1% of requests with a 5xx, and send traffic to it.
# Expected at the 10% step: the error-rate-slo check fails, traffic returns to payments-stable, and the Release
# ends RolledBack. This needs onFailure.action: rollback on the Release and an earlier version to go back to.
paprika releases list -n paprika-canary
```

## Teardown

```sh
kubectl delete -f demo/paprika-examples/02-canary-istio-rollback/stage-canary.yaml --ignore-not-found
kubectl delete namespace paprika-canary --ignore-not-found
```
