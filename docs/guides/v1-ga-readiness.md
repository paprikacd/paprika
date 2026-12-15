# Paprika v1.0.0 GA Readiness Assessment

This guide records the factual readiness posture of Paprika following `v0.7.0`
and defines the explicit engineering gates required before declaring a `v1.0.0`
General Availability release. It separates verified capabilities already
enforced in CI from remaining pre-GA work.

<Important title="Current API stability tier: pre-1.0 (v1alpha1)">
All 23 Paprika CRDs across 8 API groups are currently served at `v1alpha1`.
Breaking schema or Helm value changes follow Paprika's pre-1.0 SemVer policy
(minor bump `0.(y+1).0`) until graduation to `v1beta1` / `v1` with conversion
support.
</Important>

## 1. CRD & API Group Stability Matrix

Every custom resource in `config/crd/bases/` is wrapped into the Helm chart via
`task chart:crds` with both `crd.enable` gating and
`helm.sh/resource-policy: keep` so Helm uninstalls never delete cluster CRDs.

| API Group | Version | CRDs | Current Maturity | GA Gate (`v1.0.0`) |
| --- | --- | --- | --- | --- |
| `pipelines.paprika.io` | `v1alpha1` | `Application`, `ApplicationSet`, `Release`, `Stage`, `Template`, `Pipeline`, `Artifact`, `AnalysisTemplate`, `AnalysisRun`, `ConftestPolicy`, `NotificationConfig` | Core delivery & CI system of record; exercised by envtest, Kind, and live clusters | Graduate core delivery CRDs to `v1beta1` → `v1` with stored-version conversion webhooks and backward-compatible soak tests |
| `rollouts.paprika.io` | `v1alpha1` | `Rollout` | Rolling, Canary, Blue-Green (revision-pinned services, pre-promotion analysis, warm switchback), A/B, and Mirror strategies | Freeze strategy status & condition semantics; verify zero-downtime upgrade from `v1alpha1` |
| `core.paprika.io` | `v1alpha1` | `AppProject`, `Repository` | Project RBAC boundaries and reusable Git/Helm/OCI (`repositoryRef`) credentials | Validate schema freeze and secret-reference validation invariants |
| `clusters.paprika.io` | `v1alpha1` | `Cluster` | In-cluster, direct, and satellite multi-cluster inventory & cloud provider enrichment | Finalize credential document contracts and status inventory stability |
| `observability.paprika.io` | `v1alpha1` | `ObservabilityProvider` | Gateway connectors for Prometheus, Loki, Tempo, Pyroscope, OpenCost, PostgreSQL, Uptime, and cloud monitoring | Lock connector capability schema and Secret label (`observability.paprika.io/credentials=true`) contract |
| `policy.paprika.io` | `v1alpha1` | `Policy` | Admission & apply-bundle policy enforcement (`enforce`/`warn`) | Document policy evaluation precedence and upgrade compatibility |
| `featureflags.paprika.io` | `v1alpha1` | `FeatureFlag`, `FeatureFlagBinding` | Progressive feature targeting CRDs | Decide GA inclusion vs keeping in `v1alpha1` experimental track |
| `providers.paprika.io` | `v1alpha1` | `CapacityProvider`, `DataProviderBinding` | Capacity & data provider bindings | Decide GA inclusion vs keeping in `v1alpha1` experimental track |
| `sandboxes.paprika.io` | `v1alpha1` | `Sandbox`, `SandboxRun` | Opt-in provider-backed isolated sandbox execution with AppProject quotas & fencing | Keep opt-in behind explicit feature flag or graduate after multi-provider soak |

## 2. Wire-Contract & MCP Boundary Guarantees

Already enforced in CI on every pull request:

- **Connect-RPC / Protobuf wire contract**: `internal/api/fleet_contract_test.go`
  asserts SHA-256 schema hashes for fleet RPC request/response descriptors and
  streaming RPCs (`StreamPipelineEvents`, `StreamResourceLogs`), catching
  accidental wire-breaking edits before merge.
- **MCP surface isolation & coverage**: `/mcp` (Fleet delivery) and
  `/observe/mcp` (Observability & Insights) enforce separate OAuth audiences,
  explicit scopes (`paprika:observe`, `paprika:insights:write`), and
  caller-delegated Kubernetes RBAC. `internal/api/mcp/coverage_test.go` and
  `internal/api/audit_coverage_test.go` fail CI if a new RPC lacks audit or MCP
  accounting.
- **Insights 36-chart UI ↔ Go native renderer parity**:
  `go test -race ./internal/insights/render/...` enforces 1:1 coverage across
  all 36 chart types (6 built-ins + 30 plugins), widget option JSON tags, and
  Gamma light/dark token hex parity.

## 3. Split-Plane & Monolith Persistence (`executionJournal`)

The append-oriented durable execution journal (`internal/journal`) backs
`GetDeploymentExecutionJournal`, `ListSourceEvents`, `ListPipelineRuns`, and
`GetPipelineRun`. Both topologies enforce a single-writer POSIX journal boundary
via Helm chart validation (`paprika.validateExecutionJournal`):

<Columns cols="2">
<Column title="Monolith / operator mode">
`PipelineReconciler` and `PaprikaServer` share one process and one
`internal/journal.Store` instance backed by a single `ReadWriteOnce` PVC
(`executionJournal.enabled=true`, `--execution-journal-dir`). Terminal `Pipeline`
runs (`CategoryPipelineRun`) persist immediately across restarts and appear in
both `PipelineRunHistoryBoard` and `paprika pipelines runs`.
</Column>
<Column title="Split deployment mode (deploymentMode: split)">
The single-replica `api-server` owns the journal store—backed either by a
`ReadWriteOnce` PVC (`--execution-journal-dir`, `strategy: Recreate`,
`helm.sh/resource-policy: keep`) or by a gzip-compressed Kubernetes ConfigMap
mirror (`executionJournal.kubernetesStore.enabled=true`,
`--execution-journal-k8s-configmap`, capped at `768 KiB`)—and exposes an
authenticated cluster-internal ingest route (`POST /internal/journal/events` on
`:8082`, isolated from public `Ingress`/`HTTPRoute` traffic and separate from
satellite task dispatch credentials). `controller-manager` pods (including
sharded StatefulSets) forward terminal `Pipeline` runs via `--execution-journal-url`
and `--execution-journal-token-file`, relying on server-side atomic `RunNumber`
allocation and `EventID` deduplication (`Store.RecordPipelineRun`).
</Column>
</Columns>

Enabling `executionJournal.enabled=true` remains opt-in so clusters without
persistent journal volumes continue to report `DATA_STATE_NOT_CONFIGURED`
honestly. Helm rejects multi-replica writers (`apiServer.replicas > 1`, HPA,
overlapping `RollingUpdate` surge on RWO volumes, or monolith sharding) at
render time.

## 4. Helm Chart, Upgrade & Rollback Hygiene

- **Development vs tagged chart versions**: `charts/chart/Chart.yaml` carries
  `version: 0.0.0-dev` / `appVersion: "0.0.0-dev"` on `master` (mirroring CI
  server images stamped `0.0.0-dev+sha.<sha>`). Official releases stamp exact
  SemVer (`X.Y.Z`) during `.github/workflows/release.yml` and publish immutable
  OCI artifacts to `oci://ghcr.io/paprikacd/charts/paprika:X.Y.Z`.
- **Helm v3 / v4 template parity**: CI validates `helm lint charts/chart/` and
  `helm template paprika charts/chart/` under Helm `v3.21.2` (`task chart:validate`)
  to prevent template `hasKey`/`with`/null regressions across Helm 3 and 4.
- **Stateful preservation during upgrades**:
  - Preserve Secret-backed token signing keys across upgrades so active browser
    and CLI sessions remain valid.
  - Retain `paprika-e2e-insights` / Insights PVCs (`ReclaimPolicy: Retain`) so
    saved dashboards, saved queries, and 20-revision histories survive rollouts.
  - When installing with `crd.enable=false`, apply `config/crd/bases/` before
    upgrading controller deployments.

## 5. Pre-`v1.0.0` Exit Checklist

Before tagging `v1.0.0`, all six exit gates must hold with dated evidence:

1. **Core CRD `v1` graduation**: `Application`, `Release`, `Stage`, `Template`,
   `Pipeline`, `Rollout`, `AppProject`, `Repository`, `Cluster`, and
   `ObservabilityProvider` graduated through `v1beta1` with conversion tests
   verified across N-1 → N upgrades on Kind.
2. **Split-plane durable journal** *(implemented; verified in unit & chart matrices)*:
   `CategoryPipelineRun` and deployment execution journal persistence wired for
   both monolith and `deploymentMode: split` via authenticated cluster-internal
   ingest (`POST /internal/journal/events`), atomic server-side run numbering,
   single-writer Helm validation, and crash-recovery quarantine tests.
3. **Zero-downtime upgrade & rollback soak** *(enforced in `cluster-integration` via `hack/test-helm-upgrade-rollback.sh`)*:
   Automated Kind split-plane `helm install` → `helm upgrade` → `helm rollback`
   → `helm uninstall` soak verifying HTTP `200` on `/healthz` and `/readyz`,
   zero pod restarts, zero unexpected resource/CR prunes, preserved signing-key
   and Helm `lookup` journal Secrets, preserved `ReadWriteOnce` PVC (`helm.sh/resource-policy: keep`),
   and durable execution journal survival across pod replacement.
4. **Full CI & browser matrix green**: Go race (core, envtest, Insights &
   gateway), Kind & Helm integration, Insights UI package & budget gates,
   Fleet console & Insights Playwright smoke suites, and release/distribution
   contracts green on the release commit.
5. **Immutable supply-chain attestation**: Tag-driven `.github/workflows/release.yml`
   stamping verified `@sha256:` server image and OCI Helm chart digests,
   SHA-256 `checksums.txt`, and SPDX 2.3 SBOMs on every binary archive.
6. **Runbook & migration docs**: Published upgrade and CRD migration guides
   covering every breaking change since `v0.7.0`.
