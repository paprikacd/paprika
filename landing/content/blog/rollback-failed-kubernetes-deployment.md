# How to Roll Back a Failed Kubernetes Deployment Safely

To roll back a failed Kubernetes Deployment safely, inspect the exact revision history first (`kubectl rollout history`), revert either declaratively in Git (preferred for GitOps fleets) or imperatively (`kubectl rollout undo --to-revision=<N>`) while pausing auto-sync, and verify both pod readiness and post-rollback error rate before closing the incident.

## Immediate Triage and Rollback Commands

```sh
# 1. Confirm cluster context and rollout status
kubectl config current-context
kubectl rollout status deployment/checkout -n prod

# 2. Inspect stored ReplicaSet revisions before picking a rollback target
kubectl rollout history deployment/checkout -n prod

# 3. Roll back to an explicit verified revision (avoid blind undo without checking history)
kubectl rollout undo deployment/checkout -n prod --to-revision=42
```

## Why Blind Imperative Undo Fails in GitOps Clusters

- **Auto-sync overwrite:** If an Argo CD, Flux, or Paprika controller has `selfHeal: true`, running `kubectl rollout undo` without reverting the Git commit or selecting a prior pinned `Release` triggers an immediate reconciliation right back to the broken manifest.
- **Database schema migrations:** Rolling back application binaries cannot automatically undo destructive forward-only database DDL (`DROP COLUMN`). Always ship expand-and-contract schema changes in separate releases.
- **ConfigMap/Secret drift:** Kubernetes `rollout undo` reverts only the Pod template inside `Deployment.spec.template`, not mutated ConfigMaps referenced by name unless they are content-hashed.

## Deterministic Rollback Bindings in Paprika

Paprika pins each `Release` to a resolved Git commit SHA and snapshot hash (`engine.RollbackBinding`), and its read-only Recovery Rehearsal lets operators compare rollback candidates against preflight checks without mutating live resources. See [Environment Promotion](../../../docs/guides/environment-promotion.md) and [Example 04: Multi-Cluster Recovery](/paprika/examples/).
