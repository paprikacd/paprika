# Example 04: Multi-Cluster Staged Release and Recovery

**Pinned versions:** Kind `v0.32.0`, Kubernetes `v1.31.2`, Paprika `pipelines.paprika.io/v1alpha1`.

## Apply

```sh
kind create cluster --name paprika-mgmt --image kindest/node:v1.31.2
kind create cluster --name paprika-prod --image kindest/node:v1.31.2
# On paprika-mgmt: install Paprika, create the namespace, and register paprika-prod as a Cluster named
# paprika-prod in it. See docs/getting-started.md and docs/guides/multi-cluster.md.
kubectl --context kind-paprika-mgmt create namespace paprika-fleet
kubectl --context kind-paprika-mgmt apply -f demo/paprika-examples/04-multi-cluster-recovery/stages.yaml
```

## Expected Output

```text
application.pipelines.paprika.io/storefront created
# Staging advances on ring 1; production awaits manual approval gate on ring 2.
```

## Failure Injection & Rollback

```sh
# Turn the candidate away from ring 2 while ring 1 remains Healthy:
paprika gates list storefront -n paprika-fleet
paprika gates reject storefront production-approval -n paprika-fleet
# Expected: production keeps its previous accepted Release.
```

## Teardown

```sh
kubectl --context kind-paprika-mgmt delete -f demo/paprika-examples/04-multi-cluster-recovery/stages.yaml --ignore-not-found
kind delete cluster --name paprika-mgmt
kind delete cluster --name paprika-prod
```
