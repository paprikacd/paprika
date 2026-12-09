# Agent Instructions

## Goal

Operate and improve Paprika on the VKE cluster. Fix bugs, add features,
deploy changes safely, and keep the shared `paprika-e2e` namespace healthy.

## Investigating Shorted production

Start with the [Shorted health runbook](docs/guides/shorted-health.md). Use the
read-only Paprika Observe `query_dashboard` examples there for stock delivery,
paid journeys, job failures and cache utilisation. Record the UTC window, source
freshness and affected route or job. For cache findings, give the denominator
and origin fetch count for the same completed window. Keep missing observations
unknown and use the scoped production connection for Telesis.

## Dashboard Design

For Insights dashboards, charts, maps, tooltips, responsive layouts, and panel
editing, read the repository's
[Paprika Dashboard Design skill](.agents/skills/paprika-dashboard-design/SKILL.md)
before designing or implementing changes. Its bundled references, visual
fixtures, review templates, and contract checker guide the work alongside the
current `DESIGN.md` and applicable directory instructions.

**Authoring procedure and gates.** Build or change a dashboard with the Paprika Observe
skill procedure (`plugins/paprika-observe/skills/paprika-observe/SKILL.md`). Composition rules
are served by `get_insights_schema` and the observe server instructions; this file does not restate them.

- Lint: `go run ./cmd/paprika-insights lint --served-schema-examples ui/packages/insights/src/repository-examples/catalog.json internal/insights/starters`.
  CI also lints the gallery export and the reference fixtures.
- Visual matrix: `ui/e2e/insights-visual-matrix-linux.sh` (Docker; `--update` records the baseline).
- Playground: `cd ui && npm run insights:lab` (hot-reloading, synthetic fixtures).
- Dev loop (unit tests, lint, browser suites and tags, visual matrix): `docs/guides/insights-dev-loop.md`.
- Local loop: `docs/guides/local-dashboard-polish.md`. `render_dashboard` needs
  `PAPRIKA_OBSERVE_RENDER_URL` and `PAPRIKA_OBSERVE_RENDER_SECRET`; see `docs/guides/observe-browser-renderer.md`.
- Package rules, tasks and setup: `ui/packages/insights/AGENTS.md` and `README.md`.
- Contracts, guides and dated evidence are indexed in `docs/design/insights/README.md`. Dated evidence lives in
  `docs/design/insights/receipts/`, not here.

### Repairing a live dashboard

Repair drifted dashboards with the tested toolkit before writing new queries:
`hack/dashboard-presentation/patches.json` (reviewed widget edits, planned and applied with
the patch applier after the UI release is deployed), `hack/service-overview/`
(exact-ETag query patches; `migrate.mjs` previews, then applies through an authenticated
Observe MCP client), `hack/shorted-queries/` (Shorted query fixtures), the coverage gate
`ui/e2e/service-overview-coverage.mjs`, and the promtool PromQL fixtures. CI runs the hack
and coverage tests in one step. Missing telemetry stays empty. An absent error-class series
may become zero only against observed request traffic, and zero-traffic ratios stay
undefined. The patch applier (`hack/insights-patch/`) plans a set, then writes it with
`--apply --receipt <file>` using exact ETags; its usage is in `hack/insights-patch/README.md`.
CI runs `node --test hack/service-overview/*.test.mjs hack/shorted-queries/*.test.mjs ui/e2e/service-overview-coverage.test.mjs hack/insights-patch/*.test.mjs hack/dashboard-presentation/*.test.mjs`.
The source requirements are in [dashboard data coverage](docs/guides/dashboard-data-coverage.md).

## Get changes live and prove Paprika Observe works

This is the **execution checklist**, not a claim about the current deployment.
Follow it when the user asks to deploy Paprika, reconnect MCP, create a live
dashboard, or verify a release. The detailed cluster constraints below still
apply.

1. **Source → validated PR.** Work in a feature branch, open a PR and inspect
   the required CI outcomes, especially Go lint/race tests, MCP contracts,
   Insights/browser smoke, integration, Helm, and distribution checks.
   Read the job failure logs and fix the cause; a source merge, a green unit
   test, or successful GitHub Pages publishing is **not** a VKE deployment.
2. **Merge → immutable image → VKE.** On `master`, inspect the matching
   `.github/workflows/ci.yml` GitHub Actions run. Confirm `Publish image`
   succeeded and `Deploy published image to VKE / Deploy and validate on VKE`
   succeeded for the **same commit SHA**. Record the immutable
   `ghcr.io/paprikacd/paprika@sha256:…` image digest, Helm release
   `paprika-e2e`, namespace `paprika-e2e` and revision. Before a manual
   cluster write, confirm `kubectl config current-context`. Preserve the
   existing Insights PVC (`paprika-e2e-insights`, phase `Bound`); never replace
   its retained contents as a side effect of deployment.
3. **Inspect live workloads.** The API server, controller manager, Insights,
   observability gateway, repo server and webhook receiver should be
   running and Ready, with restart counts examined. Check the deployed
   `/healthz`, `/readyz`, UI and `/metrics` endpoints (HTTP 200) through the
   intended authenticated/port-forward route. Prefer GitHub's VKE deployment
   receipts and `kubectl` evidence, not assumptions from `master`.
   Healthy pods do **not** establish that a dashboard has fresh data.
4. **Connect the correct MCP surface.** Fleet MCP is `/mcp`; observability
   MCP is `https://paprika.benebsworth.com/observe/mcp`. Select the existing
   **Paprika Observe** app in ChatGPT or connect via the client's native
   OAuth flow; it requires `paprika:observe` for read and additionally
   `paprika:insights:write` plus human Insights RBAC for saved-query/dashboard
   authoring. The audiences are separate. A GitHub-backed CLI plugin install
   (`npx --yes --package=github:paprikacd/paprika -- paprika-plugins install observe --client codex`,
   or `--client claude`) does **not** register a ChatGPT custom MCP app.
   If tools are absent, verify that the authenticated app is selected in a
   fresh conversation. Do not create another plugin, invent app IDs, paste
   bearer tokens or commit account-specific `.app.json` bindings.
5. **Author and prove the dashboard.** Follow the Paprika Observe skill's
   "Build or change a dashboard" procedure. A successful save is not a working
   dashboard: read it back, and `query_dashboard` must show its signals. Visual QA
   is a separate `render_dashboard` check and may report NOT RUN. Do not burst
   parallel dashboard reads; the skill's rate-limit section says how to back off.

## Core fleet console: adapt demo quality without synthetic data

The production fleet overview, rollouts, clusters and observability screens
are separate from the Insights builder and the Widget Lab reference artboards.
Promote the demos' hierarchy, measured spacing, chart anatomy and useful
interactions into maintained core owners, not into parallel fixtures.

The main console uses Tailwind/Blueprint and a light-only shell; Insights
uses independently scoped Gamma light/dark/compact tokens. Never blindly
copy demo CSS or synthetic observations into the core shell. Reuse existing
status-tone, data-state, navigation and auth components. Only add a sparkline
when a real, time-indexed signal exists. Avoid decorative percent bars.

GetSystemStatus returns whole-fleet totals/health/attention; its request
does not accept the current fleet URL filters. QueryApplications does apply
the URL scope. Label server status totals as whole-fleet, never as per-project
or filtered values; missing responses remain unavailable rather than zero.

For each main-console adaptation, test 1440px desktop and 390px mobile,
capture Playwright screenshots, verify overflow/reading density/selection,
and keep actual-data semantics independent from style. A successful unit
test or a sample screenshot cannot establish live deployment or demo parity.
The first production adaptation is core overview PR #193, which adds a
whole-fleet instrument strip and measured board-header styling.

## Constraints & Preferences

- OTel SDK with Prometheus exporter for metrics (not direct Prometheus client
  for new metrics). Existing metrics in `internal/metrics/metrics.go` use the
  Prometheus client directly; both are registered on controller-runtime's
  `metrics.Registry` and appear at `/metrics`.
- GitHub Actions builds and pushes to `ghcr.io/paprikacd/paprika` (GHA
  `GITHUB_TOKEN` has `packages: write`). Local iteration pushes go to
  `ttl.sh/paprika-amd64:<tag>` (anonymous, TTL) as fallback.
- CI's portable jobs move to a Cuttlefish self-hosted runner when the repo
  variable `CUTTLEFISH_RUNS_ON` is set (JSON, e.g. `["self-hosted","cuttlefish"]`);
  unset means `ubuntu-latest`. Fork PRs, fleet-scale, kind integration,
  publish and deploy always stay GitHub-hosted. Keep new portable-job steps
  runnable on macOS/arm64 (no `mapfile`, apt or hardcoded `linux_amd64`; no
  setup-* cache on self-hosted). See `docs/guides/cuttlefish-ci.md`.
- Images must be built for `linux/amd64` — VKE nodes are amd64 (x86_64), build
  host is Apple Silicon (arm64, QEMU emulated).
- Containers on the owner's Macs (Gamma-128GB, Gamma-64GB) run on Micropod
  only: docker context `micropod`, `unix://$HOME/.micropod/hvf/run/docker.sock`.
  Builds, pushes, smoke tests, compose and kind all use it. Never install,
  start or select OrbStack, Colima, Rancher Desktop or a Docker Desktop context
  (`desktop-linux`, `orbstack`), and never set `DOCKER_CONTEXT`/`DOCKER_HOST`
  to another engine. When a step fails on Micropod, stop and report the command
  and its exact error. See "Container engine: Micropod" under Build Image.
- Vultr has no ARM plans globally; ARM VKE not feasible.

## Safe Kubernetes Operations

- Confirm `kubectl config current-context` before every cluster mutation.
- Use the configured VKE context only for the VKE environment. Do not use
  `kind-deephost` for paprika work.
- Prefer `Taskfile.yml` tasks and `Makefile` targets over ad hoc commands so
  workflows are repeatable.
- Render Helm changes before applying them (`helm template`). CI runs helm
  v3.21.2 while local may be helm 4 — null/`hasKey`/`with` semantics differ
  between them, so `task chart:validate` must pass under CI's version before
  merging chart changes.
- After a write, inspect the resulting object and status; API writes can race
  or be retried by controllers.
- Never commit kubeconfigs, Cloudflare credentials, registry credentials,
  bearer tokens, or temporary rendered manifests containing secrets.
- Never use destructive Git commands to discard work from another contributor.
- Never solve a target ClusterRole escalation error by adding an unrelated
  cluster-admin binding. Extend the chart-managed manager role with the exact
  target permissions, render/lint the chart, upgrade Paprika, check
  `kubectl auth can-i`, and retry.

## Required Verification

For Go changes, run:

```sh
go build ./...
go test ./internal/engine ./internal/controller/pipelines -count=1
go vet ./internal/... ./cmd/...
```

For chart, CRD, or controller changes, also run:

```sh
helm lint charts/chart/
helm template paprika charts/chart/
go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.20.1 \
  crd:allowDangerousTypes=true paths=./api/... \
  output:crd:artifacts:config=config/crd/bases
# Then copy CRDs to the chart (wraps each with the crd.enable gate and the
# helm.sh/resource-policy: keep annotation — do NOT hand-copy bases, that
# drops the gate and breaks crd.enable=false installs):
task chart:crds
```

For deployed image changes, build an immutable tag, push it to the registry,
update only the intended Deployment, wait for rollout, and verify the live
endpoint:

```sh
# Fast iteration (Go-only, ~1s with cache):
make docker-build-fast IMG=ghcr.io/paprikacd/paprika:<tag>

# Full build (UI + Go, ~20 min):
make docker-build IMG=ghcr.io/paprikacd/paprika:<tag>
make docker-push IMG=ghcr.io/paprikacd/paprika:<tag>

# Deploy to controller-manager only:
kubectl -n paprika-e2e set image deployment/paprika-e2e-controller-manager \
  manager=ghcr.io/paprikacd/paprika@sha256:<digest>
kubectl -n paprika-e2e rollout status deployment/paprika-e2e-controller-manager --timeout=240s

# Verify:
kubectl get applications -n paprika-e2e
kubectl get application <app> -n <ns> -o json | jq '.status.outOfSync'
```

For production deploys (not iteration), use Helm so `helm rollback` works:

```sh
helm upgrade paprika-e2e charts/chart/ \
  --namespace paprika-e2e \
  --values deploy/test-values.yaml \
  --values deploy/omega-values.yaml \
  --set manager.image.repository=ghcr.io/paprikacd/paprika \
  --set manager.image.tag=<tag> \
  --wait --timeout 5m
```

## Architecture Invariants

- `Application`, `Release`, `Stage`, and `Template` CRs are the system of
  record. The Application controller watches the source, creates Releases,
  and evaluates health/drift. The Release controller applies manifests and
  manages promotion.
- The diff engine (`ScalableDiffEngine`) compares desired manifests against
  live resources using label selectors (`app.paprika.io/managed-by=paprika`,
  `app.paprika.io/name=<app>`). It uses apiVersion-qualified resource keys to
  distinguish same-kind resources across API groups (e.g. Knative Service vs
  core Service).
- GVR resolution uses a three-tier strategy: static `knownGVRs` fast path,
  discovery API with caching, pluralization fallback. The resolver is
  `CachedGVRResolver` in `internal/engine/gvr_resolver.go`.
- Release renders pin the resolved commit SHA into the template spec
  (`stampTemplateSourceIdentity`) for reproducibility. Never force-push over
  commits a release has pinned; upstream-unreachable SHAs permanently fail
  that release's renders ("the remote has no such commit").
- Git resolve has two backends (`internal/source`, `GitSource.backend`,
  `PAPRIKA_GIT_BACKEND=auto|cli|go-git`, chart `repoServer.git.backend`).
  `auto` uses the git CLI (`gitcli*.go`) when git >= 2.44 is installed (the
  cluster image built from `Dockerfile` ships the pinned 2.54 series; the
  release image `Dockerfile.goreleaser` deliberately ships none, see
  `hack/test-cli-release-contract.sh`) and go-git (`git.go`) otherwise. Only
  `http(s)://` repositories resolve: `source.ValidateGitRepoURL` is enforced
  by the Application, Template and Repository webhooks and again on every
  resolve, because a `file://` URL or local path would render another
  repository cached on the repo server (tests opt in with
  `allowLocalGitRepos`).
  - CLI: one bare blobless partial clone per repository and credential at
    `<workdir>/git-cache/mirrors/<key>.git`. A branch/tag/default resolves
    with `ls-remote` (protocol v2, one round trip, shared by concurrent
    requests; `fetchTtl` bounds how old an answer may be, and 0, as a sync
    trigger sends, reuses no answer from before the request); the commit is
    fetched by SHA at
    depth 1 with `--filter=blob:none` (commit + trees, about 1 MB for
    brandbrain's 22,795-file tip), then only the blobs under `path` that the
    mirror lacks, in one `fetch --stdin`. Checkouts are immutable and
    content-addressed (`git-cache/checkouts/<key>/<tree>-<pathhash>/<path>`,
    complete once a `.done` marker holds the dir hash), so nothing a render
    is reading is rewritten; a resolve leases its checkout until the caller
    calls `ResolveResult.Release()` (the engine does after loading the chart
    or building the kustomization), and eviction skips leased checkouts.
    Every fetched object is fsck-checked; checkouts refuse symlinks that
    resolve outside the source path and entries beneath a symlink, in both
    backends. A server that refuses objects by ID (protocol v0 without
    `allowAnySHA1InWant`) gets the ref, or for a pinned SHA every branch,
    refetched unfiltered. Fetches of one commit and checkouts of one tree
    are single-flight and run detached from the request (bounded by
    `PAPRIKA_GIT_FETCH_TIMEOUT`, default 10m; the git process group is
    killed at it, and its orphans are reaped in-process because `/manager`
    is PID 1 with no init); writes to one mirror are serialized and hold one of
    `PAPRIKA_GIT_MAX_CONCURRENT_FETCHES` (default 4) process-wide slots, so
    a slow repository never blocks another. `PAPRIKA_GIT_CACHE_MAX_BYTES`
    bounds the cache with LRU eviction (entries used within
    `PAPRIKA_GIT_CACHE_MIN_AGE` are kept). A mirror that cannot be read is
    removed and rebuilt once (`localGitError`). Credentials reach git only
    through an env-backed credential helper scoped to the repository host.
    `shallow` and `fetchAllRefs` do not apply; `depth` > 1 does.
  - go-git (fallback, distroless images, SSH URLs): a depth-1 mirror in
    `git-mirrors/` that downloads every blob of the fetched tree (8.9 GB and
    13 minutes for brandbrain's tip, 2026-10-29) and, cold, a pinned SHA's
    whole history. Only the first clone is shallow: fetches into an existing
    mirror run at depth 0 (`incrementalDepth`), and what that leaves out is
    re-fetched at depth 1 by `repairDanglingRefs` and `refetchTip`; a pinned
    commit below the boundary goes through `fetchPinnedCommit`.
    `checkoutTree` materializes the `path` subtree into `git-clones/` in
    place. `fetchTtl` uses a `.lastfetch` clock. Corruption during object
    reads triggers the protected rebuild (`isRecoverableGitCacheError`).
  - Rollout: go-git now checks out executable files, so a deploy of this code
    changes the source hash once for apps with a 100755 file in their path.
    Take that on `repoServer.git.backend: go-git` first (omega pins it in
    `deploy/omega-values.yaml`), then flip to `auto` in a separate upgrade:
    the CLI's hashes match go-git's.
  - Metrics: `paprika_git_fetch_duration_seconds{op,result}`,
    `paprika_git_fetch_received_bytes_total{op}`,
    `paprika_git_fetch_inflight`, `paprika_git_fetch_waiting`,
    `paprika_git_cache_lookups_total{layer,result}`,
    `paprika_git_cache_size_bytes{dir}`, `paprika_git_cache_evictions_total{kind}`.
- All Kubernetes clients share `negotiateProtobuf` (cmd/protobuf.go), which
  composes `kube.WithProtobufResponses` + `kube.WithRetryTransport`: GET/
  HEAD/OPTIONS retry up to 3 attempts on connection resets / mid-response
  EOF (VKE HTTP/2 stream kills on large LISTs). Mutations are never
  retried — a post-commit reset would double-apply.
- Prune is opt-in via `SyncOptions.Prune` (default false). When enabled,
  `pruneStaleResources` deletes live resources that are paprika-labelled,
  ownerless, and not in the desired manifest set. Resources annotated
  `paprika.io/prune: "false"` are never pruned. Only namespaced resources are
  pruned by default; ClusterRole and ClusterRoleBinding are eligible via
  `SyncOptions.PruneClusterScopedKinds`.
- The release controller sets `app.paprika.io/release` on every applied
  resource so `cleanupManagedResources` can find them on release deletion.
- Phase conditions (`Pending`…`RolledBack`) are mutually exclusive:
  `setApplicationPhase` and the status-patch path retire every other phase
  condition to False, even when the phase itself does not change (apps parked
  in `holdExhaustedRelease` still converge). `ReleaseRetriesExhausted` is a
  latch, not a phase — it clears when a new release flow starts and on the
  transition into Healthy, but NOT on every write while Healthy (a
  Healthy-phase app can hold an exhausted release).
- Resource health is assessed from the live objects the diff engine already
  fetched (`DiffResult.Live` → `health.AssessObject`), not a second pass
  through the API. Unsupported kinds are assessed generically — conditions,
  replica counters, `status.phase` — and existence-only kinds (ServiceAccount,
  RBAC, PDB, …) are Healthy when present instead of Unknown.
- A stage with no `cluster` ref resolves to the registered `mode: in-cluster`
  Cluster CR (the chart installs `<release>-in-cluster` by default). The
  cluster controller fills `status.inventory` (nodes/pods/namespaces/
  topology) on each health check and detects the cloud provider from node
  providerID prefixes. `spec.provider` selects API enrichment (vultr, gke,
  eks, aks); credentials come from `credentialsSecretRef` or ambient
  identity (IRSA / GKE WI / Azure WI). Provider failures set
  `status.provider.state` — they never change the cluster's phase, and
  sanitized reasons never carry credential or endpoint detail.
- Credential documents accepted by `spec.provider.credentialsSecretRef`:
  vultr = raw API key; eks = JSON access keys or ambient SDK chain; gke =
  Google credential JSON restricted to service_account/external_account/
  impersonated_service_account (the type is checked before loading, per the
  x/oauth2 deprecation guidance); aks = service-principal JSON or
  federated-token-file WI.

## Releases & Versioning

- Releases are tag-driven: `git tag vX.Y.Z && git push --tags` runs
  `.github/workflows/release.yml` (preflight guard → GoReleaser artifacts →
  OCI chart publish). Never hand-push a chart/image under a release version.
- Build identity stamps via `-X .../internal/version.{Version,Commit,Date}`.
  Visible via `paprika version` (client+server), `manager --version`,
  `paprika status` SERVER line, `GetSystemStatus.server_*`,
  `paprika_build_info{...}` metric, and MCP `serverInfo.version`.
- CI master images stamp `0.0.0-dev+sha.<sha>`; `make docker-build*` stamps
  `git describe` automatically.

## Current State

- All 14 apps in `paprika-e2e` are Healthy with outOfSync=0.
- DeepHost is Healthy with outOfSync=0, all resources Synced.
- The controller-manager runs an immutable GHCR digest.
- Metrics live at `:8443/metrics` (HTTP, `--metrics-secure=false`).
- Post-deployment control-plane health is `paprika health --fail-on-degraded`
  (MCP `get_system_health`, RPC `GetSystemHealth`). It combines
  controller-manager readiness/restarts, application state, reconcile lag
  (`generation` vs `observedGeneration`), exhausted release retries, active
  non-terminal releases older than 30m (`AwaitingApproval` excluded), and
  fleet-index readiness. The raw series are
  `paprika_controller_last_reconcile_timestamp_seconds`,
  `paprika_application_last_reconcile_timestamp_seconds`,
  `paprika_application_reconcile_lag`, `paprika_applications_stale`,
  `paprika_applications_release_retries_exhausted`, `paprika_releases_stuck`,
  and `paprika_fleet_index_degraded`.
- api-server e2e resources are pinned to 100m/192Mi via
  `deploy/test-values.yaml` (chart defaults are 1000m/256Mi) — the 0.1-core
  cap makes bcrypt basic auth ~1s/request and amplifies GC pressure, so
  latency measurements there are worst-case, not representative of defaults.
- The :3000 listener bounds concurrent connections via `--api-max-conns`
  (default 128, kernel accept-queue backpressure) — an unbounded flood of
  ~300 conns OOM-killed the 96Mi pod before this existed. `IdleTimeout`
  (90s) is set so idle keep-alives can't exhaust the cap.
- `/mcp` and embedded UI responses are gzip-compressed when the client
  sends Accept-Encoding: gzip — a 20KB fleet_map result is ~2KB on the
  wire (the structuredContent/text duplication compresses away).
- The observability gateway is a new split-mode component
  (`--mode=observability-gateway`, chart `observabilityGateway.enabled`)
  serving a second MCP surface at `https://<host>/observe/mcp` for
  querying logs/metrics/traces through `ObservabilityProvider` CRs
  (group `observability.paprika.io`). Eleven connectors: prometheus, loki,
  tempo, otlp; GCP cloudlogging/cloudmonitoring/cloudtrace (x/oauth2
  service_account/external_account/impersonated JSON or ambient WI —
  `gcpcommon`, hand-rolled REST); AWS cloudwatch-logs/cloudwatch-metrics/
  xray/cloudtrail (SDK v2, snake_case key JSON matching the EKS provider or
  ambient IRSA chain — `awscommon`). Cloud credentials follow the cluster
  provider document conventions exactly; empty query on a cloud connector
  is its health probe. A catalog (`internal/observabilitygateway/catalog`)
  describes all 11 types — config fields, credential kinds, onboarding
  steps with IAM/gcloud snippets — and drives the console's provider
  library board + setup wizard (`/dashboard/observability/`), the
  `ListObservabilityProviderTypes`/`GetObservabilityProviderType`/
  `ValidateObservabilityProvider`/`CreateObservabilityProvider` RPCs
  (catalog/validate proxied to the gateway with minted
  paprika-observability tokens; create makes the `<name>-credentials`
  Secret + CR, authorized `write` on `observabilityproviders`, webhook
  rejection cleans the secret up), and the MCP tools `list_provider_types`/
  `describe_provider_type`/`validate_provider`. It mints/verifies the
  `paprika-observability` audience
  (distinct from `paprika-api` and `paprika-mcp`) and grants
  `paprika:observe`, plus explicit `paprika:insights:write` consent when
  Insights is configured. Authoring reuses the UI's authenticated Insights
  proxy and exact document ETags; it grants no provider or fleet writes.
  Existing read-only grants stay read-only. The shared `mcp.Server` uses
  RoutePrefix/ProtocolPath/Audience/SupportedScopes so both surfaces run
  from one implementation. Admission validation (webhook
  `rejectInlineCredentials` + per-connector `ValidateConfig`) lives in
  `internal/webhook/observability/v1alpha1`, wired with an injected
  validator closure over `observabilitygateway.New` in
  `cmd/main_controllers.go`. The provider-discovery controller
  (`internal/controller/observe`) materializes Services annotated
  `observability.paprika.io/discover: "true"` as ObservabilityProvider
  CRs (type inferred from the Service name, port from well-known port
  names, ownerRef cascade cleanup; dropping the
  `observability.paprika.io/discovered` label hands ownership to the
  operator). Connector config accepts `headers` (≤16, e.g. Loki/Mimir
  `X-Scope-OrgID`), `insecureSkipTLS` (self-signed in-cluster only), and
  prometheus-only `step`. The console manages providers over two new
  PaprikaService RPCs — `ListObservabilityProviders` and
  `GetObservabilityUsage` (proxied to the gateway's authenticated
  `/observe/api/usage` tracker; `NOT_CONFIGURED` when the gateway is
  disabled) — rendered on `/dashboard/observability/`. A status prober in the
  gateway re-runs the catalog's per-type health probe on
  `--obs-provider-probe-interval` (default 5m, 0 disables) and writes the
  reachability verdict (`status.state`, fixed-sentence `status.reason`,
  `observedGeneration`, `Ready` condition) onto every provider CR, so
  `kubectl get observabilityproviders` and the console provider board show
  backend health without anyone running a query. The gateway reads only
  credential Secrets labelled `observability.paprika.io/credentials=true`
  (`CreateObservabilityProvider` labels its own), resolves a cross-namespace
  `credentialsSecretRef` only for an authorized caller (never in the prober),
  sends ambient GCP identity only to `https` `*.googleapis.com` with TLS
  verification on, and pins federated GCP credential URLs to googleapis.com —
  a provider writer picks both the Secret and the endpoint, so none of these
  may be relaxed. See `docs/guides/observability-gateway.md`.
- `/mcp` is ENABLED on VKE at https://paprika.benebsworth.com/mcp (RFC
  8414/9728 discovery + OAuth 2.1/PKCE). Real connectors (Claude, Codex)
  self-register via POST /mcp/register (RFC 7591 DCR, `paprika-<rand>` ids
  bound to their own redirect URIs — loopback http(s) or https only).
  Static `mcp.oauth.clientId`/`redirectUris` remain for first-party
  clients (perf:token uses http://localhost:8791/callback).
- `plugins/paprika/` is the claude/codex connector plugin (manifests +
  .mcp.json + skill + README). Brand assets live in `assets/brand/`
  (capsicum mark + wordmark + lockups), served in the UI from
  `/brand/paprika-mark.png`, `src/app/icon.png`, `src/app/favicon.ico`.
- `/mcp` requests are rate-limited per authenticated subject (50 rps,
  burst 100) and bodies are capped at 1 MiB — perf:load drives one token,
  so keep the loadgen under ~50 calls/s per token or spread load across
  tokens when measuring saturation.
- Per-tool MCP metrics exist: `paprika.mcp.tool.calls`,
  `paprika.mcp.tool.duration`, `paprika.mcp.tool.response_bytes` with
  tool+outcome attributes.
- MCP read tools over port-forward: ~180ms/call sequential, ~14.8 calls/s
  aggregate under 3 concurrent workers (post authz-informer optimization).
- Profiling baseline (MCP read load, api-server, kind): segmentio
  `json.(*Decoder).readValue` = ~85% cumulative allocs inside the MCP SDK's
  servePOST/DecodeMessage (~180KB per call — upstream transport, can't fix
  in-tree); paprika-controlled hotspots are `fleet.Snapshot` queries,
  `mcp.toolResult` duplication, `auth.verifySelfSigned`. At ~50 calls/s on
  one token the per-subject limiter returns ~20% 429s — that's intended.
- `source.fetchTtl` (e.g. "45s") on git Applications bounds warm-mirror
  remote fetches — apps sharing one repo+secret collapse to ~1 fetch per
  TTL window (measured: greenveil 5-pack ~0.7 fetches/min vs ~5/min).


## Key Metrics

- `paprika_out_of_sync{app, namespace}` — current out-of-sync resource count
  (gauge). Alert on > 0 for > 5 minutes.
- `paprika_prunable{app, namespace}` — current prunable resource count
  (gauge). Alert on > 0 for > 10 minutes.
- `paprika_prune_total{app, namespace, kind}` — resources pruned per apply
  (counter). Alert on unexpected spikes.
- `paprika_application_phase_total{application, namespace, phase}` — phase
  transitions (counter).
- `paprika_reconcile_total{controller, result}` — reconciliation count.
- `paprika_application_reconcile_lag{application, namespace}` /
  `paprika_applications_stale` — spec generations behind the controller's
  observed generation.
- `paprika_controller_last_reconcile_timestamp_seconds{controller, result}` /
  `paprika_application_last_reconcile_timestamp_seconds{application, namespace}`
  — last reconcile attempt, for detecting a wedged controller.
- `paprika_applications_release_retries_exhausted`, `paprika_releases_stuck`,
  `paprika_fleet_index_degraded` — control-plane health signals.

## Commands

### Build & Test

```sh
go build ./...
go test ./internal/engine ./internal/controller/pipelines -count=1
go test ./... -count=1
go vet ./internal/... ./cmd/...
helm lint charts/chart/
```

### Build Image

```sh
# Fast iteration (Go-only, ~1s with cache):
make docker-build-fast IMG=ghcr.io/paprikacd/paprika:<tag>

# Full build (UI + Go):
make docker-build IMG=ghcr.io/paprikacd/paprika:<tag>
make docker-push IMG=ghcr.io/paprikacd/paprika:<tag>

# ttl.sh fallback:
docker build --platform linux/amd64 -t ttl.sh/paprika-amd64:<tag> . && \
  docker push ttl.sh/paprika-amd64:<tag>
```

`make docker-build-fast` targets VKE (`--platform linux/amd64`, and its
buildx `--push` needs a registry) — for the local kind perf/e2e clusters
build native instead, exactly as `task perf:up` does:
`docker build -f Dockerfile.fast -t <img> . && kind load docker-image <img> --name <cluster>`.
A wrong-arch image fails on the pod with
`CreateContainerError: no match for platform in manifest`.

#### Container engine: Micropod

On the owner's Macs every step above runs on the Micropod engine (Micropod
0.14.6). Check it first: `docker context show` prints `micropod`, and
`micropod machine status` says `machine: running`. The engine is shared with
running CI jobs, so run one heavy build or pull at a time, remove only what
you created, never `docker system prune`, and never restart the engine or
change its policy.

```sh
# The release image, as `task deploy` builds it (linux/amd64):
docker buildx build --platform linux/amd64 --push \
  --tag ghcr.io/paprikacd/paprika:<tag> --metadata-file build.json .
jq -r '."containerimage.digest"' build.json
# Login (what hack/deploy/vke.sh does, in a private DOCKER_CONFIG):
gh auth token | docker login ghcr.io -u "$(gh api user -q .login)" --password-stdin
# The release workflow's smoke test:
docker buildx imagetools inspect ghcr.io/paprikacd/paprika:<tag>
docker pull --platform linux/amd64 ghcr.io/paprikacd/paprika:<tag>
docker run --rm --platform linux/amd64 --entrypoint /manager ghcr.io/paprikacd/paprika:<tag> --version
```

- kind needs privileged containers. Micropod allows them only when the Mac's
  owner sets `micropod machine cache policy --privileged host`. That is off on
  the shared CI rigs, where `kind create cluster` fails with
  `--privileged is not available on a shared engine`. Do not change the policy
  and do not run kind on another engine: skip the kind job as
  docs/guides/local-ci.md describes, and say so. IPv6 is not needed: kind
  creates its network IPv4-only on Micropod.
- `docker save --platform` needs Docker API 1.48 and Micropod serves 1.47
  (`"--platform" requires API version 1.48`). For a kind node on an arm64 Mac,
  use `kind load docker-image`, or a plain `docker save` (it saves the arm64
  platform).
- A `registry:2` on `localhost:<port>` is not reachable from the engine
  (push, pull, login and `buildx --push` are refused). Push to ghcr.io (or
  ttl.sh), or `--load` and `kind load`.
- Bind mounts work only under `$HOME`, not `/tmp`, `$TMPDIR` or `/Volumes`.

### Deploy

```sh
# Iteration (controller-manager only):
kubectl -n paprika-e2e set image deployment/paprika-e2e-controller-manager \
  manager=ghcr.io/paprikacd/paprika@sha256:<digest>
kubectl -n paprika-e2e rollout status deployment/paprika-e2e-controller-manager --timeout=240s

# Production (all components, Helm-managed):
source .env && helm upgrade paprika-e2e charts/chart/ \
  --namespace paprika-e2e \
  --values deploy/test-values.yaml \
  --values deploy/omega-values.yaml \
  --set "auth.oidc.clientID=$PAPRIKA_OIDC_CLIENT_ID" \
  --wait --timeout 5m
```

(`auth.oidc.clientSecret` is rejected by the chart — the OIDC
client secret comes from the `paprika-oidc` Kubernetes Secret via
`auth.oidc.existingSecretName/existingSecretKey`; `clientID` is
committed in `deploy/test-values.yaml`.)

### Omega cluster (VKE, terraform/omega.kubeconfig)

The `omega` VKE cluster (`terraform/`, admin kubeconfig at
`terraform/omega.kubeconfig`, always pass `--kubeconfig` — the default
context is a GKE cluster) runs the shared paprika-e2e deployment plus the
promotion/demo workloads. Its helm release may be AHEAD of the local
checkout (chart `0.3.6+<sha>` from master vs the local WIP base) — check
`helm history paprika-e2e -n paprika-e2e` before upgrading; never helm
upgrade omega from a stale tree, it would prune chart-managed resources
added on master and downgrade component images.

**Observability gateway (standalone add-on, 2026-10-13; auth-flow hardening
2026-10-14; schema-exploration tools 2026-10-15):** deployed on omega
independent of the helm release while the gateway feature branch is
uncommitted — CRD
`observabilityproviders.observability.paprika.io`,
Deployment/Service/HTTPRoute `paprika-e2e-observability-gateway` (image
`ghcr.io/paprikacd/paprika:dev-obs-20261015c-a7210a3`; the webhook-receiver
runs the same image so admission knows the vultr-monitoring type), one extra
rule on
ClusterRole `paprika-e2e-manager-role` (full verbs on
`observabilityproviders`). Serves https://paprika.benebsworth.com/observe/mcp.
Test fixtures live in ns `observability` (`mock-0`); three real backends are
registered by autodiscovery (Service annotation
`observability.paprika.io/discover: "true"`): cuttlefish prometheus, deephost
prometheus, telesis tempo. A full user-driven OAuth 2.1 flow (DCR → Google
consent → loopback callback → token → live query) was verified 2026-10-14 and
works end to end. The exploration tools (`list_metric_names`,
`list_label_names`, `list_label_values`, `get_metric_metadata`,
`list_trace_services`) are backed by connector.Explorer, an optional
per-provider capability — prometheus, loki, tempo, mock plus the cloud
connectors (cloudwatch-metrics/logs, xray, cloudtrail, gcp
cloudmonitoring/cloudlogging) each map the generic kinds onto their own
native discovery APIs; gcp-cloudtrace and otlp honestly answer
StateNotAvailable. Verified live against the prometheus/tempo backends
2026-10-15; the cloud explorers are unit-tested against mocked SDK responses
(no live GCP/AWS telemetry account on omega). The `vultr-monitoring`
connector (type added to the CRD enum + webhook image) reads the Vultr v2
bandwidth APIs — account_bandwidth, and per-instance daily in/out bytes
fanned out across the fleet — with a raw Vultr API key credential; a live
provider `observability/vultr-bandwidth` (creds from `paprika-e2e/vultr-creds`)
was verified against the real API 2026-10-15 (7 node series, 0 partial).

Provider discovery runs IN the gateway pod (gateway mode hosts a
controller-runtime manager for `ProviderDiscoveryReconciler`, leader
election off — single replica; enable it before scaling the gateway
horizontally). The pipeline manager also registers the reconciler, so
once the feature lands on master both run it; the reconciler converges on
AlreadyExists (error → requeue → converge), so dual-running is safe.

**Browser-flow fixes baked into the image (found by live-driving the
flow):** the pre-consent pending record TTL is 10 minutes (5 lost anyone
whose OIDC login took longer); the embedded consent page authenticates
with the `paprika_id_token` localStorage bearer (console session is
token-based, no cookie) and redirects to `/login/` with `paprika_return_to`
on 401 instead of rendering "invalid or expired"; and the approve POST's
response key is camelCase `redirectTo` (guarded by a contract assertion in
`consent_test.go`). DCR clients live in pod memory — re-register after a
gateway restart. Cloudflare 1010-blocks python-urllib's user-agent: use
curl for scripted calls against the public URL.

**Token secret:** on omega, the manager, api-server and gateway read
`PAPRIKA_AUTH_TOKEN_SECRET` from the `paprika-auth-token` Secret (key
`token-secret`), which deploy-vke.yml creates from `VKE_AUTH_TOKEN_SECRET`.
`deploy/omega-values.yaml` replaces test-values' committed dev secret with
that reference, so an omega upgrade without it signs tokens anyone can mint.
The chart reads no `auth.tokenSecret` value.

**Auth posture (2026-10-13):** basic auth is DISABLED on omega — the only
interactive login is OIDC (Google) and the only machine path is OAuth 2.1
tokens. `deploy/omega-values.yaml` layers `auth.basic.enabled: false` over
test-values; the live api-server and gateway Deployments were patched to drop
the `--auth-basic-*` flags directly (drift until the next upgrade — always
pass `-f deploy/omega-values.yaml` on omega upgrades; deploy-vke.yml CI does).
Basic auth survives ONLY as the kind e2e suite's interactive stand-in user
(admin/admin123 against a localhost cluster) when a spec exercises the OAuth
consent flow (test/e2e mcp/observability specs). Every functional and perf
test uses HMAC-minted tokens (`auth.IssueTokenWithOptions`,
e.g. `hack/obsloadgen`'s per-client minting) — never basic auth.

**Helm adoption (fixed 2026-10-13):** the standalone CRD, Deployment,
Service and HTTPRoute carry `meta.helm.sh/release-name/release-namespace`
annotations (and the chart's `managed-by: Helm` label), so when the
feature lands on master the next `helm upgrade` imports them instead of
failing with existing-resource conflict — no delete-first dance. The
manager-role rule converges to chart-managed automatically.

### Multi-Cluster Fleet Rig (kind)

```sh
task fleet:up       # mgmt + two direct remotes + one satellite (builds/loads the image)
task fleet:status   # registrations, link state, applications, rollouts, bundle store
task fleet:seed     # dispatch a sample bundle through the satellite link
task fleet:down     # delete only the fleet-* clusters; perf/e2e are untouched
```

The rig is `hack/fleet-rig.sh`: management cluster in monolith mode, `fleet-eu`
/`fleet-us` registered `direct` over the shared kind network, and an `agent`
registration served by a satellite in the management cluster using hostNetwork
+ a NodePort on the public API listener (loopback is the one cleartext link
endpoint). Test-only choices: the satellite ServiceAccount is cluster-admin
(it applies arbitrary bundles) and the internal dispatch listener runs with a
fixed token so `fleet:seed` can exercise the split-mode route.

### Local E2E & Perf (kind)

```sh
# Standard e2e suite (creates kind paprika-test-e2e, installs cert-manager
# + metrics-server, deploys operator + api-server + MCP api release):
make test-e2e

# Fast re-run against an existing cluster/image:
E2E_SKIP_IMAGE_BUILD=true E2E_SKIP_IMAGE_LOAD=true \
  go test -tags=e2e ./test/e2e/ -v -ginkgo.v -timeout=30m

# Local perf/profiling stack (kind paprika-perf: full split chart,
# MCP + basic auth admin/admin123, pprof on 127.0.0.1:6060, metrics-server).
# All knobs are env/CLI vars (PERF_CLUSTER, PERF_PORT, PERF_IMG, ... —
# see the perf:* section of Taskfile.yml):
task perf:up        # build image (native arch), kind load, helm install
task perf:token     # mint MCP OAuth token -> /tmp/paprika-perf-token
task perf:load SECS=120   # MCP read-tool loadgen for 120s
task perf:profile SECS=30 COMPONENT=api  # pprof CPU/heap/allocs -> /tmp/paprika-perf
task perf:metrics   # snapshot paprika_* metrics -> /tmp/paprika-perf
task perf:status    # fleet_status + list_clusters via MCP
task perf:down      # delete the cluster

# Observability-gateway perf (mock backends, multi-client):
task perf:obs-seed COUNT=50     # seed varied mock providers (idempotent)
task perf:obs-load SECS=60 CLIENTS=32 RPS=5
task perf:obs-profile SECS=30   # combined load + pprof -> /tmp/paprika-perf
task perf:obs-metrics           # gateway /metrics + kubectl top
# obsloadgen (hack/obsloadgen) mints one paprika-observability token per
# client with a distinct subject, so the per-subject limiter binds each
# client independently and aggregate load scales with CLIENTS.
```

Gateway perf baseline (kind paprika-perf, mock providers, 32 clients ×
5 rps): **~125 calls/s, p50 ~30ms, p99 ~310ms** after the 2026-10-13
tuning; was 57/s p50 413ms before. The fixes: the gateway's k8s client now
runs 200 QPS/400 burst (`clusterconfig.WithRateLimits` — every query fans
into a provider-CR read, and the controller's 50-QPS ceiling throttled the
gateway below serving capacity); the gateway's MCP gzip runs at level 3
(`mcp.ServerConfig.GzipLevel`) since query results are large repetitive
JSON; query tool results use `mcp.PreviewToolResult` — full payload in
structuredContent, text fallback capped at 16 KiB (was carried twice).
Remaining allocs: segmentio request decode (upstream MCP SDK, ~30%),
JSON string escaping + flate (inherent), mock payload generation.

E2E coverage notes: `test/e2e/cluster_test.go` covers Cluster registration
(in-cluster health, inventory, no-provider honesty, bad-kubeconfig
Unhealthy), `test/e2e/rollout_test.go` covers Rollout strategies (rolling,
canary steps, template-change rollout, webhook rejection, rollout metrics),
`test/e2e/mcp_test.go` covers the MCP OAuth 2.1 + PKCE flow end-to-end
(discovery, consent, token, tools/list, tools/call, 401 rejection).
metrics-server is installed by `setup-test-e2e` and the suite itself;
skip with `E2E_SKIP_METRICS_SERVER=true`.

### Debug

```sh
# pprof: enable with --pprof-bind-address=127.0.0.1:6060 in the component's
# args (flag exists on every mode; deploy/test-values.yaml sets it for the
# manager and api-server). Loopback only: reach it through port-forward, since
# no Service/Ingress routes to 6060.
kubectl -n paprika-e2e port-forward deployment/paprika-e2e-api-server 16060:6060 &
mkdir -p /tmp/paprika-perf/vke
curl -sf http://localhost:16060/debug/pprof/heap -o /tmp/paprika-perf/vke/heap.pprof
curl -sf 'http://localhost:16060/debug/pprof/profile?seconds=30' -o /tmp/paprika-perf/vke/cpu.pprof
go tool pprof -top /tmp/paprika-perf/vke/cpu.pprof

# Load gen (needs an MCP bearer token): POST tools/call to /mcp in a loop —
# see the perf:load task in Taskfile.yml for the exact request shape.
kubectl -n paprika-e2e port-forward deployment/paprika-e2e-api-server 13000:3000 &

# Caveat: kubectl port-forward adds hundreds of ms per connection and can
# degrade to >1s/conn when the VKE control plane is slow — it dominates
# per-call latency numbers, masking real server-side cost (~50-100ms/call
# measured pod-locally via `kubectl exec ... wget localhost:3000/mcp`).
# For latency comparisons, drive load inside the pod or reuse one HTTP
# connection; use port-forward only for pprof/profile capture.

# Controller logs:
kubectl -n paprika-e2e logs deployment/paprika-e2e-controller-manager --since=10m

# Application status:
kubectl get application <app> -n <ns> -o json | jq '{
  phase: .status.phase,
  health: .status.health,
  oos: .status.outOfSync,
  notSynced: [.status.resources[] | select(.status!="Synced")]
}'

# Prunable resources preview:
kubectl get application <app> -n <ns> -o json | jq '.status.prunableResources'

# Metrics (HTTP, not HTTPS):
kubectl -n paprika-e2e port-forward svc/paprika-e2e-controller-manager-metrics-service 8443:8443 &
curl -s http://localhost:8443/metrics | grep paprika_

# Manual sync (force release retry):
kubectl -n <ns> annotate application <app> \
  paprika.io/sync="$(date +%s)" paprika.io/manual-sync="$(date +%s)" --overwrite
```

### CRD Management

```sh
# Regenerate CRDs after API type changes:
go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.20.1 \
  crd:allowDangerousTypes=true paths=./api/... \
  output:crd:artifacts:config=config/crd/bases

# Copy to chart templates (handles all groups, adds the crd.enable gate +
# keep annotation):
task chart:crds

# Apply to cluster:
kubectl apply -f config/crd/bases/pipelines.paprika.io_applications.yaml
kubectl apply -f config/crd/bases/pipelines.paprika.io_releases.yaml
```

## Relevant Files

- `internal/engine/scalable_diff.go`: ScalableDiffEngine — label-selector
  diff computation, apiVersion-qualified resource keys, generated-child
  exclusion.
- `internal/engine/diff.go`: DiffEngine (basic), resourceEqual, specContains,
  mapContains — null-as-absent handling, Kubernetes default omission.
- `internal/engine/gvr_resolver.go`: CachedGVRResolver — discovery API with
  caching, knownGVRs fast path, pluralization fallback.
- `internal/controller/pipelines/release_controller.go`: applyManifests,
  applyAllDocuments, applyDocument, pruneStaleResources, setPaprikaLabels,
  cleanupManagedResources, gvrFromKind.
- `internal/controller/pipelines/application_controller.go`: evaluateDiff,
  setApplicationPhase, handleActiveRelease, buildRelease.
- `internal/metrics/metrics.go`: All Prometheus collectors (direct client).
- `internal/metrics/otel.go`: All OTel instruments (counters, histograms,
  observable gauges).
- `api/pipelines/v1alpha1/application_types.go`: SyncOptions (Prune,
  PruneClusterScopedKinds, PrunePropagationPolicy, Replace, Force,
  ApplyOutOfSyncOnly, HookTimeoutSeconds).
- `Dockerfile.fast`: Go-only build with cache mounts (~1s with cache).
- `Dockerfile`: Full build (UI + Go, ~20 min).
- `docs/guides/deephost.md`: DeepHost integration and E2E flow.
- `docs/guides/operations.md`: Build, deploy, and debug operations.
- `docs/guides/drift-and-prune.md`: Drift detection and pruning guide.
- `docs/guides/metrics.md`: Metrics and alerting guide.
- `docs/guides/observability-gateway.md`: Observability gateway (MCP
  surface at /observe/mcp, ObservabilityProvider CRD, connectors).

## Progress

### Done

- **Cloud observability connectors + provider library**: GCP
  (cloudlogging/cloudmonitoring/cloudtrace via x/oauth2 service-account /
  external-account / impersonated JSON or ambient WI, hand-rolled REST) and
  AWS (cloudwatch-logs/cloudwatch-metrics/xray/cloudtrail via SDK v2,
  snake_case key JSON or ambient chain) join the four OSS connectors, all
  behind the same Connector contract and CRD enum. A catalog package
  describes all 11 types (fields, credential kinds, onboarding steps with
  IAM/gcloud snippets) and drives the console provider-library board + setup
  wizard, four new PaprikaService RPCs (list/get types, validate, create —
  create makes Secret+CR with `write` authz, webhook rejection cleans up),
  three new MCP tools, and the gateway's authenticated catalog/validate
  endpoints. Missing ambient GCP identity reports NotConfigured (never a
  phantom Forbidden — the backend was never contacted). E2E in kind covers
  the full onboard→query flow against LocalStack (logs/metrics) and JWT-
  issuing fakes (GCP REST, AWS xray/cloudtrail), plus the negative matrix.
- **Null-drift false positives**: declared JSON `null` values (e.g. `env
  value: null`) were flagged as drift forever because server-side apply drops
  the key. Fixed: null = "field absent" in mapContains.
- **API group key collision**: `resourceKey` used bare Kind/ns/name, collapsing
  Knative Service and core Service onto each other. Fixed: apiVersion-qualified
  keys. Also fixed `gvrForObject` to respect the manifest's API group.
- **Generated-child prune exclusion**: Knative Route's ExternalName Service
  (with copied paprika labels) was classified as Pruned. Fixed: skip live
  resources owned by kinds absent from the desired set.
- **Prune-after-apply**: `pruneStaleResources` runs after successful apply,
  deleting ownerless paprika-labelled resources not in the desired set. Opt-in
  via `SyncOptions.Prune`. Prune protection via `paprika.io/prune: "false"`
  annotation.
- **Cluster-scoped prune**: ClusterRole and ClusterRoleBinding eligible by
  default; Namespaces and CRDs never pruned. Override via
  `SyncOptions.PruneClusterScopedKinds`.
- **Stale-condition cleanup**: failure conditions cleared on Healthy transition.
- **Discovery-based GVR resolution**: `CachedGVRResolver` replaces hand-maintained
  knownGVRs with discovery API + caching + pluralization fallback.
- **Release label on applied resources**: `app.paprika.io/release` set on every
  applied resource for cleanupManagedResources.
- **Drift alerting gauges**: `paprika_out_of_sync` and `paprika_prunable`
  gauges updated on every diff evaluation.
- **Prune preview**: `status.prunableResources` lists what would be pruned.
- **Prune metric**: `paprika_prune_total{app, namespace, kind}` counter.
- **Dockerfile.fast**: Go-only build with cache mounts (~1s with cache vs 20+
  min for full Dockerfile).
- **WIP committed**: cluster-scoped resources, TargetNamespace, ValuesFile,
  status sorting, RBAC, and documentation were committed as a coherent feature
  set.
- **ServiceMonitor RBAC in manager role**: managed apps can render
  `ServiceMonitor`s (flaggr-api does); the manager ClusterRole lacked
  `monitoring.coreos.com` verbs, which made every release apply fail with
  RBAC errors and wedge apps at `ReleaseRetriesExhausted`. Granted the full
  verb set in `charts/chart/templates/rbac/manager-role.yaml` (replaces a
  hand-created `paprika-e2e-servicemonitor-manager` ClusterRole/Binding that
  has been deleted — do not recreate).
- **Revision-only source drift no longer churns releases**: git source hashes
  are `<commit>:<dirHash>`; `checkSourceChanged` now compares only the content
  segment and pins `SourceHash`/`SourceRevision` to the commit that introduced
  the current content. Previously every unrelated repo commit superseded the
  active release and restarted canaries from step 0 (flaggr-api docs push →
  full ~100min restart). OCI/S3 were already content-only.
- **Flaggr evaluator cutover dogfooded**: flaggr-api rollout is driven by
  native Release canary — Application declares `canary.steps [0,1,10,50,100]`
  + `intervalSeconds 600`, the flaggr chart renders `canaryWeight` into
  HTTPRoute backend weights (no `trafficRouter` on the stage), and
  `analysis.checks` probe candidate/fallback/public `/healthz` plus a
  `podMetrics` restartRate check on the canary pods per step.
- **Rollback hardening (battle-tested live on flaggr-api)**:
  - Superseded releases are valid rollback targets — their
    `status.RenderedManifestSnapshot` is the steady-state render. Excluding
    them meant a rollback of a just-replaced release had no target at all.
  - `markRolledBack` spends the release's auto-retry budget so the app's
    adopt+auto-resync path cannot resurrect a rolled-back release and
    re-run the canary that was meant to stop. Manual sync still bypasses.
  - A parked (retry-exhausted) app still watches release identity, not just
    the source hash — a param change produces a different release name and
    must start a new flow instead of wedging in RolledBack.
  - `patchApplicationReleaseRef` retries on optimistic-concurrency
    conflicts; the release and app controllers race on status writes.
  - Verified live: `paprika.io/rollback-requested` on a canarying release →
    superseded snapshot restored (route 100/0), release `RolledBack`,
    app parked `ReleaseRetriesExhausted`, no resurrection; param revert →
    adopted+resynced the prior release (self-heal re-canary).
- **Analysis hardening**: results persist as a `CanaryAnalysis` status
  condition + Kubernetes event (were metrics-only). `analysis.Result`
  carries the check type so metric labels don't depend on goroutine order.
  `podMetrics` checks take `podSelector` and list pods in the analyzed
  resource's namespace — no selector, zero matching pods, and the
  unimplemented `latencyP99` metric all fail closed now (were silent passes
  via a hardcoded `demo-app` selector in the operator namespace).
- **Standalone Releases stay valid**: `checkApprovalGates` degrades to
  stage-only gates when a Release has no Application owner
  (`errNoApplicationOwner`), same as `runGovernanceGate`. The nightly e2e
  (direct `kubectl apply` of a Release) caught the original hard-fail.
- **Basic auth verification cache**: bcrypt results cached 60s keyed by
  SHA-256 of the credential, singleflight-shared, capped at 1024 entries —
  per-request bcrypt was ~1s at the e2e 100m CPU pin (DoS amplifier).
- **h2c on paprika listeners** (`internal/httpx.WithH2C`): API/UI,
  repo-server and agent accept prior-knowledge h2 alongside HTTP/1.1 on one
  port via `http.Server.Protocols` (native since Go 1.24; `x/net/http2/h2c`
  is deprecated). Bounded at 256 concurrent streams. Deploy order matters:
  servers accept both protocols, so roll server images before clients that
  speak h2c unconditionally (`httpx.ConnectTransport` does for `http://`).
- **Tuned k8s client rate limits**: API-mode config and every config minted
  via `clusterconfig` (`ForCluster`, `Resolver`, dataprovider fallback,
  webhook/agent/repo-server modes) run QPS=50/Burst=100 — client-go's 5/10
  default throttled uncached calls.
- **Bounded informer set**: the API cache client sets `DisableFor` for
  Secret and ConfigMap — reads of non-warmed types through the cached
  client lazily start cluster-wide informers (a Secret informer caches
  every Secret in the cluster for what is a keyed GET). Keep the warmed
  set + DisableFor list in sync with what request paths actually read.

- **Multi-ring progression**: `Application.spec.stages` deploys one ring at a
  time in `ring` order (declaration order breaks ties, so a ring can hold
  parallel stages). `status.currentStage` records what is live; a completed,
  non-degraded ring with `autoPromote: true` starts the next ring as its own
  Release, and the next ring inherits the completed Release's manifest source
  so it deploys the bundle the previous ring verified. A new source revision
  restarts at ring 1; a manual sync retries the current ring. Multi-ring
  Release names are stage-qualified; single-ring names are unchanged.
  `status.releaseRef` advances through a compare-and-set so an inline
  publisher's newer reference is never clobbered.
- **Remote rollouts**: `Rollout.spec.cluster` runs a rollout against a
  registered cluster. Reconcile resolves the cluster once, copies the
  reconciler with its clients, and the workload helpers read the copy; the
  Rollout object, finalizer and status stay on the control plane. Agent
  clusters are refused (no live read/write path). Progression for a remote
  rollout comes from requeues, not watch events, because `Owns` watches the
  control plane.
- **Satellite autonomy**: the satellite remembers every bundle it applies
  (ConfigMap `paprika-satellite-bundles` in its *own* namespace, not the
  registration namespace) and reconciles those bundles on an interval.
  `Failover` takes over after `failoverTimeout` of failed deliveries and
  reports `OverrideHeld` for two minutes after reconnecting; `Delegated`
  reconciles continuously; `ObserveOnly` never reconciles. The reconcile unit
  is the last applied bundle, not release history. The chart's ServiceAccount
  stays read-only; `rbac.extraClusterRoleRules` is where an operator grants
  what their applications deploy, and a namespaced Role covers the store.
- **Split-mode satellite dispatch**: links live in the API server pod, so the
  controller asks it over an in-cluster listener
  (`/internal/satellite/{links,dispatch}`, `--internal-bind-address` /
  `--satellite-dispatch-addr`, chart `satellite.internalDispatch.enabled`).
  Both halves share a bearer token, the listener refuses every request without
  one, and an address without a token fails startup. Link snapshots cache for
  2s because target resolution asks on every apply. Without the value, split
  mode behaves as before: agent apply falls back to the inbound agent endpoint,
  which a satellite-only cluster does not have.
- **Satellite metrics**: `paprika.satellite.reports{transport,outcome}` covers
  both transports (the link previously exported nothing), plus
  `link.events{event}`, `tasks{action,outcome}`, `task.duration`, and the
  scrape-time gauges `link.up{cluster}`, `report.age{cluster}` and
  `applications{cluster}`. Report age is the alert signal for a satellite that
  went quiet; the link gauge is absent rather than zero when no link exists.

### In Progress

- (none)

### Blocked

- (none)

## Next Steps

1. Set up Prometheus alerting rules for `paprika_out_of_sync > 0` and
   `paprika_prunable > 0` to surface drift accumulation automatically.
2. Consider Grafana dashboards for the new drift and prune metrics.
3. Replace the broad Cloudflare credential with a scoped token for the
   `benebsworth.com` zone.
4. Keep the Paprika-to-DeepHost runbook in `docs/guides/deephost.md` aligned
   with the deployed CRD and chart behavior.
5. When agent-mode is adopted for remote clusters, add prune support to the
   agent server (currently local-apply only).
