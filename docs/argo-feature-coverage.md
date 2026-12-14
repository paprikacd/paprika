# Argo Feature Coverage Notes

This is a working map for Paprika coverage across Argo CD, Argo Rollouts, and Argo Workflows.

Primary references:

- Argo CD diff strategies: https://argo-cd.readthedocs.io/en/stable/user-guide/diff-strategies/
- Argo CD diff customization: https://argo-cd.readthedocs.io/en/stable/user-guide/diffing/
- Argo CD sync phases and waves: https://argo-cd.readthedocs.io/en/stable/user-guide/sync-waves/
- Argo CD sync options: https://argo-cd.readthedocs.io/en/latest/user-guide/sync-options/
- Argo CD automated sync: https://argo-cd.readthedocs.io/en/latest/user-guide/auto_sync/
- Argo CD resource health: https://argo-cd.readthedocs.io/en/latest/operator-manual/health/
- Argo CD ApplicationSet progressive syncs: https://argo-cd.readthedocs.io/en/latest/operator-manual/applicationset/Progressive-Syncs/
- Argo Rollouts canary: https://argo-rollouts.readthedocs.io/en/stable/features/canary/
- Argo Rollouts blue-green: https://argo-rollouts.readthedocs.io/en/stable/features/bluegreen/
- Argo Rollouts analysis: https://argo-rollouts.readthedocs.io/en/stable/features/analysis/
- Argo Workflows templates: https://argo-workflows.readthedocs.io/en/latest/workflow-templates/
- Argo Workflows artifact repositories: https://argo-workflows.readthedocs.io/en/latest/configure-artifact-repository/

## Covered Or In Flight

| Area | Argo behavior | Paprika status |
| --- | --- | --- |
| Desired vs live diff | Argo CD compares desired and live state and exposes diffs in the app UI. | Resource RPC returns desired, live, and unified diff. UI now has an application sync diff workbench and richer resource diff viewer. |
| Diff customization | Argo CD supports ignored JSON pointers and field managers. | `IgnoreDiff` supports resource-scoped rules (group/kind/name/namespace), `IgnoreDriftedField` manages them (add/remove, audit-stamped), and the Sync & Diff workbench + Resource Detail panel display active ignore rules with optional reason and removal controls. |
| Auto sync | Argo CD can automatically sync on drift. | `syncPolicy: Auto` and self-heal config exist. UI makes drift visible at app scope. |
| Sync options | Argo CD supports prune, replace, force, apply out-of-sync only, and selective resource sync. | `SyncOptions` covers prune propagation, replace, force, apply out-of-sync only, and `ServerSideValidate` (dry-run admission pre-flight). `SyncResources` performs selective sync with optional selective prune. |
| Resource actions | Argo CD exposes curated per-resource actions (restart, scale). | `ApplyResourcePatch` patches app-managed resources with mandatory dry-run preview and unified diff; `restart_workload` and `scale_workload` MCP tools plus the `ResourceActionsMenu` (Restart, Scale, Pause, Resume) cover workload actions in the console. |
| Resource health | Argo CD rolls resource health into app health. | Resource health and custom CEL health checks exist. E2E demo uses real pod probes plus HTTP-backed app health. |
| Sync waves & hooks | Argo CD orders sync-phase resources by `argocd.argoproj.io/sync-wave` and health-gates each wave before the next. | `paprika.io/sync-wave` (plus the Argo annotation for portability) orders sync-phase docs and health-gates each wave via `AssessObject`; `HookStatus.SyncWave` and the ordered `HookTimeline` (`PreSync → Sync waves → PostSync → SyncFail`) surface wave/hook progress in the Application view. |
| Progressive delivery | Argo Rollouts canary, blue-green preview, and analysis gate promotion. | Canary steps, Blue-Green revision-pinned active/preview services, fail-closed pre-promotion analysis gating `autoPromotionSeconds`, fast post-promotion switchback while `PreviousActiveRS` is warm, and the dedicated `BlueGreenPreviewBoard` UI cover progressive cutover. |
| ApplicationSet progressive sync | Argo CD ApplicationSet `RollingSync` batches generated applications by wave. | `strategy.type: RollingSync` with `status.rollingSync` and the `ApplicationSetRollingSyncBoard` UI surface batch step progression, waiting apps, and `RollingSync · Step N` badges. |
| Analysis metric providers | Argo Rollouts supports Prometheus, Datadog, and other metric providers for analysis. | Analysis checks support `http`, `podMetrics`, and `prometheus` (PromQL instant query + CEL `successCondition`/`failureCondition` over `result` samples). |
| Rollout operations | Argo Rollouts exposes promote, abort, and blue-green cutover/switchback operations. | UI has Canary traffic ladder, Blue-Green preview & fast switchback board, decision evidence ledger, and promote/abort RPCs. |
| Notifications | Argo CD notifies Slack, email, and webhooks on sync/health transitions. | `NotificationConfig` tracks bounded `status.deliveries`; the Application Policy board displays redacted subscriptions, rate limits, and recent delivery outcomes. |
| Workflow templates | Argo Workflows reuses cluster WorkflowTemplates. | Paprika Templates, Pipeline steps, durable run history with comparison, and the Pipeline-as-Code YAML editor cover CI/CD workflow authoring and execution. |
| Artifacts | Argo Workflows supports artifact repositories for step outputs. | `PipelineOutput.repositoryRef` and `ArtifactSpec.repositoryRef` resolve reusable `Repository` (`type: oci`) base URLs, TLS settings, and Secret credentials; step outputs and ConfigMap download links appear in `StepDetailPanel` and artifact cards. |

## Tracked Coverage Gaps — Resolved

All 7 previously tracked Argo coverage gaps have been implemented and merged:

| Priority | Feature | Resolution |
| --- | --- | --- |
| 1 | Diff ignore UI and explanations | Delivered in PR #478: `ListDriftDetailsResponse.ignore_rules`, active ignore rules list with reason & removal in `SyncDiffWorkbench` and `ResourceDetailPanel`. |
| 2 | Hook timeline UI | Delivered in PR #478: `HookStatus.SyncWave` CRD/proto + `HookTimeline` (`PreSync → Sync waves → PostSync → SyncFail`) in `ApplicationHealth`. |
| 3 | Broader resource action catalog | Delivered in PR #478: audited `scale_workload` MCP tool + `ResourceActionsMenu` (Restart, Scale, Pause, Resume) with mandatory dry-run diff preview. |
| 4 | ApplicationSet progressive sync UI | Delivered in PR #478: `ApplicationSetRollingSyncBoard` detail view + `RollingSync · Step N` list badges. |
| 5 | Artifact repository refs | Delivered: `repositoryRef` on `PipelineOutput` and `ArtifactSpec` resolving `Repository` (`core.paprika.io/v1alpha1`, `type: oci`) base URL, TLS, and credentials in `PipelineReconciler` and `ArtifactReconciler`. |
| 6 | Blue-green preview service workflow | Delivered: revision-pinned Active/Preview services, fail-closed pre-promotion analysis gating `autoPromotionSeconds`, fast post-promotion switchback to warm `PreviousActiveRS`, and `BlueGreenPreviewBoard` UI. |
| 7 | Notification subscriptions | Delivered in PR #478: `NotificationConfig.Status.Deliveries` proto + `ApplicationNotificationsBoard` in Application Policy tab. |

## Implementation Bias

- Prefer one Paprika Application view over three separate Argo-style product silos.
- Keep resource state inspectable: app heatmap, app diff workbench, resource detail, logs, events, and investigation should form one flow.
- Prefer controller-side capability over UI-only inference when the behavior affects sync correctness.
- Keep all new metrics in OTel unless extending existing direct Prometheus code.
