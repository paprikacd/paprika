<div align="center">

# Paprika

**AI-first Kubernetes delivery, progressive orchestration, and truthful observability dashboarding.**

[![Latest Release](https://img.shields.io/github/v/release/paprikacd/paprika?color=1d2d3d)](https://github.com/paprikacd/paprika/releases)
[![CI](https://github.com/paprikacd/paprika/actions/workflows/ci.yml/badge.svg)](https://github.com/paprikacd/paprika/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License](https://img.shields.io/badge/License-Apache%202.0-5980a6.svg)](LICENSE)

[Live Demo Explorer](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane) ·
[Kubernetes Hub](https://paprikacd.github.io/paprika/kubernetes/) ·
[Compare CD Tools](https://paprikacd.github.io/paprika/compare/) ·
[Interactive Tools](https://paprikacd.github.io/paprika/tools/) ·
[Runnable Examples](https://paprikacd.github.io/paprika/examples/) ·
[Documentation](https://paprikacd.github.io/paprika/docs/) ·
[Chart Gallery](https://paprikacd.github.io/paprika/charts/#charts) ·
[Engineering Blog](https://paprikacd.github.io/paprika/blog/) ·
[Changelog](CHANGELOG.md) ·
[Release Guide](docs/guides/releasing.md)

</div>

---

**Paprika** is an Apache 2.0 Kubernetes-native platform that unifies **GitOps application delivery**, **progressive rollouts**, **multi-cluster orchestration**, and **Paprika Insights** observability dashboards behind **two OAuth-governed MCP surfaces** (`/mcp` for fleet delivery and `/observe/mcp` for telemetry and dashboard authoring).

Built with [Kubebuilder](https://book.kubebuilder.io) and zero-bloat SVG visualizations, Paprika lets humans and AI coding agents ship releases, diagnose latency/cost/log regressions, and co-author verified dashboards against one declarative contract.

> **Project maturity:** Paprika is under active `0.x` development. Evaluate on a non-production cluster before depending on it for critical workloads.

<p align="center">
  <a href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane">
    <img src="docs/images/insights-control-plane.png" alt="Paprika Insights control plane overview dashboard showing live SLO status, throughput, latency percentiles, and fleet telemetry" width="100%" />
  </a>
  <br />
  <sub>Click any screenshot to launch the interactive <a href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane">Demo Explorer</a> (synthetic fixtures, real Paprika Insights renderers).</sub>
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <a href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service">
        <img src="docs/images/insights-storefront-service.png" alt="Service overview dashboard with request rates, error ratios, latency quantiles, and trace correlation" />
      </a>
      <br />
      <sub><strong>Service Overview &amp; Trace Correlation</strong> — open in <a href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service">Demo Explorer</a></sub>
    </td>
    <td width="50%" align="center">
      <a href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster">
        <img src="docs/images/insights-kubernetes-cluster.png" alt="Kubernetes cluster health dashboard with node utilization and pod memory request ledger" />
      </a>
      <br />
      <sub><strong>Kubernetes Cluster &amp; Memory Request Ledger</strong> — open in <a href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-kubernetes-cluster">Demo Explorer</a></sub>
    </td>
  </tr>
</table>

---

## Core Capabilities

### 1. Kubernetes Delivery & Progressive Orchestration
- **Unified `Application` CRD** — Model source templates, Job-backed pipelines, stages, gates, and pinned releases in Kubernetes YAML.
- **Progressive Delivery** — Canary, rolling, blue-green, A/B, and traffic-mirror rollouts with Istio (`VirtualService`) and Gateway API (`HTTPRoute`) routers plus automated `AnalysisTemplate` verification.
- **Multi-Source Rendering** — Helm (local, HTTP, OCI), Git (partial-clone CLI and in-process `go-git` backends), S3, and inline manifests with pinned source identity on every `Release`.
- **Multi-Cluster Fleet** — Direct kubeconfig and outbound satellite agents that sync cluster inventory, health, and shared application placements across environments ([multi-cluster guide](docs/guides/multi-cluster.md)).
- **Truthful Health, Drift & Pruning** — Separate workload health (CEL + built-in resource assessors) from API-group-aware desired/live drift (`paprika_out_of_sync`, `paprika_prunable`), with opt-in garbage collection and `paprika.io/prune: "false"` protection.

### 2. Paprika Insights — Truthful Observability Dashboarding
- **36 Zero-Bloat Chart Types** — 6 built-in primitives plus 30 in-tree SVG chart plugins (time series, bar, histogram, heatmap, SLO burn-window populations, pod memory request ledger, trace waterfall, flamegraph, sankey, radar, geomap, and more) synced 1:1 with a pure-Go native renderer ([Insights guide](docs/guides/insights.md)).
- **Investigation Workbenches** — Read-only drilldowns that preserve caller RBAC and strict accounting rules: correlated Loki logs, live Grafana Pyroscope Flamebearer v1 differential CPU/memory profiling, bounded OpenCost interval cost allocations, historical Prometheus alert rule dry-runs, synthetic journey monitoring, source compatibility, 20-revision diffs, reading pause, and docked inspector ([workbenches guide](docs/guides/insights-workbenches.md)).
- **Dashboards as Code & Embedding** — Author in YAML rows, JSON, TypeScript SDK, Terraform, visual canvas, or Observe MCP against one canonical schema with exact-ETag concurrency; embed panels via `<paprika-insights>` ([dashboards-as-code guide](docs/guides/dashboards-as-code.md)).

### 3. AI-First Dual MCP Surfaces (`/mcp` & `/observe/mcp`)
- **Strict Split-Audience OAuth 2.1 + PKCE** — Fleet delivery lives on `/mcp` (`paprika:read` / `paprika:write`); telemetry and Insights authoring live on the independent Observability Gateway at `/observe/mcp` (`paprika:observe` / `paprika:insights:write`). Credentials stay in Kubernetes Secrets; every tool enforces caller-delegated RBAC.
- **Pluggable `ObservabilityProvider` Connectors** — Query Prometheus, Loki, Tempo, OTLP, Grafana Pyroscope, OpenCost, AWS, GCP, Vultr Monitoring, read-only PostgreSQL, and Uptime providers through bounded, audited gateway routes ([Observability Gateway guide](docs/guides/observability-gateway.md)).
- **Inline Dashboards & Visual QA** — `query_dashboard` returns compact all-signal evidence plus an inline `ui://paprika/dashboard` MCP App; `render_dashboard` renders verified snapshots via the pure-Go native engine or optional browser QA worker.
- **Codex & Claude Plugins** — Ready-to-install agent plugins bundling MCP configuration and operational skills (`plugins/paprika/` and `plugins/paprika-observe/`).

---

## Quickstart

### Install the CLI

Install the latest release binary for macOS or Linux (`amd64` / `arm64`):

```sh
curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | sh
```

The installer may create `~/.local/bin`; if it does, apply the printed `PATH` export in your shell
before continuing:

```sh
paprika login --server https://paprika.example.com
paprika status
```

To audit a pinned release before installing it, verify its archive against the signed checksum manifest following the
[`vX.Y.Z/checksums.txt`](https://github.com/paprikacd/paprika/releases/download/vX.Y.Z/checksums.txt)
pattern (SPDX SBOMs are published alongside every release archive).

Contributors with a local clone can install the CLI from source instead:

```sh
go install ./cmd/paprika
# Or, with Task v3 installed:
task install
```

Source installs write to `GOBIN` when it is set, or to Go's default bin directory otherwise. Ensure
that Go bin directory is on `PATH` before invoking `paprika`.

### Deploy the Operator with Helm (OCI)

Every tagged release publishes a versioned OCI Helm chart to GitHub Container Registry:

```sh
helm install paprika oci://ghcr.io/paprikacd/charts/paprika \
  --version <VERSION> \
  --namespace paprika-system \
  --create-namespace \
  --set manager.image.repository=ghcr.io/paprikacd/paprika
```

Put a number from the [releases page](https://github.com/paprikacd/paprika/releases) where it says `<VERSION>`, without
the `v`. The published server image runs on `linux/amd64` nodes.

See the [getting started guide](docs/getting-started.md) to configure authentication, enable the Observability Gateway and Insights workspace, and deploy your first `Application`.

### Connect AI Agents (Codex & Claude Code)

Install the **Paprika Observe** plugin directly from GitHub (Node.js 20+) to query telemetry providers, inspect dashboards, and co-author charts over `/observe/mcp`:

```sh
npx --yes --package=github:paprikacd/paprika -- paprika-plugins install observe --client codex
# For Claude Code: replace codex with claude
```

Complete your client's native OAuth sign-in (`paprika:observe` for reads; `paprika:insights:write` plus Insights RBAC for dashboard authoring). See the [Observe plugin guide](plugins/paprika-observe/README.md) and the [fleet MCP plugin guide](docs/guides/mcp-plugin.md) for `/mcp` fleet operations.

---

## Architecture

```text
                       ┌───────────────────────────────────────────────────────┐
                       │         Humans · CLI · Codex / Claude Agents          │
                       └───────────────┬───────────────────────┬───────────────┘
                                       │ OAuth 2.1 + RBAC      │ OAuth 2.1 + RBAC
                          Fleet (/mcp & Console)      Observe (/observe/mcp)
                                       ▼                       ▼
                  ┌────────────────────────────────┐  ┌─────────────────────────────┐
                  │   API Server + Next.js Console │  │    Observability Gateway    │
                  │  Connect-RPC · Fleet MCP · UI  │  │  Bounded Query · Renderers  │
                  └──────────────┬─────────────────┘  └──────────┬──────────────────┘
                                 │                               │
                  ┌──────────────▼─────────────────┐  ┌──────────▼──────────────────┐
                  │   Controller Manager & CRDs    │  │  ObservabilityProvider CRs  │
                  │  Application · Pipeline ·      │  │  Prometheus · Loki · Tempo  │
                  │  Stage · Release · Rollout ·   │  │  Pyroscope · OpenCost · SQL │
                  │  Cluster · Satellite · Policy  │  │  AWS · GCP · Vultr · Uptime │
                  └──────────────┬─────────────────┘  └─────────────────────────────┘
                                 │
                  ┌──────────────▼─────────────────────────────────────────────┐
                  │  Repo Server (Git/Helm/OCI/S3) · Diff Engine · CEL Health  │
                  │  Istio / Gateway API Traffic Routers · Multi-Cluster Fleet │
                  └────────────────────────────────────────────────────────────┘
```

### Custom Resource Definitions

| Kind | API Group | Purpose |
|------|-----------|---------|
| `Application` | `pipelines.paprika.io` | Top-level delivery intent owning templates, pipelines, stages, and releases |
| `ApplicationSet` | `pipelines.paprika.io` | Generator-backed fleet of templated Applications |
| `Template` | `pipelines.paprika.io` | Manifest source definition (Helm, Git, OCI, S3, or inline) |
| `Pipeline` | `pipelines.paprika.io` | DAG build/test/deploy steps backed by Kubernetes Jobs |
| `Stage` | `pipelines.paprika.io` | Target cluster, canary schedule, analysis templates, and approval gates |
| `Release` | `pipelines.paprika.io` | Immutable pinned revision reconciled and promoted through a Stage |
| `Artifact` | `pipelines.paprika.io` | Verified OCI build artifact reference |
| `AnalysisTemplate` / `AnalysisRun` | `pipelines.paprika.io` | Metric/provider verification templates and executions for rollouts |
| `ConftestPolicy` | `pipelines.paprika.io` | Rego admission and pre-promotion policy evaluation |
| `NotificationConfig` | `pipelines.paprika.io` | Slack, webhook, and email delivery event notifications |
| `Rollout` | `rollouts.paprika.io` | Canary, blue-green, A/B, and mirror traffic strategies |
| `Cluster` | `clusters.paprika.io` | Direct or satellite cluster target with inventory and cloud enrichment |
| `ObservabilityProvider` | `observability.paprika.io` | Authorized telemetry backend connector scoped by namespace RBAC |
| `AppProject` / `Repository` | `core.paprika.io` | Multi-tenant boundaries, quotas, RBAC, and reusable source credentials |
| `Policy` | `policy.paprika.io` | Cluster-scoped CEL governance policy |
| `FeatureFlag` / `FeatureFlagBinding` | `featureflags.paprika.io` | Progressive feature flags bound to workloads |

---

## Documentation Map

| Area | Guides |
|------|--------|
| **Start** | [Getting Started](docs/getting-started.md) · [Concepts & Features](docs/features.md) · [CLI Reference](docs/cli.md) · [Production Credibility & CI Gates](docs/guides/production-credibility.md) · [Runnable Kind Examples](demo/paprika-examples/README.md) |
| **Deliver** | [Pipelines](docs/guides/pipelines.md) · [Environment Promotion](docs/guides/environment-promotion.md) · [Canary Rollouts](docs/guides/canary.md) · [Drift & Prune](docs/guides/drift-and-prune.md) · [Multi-Cluster](docs/guides/multi-cluster.md) · [Sandboxes](docs/guides/sandboxes.md) · [GitOps Interoperability](docs/guides/gitops-interoperability.md) · [Releasing Paprika](docs/guides/releasing.md) |
| **Observe** | [Observability Gateway](docs/guides/observability-gateway.md) · [Paprika Insights](docs/guides/insights.md) · [Investigation Workbenches](docs/guides/insights-workbenches.md) · [Dashboards as Code](docs/guides/dashboards-as-code.md) · [Pyroscope](docs/guides/pyroscope-provider.md) · [OpenCost](docs/guides/opencost-provider.md) · [Trace Waterfalls](docs/guides/insights-trace-waterfall.md) · [Data Coverage](docs/guides/dashboard-data-coverage.md) · [Growth Measurement](docs/guides/growth-measurement.md) |
| **Integrate** | [MCP Client Setup](docs/guides/mcp-client-setup.md) · [Fleet Plugin](docs/guides/mcp-plugin.md) · [Observe Plugin](plugins/paprika-observe/README.md) · [Connect-RPC API](docs/api.md) |

---

## Development

### Prerequisites

- **Go 1.26+** (toolchain pinned in `go.mod`), **Node.js 22+**, **Docker**, **kubectl**, **Helm v3.21+**, and **[Task v3](https://taskfile.dev/)**
- Access to a Kubernetes cluster (v1.29+) or [Kind](https://kind.sigs.k8s.io/) for integration and E2E tests

### Project Structure

```text
api/                             CRD API types across all paprika.io groups
cmd/                             Manager (--mode=operator|api|observability-gateway|repo-server|insights) & CLI (cmd/paprika)
internal/controller/             Kubernetes reconciliation controllers
internal/engine/                 Template rendering, API-group-aware diff engine, sync & prune
internal/insights/               Dashboard store, schema validation, query planning & pure-Go native SVG/PNG renderer
internal/observabilitygateway/   /observe/mcp gateway server, auth delegation & provider routing
internal/observability/          Pluggable telemetry adapters (Prometheus, Loki, Tempo, Pyroscope, OpenCost, cloud, SQL)
internal/traffic/                Istio VirtualService & Gateway API HTTPRoute traffic routers
internal/health/                 CEL and built-in Kubernetes resource health assessors
internal/rollout/                Progressive delivery orchestration engine
internal/satellite/              Multi-cluster outbound satellite agent & control-plane link
internal/source/                 Git (partial-clone CLI & go-git), Helm, OCI & S3 resolvers
internal/webhook/                Validating & defaulting admission webhooks
charts/chart/                    Official Helm chart (monolith & split-mode deployments)
ui/                              Next.js operations console & @paprikacd/insights package
plugins/                         Codex & Claude MCP plugins (paprika, paprika-observe)
sdk/ & terraform/                TypeScript dashboards-as-code SDK & Terraform provider/modules
docs/ & landing/                 Maintained Markdown docs, MDX components, blog & GitHub Pages site
hack/                            Verification scripts, local CI harness, release & contract tooling
```

### Common Contributor Commands

```sh
task --list             # Show available tasks
task build              # Build the CLI to bin/paprika
task build:all          # Build the CLI, embedded UI, and server
task test               # Run Go unit & envtest suites
task test:race          # Run Go tests with the race detector
task lint               # Run Go, UI, and Insights linters
task ui:dev             # Start the Next.js UI development server
task insights:lab       # Start the hot-reloading Insights Widget Lab
task ci                 # Run the local CI job matrix
task release:check      # Validate release config, chart lint & contract gates
task release:prepare    # Analyze commits since last tag & preview next SemVer release
```

Run the operator locally against your current kubeconfig context:

```sh
kubectl config current-context
ENABLE_WEBHOOKS=false make run
```

### CI/CD Workflows

| Workflow | Trigger | Purpose |
|----------|---------|---------|
| [CI](.github/workflows/ci.yml) | PR; push to `master` | 13 parallel fast lanes (<5m target): sharded Go race tests (core, Insights/gateway, envtest), Go/shell/UI linting, split UI/widget-lab/SDK/MCP console & sharded Insights Vitest checks, Helm/Terraform/release/distribution contracts, split Fleet console & Insights behavioral browser smoke, Postgres application-records integration, Kind integration, and immutable GHCR publishing on `master`. |
| [Deep QA](.github/workflows/deep-qa.yml) | Weekly; manual | Controlled fleet scale gate (`fleet-scale`) and micro-layout, visual matrix, motion & performance regression suites (`--tag deep-qa`). |
| [Release](.github/workflows/release.yml) | `v*.*.*` tag push | Preflight immutability guard → GoReleaser multi-arch CLI archives, SPDX SBOMs & server image → OCI Helm chart publish → end-to-end binary/image/chart digest verification → draft publish with verified artifact digests. |
| [Publish Helm Chart](.github/workflows/helm-publish.yml) | `charts/chart/**` on `master`; dispatch | Lints, renders, checks overwrite safety, and publishes versioned OCI charts to `oci://ghcr.io/paprikacd/charts/paprika`. |
| [GitHub Pages](.github/workflows/gh-pages.yml) | Docs/landing/UI changes on `master`; dispatch | Builds docs, blog, interactive chart gallery, and Demo Explorer with automated content and Playwright verification. |
| [E2E Tests](.github/workflows/test-e2e.yml) | Manual | Full Kind cluster end-to-end verification suite. |

---

## Releases & Versioning

Paprika follows [Semantic Versioning](https://semver.org/) (`vMAJOR.MINOR.PATCH`) and [Conventional Commits](https://www.conventionalcommits.org/). Releases are strictly **tag-driven** — never hand-push images or Helm charts under a release tag:

1. Run `task release:prepare` to classify commits since the previous tag, confirm the SemVer bump, and draft curated highlights in `docs/releases/vX.Y.Z.md` plus `CHANGELOG.md`.
2. Run `task release:check` to verify `.goreleaser.yaml` contracts, archive verification scripts, and Helm chart linting.
3. Tag the verified `master` commit (`git tag -a vX.Y.Z -m "Release vX.Y.Z" && git push origin vX.Y.Z`).
4. `.github/workflows/release.yml` builds draft binaries, SBOMs, `linux/amd64` container image, and OCI Helm chart, verifies every checksum and immutable `@sha256:` digest, stamps those verified digests into the release notes, and publishes the release.

See [CHANGELOG.md](CHANGELOG.md), the [Release & Versioning Guide](docs/guides/releasing.md), and the agentic release playbook ([`.agents/skills/paprika-release/SKILL.md`](.agents/skills/paprika-release/SKILL.md)) for full details.

---

## Contributing, Security & License

- **Contributing** — Issues, PRs, docs, and tests are welcome! Read [CONTRIBUTING.md](CONTRIBUTING.md) and our [Code of Conduct](CODE_OF_CONDUCT.md).
- **Roadmap** — Track architecture milestones in [PRODUCTION_ROADMAP.md](PRODUCTION_ROADMAP.md).
- **Security** — Report vulnerabilities privately following [SECURITY.md](SECURITY.md) rather than opening a public issue.
- **License** — Licensed under the [Apache License 2.0](LICENSE).
