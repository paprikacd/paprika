# Paprika CLI

## Install

Install the latest published CLI release on Darwin (macOS) or Linux, for
`amd64` or `arm64`:

```sh
curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | sh
```

The installer downloads only from the canonical GitHub release, verifies the
archive against the release checksums, and then installs the binary. Audit the
[latest published checksums](https://github.com/paprikacd/paprika/releases/latest/download/checksums.txt).
A pinned release uses this exact URL pattern:

`https://github.com/paprikacd/paprika/releases/download/vX.Y.Z/checksums.txt`

Pin a release by passing `PAPRIKA_VERSION` to the installer shell:

```sh
curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | PAPRIKA_VERSION=vX.Y.Z sh
```

The installer never invokes `sudo`. It selects a writable directory already on
your `PATH` when possible and otherwise falls back to `~/.local/bin`, printing
the exact `PATH` export needed. To choose the destination yourself, pass
`PAPRIKA_INSTALL_DIR`:

```sh
curl -fsSL https://raw.githubusercontent.com/paprikacd/paprika/master/install.sh | PAPRIKA_INSTALL_DIR="$HOME/.local/bin" sh
```

Homebrew is not yet supported. To build from source instead, clone
<https://github.com/paprikacd/paprika> and run:

```sh
go build -o ./bin/paprika ./cmd/paprika
```

Authenticate with the hosted service, then request the current fleet snapshot:

```sh
paprika login --server https://paprika.example.com
paprika status
```

The CLI reads `~/.paprika/config.yaml` by default. Global flags such as
`--server`, `--namespace`, `--token`, and `--config` override the corresponding
stored values for the current command.

## `paprika login`

`paprika login` performs an OIDC authorization-code flow with PKCE in the
system browser. Before using it, register this exact redirect URI with the OIDC
provider:

```text
http://127.0.0.1:17632/callback
```

The scheme, numeric loopback address, port, path, and absence of a trailing
slash are all significant. This fixed callback is for the CLI; keep the HTTPS
dashboard callback configured by `auth.oidc.redirectURL` registered as well if
browser login to the dashboard is enabled.

Configure a server once, then log in:

```sh
paprika config init --server https://paprika.example.com
paprika login
```

Or select and persist a different server for this login:

```sh
paprika --server https://paprika.example.com login
```

`--server` overrides the server in the config file. Non-loopback servers must
use HTTPS; HTTP is accepted only for `localhost`, `127.0.0.1`, or `::1`.

The command binds `127.0.0.1:17632`, asks the Paprika API to start a login,
opens the returned provider URL, validates the callback state, and exchanges
the authorization code using the in-memory PKCE verifier. If the browser
cannot be opened, the CLI prints the validated URL so it can be opened
manually. The callback waits for up to five minutes. If the port is already in
use, the command stops before starting the provider flow and reports that the
callback URI is unavailable.

After the API validates the ID token, the CLI stores the token and its `exp`
time in the selected config file. The file is written atomically with mode
`0600`. Paprika does not currently refresh CLI OIDC sessions. When the token
expires, an authenticated RPC returns `Unauthenticated`; `paprika status`
reports `authentication required; run 'paprika login'`. Run `paprika login`
again to replace the expired token.

## `paprika status`

`paprika status` shows a single, authorization-filtered snapshot of the
applications the current principal may read:

```sh
paprika status
```

The default table contains total application and attention counts, selected
health counts, the out-of-sync count, and the highest-priority applications
requiring attention. An application requires attention when it has an
unhealthy or unknown state, sync drift, blocked gates, an active high-impact
change, or an unhealthy referenced connection. The server ranks attention
rows deterministically by operational impact.

The configured namespace is used when present. Override it for one request
with the global flag, or leave it unset to query every authorized namespace:

```sh
paprika --namespace payments status
```

The CLI requests at most 20 attention rows by default. Explicit limits from 1
through 100 are accepted. `0` asks the server to use its default, which is also
20; values above 100 are rejected before the RPC is made.

```sh
paprika status --attention-limit 50
paprika status --attention-limit 0
```

Table output is the default. JSON and YAML use the protobuf response shape and
include `indexGeneration`, all health and sync buckets, `attentionTotal`, and
`hasMoreAttention` in addition to the returned attention rows:

```sh
paprika status -o json
paprika status -o yaml --attention-limit 100
```

Counts and names are computed only after the server has restricted the
snapshot to projects on which the principal has `read` access to
`applications`. An unauthorized application cannot affect totals, buckets, or
attention rows. An authenticated principal with no authorized projects gets a
successful zero-valued view.

For the equivalent Connect JSON request, see the [API reference](api.md#getsystemstatus).

## `paprika access`

```sh
paprika access list                               # your roles and where they count
paprika access check web -n production            # every permission on one application
paprika access check web releases.rollback -n production
```

These answer about the person signed in, never about anyone else. With one
permission, `check` says yes or no, and a no names the role you need and who can
give it:

```text
no: You're a Viewer on application production/web. Rolling back a release needs Deployer. Ask sam@example.com or the group checkout-leads.
```

Its exit code lets a script ask before it acts:

| Code | Meaning |
|------|---------|
| `0` | Your roles allow it. |
| `1` | It couldn't check: no sign-in, no such application or permission, or no server. |
| `2` | Your roles don't allow it. |
| `3` | This Paprika doesn't use roles, so they can't say. |

Under `report`, roles don't decide yet. The answer and its code are what they would
be under `enforce`. An application you can't see is not found. `-o json` and
`-o yaml` give the same answer as data. See
[Roles](guides/auth.md#roles) for what each role allows and how to give one.

## `paprika version`

```text
paprika client: v0.4.0  (commit=abc1234 built=2026-09-25T12:00:00Z)
paprika server: v0.4.0  (commit=abc1234 built=2026-09-25T12:00:00Z)
```

Prints the CLI's build identity, then queries `GetSystemStatus` for the
server's. An unreachable or unconfigured server degrades to
`paprika server: unavailable (...)` without failing the command — the client
version always prints. The same server identity is visible in
`paprika status` (SERVER line), the `paprika_build_info` Prometheus metric,
and the MCP `initialize` handshake's `serverInfo.version`.

## `paprika apps`

```sh
paprika apps list                     # table of applications in the namespace
paprika apps get NAME                 # detail: phase, stages, resources, gates
paprika apps sync NAME [-w]           # trigger a full sync; -w watches to terminal phase
paprika apps sync NAME --resource apps:Deployment:prod:web --yes
paprika apps sync NAME --resource deployment/web --resource apps:StatefulSet:db --prune --yes
paprika apps restart NAME deployment/web        # dry-run diff of the restart patch
paprika apps restart NAME deployment/web --yes  # apply the rolling restart
paprika apps rollback NAME --yes      # roll back to the previous release revision
paprika apps ignore-diff add NAME --kind Deployment --field /spec/replicas
paprika apps ignore-diff remove NAME --kind Deployment --field /spec/replicas
```

`sync --resource` performs a **selective sync**: only the named resources
re-apply, never a full prune (unselected resources aren't in the desired set
for that pass). Selectors take `KIND/NAME`, `GROUP:KIND:NAME`, or
`GROUP:KIND:NAMESPACE:NAME` forms; `--resource-namespace` fills the namespace
for selectors without one. Without `--yes` the call is a dry-run — the
server validates each selector against the app's live resource list and
reports which matched.

`restart` wraps `ApplyResourcePatch` with the kubectl-standard
`kubectl.kubernetes.io/restartedAt` merge patch for Deployment,
StatefulSet, and DaemonSet workloads. The server always dry-runs first; the
diff is printed whether or not `--yes` applies it. Only resources managed
by the named application can be restarted.

`rollback` requires `--yes`. `ignore-diff` manages scoped
`spec.ignoreDifferences` rules — scope by `--group`, `--kind`,
`--resource-name`, `--resource-namespace` (empty = wildcard), with
repeatable `--field` JSON pointers.

## `paprika pipelines`

Validate Pipeline-as-Code YAML manifests, preview unified diffs before applying,
stream live DAG execution updates, inspect durable historical runs, and execute
snapshot-bound step retries:

```sh
paprika pipelines list --project platform
paprika pipelines validate -f pipeline.yaml
paprika pipelines validate --from nightly-build -n ci --print-yaml
paprika pipelines apply -f pipeline.yaml --project platform        # dry-run diff preview
paprika pipelines apply -f pipeline.yaml --project platform --yes  # create or update Pipeline CR
paprika pipelines watch build-api -n ci --fail-on-error
paprika pipelines watch build-api -n ci -o json                    # NDJSON event stream
paprika pipelines runs build-api -n ci --limit 20
paprika pipelines retry build-api -n ci --step deploy              # impact & stop-check preview
paprika pipelines retry build-api -n ci --step deploy --yes        # snapshot-bound retry
```

- `validate` calls `ValidatePipelineYAML`, prints schema diagnostics and
  topological DAG execution waves (`Wave 1`, `Wave 2`, ...), and exits with
  code `1` when invalid. Pass `-f -` to read YAML from stdin or `--from NAME`
  to load an existing Pipeline CR into canonical YAML.
- `apply` defaults to dry-run (`Confirm: false`), rendering the server-computed
  unified diff against any existing Pipeline CR without mutating Kubernetes.
  Pass `--yes` to persist the validated Pipeline.
- `watch` consumes the RBAC-enforced `StreamPipelineEvents` Connect server
  stream, printing timestamped pipeline and step transitions (with elapsed step
  durations) until a terminal phase is reached. Add `--fail-on-error` in CI to
  exit non-zero if the Pipeline finishes in `Failed` or `Cancelled`.
- `runs` queries `ListPipelineRuns` for retained runs persisted in the execution
  journal (filterable by Pipeline name or `--app`).
- `retry` previews preserved, rerun, and reset steps plus Kubernetes Job/Pod
  stop checks before binding `--yes` to the exact `UID`, `ObservedGeneration`,
  `ResourceVersion`, and `ExecutionId`.

## `paprika rollouts`

Inspect progressive rollouts, typed decision evidence, and execute guarded
Canary promotions or Blue-Green fast switchbacks:

```sh
paprika rollouts list -n payments --project core
paprika rollouts promote checkout-bg -n payments        # preview only
paprika rollouts promote checkout-bg -n payments --yes  # promote step or cut over preview to active
paprika rollouts switchback checkout-bg -n payments     # preview warm PreviousActiveRS target
paprika rollouts switchback checkout-bg -n payments --yes
paprika rollouts abort checkout-canary -n payments --yes
paprika rollouts hold checkout-canary -n payments --reason "error rate looks odd" --duration 30m
paprika rollouts resume checkout-canary -n payments
paprika rollouts evidence checkout-api -n payments [--receipt ID]
```

- `promote` and `abort` inspect live rollout state via `GetRollout` and print a
  preview by default; `--yes` is required to mutate the cluster.
- `switchback` fails closed unless the Rollout uses `BlueGreen` strategy and
  still retains a warm `PreviousActiveRS` within `scaleDownDelaySeconds`. With
  `--yes`, it invokes `AbortRollout` to flip `ActiveService` back to the warm
  previous ReplicaSet immediately without waiting for pod recreation.
- `evidence` is strictly read-only and displays typed gate thresholds, observed
  values, freshness, sample eligibility, and retained decision receipts.

## `paprika apply`

Apply raw Kubernetes manifests through Paprika so they are versioned, governed by policy, and tracked in the dashboard.

## Overview

`paprika apply` is a `kubectl apply`-like command that submits a local manifest bundle to the Paprika API server. The server creates an `Application`, a `Stage`, a versioned `Release`, and a snapshot `ConfigMap`. The operator then applies the snapshot to the cluster, evaluates health, and reports progress back to the CLI.

The command works in three phases:

1. **Render** — Load one or more YAML files or directories and concatenate them into a single manifest bundle.
2. **Submit** — Send the bundle to the `ApplyBundle` Connect-RPC method.
3. **Watch** — Poll `GetApplication` and render an interactive TUI (or plain output in CI) until the rollout reaches a terminal phase.

## Flags

| Flag | Shorthand | Description | Default |
|------|-----------|-------------|---------|
| `--file` | `-f` | File or directory to apply. Repeatable. | *required* |
| `--namespace` | `-n` | Target namespace for resources. | Current kubeconfig context namespace, or `default` |
| `--name` | | Application name. | First resource name, or directory/file base name |
| `--project` | | `AppProject` that governs the application. | `default` |
| `--skip-policy` | | Skip a named `Policy` for this apply. Repeatable. | |
| `--policy-override` | | Override a policy action (`name=enforce` or `name=warn`). Repeatable. | |
| `--dry-run` | | Render and evaluate policies without creating resources. | `false` |
| `--wait` | | Block and watch until the rollout is terminal. | `true` |
| `--timeout` | | Watch timeout. | `5m` |
| `--server` | | Paprika API server URL. | `$PAPRIKA_SERVER`, or `http://localhost:3000` |

## Workflow

### Namespace and naming

If a manifest omits `metadata.namespace`, Paprika defaults it to the value of `-n/--namespace`. Explicit namespaces are preserved. The application name is derived from the first named resource in the bundle; use `--name` to pin it.

### Policy evaluation

Before any cluster mutation, Paprika evaluates cluster-scoped `Policy` CRDs against the bundle. Evaluation order:

1. `--skip-policy` removes named policies from the run.
2. `--policy-override` changes a policy's action for this apply (`enforce` or `warn`).
3. Policies with `action: enforce` that fail block the apply. No resources are created.
4. Policies with `action: warn` that fail emit a warning but do not block.

### Dry run

With `--dry-run`, the server renders and evaluates policies but returns before creating `Application`, `Stage`, `Release`, or `ConfigMap` resources. Use it to preview policy results in CI or local workflows.

### Watching

By default the CLI opens a Bubble Tea TUI showing phase, resource health, and policy results. In non-TTY environments it falls back to plain polling output. Set `--wait=false` to submit and return immediately.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | Apply succeeded and reached `Healthy`. |
| `1` | Apply was blocked by policy, failed, degraded, timed out, or the RPC failed. |

## Examples

### Basic apply

```sh
paprika apply -f ./manifests \
  -n production \
  --name payments-api \
  --project payments
```

The command loads all `.yaml` and `.yml` files in `./manifests`, creates an Application named `payments-api` in the `production` namespace, and watches the rollout.

### Dry-run with policy override

```sh
paprika apply -f deployment.yaml \
  -n staging \
  --name checkout \
  --project payments \
  --dry-run \
  --policy-override require-labels=warn \
  --skip-policy no-latest-tag
```

This renders the bundle, evaluates policies, downgrades `require-labels` to a warning, skips `no-latest-tag`, and exits without mutating the cluster.

## Reading policy results

Successful applies print a summary table:

```
Policy results:
  require-labels                 PASS  severity=critical action=enforce
  no-latest-tag                  FAIL  severity=critical action=enforce  (Deployment/nginx uses image 'nginx:latest')
```

If the apply is blocked, the CLI exits with the blocking reason:

```
Policy results:
  no-latest-tag                  FAIL  severity=critical action=enforce  (Deployment/nginx uses image 'nginx:latest')

apply blocked: policy no-latest-tag failed
```

A warning-only result looks like this:

```
Policy results:
  require-labels                 FAIL  severity=warning action=warn  (missing label 'team')
```

The apply proceeds and the warning is stored in the `Release` status.

## Dashboards as code (`paprika insights` and `paprika-insights`)

Manage Insights dashboards and saved queries from version-controlled YAML (`rows` shorthand), JSON, TypeScript (`@paprika/insights`), or Terraform (`paprikacd/paprika`). See [Dashboards as code](guides/dashboards-as-code.md) for the complete reference.

### Server commands (`paprika insights`)

`paprika insights` uses your configured Paprika server and sign-in from `paprika login`:

```sh
paprika insights export --as yaml --out dashboards/
paprika insights plan dashboards/
paprika insights apply --source git@example.com:team/dashboards.git dashboards/
paprika insights release checkout-health
```

- `export [--as json|yaml|typescript|terraform] [--out DIR] [ID...]` downloads dashboards and saved queries.
- `plan [--prune] PATH...` diffs local YAML/JSON files against the server (`0` no diff, `2` changes planned, `1` error).
- `apply [--source URI] [--adopt] [--prune] [--dry-run] PATH...` validates every document, then writes saved queries and dashboards using the ETags from the plan.
- `release [--saved-query] ID` removes the managed read-only lock so the document can be edited in the console again.

### Offline authoring commands (`paprika-insights`)

The companion `paprika-insights` binary runs locally without a server:

```sh
paprika-insights lint dashboards/
paprika-insights convert --to yaml dashboards/checkout.json --out dashboards/checkout.yaml
paprika-insights convert --to typescript dashboards/checkout.yaml --out dashboards/checkout.ts
paprika-insights convert --to terraform dashboards/checkout.yaml --out dashboards/checkout.tf
paprika-insights synth dashboards/checkout.ts --out dashboards/checkout.yaml
```
