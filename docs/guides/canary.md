# Canary Deployments

Paprika supports progressive canary rollouts by shifting traffic between stable and canary service backends in discrete steps. The operator integrates with Istio VirtualServices or Gateway API HTTPRoutes.

## How It Works

1. A `Stage` defines `canary.steps` as a list of traffic weights (percentages).
2. The operator shifts weight at each step — either by patching the configured
   traffic router, or by re-rendering the chart with the injected
   `canaryWeight` parameter (see "Chart-rendered weights" below).
3. Step N waits **N × `intervalSeconds`** after the previous step was applied
   — soaks get longer as traffic increases. A leading `0` step reproduces a
   "stage behind 0% traffic" soak: fallback serves 100% while the candidate
   converges.
4. If `analysis` checks are configured, they must all pass before the next
   step; a failure marks the release `Failed` and no further step is applied.
   With `analysis.rollbackOnFail: true` or `onFailure.action: rollback`, all
   traffic goes back to the stable service and the previous release's manifest
   snapshot is restored. With neither, traffic stays at the last step's weight
   for you to look into. A check marked `dryRun: true` is recorded and never
   stops the release.
5. Each step is also gated on the rendered workloads converging
   (`progressDeadlineSeconds`) — an unpullable image or crashloop blocks
   advance and eventually fails the release.
6. The final step (usually `100`) promotes the canary to full traffic.

## Canary Configuration

A canary config is defined on an `Application` (default) or on an individual `Stage` (override):

```yaml
canary:
  steps:
    - 10
    - 25
    - 50
    - 100
  intervalSeconds: 120
  analysis:
    intervalSeconds: 30
    rollbackOnFail: true
    checks:
      - type: http
        url: http://my-app-canary/status
        successThreshold: "99"
        timeoutSeconds: 5
        requestCount: 10
```

- `steps` — traffic weight percentages applied in order.
- `intervalSeconds` — minimum wait between steps; prevents watch-event-driven fast-forward.
- `analysis` — optional automated checks that run during the canary.

## Traffic Routers

### Istio VirtualService

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Stage
metadata:
  name: my-app-prod
  namespace: paprika-system
spec:
  name: prod
  ring: 3
  templates:
    - my-app-template
  canary:
    steps:
      - 10
      - 50
      - 100
    intervalSeconds: 120
  trafficRouter:
    provider: istio
    istio:
      virtualService: my-app-vs
      routes:
        - primary
      hosts:
        - my-app.example.com
      stableService: my-app-stable
      canaryService: my-app-canary
```

### Gateway API HTTPRoute

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Stage
metadata:
  name: my-app-prod
  namespace: paprika-system
spec:
  name: prod
  ring: 3
  templates:
    - my-app-template
  canary:
    steps:
      - 5
      - 25
      - 50
      - 100
    intervalSeconds: 60
  trafficRouter:
    provider: gateway-api
    gatewayApi:
      httpRoute: my-app-route
      stableService: my-app-stable
      canaryService: my-app-canary
```

If `stableService` or `canaryService` are omitted, the operator derives names from the release.

### Chart-rendered weights (no `trafficRouter`)

`ApplicationPromotionStage` (the inline `spec.stages[]` on `Application`)
cannot express `trafficRouter` — that field only exists on standalone Stage
CRs. For Application-managed apps, render the weight into the chart instead:
during canary steps Paprika injects `features.canary.enabled=true` and
`canaryWeight=<step>` into the template render. If the chart maps
`canaryWeight` into its HTTPRoute (or Service/ingress) backend weights, the
entire ramp works with no router config. Gate the template on
`features.canary.enabled` — the final promotion render omits it, so the
steady-state render must produce `100/0`. See the flaggr-api chart for a
working example (`deploy/kubernetes/chart/templates/httproute.yaml`).

## Release Identity — what spawns a Release

A release's identity is `sourceHash + sourceRevision + stage name + merged
parameters`. Only changes to those inputs spawn a new release:

- Chart/source **content** changes spawn a release. Git source hashes are
  `<commit>:<dirHash>` and only the content segment is compared — commits
  outside the watched path do NOT churn releases.
- Parameter changes (e.g. an `image.digest` bump) spawn a release.
- Stage spec changes (steps, checks, intervals) do NOT — the materialized
  Stage CR updates in place and the next release picks them up.
- Reverting parameters to a previous combination collides with that older
  release's name: it is adopted and resynced (a fresh canary of the old
  release — self-heal semantics, not an instant switch).

## Analysis Checks

Analysis checks validate canary health before advancing to the next weight.

### HTTP checks

```yaml
analysis:
  checks:
    - type: http
      url: http://my-app-canary/metrics
      httpHeaders:
        Accept: application/json
      successThreshold: "95"
      timeoutSeconds: 5
      requestCount: 20
```

### Pod metric checks

```yaml
analysis:
  checks:
    - type: podMetrics
      metric: restartRate
      podSelector: app.kubernetes.io/name=my-api,app.kubernetes.io/component=api
      threshold: "3"
      windowSeconds: 300
    - type: podMetrics
      metric: errorRate
      podSelector: app.kubernetes.io/name=my-api,app.kubernetes.io/component=api
      threshold: "0.01"
      windowSeconds: 300
```

- `podSelector` (label selector) is **required** — pods are listed in the
  namespace of the resource under analysis (release/rollout/analysisrun),
  not the operator namespace. Target the candidate pods specifically.
- Supported metrics: `errorRate`, `restartRate`. `latencyP99` is declared
  but has no metrics backend — it **fails closed** rather than silently
  passing, as do a missing `podSelector` and a selector matching zero pods.
- A `restartRate` check is a cheap way to catch crashlooping candidates
  that still answer HTTP health checks between restarts.

### Results and observability

Each analysis cycle persists a `CanaryAnalysis` status condition on the
Release (e.g. `4/4 checks passed; failed: name: reason`), emits a
`CanaryAnalysis` Kubernetes event (Warning on failure), and increments
`paprika_analysis_check_total{release, namespace, check_type, result}`.
Check `kubectl describe release <name>` / `.status.conditions` after a
rollout to audit what actually ran.

## Full Example

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: paprika-system
spec:
  source:
    type: helm
    chart:
      repo: https://charts.example.com
      name: my-app
      version: 1.2.3
  strategy: Canary
  syncPolicy: Auto
  parameters:
    image.tag: v1.2.3
  stages:
    - name: dev
      ring: 1
    - name: staging
      ring: 2
    - name: prod
      ring: 3
      canary:
        steps:
          - 10
          - 50
          - 100
        intervalSeconds: 180
        analysis:
          intervalSeconds: 30
          rollbackOnFail: true
          checks:
            - type: http
              url: http://my-app-canary/health
              successThreshold: "99"
              timeoutSeconds: 5
              requestCount: 10
---
apiVersion: pipelines.paprika.io/v1alpha1
kind: Stage
metadata:
  name: my-app-prod
  namespace: paprika-system
spec:
  name: prod
  ring: 3
  templates:
    - my-app-template
  trafficRouter:
    provider: istio
    istio:
      virtualService: my-app-vs
      stableService: my-app-stable
      canaryService: my-app-canary
```

Apply and watch:

```sh
kubectl apply -f canary-app.yaml
kubectl get application my-app -n paprika-system -w
```

The `status.canaryWeight` and `status.canaryStepIndex` fields show the current rollout state.

## Rollback

Annotate a non-terminal release to roll it back (the application needs
`onFailure.action: rollback` — or trigger automatically via
`analysis.rollbackOnFail`):

```sh
kubectl -n <ns> annotate releases.pipelines.paprika.io <release> \
  paprika.io/rollback-requested="$(date +%s)" --overwrite
```

What happens:

1. The controller picks the newest `Complete` release, else the newest
   non-`Failed` release **including `Superseded`** — a superseded
   release's `status.renderedManifestSnapshot` is its steady-state
   render, which is exactly what gets restored.
2. That snapshot is re-applied (traffic returns to its steady state).
3. The rolled-back release is marked `RolledBack` with
   `status.rolledBackTo` set, and its automatic retry budget is spent —
   the application cannot adopt and auto-resync it (which would
   resurrect the very canary being stopped).
4. The application parks in `ReleaseRetriesExhausted` / `RolledBack`,
   still polling the source and watching release identity: a new commit
   or a parameter change starts a fresh release flow. A spec change that
   produces a different release identity is never held back by the cap.
5. `paprika.io/manual-sync` on the Application bypasses and resets the
   retry cap for deliberate operator retries.

Always qualify the resource: `releases.pipelines.paprika.io` — a bare
`kubectl get release` may resolve to a different CRD on clusters with
multiple release kinds installed.

## Canary steps on a Rollout

A `Rollout` with the `Canary` strategy moves through `steps` by itself, each
waiting for its own `duration`. When `analysis` is set, on the strategy or on a
step, the checks have to pass before the canary leaves the step. A failure holds
it there with phase `Degraded`, at the same pods and traffic, and the checks run
again every 30 seconds.

**Promote** (console, `paprika rollouts promote`, or the `promote_rollout` tool)
skips the rest of the current step, its checks included, and moves on by one
step. From the last step it finishes the rollout. **Abort** sends all traffic
back to the old version and scales its pods up again. A `Rolling` rollout has no
steps or checks to skip, so promoting one is refused.

### Holding a Rollout

A hold keeps a `Rollout` where it is, with its pods and its share of traffic,
while you look into something:

```sh
paprika rollouts hold checkout-api -n payments --reason "error rate looks odd"
paprika rollouts hold checkout-api -n payments --duration 30m
paprika rollouts resume checkout-api -n payments
```

The console's **Hold** and **Resume** buttons and the `hold_rollout` and
`resume_rollout` agent tools do the same. While a rollout is held:

- It moves no further and its checks don't run. The time it stands still is not
  counted against the current step, so a step with four minutes left still has
  four minutes left when you resume.
- **Abort** works at once and ends the hold. **Promote** is refused until you resume.
- A hold with a duration lifts by itself.

The hold is kept in the `paprika.io/hold` annotation, apart from the manifest, so
a sync doesn't undo it. A rollout paused by `spec.paused: true` is resumed by
changing the manifest. Holds apply to `Rollout` resources; a Stage's own `canary`
steps have none, so abort or roll back the release instead.

## Blue-Green Deployments, Preview Service & Fast Switchback

In addition to weighted Canary steps, Paprika's `Rollout` CRD (`rollouts.paprika.io/v1alpha1`)
supports **Blue-Green** deployments with revision-pinned Active and Preview
Services, fail-closed pre-promotion analysis, and instant post-promotion
switchback.

### How Blue-Green works in Paprika

1. **Revision-pinned Services**: `RolloutReconciler` stamps every managed pod
   template with `rollouts.paprika.io/revision` and points `activeService` and
   `previewService` directly at the active and candidate ReplicaSet revisions.
   Traffic cutover and rollback flip Service selectors atomically with zero pod
   recreation.
2. **Preview verification before cutover**: when a new template revision arrives,
   Paprika scales the Preview ReplicaSet (to `previewReplicaCount` or full
   `replicas`) behind `previewService` while `activeService` remains untouched.
3. **Fail-closed pre-promotion analysis**: when `blueGreen.analysis` is
   configured, Paprika evaluates all checks against the ready Preview ReplicaSet
   before allowing promotion. Pending or failing checks block
   `autoPromotionSeconds` fail-closed and keep live traffic on the active
   ReplicaSet.
4. **Warm standby & fast switchback**: after cutover, the previous active
   ReplicaSet stays warm as `status.previousActiveRS` for
   `scaleDownDelaySeconds`. If an issue appears after promotion, operators can
   trigger an immediate **Fast switchback** from the console's
   **Blue-Green Preview & Cutover** board (`BlueGreenPreviewBoard`) or via CLI
   before the scale-down window elapses.

### Blue-Green Rollout example

```yaml
apiVersion: rollouts.paprika.io/v1alpha1
kind: Rollout
metadata:
  name: checkout-api
  namespace: payments
spec:
  # Deployment to take the pod template from. Leave the name out to use the template below.
  target:
    kind: Deployment
  replicas: 3
  template:
    metadata:
      labels:
        app: checkout-api
    spec:
      containers:
        - name: api
          image: ghcr.io/example-org/checkout-api@sha256:<digest>
          ports:
            - containerPort: 8080
  strategy:
    type: BlueGreen
    blueGreen:
      activeService: checkout-api-active
      previewService: checkout-api-preview
      previewReplicaCount: 3
      autoPromotionSeconds: 300
      scaleDownDelaySeconds: 600
      analysis:
        checks:
          - type: http
            url: http://checkout-api-preview.payments.svc.cluster.local/healthz
            successThreshold: "100"
            timeoutSeconds: 5
            requestCount: 5
```

### Operating Blue-Green from the CLI and Console

```sh
# List rollouts and inspect active/preview services and warm switchback windows
paprika rollouts list -n payments

# Preview or execute promotion from PreviewService to ActiveService
paprika rollouts promote checkout-api -n payments
paprika rollouts promote checkout-api -n payments --yes

# Preview or execute instant switchback to warm PreviousActiveRS
paprika rollouts switchback checkout-api -n payments
paprika rollouts switchback checkout-api -n payments --yes
```

`paprika rollouts switchback` fails closed if the rollout is not `BlueGreen` or
if `scaleDownDelaySeconds` has already drained `PreviousActiveRS`. Inspect typed
gate evaluations and durable receipts read-only at any time with
`paprika rollouts evidence checkout-api -n payments`.
