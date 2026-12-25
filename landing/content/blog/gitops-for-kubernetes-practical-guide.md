# GitOps for Kubernetes: A Practical Guide to Desired State, Reconciliation, and Security

GitOps treats a versioned Git repository as the declarative source of truth for Kubernetes manifests and runs an in-cluster controller that continuously compares desired state against live cluster state.

## Four Non-Negotiable GitOps Invariants

1. **Declarative manifests:** Every Deployment, Service, ConfigMap, and policy lives in Git (raw YAML, Helm chart + values, or Kustomize overlay).
2. **Immutable revision identity:** Each sync binds to an exact Git commit SHA rather than floating branch tips during multi-stage promotion.
3. **Explicit ownership and safe pruning:** Controllers label owned objects (`app.paprika.io/managed-by`) and require explicit opt-in before deleting live objects (`prune: false` by default).
4. **Least-privilege admission and RBAC:** Scoped `AppProject` allowlists restrict which repositories, namespaces, clusters, and Kubernetes kinds a team may reconcile.

## Example Application Spec

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Application
metadata:
  name: storefront
  namespace: apps
spec:
  project: commerce
  source:
    type: git
    repoUrl: https://github.com/example/storefront-deploy.git
    revision: main
    path: charts/storefront
  stages:
    - name: staging
      ring: 1
  selfHeal:
    autoSyncOnDrift: false
  syncOptions:
    prune: false
```

Inspect desired vs observed YAML differences safely in your browser with the [Kubernetes Manifest Diff Tool](/paprika/tools/).

## Failure Modes, Security Pitfalls, and Recovery

- **Dual-controller conflict:** Running Argo CD or Flux on the same namespace/objects as another GitOps controller causes infinite reconciliation fights. Partition ownership strictly per namespace (see [GitOps Interoperability](../../../docs/guides/gitops-interoperability.md)).
- **Accidental ClusterRole pruning:** Always preview cluster-scoped prune candidates before enabling pruning, and annotate protected objects with `paprika.io/prune: "false"`.
- **Secrets in Git:** Never commit plaintext Kubernetes Secrets or kubeconfigs to Git; use sealed/external secret references or workload identity.

## Explore Further

Compare GitOps controllers objectively in [Argo CD vs Flux](/paprika/compare/argocd-vs-flux/), test drift reconciliation in [Example 01: Kind GitOps Drift](/paprika/examples/), and read [Kubernetes Health vs Drift](/paprika/blog/kubernetes-health-vs-drift/).
