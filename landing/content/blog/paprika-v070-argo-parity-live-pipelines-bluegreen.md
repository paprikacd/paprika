# Paprika v0.7.0: Argo CD console parity, live DAG pipelines, YAML editor, and Blue-Green fast switchback

**Paprika v0.7.0** is now published, closing every remaining item in our documented Argo CD / Argo Rollouts / Argo Workflows parity tracker and Pipelines backlog across four cohesive engineering tracks.

Instead of splitting GitOps sync, CI DAG pipelines, progressive rollouts, and observability across four separate controllers and UIs, `v0.7.0` brings day-two fleet operations, live pipeline streaming, Pipeline-as-Code editing, durable run comparison, and fail-closed Blue-Green cutover into one declarative Kubernetes control plane—backed by matching CLI commands and audited MCP tools.

<Focus eyebrow="Release v0.7.0" badge="GHCR Image · OCI Helm Chart · CLI" title="Read the verified v0.7.0 release notes" href="https://github.com/paprikacd/paprika/releases/tag/v0.7.0" cta="Inspect Release & Digests">
Download checksum-verified macOS/Linux CLI archives with SPDX SBOMs, or deploy using the immutable `ghcr.io/paprikacd/paprika` image and `oci://ghcr.io/paprikacd/charts/paprika` Helm chart digests.
</Focus>

## 1. Argo CD Fleet Console parity, with mandatory dry-run previews

Day-two GitOps operations often force engineers out of the browser and back into ad-hoc `kubectl` patches because consoles either omit escape hatches or hide what a mutation will change. `v0.7.0` closes the remaining fleet console gaps while keeping every mutation auditable and previewed first:

<Columns cols="2">
<Column title="Diff-ignore rules & ordered HookTimeline">
`ListDriftDetailsResponse.ignore_rules` now surfaces `Application.Spec.IgnoreDifferences` directly inside `SyncDiffWorkbench` and `ResourceDetailPanel`, complete with an optional operator reason and one-click rule removal (`remove=true`). Meanwhile, `HookStatus.SyncWave` orders `PreSync → Sync waves → PostSync → SyncFail` inside `HookTimeline` on Application health views.
</Column>
<Column title="Audited actions, RollingSync & Notifications">
`ResourceActionsMenu` exposes **Restart**, **Scale**, **Pause**, and **Resume** backed by mandatory server-side dry-run unified diffs (`confirm=false` before `confirm=true`), paired with the destructive audited `scale_workload` MCP tool. `ApplicationSetRollingSyncBoard` tracks batch progress (`RollingSync · Step N`), and `ApplicationNotificationsBoard` displays redacted webhook subscriptions, rate limits, and recent delivery outcomes.
</Column>
</Columns>

## 2. Live DAG streaming, step outputs, and OTel step telemetry

Polling a Pipelines screen during a deploy hides short-lived retries and adds unnecessary API load. `v0.7.0` introduces **`StreamPipelineEvents`**, an RBAC-enforced, periodically re-authenticated Connect server-streaming RPC:

- Immediately emits the current Pipeline and step snapshot, then pushes live phase transitions from the event broker until the Pipeline reaches a terminal phase (`Succeeded`, `Failed`, or `Cancelled`).
- Powers real-time node updates in the console DAG graph (with automatic polling fallback on transient disconnects) and streams timestamped transitions in the terminal via `paprika pipelines watch`.
- Exposes per-step produced artifacts inside `StepDetailPanel` with lazy `GetArtifact` download links for `configmap://` outputs, alongside global phase filter chips, server-side `--project` filtering, column sorting, and confirmed **Bulk Cancel**.

Every step transition also records OpenTelemetry metrics exactly once upon reaching a terminal phase—`paprika_pipeline_step_duration_seconds` (`paprika.pipeline.step.duration`) and `paprika_pipeline_step_executions_total` (`paprika.pipeline.step.executions`), labelled by `namespace`, `pipeline`, `step`, and `phase`—so both the console and Insights dashboards can track slowest steps and failure rates without duplicate counting.

## 3. Pipeline-as-Code YAML editor & durable run history comparison

`v0.7.0` treats Pipelines as first-class versionable code in both the browser and CLI:

<Steps>
<Step title="Author & validate with DAG execution waves">
Open **Delivery → Pipelines → YAML Editor** (`/dashboard/pipelines/editor/`)—or run `paprika pipelines validate -f pipeline.yaml`—to validate Kubernetes metadata, step definitions, artifact schemes, and dependency cycles (`engine.ResolveDAG`). Validation renders the topological execution wave ladder (`Wave 1`, `Wave 2`, ...) and can also load any live Pipeline CR into canonical YAML (`--from <name>`).
</Step>
<Step title="Preview unified diffs before touching the cluster">
`ApplyPipelineYAML` runs in dry-run mode (`confirm=false`) by default, showing a unified diff against any live Pipeline CR and warning if the target name has already entered execution. Persisting requires explicit confirmation (`--yes` in the CLI or confirmed apply in the console).
</Step>
<Step title="Compare durable historical runs side by side">
When `--execution-journal-dir` is enabled, `PipelineReconciler` idempotently records terminal runs (`CategoryPipelineRun`) that outlive Kubernetes `Pipeline` and `Job` garbage collection. Select any **Baseline (A)** and **Target (B)** run in `PipelineRunHistoryBoard` to inspect step outcome and duration deltas, retry a failed step in place, or **Clone & re-run** in the YAML editor.
</Step>
</Steps>

```sh
# Validate a Pipeline YAML file and inspect its topological execution waves
paprika pipelines validate -f pipeline.yaml

# Preview unified diff (dry-run by default), then apply with --yes
paprika pipelines apply -f pipeline.yaml --project platform
paprika pipelines apply -f pipeline.yaml --project platform --yes

# Stream live DAG step transitions and fail CI if the Pipeline fails
paprika pipelines watch build-api -n ci --fail-on-error

# Inspect retained durable runs from the execution journal
paprika pipelines runs build-api -n ci --limit 20
```

## 4. Blue-Green preview service workflow, fail-closed analysis, and fast switchback

For teams that prefer atomic service cutover over weighted canary ramps, `v0.7.0` upgrades Paprika's `BlueGreen` rollout strategy end to end:

- **Revision-pinned Services**: `RolloutReconciler` pins both `ActiveService` and `PreviewService` selectors to `rollouts.paprika.io/revision`, flipping live traffic atomically with zero pod recreation.
- **Fail-closed pre-promotion analysis**: `BlueGreen.Analysis` checks execute against the ready preview ReplicaSet before `strategy.Sync`. Pending or failing checks block `autoPromotionSeconds` fail-closed while leaving the active ReplicaSet untouched.
- **Warm standby & instant switchback**: after cutover, `PreviousActiveRS` remains warm during `scaleDownDelaySeconds`. If post-cutover telemetry regresses, operators can flip `ActiveService` back immediately from **`BlueGreenPreviewBoard`** in the console or via `paprika rollouts switchback`:

```sh
# Inspect active/preview services and warm switchback windows
paprika rollouts list -n payments

# Preview or execute fast switchback to warm PreviousActiveRS
paprika rollouts switchback checkout-api -n payments
paprika rollouts switchback checkout-api -n payments --yes
```

<Important title="Fail-closed switchback guards">
`paprika rollouts switchback` refuses to execute unless the target Rollout uses the `BlueGreen` strategy and still retains a warm `PreviousActiveRS` within `scaleDownDelaySeconds`. If the warm window has already drained, the CLI fails closed instead of issuing a surprising abort.
</Important>

### Reusable OCI artifact repository refs

`v0.7.0` also adds optional `repositoryRef` on both `PipelineOutput` and `ArtifactSpec`. Point outputs at a namespaced `Repository` (`core.paprika.io/v1alpha1`, `type: oci`) to inherit its base URL, `insecure` TLS flag, and `secretRef` credentials centrally. Missing repositories, wrong repository types, or missing credential Secrets surface explicit `RepositoryNotFound`, `InvalidRepositoryType`, and `RepositorySecretNotFound` status conditions.

## Upgrade notes & supply-chain verification

<Note title="CRD & selector upgrade checklist">
`v0.7.0` updates CRDs for `Application`, `ApplicationSet`, `Artifact`, `Pipeline` (`repositoryRef`), and `Release` (`hookStatuses[].syncWave`). If you install with `crd.enable=false`, apply the updated manifests from `config/crd/bases/` before upgrading the operator. Existing Blue-Green rollouts converge cleanly to `rollouts.paprika.io/revision` selectors on their next reconcile with zero pod restarts.
</Note>

Every `v0.7.0` release artifact is published through Paprika's tag-driven release pipeline with SHA-256 checksums, SPDX SBOMs, and verified immutable image and OCI Helm chart digests.

<CardGrid cols="3">
<Card eyebrow="Guide · Pipelines" title="Pipeline Workflows & YAML Editor" href="../../../docs/guides/pipelines.md" cta="Read Pipelines guide">
Configure DAG steps, reusable OCI repositoryRef artifacts, live streaming, and durable run history.
</Card>
<Card eyebrow="Guide · Rollouts" title="Canary & Blue-Green Rollouts" href="../../../docs/guides/canary.md" cta="Read Rollouts guide">
Set up weighted Canary steps, Blue-Green preview analysis gates, and warm fast switchback.
</Card>
<Card eyebrow="Reference · CLI" title="Paprika CLI Reference" href="../../../docs/cli.md" cta="Read CLI docs">
Explore `paprika pipelines validate/apply/watch/runs` and `paprika rollouts promote/switchback/evidence`.
</Card>
</CardGrid>
