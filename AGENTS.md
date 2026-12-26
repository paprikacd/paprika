# Paprika

## Cuttlefish-only CI

Run CI, builds, tests, scheduled checks, packaging and releases on Cuttlefish. Prefer native Cuttlefish workflows. Where GitHub Actions orchestrates jobs, require an approved Cuttlefish-managed self-hosted runner for every job, including reusable workflows, matrices, templates and generated files. Never fall back to GitHub-hosted runners, even for public repositories or free minutes. Do not raise or remove spending caps.

Verify the project, runner labels, OS, architecture, toolchain, isolation and capacity before dispatch. Keep untrusted contributions off privileged rigs and preserve signing, approval and deployment boundaries. If no eligible rig is available, leave the job blocked and report the missing capability. Verify the actual runner and commit before reporting CI success.


Keep the shared fleet running. For a change to a controller, dashboard or release, identify the intended cluster, the resource that should change and the observation that will prove it worked. Keep source, publication and deployment evidence separate.

## Before a cluster write

Confirm the target and authority first. For Omega pass `--kubeconfig terraform/omega.kubeconfig` to **every** Helm and kubectl command, including reads. The default context can point to GKE. Check the context and `helm history paprika-e2e -n paprika-e2e` with that kubeconfig. Never upgrade from a stale tree.

On Omega, layer `-f deploy/omega-values.yaml` after `-f deploy/test-values.yaml`. Preserve the Secret-backed signing key, disabled basic auth and bound Insights volume. Preview pruning, including cluster roles and bindings. Use Helm for production changes so rollback stays available. Public tags require explicit human approval in the current turn.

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

## Local container runtime

Always use Micropod on the Mac for Paprika image builds, registry pushes, smoke tests, and Docker-backed local Kubernetes rigs. This includes packaging Linux amd64 release images for Omega. Check `docker --context micropod info` before building, use `docker --context micropod …` for direct commands, and prefix Make and Task commands that invoke Docker with `DOCKER_CONTEXT=micropod`. Check that any named Buildx builder uses Micropod endpoints. Diagnose Micropod failures in place. Use another runtime only if the user explicitly requests it.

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
- Whole stack with mock data on one machine: `hack/local-stack.sh`, then `task local:check` opens every console page without a browser
  (`docs/guides/local-stack.md`).
- Local loop: `docs/guides/local-dashboard-polish.md`. `render_dashboard` and `render_chart` work out of the box via the
  pure-Go native engine (`internal/insights/render`, enforced 1:1 against the published schemas by
  `docs/design/insights/native-renderer-contract.md`); browser DOM QA (`engine="browser"` / `checks_only`) needs
  `PAPRIKA_OBSERVE_RENDER_URL` and `PAPRIKA_OBSERVE_RENDER_SECRET` — see `docs/guides/observe-browser-renderer.md`.
- Package rules, tasks and setup: `ui/packages/insights/AGENTS.md` and `README.md`.
- Chart implementation principles (zero-bloat in-tree SVG renderers, no charting wrapper libraries such as `@visx/*`,
  Recharts, Chart.js, or ECharts, lazy-loaded views, pure `*-data.ts` transforms, first-view bundle budgets, and
  UI↔Go native renderer sync across all 36 chart types):
  `ui/packages/insights/AGENTS.md`, `docs/design/insights/chart-implementation.md`, and
  `docs/design/insights/native-renderer-contract.md`. Any new/edited chart type, plugin config key, styling option,
  or Gamma palette/status token must stay synced with `internal/insights/render/` and pass
  `go test -race ./internal/insights/render/...`.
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

## Verify a requested rollout

For an authorised rollout, check the actual CI run. Review Go lint and race tests, MCP contracts, Insights and browser smoke, integration, Helm and distribution. On master match the publish job and VKE deploy job to one commit. Record the digest, namespace, Helm release and revision. Preserve the bound `paprika-e2e-insights` volume.

Check the API server, controller, Insights, gateway, repo server and webhook receiver for readiness and restarts. Verify HTTP 200 on `/healthz`, `/readyz`, the UI and `/metrics` through the intended route.

Fleet uses `/mcp`. Paprika Observe uses `https://paprika.benebsworth.com/observe/mcp` and its own OAuth audience. Reading needs `paprika:observe`. Authoring also requires `paprika:insights:write` and human Insights permissions. A CLI install does not connect ChatGPT. Select the existing app and check in a fresh conversation. Never paste tokens or commit account bindings.

Follow the Observe skill for rate limits and authoring. Read the saved dashboard back. Verify fresh signals with `query_dashboard` and report visual verification with `render_dashboard` separately.

## Fleet console

The core console is drawn as one line: see `.impeccable.md` for its look and `ui/src/components/line/` for the parts every page uses. Insights owns its scoped Gamma themes. Reuse the existing status, data, navigation and auth components. Show trends only for real time series. Keep demo data out of production.

`GetSystemStatus` returns whole-fleet totals regardless of URL filters. `QueryApplications` respects the filters. Label scope and leave missing data unavailable. Inspect Playwright screenshots at 1440px and 390px for overflow, legibility and selection.

## Constraints & Preferences

- OTel SDK with Prometheus exporter for metrics (not direct Prometheus client
  for new metrics). Existing metrics in `internal/metrics/metrics.go` use the
  Prometheus client directly; both are registered on controller-runtime's
  `metrics.Registry` and appear at `/metrics`.
- Keep portable jobs compatible with macOS arm64. Follow [Cuttlefish CI](docs/guides/cuttlefish-ci.md). Build `linux/amd64` images for VKE. Default to the repository tasks, workflow definitions and [application operations](docs/application-operations.md) for current commands.

## Releases & Versioning

- For any release preparation, SemVer bump analysis, changelog drafting, or
  release troubleshooting, read and follow the repository's
  [Paprika Release skill](.agents/skills/paprika-release/SKILL.md) and
  [Release & Versioning Guide](docs/guides/releasing.md).
- Releases are strictly tag-driven (`vMAJOR.MINOR.PATCH`):
  `git tag -a vX.Y.Z -m "Release vX.Y.Z" && git push origin vX.Y.Z` runs
  `.github/workflows/release.yml` (`preflight` → `artifacts` → `helm` →
  `verify-publish`). Never hand-push a container image or OCI Helm chart under
  a release version, and never push a public release tag without explicit human
  approval in the current turn.
- Use `task release:prepare` (wraps `hack/prepare-release.sh`; dry-run by
  default, `-- --json` for agents, `-- --write` to scaffold
  `docs/releases/vX.Y.Z.md` and prepend `CHANGELOG.md`) and `task release:check`
  before tagging. `verify-publish` runs `hack/compose-release-body.sh` to stamp
  curated `docs/releases/vX.Y.Z.md` highlights and verified immutable
  `@sha256:` server image and OCI Helm chart digests atomically on publish.
- GoReleaser (`.goreleaser.yaml`) and `.github/release.yml` categorize scoped
  and unscoped Conventional Commits (`feat`, `fix`, `perf`, `security`,
  `refactor`, `docs`, breaking `!:`). Never interpolate `{{ .ReleaseNotes }}`
  inside `release.header` (enforced by `hack/test-cli-release-contract.sh`).
- Build identity stamps via `-X .../internal/version.{Version,Commit,Date}`.
  Visible via `paprika version` (client+server), `manager --version`,
  `paprika status` SERVER line, `GetSystemStatus.server_*`,
  `paprika_build_info{...}` metric, and MCP `serverInfo.version`.
- CI master images stamp `0.0.0-dev+sha.<sha>`; `make docker-build*` stamps
  `git describe` automatically.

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
- For Git resolution, see `internal/source` and `hack/test-cli-release-contract.sh`. Verify both CLI and go-git paths. Keep the HTTP(S) validation at admission and resolve time. Local paths can expose another repository. Isolate mirrors per repository and credential. Honour zero TTL on sync. Keep checkouts immutable, content-addressed and pinned to the resolved commit. Never reuse a partial checkout or evict an active one.
- All Kubernetes clients share `negotiateProtobuf` (cmd/protobuf.go), which
  composes `kube.WithProtobufResponses` + `kube.WithRetryTransport`: GET/
  HEAD/OPTIONS retry up to 3 attempts on connection resets / mid-response
  EOF (VKE HTTP/2 stream kills on large LISTs). Mutations are never
  retried — a post-commit reset would double-apply.
- Prune is opt-in via `SyncOptions.Prune` (default false). When enabled,
  `pruneStaleResources` deletes live resources that are paprika-labelled,
  ownerless, and not in the desired manifest set. Resources annotated
  `paprika.io/prune: "false"` are never pruned. When pruning is enabled, the default cluster-scoped
  allowlist includes `ClusterRole` and `ClusterRoleBinding`. A non-empty
  `SyncOptions.PruneClusterScopedKinds` replaces that default. Check the
  effective list and preview the actual resources before applying.
  Check that the effective management policy allows `Prune`. Inspect controller logs and the live inventory after apply. A prune error can be logged without failing the release. Never delete a Release to retry a rollout. Deletion can remove its managed resources.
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
