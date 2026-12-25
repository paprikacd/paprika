# Example 01: Kind-Backed GitOps Reconciliation and Drift Detection

**Pinned versions:** Kind `v0.32.0`, Kubernetes `v1.31.2`, Helm `v3.21.2`, Paprika API `pipelines.paprika.io/v1alpha1`.

## Apply

```sh
kind create cluster --name paprika-ex01 --image kindest/node:v1.31.2
# Install Paprika first: docs/getting-started.md, "Install the operator".
kubectl create namespace paprika-demo
kubectl apply -f demo/paprika-examples/01-kind-gitops-drift/application.yaml
```

## Expected Output

```text
application.pipelines.paprika.io/checkout-demo created
# After reconciliation:
# PHASE: Healthy | SYNC: Synced | REPLICAS: 2/2
```

## Failure & Drift Injection

```sh
# Mutate live replicas out-of-band to trigger drift detection without killing workload availability:
kubectl -n paprika-demo scale deployment -l app.kubernetes.io/name=demo-app --replicas=1
# Expected: Workload health stays Healthy (1/1 ready) while sync status reports OutOfSync.
paprika apps get checkout-demo -n paprika-demo
```

## Teardown

```sh
kubectl delete -f demo/paprika-examples/01-kind-gitops-drift/application.yaml --ignore-not-found
kind delete cluster --name paprika-ex01
```
