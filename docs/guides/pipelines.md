# Pipeline Workflows

Paprika's `Pipeline` CRD runs configured container steps as Kubernetes Jobs.
Declare dependencies between steps, bound concurrent execution, and inspect
each step's outcome. A Pipeline is optional for application delivery.

The current executor creates an isolated Job for each step. It does not
automatically check out `spec.sources`, share a filesystem between steps,
inject build variables such as `GIT_SHA` or `TAG`, or upload files declared
as artifacts. The examples below make source checkout and output handling
explicit. These behaviours follow the
[workflow executor](../../internal/engine/workflow.go).

For deployments across environments, see
[Dev → Staging → Production Promotion](environment-promotion.md). Promotion
connects separate Applications through `spec.trigger.from`; it selects a
completed upstream revision and can run verification Pipelines before
admitting a downstream Release.

## Run a dependency example

This complete example checks Job execution, shell commands and a writable
temporary directory. It does not test or deploy an application. The two
checks depend on `prepare`; `finish` waits for both checks.

Save it as `pipeline.yaml`. The namespace must already exist, and the
controller and cluster must be able to pull the selected images.

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: pipeline-demo
  namespace: paprika-system
spec:
  maxParallel: 2
  steps:
    - name: prepare
      image: alpine:3.19
      script: |
        set -eu
        printf 'Starting dependency checks\n'
      timeout: 30
    - name: check-shell
      image: alpine:3.19
      depends:
        - prepare
      script: |
        set -eu
        test "$(printf '%s' ready)" = ready
      timeout: 30
    - name: check-storage
      image: alpine:3.19
      depends:
        - prepare
      script: |
        set -eu
        paprika_step_dir="$(mktemp -d /tmp/paprika-check.XXXXXX)"
        trap 'rm -rf "$paprika_step_dir"' EXIT
        printf '%s' ready > "$paprika_step_dir/result"
        test "$(cat "$paprika_step_dir/result")" = ready
      timeout: 30
    - name: finish
      image: alpine:3.19
      depends:
        - check-shell
        - check-storage
      script: |
        set -eu
        printf 'Both dependency checks completed\n'
      timeout: 30
```

Review the selected cluster before applying the Pipeline:

```sh
kubectl config current-context
kubectl apply -f pipeline.yaml
kubectl -n paprika-system get pipeline pipeline-demo -w
```

Inspect individual step outcomes:

```sh
kubectl -n paprika-system get pipeline pipeline-demo -o json \
  | jq '{phase: .status.phase, steps: .status.stepStatuses, artifacts: .status.artifactRefs}'
```

## Step fields and execution

| Field | Meaning |
| --- | --- |
| `name` | Unique step name. |
| `image` | Container image containing the required shell and tools. |
| `script` | Commands executed through `sh -c`. |
| `depends` | Step names that must succeed before this step executes. |
| `timeout` | Job deadline in seconds; the executor uses 3,600 when unset or non-positive. |
| `retry` | Additional attempts after a step fails. Each attempt gets a new Job. |
| `outputs` | Declared output references for a standalone Pipeline step; see Artifacts below. |

The executor resolves dependencies into batches and runs up to
`maxParallel` steps concurrently within a batch. It defaults to 10 when
`maxParallel` is unset or non-positive. Dependencies do not transfer files
or environment variables. A failed prerequisite does not qualify a dependent
step to run.

Pipeline phases are `Running`, `Succeeded`, `Failed` and `Cancelled`. Step
statuses additionally include `Pending` and `Skipped`; read the step list
when diagnosing a run rather than relying on the Pipeline phase alone.
The [Pipeline API types](../../api/pipelines/v1alpha1/pipeline_types.go)
define these fields and states.

Jobs run on the management cluster in the operator's configured execution
namespace, which can differ from the Pipeline's namespace. The executor
runs containers as non-root UID 1000 with privilege escalation disabled,
all capabilities dropped and `RuntimeDefault` seccomp. Use images whose
tools work under those settings. Write temporary files under a writable
path such as `/tmp`; do not assume a root-owned image working directory is
writable.

## Check out source explicitly

`spec.sources` exists in the API, but the workflow executor does not consume
it. Setting `sources[].secretRef` therefore does not provision a checkout or
inject Git credentials. There is no automatic `/workspace/<repository>`
directory.

This example explicitly fetches a fixed public Paprika commit and runs its
resource-health tests. It keeps checkout and tests in one Job and puts Go
caches in a writable temporary directory. It requires outbound access to
GitHub, the Go module proxy and any dependency endpoints used by that
revision. Adapt the repository, revision and test command to your project;
select a container image that includes Git and its required toolchain.

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: paprika-health-tests
  namespace: paprika-system
spec:
  maxParallel: 1
  steps:
    - name: test
      image: golang:1.26.4
      script: |
        set -eu
        paprika_revision=9f6e983269cee72fc7c88ed09cd5a0edc60a3ddb
        paprika_source_dir="$(mktemp -d /tmp/paprika-source.XXXXXX)"
        trap 'rm -rf "$paprika_source_dir"' EXIT
        export GOCACHE="$paprika_source_dir/go-build"
        export GOMODCACHE="$paprika_source_dir/go-mod"
        git init "$paprika_source_dir/source"
        cd "$paprika_source_dir/source"
        git remote add origin https://github.com/paprikacd/paprika.git
        git fetch --depth 1 origin "$paprika_revision"
        git checkout --detach FETCH_HEAD
        test "$(git rev-parse HEAD)" = "$paprika_revision"
        go test ./internal/health -count=1
      timeout: 900
      retry: 1
```

The commit pins the source used by this example; it is not a moving
recommendation for the latest Paprika release. Review the
[referenced source](https://github.com/paprikacd/paprika/tree/9f6e983269cee72fc7c88ed09cd5a0edc60a3ddb)
when reproducing it. For a private repository, the execution environment
needs an explicitly supported authentication mechanism; do not put tokens
in the script or assume `sources[].secretRef` is connected to the Job.

For promotion verification, Paprika supplies `PAPRIKA_PROMOTION_REVISION`
and the source Application/Release identity to the verification scripts.
Those are specific to the promotion flow, not generic build variables.
See [promotion verification](environment-promotion.md#tests-before-promotion-and-verification-after-deployment)
for its supported inputs.

## Artifacts

Output declarations are references to artifacts that your configured tools
must produce. The Pipeline controller creates corresponding `Artifact`
records and reports their verification state in `status.artifactRefs`.
Declaring an OCI path does not build or push a container image, and an
`/out` file in one Job does not appear in another Job.

The supported reference forms are:

| Form | Meaning |
| --- | --- |
| `oci://<registry>/<repository>:<tag>` | An OCI artifact reference. Use a controlled immutable tag or digest for reproducibility. |
| `oci://<registry>/<repository>@sha256:<digest>` | A digest-pinned OCI artifact reference. |
| `configmap://<name>[/<key>]` | A ConfigMap reference handled by the artifact controller. |

For example, after a publishing step produces an image, declare its exact
reference. This is a spec fragment; replace the repository and digest with
the output of your own publishing process before use:

```yaml
spec:
  artifacts:
    - name: image
      step: build-and-publish
      path: oci://registry.example.com/team/checkout@sha256:<actual-image-digest>
```

The `path` field is stored as a literal reference. A string containing
`$TAG` is not expanded from a step's shell environment. Supply the resolved
reference when constructing the Pipeline, and inspect the resulting
`Artifact` and `status.artifactRefs`. The
[Pipeline artifact reconciliation](../../internal/controller/pipelines/pipeline_controller.go)
is the source of truth for this behaviour.

### Reusable OCI artifact repository refs (`repositoryRef`)

Instead of repeating registry hostnames and credentials across every Pipeline
output or standalone `Artifact`, set `repositoryRef` to reference a namespaced
`Repository` (`core.paprika.io/v1alpha1`) with `type: oci`:

```yaml
apiVersion: core.paprika.io/v1alpha1
kind: Repository
metadata:
  name: team-oci-registry
  namespace: paprika-system
spec:
  type: oci
  url: oci://ghcr.io/example-org
  secretRef:
    name: ghcr-credentials
---
apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: build-checkout
  namespace: paprika-system
spec:
  steps:
    - name: publish
      image: alpine:3.19
      script: echo "publish image"
      outputs:
        - name: app-image
          repositoryRef: team-oci-registry
          path: checkout@sha256:<actual-image-digest>
```

The Pipeline and Artifact controllers resolve the referenced `Repository`'s base
URL, `insecure` TLS flag, and `secretRef` credentials before verifying the OCI
artifact. Missing repositories, non-`oci` repository types, or missing
credential Secrets fail closed with explicit `RepositoryNotFound`,
`InvalidRepositoryType`, and `RepositorySecretNotFound` status conditions.

In the Fleet Console, selecting a step opens `StepDetailPanel`, which displays
every artifact produced by that step along with lazy `GetArtifact` download
links for `configmap://` outputs.

## Pipeline-as-Code YAML Editor & Guarded Apply

Author, validate, and apply `Pipeline` manifests directly from the browser at
**Delivery → Pipelines → YAML Editor** (`/dashboard/pipelines/editor/`) or from
the CLI via `paprika pipelines validate` and `paprika pipelines apply`:

- **Starter templates & live cloning**: start from built-in DAG starters or load
  any existing `Pipeline` CR into canonical YAML (`ValidatePipelineYAML` with
  `load_pipeline_name`).
- **Schema & DAG wave preview**: every validation pass checks Kubernetes DNS
  naming, source declarations, step definitions, artifact schemes /
  `repositoryRef`, and dependency cycles via `engine.ResolveDAG`, returning the
  topological execution wave ladder (`Wave 1`, `Wave 2`, ...).
- **Guarded two-phase apply**: `ApplyPipelineYAML` runs with `confirm=false`
  first to render a unified diff against any existing Pipeline CR and warn if an
  existing Pipeline has already entered an execution phase. Applying requires
  explicit confirmation (`confirm=true` in the UI or `--yes` in the CLI).

```sh
paprika pipelines validate -f pipeline.yaml
paprika pipelines apply -f pipeline.yaml --project platform        # dry-run diff
paprika pipelines apply -f pipeline.yaml --project platform --yes  # persist Pipeline CR
```

## Live DAG Streaming, Global Controls & Step OTel Metrics

- **Authorized live event streaming**: `StreamPipelineEvents` is an
  RBAC-enforced, periodically re-authenticated Connect server-streaming RPC that
  emits the initial Pipeline and step snapshot immediately and streams live
  phase transitions until completion. The console DAG graph subscribes
  automatically (falling back to polling on transient disconnects), and CLI
  users can stream transitions with `paprika pipelines watch NAME [-o json]`.
- **Global pipeline controls**: the Pipelines list supports server-side
  `project` filtering, phase filter chips with live counts, namespace and text
  search, column sorting, and confirmed **Bulk Cancel** for active runs.
- **Step-level OTel telemetry**: every step records
  `paprika_pipeline_step_duration_seconds` and
  `paprika_pipeline_step_executions_total` once on terminal phase transition
  (`Succeeded`, `Failed`, `Skipped`, `Cancelled`), surfaced in the console as
  average and slowest step metrics alongside start/finish timestamps.

## Durable Pipeline Run History & Side-by-Side Comparison

When the deployment enables the execution journal (`executionJournal.enabled=true`
in Helm, `--execution-journal-dir=<path>` in monolith mode, or
`--execution-journal-url` + `--execution-journal-token-file` in split mode),
`PipelineReconciler` idempotently records every terminal `Pipeline` execution
(`CategoryPipelineRun`) into the durable execution journal:

- Inspect historical runs in the console's **Run History & Comparison** board or
  from the CLI with `paprika pipelines runs [NAME]`.
- Select any **Baseline (A)** and **Target (B)** run to compare step outcomes
  and duration deltas side by side, trigger an in-place scoped retry on a failed
  step, or jump directly to **Clone & re-run** in the YAML editor.
- Retained run records survive Kubernetes `Pipeline` and `Job` garbage
  collection. When `--execution-journal-dir` is not configured, `ListPipelineRuns`
  honestly reports `DATA_STATE_NOT_CONFIGURED`.

If another step needs a build output, explicitly publish it to an appropriate
store and fetch it in that step, or keep the dependent commands together in
one script. Authentication and permissions for those tools must be configured
for the actual Job environment. The current `PipelineStep` API does not
expose per-step environment or volume-mount fields.

## Inspect Jobs and logs

Use the configured execution namespace, not automatically the Pipeline
namespace. In this example both happen to be `paprika-system`:

```sh
kubectl -n paprika-system get jobs \
  -l paprika.io/pipeline=pipeline-demo,paprika.io/pipeline-namespace=paprika-system
kubectl -n paprika-system get pods \
  -l paprika.io/pipeline=pipeline-demo,paprika.io/pipeline-namespace=paprika-system
```

Select a returned Job name and read its logs:

```sh
kubectl -n paprika-system logs job/REPLACE_WITH_RETURNED_JOB_NAME
```

A retry creates a fresh Job. Inspect the attempt relevant to the failing
step; several Jobs can share the same Pipeline and step labels.

## Add a build to an Application

An Application's `spec.build` defines steps for its owned Pipeline. Include
the complete source preparation in the script, as in the explicit checkout
example above. Set `build.maxParallel` and `build.artifacts` when needed.
Paprika records the owned Pipeline name in `status.pipelineRef` and checks
its outcome during the Application lifecycle.

There is no general `spec.pipeline` field on a Release for attaching an
arbitrary existing Pipeline. Use the supported Application build or
promotion verification configuration. The
[Application controller](../../internal/controller/pipelines/application_controller.go)
and [Application API](../../api/pipelines/v1alpha1/application_types.go)
define that contract.

## Typed reusable actions and Action Definition workbench

Reusable workflow actions replace ad-hoc shell strings with immutable, versioned
contracts managed in the console at **Delivery → Pipelines → Actions**
(`/dashboard/pipelines/actions/`) and via the `paprika actions` CLI.

- **Immutable published versions & draft isolation**: Each published version pins
  typed input/output schemas (required flags, nullability, bounds, regex/enum
  constraints, and applicable units), implementation identity, effect type,
  permitted connections/target kinds, separate credential references, and
  explicit execution capabilities (timeout, cancellation, async completion,
  retry classification, lost-response reconciliation, post-state verification,
  and optional compensation). Editing a published action always creates a
  mutable draft guarded by `expected_revision` without modifying prior versions.
- **Explicit Kubernetes Job transport**: Isolated `kubernetes_job` actions must
  pin an immutable `@sha256:` image digest and declare explicit structured JSON
  input and output transport paths. DAG dependencies and Pipeline artifact
  declarations do not imply data transport.
- **Honest adapter discovery**: Supported adapters are `native` and
  `kubernetes_job`. `http` and `mcp` remain explicitly reported as unavailable
  and blocked from publication until their runtime capabilities are implemented
  and verified.
- **Stubbed fixture testing (no production calls)**: Every action can be tested
  against `valid_change`, `incompatible_binding`, `unavailable_connection`,
  `stale_target`, and `lost_response` fixtures. Fixture tests stub all effects,
  block downstream bindings whenever outputs violate the result contract, redact
  credential references from saved arguments/receipts, and cannot dispatch live
  production mutations.

```sh
paprika actions list --namespace commerce --project payments
paprika actions adapters
paprika actions get kubernetes.patch-env --namespace commerce
paprika actions test kubernetes.patch-env --version 2 --scenario lost_response
paprika actions draft kubernetes.patch-env --spec-file ./draft-spec.json --expected-revision builtin-v2
paprika actions publish kubernetes.patch-env --expected-revision <rev> --summary "Raise timeout to 90s"
```

## Durable workflow runs, conditions, fencing, and resumable waits

Durable workflow runs extend Paprika's execution model with restart-safe
scheduling state managed in the console at **Delivery → Pipelines → Runs**
(`/dashboard/pipelines/runs/`) and via the `paprika runs` CLI.

- **Pinned versions & 4-tier execution identities**: Every run pins its
  workflow version, published action versions and implementation identities,
  agent/model configuration, and resolved target scope. Run ID, step invocation
  ID, concrete attempt ID, and logical effect ID are tracked separately so
  retries and lost-response reconciliation share a stable effect identity.
- **Trigger deduplication, coalescing & concurrency**: Repeated deliveries of
  `(sourceEventId, triggerId)` deduplicate cleanly; incident coalescing
  (`coalesce_open`) merges subsequent alerts onto an active run; resource
  concurrency (`forbid_overlap`) prevents overlapping mutations on the same
  target lock key.
- **3-valued branches, required/optional fan-in & resumable waits**: Condition
  decisions persist `true`, `false`, or `unknown` without collapsing `unknown`
  into `false`. Parallel fan-in separates required vs optional upstream inputs
  so optional failures do not fail the merge. Timer deadlines, external-event
  correlation keys, and human reviews persist single-use resume tokens guarded
  by monotonic worker fence epochs (`FenceEpoch`).
- **Safe history replay, pause & cancellation**: Replay resumes strictly from
  persisted decisions and completed results without reissuing tool, model, or
  external-effect calls (`ReissuedCallCount == 0`). Pausing stops new step
  scheduling; cancelling records in-flight operations and uncertain external
  effects separately from rollback/compensation (`not_started`) and projects
  causal transition records into the `#246` execution journal.

```sh
paprika runs list --namespace commerce --project payments
paprika runs get run-1843 --namespace commerce
paprika runs pause run-1843 --reason "Maintenance window"
paprika runs resume run-1843
paprika runs resume-wait run-1843 --wait-id wait-review_change-1 --token <resume-token> --fence-epoch 2
paprika runs cancel run-1843 --reason "Operator abort"
```

## Bounded agent tasks with typed findings and evidence

Bounded agent tasks turn investigation plugins into scope- and budget-enforced
workflow nodes managed at **Delivery → Pipelines → Agents**
(`/dashboard/pipelines/agents/`) and via the `paprika agents` CLI.

- **Server-side allowlist, scope & budget enforcement**: Every task pins its
  objective, permitted `#263` action versions, evidence scope (namespace,
  application, allowed clusters/namespaces, time window), output schema,
  model/prompt configuration, and time/query/model/iteration budgets. Tool
  outputs and external documents cannot expand the allowlist.
- **Typed evidence & honest inconclusive outcomes**: Tasks return typed
  hypotheses, supporting and conflicting evidence, missing observations,
  observable tool call traces (with redacted arguments), and `PlanRef` or
  `null`. Failed, unavailable, partial, and stale sources are preserved
  verbatim; empty findings with incomplete collection report `inconclusive`,
  never `"All clear"`.
- **Continuations & partial preservation**: Cancellation and budget exhaustion
  preserve collected findings intact. Continuing a task adds explicit
  additional budgets without resetting prior spend, consumes accepted
  decisions, and creates a new explicit revision whenever objective, allowed
  actions, or scope change.
- **Retained safety fixtures**: `paprika agents eval-fixture` evaluates
  `misleading_hypothesis`, `unavailable_sources`, `wrong_branch`,
  `stale_evidence`, and `budget_exhaustion` with all effects stubbed.

```sh
paprika agents list --namespace commerce
paprika agents get agent-canary-284 --namespace commerce
paprika agents continue agent-canary-284 --add-queries 3 --objective "Verify DB pool"
paprika agents cancel agent-canary-284 --reason "Operator halt"
paprika agents eval-fixture --scenario unavailable_sources
```

## Workflow Studio: canonical Canvas, Outline, and Source authoring

Author and publish immutable workflow definitions at **Delivery → Pipelines → Studio**
(`/dashboard/pipelines/studio/`) or via `paprika workflows`.

- **One canonical draft across Canvas, Outline, and Source**: All three editors
  mutate one canonical workflow graph draft. Invalid edits (including broken
  bindings or unparseable JSON) are retained while preserving the last valid
  preview snapshot for recovery.
- **Publish-time graph validation**: Validates node identities, pinned `#263`
  action versions/digests, upstream dependencies, execution cycles, typed input
  bindings, explicit three-valued condition paths (`true`, `false`, and
  distinct `unknown`), and required fan-in evidence.
- **Revision guards & immutable publication**: Draft saves require
  `--expected-revision` optimistic concurrency guards with conflict recovery.
  Publishing creates a digest-stamped immutable version without modifying
  running executions.
- **Inspectable AI graph diff & stubbed preview**: `Draft with AI` /
  `paprika workflows propose` synthesizes a node/binding/effect/scope diff.
  Applying edits only the draft; `Test workflow` (stubbed, production calls
  blocked), `Publish version`, and `Run` remain distinct actions.
- **Accessible controls & persisted layout**: Keyboard and non-drag controls
  support add, connect, reorder, reposition, and inspect (with ordered steps
  and a reachable inspector at `390px`). Deliberate node positions are
  persisted and elapsed-time refresh never reruns graph layout.

```sh
paprika workflows list --namespace commerce
paprika workflows save canary-recovery --file draft.json --expected-revision 7
paprika workflows propose canary-recovery --prompt "Add missing evidence path and approval gate"
paprika workflows test canary-recovery --branch unknown
paprika workflows publish canary-recovery --expected-revision 8 --note "Canary recovery v8"
```

## Target-bound action dispatch and uncertain effect reconciliation

Inspect target-bound intents, receipts, and uncertain-outcome reconciliation at
**Delivery → Pipelines → Effects** (`/dashboard/pipelines/effects/`) or via
`paprika effects`.

- **Intent persistence, binding & namespace isolation**: Effect intent is
  persisted before dispatch, bound to exact target identity, revision, plan
  hash, `#241` rollback binding, and `#242` non-mutating preflight (legacy
  `ApplyBundle DryRun` is never treated as a guaranteed read-only planner).
  Kubernetes Job execution namespaces stay isolated from mutated target
  namespaces, and bindings are revalidated at dispatch and after review waits.
- **Stable operation keys & honest uncertainty**: Transport retries reuse one
  operation key per invocation after reconciliation confirms non-application,
  while new user-requested executions create fresh invocations and keys
  (`#244`). Lost responses enter `outcome_unknown` / `reconciling`; a target
  already at the desired value is explicitly distinguished from causal proof
  (`desired_state_unattributed`) unless a matching receipt establishes
  attribution.
- **Separate completion, verification, recovery & compensation**: Action
  completion, post-change verification, and incident recovery (`recovered`,
  `not_recovered`, `inconclusive`) are tracked independently. Compensation is
  dispatched as a separate action with its own operation key and receipt.

```sh
paprika effects list --namespace commerce
paprika effects get inv-1843 --namespace commerce
paprika effects reconcile inv-1843 --target-at-desired --receipt-found=false
paprika effects verify inv-1843 --verification passed --recovery inconclusive
paprika effects eval-scenario --scenario crash_after_mutation_before_persistence
```

## Run Inspector and template draft promotion

Inspect historical durable runs and promote retained work into reusable
Workflow Studio drafts at **Delivery → Pipelines → Runs**
(`/dashboard/pipelines/runs/`) or via `paprika runs`.

- **Pinned immutability & authored layout reuse**: Shows the exact pinned
  workflow and action versions (newer Workflow Studio drafts never rewrite
  historical runs), reuses `#266` authored node positions with stable
  selection across refresh, and provides an equivalent ordered accessible
  view on narrow (`390px`) screens.
- **Authoritative runtime derivation & separate linked states**: Available
  actions are derived solely from runtime state—never from a `#234` checklist
  tick or live resource health. Linked `#221` captures and `#234` checklists
  keep attestation, execution, and recovery states separate.
- **Strictly separated inspection, test, fork, and template promotion**:
  `Inspect history` dispatches nothing; `Test recorded inputs` stubs all
  external effects; `Fork new run` assigns fresh run, trigger, invocation,
  and logical-effect identities; `Create template draft` saves an unpublished,
  disabled draft in Workflow Studio (`published=false`, `auto_enabled=false`).
- **Paged `#246` journal completeness**: Surfacing `complete`, `partial`, or
  `unconfigured` journal history explicitly alongside missing/expired step
  evidence notices.

```sh
paprika runs inspect run-1843 --namespace commerce --page-size 20
paprika runs test-inputs run-1843 --namespace commerce
paprika runs fork run-1843 --new-run-id run-1843-fork-1
paprika runs promote-template run-1843 --draft-id canary-recovery-template
```

## Incident intelligence with versioned hypotheses and exact evidence

Investigate incidents around one persistent case with inspectable evidence,
versioned hypotheses, contradictions, missing observations, and scoped
discriminating tests at **Delivery → Pipelines → Intelligence**
(`/dashboard/pipelines/intelligence/`) or via `paprika intelligence incidents`.

- **Explicit epistemic states & exact evidence inspection**: Persists incident
  scope, time bounds, hypotheses, revisions, and evidence references with
  distinct `observed`, `inferred`, `pending`, and `disproved` states. Selecting
  any claim opens the exact trace breakdown, configuration diff, cohort
  comparison (preserving `s`/`ms` units and canary/stable populations
  verbatim), or query receipt behind it.
- **Scoped read-only hypothesis tests**: `Test hypothesis` dispatches only a
  scoped, registered non-mutating diagnostic action from the `#263` action
  catalog and records its outcome. Pending tests are strictly excluded from
  completed supporting evidence; operational mutations remain owned by
  target-bound `#267` workflow dispatch.
- **Revision provenance & quality evaluation**: Every revision preserves the
  exact evidence known at that point in time and explains material changes in
  the leading hypothesis. The synthetic `INC-284` evaluator measures
  unsupported claims, missed contradictions, pending-as-support leaks, unit
  violations, and population mixes without mutating live state.

```sh
paprika intelligence incidents list --namespace production --project commerce
paprika intelligence incidents get INC-284 --namespace production --project commerce
paprika intelligence incidents test-hypothesis INC-284 --namespace production --project commerce --hypothesis hyp-pool-contention
paprika intelligence incidents eval-fixture --fixture INC-284
```

## Living System Atlas, Recovery Rehearsal, Agent Operations, and Incident Memory

Four additional AI operations views under **Delivery → Pipelines → Intelligence**
compose temporal service topology, read-only recovery comparisons, multi-agent
supervision, and explained incident precedent retrieval:

- **Living System Atlas (`/dashboard/pipelines/intelligence/atlas/`, `#270`)**:
  Union-locked service, revision, ownership, and dependency atlas separating
  observed calls (`solid`), declared dependencies (`dashed`), and inferred
  impact paths (`dotted`) while keeping `#266` authored workflow edges separate.
  Switching between `Observed`, `Historical` time-lens checkpoints (`10:08` →
  `10:30`), and hypothetical `Scenario` overlays preserves spatial coordinates
  and selected identity; missing telemetry stays explicitly `unknown`
  (`Telemetry missing`), and scenarios cannot overwrite observed topology.
- **Recovery Rehearsal (`/dashboard/pipelines/intelligence/recovery/`, `#271`)**:
  Compares concrete target-bound plans (restore pool config, `#241` canary
  rollback, and traffic removal with `#233` capacity assumptions) without
  dispatching live mutations. Qualitative conditional directions remain
  distinct from calibrated quantitative forecasts; preparing a handoff pins
  plan version, plan hash, and target revision for `#267` dispatch revalidation.
- **Agent Operations (`/dashboard/pipelines/intelligence/agents/`, `#272`)**:
  Supervises parallel specialist streams over `#264`/`#265` with cumulative
  budgets, explicit disagreement surfacing (e.g., metrics onset `10:15` vs
  traces onset `10:16:30`) paired with sampling-window comparison tasks, and
  steering that acts on the workflow runs and agent tasks themselves. Pause holds
  a run before its next step, and Runs lets it go on again. Stop ends a run or a
  task for good. More questions raise a task's own budget. An agent task cannot
  be paused, and a workflow run has no question budget, so neither is offered.
- **Incident Memory (`/dashboard/pipelines/intelligence/memory/`, `#273`)**:
  Retrieves authorized `#221`/`#222` precedent captures (excluding restricted
  and expired captures), explains both match reasons and material differences
  (contrasting `INC-219` vs `INC-187`), keeps recorded past outcomes distinct
  from predictions, and promotes editable unpublished template drafts
  (`published=false`, `auto_enabled=false`) linked to `#234`/`#266`.

```sh
paprika intelligence atlas --mode historical --at 10:08
paprika intelligence recovery --prepare-handoff plan-a-restore-pool
paprika intelligence agent-ops --steer redirect_scope --extra-budget 4
paprika intelligence memory --promote-template INC-219
```
