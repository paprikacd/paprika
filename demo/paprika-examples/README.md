# Paprika Runnable Kubernetes Examples

Self-contained, pinned-version Kubernetes delivery examples with expected outputs, failure injection steps, and teardown commands (`#250`). Validate all example manifests and scripts offline with:

```sh
node demo/paprika-examples/verify-examples.mjs
```

| Example | What It Demonstrates | Target Environment |
| --- | --- | --- |
| [01-kind-gitops-drift](./01-kind-gitops-drift/README.md) | Kind-backed GitOps `Application` reconciliation, live drift detection, and opt-in pruning | Local Kind v0.32.0 |
| [02-canary-istio-rollback](./02-canary-istio-rollback/README.md) | Progressive canary traffic split with Prometheus analysis gate and automatic rollback on failure injection | Kind + Istio / Gateway API |
| [03-github-actions-promote](./03-github-actions-promote/README.md) | GitHub Actions OCI image build -> pinned SHA promotion -> release verification | GitHub Actions + Paprika CLI |
| [04-multi-cluster-recovery](./04-multi-cluster-recovery/README.md) | Multi-cluster staging -> production release promotion, target outage simulation, and deterministic rollback | Dual Kind clusters |
