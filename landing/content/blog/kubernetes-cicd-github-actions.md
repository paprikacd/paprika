# Kubernetes CI/CD with GitHub Actions: Build, Pin, Promote, and Verify

Reliable Kubernetes CI/CD separates **artifact production** (building and digest-pinning container images in GitHub Actions) from **cluster reconciliation** (promoting immutable digests into Kubernetes targets with health and rollback verification).

## Core Pipeline Pattern

1. **Pin GitHub Actions by commit SHA** (`actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1`) and scope `permissions` per job (`contents: read`, `packages: write`, `id-token: write`).
2. **Build once and capture the `@sha256:` digest.** Never deploy mutable tags such as `:latest` or `:main` to staging or production.
3. **Authenticate with OIDC rather than static cluster kubeconfigs** whenever the target platform supports workload identity or token exchange.
4. **Verify live rollout status and telemetry after apply** — a zero exit code from `kubectl apply` only proves the API server stored the object, not that pods converged.

## Minimal Verified Workflow Snippet

```yaml
name: Build Promote Verify
on:
  push:
    branches: [main]
permissions:
  contents: read
  packages: write
  id-token: write
jobs:
  deliver:
    runs-on: ubuntu-24.04
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1
        with:
          persist-credentials: false
      - name: Trigger pinned release sync
        run: |
          paprika status
          paprika apps sync orders -n prod
          paprika releases list -n prod
```

## Failure Modes and Recovery

- **Mutable tag drift:** If CI pushes `:latest` and a pod reschedules hours later, Kubernetes pulls a newer image than the one tested during rollout. Always pass immutable `@sha256:` digests.
- **Force-pushed commits:** Pinning a release to a commit SHA that is later force-pushed away makes re-rendering impossible (`remote has no such commit`). Protect release branches from force-pushes.
- **Recovery:** Re-promote the prior verified immutable digest and confirm `kubectl rollout status` plus error-rate metrics return to baseline.

## Running This in Paprika

See [Example 03: GitHub Actions Build, Promote & Verify](/paprika/examples/) and the [Pipelines guide](../../../docs/guides/pipelines.md) for combining GitHub Actions builds with in-cluster `Pipeline` and `Release` records.
