# Example 04: Multi-Cluster Staged Release and Recovery

**Pinned versions:** Kind `v0.32.0`, Kubernetes `v1.31.2`, Paprika `pipelines.paprika.io/v1alpha1`.

## Apply

```sh
kind create cluster --name paprika-mgmt --image kindest/node:v1.31.2
kind create cluster --name paprika-prod --image kindest/node:v1.31.2
kubectl apply -f demo/paprika-examples/04-multi-cluster-recovery/stages.yaml
```

## Expected Output

```text
stage.pipelines.paprika.io/staging created
stage.pipelines.paprika.io/production created
# Staging advances on ring 1; production awaits manual approval gate on ring 2.
```

## Failure Injection & Rollback

```sh
# Simulate bad target config on ring 2 while ring 1 remains Healthy:
paprika gates approve prod-release-02 -n paprika-fleet --reject --reason "smoke regression"
# Expected: Production retains previous accepted Release; rollback binding targets the exact prior snapshot hash.
```

## Teardown

```sh
kubectl delete -f demo/paprika-examples/04-multi-cluster-recovery/stages.yaml --ignore-not-found
kind delete cluster --name paprika-mgmt
kind delete cluster --name paprika-prod
```
