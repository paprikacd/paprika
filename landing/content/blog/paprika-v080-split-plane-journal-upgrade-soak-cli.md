# Paprika v0.8.0: Split-plane durable execution journal, Kind upgrade & rollback soak gate, and CLI parity

**Paprika v0.8.0** is now published, closing two of the core engineering gates on our path to **`v1.0.0` GA** while delivering full CLI parity for Pipelines and Blue-Green rollouts, wiring the remaining Insights runtime panels (`F14` and `F17`), and launching our uplifted interactive landing experience.

<Focus eyebrow="Release v0.8.0" badge="GHCR Image · OCI Helm Chart · CLI" title="Inspect the verified v0.8.0 release and supply-chain digests" href="https://github.com/paprikacd/paprika/releases/tag/v0.8.0" cta="Open v0.8.0 Release">
Every binary archive ships with SHA-256 checksums and SPDX 2.3 SBOMs alongside immutable `ghcr.io/paprikacd/paprika@sha256:...` and `oci://ghcr.io/paprikacd/charts/paprika@sha256:...` digests verified at publish time.
</Focus>

## 1. Split-plane durable execution journal (PVC or ConfigMap mirror)

In `v0.7.0`, durable Pipeline run history (`CategoryPipelineRun`) worked in single-process operator deployments where `PipelineReconciler` and `PaprikaServer` shared one POSIX directory. Production fleets, however, run `deploymentMode: split` with separate `api-server` and `controller-manager` pods (including sharded controller StatefulSets).

`v0.8.0` bridges split-plane durability cleanly without giving up single-writer correctness:

<Columns cols="2">
<Column title="Atomic server-side recording over :8082">
The single-replica `api-server` owns the append-oriented store (`internal/journal.Store`) and exposes an authenticated cluster-internal ingest endpoint (`POST /internal/journal/events` on `:8082`, never routed by public `Ingress` or `HTTPRoute` and isolated from satellite task dispatch credentials). `Store.RecordPipelineRun` deduplicates `EventID` and assigns monotonic per-pipeline `RunNumber` values atomically under one mutex.
</Column>
<Column title="Single-writer Helm guards & PVC-free mirroring">
`controller-manager` pods forward terminal runs via `RemoteRecorder` (`--execution-journal-url` and `--execution-journal-token-file`) with bounded idempotent retries. Helm enforces single-writer invariants at render time (`paprika.validateExecutionJournal`), preserves the auto-generated bearer Secret across upgrades via `lookup`, marks journal PVCs `helm.sh/resource-policy: keep`, and supports nil-safe `strategy.type: Recreate` overlays. Clusters without block-storage quota can also mirror gzip-compressed snapshots to a namespace ConfigMap (`executionJournal.kubernetesStore.enabled=true`).
</Column>
</Columns>

## 2. Automated Kind split-plane `helm upgrade` & `helm rollback` soak gate

Every pull request in CI now runs **`hack/test-helm-upgrade-rollback.sh`** inside the `Kind and Helm integration` lane to prove real cluster upgrade safety before code merges:

<Steps>
<Step title="Install split-plane Paprika with executionJournal enabled">
Deploys split-mode Paprika on Kind with `crd.enable=false` and `executionJournal.enabled=true`, verifying fail-closed `401` rejection on unauthenticated `/internal/journal/events` calls and authenticated `200` ingest (`runNumber: 1`) plus `EventID` idempotency.
</Step>
<Step title="Execute helm upgrade with pod replacement & PVC reattach">
Upgrades the Helm release, waits for clean pod replacement and RWO PVC reattachment, and asserts `0` restarts, HTTP `200` on `/healthz` and `/readyz`, unchanged PVC/Secret/CR UIDs, and preserved `runNumber: 1` history via `ListPipelineRuns`.
</Step>
<Step title="Verify helm rollback 1 and PVC preservation on uninstall">
Rolls back cleanly to revision `1` with zero pod restarts or unexpected prunes, confirms durable journal survival after rollback, and verifies that `helm uninstall` retains the `helm.sh/resource-policy: keep` PVC intact.
</Step>
</Steps>

## 3. Full Pipelines & Blue-Green Rollouts CLI parity

Everything introduced in the console in `v0.7.0` now has matching, scriptable terminal workflows with dry-run defaults and explicit confirmation gates:

```sh
# Validate a Pipeline YAML file and inspect topological waves
paprika pipelines validate -f pipeline.yaml

# Dry-run unified diff by default; persist with --yes
paprika pipelines apply -f pipeline.yaml --project platform --yes

# Stream Connect-RPC StreamPipelineEvents live in CI
paprika pipelines watch release-checkout -n prod --fail-on-error

# Query retained durable Pipeline runs from the execution journal
paprika pipelines runs release-checkout -n prod --limit 20

# Inspect Blue-Green services and execute fail-closed fast switchback
paprika rollouts list -n prod
paprika rollouts switchback checkout-api -n prod --yes
```

<Important title="Fail-closed rollout switchback">
`paprika rollouts switchback` verifies both `strategy=BlueGreen` and a warm `PreviousActiveRS` within `scaleDownDelaySeconds` before patching `ActiveService`—failing closed if the warm standby window has already drained.
</Important>

## 4. Insights `F14`/`F17` runtime panels, GA readiness, and interactive homepage

- **Metric Cardinality Comparison (`F14`) & Target Preflight (`F17`)**: Wired lazy-loaded `CardinalityComparisonView` into `MetricInspector` (`Compare snapshots`) and live `preflightFetcher` into `TargetPreflightPanel` across repository gallery, starter picker, document editor, and dashboard manager—keeping first-view Insights CSS strictly under budget (`283.3 KB` raw / `44.1 KB` gzip).
- **`v1.0.0` GA readiness & chart hygiene**: Normalized `charts/chart/Chart.yaml` on `master` to `0.0.0-dev` (preventing accidental OCI pushes outside tagged releases) and published [Paprika v1.0.0 GA Readiness Assessment](../../../docs/guides/v1-ga-readiness.md) tracking all six pre-GA exit gates.
- **Interactive landing experience**: Uplifted the Paprika homepage with an interactive Canary + Blue-Green rollout simulator, multi-runtime Pod Compute & Sandboxes explorer, Orchestration CLI workflow preview, and zero-wait scrubbable SVG Telemetry Playground driving all 39 live demo dashboards and 36 chart types (`0.0000` CLS across desktop and mobile).

## Upgrade notes

`v0.8.0` introduces **no CRD schema changes** from `v0.7.0`. `executionJournal.enabled` remains opt-in (`false` by default) so existing clusters upgrade with zero flag or storage changes.

<CardGrid cols="3">
<Card eyebrow="Readiness · GA" title="v1.0.0 GA Readiness Assessment" href="../../../docs/guides/v1-ga-readiness.md" cta="Read GA gates">
Review the 23-CRD API stability matrix, split-plane journal architecture, and remaining pre-1.0 gates.
</Card>
<Card eyebrow="Guide · Operations" title="Deployment Execution Journal" href="../../../docs/guides/operations.md" cta="Read Operations guide">
Configure single-writer PVC or ConfigMap-mirrored journal persistence across monolith and split topologies.
</Card>
<Card eyebrow="Reference · CLI" title="Paprika CLI Reference" href="../../../docs/cli.md" cta="Read CLI reference">
Explore `paprika pipelines` and `paprika rollouts` commands, flags, and output formats.
</Card>
</CardGrid>
