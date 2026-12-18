# Paprika Feature Overview

Paprika is an Apache 2.0 Kubernetes application delivery project with
progressive rollouts, multi-cluster management and an observability workspace.
Applications, Templates, Pipelines, Stages and Releases record the delivery
lifecycle. The project is early-stage; use a non-production cluster for your
first evaluation.

## Choose a starting point

| Your task | Start here | What to verify |
| --- | --- | --- |
| Deploy your first application | [Getting started](getting-started.md) | Operator readiness, the created Release and workload health. |
| Promote a tested revision | [Environment promotion](guides/environment-promotion.md) | Upstream revision, verification results, target settings and candidate approval. |
| Investigate a changed or unhealthy workload | [Drift and prune](guides/drift-and-prune.md) | Desired/live differences and resource health are separate observations. |
| Build a dashboard with your telemetry | [Insights dashboards](guides/insights.md) & [Examples](guides/dashboard-repository-examples.md) | Provider mappings, query bindings, fresh samples and the rendered layout. |
| Investigate logs, profiles, rules, journeys, or costs | [Insights workbenches](guides/insights-workbenches.md), [Pyroscope](guides/pyroscope-provider.md), & [OpenCost](guides/opencost-provider.md) | Authorized gateway providers, correlation mode, reconciliation and coverage states. |
| Manage dashboards as code | [Dashboards as code](guides/dashboards-as-code.md) | `paprika-insights lint`, `paprika insights plan`, exact-ETag applies, and managed locks. |
| Run CI on a short-lived Boat worker | [Micropod caches and scratch disk](guides/compute-console.md#run-build-jobs-on-a-boat-worker) | Job completion, cache reuse, disk cleanup and startup timings. |
| Connect an agent to delivery or observability | [Fleet plugin](guides/mcp-plugin.md) or [Observe plugin](../plugins/paprika-observe/README.md) | The selected endpoint, OAuth scopes and an actual authorized read. |

The CLI is a client for an existing Paprika API. Installing it does not
install the Kubernetes operator. Likewise, installing a plugin does not
deploy its MCP server or complete OAuth sign-in. Follow the corresponding
setup guide before running commands against a server.

## Core Concepts

| Feature | Description | Guide |
|---------|-------------|-------|
| **Application CRD** | Top-level resource that models a deployable application, its source, stages, sync policy, and health checks. | [Getting Started](getting-started.md) |
| **Template Sources** | Render manifests from Helm charts, Git repositories, S3 objects, OCI artifacts, or inline bundles. | [Getting Started](getting-started.md), [API Reference](api.md) |
| **Pipelines** | CI-style DAG workflows backed by Kubernetes Jobs with live `StreamPipelineEvents` streaming, Pipeline-as-Code YAML editor & wave preview, durable run history comparison, reusable OCI `repositoryRef` artifacts, step-level OTel metrics, and snapshot-bound step retries. | [Pipeline Guide](guides/pipelines.md) |
| **Stages** | Environment definitions (dev, staging, production) with ring numbers, cluster refs, canary config, and gates. | [Getting Started](getting-started.md), [Canary Guide](guides/canary.md) |
| **Releases** | Promotion lifecycle through stages with verification and rollback support. | [Getting Started](getting-started.md) |

## Progressive Delivery

| Feature | Description | Guide |
|---------|-------------|-------|
| **Canary** | Weighted traffic shifting with configurable steps, intervals, and automated analysis. | [Canary Guide](guides/canary.md) |
| **Blue-Green Preview & Switchback** | Revision-pinned Active and Preview Services, fail-closed pre-promotion analysis gating `autoPromotionSeconds`, warm `PreviousActiveRS` standby, fast switchback, and the `BlueGreenPreviewBoard` UI. | [Canary & Blue-Green Guide](guides/canary.md#blue-green-deployments-preview-service--fast-switchback) |
| **Environment promotion** | Select a completed upstream release's pinned revision, verify the upstream environment, and retain separate target settings and approval for each Application. | [Promotion Guide](guides/environment-promotion.md) |
| **Multi-cluster** | Automatically onboard remote state through outbound satellites, merge shared app placements, and deploy through Stage-level cluster connections. | [Multi-cluster Guide](guides/multi-cluster.md) |
| **Gates** | Automated smoke-test and duration gates plus manual approval gates. | [Gates Guide](guides/gates.md) |
| **Health Checks** | CEL-based and HTTP-probe health evaluations for applications and resources. | [Getting Started](getting-started.md) |
| **DeepHost delivery** | Git-sourced Helm delivery of a Kubernetes hosting platform with staged promotion, router health checks, rollback, and shared Envoy integration. | [DeepHost Integration](guides/deephost.md) |

## Drift and Lifecycle

| Feature | Description | Guide |
|---------|-------------|-------|
| **Drift Detection** | Label-selector diff engine comparing desired manifests against live state with API-group-aware resource keys and Kubernetes-default omission. | [Drift and Prune](guides/drift-and-prune.md) |
| **Pruning** | Opt-in garbage collection of stale resources after apply, with prune protection annotations and cluster-scoped kind allowlists. | [Drift and Prune](guides/drift-and-prune.md) |
| **Prune Preview** | `status.prunableResources` lists what would be pruned before enabling prune. | [Drift and Prune](guides/drift-and-prune.md) |
| **Sync Waves & Hook Timeline** | `paprika.io/sync-wave` (or Argo CD's `argocd.argoproj.io/sync-wave`) orders sync-phase resources and hooks (`PreSync → Sync waves → PostSync → SyncFail`); each wave is health-gated before the next applies and visualized in `HookTimeline`. | [Operations](guides/operations.md) |
| **Server-Side Validate** | `syncOptions.serverSideValidate` dry-run applies the rendered manifests through admission before workload mutation. A successful preflight does not make later multi-resource apply atomic. | [Operations](guides/operations.md) |
| **Selective Sync** | `SyncResources` re-applies only named resources of the current release, with dry-run selector validation and selective prune. | [Operations](guides/operations.md) |
| **ApplicationSet Rolling Sync & Notifications** | `strategy.type: RollingSync` rolls template changes across generated apps in labeled, health-gated batches with `maxUpdate` budgets (`ApplicationSetRollingSyncBoard`), while `ApplicationNotificationsBoard` surfaces redacted webhook subscriptions and recent delivery outcomes. | [Operations](guides/operations.md) |
| **Resource Patching & Diff-Ignore Rules** | `ApplyResourcePatch` powers Restart, Scale, Pause, and Resume (`ResourceActionsMenu`, `restart_workload`, and `scale_workload` MCP tools) with mandatory server-side dry-run diff previews; `IgnoreDriftedField` manages explained ignore-difference rules with one-click removal. | [Operations](guides/operations.md) |

## Observability

| Feature | Description | Guide |
|---------|-------------|-------|
| **Drift Metrics** | `paprika_out_of_sync` and `paprika_prunable` gauges updated on every diff evaluation. | [Metrics and Alerting](guides/metrics.md) |
| **Prune Metrics** | `paprika_prune_total` counter per application and kind. | [Metrics and Alerting](guides/metrics.md) |
| **OTel Metrics** | Render, pipeline step (`paprika_pipeline_step_duration_seconds`, `paprika_pipeline_step_executions_total`), git, auth, SSE, and event metrics via OpenTelemetry with Prometheus export. | [Metrics and Alerting](guides/metrics.md) |
| **Observability Gateway** | Second MCP surface at `/observe/mcp` for querying logs, metrics, traces, profiles, costs, and typed records through pluggable `ObservabilityProvider` connectors (Prometheus, Loki, Tempo, OTLP, Pyroscope, OpenCost, AWS, GCP, Vultr Monitoring, read-only PostgreSQL, Uptime, mock), with its own `paprika:observe` scope and token audience. | [Observability Gateway](guides/observability-gateway.md), [Pyroscope](guides/pyroscope-provider.md), [OpenCost](guides/opencost-provider.md) |
| **Insights dashboards** | Built-in workspace with **36 chart types** (6 built-ins + 30 plugins, including the pod memory request ledger), saved queries, dynamic/multi variables, click-to-filter drilldowns, `slo-summary` burn-window populations and coverage, trace waterfalls, semantic revision diff & restore-as-draft, reading pause, docked inspector, 4 first-party starters, and `<paprika-insights>` embedding. | [Insights Dashboards](guides/insights.md), [Examples](guides/dashboard-repository-examples.md) |
| **Insights investigation workbenches** | Read-only correlated Loki trace-to-log inspection, live Pyroscope differential profiling, OpenCost bounded-interval unit-cost ledgers, historical alert rule dry-runs, synthetic journey monitoring, live Prometheus metadata source compatibility, binding repair, evidence coverage, and portable bundle preflight. | [Insights Workbenches](guides/insights-workbenches.md) |
| **Dashboards as code** | Author and sync dashboards from YAML (`rows` shorthand), JSON, TypeScript (`@paprika/insights`), or Terraform (`paprikacd/paprika`) with `plan`/`apply`/`release` over CLI or Observe MCP. | [Dashboards as Code](guides/dashboards-as-code.md) |
| **Observe authoring & MCP App** | Discover starters and schemas (`get_insights_schema(kind="plugin")`), dry-run with `validate_dashboard`, edit atomically via `patch_dashboard`, and query all signals in one place (`query_dashboard` + Markdown board + interactive `ui://paprika/dashboard` MCP App), bundled with the `paprika-observe` and `paprika-dashboards` skills. | [Observe Plugin](../plugins/paprika-observe/README.md) |
| **Visual verification** | Optional private browser worker captures actual saved dashboards and focused widget inspectors; use live queries separately to check values and freshness. | [Browser Renderer](guides/observe-browser-renderer.md) |

## Interfaces

| Feature | Description | Guide |
|---------|-------------|-------|
| **Dashboard** | Built-in web UI served on port `3000` with live SSE updates. | [Dashboard Guide](frontend.md) |
| **CLI** | Cobra-based `paprika` CLI for listing resources, syncing apps, and approving gates. | [CLI Guide](cli.md) |
| **API** | Connect-RPC service `paprika.v1.PaprikaService` for programmatic access. | [API Reference](api.md) |
| **Codex and Claude plugin** | Authenticated MCP tools for fleet inspection, app health, drift, workload logs, and delivery actions, with an interactive console and app mentions in supporting hosts. | [Plugin Installation and Usage](guides/mcp-plugin.md) |

## Security

| Feature | Description | Guide |
|---------|-------------|-------|
| **Auth** | Basic auth and OIDC bearer token authentication on the API/UI. | [Auth Guide](guides/auth.md) |

## Next Steps

- New to Paprika? Start with [Getting Started](getting-started.md).
- Want to automate deployments? Read the [CLI](cli.md) or [API](api.md) guides.
- Working in Codex or Claude? [Install and use the Paprika plugin](guides/mcp-plugin.md).
- Building dashboards through MCP? [Connect Paprika Observe](../plugins/paprika-observe/README.md).
- Moving a tested revision between environments? Read [Environment Promotion](guides/environment-promotion.md).
- Need progressive delivery? See [Canary](guides/canary.md) and [Gates](guides/gates.md).
- Running across clusters? See [Multi-cluster](guides/multi-cluster.md).
- Delivering DeepHost? See [DeepHost Integration](guides/deephost.md).
- Managing drift and stale resources? See [Drift and Prune](guides/drift-and-prune.md).
- Setting up monitoring? See [Metrics and Alerting](guides/metrics.md).
- Building and deploying Paprika itself? See [Operations](guides/operations.md).
