# GitOps Interoperability with Argo CD and Flux

Paprika can run alongside Argo CD or Flux in the same cluster when resource ownership boundaries are explicit. Never let two GitOps controllers reconcile the same Kubernetes object; concurrent reconciliation causes continuous mutation loops, noisy events, and unexpected drift resets.

## Ownership Boundary Rules

| Resource Owner | Tracking Mechanism | Coexistence Rule |
| --- | --- | --- |
| Paprika | Labels `app.paprika.io/managed-by=paprika` and `app.paprika.io/name=<app>` | Reconciles only objects rendered by a Paprika `Application`/`Release` |
| Argo CD | `argocd.argoproj.io/tracking-id` / `app.kubernetes.io/instance` | Must exclude Paprika-managed namespaces or resources from Argo CD Applications |
| Flux | `kustomize.toolkit.fluxcd.io/name` / `helm.toolkit.fluxcd.io/name` | Must exclude Paprika-managed objects from `Kustomization` and `HelmRelease` specs |

## Safe Coexistence Patterns

1. **Namespace partitioning (recommended)**: Keep platform infrastructure (cert-manager, ingress controllers, Prometheus) under Argo CD or Flux in dedicated system namespaces, and assign application delivery namespaces to Paprika `AppProject` destinations.
2. **Observe-only onboarding**: Register an existing cluster or stage with an empty `managementPolicies: []` list while validating Paprika diffing, health assessment, and Insights dashboards before transferring ownership.
3. **Opt-in pruning**: Paprika leaves `syncOptions.prune: false` by default and respects `paprika.io/prune: "false"`. During migrations away from Argo CD or Flux, disable auto-prune on the old controller first (`prune: false` in Argo CD or `prune: false` in Flux `Kustomization`) before detaching the old resource and handing ownership to Paprika.

## Conflict Detection & Recovery

- Inspect live labels on a contested Deployment with `kubectl get deploy <name> -o jsonpath='{.metadata.labels}'`.
- If both `app.paprika.io/managed-by=paprika` and `argocd.argoproj.io/tracking-id` or `kustomize.toolkit.fluxcd.io/name` appear on the same object, pause auto-sync on one controller immediately, remove the redundant owner manifest from Git, and verify `metadata.generation` stops incrementing.
- For detailed architectural tradeoffs, read [Paprika vs Argo CD](/paprika/compare/argocd/) and [Paprika vs Flux](/paprika/compare/fluxcd/).
