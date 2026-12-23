# Operations Guide

How to build, deploy, debug, and verify Paprika on a Kubernetes cluster.

## Cluster Access

### Prerequisites

- `kubectl` configured with the target cluster's kubeconfig
- Docker (for building images)
- `helm` v3 (for production deploys)
- `go` 1.26+ (for building from source)

### Confirm the Context

The management cluster is `omega-ha`. The local `omega-oidc` context and
`terraform/omega.kubeconfig` refer to the retired cluster. Use the existing
private `terraform/omega-ha.kubeconfig` from the Paprika repository:

```sh
kubectl --kubeconfig terraform/omega-ha.kubeconfig config current-context
kubectl --kubeconfig terraform/omega-ha.kubeconfig get --raw /readyz
kubectl --kubeconfig terraform/omega-ha.kubeconfig -n paprika-e2e get pipelines.pipelines.paprika.io
```

The context should be `admin@vke-40ee226a-9fd0-43fc-9571-e4a44668098d`.
Confirm the context from the same kubeconfig before any mutation. The
`make omega-nodes` target uses the HA kubeconfig by default. Keep the
provider-managed client credentials in the private local file.

### Namespaces

| Namespace | Contents |
|-----------|----------|
| `paprika-e2e` | Paprika control plane (controller-manager, api-server, repo-server, webhook-receiver) |
| `deephost` | DeepHost platform (managed via `Application/deephost`) |
| `envoy-gateway-system` | Shared Envoy Gateway and TLS listener |
| `knative-serving` | Knative Serving (for Knative-mode applications) |

## Building Images

### Fast Iteration (Go-only, ~1 second)

Use `Dockerfile.fast` for controller-manager iteration. It skips the UI build
and uses build cache mounts:

```sh
make docker-build-fast IMG=ghcr.io/paprikacd/paprika:<tag>
```

Or directly:

```sh
docker buildx build --platform linux/amd64 \
  -f Dockerfile.fast \
  -t ghcr.io/paprikacd/paprika:<tag> \
  --push .
```

This is the recommended approach for controller changes. The
controller-manager does not serve the UI; the api-server deployment uses the
full image.

### Full Build (UI + Go, ~20 minutes)

Use the full `Dockerfile` when the UI or api-server changes:

```sh
make docker-build IMG=ghcr.io/paprikacd/paprika:<tag>
make docker-push IMG=ghcr.io/paprikacd/paprika:<tag>
```

### ttl.sh Fallback

When ghcr.io is unavailable, use ttl.sh (anonymous, ephemeral):

```sh
docker build --platform linux/amd64 -t ttl.sh/paprika-amd64:<tag> .
docker push ttl.sh/paprika-amd64:<tag>
```

Tags are TTL durations (e.g. `4h`, `24h`). The image auto-deletes after expiry.

### Platform

Always build for `linux/amd64`. The build host is Apple Silicon (arm64) but
VKE nodes are amd64. `docker buildx --platform linux/amd64` handles
cross-compilation via QEMU.

## Releases and Versioning

Paprika versions are semantic release tags (`v<major>.<minor>.<patch>`). Pushing
a tag runs `.github/workflows/release.yml`, which:

1. **Preflight** — validates the tag is exact semver, refuses to overwrite a
   published release, and decides whether the OCI chart needs publishing.
2. **Artifacts (GoReleaser)** — builds `paprika` CLI archives for darwin+linux,
   amd64+arm64; builds the `paprika-server` image and pushes
   `ghcr.io/paprikacd/paprika:<version>`; publishes the draft GitHub release
   with archives, `checksums.txt`, and per-archive SPDX SBOMs.
3. **Chart** — packages and pushes
   `oci://ghcr.io/paprikacd/charts/paprika:<version>` with matching
   `--app-version`, or verifies byte-parity with an already-published chart of
   the same version before reusing it.

Every binary stamps its identity at build time via
`-X .../internal/version.{Version,Commit,Date}` ldflags. Where it surfaces:

| Where | How |
| --- | --- |
| CLI | `paprika version` prints client + server build identity |
| Server startup | `setup` log line: `version`, `commit`, `built`, `mode` |
| `manager --version` | cobra's built-in flag prints the release string |
| API | `GetSystemStatus.server_version/server_git_commit/server_build_date` |
| `paprika status` | `SERVER` line at the top of the table output |
| Metrics | `paprika_build_info{version,commit,go_version} = 1` |
| MCP | `initialize` → `serverInfo.version` |

CI images (per-commit `master` builds) stamp `0.0.0-dev+sha.<sha>` plus the
commit and date, so deployed non-release builds still identify themselves
exactly. `make docker-build`/`docker-build-fast` stamp `git describe` +
commit + timestamp automatically.

## Deploying

### GitHub Actions promotion gate

To promote a published Paprika image, open a pull request changing only
`deploy/omega-image.txt` to its full `ghcr.io/paprikacd/paprika@sha256:…`
reference. Include the image build link in the pull request. Merging the pin
to `master` starts **Deploy VKE Manual**. Follow that run for the Helm revision
and health checks. To roll back the application image, review and merge a pin
to the previous digest. Each promotion uses the chart at its triggering commit.

The existing `deploy-vke` repository dispatch also accepts an immutable image
reference. Both routes use the same `vke-production` environment, `master`
restriction and `VKE_AUTODEPLOY_ENABLED` gate. An unset or false gate skips
the cluster deployment.

Keep the variable unset or `false` while the installed Helm release contains
recovery settings that the checked-in chart and `deploy/test-values.yaml` do not
yet preserve. The deployment workflow upgrades the complete chart, updates all
four component images, and reapplies its configured OIDC Secret. Enabling the
gate is approval for that full promotion, not just the Git cache fix. Before
enabling it, review the rendered resources and hooks against the installed
release, preserving resource budgets, permissions, and existing configuration.
Use a separately reviewed rollout based on the installed chart and values when
only selected component images should change.

### Iteration (kubectl set image)

For quick controller-manager iteration, update only the controller-manager
Deployment:

```sh
# Get the pushed digest
docker buildx imagetools inspect ghcr.io/paprikacd/paprika:<tag>

# Update the deployment
kubectl -n paprika-e2e set image deployment/paprika-e2e-controller-manager \
  manager=ghcr.io/paprikacd/paprika@sha256:<digest>

# Wait for rollout
kubectl -n paprika-e2e rollout status \
  deployment/paprika-e2e-controller-manager --timeout=240s
```

This approach is fast but bypasses Helm. The deployment's image field will
diverge from the Helm release values. In split mode, the image must come from a
build that understands the chart's manager arguments; see Manager Listeners
before rolling back the image alone.

### Production (Helm)

For production deploys, use Helm so `helm rollback` works:

```sh
source .env && helm upgrade paprika-e2e charts/chart/ \
  --namespace paprika-e2e \
  --values deploy/test-values.yaml \
  --values deploy/omega-values.yaml \
  --set "auth.oidc.clientID=$PAPRIKA_OIDC_CLIENT_ID" \
  --set "auth.oidc.clientSecret=$PAPRIKA_OIDC_CLIENT_SECRET" \
  --set "manager.image.repository=ghcr.io/paprikacd/paprika" \
  --set "manager.image.tag=<tag>" \
  --wait --timeout 5m
```

For digest-pinned deploys (immutable, no tag mutation risk):

```sh
helm upgrade paprika-e2e charts/chart/ \
  --namespace paprika-e2e \
  --values deploy/test-values.yaml \
  --values deploy/omega-values.yaml \
  --set "manager.image.repository=ghcr.io/paprikacd/paprika@sha256:<digest>" \
  --wait --timeout 5m
```

### CRD Updates

After API type changes, regenerate and apply CRDs:

```sh
# Regenerate
go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.20.1 \
  crd:allowDangerousTypes=true paths=./api/... \
  output:crd:artifacts:config=config/crd/bases

# Copy all CRDs to chart templates, preserving the crd.enable gate and keep annotation
task chart:crds

# Apply to cluster (or let Helm manage them)
kubectl config current-context
kubectl apply -f config/crd/bases/pipelines.paprika.io_applications.yaml
kubectl get crd applications.pipelines.paprika.io
kubectl config current-context
kubectl apply -f config/crd/bases/pipelines.paprika.io_releases.yaml
kubectl get crd releases.pipelines.paprika.io
```

### HTTP/2 (h2c) Rollout Ordering

All listeners (API/UI :3000, repo-server :8082, agent :8083) serve **both**
HTTP/1.1 and cleartext HTTP/2 (`Server.Protocols` with h2c, 256 max streams).
Internal Connect clients use prior-knowledge h2c on `http://` URLs.

When enabling h2c on a listener:

1. Deploy the **callee** first (repo-server, agent) — it accepts h1 + h2c.
2. Deploy callers (controller-manager, api-server).
3. Apply `appProtocol: kubernetes.io/h2c` on the Service **last** — a mesh or
   Gateway that sees the hint against an h1-only pod will break upstream.

Probe h2c on a live pod (binary SETTINGS frame = h2c, `HTTP/1.1` text = h1):

```sh
kubectl -n paprika-e2e exec deploy/paprika-e2e-repo-server -- sh -c \
  'printf "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n" | nc -w 5 localhost 8082 | od -t x1 | head -3'
```

## Manager Configuration

The manager binary is a cobra command tree: `manager <mode>` with
subcommands `operator`, `api`, `webhook`, `repo-server`, `agent`. The
`--mode=<mode>` flag is equivalent and kept for compatibility — existing
manifests use it.

Configuration is resolved by viper in this precedence order (highest
first):

1. **Explicit flag** — e.g. `--ui-bind-address=:4000`.
2. **Environment variable** — every flag maps to `PAPRIKA_<FLAG_NAME>`
   (`--ui-bind-address` → `PAPRIKA_UI_BIND_ADDRESS`). A few keys are
   env-only or keep legacy env names: `ENABLE_WEBHOOKS`,
   `PAPRIKA_OIDC_CLIENT_SECRET`, `PAPRIKA_OIDC_REDIRECT_URL`,
   `PAPRIKA_WEBHOOK_SECRET`, `PAPRIKA_AUTH_RBAC_RULES`,
   `PAPRIKA_REDIS_{ADDR,PASSWORD,DB}`, `PAPRIKA_SHARD_{ID,TOTAL}`,
   `POD_NAME`, `PAPRIKA_MCP_PUBLIC_URL`, `PAPRIKA_AUDIT_ENABLED`,
   `PAPRIKA_CACHE_BACKEND`, and the `PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_*`
   family.
3. **`--config` file** — a YAML file keyed by flag name, e.g.
   `metrics-bind-address: ":9090"`.
4. **Flag/viper defaults.**

List-valued keys (`--mcp-oauth-redirect-uris`,
`github-actions-token-exchange-allowed-*`) accept comma-separated strings
in env vars and YAML lists in the config file.

### Manager Listeners

In `operator` mode the manager can open these listeners besides the probe and
metrics ports:

| Flag | Default | Serves |
|------|---------|--------|
| `--ui-bind-address` | `:3000` | The console and the API, with the satellite link and the GitHub Actions token exchange. |
| `--inline-webhook-bind-address` | `:8080` | `/webhook`, served by the webhook receiver without cache or repo-server invalidation. After a push, the inline receiver does not invalidate the caches or refresh the repo server; the webhook-receiver deployment does both. |
| `--pprof-bind-address` | empty (off) | `/debug/pprof/*`. |
| `--internal-bind-address` | empty (off) | Component-to-component routes. Needs `--internal-token-file`. |

The admission webhook server on port 9443 runs when `webhook.enabled` is true.

An empty address disables that listener. The chart sets both the console and
the inline webhook to empty on the split-mode controller-manager. In split
mode the api-server serves the console, the API, the satellite link and the
token exchange, and the webhook-receiver deployment serves `/webhook`. A
`manager.args` entry in the `--flag=value` form that names one of those two
listeners is dropped in split mode, so it cannot turn the listener back on. The
two-item form (`--ui-bind-address` followed by a separate value) makes the chart
fail to render, because dropping the flag alone would leave its value behind as
a positional argument. Remove both items.

Bind pprof to loopback, for example `--pprof-bind-address=127.0.0.1:6060`.
Processes in the pod can still reach it, and so can `kubectl port-forward`.
No Service or Gateway routes to it.

Operator and api mode log an error when the console runs with authentication
disabled on a non-loopback address. To clear it, enable auth with
`--auth-enabled=true` and a provider, or bind `--ui-bind-address` to
`127.0.0.1` or `[::1]`. The console still starts. The chart's default
monolith install runs with auth off, and so does the api-server of a default
split install. So do `make run` and the kind e2e suite.

In split mode this chart passes `--inline-webhook-bind-address=` to the manager,
so this chart revision needs a manager image that knows that flag. A manager
image built before that flag existed rejects it at startup, so the manager exits
and reconciliation stops until a compatible image is deployed. To return to an
older chart, run `helm rollback`, which restores the chart and the image
together. Do not roll back the image alone with `kubectl set image` or an older
`image_ref`, because an image built before that flag and this chart's arguments
no longer match.

### Controller-Manager Network Policy

Set `manager.networkPolicy.enabled=true` to render an ingress-only
NetworkPolicy for the controller-manager pods. It admits:

- the health probe port, 8081;
- the admission webhook port, 9443, when `webhook.enabled` is true;
- the metrics port, when `metrics.enable` is true.

Those ports admit any source. The kube-apiserver calls the admission webhook
from outside the release namespace, and metrics scrapers usually run there too,
so a source restriction would block them. The policy does not restrict health
probes either, because traffic from the kubelet on the pod's own node is not
reliably matched by a NetworkPolicy. In `monolith` mode the policy also admits
the console port (3000) and the inline webhook port (8080) from the release
namespace only.

The policy restricts ingress only. Egress is left to the global template below.

The global `networkPolicy.enabled` template governs ingress and egress for
every component, and it also admits the admission webhook port when
`webhook.enabled` is true. Its egress rules allow:

- TCP 443 and 80 to any destination;
- TCP and UDP 53 to the `kube-system` namespace;
- TCP 6443 to pods in the release namespace;
- TCP 8090 to the Insights pods, when `insights.enabled` is true.

The 6443 rule matches pods in the release namespace only. A managed control
plane whose API server endpoint lies outside the pod network may not match it.
Before enabling the global template on such a cluster, confirm that the
controller-manager can reach the API server under these rules.

Follow-up: make the API-server egress rule configurable, with CIDR blocks and a
port, for managed control planes. Until then, that check is manual.

## Tuning Reconcile Rates

The manager exposes reconcile scheduling as flags (or `manager.reconcile.*`
Helm values — the same names rendered as args). Defaults are tuned for a
~100-app fleet; unset Helm values inherit the binary defaults.

| Helm value (`manager.reconcile.*`) | Flag | Default | Effect |
|---|---|---|---|
| `transientRequeue` | `--application-transient-requeue` | `5s` | In-flight Application states (pending/building/releasing) and the steady-state poll fallback. |
| `sourceResolveTTL` | `--application-source-resolve-ttl` | `1m` | How long a source resolve (git fetch) is reused by the steady-state poll. `0s` resolves every poll; sync triggers bypass the cache. |
| `repoServerTimeout` | `--application-repo-server-timeout` | `1m` | Upper bound on each repo-server call (source resolve, drift render) the Application controller makes. A timed-out call is retried on a later reconcile and never repeated with the local renderer, because the repo server finishes its fetch after the client gives up. Release rendering keeps `repoServer.clientTimeout`. |
| `cacheResyncPeriod` | `--cache-resync-period` | `1h` | Full informer resync. Rarely worth lowering; explicit `RequeueAfter` values drive the real cadence. |
| `maxConcurrentReconciles.application` | `--application-max-concurrent-reconciles` | `8` | Application worker pool. Raise when queue delay grows under a burst. |
| `maxConcurrentReconciles.release` | `--release-max-concurrent-reconciles` | `5` | Release worker pool. |
| `maxConcurrentReconciles.stage` | `--stage-max-concurrent-reconciles` | `3` | Stage worker pool. |
| `maxConcurrentReconciles.pipeline` | `--pipeline-max-concurrent-reconciles` | `3` | Pipeline worker pool. |
| `rateLimit.globalRate` / `globalBurst` | `--reconcile-global-rate` / `--reconcile-global-burst` | `100`/`200` | Fleet-wide reconcile token bucket. `globalRate <= 0` disables reconcile rate limiting entirely. |
| `rateLimit.appRate` / `appBurst` | `--reconcile-app-rate` / `--reconcile-app-burst` | `10`/`20` | Per-application token bucket. |

Precedence and behavior:

- `spec.source.pollInterval` on an Application overrides
  `transientRequeue` for that app's steady-state poll.
- Healthy applications requeue with deterministic jitter in
  `[interval/2, 3*interval/2)` so a fleet created together does not
  requeue in lockstep.
- Rate-limited reconciles requeue at `transientRequeue` (global bucket)
  or `2 * transientRequeue` (per-app bucket).

Watch `controller_runtime_workqueue_queue_duration_seconds` and
`controller_runtime_reconcile_time_seconds` when tuning: sustained queue
delay with idle CPU means raise concurrency; high reconcile latency means
the loop itself is slow, not the pool.

## Sync Waves

Annotate manifests with `paprika.io/sync-wave: "<int>"` (Argo CD's
`argocd.argoproj.io/sync-wave` is also honored) to order sync-phase resources
into waves applied lowest-first. After each wave applies, the controller
waits for its resources to report Healthy before applying the next — a
Deployment must roll out before a later-wave dependent applies. A wave that
never converges fails the release after `hookTimeoutSeconds` (default 300s).
Resources without the annotation apply in wave 0; a malformed wave value
fails the release with a naming error.

## ApplicationSet Rolling Sync

`spec.strategy: {type: RollingSync, rollingSync: {steps: [...]}}` rolls a
template change across generated Applications in ordered, health-gated
batches — Argo CD ApplicationSet progressive sync semantics:

```yaml
spec:
  strategy:
    type: RollingSync
    rollingSync:
      steps:
        - matchLabels: {wave: canary}
          maxUpdate: 1
        - matchLabels: {wave: prod}
          maxUpdate: 25%
```

Each step selects generated apps by `matchLabels` — put
`{{param}}`-interpolated labels in `spec.template.metadata.labels` so steps
can discriminate. A step may only issue updates once every app matched by
earlier steps is at desired state and Healthy. `maxUpdate` accepts an int or
a percentage of matched apps (default 100%). Apps matching no step update in
an implicit trailing step. While a step is gated the set reports a
`RollingSyncGated` condition and requeues on a 10s poll. `type: All` or an
absent strategy keeps the immediate-update default.

## Server-Side Validate

Set `syncOptions.serverSideValidate: true` on a target stage to dry-run
apply every sync-phase document through the apiserver's admission chain
before any real mutation. Webhook rejections and schema violations then fail
the release atomically instead of leaving a half-applied set. It costs one
extra API round trip per document per sync, so it is opt-in. Known
limitation: a CRD and its CRs in the same release cannot validate together
(the CRD must exist for the CR's dry-run to type-check).

## Selective Sync

`SyncResources` re-applies only the named resources of an app's current
release — Argo CD's per-resource sync. `confirm: false` previews: it
validates each selector against `status.resources` and reports `unmatched`
selectors instead of silently narrowing. With `confirm: true` the release
gets `paprika.io/resync` plus a selector payload the release controller
consumes; the apply filters to the selected resources, never full-prunes
(unselected resources aren't in the pass's desired set), and `prune: true`
deletes selected resources that are absent from the desired set. The
selector annotation clears after a successful filtered apply.

## Resource Patching

`ApplyResourcePatch` patches one live resource owned by an application
(`app.paprika.io/managed-by=paprika` + `app.paprika.io/name=<app>` guard —
unmanaged resources are refused). The target must be a managed root of the
application: an entry in the application's `status.resources`, matched on
kind, name and namespace (an empty namespace means the application's
namespace). Kind `Secret` is refused before the target is read. The server
always dry-runs the patch first and returns the resulting manifest plus a
unified diff; `confirm: true` executes the real patch. JSON Patch, merge patch,
and strategic merge are supported. The response `warning` reminds that the
change is outside Git and will be reverted on next sync. The `restart_workload`
MCP tool wraps this for rolling restarts (Deployment/StatefulSet/DaemonSet
only), behind the write confirmation flow.

## Values Validation

The chart validates values at render/install time in two layers:

- `values.schema.json` rejects type errors, bad enums (`deploymentMode`,
  `mode`), out-of-range ports, malformed Go durations, and negative
  rate-limit numbers before anything renders.
- `templates/validate.yaml` fails the render on enabled-but-incomplete
  features: `auth.basic.enabled` without username/passwordHash,
  `auth.oidc.enabled` without issuerURL, and `mcp.enabled` without
  `oauth.clientId`, `oauth.redirectUris`, or `publicURL`.

The invariant both layers protect: **a rendered pod arg must never be a bare
`--flag=`** — an empty value crashes typed flag parsing at container start.
Run the matrix locally before changing arg templates:

```sh
task chart:validate
```

On the binary side, startup validation (`validateControllerTuning`,
`validateCoordinatorConfig`, `validateMode`) rejects values that would wedge
or silently weaken the process — e.g. `--api-max-conns=0` would disable the
connection cap that exists to prevent OOM under connection floods, so it is
rejected rather than tolerated.

## Verifying

### Control-Plane Health

After a rollout, run the control-plane health gate:

```sh
paprika health --fail-on-degraded
# machine-readable:
paprika health -o json
```

The same report is available over MCP as `get_system_health` and over Connect as
`PaprikaService.GetSystemHealth`. It reports the server build, controller-manager
readiness and restarts, authorized application state, reconcile lag
(`metadata.generation` vs `status.observedGeneration`), exhausted release
retries, active releases older than the threshold (default 30 minutes;
`AwaitingApproval` is excluded), and fleet-index readiness.

Exit status is non-zero for `failed`, or for `degraded` with
`--fail-on-degraded`. The raw series behind the report are documented in the
[metrics guide](metrics.md#control-plane-health).

### Application Health

```sh
# All apps
kubectl get applications -n paprika-e2e

# Specific app
kubectl get application <app> -n <ns> -o json | jq '{
  phase: .status.phase,
  health: .status.health,
  oos: .status.outOfSync,
  notSynced: [.status.resources[] | select(.status!="Synced")]
}'
```

Expected: `phase: Healthy`, `health: Healthy`, `outOfSync: null` (or 0),
`notSynced: []`.

### Prunable Resources Preview

```sh
kubectl get application <app> -n <ns> -o json | jq '.status.prunableResources'
```

Shows what would be pruned on the next apply with `syncOptions.prune` enabled.

### Stale Conditions

```sh
kubectl get application <app> -n <ns> -o json | jq \
  '[.status.conditions[] | select(.status=="True" and (.type=="Degraded" or .type=="RolledBack" or .type=="Pending" or .type=="ReleaseRetriesExhausted"))]'
```

Should be empty after recovery.

### Public Endpoints

```sh
curl -fsS -o /dev/null -w '%{http_code}\n' https://www.deephost.benebsworth.com/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' https://www.deephost.benebsworth.com/
```

## Debugging

### Controller Logs

```sh
# Recent logs
kubectl -n paprika-e2e logs deployment/paprika-e2e-controller-manager --since=10m

# Follow logs
kubectl -n paprika-e2e logs deployment/paprika-e2e-controller-manager -f

# Filter for specific app
kubectl -n paprika-e2e logs deployment/paprika-e2e-controller-manager --since=10m | grep -i <app-name>

# Filter for errors
kubectl -n paprika-e2e logs deployment/paprika-e2e-controller-manager --since=10m | grep -iE 'error|panic|failed'
```

### Metrics

The metrics endpoint is HTTP on port 8443 (not HTTPS — the controller uses
`--metrics-secure=false`):

```sh
kubectl -n paprika-e2e port-forward \
  svc/paprika-e2e-controller-manager-metrics-service 8443:8443 &

curl -s http://localhost:8443/metrics | grep paprika_
```

Key metrics for debugging:

- `paprika_out_of_sync{app, namespace}` — current drift count
- `paprika_prunable{app, namespace}` — current prunable count
- `paprika_prune_total{app, namespace, kind}` — prune activity
- `paprika_application_phase_total{application, namespace, phase}` — phase
  transitions

### Retrying a Failed or Parked Release

When a Release fails (for example, a Helm render error or failed first rollout)
or parks after exhausting its automatic retry budget, the Application surfaces:

- `status.synced: false`
- `status.lastReleaseError` with the Release's failure message
- A `RetryNeeded=True` condition describing why a retry is needed
- `status.appliedRevision` and `status.appliedParameters` holding the last
  successfully completed revision and parameter set, kept separate from desired
  `spec.parameters` and `status.sourceRevision` so deploy scripts can fail fast

For branch-tracking Git applications, pushing a fix to the tracked branch (or
updating `spec.source.revision`) automatically re-resolves on the next poll and
supersedes the failed Release. To retry immediately from the CLI or via
`kubectl`:

```sh
# Preferred CLI action (re-resolves source and creates a fresh release or resets retry state):
paprika apps retry <app> -n <ns> --watch

# Equivalent annotation pair (both annotations together force source refresh and reset retry caps):
kubectl -n <ns> annotate application <app> \
  paprika.io/sync="$(date +%s)" paprika.io/manual-sync="$(date +%s)" --overwrite
```

### Inspecting Sync Windows and Forecasts

When an Application shows a `Window blocked` or `Window invalid` badge, inspect
the combined sync-window decision, active rules, merged overlapping block spans,
and bounded forecast of eligible automatic sync intervals via the console
(**Policy → Sync windows**) or CLI:

```sh
# Evaluate the application's target stage over the next 24 hours:
paprika apps sync-windows <app> -n <ns>

# Inspect a specific stage, horizon (up to 168h), or display timezone:
paprika apps sync-windows <app> -n <ns> --stage production --horizon 48h --timezone Australia/Melbourne
```

The evaluator re-evaluates the combined policy at every rule boundary so
`Next Eligible` reflects overlapping blocks rather than the first individual
rule transition (`Next Transition`). Invalid applicable rules fail closed with
the source validation error and emit no fabricated forecast. Sync-window
eligibility is separate from release readiness and does not reserve or promise
execution time; manual overrides still require the separately authorized
`paprika apps sync` / **Sync now** action.

### Previewing and executing scoped pipeline retries

Before retrying a `Failed` or `Skipped` step on a `Failed` Pipeline, inspect
the preserved/rerun/reset impact ledger, step retry budgets, and live Kubernetes
Job/Pod stop-check evidence via the console (**Pipeline Detail → Review retry**)
or CLI:

```sh
# Non-mutating preview of selected step impact and Job/Pod stop checks:
paprika pipelines retry <pipeline> -n <ns> --step <step>

# Execute the scoped retry bound to the previewed UID, generation, RV, and attempt:
paprika pipelines retry <pipeline> -n <ns> --step <step> --yes
```

`GetPipelineRetryPreview` and `RetryStep` share the same validation and
stop-check logic (`internal/engine/workflow_retry.go`). Active, nonterminal,
deleting, or uncertain prior Jobs/Pods block retry. Cancelled Pipelines cannot
be retried in place and require a new Pipeline. Ordinary pipeline step retry is
separate from application candidate verification retry (which creates a new
verification Pipeline under the 32-attempt promotion limit).

### Previewing and executing snapshot-bound rollbacks

Before rolling back a Release, inspect the distinct **Current release** and
**Restore snapshot** identities, retained SHA-256 snapshot digest, resolved
Stage/Cluster target, and per-resource manifest delta via the console
(**Application Detail → Releases → Review rollback**) or CLI:

```sh
# Non-mutating rollback plan preview (controller-selected default target):
paprika apps rollback <release-name> -n <ns>

# Preview restoring an alternate eligible retained snapshot:
paprika apps rollback <release-name> -n <ns> --to-release <prior-release>

# Execute the rollback bound to the reviewed UIDs, snapshot hash, target config, and plan version:
paprika apps rollback <release-name> -n <ns> --yes
```

`GetReleaseRollbackPlan`, `RollbackRelease`, and the release controller share
the exact same selection and binding rules (`internal/engine/rollback_plan.go`).
If the snapshot is deleted/mutated or target Stage/Cluster routing changes
before execution, both the API and controller reject the stale plan before
applying manifests and require a fresh plan review. Rollback is resource-only:
it re-applies retained Kubernetes manifests without creating a new Release CR
and does not implicitly reverse database migrations or external side effects.

### Release Investigation

```sh
# List releases for an app
kubectl get releases.pipelines.paprika.io -n <ns> --sort-by=.metadata.creationTimestamp | grep <app>

# Release conditions
kubectl get releases.pipelines.paprika.io <release-name> -n <ns> -o json | \
  jq '.status.conditions[] | {type, status, reason, message}'

# Release manifest snapshot
kubectl get configmap <snapshot-name> -n <ns> -o json | jq -r '.data["manifests.yaml"]'
```

### RBAC Issues

If apply fails with "attempting to grant RBAC permissions not currently held":

```sh
# Check what the manager can do
kubectl auth can-i <verb> <resource> --as=system:serviceaccount:paprika-e2e:paprika-e2e-controller-manager -n <ns>

# Check the manager's ClusterRole
kubectl get clusterrole paprika-e2e-manager-role -o yaml
```

Extend the chart-managed manager role (`charts/chart/templates/rbac/manager-role.yaml`)
with the exact target permissions. Never add an unrelated cluster-admin binding.

### Drift Investigation

```sh
# What's out of sync
kubectl get application <app> -n <ns> -o json | \
  jq '[.status.resources[] | select(.status!="Synced")]'

# Compare desired vs live for a specific resource
kubectl get <kind> <name> -n <ns> -o json | jq '.spec'

# Check the release's manifest snapshot
kubectl get releases.pipelines.paprika.io <release> -n <ns> -o json | \
  jq '.status.renderedManifestSnapshot'
```

## Rolling Back

### Controller Rollback (Helm)

```sh
helm rollback paprika-e2e -n paprika-e2e
```

### Application Rollback

If a release fails, the application rolls back automatically (if
`onFailure.action: rollback`). To request a rollback of a live release:

```sh
kubectl -n <ns> annotate releases.pipelines.paprika.io <release> \
  paprika.io/rollback-requested="$(date +%s)" --overwrite
```

The controller restores the newest `Complete` (or newest non-`Failed`,
including `Superseded`) release's manifest snapshot, then marks the
release `RolledBack` with `status.rolledBackTo` and spends its automatic
retry budget so it cannot be resurrected by the adopt+resync flow. The
application parks in `ReleaseRetriesExhausted` — still polling the
source and watching release identity, so a new commit or parameter
change un-parks it. See `docs/guides/canary.md` → Rollback for the full
lifecycle.

```sh
# Check previous releases
kubectl get releases.pipelines.paprika.io -n <ns> --sort-by=.metadata.creationTimestamp | grep <app>

# Retry the same identity deliberately (bypasses and resets the retry cap):
kubectl -n <ns> annotate application <app> \
  paprika.io/sync="$(date +%s)" paprika.io/manual-sync="$(date +%s)" --overwrite
```

### Promotion Candidate Review & Guarded Approval

Applications using `spec.trigger.type: Promotion` keep their accepted deployment
visible while verifying or awaiting approval for a new upstream Release. Always
inspect the candidate identity, target configuration fingerprint, and
verification checks before authorizing admission:

```sh
# Read-only candidate review (shows accepted vs candidate, full UIDs, config hashes, checks)
paprika apps promotion inspect checkout -n payments

# Candidate-bound approval (preview first; pass --yes to bind exact release UID & target config)
paprika apps promotion approve checkout -n payments --yes

# Bounded verification retry after a Failed verification (max 32 retries per source release)
paprika apps promotion retry-verification checkout -n payments --yes
```

Candidate promotion approval records `paprika.io/promote` bound strictly to the
reviewed Application UID, spec generation, source Release UID, and desired
target configuration hash. If the candidate or desired target specification
changes before approval or retry, the API rejects the stale review and requires
refreshing the plan. Generic stage `ApproveGate` is a separate operation and
does not stand in for candidate promotion approval. In the console, open the
Application's **Promotion** tab (or click the **Approval required** /
**Promotion failed** header badge) to review accepted versus candidate state
and execute bound approvals or bounded retries.

### Scoped & Fleet-Wide Drift Review

Paprika collects bounded, normalized per-resource field differences using the
same diff normalization and `spec.ignoreDifferences` rules as the diff engine,
distinguishing actionable differences from ignored controller-managed changes
and preserving unreachable or satellite-only targets as `Unknown` rather than
`Aligned`.

```sh
# Inspect normalized field-level drift for one Application
paprika apps drift checkout -n payments

# Review fleet-wide drift across clusters, ignore-rule context, and current-snapshot recurrence
paprika apps drift --all-namespaces
paprika apps drift --all-namespaces --cluster clu-d3 -o json
```

In the console, open **Sync & Diff** (`/dashboard/diff/?view=fleet`) and switch
to **Fleet review** to inspect the cluster alignment matrix, desired versus
observed field changes, existing `ignoreDifferences` exceptions, and operational
ownership. Both the CLI and Fleet review view are strictly read-only; navigate
to **Open resource diff** or **Review scoped exception** to manage ignore rules
or trigger selective sync through the existing guarded owners.

### Rollout Gate Evidence & Durable Decision Receipts

Progressive rollouts record bounded, durable decision receipts on
`Rollout.status.decisionReceipts` (default cap 32 receipts with explicit
eviction and oldest-retained timestamps) whenever automated analysis checks run
or an operator promotes or aborts a rollout. Each check observation carries
typed thresholds, observed values, units, sample and coverage eligibility,
freshness bounds, and explicit authority (`automated_check`, `human_approval`,
or advisory `dry_run`).

Missing, stale, partial, errored, or inconclusive evidence fails closed and
never silently becomes `Pass`. Advisory checks marked `dryRun: true` retain
`dry_run` authority and are recorded without blocking authoritative
progression.

```sh
# Inspect the latest recorded rollout decision receipt and typed check evidence
paprika rollouts evidence checkout-api -n payments

# Inspect a specific retained historical receipt or emit structured JSON
paprika rollouts evidence checkout-api -n payments --receipt rcpt-0-a1b2c3d4
paprika rollouts evidence checkout-api -n payments -o json
```

In the console, open any rollout detail page (`/dashboard/rollouts/detail/?namespace=<ns>&name=<name>`)
to inspect the recorded decision ledger, per-check schematic and freshness
inspector, and retained receipt history. Recorded receipts are read-only
explanations bound to a release revision and policy hash and never authorize a
new action; any advance or abort revalidates live rollout state.

## Target-Aware Deployment Preflight

`PaprikaService.GetDeploymentPreflight` (and `paprika apps preflight`) computes a
read-only, target-aware deployment plan against the application's actual resolved
`Stage` and `Cluster` without applying any changes:

- **Target transport truthfulness**: `apply`, `read`, `verification`, `hooks`,
  `rollout`, and `admission` capabilities are evaluated independently. Satellite
  (`mode: agent`) clusters report `apply=Supported` while keeping `read`,
  `hooks`, `rollout`, and `admission` explicitly `Unsupported` — management-cluster
  live reads are never substituted for a remote or satellite target.
- **Authorized server-side admission (`dryRun=All`)**: runs only against the
  resolved direct target cluster when `--include-admission=true` and the caller
  holds write authorization. Read-only callers still receive live diffs, prune
  classification, and local policy evaluation with `admission=Not checked`.
- **Proposed vs protected prune**: stale resources are classified as
  `Proposed prune` or `Prune protected` (respecting `syncOptions.prune`,
  `paprika.io/prune: "false"`, ownerReferences, `pruneClusterScopedKinds`, and
  effective cluster/stage `managementPolicies`). Declared lifecycle hooks
  (`PreSync`, `PostSync`, `SyncFail`) are partitioned and never executed during
  preflight.
- **Mixed-evidence honesty**: local CEL `Policy` findings stay separate from
  Kubernetes server-side admission, and passing admission checks never suppress
  an unsupported required hook or an enforced local policy failure. Every plan
  is bound to its candidate `content_hash`, `config_hash`, target identity, and
  expiry timestamp (`No changes applied`).

```sh
# Preview a read-only deployment plan for the application's active stage
paprika apps preflight checkout -n production

# Preview a specific stage or candidate release without running dryRun=All admission
paprika apps preflight checkout -n production --stage staging --include-admission=false

# Emit structured JSON with plan ID, hashes, capabilities, resource plan, and blockers
paprika apps preflight checkout -n production -o json
```

In the console, open any application and select the **Preflight** tab
(`/dashboard/application/?namespace=<ns>&name=<name>&tab=preflight`) to inspect
capabilities, proposed prunes, local policy findings, evidence, and export the
plan snapshot.

## Deployment Execution Journal

Enable `executionJournal.enabled=true` in Helm values (or pass
`--execution-journal-dir=<path>` directly) to activate Paprika's append-oriented
durable execution journal (`internal/journal`):

- **Monolith mode (`deploymentMode: monolith`)**: `controller-manager` owns the
  single-writer PVC (`helm.sh/resource-policy: keep`, `strategy: Recreate`) and
  mounts `--execution-journal-dir=/var/lib/paprika/journal` directly.
- **Split mode (`deploymentMode: split`)**: a single-replica `api-server`
  (`apiServer.replicas: 1`) owns the journal store (backed either by a
  `ReadWriteOnce` PVC or by a gzip-compressed Kubernetes ConfigMap mirror via
  `executionJournal.persistence.enabled=false` +
  `executionJournal.kubernetesStore.enabled=true` /
  `--execution-journal-k8s-configmap=<name>`) and serves an authenticated
  cluster-internal ingest route (`POST /internal/journal/events` on `:8082`,
  protected by a dedicated Secret-backed bearer token isolated from satellite
  dispatch and never exposed via `Ingress`/`HTTPRoute`). `controller-manager`
  pods (including sharded StatefulSets) forward terminal `Pipeline` runs via
  `--execution-journal-url` and `--execution-journal-token-file` with atomic
  server-side `RunNumber` assignment and idempotent retries.
- **Zero-PVC ConfigMap mirror (`executionJournal.kubernetesStore.enabled=true`)**:
  mirrors `<dir>/events.jsonl`, `<dir>/gaps.jsonl`, and `<dir>/meta.json` into a
  single namespace ConfigMap (`events.jsonl.gz`, `gaps.jsonl.gz`, `meta.json`,
  capped at `768 KiB` compressed safely beneath etcd's `1 MiB` ceiling) using
  `retry.RetryOnConflict` optimistic updates. On startup, the store hydrates its
  local working directory (`emptyDir`) from the ConfigMap before loading disk
  records—preserving durable run history across pod restarts and node
  rescheduling on clusters without dynamic block-storage volume quotas.
- **Durable storage & crash recovery**: events append with `fsync` to
  `<dir>/events.jsonl` alongside `<dir>/gaps.jsonl` and `<dir>/meta.json` (up to
  `5000` retained events / `30d` by default, compacting oldest entries forward
  and updating `retention_horizon_unix_ms` and `evicted_count`). If a crash
  leaves a truncated trailing line, startup recovery quarantines the corrupt
  line under `<dir>/quarantine/`, rewrites the log atomically, and records an
  explicit `corrupt_tail_quarantined` gap rather than guessing missing history.
- **Causal & timing honesty**: every event receives a server-monotonic
  `ingestion_seq`, distinct `occurred_at_unix_ms` and `recorded_at_unix_ms`, and
  explicit `out_of_order` / `delayed` markers; duplicate `event_id` deliveries
  are idempotent no-ops. Raw bearer tokens, URL credentials, secret values, and
  private keys are scrubbed on ingress before writing to disk.
- **Retention-aware links & #235 receipts**: terminal facts survive after live
  `Release`/`Job`/`Pipeline` objects are garbage-collected; each referenced
  object is probed live and labeled `Retained` or `No longer retained`. Rollout
  gate evidence links to `#235` typed decision receipts without duplicating them.
- **Live feeds**: when enabled, `GetDeploymentExecutionJournal`,
  `ListSourceEvents`, `ListPipelineRuns`, and `GetPipelineRun` serve authorized,
  cursor-paginated durable records; when disabled, all four report
  `DATA_STATE_NOT_CONFIGURED` honestly.

```sh
# Inspect durable execution history for an application or specific release
paprika apps journal checkout -n production --release rel-281

# Filter by recent time window or emit structured JSON
paprika apps journal checkout -n production --since 24h -o json
```

In the console, open any application and select the **Journal** tab
(`/dashboard/application/?namespace=<ns>&name=<name>&tab=journal`) to inspect
the read-only chronological event ledger, recorder gaps, resource retention
states, and typed fact inspector.

## Common Issues

### "connection refused" on webhook

The Knative serving webhook is down. Check:

```sh
kubectl get pods -n knative-serving
kubectl get endpoints webhook -n knative-serving
```

### "attempting to grant RBAC permissions not currently held"

The paprika manager's ClusterRole doesn't have the permissions the chart's
ClusterRole grants. Extend `charts/chart/templates/rbac/manager-role.yaml`.

### "unknown field" on kubectl apply

The cluster CRD predates the new field. Apply the updated CRD first:

```sh
kubectl apply -f config/crd/bases/pipelines.paprika.io_applications.yaml
```

### Pruned resources not being deleted

Prune is opt-in. Check that the Application has `syncOptions.prune: true`:

```sh
kubectl get application <app> -n <ns> -o json | jq '.spec.syncOptions'
```

### Metrics endpoint not responding

The metrics endpoint is HTTP on port 8443, not HTTPS. Use
`http://localhost:8443/metrics` after port-forwarding.


## Controller OOM while resolving a large Git source

A healthy API and a running repo-server do not establish that an application
source is advancing. Inspect the controller container’s restart count and last
termination reason when a source-sync annotation leaves the old release active.
On Omega, BrandBrain’s Git pack indexing exceeded the inherited test controller
limit of 768Mi and repeatedly terminated the controller with `OOMKilled`.
A repo-server render timeout can also fall back to indexing in the controller.

`deploy/omega-values.yaml` reserves 2Gi and 500m CPU for the manager, allows 3Gi
and two cores, and places it on the existing 8Gi core pool. Keep the smaller
4Gi nodes and the dedicated search pool out of that placement. This is an Omega
override; kind test values and other deployment components remain unchanged.

Before a resource recovery, inspect node allocation and actual usage. Render
the existing Helm release with its saved values and the Omega overrides, compare
the complete object inventory, and server-validate the changed Deployment. Apply
through Helm at the intended image, then verify its node, resources, readiness,
restarts, application source revision and actual deployed commit. Do not clear
Git caches or restart the repo-server as a substitute for fixing a memory cap.

## Multi-Application Release-Train Version-Set Plans

Teams coordinating candidate versions across multiple Applications can save and
review project-scoped version-set plans via the **Release trains** console view
(`/dashboard/release-trains/`) or the `paprika plans` CLI:

```sh
# Preview a draft version set against live state without saving:
paprika plans review train-2026.11 -n production --project commerce \
  --apps checkout,payments,inventory \
  --compat checkout:payments=compatible:"API v2 schema verified"

# Save a pinned version-set revision (or refresh a drifted plan into rev+1):
paprika plans save train-2026.11 -n production --project commerce \
  --apps checkout,payments,inventory \
  --compat checkout:payments=compatible:"API v2 schema verified" \
  --expected-revision 0

# List or inspect saved plans and check for live pin drift / constituent blockers:
paprika plans list -n production --project commerce
paprika plans get train-2026.11 -n production --project commerce
```

Version-set plans enforce strict planning-only semantics:

- **Pinned identities & drift detection**: Each saved revision pins member
  `Application`/`Release` UIDs, source revisions, image identities, target
  configuration hashes, owners, and observation times. Live candidate
  replacement, config changes, or ApplicationSet membership changes mark the
  plan stale and require refreshing into a new revision (`expected-revision`
  optimistic concurrency prevents silent overwrites).
- **Observed vs. declared relationships**: Observed promotion triggers
  (`spec.trigger.from`) and ApplicationSet `RollingSync` step/batch ordering
  remain clearly separated from manually declared compatibility assumptions.
  Unresolved references, dependency cycles, and `unknown`/`incompatible`
  assumptions block Ready state and never flatten to Ready.
- **Owner-supplied RollingSync context**: Current `RollingSync` steps,
  `maxUpdate`, active step, and `waitingFor` are surfaced read-only directly
  from the owning `ApplicationSet`; plans do not create a second wave engine or
  edit generated Applications.
- **Planning only**: Plans offer save, review, export, and deep links into each
  member's Overview, Promotion, Preflight, and Journal workflows only. They do
  not provide "Deploy all", group approval, atomic multi-application release, or
  collective rollback.

## Investigation Runbook Evidence Checklists

Finding playbooks can be tracked as durable, versioned evidence-linked
checklists under the **Runbook** tab of any Application
(`/dashboard/application/?namespace=<ns>&name=<app>&tab=runbook`) or through
`paprika apps runbook`:

```sh
# Create a versioned runbook checklist for an Application:
paprika apps runbook create checkout -n production --project payments \
  --title "Runbook evidence checklist" \
  --step "Confirm impact" \
  --step "Identify release" \
  --step "Compare cohorts" \
  --step "Evaluate rollback" \
  --step "Verify recovery"

# Run a bounded, read-only diagnostic read (reuses Investigator permissions):
paprika apps runbook diagnose checkout <checklist-id> -n production --step-id step-03

# Attach immutable evidence and record separate human operator attestation:
paprika apps runbook attach checkout <checklist-id> -n production \
  --step-id step-03 --source svc-checkout --summary "Candidate error rate 6.2% vs 0.4% baseline"
paprika apps runbook attest checkout <checklist-id> -n production \
  --step-id step-01 --note "Confirmed customer-facing impact"
```

Runbook checklists preserve four strict safety boundaries:

- **Separate states**: Observed verification (`Pending`, `In progress`,
  `Verified`, `Blocked`, `Failed`), human operator attestation (`Not attested`,
  `Attested`, `Rejected`), and linked operational actions stay strictly
  distinct.
- **Immutable proof with honest staleness**: Attached evidence retains its
  `source`, `window`, `revision`, and `capturedAt` verbatim. If the live
  Application advances revision or exceeds the freshness threshold, the proof is
  marked stale without silently refreshing or overwriting recorded evidence.
- **Bounded diagnostic reads**: Explicit diagnostic checks invoke the existing
  authorized `Investigate` registry and return candidate evidence for explicit
  attachment.
- **No command runner or approval bypass**: Steps requiring owner approval stay
  `Blocked` until resolved and cannot be marked `Verified` from the checklist;
  operational actions link out to maintained Paprika workflows only.

## Capacity Scenario Planner

Compare live cluster or fleet capacity against retained historical aggregate
demand and declared reserve/growth assumptions via Board **06 · Capacity:
scenario planner** on any cluster detail view
(`/dashboard/clusters/detail/?namespace=<ns>&name=<cluster>`) or through
`paprika clusters capacity`:

```sh
# Compare baseline capacity and a +20 vCPU scenario with 20% reserve and 5 vCPU/wk linear growth:
paprika clusters capacity mel-prod -n production --reserve 20 --growth 5 --add 20

# Evaluate memory headroom using aggregate p99 over a 14-day window:
paprika clusters capacity mel-prod -n production --resource memory --statistic p99 --window-hours 336 --reserve 20 --growth 16 --add 64

# Compare fleet-wide aggregate capacity across authorized clusters:
paprika clusters capacity -o json
```

Capacity scenarios enforce strict operational truthfulness:

- **Distinct quantities**: Live `allocatable`, live `requested`, live
  `current used`, and historical `aggregate demand` (`p95`/`p99`/`p50` computed
  from the aggregate-demand time series, never summed from per-host percentiles)
  stay strictly separated.
- **Explicit history contract**: Demand statistic, cluster/node population,
  history interval, sampling cadence, and sample coverage are always reported.
- **Recalculated reserves & assumption labels**: Changing allocatable capacity
  recalculates the reserve and usable boundary for every scenario (for example,
  `100 vCPU` at `20%` reserve gives `80 vCPU` usable; adding `20 vCPU` gives
  `120 vCPU` allocatable and `96 vCPU` usable). Crossings are labelled declared
  linear assumptions, never forecasts.
- **Honest missing/incompatible history**: When historical aggregate observations
  are missing, below the minimum sample/coverage threshold, or incompatible
  (mixed cadences or non-finite values), dependent projections are disabled
  without converting missing values to zero while live allocatable and usable
  reserve boundaries remain visible.
- **No schedulability or scaling claims**: Aggregate headroom does not prove pod
  schedulability (node fragmentation, taints, affinity, and PDB constraints stay
  separate). HPA behavior depends on readiness, missing-metric handling, and
  stabilization windows, and no provisioning or scaling writes occur.

## Saved Investigation Casebooks

Capture immutable investigation evidence alongside separate editable notes under
the **Casebook** tab of any Application
(`/dashboard/application/?namespace=<ns>&name=<app>&tab=casebook`) or through
`paprika apps casebook`:

```sh
# Save a new immutable evidence snapshot for an Application:
paprika apps casebook capture checkout -n production --project payments \
  --title "Checkout release investigation" --window-minutes 12

# List or reopen a saved casebook verbatim without refreshing captured evidence:
paprika apps casebook list checkout -n production --project payments
paprika apps casebook get checkout <case-id> -n production

# Append typed editable notes (observation, explanation, or next-action) using expected-revision safety:
paprika apps casebook note checkout <case-id> -n production \
  --kind explanation --body "Release changes in the checkout path may be contributing."

# Run a separate live comparison under your own permissions without modifying the saved capture:
paprika apps casebook compare checkout <case-id> -n production
```

Investigation casebooks enforce five strict integrity boundaries:

- **Immutable captures vs. editable notes**: Captured metric observations,
  traces, investigator findings, bounds, units, revisions, and content digests
  are immutable once saved. Editable narratives and notes (`Observation`,
  `Candidate explanation`, `Next action`) evolve across revisions with
  optimistic concurrency (`expected_revision`) and never alter the capture.
- **Explicit partial captures**: Unavailable signals (for example, logs when the
  log source was unreachable at capture time) are saved explicitly as
  `Not captured` with their reason (`Saved partial snapshot`) rather than
  appearing as zero logs or no errors.
- **Non-destructive live comparison**: **Compare with current** creates a
  separate read-only live observation and never refreshes or overwrites saved
  evidence.
- **Bounds, redaction & schema compatibility**: Captures bound evidence items
  and series observations with explicit truncation markers, redact bearer tokens
  and secrets before persistence, and reopen incompatible future schema versions
  safely in read-only fallback mode.
- **Authorization isolation**: Sharing or viewing a saved casebook never
  broadens live telemetry or provider authorization; current comparisons run
  strictly under the caller's own permissions.

## Incident Replay (Known Then vs. Event History)

Inspect historical incident timelines backed by immutable investigation casebook
captures under the **Replay** tab of any Application
(`/dashboard/application/?namespace=<ns>&name=<app>&tab=replay`) or through
`paprika apps replay`:

```sh
# Replay what Paprika actually knew at 09:46:00 UTC from a saved casebook capture:
paprika apps replay checkout-api -n production --case-id <case-id> \
  --mode known-then --at 2026-11-11T09:46:00Z

# Switch to retrospective Event history to inspect source occurrence order and arrival lag:
paprika apps replay checkout-api -n production --case-id <case-id> \
  --mode event-history --at 2026-11-11T09:46:00Z
```

Incident replay enforces strict temporal and capture truthfulness:

- **Three distinct clocks**: Source event time (`occurred_at`), OTel collector
  observation time (`collector_observed_at`), and Paprika receipt/availability
  time (`paprika_received_at`) are stored and rendered separately. Collector
  `ObservedTimestamp` is never relabeled as Paprika receipt.
- **No future leakage in Known then**: Records become visible in **Known then**
  only at or after their `paprika_received_at` timestamp (for example, a timeout
  occurring at `09:44:00` and received at `09:46:00` is excluded at `09:45:00`
  and visible at `09:46:00`). When availability timestamps are absent on a
  capture, **Known then** is disabled rather than inventing receipt times.
- **Retrospective Event history with late-arrival labels**: **Event history**
  places records by `occurred_at` and explicitly tags records that arrived later
  with their lag and receipt timestamp.
- **Per-signal gaps & paused-first controls**: Missing intervals belong strictly
  to the affected signal track (never implying all tracks are missing or
  smoothing across gaps). Replay starts paused with keyboard/button discrete
  event stepping (**Previous event** / **Next event** / accessible slider) and
  never alters live production state.





