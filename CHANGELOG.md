# 🌶️ Changelog

All notable changes to Paprika are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### ✨ Features

- 🤖 **Connected agents: see and end the access you gave**:
  - Added a Connected agents page to the console, and `GET`/`DELETE` on `/mcp/agents` and `/observe/agents`, to list the MCP clients you have let in and end one. RBAC `admin` on the new `agents` resource covers everyone's. Ending is audited.
  - Agents now renew with their person's current groups, and need that person to have signed in to Paprika in the last 7 days (`mcp.signInMaxAge`). Agents that are already connected stay connected.
  - The name a client gives itself is shown on the consent pages and in the list as the client's own claim.

- 🔑 **Connecting an agent takes fewer steps**:
  - After you answer, the consent page goes straight back to the agent. Allowing it to look takes one press.
  - Fleet and Observe ask on the same page, with **Look** or **Look and change**. Both start on Look; Observe used to start with dashboard changes on when an agent asked for them.
  - Optional: with `mcp.includeSignals`, `/mcp` also offers the Observe tools, so one connection covers the fleet and its signals. The consent page then asks about each. Off by default.
  - Connect an agent adds Paprika to Cursor and VS Code with one press, and says when your agent is in.
  - Cursor can register: return addresses on a private app scheme are left out of a registration instead of refusing all of it. A code is still never sent to one.

### 🐛 Fixes

- 🤖 **Agents: the buttons act on the runs and tasks themselves**:
  - Pause holds the workflow run, and Stop ends the run or the agent task. Both used to change only what the page said.
  - More questions go to the agent task's own budget. A button shows only where it can do something.
  - The page says what became of each one, and still says it after a reload. With all projects in view, each run or task is checked in its own project.
  - Stop names the run and asks first, as it can't be started again. Pausing several runs says how many, and in which projects, before it goes.
  - `paprika intelligence agent-ops --steer` prints the same, and fails when nothing changed.
  - A run that waits for an approval says Waiting, not Paused.

- 🖥️ **Console, checked page by page in a real browser**:
  - Stream no longer draws log rows on top of each other on a phone.
  - The menu's line meets the page's line on Applications, Sync & diff and Observability.
  - On a phone the top bar shows one readable step back instead of two names cut to a few letters.
  - An address that does not exist gets a Paprika page with a way back.
  - A pod that is running but not ready says "Not ready".
  - Agents says a run is paused when its only agent is paused. It said Working beside it.
  - Missions shows the whole question on a phone, on as many lines as it needs.
  - Resources shows each object's whole name on a laptop, with what the object says on a line below it.
  - Headings on Actions, on a replay and on a pod go down one level at a time. `walk-console.mjs` now checks that.

## [1.1.0] - 2026-12-22

### ✨ Features

- 🌊 **Activity-Driven Multi-Cluster Stream Engine & 100-Cluster Informer Scaling** (`2035b42d`):
  - Added core Go `internal/stream` engine with Kubernetes protobuf built-in informers, lightweight protobuf `PartialObjectMetadata` CRD watchers with 24-worker coalescing promotion and 16-shard LRU caching, adaptive memory/throughput governor, dynamic pod log tailing, and OTel Prometheus `paprika_stream_*` metrics.
  - Added structured Query Horizon DSL (`api_version:`, `group:`, `crd:` with `Kind@apiVersion` and `group/ver/Kind` support), incremental O(1) facets, and dynamic subscription- & trigger-scoped CRD watching verified across an authentic HTTP/2 TLS 100-cluster × 10-CRD (1,700 `client-go` SharedInformer) emulator and `pprof` benchmark suite.
- 📼 **Black-Box Flight Recorder, CEL CRD Recording Triggers & Rollout Guardian** (`2035b42d`):
  - Added persistent disk-backed LRU incident capsule recording (`internal/stream/flight_recorder.go`, `persistent_lru.go`), compiled CEL trigger rules with fast-path pre-filtering and live Kubernetes Discovery / OpenAPI v3 CRD schema catalog, Streaming Rollout Guardian wired into `internal/controller/rollouts`, Fleet Contagion Radar, and multi-cluster Wave Circuit-Breakers.
  - Added gzip-compressed `paprika.stream.v1.StreamService` ConnectRPC API (`internal/api/stream_handler.go`) and Fleet MCP stream/trigger tools (`internal/api/mcp/tools_stream.go`).
- 🔎 **Saved Stream Queries, Cursor-Resumable MCP `tail_stream` & Shareable Views** (`782edc9f`, `28366c2a`):
  - Added persistent saved stream query views, cursor-resumable `tail_stream` and saved-query management via MCP, and `?view` URL synchronization in the Web UI.
- ⌨️ **Interactive `paprika stream` CLI, Bubble Tea TUI & Structured Metadata** (`28366c2a`, `c31e1c68`, `c6a64d80`, `2b6aa2b9`, `bef6af8e`):
  - Added `paprika stream` CLI subcommands (`ui`, `tail`, `views`, `triggers`), full-screen Bubble Tea TUI with rich ANSI coloring, in-TUI Application & Pod Logs drilldowns, structured event metadata extraction across Web UI and TUI, and `Taskfile.yml` `stream:tui`/`stream:tail`/`stream:views` tasks.
- ⚡ **Worker-Gzip Virtualized Stream Console & Visual CEL CRD Rule Builder** (`064017dc`):
  - Added `/dashboard/stream` powered by a dedicated Web Worker, native `DecompressionStream("gzip")` protobuf frame transport, 10,000-record off-thread ring buffer, and slot-pooled fixed-DOM virtualizer (`<= 22` mounted rows, 60fps).
  - Added visual + cursor-aware autocomplete CEL CRD rule builder backed by discovered cluster OpenAPI v3 schemas, grouped CRD/Kind stream filter dropdown, 1-click **"Watch CRD"** trigger flow, and `"watching <Kind> (<apiVersion>)"` trigger badges.
- 🗺️ **Insights 36/36 Full-Fidelity Native Go Maps, `paprika-stream` Starter & K8s Alert Mirroring** (`4032be2b`, `d36c7d99`, `#485`):
  - Upgraded `connection-map` and `geo-heatmap` in `internal/insights/render` to `FidelityFull` with Natural Earth 1:110m polygons, all 15 regional viewports, axial hex binning, and honeycomb grids (bringing all 36 chart types to `FidelityFull`).
  - Added the 19-widget `paprika-stream` Insights starter, eliminated the `selection.self-filter` lint warning on `pgsess-lock-tree` (47/47 documents passing zero-warning lint), hardened client-side `snapshot-store.ts` error rollback and stale-tile UX, mirrored Insights alert rules to Kubernetes ConfigMaps with DeepHost provider support (`d36c7d99`), and added truthful Shorted housing crawl evidence (`#485`).
- 🧪 **Multi-Cluster Local-Dev Stream Lab & Deep Correlation** (`5c48433e`):
  - Extended `hack/local-dev` with mock multi-cluster CRD streams (`Certificate`, `HTTPRoute`, `ScaledObject`, `ExternalSecret`), discovered CRD schemas, seeded triggers, and end-to-end anomaly → app → alerts → dashboard correlation.

### 🔒 Security

- 🛡️ **Pinned Runtime Alpine Base & Patched BusyBox** (`f655f236`, `#530`):
  - Pinned the runtime Alpine base image and required the fixed `busybox` package in `Dockerfile`.

### 🐛 Bug Fixes

- 🧠 **Container-Aware `GOMEMLIMIT` & Omega `api-server` Memory Headroom** (`4032be2b`):
  - Applied `memlimit.Apply` in `cmd/main.go` and raised Omega `apiServer` memory limit to `512Mi` (`192Mi` request) to prevent OOMKills under live streaming load.
- 📦 **Release UI Embedding, Prometheus Compatibility & CI Reliability** (`cba3754c`, `f24cdcb4`, `#527`, `#529`):
  - Built and embedded the static UI and `/insights` assets in release binaries/images (`-tags embedui`), added automatic Prometheus fallback when upstreams reject the optional `limit` query parameter, fixed Git error precedence, hardened Insights authoring proxy cancellation error mapping, and upgraded `go-redis/v9` (`v9.24.1` `ScanIterator.Vals`), `golang-jwt/jwt/v5`, `otelconnect`, and AWS SDK dependencies.

### 📚 Documentation

- 📝 Published the Paprika Stream engineering architecture blog post with live captures and diagrams (`8b3d1afc`).

## [1.0.1] - 2026-12-16

### 🐛 Bug Fixes

- Fixed `.github/workflows/release.yml` `verify-publish` distroless server image verification to inspect `/charts/`, TLS root certificates, and the absence of `sh`/`git` via `docker export` instead of invoking `--entrypoint /bin/sh`, with a regression guard in `internal/cicontract/workflows_test.go`.

## [1.0.0] - 2026-12-16

### ✨ Features

- 🏆 **Core CRD `v1` GA Graduation & Tri-Version Kind Soak** (`#507`):
  - Graduated all 16 core CRDs across `pipelines.paprika.io`, `rollouts.paprika.io`, `core.paprika.io`, `clusters.paprika.io`, and `observability.paprika.io` to `v1` storage while continuing to serve both `v1alpha1` and `v1beta1` (`storage: false`); kept experimental/opt-in groups (`policy`, `featureflags`, `providers`, `sandboxes`) on `v1alpha1`.
  - Promoted all 16 `v1` root structs to `conversion.Hub`, updated `v1alpha1` and `v1beta1` root structs to `conversion.Convertible` spokes targeting `v1`, registered all `v1` schemes in `cmd/main.go` and `cmd/cloud-run/main.go`, and verified full tri-version round-trips (`v1alpha1 → v1 → v1beta1 → v1 → v1alpha1`) for all 16 CRDs.
  - Extended `TestMultiVersionCRDContract` to enforce identical OpenAPI v3 structural schemas across `v1alpha1`, `v1beta1`, and `v1`, `< 750 KiB` CRD size bounds, and 1:1 Helm chart template parity (`task chart:crds`).
  - Extended `hack/test-helm-upgrade-rollback.sh` to verify all 16 CRDs serve `v1alpha1`, `v1beta1`, and `v1` (`storage=v1`) and validate lossless cross-version API server readback across all 5 core groups through `helm install` → `helm upgrade` → `helm rollback`.
- 🚨 **Live Insights Alert Evaluator, Persistent Alert Rules, Chart Events & Signed Notifications** (`709046bb`, `#510`, `#516`):
  - Added Chart Events, Alert Rules, Alert History, and Notification Channels UI (`709046bb`) backed by a persistent `/api/alert-rules` CRUD store (`#510`).
  - Added a live scheduled and on-demand alert rule evaluator (`internal/insights/alert_evaluator.go`, wired into `cmd/paprika-insights/main.go`) tracking `normal → pending (forMinutes) → firing → normal` transitions, emitting chart events automatically, dispatching deduplicated HMAC-SHA256 signed webhooks and Slack alerts, exposing `GET /api/alert-rules/instances` and `POST /api/alert-rules/{test,{id}/evaluate,{id}/silence}`, and removing demo alerting fallbacks (`#516`).
- 🔐 **Insights Multi-Tenant Project RBAC & Dashboard Library Filtering** (`#517`):
  - Added an optional `project` field across dashboard Zod, Go validator, JSON Schema, generated TypeScript SDK types, and Terraform provider model/printer.
  - Propagated verified `X-Paprika-Insights-Projects` scopes through the API proxy for dashboard CRUD and revision routes while keeping instance-wide datasource and query endpoints globally guarded, and added project filtering and badges in `DashboardTree`.
- 🔭 **Universal Gateway Telemetry Bridge & Live Workbenches** (`#515`):
  - Added a universal gateway metadata bridge across all gateway connectors (`/observe/api/explore`), exposed `POST /api/logs/query` and `POST /api/profiles/compare` (with read-only API proxy allowlisting), and wired `WorkbenchesHub` (Logs, Profiles, FinOps, Synthetics) and `LogExplorerView` to live backend endpoints with demo fixtures gated strictly out of production.
- 📊 **Portable `@paprika/chart-kit` Library & Shared Chart Browser Primitives** (`#509`, `#513`, `#520`, `#521`):
  - Exposed a portable Insights chart kit for dashboard hosts (`#509`) and shared Chart Browser controls, presets, and plot primitives (`#513`).
  - Added `@paprika/chart-kit/math` (SMA, EMA, Bollinger bands, Z-score, ROC, drawdown, rolling correlation, percentile rank, rebased index, spread/ratio, and declarative `applyOverlayTransform` / `transformPoints`), `npm run build:charts` compiled ESM + `.d.ts` packaging, and tag-driven `publish-sdks.yml` chart-kit publishing (`#520`).
  - Added `@paprika/chart-kit/metrics` (`summarizeSeries`, `alignSeries`, `niceDomain`, `formatMetricValue`), `@paprika/chart-kit/cache` (bounded LRU + TTL + SWR + in-flight coalescing `createSeriesCache`), and gap-safe `areaPath` (`#521`).
- 🧪 **Local Dev Lab, Tracing Correlation MCP Tools & Rich Chart Recipes** (`#522`):
  - Added `task dev:local` (`hack/local-dev`) with mock Kubernetes, rollout simulator, telemetry, alerts, traces, and real Fleet/Observe MCP servers.
  - Added read-only Observe MCP tools (`list_alert_rules`, `list_alert_instances`, `list_events`), the `tracing-alert-correlation` starter, 12 lint-verified rich plugin templates in `get_insights_schema(kind=plugin)`, console application alert/event deep links, and an interactive Tracing & Event Correlation workbench on the landing page.
- 🛡️ **Distroless Static Release Image & Resumable Fleet/Log Streaming** (`#523`):
  - Replaced external `tar` shell-out in `internal/source/s3.go` with a hardened pure-Go `compress/gzip` + `archive/tar` extractor and pinned release images to the verified multi-arch `gcr.io/distroless/static-debian12:nonroot` digest.
  - Upgraded `internal/api/events.Broker` with monotonic sequence numbers, a 256-entry per-topic replay ring buffer, `SubscribeSince` overflow/resync signaling, and Redis self-echo deduplication; added RBAC-filtered, heartbeated `StreamFleetEvents`, cursor-resumable `StreamResourceLogs`, cross-tab `BroadcastChannel` auth sync, and `createResilientStream` client recovery.
- 🧠 **Live Kubernetes, Casebook & Provider Wiring Across All 7 Intelligence Workbenches** (`#512`):
  - Connected Overview, Investigations, Incident Memory, Fleet Atlas, Recovery Rehearsal, Agent Operations, and Discovery tabs to live Kubernetes fleet, casebook, and `ObservabilityProvider` sources with honest empty and uninstrumented states and zero demo leakage in production.
- ⌨️ **Full Paprika CLI Operator Parity** (`#514`):
  - Added operator parity commands and tests across `clusters`, `apps`, `pipelines`, `rollouts`, `releases`, `appsets`, `observability`, `insights`, and `workloads` in `cmd/paprika/`.
- ⚙️ **Bounded `WorkflowPlatform` Execution Worker & Tag-Driven SDK Publishing** (`#518`):
  - Added `internal/workflows/worker.go` wired into both standalone API server (`cmd/main.go`) and operator mode (`cmd/main_operator.go`) with monotonic fenced worker leases, timer expiration, mandatory durable human-review gating for approval/side-effect steps, read-only `Application` diagnostics, and journal projection reconciliation.
  - Added strictly tag-driven `.github/workflows/publish-sdks.yml` for `@paprika/insights` (`sdk/typescript`) and `@paprika/chart-kit` (`ui/packages/insights`) publishing to GitHub Packages (`@paprikacd/*`) and npm (with provenance when `NPM_TOKEN` is configured), plus cross-platform `terraform-provider-paprika` release archives.

### 🐛 Bug Fixes

- Resolved multi-version `v1`/`v1beta1`/`v1alpha1` controller/webhook regressions and stabilized CI/Pages builds (`#510`).
- Pinned canary renders to the release revision (`#511`).

### 📚 Documentation

- Updated `docs/guides/crd-migration.md`, `docs/guides/v1-ga-readiness.md`, and `landing/content/site.json` for `v1` GA graduation (`#507`).
- Published the `v0.9.0` engineering release blog post and updated landing page CLI download links (`#506`).
- Prepared and refreshed `docs/releases/v1.0.0.md` and `CHANGELOG.md` covering all GA features (`#508`).

## [0.9.0] - 2026-12-15

### ✨ Features

- 🏛️ **Core CRD `v1beta1` Graduation & Dual-Version Soak** (`#504`):
  - Graduated all 16 core CRDs across `pipelines.paprika.io`, `rollouts.paprika.io`, `core.paprika.io`, `clusters.paprika.io`, and `observability.paprika.io` to serve both `v1alpha1` (`served: true, storage: false`) and `v1beta1` (`served: true, storage: true`), keeping experimental/opt-in groups on `v1alpha1`.
  - Added typed Go `conversion.Hub`/`conversion.Convertible` implementations and round-trip tests for all 16 CRDs, registered `v1beta1` schemes in `cmd/main.go` and `cmd/cloud-run/main.go`, and added `TestMultiVersionCRDContract` enforcing `v1alpha1`/`v1beta1` OpenAPI schema equality, `< 600 KiB` manifest bounds, and Helm chart template parity.
  - Switched `make manifests` to `crd:allowDangerousTypes=true,maxDescLen=0` for compact multi-version CRDs, added explicit `matchPolicy: Equivalent` on all 19 admission webhook rules, and extended `hack/test-helm-upgrade-rollback.sh` to verify live Kind `v1alpha1` ↔ `v1beta1` conversion across upgrade and rollback.
- 🗂️ **PVC-Free Kubernetes ConfigMap Execution Journal Store** (`#502`):
  - Added `journal.Mirror` and `KubeConfigMapMirror` (`768 KiB` gzipped cap, `16 MiB` gunzip bound, conflict-safe writes, fail-closed startup hydration), wired `--execution-journal-k8s-configmap`, exposed `executionJournal.kubernetesStore.{enabled,configMapName}` in the Helm chart, and enabled it in `deploy/omega-values.yaml`.

### 🐛 Bug Fixes

- Hardened `TestGetRetryBudgetAndCancellation` timeout headroom in `internal/observabilitygateway/connector/httphelp/httphelp_test.go` to eliminate `-race` CI flakiness (`#502`).

### 📚 Documentation

- Published the CRD Upgrade & Migration Runbook (`docs/guides/crd-migration.md`), registered it in `landing/content/site.json`, and updated `docs/guides/v1-ga-readiness.md` for Gate 1 and Gate 6 completion (`#504`).
- Published the `v0.8.0` engineering release blog post (`landing/content/blog/paprika-v080-split-plane-journal-upgrade-soak-cli.md`) and documented `executionJournal.kubernetesStore` in `docs/guides/operations.md` and `docs/guides/v1-ga-readiness.md` (`#503`).

### 📦 Other Changes

- Updated landing page CLI download links to `v0.8.0` (`#501`).

## [0.8.0] - 2026-12-15

### ✨ Features

- 📒 **Split-Plane Durable Execution Journal** (`#495`):
  - Added atomic `Store.RecordPipelineRun` and `PipelineRunRecorder` with caller-safe cloning and monotonic per-pipeline run numbering surviving retention compaction and disk restart.
  - Added authenticated cluster-internal journal ingest (`POST /internal/journal/events` on `:8082`) and bounded, idempotent `RemoteRecorder` with least-privilege token isolation separate from satellite task dispatch.
  - Added `--execution-journal-url` / `--execution-journal-token-file` flags, opt-in Helm `executionJournal` persistence (`helm.sh/resource-policy: keep`, `lookup`-preserved Secret, `strategy: Recreate`, `fsGroup: 65532`, NetworkPolicy rules), and single-writer chart validation guards.
- ⌨️ **Pipelines & Blue-Green Rollout CLI Parity** (`#492`):
  - Added `paprika pipelines list --project`, `validate`, `apply`, `watch` (`StreamPipelineEvents`), and `runs` (`ListPipelineRuns`).
  - Added `paprika rollouts list`, `promote`, `switchback` (fail-closed Blue-Green + warm `PreviousActiveRS` guard), and `abort`.
- 📊 **Insights `F14`/`F17` Runtime Wiring & `v1.0.0` GA Readiness** (`#494`):
  - Wired lazy-loaded `CardinalityComparisonView` into `MetricInspector` and live `preflightFetcher` into `TargetPreflightPanel` across repository gallery, starter picker, editor, and dashboard manager within first-view CSS budgets.
  - Normalized `charts/chart/Chart.yaml` dev version to `0.0.0-dev` (with `helm-publish.yml` skipping OCI pushes for `*-dev*`) and published `docs/guides/v1-ga-readiness.md`.

- 🌐 **Interactive Landing Page Platform Uplift** (`#498`):
  - Added an Orchestration Capability Atlas + CLI preview, interactive Canary & Blue-Green healthcheck/rollback simulator, Multi-Runtime Pod Compute & Sandboxes explorer, and an instant scrubbable SVG Telemetry Playground linked directly into the 39-dashboard / 36-chart live Insights demo console, with unit and Playwright verification coverage (`0.0000` CLS).

### 🐛 Bug Fixes

- Hardened `paprika.validateExecutionJournal` and Deployment `spec.strategy` rendering so values overlays switching `strategy.type: Recreate` with `rollingUpdate: null` validate and render cleanly across Helm 3 and 4 (`#499`).

### 🛡️ Reliability & CI

- Added automated Kind split-plane `helm install` → `helm upgrade` → `helm rollback` → `helm uninstall` soak test (`hack/test-helm-upgrade-rollback.sh`) verifying PVC/Secret/CR preservation, HTTP 200 probes, fail-closed internal journal auth, and durable journal survival (`#496`).

### 📚 Documentation

- Documented `v0.7.0`/`v0.8.0` features, CLI parity, and split-plane execution journal operations, and published the `v0.7.0` Argo parity release blog post (`#493`, `#495`, `#496`).

### 📦 Other Changes

- Streamlined `AGENTS.md` and adjusted Observe plugin metadata to fit listing limits (`#491`).
- Updated landing page CLI download links to `v0.7.0` (`#484`).

## [0.7.0] - 2026-12-14

### ✨ Features

- 🎯 **Argo CD Fleet Console Parity** (`#478`):
  - Populated `ListDriftDetailsResponse.ignore_rules` and added active diff-ignore rule explanations, optional ignore reasons, and removal controls in `SyncDiffWorkbench` and `ResourceDetailPanel`.
  - Added `HookStatus.SyncWave` (CRD/proto/controller) and ordered `HookTimeline` (`PreSync → Sync waves → PostSync → SyncFail`) in Application health views.
  - Added the audited `scale_workload` MCP tool and `ResourceActionsMenu` (Restart, Scale, Pause, Resume) with mandatory server-side dry-run diff previews.
  - Added `ApplicationSetRollingSyncBoard` with `RollingSync · Step N` badges and exposed `NotificationConfig.Status.Deliveries` in `ApplicationNotificationsBoard`.
- ⚡ **Live Pipeline Operations, Step Outputs & Step-Level OTel Metrics** (`#479`):
  - Added RBAC-authorized Connect server-streaming RPC `StreamPipelineEvents` for live DAG phase/step updates with polling fallback.
  - Surfaced step outputs and lazy ConfigMap `GetArtifact` download links in `StepDetailPanel` and the Artifacts board.
  - Added server-side `project` filtering on `ListPipelines`, phase filter chips with counts, namespace/project/search filters, column sorting, and confirmed bulk cancel.
  - Added OTel SDK `paprika_pipeline_step_duration_seconds` and `paprika_pipeline_step_executions_total` metrics plus avg/slowest step stats and step timestamps in the UI.
- 📝 **Durable Pipeline Run History Comparison & Pipeline-as-Code YAML Editor** (`#480`):
  - Recorded terminal `Pipeline` executions (`CategoryPipelineRun`) idempotently from `PipelineReconciler` and wired `--execution-journal-dir` in operator mode.
  - Added `PipelineRunHistoryBoard` with side-by-side Baseline/Target step outcome and duration delta comparison, in-place failed-step retry shortcuts, and clone-to-editor re-run links.
  - Added `ValidatePipelineYAML` and `ApplyPipelineYAML` Connect RPCs plus `/dashboard/pipelines/editor/` with schema/cycle validation, topological DAG execution waves, and guarded dry-run unified diff apply.
- 🔵🟢 **Blue-Green Preview/Switchback Workflow & Reusable Artifact Repository Refs** (`#481`):
  - Added fail-closed pre-promotion analysis gating `autoPromotionSeconds`, revision-pinned Blue-Green Active/Preview Service selectors, instant post-promotion switchback to warm `PreviousActiveRS`, and the `BlueGreenPreviewBoard` UI.
  - Added optional `repositoryRef` on `PipelineOutput` and `ArtifactSpec` resolving reusable `Repository` (`core.paprika.io/v1alpha1`, `type: oci`) base URLs, `insecure` TLS settings, and `secretRef` credentials in `PipelineReconciler` and `ArtifactReconciler`.
  - Reconciled `TODO.md` and `docs/argo-feature-coverage.md` with all completed backlog items.

### 📦 Other Changes

- Updated landing page CLI download links to `v0.6.0` (`#477`).

## [0.6.0] - 2026-12-13

### ✨ Features

- 🤖 **AI Operations, Workflow Studio & Incident Intelligence** (`#464`–`#472`, Epic `#256`):
  - Published typed reusable actions and the Action Workbench (`#464`), durable workflow run state with condition history, attempt tracking, and resumable waits (`#465`), and target-bound action dispatch with uncertain-effect reconciliation (`#468`).
  - Added bounded agent task execution with typed findings and exact evidence (`#466`), multi-view Workflow Studio authoring (Canvas, Outline, Source) (`#467`), and Run Inspector with unpublished template draft promotion (`#469`).
  - Delivered Incident Intelligence with versioned hypotheses and exact evidence (`#470`), Fleet Atlas, Recovery Rehearsal, Agent Operations, and Incident Memory (`#471`), plus Discovery prototypes (`#472`).
- 🧭 **Delivery Safety, Preflight Plans & Fleet Investigations** (`#449`–`#463`):
  - Added combined sync-window decision explanations and eligible-interval forecasts (`#449`), snapshot-bound pipeline retry previews with stop checks (`#450`), snapshot-bound rollback previews (`#451`), guarded promotion candidate reviews (`#452`), scoped fleet-wide drift review (`#454`), and typed rollout gate evidence with durable decision receipts (`#455`).
  - Added read-only target-aware deployment preflight plans (`#456`), versioned artifact release composer with reviewed publication (`#457`), durable causal deployment execution journal (`#458`), and pinned multi-application release-train version-set plans (`#459`).
  - Added evidence-linked runbook checklists (`#460`), historical saturation & bounded capacity scenario planner (`#461`), saved investigation casebooks with immutable evidence captures (`#462`), and paused-first incident replay with distinct three-clock timelines (`#463`).
- 📦 **Sandbox Execution Control Plane & Compute Providers** (`#441`–`#444`, `#473`, Epic `#277`):
  - Implemented `Sandbox` and `SandboxRun` controllers with provider capability negotiation, orphan sweeping, AppProject tenant quotas, replay-safe execution fencing, warm pools, opt-in Pipeline execution bridge, Virtual Kubelet conformance projection, 7 `paprika_sandbox_*` OTel metrics, and `paprika sandboxes` CLI (`#473`).
  - Unified sandbox placement checks across compute providers and added Agent37 inventory and workspace compute spend inspection (`#441`–`#444`).
- 🌐 **Kubernetes SEO Hubs, Comparisons, Interactive Tools & Kind Examples** (`#475`, `#247`–`#253`):
  - Launched `/kubernetes/` (7-cluster pillar hub), `/compare/` (6 evidence-backed comparisons covering Argo CD, Flux CD, Argo Rollouts, Flagger, Argo CD vs Flux, and open-source CD tools), `/tools/` (4 strictly client-side K8s tools), `/examples/` (4 CI-verified Kind examples), 8 engineering guides with distinct inert SVG covers, `robots.txt` + canonical 62-URL sitemap, and interoperability/credibility/measurement docs.

### 🐛 Bug Fixes

- Recovered failed releases on branch updates, added retry CLI/condition surfaces, and separated applied vs desired state (`#447`).
- Restored chart height and pinned tooltips in Insights Chart Explorer and Embed View (`#446`).

### ⚡ Performance & CI

- Consolidated and accelerated CI under 5m with parallel lanes, BuildKit Go module/build cache mounts, native `git-http-backend` CGI tests replacing 9 Docker containers, split webhook unit vs envtest shards, shared immutable OCI chart publishing, phase receipts, and V1–V6 audit contracts (`#445`, `#448`, `#474`).
- Standardized Go `1.27.5` toolchain across builds (`#453`).

## [0.5.0] - 2026-12-12

### 🔒 Security

- Carried forward all `v0.4.8` security patches onto `master`: upgraded Go toolchain and builder images to Go `1.27.5`, Helm SDK to `v3.21.4`, `golang.org/x/crypto` to `v0.61.0`, `golang.org/x/net` to `v0.64.0`, and enabled `apk upgrade --no-cache` across runtime container images.

### ✨ Features

- 📊 **Paprika Insights Grafana parity & investigation workbenches** (`#435`): added correlated Loki log drilldowns, live Grafana Pyroscope Flamebearer v1 differential CPU/memory profiling, bounded OpenCost interval cost allocations, historical Prometheus alert rule dry-runs, synthetic journey monitoring, SLO burn-window event populations, pod memory request ledger, source compatibility checks, 20-revision semantic diffs, reading pause, docked inspector, and release cohort/dependency comparison.
- 🔭 **Observability Gateway integration** (`#435`): added `pyroscope` and `opencost` `ObservabilityProvider` connectors with caller-delegated RBAC and bounded time/payload controls over `/observe/mcp` and HTTP routes.
- 🖼️ **Pure-Go native Insights renderer & embedding** (`#434`): implemented 1:1 pure-Go native SVG/PNG rendering synced across all 36 chart types for `render_dashboard` and `render_chart` MCP tools without requiring a browser sidecar, plus `<paprika-insights>` shadow-DOM embedding.
- 🧩 **Dashboards as Code**: added YAML rows, JSON, TypeScript SDK (`paprika-insights synth`), Terraform provider (`terraform/`), `paprika insights` CLI (`export`, `plan`, `apply`, `release`), managed read-only locks, and matching Observe MCP tools.
- 🗂️ **Kubernetes ConfigMap storage mirroring for Insights** (`#432`): added optional ConfigMap persistence mirroring for dashboards and store state, plus hover `tooltipView` sub-graphs on pie slices (`#431`).
- 📦 **Sandboxes API (`sandboxes.paprika.io/v1alpha1`)**: added `Sandbox` and `SandboxRun` CRDs and local/Kind compute emulator support.
- 🍪 **Unified analytics consent banner & GA4 integration** (`#439`): added a strict opt-in cookie consent banner governing both Google Analytics 4 (activated via `GA_MEASUREMENT_ID` repository variable) and Flaggr across the public docs, blog, and landing site.
- 🛡️ **Release pipeline & SemVer tooling** (`#439`): fixed GoReleaser scoped Conventional Commit filtering and duplicate changelog rendering, added `.github/release.yml`, stamped verified immutable server image and OCI Helm chart digests plus optional `docs/releases/vX.Y.Z.md` highlights on publish, added overwrite protection to `helm-publish.yml`, and added `hack/prepare-release.sh` + `task release:prepare` / `task release:check`.

### 📚 Documentation

- Documented all Insights parity workbenches, Pyroscope/OpenCost providers, and gateway APIs (`#436`).
- Added custom MDX documentation components (`<Callout>`, `<Tabs>`, `<Steps>`, `<Figure>`, `<DemoLink>`), 11 live Demo Explorer screenshots, and removed private environment references (`#437`).
- Published four engineering blog articles on AI-first dashboarding, Kubernetes orchestration, investigation workbenches, dashboards-as-code co-authoring, and truthful reliability views (`#438`).
- Added [Releasing Paprika](docs/guides/releasing.md) and the agentic release skill (`.agents/skills/paprika-release/SKILL.md`), and modernized `README.md` (`#439`).

### 🐛 Bug Fixes

- Renamed the Insights `--kubeconfig` flag to `--k8s-kubeconfig` to eliminate a flag collision with `controller-runtime` (`#433`).
- Embedded the updated capsicum console mark in MCP assets and improved mobile legend row layout in Insights charts.

## [0.4.8] - 2026-12-11

### 🔒 Security

- Built release binaries and server image with Go `1.27.5` and patched module dependencies (`d1f640c1`).

## [0.4.7] - 2026-11-06

### 🐛 Bug Fixes

- Eliminated controller status-conflict retry errors and resolved an OCI Helm chart cache concurrency race (`#192`).

### 📚 Documentation

- Enforced the visual QA gate for Observe MCP dashboard authoring (`1ccb631f`).

## [0.4.6] - 2026-11-06

### 🐛 Bug Fixes

- Skipped cluster-wide informers in the diff engine when RBAC denies cluster-scoped list/watch access (`#189`).

## [0.4.5] - 2026-11-06

### 🐛 Bug Fixes

- Deferred inline diffs during active rollouts instead of emitting transient error logs (`#186`).

## [0.4.4] - 2026-11-06

### ✨ Features

- Added `npx`-based installation for the Paprika Observe MCP plugin and documented OAuth setup (`1732e5c8`).
- Persisted MCP OAuth sessions across API server restarts (`0bc6a293`).
- Published the public interactive Paprika Insights chart showcase and snap-aware drag/resize dashboard layout editing in Widget Lab (`65aa55ea`, `b6d9f461`).
- Unified Gamma themes (including System mode), per-widget tooltip scoping with Escape stack, calendar axes, reference lines, brush selection, and dashboard timezone/window controls (`a880bd0e`, `8caf5f24`).

### 🐛 Bug Fixes

- Deleted completed pipeline step Jobs and pruned old promotion Pipelines (`#182`).
- Isolated webhook HTTP transports to prevent parallel close races (`fb8688c3`).
- Advertised OAuth linking metadata for ChatGPT MCP connections and fixed sign-in return across browser tabs (`3a936f73`, `d24bcef4`).

## [0.4.3] - 2026-10-29

### 🐛 Bug Fixes

- Reported multi-cluster satellite policy claims accurately (`#163`).
- Fixed gauge reading fit and pinned chart inspector scrolling (`#162`).

## [0.4.2] - 2026-10-29

### ✨ Features

- Supported keyless direct GKE fleet connections (`#161`).
- Added rich chart composition, Insights repository dashboard examples, live service coverage checks, and Observe MCP dashboard authoring & `query_dashboard` compact signal reads (`#159`, `3f8d71ec`, `41f8027f`, `5afe16f3`).
- Added namespace-restricted API and Observability Gateway instances (`#139`) and post-deployment control-plane health (`paprika health --fail-on-degraded`, `2aab3d4e`).
- Added console command palette, resizable application detail rail, and unified empty-list vocabulary (`7bc98df4`, `86fc93c7`, `53ef7088`).

### 🐛 Bug Fixes

- Allowed managed releases to reconcile NetworkPolicies (`#156`) and guarded transient health rollbacks (`#153`).
- Retained dynamic OAuth client registrations across restarts (`#138`) and preserved Observe consent across console sign-in (`#146`).
- Resolved workload logs using actual pod selectors (`#143`) and allowed namespace-scoped read-only investigation (`#142`).

## [0.4.1] - 2026-10-22

### 🐛 Bug Fixes

- Allowed named `PriorityClass` and `ComputeClass` reads in controller RBAC (`2e6b19d9`).

## [0.4.0] - 2026-10-22

### ✨ Features

- Added the multi-cluster satellite observation store (`internal/obsstore`), chart configuration for split-mode deployments, and coalesced fleet observation merging (`1aa6a2c6`, `8b012ace`, `83016d0e`).
- Added the reproducible three-cluster Kind fleet rig (`task fleet:up`, `5e88ddf7`).

### 🐛 Bug Fixes

- Prevented cluster status writers from overwriting each other (`c37a10ac`).

[Unreleased]: https://github.com/paprikacd/paprika/compare/v1.1.0...HEAD
[1.1.0]: https://github.com/paprikacd/paprika/compare/v1.0.1...v1.1.0
[1.0.0]: https://github.com/paprikacd/paprika/compare/v0.9.0...v1.0.0
[0.9.0]: https://github.com/paprikacd/paprika/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/paprikacd/paprika/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/paprikacd/paprika/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/paprikacd/paprika/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/paprikacd/paprika/compare/v0.4.8...v0.5.0
[0.4.8]: https://github.com/paprikacd/paprika/compare/v0.4.7...v0.4.8
[0.4.7]: https://github.com/paprikacd/paprika/compare/v0.4.6...v0.4.7
[0.4.6]: https://github.com/paprikacd/paprika/compare/v0.4.5...v0.4.6
[0.4.5]: https://github.com/paprikacd/paprika/compare/v0.4.4...v0.4.5
[0.4.4]: https://github.com/paprikacd/paprika/compare/v0.4.3...v0.4.4
[0.4.3]: https://github.com/paprikacd/paprika/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/paprikacd/paprika/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/paprikacd/paprika/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/paprikacd/paprika/compare/v0.3.7...v0.4.0
