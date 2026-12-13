# Production Credibility & Verification Gates

Every public capability claimed in Paprika's documentation, comparison matrices, and guides is backed by runnable code and automated CI verification. Paprika remains **early-stage** — evaluate on a non-production cluster before adopting it for critical workloads.

## Claim-to-Evidence Matrix

| Capability Claim | Verification Mechanism | Repository Evidence |
| --- | --- | --- |
| Desired vs live diffing with apiVersion-qualified GVR keys | Go unit & race tests | [internal/engine/scalable_diff_test.go](../../internal/engine/scalable_diff_test.go) |
| Opt-in pruning with `paprika.io/prune: "false"` protection & allowlists | Controller & sync option tests | [internal/controller/pipelines/sync_options_test.go](../../internal/controller/pipelines/sync_options_test.go) |
| Canary progression, Istio/Gateway API traffic routing & rollback | Rollout controller & decision receipt tests (`#235`) | [internal/controller/rollouts/](../../internal/controller/rollouts/) and [internal/engine/rollout_decision_test.go](../../internal/engine/rollout_decision_test.go) |
| Read-only target-aware deployment plan & preflight (`#242`) | Engine preflight tests | [internal/engine/deployment_preflight_test.go](../../internal/engine/deployment_preflight_test.go) |
| Kind cluster deployment, Helm install, agent Pod scheduling & restart recovery | `Kind and Helm integration` CI lane | [hack/test-agent-pod-scheduling.py](../../hack/test-agent-pod-scheduling.py) and [.github/workflows/ci.yml](../../.github/workflows/ci.yml) |
| Dual-cluster cross-cluster promotion E2E | On-demand Kind E2E workflow | [.github/workflows/test-e2e.yml](../../.github/workflows/test-e2e.yml) |
| AppProject RBAC, multi-tenant isolation & secret boundary enforcement | Auth, webhook & sandbox policy tests | [internal/api/auth/](../../internal/api/auth/) and [internal/sandboxes/policy.go](../../internal/sandboxes/policy.go) |
| Immutable release provenance, SHA-256 checksums, SPDX SBOMs & OCI digests | Tag-driven release pipeline & contract checks | [.github/workflows/release.yml](../../.github/workflows/release.yml) and [hack/test-cli-release-contract.sh](../../hack/test-cli-release-contract.sh) |
| Public site SEO, canonicals, JSON-LD, links, zero overflow & consent | Static + Playwright verification gates | [hack/verify-landing-content.mjs](../../hack/verify-landing-content.mjs) and [landing/verify-browser.mjs](../../landing/verify-browser.mjs) |

## Version Support Matrix

| Component | Tested Version | Notes |
| --- | --- | --- |
| Kubernetes | v1.29 – v1.32 (Kind & envtest) | Tested via `controller-runtime` envtest and Kind v0.32.0 |
| Helm | v3.21.2 (CI canonical) | Validated by `task chart:validate` and `helm lint` |
| Go Toolchain | 1.27.5 | Enforced across `Dockerfile`, `ci.yml`, and `release.yml` |
| Node.js (UI & landing) | 26.13.1 (`.nvmrc`) | Enforced across UI tests, static export, and landing builds |

## Verifying a Release Before Installation

```sh
# 1. Verify CLI archive SHA-256 checksum against checksums.txt from the GitHub release
sha256sum --check checksums.txt --ignore-missing

# 2. Render the OCI Helm chart locally before applying to a cluster
helm template paprika oci://ghcr.io/paprikacd/charts/paprika --version <X.Y.Z>

# 3. Run Paprika's read-only preflight before triggering a rollout
paprika status
```

## Explicit Current Limitations

- **Early-stage maturity**: APIs are `v1alpha1`; breaking schema refinements may occur before `v1beta1`/`v1`.
- **Single-cluster automatic CI vs manual multi-cluster E2E**: Automatic PR CI validates single-cluster Kind + Helm; dual-cluster promotion runs via manual `workflow_dispatch` in `test-e2e.yml`.
- **Virtual Kubelet sandbox projection**: Experimental and feature-flagged off by default; does not claim general Kubernetes node conformance (see [sandbox-vk-conformance.md](../architecture/sandbox-vk-conformance.md)).
