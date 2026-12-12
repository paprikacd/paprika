# Changelog

All notable changes to Paprika are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.0] - 2026-12-12

### Security

- Carried forward all `v0.4.8` security patches onto `master`: upgraded Go toolchain and builder images to Go `1.27.5`, Helm SDK to `v3.21.4`, `golang.org/x/crypto` to `v0.61.0`, `golang.org/x/net` to `v0.64.0`, and enabled `apk upgrade --no-cache` across runtime container images.

### Features

- **Paprika Insights Grafana parity & investigation workbenches** (`#435`): added correlated Loki log drilldowns, live Grafana Pyroscope Flamebearer v1 differential CPU/memory profiling, bounded OpenCost interval cost allocations, historical Prometheus alert rule dry-runs, synthetic journey monitoring, SLO burn-window event populations, pod memory request ledger, source compatibility checks, 20-revision semantic diffs, reading pause, docked inspector, and release cohort/dependency comparison.
- **Observability Gateway integration** (`#435`): added `pyroscope` and `opencost` `ObservabilityProvider` connectors with caller-delegated RBAC and bounded time/payload controls over `/observe/mcp` and HTTP routes.
- **Pure-Go native Insights renderer & embedding** (`#434`): implemented 1:1 pure-Go native SVG/PNG rendering synced across all 36 chart types for `render_dashboard` and `render_chart` MCP tools without requiring a browser sidecar, plus `<paprika-insights>` shadow-DOM embedding.
- **Dashboards as Code**: added YAML rows, JSON, TypeScript SDK (`paprika-insights synth`), Terraform provider (`terraform/`), `paprika insights` CLI (`export`, `plan`, `apply`, `release`), managed read-only locks, and matching Observe MCP tools.
- **Kubernetes ConfigMap storage mirroring for Insights** (`#432`): added optional ConfigMap persistence mirroring for dashboards and store state, plus hover `tooltipView` sub-graphs on pie slices (`#431`).
- **Sandboxes API (`sandboxes.paprika.io/v1alpha1`)**: added `Sandbox` and `SandboxRun` CRDs and local/Kind compute emulator support.
- **Unified analytics consent banner & GA4 integration** (`#439`): added a strict opt-in cookie consent banner governing both Google Analytics 4 (activated via `GA_MEASUREMENT_ID` repository variable) and Flaggr across the public docs, blog, and landing site.
- **Release pipeline & SemVer tooling** (`#439`): fixed GoReleaser scoped Conventional Commit filtering and duplicate changelog rendering, added `.github/release.yml`, stamped verified immutable server image and OCI Helm chart digests plus optional `docs/releases/vX.Y.Z.md` highlights on publish, added overwrite protection to `helm-publish.yml`, and added `hack/prepare-release.sh` + `task release:prepare` / `task release:check`.

### Documentation

- Documented all Insights parity workbenches, Pyroscope/OpenCost providers, and gateway APIs (`#436`).
- Added custom MDX documentation components (`<Callout>`, `<Tabs>`, `<Steps>`, `<Figure>`, `<DemoLink>`), 11 live Demo Explorer screenshots, and removed private environment references (`#437`).
- Published four engineering blog articles on AI-first dashboarding, Kubernetes orchestration, investigation workbenches, dashboards-as-code co-authoring, and truthful reliability views (`#438`).
- Added [Releasing Paprika](docs/guides/releasing.md) and the agentic release skill (`.agents/skills/paprika-release/SKILL.md`), and modernized `README.md` (`#439`).

### Bug Fixes

- Renamed the Insights `--kubeconfig` flag to `--k8s-kubeconfig` to eliminate a flag collision with `controller-runtime` (`#433`).
- Embedded the updated capsicum console mark in MCP assets and improved mobile legend row layout in Insights charts.

## [0.4.8] - 2026-12-11

### Security

- Built release binaries and server image with Go 1.27.5 and patched module dependencies (`d1f640c1`).

## [0.4.7] - 2026-11-06

### Bug Fixes

- Eliminated controller status-conflict retry errors and resolved an OCI Helm chart cache concurrency race (`#192`).

### Documentation

- Enforced the visual QA gate for Observe MCP dashboard authoring (`1ccb631f`).

## [0.4.6] - 2026-11-06

### Bug Fixes

- Skipped cluster-wide informers in the diff engine when RBAC denies cluster-scoped list/watch access (`#189`).

## [0.4.5] - 2026-11-06

### Bug Fixes

- Deferred inline diffs during active rollouts instead of emitting transient error logs (`#186`).

## [0.4.4] - 2026-11-06

### Features

- Added `npx`-based installation for the Paprika Observe MCP plugin and documented OAuth setup (`1732e5c8`).
- Persisted MCP OAuth sessions across API server restarts (`0bc6a293`).
- Published the public interactive Paprika Insights chart showcase and snap-aware drag/resize dashboard layout editing in Widget Lab (`65aa55ea`, `b6d9f461`).
- Unified Gamma themes (including System mode), per-widget tooltip scoping with Escape stack, calendar axes, reference lines, brush selection, and dashboard timezone/window controls (`a880bd0e`, `8caf5f24`).

### Bug Fixes

- Deleted completed pipeline step Jobs and pruned old promotion Pipelines (`#182`).
- Isolated webhook HTTP transports to prevent parallel close races (`fb8688c3`).
- Advertised OAuth linking metadata for ChatGPT MCP connections and fixed sign-in return across browser tabs (`3a936f73`, `d24bcef4`).

## [0.4.3] - 2026-10-29

### Bug Fixes

- Reported multi-cluster satellite policy claims accurately (`#163`).
- Fixed gauge reading fit and pinned chart inspector scrolling (`#162`).

## [0.4.2] - 2026-10-29

### Features

- Supported keyless direct GKE fleet connections (`#161`).
- Added rich chart composition, Insights repository dashboard examples, live service coverage checks, and Observe MCP dashboard authoring & `query_dashboard` compact signal reads (`#159`, `3f8d71ec`, `41f8027f`, `5afe16f3`).
- Added namespace-restricted API and Observability Gateway instances (`#139`) and post-deployment control-plane health (`paprika health --fail-on-degraded`, `2aab3d4e`).
- Added console command palette, resizable application detail rail, and unified empty-list vocabulary (`7bc98df4`, `86fc93c7`, `53ef7088`).

### Bug Fixes

- Allowed managed releases to reconcile NetworkPolicies (`#156`) and guarded transient health rollbacks (`#153`).
- Retained dynamic OAuth client registrations across restarts (`#138`) and preserved Observe consent across console sign-in (`#146`).
- Resolved workload logs using actual pod selectors (`#143`) and allowed namespace-scoped read-only investigation (`#142`).

## [0.4.1] - 2026-10-22

### Bug Fixes

- Allowed named `PriorityClass` and `ComputeClass` reads in controller RBAC (`2e6b19d9`).

## [0.4.0] - 2026-10-22

### Features

- Added the multi-cluster satellite observation store (`internal/obsstore`), chart configuration for split-mode deployments, and coalesced fleet observation merging (`1aa6a2c6`, `8b012ace`, `83016d0e`).
- Added the reproducible three-cluster Kind fleet rig (`task fleet:up`, `5e88ddf7`).

### Bug Fixes

- Prevented cluster status writers from overwriting each other (`c37a10ac`).

[Unreleased]: https://github.com/paprikacd/paprika/compare/v0.5.0...HEAD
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
