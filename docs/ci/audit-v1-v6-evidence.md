# CI Audit Evidence & Verification Ledger (A1–A9, V1–V6)

This ledger records pinned repository evidence, explicit unavailable external fields, and bounded recommendations for CI audit items **A1–A9** (`#306`–`#314`) and evidence-gathering items **V1–V6** (`#315`–`#320`). It distinguishes measured repository facts from hypotheses and unavailable external data, and preserves all behavioral, security, race, integration, and release gates.

## Engineering Optimizations Delivered (A1–A9)

| Item | Issue | Status | Pinned Implementation & Verification |
| --- | --- | --- | --- |
| **A1** | `#306` | Implemented | [Dockerfile](../../Dockerfile) & [Dockerfile.e2e-core](../../Dockerfile.e2e-core) omit `go build -a`, mount `/go/pkg/mod` and `/root/.cache/go-build`, and keep `CGO_ENABLED=0`, `GOOS`, `GOARCH`, and `VERSION`/`GIT_COMMIT`/`BUILD_DATE` explicit. Note: GitHub Actions ephemeral builders do not automatically persist BuildKit cache mounts without a persistent builder or layer cache (`cache-to=type=gha,mode=max`); `Dockerfile.e2e-core` retains regular pre-warmed dependency layers for GHA export persistence. |
| **A2** | `#307` | Implemented | [ui/e2e/insights-suites.json](../../ui/e2e/insights-suites.json) routes every `smoke`, `deep-qa`, and `perf` suite to `server: "export"` over compiled `ui/out`. [ui/e2e/run-insights.mjs](../../ui/e2e/run-insights.mjs) computes and logs a deterministic SHA-256 digest of `ui/out` (`exportAssetHash`) and writes it into the suite receipt. |
| **A3** | `#308` | Implemented | [Makefile](../../Makefile) exposes `verify-generated` (protobuf + CRDs/RBAC + DeepCopy + mocks with tracked & untracked drift checks) and test-only `test-race-only`, `test-race-core`, `test-race-insights`, `test-race-envtest` targets separated from code generation. `.github/workflows/ci.yml` `generated` job owns generated-code drift exclusively. |
| **A4** | `#309` | Implemented | Aligned Node (`26.13.1` in `.nvmrc` / `node:26-alpine`) and Go (`1.27.5`) across CI and `Dockerfile`. Added [hack/verify-image-promotion.sh](../../hack/verify-image-promotion.sh) + self-test [hack/test-verify-image-promotion.sh](../../hack/test-verify-image-promotion.sh) enforcing `testedDigest == promotedDigest`, exact `refs/heads/master` push SHA, and all required gates passing. |
| **A5** | `#310` | Implemented | Replaced 9 mutable `castlemilk/git-http-backend` Docker containers in [internal/source/git_http_test.go](../../internal/source/git_http_test.go) with isolated per-test local `git-http-backend` CGI `httptest.Server` instances supporting BasicAuth and authenticated `git-receive-pack` push, preserving all 10 `TestGitSourceHTTP_*` assertions with zero Docker dependency and zero skips. |
| **A6** | `#311` | Implemented | Separated 52 pure validator/defaulter unit tests in [internal/webhook/pipelines/v1alpha1/webhook_suite_test.go](../../internal/webhook/pipelines/v1alpha1/webhook_suite_test.go) (runs in `core` shard without envtest) from real envtest API-server admission integration in [internal/webhook/pipelines/v1alpha1/admissiontest/admission_integration_test.go](../../internal/webhook/pipelines/v1alpha1/admissiontest/admission_integration_test.go) (automatically sharded into `envtest`, testing registration, TLS handshake, defaulting, valid admission, and invalid rejection over kube-apiserver). |
| **A7** | `#312` | Implemented (shadow mode) | Added complete conservative dependency classifier [hack/ci-select-lanes.mjs](../../hack/ci-select-lanes.mjs) + [hack/ci-select-lanes.test.mjs](../../hack/ci-select-lanes.test.mjs). Master pushes, rollback flag (`--all`/`CI_SELECT_ALL=1`), shared toolchains, `proto/**`, `Dockerfile*`, workflows, and unmapped paths conservatively select all lanes; omitted lanes emit explicit unaffected-input proofs. |
| **A8** | `#313` | Implemented | Extracted shared immutable OCI Helm chart validation/packaging/comparison/late-collision-check/digest-capture logic in [hack/publish-helm-chart.sh](../../hack/publish-helm-chart.sh) with full shim self-test [hack/test-publish-helm-chart.sh](../../hack/test-publish-helm-chart.sh) covering absent, identical, conflicting, concurrent-race (identical & conflicting), and registry-error cases. |
| **A9** | `#314` | Implemented | Extended [ui/e2e/run-insights.mjs](../../ui/e2e/run-insights.mjs) with `--receipt` and `--fail-fast`, verified by seeded failure test in [ui/e2e/insights-suites.test.mjs](../../ui/e2e/insights-suites.test.mjs) proving non-zero exit and explicit `not-run` accounting. Added [hack/ci-phase-receipt.sh](../../hack/ci-phase-receipt.sh) + [hack/test-ci-phase-receipt.sh](../../hack/test-ci-phase-receipt.sh) for Go/phase receipts including optional `cover.out` summary. |

---

## Verification & Evidence Audits (V1–V6)

### V1 (`#315`) — Cuttlefish Runner Mapping & Placement
- **Measured repository evidence**:
  - `.github/workflows/ci.yml` routes only the 9 portable, unprivileged jobs (`go-test`, `go-test-insights`, `go-test-envtest`, `go-lint`, `ui`, `ui-insights`, `ui-insights-2`, `generated`, `contracts`, plus `fleet-ui-smoke` and `insights-ui-smoke`) via `!github.event.pull_request.head.repo.fork && vars.CUTTLEFISH_RUNS_ON || '"ubuntu-latest"'`.
  - Privileged/Linux-Docker jobs (`application-records`, `cluster-integration`, `publish`, `deploy-vke`) and tagged releases (`release.yml`, pinned `ubuntu-24.04`) are strictly pinned to GitHub-hosted Linux runners (enforced by `testCanonicalCICuttlefishRouting` in `internal/cicontract/workflows_test.go`).
  - Fork PRs are forced onto `ubuntu-latest` regardless of `vars.CUTTLEFISH_RUNS_ON`.
  - [docs/guides/cuttlefish-ci.md](../guides/cuttlefish-ci.md) requires repository-level fork-PR approval before setting `CUTTLEFISH_RUNS_ON`.
- **Unavailable fields**: Live external Cuttlefish rig inventory, private host labels, and active `CUTTLEFISH_RUNS_ON` organization secret/variable values are outside repository source control and are not inferred here.
- **Bounded recommendation**: Keep the existing portable/hosted split enforced by `internal/cicontract`; do not broaden self-hosted eligibility to Docker/Kind/publish/VKE lanes without explicit rig-level Linux amd64 & trust verification.

### V2 (`#316`) — Cache Completeness & Provenance
- **Measured repository evidence**:
  - `actions/setup-go` and `actions/setup-node` caching is explicitly gated to `runner.environment == 'github-hosted'` so reused self-hosted Cuttlefish hosts rely on local disk caches instead of hanging on post-job cache uploads.
  - Go build caches are isolated per shard (`go-build-core-*`, `go-build-insights-*`, `go-build-insights-smoke-*`, `go-build-app-records-*`) keyed by `runner.os`, `runner.arch`, `hashFiles('go.sum')`, and `github.sha` with `go.sum`-scoped restore keys.
  - Docker Buildx caches are isolated per workflow scope (`paprika-cluster-integration-core`, `paprika-app-e2e`, `paprika-demo-e2e`, `dashboard-renderer`) enforced by `testE2ECacheScopes`.
  - `Dockerfile` uses `--mount=type=cache` for persistent local/Micropod builders while `Dockerfile.e2e-core` keeps dependency pre-warming in regular layers for GHA ephemeral runner persistence.
- **Unavailable fields**: GitHub Actions cache eviction timestamps, repository cache storage quota utilization, and per-run hit/miss bytes are not stored in git; first-populator eviction causes remain unverified without live GHA cache telemetry.
- **Bounded recommendation**: Record `cacheProvenance` via `hack/ci-phase-receipt.sh` on future CI runs before changing cache keys or scopes; do not attribute partial downloads to a single root cause without restore/save logs.

### V3 (`#317`) — Full-E2E Assertion-to-Replacement Coverage Map
- **Measured repository evidence**:
  - `.github/workflows/test-e2e.yml` is strictly `workflow_dispatch` (enforced by `testE2ETriggers` in `internal/cicontract/workflows_test.go`) and tests dual-Kind-cluster promotion (`paprika-test-e2e` -> `paprika-promotion-target`).
  - Automatic per-PR/master replacement coverage today:
    - Single-cluster Kind + Helm install + agent Pod scheduling + split-plane metrics: `ci.yml` `cluster-integration` (`hack/test-agent-pod-scheduling.py`, `hack/test-split-metrics.sh`, `make helm-deploy`, `kubectl wait`).
    - Webhook registration, TLS, defaulting, and invalid rejection: `internal/webhook/pipelines/v1alpha1/admissiontest` (`go-test-envtest`).
    - Real PostgreSQL reader boundaries & provenance: `ci.yml` `application-records` (`hack/verify-postgres-integration.sh`, `insights-source-provenance.e2e.mjs`, `insights-application-records.e2e.mjs`).
    - Multi-cluster promotion target kubeconfig / dual-cluster Kind bootstrap: **ONLY** in manual `test-e2e.yml` (no automatic per-PR replacement).
- **Unavailable fields**: No recent successful manual `test-e2e.yml` run receipt is checked into the repository; absence of a receipt does not prove `test-e2e.yml` fails on current `master`.
- **Bounded recommendation**: Retain `test-e2e.yml` on `workflow_dispatch` without deleting any dual-cluster assertions until an explicit automated multi-cluster promotion harness replaces them.

### V4 (`#318`) — Recurrence Check of Historical SQL-Theme Intermittency
- **Measured repository evidence**:
  - Historical reference: GitHub Actions run `43535346015`. Its diagnostics work was folded from `#290` into `#291` and MUST NOT be recreated.
  - Current automatic lanes (`ui-insights`, `ui-insights-2`, `insights-ui-smoke`, `application-records`) run on every PR and `master` push and passed across recent PRs `#469`–`#473` without SQL-theme failures.
  - `run-insights.mjs` explicitly emits `::warning title=Flaky Insights suite::` whenever a suite passes only on retry (`outcome === "flaky"`) and records exact `attempts` in `--receipt`.
- **Unavailable fields**: Multi-week historical attempt logs outside current GitHub retention windows cannot prove zero latent timing sensitivity; passing recent runs do not mathematically prove permanent elimination.
- **Bounded recommendation**: Do not open duplicate diagnostic tickets for `#290`/`#291`; monitor `--receipt` `flaky` counts across future runs and investigate only if a concrete recurrence with attempt logs appears.

### V5 (`#319`) — Visual-Baseline Platform Verification
- **Measured repository evidence**:
  - Visual regression baselines are generated and verified inside a pinned Linux container via [ui/e2e/insights-visual-matrix-linux.sh](../../ui/e2e/insights-visual-matrix-linux.sh) (`AGENTS.md` and `docs/guides/insights-dev-loop.md`) specifically because macOS CoreText/font rasterization differs from Linux FreeType/fontconfig metrics.
  - Portable macOS Cuttlefish rigs may run behavioral smoke checks (`insights-ui-smoke`, `fleet-ui-smoke`) without assuming pixel-identical font geometry against Linux visual-matrix baselines.
- **Unavailable fields**: Cross-rig pixel diff receipts on non-Linux Cuttlefish hosts are not recorded in git; hosted Linux success does not establish macOS pixel equivalence.
- **Bounded recommendation**: Keep visual-matrix baseline generation and comparison pinned to the Linux Docker rig (`insights-visual-matrix-linux.sh`); never relax pixel thresholds to mask OS font differences.

### V6 (`#320`) — Artifact Consumer & Retention Audit
- **Measured repository evidence**:
  - Current `ci.yml` uploads:
    - `fleet-ui-smoke`: `artifacts/fleet-console-smoke`, `ui/test-results`, `retention-days: 14`, `if: always()`.
    - `insights-ui-smoke`: `artifacts/insights/{dashboard-query,query-inspector,observe-authoring,render-worker,variable-filter}`, `retention-days: 14`, `if: always()`.
    - `application-records-integration`: `artifacts/insights/{application-records,source-provenance}`, `retention-days: 14`, `if: always()`.
  - Release artifacts (`release.yml`) are immutable GitHub Release assets + OCI digests and must never have retention reduced.
- **Unavailable fields**: Actual GitHub Actions billable artifact storage GB-days, downstream human download frequency per artifact name, and organization storage tier overage cost are unavailable from repository files. Elapsed workflow time is not a dollar-saving estimate.
- **Bounded recommendation**: **Inconclusive for cost-driven retention cuts** — keep `retention-days: 14` on diagnostic and failure receipts unchanged until actual GitHub Actions storage billing and artifact download telemetry confirm material billable savings without impairing post-merge failure triage.
