# Example 02: Istio / Gateway API Canary Promotion and Rollback

**Pinned versions:** Kind `v0.32.0`, Istio `1.24.0`, Paprika `pipelines.paprika.io/v1alpha1`.

## Apply

```sh
kubectl create namespace paprika-canary
kubectl apply -f demo/paprika-examples/02-canary-istio-rollback/stage-canary.yaml
```

## Expected Output

```text
stage.pipelines.paprika.io/prod-canary created
# Traffic advances: 10% -> 25% -> 50% -> 100% only when Prometheus error-rate gate < 1%
```

## Failure Injection & Automatic Rollback

```sh
# Inject 5xx errors against the canary service during the 10% step:
kubectl -n paprika-canary set env deployment/payments-canary FAIL_RATE=0.15
# Expected: AnalysisRun transitions to Failed, Rollout aborts, VirtualService weight returns to 0% canary / 100% stable,
# and a typed decision receipt is persisted on the Release/Rollout status.
paprika rollouts status payments -n paprika-canary
```

## Teardown

```sh
kubectl delete -f demo/paprika-examples/02-canary-istio-rollback/stage-canary.yaml --ignore-not-found
kubectl delete namespace paprika-canary --ignore-not-found
```
