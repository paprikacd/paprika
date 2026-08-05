# VKE Rightsizing Evidence Implementation Plan

> **For agentic workers:** REQUIRED: Use superpowers:subagent-driven-development (if subagents available) or superpowers:executing-plans to implement this plan. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build and run a read-only VKE workload profiler that produces an approved per-controller, per-container sizing and ownership matrix without changing any workload, scheduler setting, or Vultr resource.

**Architecture:** A temporary operator-side Go command reads Kubernetes Core, Apps, Batch, and Metrics APIs through the existing OIDC kubeconfig, appends privacy-bounded five-minute samples to local NDJSON, and analyzes them offline. The analyzer uses a conservative maximum-across-Ready-replicas series, exact coverage and cohort rules, deterministic P95/P99 sizing policy, explicit short-lived/throttling blocks, and a reviewed ownership policy to render the Phase A Markdown matrix.

**Tech Stack:** Go 1.26, Cobra, Kubernetes client-go/API/metrics/component-helpers v0.36.2, YAML policy, NDJSON, Go `testing`, omega VKE Metrics API.

**Design spec:** `docs/superpowers/specs/2026-08-05-vke-selective-binpacking-design.md`

**Hard boundary:** This plan ends at human approval of the evidence matrix. It must not edit application charts or Paprika Applications, change requests/limits or placement, cordon/drain nodes, run Terraform apply, or call a Vultr write endpoint. Those actions require a separate Phase B plan based on the approved matrix.

---

## File Structure

### Profiler domain and collection

- Create `internal/vkeprofile/model.go`: versioned sample, controller/container identity, usage, declared resources, effective Pod request, placement, and warning types.
- Create `internal/vkeprofile/owner.go`: ReplicaSet-to-Deployment and Job-to-CronJob resolution with direct-owner fallback.
- Create `internal/vkeprofile/owner_test.go`: exact owner-resolution and ambiguity tests.
- Create `internal/vkeprofile/resources.go`: quantity conversion, regular/init/sidecar inventory, and effective scheduler-request projection.
- Create `internal/vkeprofile/resources_test.go`: Pod request semantics and unknown-resource tests.
- Create `internal/vkeprofile/reader.go`: paginated typed Core, Apps, Batch, and Metrics API GET-only adapter.
- Create `internal/vkeprofile/reader_test.go`: pagination, second-page failure, Metrics failure, and HTTP verb tests.
- Create `internal/vkeprofile/collector.go`: controller-template inventory, Pod/metrics projection, node-capacity projection, and privacy allowlist.
- Create `internal/vkeprofile/collector_test.go`: fake-client collection, scaled-to-zero/inactive controllers, partial Pod metrics, and privacy tests.
- Create `internal/vkeprofile/ndjson.go`: versioned bounded writer/reader and file validation.
- Create `internal/vkeprofile/ndjson_test.go`: round-trip, truncation, mixed-schema, and limit tests.

### Analysis and reporting

- Create `internal/vkeprofile/policy.go`: YAML policy schema, exact workload classification, ownership, floors, and limit policy.
- Create `internal/vkeprofile/policy_test.go`: complete/unique match and invalid-policy tests.
- Create `internal/vkeprofile/analyze.go`: cohorts, per-container time series, coverage, nearest-rank percentiles, and drain-gate summaries.
- Create `internal/vkeprofile/analyze_test.go`: replica, restart, template-change, coverage, and percentile tests.
- Create `internal/vkeprofile/sizing.go`: deterministic sizing rules and blocked-reason projection.
- Create `internal/vkeprofile/sizing_test.go`: rounding, floors, decrease cap, under-requesting, throttling, memory, and short-job tests.
- Create `internal/vkeprofile/report.go`: deterministic inventory and Markdown matrix output.
- Create `internal/vkeprofile/report_test.go`: golden report, escaping, coverage, and no-secret tests.
- Create `internal/vkeprofile/fit.go`: conservative two-core-plus-search scheduler-fit projection.
- Create `internal/vkeprofile/fit_test.go`: taint, placement, anti-affinity, capacity, and unsupported-constraint tests.
- Create `internal/vkeprofile/testdata/*`: small sanitized Kubernetes and NDJSON fixtures plus golden reports.

### Operator command and evidence

- Create `cmd/vke-profiler/main.go`: process entrypoint only.
- Create `cmd/vke-profiler/root.go`: shared dependencies, kubeconfig loading, and root command.
- Create `cmd/vke-profiler/inventory.go`: live inventory and exact policy/matrix comparison.
- Create `cmd/vke-profiler/collect.go`: bounded collection loop and explicit resume.
- Create `cmd/vke-profiler/validate.go`: evidence metadata, digest, coverage, and complete-window validation.
- Create `cmd/vke-profiler/report.go`: latest-complete-window report generation.
- Create `cmd/vke-profiler/root_test.go`: root flags, kubeconfig, context, and secret-safe output tests.
- Create `cmd/vke-profiler/inventory_test.go`: inventory policy/matrix comparison and preflight tests.
- Create `cmd/vke-profiler/collect_test.go`: collection, cancellation, deadline, and resume tests.
- Create `cmd/vke-profiler/validate_test.go`: digest, integrity, coverage, and complete-window tests.
- Create `cmd/vke-profiler/report_test.go`: report window and output-path tests.
- Create `cmd/vke-profiler/e2e_test.go`: built-binary smoke test against a fake paginated Kubernetes API.
- Create `cmd/vke-profiler/fixtureclock_disabled.go`: production clock provider excluded from E2E-tag builds.
- Create `cmd/vke-profiler/fixtureclock_enabled.go`: deterministic clock provider compiled only with the `vke_profiler_e2e` tag.
- Create `config/vkeprofile/omega.yaml`: reviewed live workload class, placement class, owner repository/path, and limit-policy mapping; no credentials.
- Create `docs/operations/VKE-RIGHTSIZING.md`: operator runbook for collection, report generation, raw-data cleanup, and approval boundary.
- Create `docs/operations/vke-sizing-matrix-2026-08.md`: generated and reviewed Phase A evidence matrix.
- Create `docs/operations/vke-sizing-matrix-2026-08.approval.md`: post-review human approval record containing the matrix commit SHA.
- Modify `.gitignore`: explicitly ignore `/artifacts/vke-profile/`.
- Modify `go.mod` and `go.sum`: add version-aligned `k8s.io/metrics` and `k8s.io/component-helpers`.
- Modify `Makefile`: add focused profiler build and test targets.

## Chunk 1: Read-Only Profiler and Evidence Capture

### Task 1: Define the versioned sample and safe NDJSON boundary

**Files:**
- Create: `internal/vkeprofile/model.go`
- Create: `internal/vkeprofile/ndjson.go`
- Create: `internal/vkeprofile/ndjson_test.go`
- Modify: `.gitignore`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing NDJSON contract tests**

Define tests that construct one `Sample` with two Pods and assert:

- `schema_version` is required and exactly `1`;
- UTC observation time, collection-generation digest, and collection duration round-trip;
- only the explicitly modeled header, controller-template inventory, hashed
  replica key, container observation, effective Pod request, node capacity,
  allowlisted topology, and warning fields serialize;
- fields named or containing `secret`, `token`, `env`, `annotation`, `image`, `command`, `args`, `log`, `label`, or `payload` do not occur in the serialized descriptor/JSON keys;
- a zero quantity remains present while missing metrics remain absent;
- a trailing partial line is rejected, mixed schema versions are rejected, and a file over the configured byte limit is rejected;
- the writer refuses symlinks and existing files with group/other permission
  bits, uses a no-follow open plus post-open `fstat`, validates existing content
  before append, and rejects a line before writing when it would cross the byte
  limit.

Use a test helper that walks JSON keys recursively rather than relying on substring matches in values.

- [ ] **Step 2: Run the focused test and verify red**

Run:

```bash
rtk go test ./internal/vkeprofile -run 'Test(NDJSON|SamplePrivacy)' -count=1
```

Expected: FAIL on undefined `Sample`, `OpenWriter`, and `ReadSamples` symbols.

- [ ] **Step 3: Implement the minimal model and reader/writer**

Define focused types. Keep wire integers in millicores and bytes so analysis never reparses display strings:

```go
const SampleSchemaVersion = 1

type Quantity struct {
    MilliCPU    *int64 `json:"milli_cpu,omitempty"`
    MemoryBytes *int64 `json:"memory_bytes,omitempty"`
}

type WorkloadRef struct {
    Namespace      string `json:"namespace"`
    ControllerKind string `json:"controller_kind"`
    ControllerName string `json:"controller_name"`
}

type SampleHeader struct {
    ClusterUID          string    `json:"cluster_uid"`
    IntervalSeconds    int64     `json:"interval_seconds"`
    NamespaceScope     []string  `json:"namespace_scope"`
    CollectionStartedAt time.Time `json:"collection_started_at"`
    CollectionEndsAt    time.Time `json:"collection_ends_at"`
}

type DeclaredContainer struct {
    Name     string   `json:"name"`
    Type     string   `json:"type"`
    Requests Quantity `json:"requests"`
    Limits   Quantity `json:"limits"`
}

type NodeRequirement struct {
    Key      string   `json:"key"`
    Operator string   `json:"operator"`
    Values   []string `json:"values,omitempty"`
}

type SchedulingProjection struct {
    RequiredNodeTerms      [][]NodeRequirement `json:"required_node_terms,omitempty"`
    ReferencedTopologyKeys []string            `json:"referenced_topology_keys,omitempty"`
    ToleratesSearch        bool                `json:"tolerates_search"`
    RequiresDistinctHost   bool                `json:"requires_distinct_host"`
    HasPersistentVolume    bool                `json:"has_persistent_volume"`
    UnsupportedRequired    []string            `json:"unsupported_required,omitempty"`
    SoftConstraintWarnings []string            `json:"soft_constraint_warnings,omitempty"`
}

type ContainerObservation struct {
    Workload       WorkloadRef `json:"workload"`
    ReplicaKey     string      `json:"replica_key"` // SHA-256 of Pod UID
    ContainerName  string      `json:"container_name"`
    ContainerType  string      `json:"container_type"` // regular, restartable_init, init
    TemplateDigest string      `json:"template_digest"`
    Ready          bool        `json:"ready"`
    Usage          Quantity    `json:"usage"`
    Requests       Quantity    `json:"requests"`
    Limits         Quantity    `json:"limits"`
    RestartCount   int32       `json:"restart_count"`
    LastReason     string      `json:"last_reason,omitempty"`
    NodeName       string      `json:"node_name"`
    NodePool       string      `json:"node_pool"`
}

type PodSchedulerRequest struct {
    Namespace      string   `json:"namespace"`
    ReplicaKey     string   `json:"replica_key"`
    Workload       WorkloadRef `json:"workload"`
    Effective      Quantity `json:"effective"`
}

type ControllerObservation struct {
    Workload       WorkloadRef         `json:"workload"`
    TemplateDigest string              `json:"template_digest"`
    Desired        int32               `json:"desired"`
    Ready          int32               `json:"ready"`
    Containers     []DeclaredContainer `json:"containers"`
    PodLevelRequests Quantity           `json:"pod_level_requests"`
    Overhead          Quantity           `json:"overhead"`
    Scheduling     SchedulingProjection `json:"scheduling"`
    ShortLived     bool                `json:"short_lived"`
}

type NodeObservation struct {
    Name        string            `json:"name"`
    Pool        string            `json:"pool"`
    Allocatable Quantity          `json:"allocatable"`
    Topology    map[string]string `json:"topology,omitempty"`
    Ready       bool              `json:"ready"`
}

type Sample struct {
    SchemaVersion            int                    `json:"schema_version"`
    Header                   SampleHeader           `json:"header"`
    ObservedAt               time.Time              `json:"observed_at"`
    CollectionGeneration    string                 `json:"collection_generation"`
    CollectionDurationMillis int64                  `json:"collection_duration_millis"`
    Containers               []ContainerObservation `json:"containers"`
    Controllers              []ControllerObservation `json:"controllers"`
    PodSchedulerRequests     []PodSchedulerRequest  `json:"pod_scheduler_requests"`
    Nodes                    []NodeObservation       `json:"nodes"`
    WarningCodes             []string               `json:"warning_codes,omitempty"`
}
```

`OpenWriter(path, maxBytes)` must create with `0600` through
`unix.Open(..., O_NOFOLLOW|O_APPEND|O_CREAT, 0600)`, immediately `fstat` the
descriptor, reject non-regular files or any existing mode where
`mode.Perm()&0077 != 0`, validate
all existing lines, and append exactly one newline-terminated JSON object per
successful sample. Marshal the pending line and check `currentSize+len(line)`
before any write. `ReadSamples` must validate every line and enforce a default
256 MiB raw-file bound.

- [ ] **Step 4: Add the evidence directory ignore rule**

Append exactly:

```gitignore
/artifacts/vke-profile/
```

Test with `rtk git check-ignore artifacts/vke-profile/probe.ndjson`.

- [ ] **Step 5: Run tests and commit**

Run:

```bash
rtk gofmt -w internal/vkeprofile/model.go internal/vkeprofile/ndjson.go internal/vkeprofile/ndjson_test.go
rtk go test ./internal/vkeprofile -run 'Test(NDJSON|SamplePrivacy)' -count=1
rtk git diff --check
```

Expected: PASS. Commit:

```bash
rtk git add .gitignore internal/vkeprofile/model.go internal/vkeprofile/ndjson.go internal/vkeprofile/ndjson_test.go
rtk git commit -m "feat(vke): define safe profiling sample format"
```

### Task 2: Resolve exact workload ownership

**Files:**
- Create: `internal/vkeprofile/owner.go`
- Create: `internal/vkeprofile/owner_test.go`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing table tests**

Cover:

- Pod -> ReplicaSet -> Deployment;
- Pod -> Job -> CronJob;
- Pod directly owned by StatefulSet, DaemonSet, Job, or an unknown controller;
- standalone Pod;
- missing intermediate owner;
- multiple controller owners;
- cross-namespace references;
- deleted parent objects;
- deterministic fallback identity.

Ambiguous or cross-namespace chains must return a blocked warning, never guess.
Standalone Pods use kind `Pod` and their own name. A missing ReplicaSet or Job
parent uses the immediate owner plus `owner_resolution_incomplete`.

- [ ] **Step 2: Run red test**

Run:

```bash
rtk go test ./internal/vkeprofile -run TestOwnerResolver -count=1
```

Expected: FAIL with undefined `NewOwnerIndex` and `OwnerIndex.Resolve`.

- [ ] **Step 3: Implement a pure resolver**

Expose:

```go
type IndexedOwner struct {
    UID    types.UID
    Parent *metav1.OwnerReference
}

type OwnerIndex struct {
    Deployments  map[types.NamespacedName]types.UID
    ReplicaSets map[types.NamespacedName]IndexedOwner
    CronJobs    map[types.NamespacedName]types.UID
    Jobs        map[types.NamespacedName]IndexedOwner
}

func NewOwnerIndex(deployments []appsv1.Deployment, replicaSets []appsv1.ReplicaSet, cronJobs []batchv1.CronJob, jobs []batchv1.Job) (OwnerIndex, []string)
func (i OwnerIndex) Resolve(pod corev1.Pod) (WorkloadRef, []string)
```

Use only `Controller != nil && *Controller`. Match the Pod owner UID against the
indexed intermediate object's UID before following its parent, require exact
parent name/UID when present, confirm the top-level Deployment/CronJob exists
with that UID, and keep all lookups namespace-local. A missing top-level parent
falls back to the ReplicaSet/Job identity with
`owner_resolution_incomplete`; it must not invent a Deployment/CronJob.
Collector tests assert every resolved `WorkloadRef` has exactly one matching
`ControllerObservation`, including fallbacks and standalone Pods. Sort warnings
and map construction inputs to make reports deterministic.

- [ ] **Step 4: Run tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/owner.go internal/vkeprofile/owner_test.go
rtk go test ./internal/vkeprofile -run TestOwnerResolver -count=1
rtk git diff --check
```

Expected: PASS.

- [ ] **Step 5: Commit**

Run:

```bash
rtk git add internal/vkeprofile/owner.go internal/vkeprofile/owner_test.go
rtk git commit -m "feat(vke): resolve profiler workload ownership"
```

### Task 3: Capture declared resources and effective Pod scheduler demand

**Files:**
- Create: `internal/vkeprofile/resources.go`
- Create: `internal/vkeprofile/resources_test.go`
- Modify: `go.mod`
- Modify: `go.sum`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Add failing Kubernetes resource-semantics tests**

Use table fixtures for regular containers, classic init maxima, restartable init
sidecars, Pod overhead, Pod-level resources, missing CPU/memory, explicit zero,
status allocated resources from an in-place resize, and ephemeral containers.
Assert the output contains each regular/init/sidecar container and an effective
Pod scheduler request matching the declared Pod spec Kubernetes v1.36
semantics. The profiler deliberately sets `UseStatusResources=false` and
`InPlacePodLevelResourcesVerticalScalingEnabled=false`: transient status
allocations do not replace the desired template used for future bin-packing.
Pod-level spec requests and overhead remain included. Ephemeral containers are
inventoried as warnings but excluded from sizing and scheduler demand.

- [ ] **Step 2: Run red test**

Run:

```bash
rtk go test ./internal/vkeprofile -run TestProjectPodResources -count=1
```

Expected: FAIL with undefined `ProjectPodResources`.

- [ ] **Step 3: Add aligned Kubernetes helper dependencies**

Run:

```bash
rtk go get k8s.io/component-helpers@v0.36.2
```

Do not accept a version change to existing Kubernetes modules. Verify all
direct Kubernetes modules remain `v0.36.2` by running:

```bash
rtk go list -m -f '{{if or (eq .Path "k8s.io/api") (eq .Path "k8s.io/apimachinery") (eq .Path "k8s.io/client-go") (eq .Path "k8s.io/component-helpers")}}{{.Path}} {{.Version}}{{end}}' all
```

Expected: exactly those four module paths, each followed by `v0.36.2`.

- [ ] **Step 4: Implement resource projection**

Use `k8s.io/component-helpers/resource.PodRequests` with these exact options for
effective scheduler requests and explicit iteration for per-container
declarations:

```go
resourcehelper.PodResourcesOptions{
    UseStatusResources: false,
    InPlacePodLevelResourcesVerticalScalingEnabled: false,
    ExcludeOverhead: false,
    SkipPodLevelResources: false,
    SkipContainerLevelResources: false,
    UseDRANodeAllocatableResourceClaimStatus: false,
}
```

Use the `DeclaredContainer` type defined in Task 1; do not redeclare it.
Expose
`ProjectPodResources(pod corev1.Pod) ([]DeclaredContainer, Quantity, []string)`.
The controller-template projection also records sanitized Pod-level requests
and Pod overhead in `ControllerObservation`, so the fit engine can reconstruct
effective demand without retaining image, environment, command, or other raw
Pod-spec fields.

Never substitute limits for missing requests. Preserve absent versus observed
zero. Include Pod overhead only in the effective Pod request.

- [ ] **Step 5: Run focused tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/resources.go internal/vkeprofile/resources_test.go
rtk go test ./internal/vkeprofile -run TestProjectPodResources -count=1
rtk go test -race ./internal/vkeprofile -run TestProjectPodResources -count=1
rtk go mod tidy
rtk git diff --check
```

Expected: PASS; all direct Kubernetes modules remain `v0.36.2`.

- [ ] **Step 6: Commit**

Run:

```bash
rtk git add go.mod go.sum internal/vkeprofile/resources.go internal/vkeprofile/resources_test.go
rtk git commit -m "feat(vke): project effective pod scheduler demand"
```

Expected: one commit containing only the resource projection and dependencies.

### Task 4: Collect one privacy-bounded cluster sample

**Files:**
- Create: `internal/vkeprofile/reader.go`
- Create: `internal/vkeprofile/reader_test.go`
- Create: `internal/vkeprofile/collector.go`
- Create: `internal/vkeprofile/collector_test.go`
- Create: `internal/vkeprofile/testdata/metrics-list.json`
- Modify: `go.mod`
- Modify: `go.sum`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing paginated-reader tests**

First add the typed Metrics API dependency that these tests import:

```bash
rtk go get k8s.io/metrics@v0.36.2
```

Test two-page success for every API, non-empty and stable ResourceVersion
across pages, repeated/empty continuation tokens, second-page failure, Metrics
API failure, five-second page deadlines, redirect rejection, and exact
`kube-system` Namespace UID retrieval.

- [ ] **Step 2: Run the reader red test**

Run `rtk go test ./internal/vkeprofile -run TestReader -count=1`.
Expected: FAIL with undefined `Reader`.

- [ ] **Step 3: Implement the GET-only reader and page interfaces**

Define:

```go
type ClusterReader interface {
    GetNamespace(context.Context, string) (*corev1.Namespace, error)
    ListPods(context.Context, string, metav1.ListOptions) (*corev1.PodList, error)
    ListNodes(context.Context, metav1.ListOptions) (*corev1.NodeList, error)
    ListDeployments(context.Context, string, metav1.ListOptions) (*appsv1.DeploymentList, error)
    ListStatefulSets(context.Context, string, metav1.ListOptions) (*appsv1.StatefulSetList, error)
    ListDaemonSets(context.Context, string, metav1.ListOptions) (*appsv1.DaemonSetList, error)
    ListReplicaSets(context.Context, string, metav1.ListOptions) (*appsv1.ReplicaSetList, error)
    ListJobs(context.Context, string, metav1.ListOptions) (*batchv1.JobList, error)
    ListCronJobs(context.Context, string, metav1.ListOptions) (*batchv1.CronJobList, error)
    ListPodMetrics(context.Context, string, metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error)
}
```

Each list loop supplies `Limit: 200`, passes the prior page's `Continue` token,
rejects empty/repeated tokens, and requires every page to carry the same
non-empty ResourceVersion. The concrete adapter uses typed clients with a
five-second deadline per page.

- [ ] **Step 4: Prove reader read-only behavior and run green test**

Construct the concrete Reader over an `httptest.Server` and record every HTTP
request. Exercise all pages and assert every request method is `GET`, no request
sets `watch=true`, every resource path belongs to the explicit Core/Apps/Batch/
Metrics allowlist, and no body is sent. Reject redirects so a GET cannot be
redirected to another method or host.

Run:

```bash
rtk gofmt -w internal/vkeprofile/reader.go internal/vkeprofile/reader_test.go
rtk go test ./internal/vkeprofile -run TestReader -count=1
```

Expected: PASS with only stable paginated GETs.

- [ ] **Step 5: Write failing controller-inventory tests**

Test these exact desired/ready mappings:

| Kind | Desired | Ready | Inventory rule |
|---|---:|---:|---|
| Deployment | `spec.replicas` (default 1) | `status.readyReplicas` | omit owned ReplicaSets |
| StatefulSet | `spec.replicas` (default 1) | `status.readyReplicas` | direct template |
| DaemonSet | `status.desiredNumberScheduled` | `status.numberReady` | direct template |
| standalone/fallback Job | `spec.parallelism` (default 1) | `status.active` | include unless exact namespace/name/UID CronJob parent exists; short-lived |
| CronJob | 0 | 0 | inventory CronJob jobTemplate; omit only Jobs with exact matching parent |
| orphan/fallback ReplicaSet | `spec.replicas` | `status.readyReplicas` | include unless exact namespace/name/UID Deployment parent exists |
| standalone Pod | 1 | Pod Ready condition as 0/1 | only when no controller owner |
| unknown direct owner | count of resolved Pods | Ready Pod count | synthesize sanitized Pod-template observation and block on mixed digests |

Include scaled-to-zero Deployments, suspended/inactive CronJobs, Jobs with no
retained Pods, init/sidecar declarations, and orphaned intermediate owners.
Assert no controller/template is double-counted and every Pod-resolved
`WorkloadRef` joins exactly one observation. Missing top-level parents use the
ReplicaSet/Job template; unknown direct owners use sanitized observed Pod specs
with `owner_resolution_incomplete` and remain blocked for fit if replicas do
not share one template digest.

- [ ] **Step 6: Run the inventory red test**

Run `rtk go test ./internal/vkeprofile -run TestControllerInventory -count=1`.
Expected: FAIL with undefined `ProjectControllerInventory`.

- [ ] **Step 7: Implement controller inventory and canonical template digest**

Controller inventory comes directly from templates. `TemplateDigest` is
SHA-256 over a canonical projection of containers, resources, init restart
policy, Pod-level resources, node selector, all required/preferred node and Pod
affinity/anti-affinity, topology spread, tolerations, and volumes that affect
scheduling. Sort every map/slice before hashing.

Run:

```bash
rtk gofmt -w internal/vkeprofile/collector.go internal/vkeprofile/collector_test.go
rtk go test ./internal/vkeprofile -run TestControllerInventory -count=1
```

Expected: PASS before writing topology/metrics reconciliation tests.

- [ ] **Step 8: Write failing topology and metrics reconciliation tests**

Test that `ReferencedTopologyKeys` includes keys from node selectors,
required/preferred node affinity, required/preferred Pod affinity/anti-affinity,
and topology spread. Node observations retain only the pool/hostname keys plus
that derived set. Unreferenced zone/region/custom labels must be absent.

Test a deleted Pod between lists, missing individual metrics, duplicate metrics,
terminal/unscheduled Pods, non-Ready replicas, init/sidecar status matching, and
whole-list failures. A duplicate PodMetrics identity, duplicate
`ContainerMetrics` name within one PodMetrics object, or any whole-list/API
failure rejects the entire sample. A successful metrics list missing one Pod
keeps absent usage and emits `pod_metrics_missing`. For each Ready regular or
restartable-init container, a missing metrics entry keeps absent usage and emits
`container_metrics_missing`; an unexpected entry is ignored with
`container_metrics_unmatched`. Classic completed init containers are not
treated as live usage samples.

- [ ] **Step 9: Run the topology/metrics red tests**

Run:

```bash
rtk go test ./internal/vkeprofile -run 'Test(TopologyProjection|MetricsReconciliation|Collector)' -count=1
```

Expected: FAIL with undefined topology projection or `Collector`.

- [ ] **Step 10: Implement collection and generation hashing**

Define:

```go
type Collector struct { Reader ClusterReader; Clock clock.Clock; Header SampleHeader }
func (c Collector) Collect(ctx context.Context, namespaces []string) (Sample, error)
```

Hash the sorted `{resource path, ResourceVersion}` set into
`CollectionGeneration`. Derive hashed replica keys, reconcile metrics, project
allowed topology, and sort output by namespace, controller, container, replica
key, and node.

- [ ] **Step 11: Run exact collector tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/collector.go internal/vkeprofile/collector_test.go
rtk go test ./internal/vkeprofile -run 'Test(ControllerInventory|TopologyProjection|MetricsReconciliation|Collector)' -count=1
rtk go test -race ./internal/vkeprofile -run 'Test(Reader|ControllerInventory|TopologyProjection|MetricsReconciliation|Collector)' -count=1
rtk go mod tidy
rtk go list -m -f '{{if or (eq .Path "k8s.io/api") (eq .Path "k8s.io/apimachinery") (eq .Path "k8s.io/client-go") (eq .Path "k8s.io/metrics") (eq .Path "k8s.io/component-helpers")}}{{.Path}} {{.Version}}{{end}}' all
rtk git diff --check
```

Expected: PASS with no write/watch HTTP action recorded and exactly the five
listed Kubernetes module paths at `v0.36.2`.

- [ ] **Step 12: Commit**

Run:

```bash
rtk git add go.mod go.sum internal/vkeprofile/reader.go internal/vkeprofile/reader_test.go internal/vkeprofile/collector.go internal/vkeprofile/collector_test.go internal/vkeprofile/testdata/metrics-list.json
rtk git commit -m "feat(vke): collect read-only workload metrics"
```

Expected: one focused collector commit.

## Chunk 2: Deterministic Analysis, Policy, and Operator CLI

### Task 5: Define and validate the complete workload policy

**Files:**
- Create: `internal/vkeprofile/policy.go`
- Create: `internal/vkeprofile/policy_test.go`
- Create: `internal/vkeprofile/testdata/policy.yaml`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing policy tests**

Define a policy entry keyed by exact namespace, controller kind/name, container
name, and container type. Require exactly one match for every observed
container. Validate:

- resource class is one of `lightweight`, `stateless`, `control_plane`,
  `stateful_unchanged`;
- placement class is one of `search_pinned`, `selective_shared`, `core_only`;
- CPU limit policy is one of `omit_after_reprofile`, `bounded`,
  `unchanged`;
- memory limit policy is exactly one of `default_150`, `unchanged`, or
  `exception`; `exception` requires a positive exact byte value and a non-empty
  memory-limit exception reason, while either field is forbidden for the other
  policies;
- risk is exactly `low`, `medium`, or `high` and has a non-empty rationale;
- owner kind is `source`, `helm_release`, or `provider_managed`;
- owner repository and path are non-empty and contain no URL credentials;
- `default_150` means exactly 150% of the proposed memory request;
  `unchanged` retains the current limit but is invalid for recommendation if
  that limit is absent or below either the proposed request or observed peak;
  databases, search, and caches use `memory_limit_policy: unchanged`;
- short-lived Jobs/CronJobs set `short_lived=true`;
- every short-lived entry sets a positive reviewed
  `short_lived_fit_concurrency`; the field is forbidden for long-running
  entries;
- duplicate, wildcard, missing, stale, or unmatched entries fail the report;
- entries for containers in the same workload must agree on placement class,
  owner identity, short-lived status, and fit concurrency;
- stateful workloads cannot select `omit_after_reprofile` or
  `selective_shared` without an explicit exception reason.

- [ ] **Step 2: Run red test**

Run `rtk go test ./internal/vkeprofile -run TestPolicy -count=1`.
Expected: FAIL with undefined policy loader.

- [ ] **Step 3: Implement strict YAML loading**

Use `yaml.Decoder.KnownFields(true)`. Expose `LoadPolicy`, `Validate`, and
`Match`. Define the policy contract explicitly:

```go
type PolicyKey struct {
    Namespace      string `yaml:"namespace"`
    ControllerKind string `yaml:"controller_kind"`
    ControllerName string `yaml:"controller_name"`
    ContainerName  string `yaml:"container_name"`
    ContainerType  string `yaml:"container_type"`
}

type PolicyEntry struct {
    Key                       PolicyKey `yaml:"key"`
    ResourceClass             string    `yaml:"resource_class"`
    PlacementClass            string    `yaml:"placement_class"`
    CPULimitPolicy            string    `yaml:"cpu_limit_policy"`
    MemoryLimitPolicy         string    `yaml:"memory_limit_policy"`
    MemoryLimitExceptionBytes *int64    `yaml:"memory_limit_exception_bytes,omitempty"`
    MemoryLimitExceptionReason string   `yaml:"memory_limit_exception_reason,omitempty"`
    StatefulExceptionReason    string   `yaml:"stateful_exception_reason,omitempty"`
    Risk                      string    `yaml:"risk"`
    RiskRationale             string    `yaml:"risk_rationale"`
    ShortLived                bool      `yaml:"short_lived"`
    ShortLivedFitConcurrency  *int32    `yaml:"short_lived_fit_concurrency,omitempty"`
    OwnerKind                 string    `yaml:"owner_kind"`
    OwnerRepository           string    `yaml:"owner_repository"`
    OwnerPath                 string    `yaml:"owner_path"`
}
```

`MemoryLimitExceptionReason` is mandatory only for
`memory_limit_policy: exception` and forbidden for the other memory policies.
`StatefulExceptionReason` is independently mandatory for a stateful entry
selecting `selective_shared` or `omit_after_reprofile`; it does not satisfy the
memory exception contract. `ShortLivedFitConcurrency` is mandatory and greater
than zero exactly when `ShortLived` is true. It means the total number of Pods
from that Job/CronJob that may be simultaneously scheduled, not a per-container
multiplier; every container entry with the same namespace/controller kind/name
must carry the identical value. Both exception reasons are
evidence text, not wildcard escapes. Do
not support patterns or inheritance; the live matrix is small and exact
matching avoids accidental cross-workload changes.

- [ ] **Step 4: Add a complete sanitized fixture policy**

Create `internal/vkeprofile/testdata/policy.yaml` with regular, init, sidecar,
short-lived (including positive fit concurrency), stateful-unchanged, and
provider-managed examples. The live
`config/vkeprofile/omega.yaml` is deliberately deferred to Task 11, after the
implemented CLI inventories live controller templates.

- [ ] **Step 5: Run tests and commit**

Run:

```bash
rtk gofmt -w internal/vkeprofile/policy.go internal/vkeprofile/policy_test.go
rtk go test ./internal/vkeprofile -run TestPolicy -count=1
rtk go test -race ./internal/vkeprofile -run TestPolicy -count=1
rtk git diff --check
```

Expected: PASS.

- [ ] **Step 6: Commit**

Run:

```bash
rtk git add internal/vkeprofile/policy.go internal/vkeprofile/policy_test.go internal/vkeprofile/testdata/policy.yaml
rtk git commit -m "feat(vke): validate exact workload profiling policy"
```

### Task 6: Build cohorts, coverage, and per-node statistics

**Files:**
- Create: `internal/vkeprofile/analyze.go`
- Create: `internal/vkeprofile/analyze_test.go`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing statistics tests**

Cover:

- inclusive 24-hour window at five-minute cadence gives 289 expected slots;
- exact duplicate timestamps are rejected;
- the maximum usage across Ready replicas is selected per logical container at
  each timestamp;
- non-Ready/missing replicas reduce coverage rather than becoming zero;
- desired replica count and template digest come from each sample's direct
  controller inventory; either changing starts a new cohort even if it later
  reverts;
- a restart with unchanged template remains in the cohort but is reported;
- the newest cohort must span the full inclusive 24-hour window; exactly 260 of
  289 slots fails and exactly 261 passes the 90% ceiling threshold;
- nearest-rank P95 index is `ceil(0.95*n)-1` and P99 is
  `ceil(0.99*n)-1`;
- per-node and pool statistics first sum actual container usage at each sample
  timestamp, divide by that sample's node allocatable capacity, then take
  nearest-rank P95 CPU and P99 memory over valid timestamps; container
  percentiles are never summed;
- node and pool coverage is calculated per timestamp and missing node or Pod
  metrics exclude the timestamp rather than becoming zero;
- effective Pod requests are reported separately for scheduler-fit evidence;
- missing node-pool mapping blocks drain-gate analysis.

- [ ] **Step 2: Run red test**

Run `rtk go test ./internal/vkeprofile -run 'Test(Analyze|Percentile|Coverage)' -count=1`.
Expected: FAIL.

- [ ] **Step 3: Implement pure analysis**

Expose:

```go
type AnalysisOptions struct { Start, End time.Time; Interval time.Duration }
type ContainerAnalysis struct {
    Key PolicyKey; TemplateDigest string; DesiredReplicas int32
    WindowStart, WindowEnd time.Time; ExpectedSlots int
    CPUValidSlots, MemoryValidSlots, CPUUncensoredSlots int
    CurrentRequests, CurrentLimits Quantity
    P95MilliCPU, P99MemoryBytes, PeakMilliCPU, PeakMemoryBytes int64
    RestartDelta int32; LastReasons []string
}
type CapacitySeries struct {
    Name string; Pool string; ExpectedSlots, ValidSlots int
    P95CPUToAllocatable, P99MemoryToAllocatable float64
    EffectiveRequestedCPU, EffectiveRequestedMemory int64
}
type CapacityAnalysis struct { Nodes, Pools []CapacitySeries }
type Analysis struct {
    Containers []ContainerAnalysis
    Capacity CapacityAnalysis
    Controllers []ControllerObservation
    Warnings []string
}
func Analyze(samples []Sample, opts AnalysisOptions) (Analysis, error)
```

Require UTC, strictly ordered distinct sample timestamps, one schema/header,
stable cluster UID/interval/namespace scope, and node allocatable observations
at every included timestamp. Use integer quantities until final ratio rendering.

- [ ] **Step 4: Run exact tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/analyze.go internal/vkeprofile/analyze_test.go
rtk go test ./internal/vkeprofile -run 'Test(Analyze|Percentile|Coverage)' -count=1
rtk go test -race ./internal/vkeprofile -run 'Test(Analyze|Percentile|Coverage)' -count=1
rtk git diff --check
```

Expected: PASS at the exact 260/261 coverage boundary.

- [ ] **Step 5: Commit**

Run:

```bash
rtk git add internal/vkeprofile/analyze.go internal/vkeprofile/analyze_test.go
rtk git commit -m "feat(vke): analyze workload profiling cohorts"
```

### Task 7: Produce deterministic sizing decisions

**Files:**
- Create: `internal/vkeprofile/sizing.go`
- Create: `internal/vkeprofile/sizing_test.go`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing sizing tables**

Encode the approved formulas exactly:

```text
cpu_request = round_up_5m(max(class_cpu_floor, p95_cpu * 1.25))
memory_request = round_up_16Mi(max(class_memory_floor, observed_peak, p99_memory * 1.20))
memory_limit = round_up_16Mi(memory_request * 1.50)
```

Pin the operation order with boundary tables:

1. calculate the usage target using integer ceiling multiplication;
2. take the maximum with the class floor;
3. if a current request exists, apply the one-rollout lower bound
   `ceil(current_request/2)`;
4. round up to 5m CPU or 16 MiB memory.

An absent current request has no decrease cap and produces an increase from
zero scheduler reservation. Test exact values just below/at/above every
rounding and 50% boundary, increased request when under-requested, unchanged
stateful policy, short-lived blocking, missing/low coverage, restarts/OOM
warnings, and exact blocked reasons.

CPU and memory decisions are independent and use `CPUValidSlots` and
`MemoryValidSlots` respectively. A blocked CPU decision must retain a valid
memory recommendation and vice versa. For a cohort where any CPU-valid sample
has a CPU limit, assert the CPU decision never lowers the request or limit.
`omit_after_reprofile` yields
`remove_cpu_limit_then_reprofile` and no CPU recommendation until a new
uncensored 24-hour cohort has 261 CPU-valid uncensored slots. `bounded` keeps the
greater of the current limit or `round_up_5m(ceil(peak_cpu*1.25))`. Test absent
current requests/limits explicitly. For memory limits, test all three exact
policies: `default_150` rounds `ceil(request*1.50)` to 16 MiB; `exception`
rounds the reviewed exact byte value upward to 16 MiB but blocks when it is
below the proposed request or observed peak; `unchanged` retains the current
limit but blocks if it is absent or below either safety bound.

- [ ] **Step 2: Run red test**

Run `rtk go test ./internal/vkeprofile -run TestSizing -count=1`.
Expected: FAIL.

- [ ] **Step 3: Implement pure sizing**

Expose `Recommend(ContainerAnalysis, PolicyEntry) Decision`. Define:

```go
type Decision struct {
    Key PolicyKey
    CPU CPUDecision
    Memory MemoryDecision
}
```

The key is copied exactly from `ContainerAnalysis.Key`, allowing fit projection
to join decisions to declared containers without positional assumptions. Each
resource decision has
separate `CPUDecision` and `MemoryDecision` values; each carries current,
observed, proposed, formula inputs, action, confidence, blocked reasons,
warnings, and whether another evidence cohort is required. A resource decision
never returns a numeric recommendation when that resource is blocked.

- [ ] **Step 4: Run exact tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/sizing.go internal/vkeprofile/sizing_test.go
rtk go test ./internal/vkeprofile -run TestSizing -count=1
rtk go test -race ./internal/vkeprofile -run TestSizing -count=1
rtk git diff --check
```

Expected: PASS with independent CPU/memory decisions.

- [ ] **Step 5: Commit**

Run:

```bash
rtk git add internal/vkeprofile/sizing.go internal/vkeprofile/sizing_test.go
rtk git commit -m "feat(vke): calculate conservative workload sizing"
```

### Task 8: Render inventory and the evidence matrix

**Files:**
- Create: `internal/vkeprofile/report.go`
- Create: `internal/vkeprofile/report_test.go`
- Create: `internal/vkeprofile/testdata/report.golden.md`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing golden tests**

Require deterministic Markdown tables with these columns:

```text
namespace | controller | container/type | replicas | owner repo/path |
resource class | placement class | risk/rationale | current request/limit |
P95 CPU | P99 memory | peak memory | coverage/window |
template/cohort | restarts/OOM | proposed request/limit | action |
short-lived/fit concurrency | confidence | blocked reasons
```

Add a Pod scheduler-fit table containing effective CPU/memory requests and a
per-node/per-pool actual-usage table. Include controller-template inventory so
scaled-to-zero Deployments and Jobs/CronJobs without Pods remain visible. The
short-lived field renders `false/n-a` for long-running controllers and
`true/<reviewed concurrency>` for every Job/CronJob, making zero-desired
capacity reservations auditable. The
report header contains exactly one provenance line in the form
`Raw evidence SHA-256: <64 lowercase hexadecimal characters>`, plus cluster
UID, interval, UTC inclusive bounds, sample/expected counts, minimum
per-container coverage, and policy file SHA-256. Escape pipes, newlines,
terminal control characters, and Markdown.
Assert no raw Pod UID, Secret-like field, kubeconfig path, API token, image,
environment value, or annotation appears.

- [ ] **Step 2: Run red test**

Run `rtk go test ./internal/vkeprofile -run TestReport -count=1`.
Expected: FAIL.

- [ ] **Step 3: Implement inventory and report renderers**

Define `Inventory` as the sorted union of direct controller-template keys plus
standalone Pods, with declared resources, desired/ready replicas, scheduling
projection, owner-resolution warnings, and node capacities. Expose:

```go
func RenderInventory(w io.Writer, inventory Inventory) error
func RenderMarkdown(w io.Writer, analysis Analysis, policy Policy, fit FitResult, provenance Provenance) error
```

Inventory output contains exact policy keys plus current declarations and
owner-chain warnings. Report generation fails if policy entries are unmatched,
stale, duplicated, or incomplete. A blocked scheduler-fit result renders its
exact reasons and cannot be represented as a pass.

- [ ] **Step 4: Run exact report tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/report.go internal/vkeprofile/report_test.go
rtk go test ./internal/vkeprofile -run TestReport -count=1
rtk sed -n '1,9999p' internal/vkeprofile/testdata/report.golden.md
rtk git diff --check
```

Expected: PASS after full golden inspection.

- [ ] **Step 5: Commit**

Run:

```bash
rtk git add internal/vkeprofile/report.go internal/vkeprofile/report_test.go internal/vkeprofile/testdata/report.golden.md
rtk git commit -m "feat(vke): render VKE sizing evidence matrix"
```

### Task 9: Project conservative two-core-plus-search scheduler fit

**Files:**
- Create: `internal/vkeprofile/fit.go`
- Create: `internal/vkeprofile/fit_test.go`

Use `@superpowers:test-driven-development` for this task.

- [ ] **Step 1: Write failing fit tests**

Model every possible set of two surviving `vc2-2c-4gb` core nodes selected
from the three observed core nodes, plus the observed search node, using each
node's sampled allocatable capacity. Test:

- DaemonSet effective requests are reserved once on every eligible target node;
- `core_only`, `search_pinned`, and `selective_shared` produce the expected
  eligible node sets and retain the search taint boundary;
- search-pinned Pods cannot spill to core and core-only Pods cannot use search;
- selective-shared Pods prefer search but can use core;
- proposed per-container requests are substituted back into the Pod template,
  then `ProjectPodResources` recomputes effective Pod demand including init
  sidecars, classic init maxima, Pod-level resources, and overhead;
- required hostname anti-affinity places matching replicas on distinct nodes;
- a workload pinned to one concrete core hostname blocks the overall result if
  any provider-selected survivor combination excludes that hostname;
- first-fit-decreasing sorts Pods by memory then CPU and produces deterministic
  placement;
- insufficient CPU/memory, missing requests, unknown pool, PVC topology,
  unsupported required node/pod affinity, unsupported topology spread, and
  unmatched selectors block the result rather than being ignored;
- short-lived Job/CronJob decisions remain blocked for rightsizing, but fit
  reserves their current sanitized job-template demand multiplied by the
  reviewed `short_lived_fit_concurrency`; missing current requests or
  concurrency blocks the result rather than treating desired replicas as zero;
- output includes per-node proposed requests, free capacity, placement, and all
  block reasons;
- each sizing decision joins to the declared container by exact `Decision.Key`;
  missing, duplicate, or unknown decision keys block the fit result.

The fit result is a conservative preflight, not a substitute for Phase B's real
drain rehearsal.

- [ ] **Step 2: Run red test**

Run `rtk go test ./internal/vkeprofile -run TestFit -count=1`.
Expected: FAIL with undefined `ProjectFit`.

- [ ] **Step 3: Implement the bounded fit engine**

Expose:

```go
type FitOptions struct {
    CandidateCoreNodes []string
    SurvivingCoreNodes int
    CorePool, SearchPool string
}
type FitPlacement struct { Workload WorkloadRef; Replica int32; Node string; Effective Quantity }
type FitNode struct { Name, Pool string; Allocatable, Requested, Free Quantity }
type FitScenario struct {
    SurvivingCoreNodes, RemovedCoreNodes []string
    Nodes []FitNode
    Placements []FitPlacement
    BlockedReasons []string
}
type FitResult struct { Status string; Scenarios []FitScenario; BlockedReasons []string }
func ProjectFit(inventory Inventory, decisions []Decision, policy Policy, opts FitOptions) FitResult
```

Enumerate all `n choose SurvivingCoreNodes` survivor combinations in stable
node-name order and require every scenario to pass. Support only the scheduling
constraints enumerated in Step 1. Any other required constraint returns
`status=blocked`. Soft preferences other than the approved search preference
are reported but do not manufacture feasibility.

- [ ] **Step 4: Run exact tests**

Run:

```bash
rtk gofmt -w internal/vkeprofile/fit.go internal/vkeprofile/fit_test.go
rtk go test ./internal/vkeprofile -run TestFit -count=1
rtk go test -race ./internal/vkeprofile -run TestFit -count=1
rtk git diff --check
```

Expected: PASS with deterministic placements and fail-closed unsupported cases.

- [ ] **Step 5: Commit**

Run:

```bash
rtk git add internal/vkeprofile/fit.go internal/vkeprofile/fit_test.go
rtk git commit -m "feat(vke): project compacted scheduler fit"
```

### Task 10: Add the operator CLI and runbook

**Files:**
- Create: `cmd/vke-profiler/main.go`
- Create: `cmd/vke-profiler/root.go`
- Create: `cmd/vke-profiler/inventory.go`
- Create: `cmd/vke-profiler/collect.go`
- Create: `cmd/vke-profiler/validate.go`
- Create: `cmd/vke-profiler/report.go`
- Create: `cmd/vke-profiler/root_test.go`
- Create: `cmd/vke-profiler/inventory_test.go`
- Create: `cmd/vke-profiler/collect_test.go`
- Create: `cmd/vke-profiler/validate_test.go`
- Create: `cmd/vke-profiler/report_test.go`
- Create: `cmd/vke-profiler/e2e_test.go`
- Create: `cmd/vke-profiler/fixtureclock_disabled.go`
- Create: `cmd/vke-profiler/fixtureclock_enabled.go`
- Create: `docs/operations/VKE-RIGHTSIZING.md`
- Modify: `Makefile`

Use `@superpowers:test-driven-development` for this task and
`@security-best-practices` for kubeconfig and output handling.

- [ ] **Step 1: Write failing root and inventory tests**

In `root_test.go` and `inventory_test.go`, test:

- `inventory`, `collect`, `validate`, and `report` help and required flags;
- kubeconfig/context loading through
  `clientcmd.NewNonInteractiveDeferredLoadingClientConfig`;
- preflight rejects a missing Metrics API, wrong context, output symlink,
  and output outside the explicit path;
- inventory derives the stable cluster UID from the UID of the `kube-system`
  Namespace returned by the read-only reader, never from context or server URL;
- `inventory --policy` exact-diffs live and policy keys, while
  `--compare-matrix` exact-diffs live and committed matrix keys;
- stdout/stderr never contain kubeconfig content, tokens, Secret values, Pod
  UIDs, or raw JSON payloads;
- no command has a mutate, apply, patch, drain, Terraform, Vultr, delete, or
  cleanup option.

- [ ] **Step 2: Run root/inventory red tests**

Run:

```bash
rtk go test ./cmd/vke-profiler -run 'Test(Root|Inventory)' -count=1
```

Expected: FAIL on undefined root and inventory command constructors.

- [ ] **Step 3: Implement root and inventory commands**

Keep `main.go` to process entry/exit. Implement shared dependencies and the
inventory command first. Use these interfaces so tests do not require a live
cluster:

```go
type Ticker interface { C() <-chan time.Time; Stop() }
type Clock interface { Now() time.Time; NewTicker(time.Duration) Ticker }
type collectorFactory func(*rest.Config) (*vkeprofile.Collector, error)
type commandDeps struct { Clock Clock; NewCollector collectorFactory }
func newRootCommand(deps commandDeps, stdout, stderr io.Writer) *cobra.Command
func defaultClock() Clock
```

The command must use the reader's `GetNamespace("kube-system")` result and copy
that Namespace UID into `SampleHeader.ClusterUID`. Run:

```bash
rtk go test ./cmd/vke-profiler -run 'Test(Root|Inventory)' -count=1
```

Expected: PASS before writing collect tests.

- [ ] **Step 4: Write failing collect/resume tests**

In `collect_test.go`, test:

- invalid duration/interval, the default five-minute interval, and the minimum
  24-hour duration;
- cancellation writes no partial line and exits cleanly;
- an existing output file is rejected unless `--resume` is explicit;
- the first sample persists cluster UID, interval, namespace scope,
  `collection_started_at`, and the original `collection_ends_at`;
- resume validates every existing line, requires matching header/schema, never
  duplicates a timestamp, and retains the original deadline rather than
  computing `now+duration`;
- a sentinel whole-list/API error returned by `Collector.Collect` propagates as
  a nonzero command error, appends no NDJSON line or partial bytes, and a later
  explicit `--resume` still uses the header's original deadline;
- a resumed inclusive five-minute/24-hour collection finishes at the persisted
  deadline with exactly 289 slots and cannot extend the sampling window.

- [ ] **Step 5: Run collect red tests**

Run `rtk go test ./cmd/vke-profiler -run TestCollect -count=1`.
Expected: FAIL on the undefined collect command.

- [ ] **Step 6: Implement bounded collect and resume**

Implement `collect.go` with the persisted original start/end timestamps as the
only resume deadline authority. Call `Collector.Collect` once per slot; on any
error, return it immediately without calling the NDJSON append operation. Do
not retry internally or convert collection errors into persisted warning-only
samples; an operator may explicitly resume the validated file. Print only sample count, coverage,
warning-code counts, elapsed time, and output path. Do not print workload
identities during collection. Run:

```bash
rtk go test ./cmd/vke-profiler -run TestCollect -count=1
```

Expected: PASS, including the exact 289-slot resumed case.

- [ ] **Step 7: Write failing validate/report tests**

In `validate_test.go` and `report_test.go`, test:

- `validate` emits JSON containing SHA-256, cluster UID, interval, inclusive
  UTC bounds, sample/expected counts, duplicate status, and minimum
  per-container coverage, and exits nonzero without a complete 24-hour cohort;
- `validate --allow-incomplete` returns status for an actively growing valid
  file but still exits nonzero for permission, schema, duplicate, header, or
  integrity errors;
- `report --window latest-complete-24h` derives the inclusive 289-slot window;
- report refuses a path outside the explicitly supplied output and never reads
  an incomplete newest cohort as a complete older cohort.

- [ ] **Step 8: Run validate/report red tests**

Run:

```bash
rtk go test ./cmd/vke-profiler -run 'Test(Validate|Report)' -count=1
```

Expected: FAIL on undefined validate and report command constructors.

- [ ] **Step 9: Implement validate and report commands**

The complete read-only command surface is:

```text
vke-profiler inventory --kubeconfig PATH --context NAME --output PATH [--policy PATH] [--compare-matrix PATH]
vke-profiler collect --kubeconfig PATH --context NAME --output PATH --interval 5m --duration 24h [--resume]
vke-profiler validate --input PATH --policy PATH --output json
vke-profiler report --input PATH --policy PATH --window latest-complete-24h --output PATH
```

Run:

```bash
rtk go test ./cmd/vke-profiler -run 'Test(Validate|Report)' -count=1
```

Expected: PASS before adding the built-binary E2E.

- [ ] **Step 10: Add a built-binary E2E smoke test**

Start an `httptest.Server` implementing paginated Core/Apps/Batch/Metrics list
responses and write a temporary kubeconfig targeting it. Build the binary into
`t.TempDir()` with the exact subprocess arguments
`go build -tags=vke_profiler_e2e -o <temp-binary> ./cmd/vke-profiler`, then
execute `inventory -> collect -> resume -> validate -> report` as subprocesses.
The E2E test must fail if the tagged build fails. Put mutually exclusive build constraints on
`fixtureclock_disabled.go` (`//go:build !vke_profiler_e2e`) and
`fixtureclock_enabled.go` (`//go:build vke_profiler_e2e`). The tagged provider
implements the same `defaultClock() Clock` symbol and generates 289 five-minute
slots without weakening the production 24-hour
minimum or being reachable in an untagged binary. Assert all
server requests are GET lists, resume adds no duplicate, validation passes,
report matches the golden, and captured output contains no fixture secret.

- [ ] **Step 11: Add Make targets and runbook**

Add:

```make
.PHONY: build-vke-profiler test-vke-profiler
build-vke-profiler:
	mkdir -p bin
	go build -o bin/vke-profiler ./cmd/vke-profiler

test-vke-profiler:
	go test -race ./internal/vkeprofile ./cmd/vke-profiler
```

The runbook documents the read-only RBAC/API surface, OIDC context check,
inventory/policy review, 24-hour collection, validation, report generation, raw
evidence cleanup after explicit approval, and the Phase A stop. It explicitly
prohibits workload, node, Terraform, and Vultr writes.

- [ ] **Step 12: Run focused and E2E validation**

Run:

```bash
rtk gofmt -w internal/vkeprofile cmd/vke-profiler
rtk make test-vke-profiler
rtk go test -tags=vke_profiler_e2e ./cmd/vke-profiler -run TestProfilerE2E -count=1
rtk go vet ./internal/vkeprofile ./cmd/vke-profiler
rtk make build-vke-profiler
rtk git diff --check
```

Expected: PASS; the E2E server records only GET requests.

- [ ] **Step 13: Run full repository tests**

Run `rtk go test ./... -count=1`.
Expected: PASS with no profiler regressions.

- [ ] **Step 14: Commit**

Run:

```bash
rtk git add Makefile cmd/vke-profiler docs/operations/VKE-RIGHTSIZING.md
rtk git commit -m "feat(vke): add read-only rightsizing profiler"
```

Expected: one CLI/runbook commit.

## Chunk 3: Live Phase A Evidence and Approval Gate

### Task 11: Inventory the live omega workload ownership matrix

**Files:**
- Create: `config/vkeprofile/omega.yaml`
- Create: `artifacts/vke-profile/omega-inventory.md` (ignored, never committed)
- Create: `artifacts/vke-profile/policy-validation.md` (ignored, never committed)

Use `@cloud-guardian:cloudguard-cost-ops` for the evidence-first workflow.

- [ ] **Step 1: Verify context and read-only API access**

Run:

```bash
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list pods --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i get namespace/kube-system
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list nodes
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list deployments.apps --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list statefulsets.apps --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list daemonsets.apps --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list replicasets.apps --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list jobs.batch --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list cronjobs.batch --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list pods.metrics.k8s.io --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list applications.pipelines.paprika.io --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i list repositories.core.paprika.io --all-namespaces
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc auth can-i get --non-resource-url=/apis/metrics.k8s.io/v1beta1
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get --raw /apis/metrics.k8s.io/v1beta1
```

Expected: each authorization prints `yes`; the Metrics discovery response has
`kind: APIResourceList`. Do not proceed on partial access.

- [ ] **Step 2: Generate direct controller-template inventory**

Run:

```bash
rtk go run ./cmd/vke-profiler inventory \
  --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig \
  --context omega-oidc \
  --output artifacts/vke-profile/omega-inventory.md
```

Expected: the inventory includes Deployments, StatefulSets, DaemonSets, Jobs,
CronJobs, and standalone Pods even when scaled to zero or without retained Pods;
every regular, init, and sidecar template container has an exact policy key.

- [ ] **Step 3: Reconcile source-owned workloads exactly**

Run:

```bash
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get applications.pipelines.paprika.io -A -o json | jq -r '
  def safeid: if type == "string" and test("^[A-Za-z0-9._/@:-]+$") then . else "<unsafe-or-empty>" end;
  def repoparts:
    sub("^[A-Za-z][A-Za-z0-9+.-]*://"; "")
    | sub("^[^/@]+@"; "")
    | sub("[?#].*$"; "")
    | sub("\\.git$"; "")
    | gsub(":"; "/") | split("/")
    | {host: (.[0] // ""), owner: (.[1] // ""), repo: (.[2] // "")};
  def appdetails($s):
    if $s.type == "git" or $s.type == "kustomize" then
      {source_path:($s.path|safeid)}
    elif $s.type == "helm" then
      {source_id:($s.chart.name|safeid), source_path:($s.chart.path|safeid)}
    elif $s.type == "oci" then
      {source_id:($s.oci.tag|safeid)}
    elif $s.type == "s3" then
      {source_id:($s.bucket|safeid), source_path:($s.key|safeid)}
    elif $s.type == "inline" then
      {source_id:"embedded"}
    else {} end;
  .items[] | .spec.source as $s |
  (if (($s.repoRef // "") != "") then
     ({source_type:$s.type, repo_ref:($s.repoRef|safeid)} + appdetails($s))
   elif $s.type == "git" or $s.type == "kustomize" then
     ($s.repoUrl|repoparts) + {source_type:$s.type, source_path:($s.path|safeid)}
   elif $s.type == "helm" then
     (if (($s.chart.repo // "") != "") then ($s.chart.repo|repoparts)
      else {host:"local", owner:"", repo:""} end) +
     {source_type:(if (($s.chart.repo // "") != "") then "helm" else "helm_local" end),
      source_id:($s.chart.name|safeid), source_path:($s.chart.path|safeid)}
   elif $s.type == "oci" then
     ($s.oci.url|repoparts) + {source_type:"oci",
       source_id:($s.oci.tag|safeid)}
   elif $s.type == "s3" then
     {source_type:"s3", source_id:($s.bucket|safeid),
       source_path:($s.key|safeid)}
   elif $s.type == "inline" then
     {source_type:"inline", source_id:"embedded"}
   else {source_type:"unresolved", source_id:"unresolved"} end) as $safe |
  [.metadata.namespace,.metadata.name,$safe.source_type,
   ($safe.repo_ref // ""),
   ($safe.host // ""),($safe.owner // ""),($safe.repo // ""),
   ($safe.source_id // ""),($safe.source_path // ""),
   (.status.sourceRevision // ""|safeid)] | @tsv'
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get repositories.core.paprika.io -A -o json | jq -r '
  def safeid: if type == "string" and test("^[A-Za-z0-9._/@:-]+$") then . else "<unsafe-or-empty>" end;
  def repoparts:
    sub("^[A-Za-z][A-Za-z0-9+.-]*://"; "")
    | sub("^[^/@]+@"; "")
    | sub("[?#].*$"; "")
    | sub("\\.git$"; "")
    | gsub(":"; "/") | split("/")
    | {host: (.[0] // ""), owner: (.[1] // ""), repo: (.[2] // "")};
  .items[] | (.spec.url|repoparts) as $safe |
  [.metadata.namespace,.metadata.name,(.spec.type|safeid),
   $safe.host,$safe.owner,$safe.repo,
   (.status.connectionState.revision // ""|safeid)] | @tsv'
rtk helm --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --kube-context omega-oidc list -A -o json | jq -r '.[] | [.namespace,.name,.chart,.app_version] | @tsv'
```

The sanitizer must be used exactly as shown: branch on `spec.source.type`, use
the actual Application fields (`chart.repo/name/path`, `bucket/key`, `oci`,
and `inline`), and do not print raw repository URLs, source objects, inline
content, credentials, or userinfo. Preserve the application-specific path,
chart name/path, OCI tag, or S3 key even when a `repoRef` supplies the remote.
Treat `helm_local` as a valid source shape but require a separately
substantiated source repository/path; otherwise it is unresolved and blocks
Phase B. Resolve every `repoRef` by exact
`namespace/name` against the separately sanitized Repository list; missing,
duplicate, or type-mismatched references are `unresolved` and block Phase B.
For every Helm release from the safe list, run this command with literal
reviewed values:

```bash
rtk helm --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --kube-context omega-oidc status RELEASE --namespace NAMESPACE -o json | jq -r '.namespace as $ns | (.info.resources // {} | to_entries[] | .value[] | [.apiVersion,.kind,(.metadata.namespace // $ns),.metadata.name] | @tsv)'
```

Helm 4.2 supports structured `status -o json`; pipe it directly to the fixed
`jq` projection so notes, descriptions, hooks, values, manifests, and full
resource objects never reach terminal output. Map only the projected
API-version/kind/namespace/name identities to that release; do not use
`helm get manifest`, `kubectl get secrets`, or print release-storage payloads.
Helm may read its configured release store internally, but only the safe
identity fields may reach terminal output. Each Paprika-managed controller must map to one safe
source identity and each Helm-managed controller to one release/chart.
`repo_ref`, Git, Helm, OCI, S3, and inline sources are valid classifications;
an `unresolved` source blocks that controller from Phase B.

For a system controller that appears provider-managed, substantiate ownership
without reading payloads by listing names, API identities, and manager names:

```bash
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get deployments.apps,statefulsets.apps,daemonsets.apps -A -o json | jq -r '.items[] | select(.metadata.namespace == "kube-system") | [.metadata.namespace,.apiVersion,.kind,.metadata.name,([.metadata.managedFields[]?.manager] | unique | sort | join(","))] | @tsv'
```

Only entries whose namespace/API identity and managed-field managers support
VKE ownership use `owner_kind: provider_managed`,
`owner_repository: vultr/vke`, and
`owner_path: <apiVersion>/<kind>/<name>`. Classify them
`stateful_unchanged`/`core_only` unless the approved design explicitly owns
them. Never invent a local source path.

- [ ] **Step 4: Create and live-validate omega policy**

Populate `config/vkeprofile/omega.yaml` through `apply_patch`, one exact entry
per inventory key, including risk/rationale, owner kind/repository/path, init
and sidecars, short-lived status and reviewed fit concurrency, and memory-limit
policy. Run:

```bash
rtk go run ./cmd/vke-profiler inventory \
  --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig \
  --context omega-oidc \
  --policy config/vkeprofile/omega.yaml \
  --output artifacts/vke-profile/policy-validation.md
```

Expected summary: `policy_complete=true`, `missing=0`, `stale=0`,
`duplicates=0`, and equal live/policy key counts. A mismatch exits nonzero.

- [ ] **Step 5: Test and commit the exact policy**

Run:

```bash
rtk go test ./internal/vkeprofile -run TestPolicy -count=1
rtk git diff --check
rtk git add config/vkeprofile/omega.yaml
rtk git commit -m "ops(vke): classify omega workloads for profiling"
```

Expected: PASS and one commit containing no raw inventory artifact.

### Task 12: Collect a valid 24-hour evidence window

**Files:**
- Create: `artifacts/vke-profile/omega-active.ndjson` (ignored, never committed)
- Create: `artifacts/vke-profile/pre-collection-inventory.md` (ignored, never committed)

- [ ] **Step 1: Record exact pre-collection health**

Run:

```bash
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get nodes -o wide
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get pods -A -o custom-columns='NAMESPACE:.metadata.namespace,NAME:.metadata.name,PHASE:.status.phase,RESTARTS:.status.containerStatuses[*].restartCount,NODE:.spec.nodeName'
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get applications.pipelines.paprika.io -A -o custom-columns='NAMESPACE:.metadata.namespace,NAME:.metadata.name,HEALTH:.status.health,PHASE:.status.phase'
rtk go run ./cmd/vke-profiler inventory --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc --policy config/vkeprofile/omega.yaml --output artifacts/vke-profile/pre-collection-inventory.md
```

Expected: all nodes Ready, no unexplained pending/failed Pods, Applications
healthy, and `policy_complete=true`. Stop if those conditions do not hold.

- [ ] **Step 2: Start collection in an observable terminal session**

Run:

```bash
rtk go run ./cmd/vke-profiler collect \
  --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig \
  --context omega-oidc \
  --output artifacts/vke-profile/omega-active.ndjson \
  --interval 5m \
  --duration 24h
```

Use the harness's resumable terminal/wait mechanism. Do not use `nohup`, put
credentials in environment variables, or detach an unobservable process.

- [ ] **Step 3: Run deterministic hourly checkpoints**

Every 60 minutes, poll the running terminal and run:

```bash
rtk go run ./cmd/vke-profiler validate \
  --input artifacts/vke-profile/omega-active.ndjson \
  --policy config/vkeprofile/omega.yaml \
  --allow-incomplete \
  --output json
```

The status JSON includes file bytes/mode, sample count, latest observation,
duplicate/header errors, collection-duration P95, and warning-code counts.
Any whole-list/API error makes `collect` exit nonzero immediately without
appending a sample; resume is then an explicit operator action and retains the
original collection deadline. Abort if the process exits nonzero, permissions differ from `0600`, file size
exceeds 200 MiB, schema/cluster/interval/scope changes, duplicates occur, two
successive hourly checks add no sample, collection-duration P95 exceeds five
seconds, or warning codes show missing per-Pod data that would make the cohort
miss its coverage gate. The writer independently hard-stops before 256 MiB.

- [ ] **Step 4: Validate the complete evidence file**

After the collector exits successfully, run:

```bash
rtk go run ./cmd/vke-profiler validate \
  --input artifacts/vke-profile/omega-active.ndjson \
  --policy config/vkeprofile/omega.yaml \
  --output json
```

Expected: `window_complete=true`, `expected_slots=289`, no duplicate/header
errors, and at least `cpu_valid_slots=261` and `memory_valid_slots=261` for
every eligible long-running container. A CPU-limited cohort separately needs
`cpu_uncensored_slots=261` before a downsize. Template or desired-replica
changes remain separate cohorts even if they reverted; incomplete newest
cohorts are blocked, not merged or dropped.

### Task 13: Generate, approve, and clean up the Phase A matrix

**Files:**
- Create: `docs/operations/vke-sizing-matrix-2026-08.md`
- Create: `docs/operations/vke-sizing-matrix-2026-08.approval.md`
- Create: `artifacts/vke-profile/final-inventory.md` (ignored, never committed)
- Modify: `docs/operations/VKE-RIGHTSIZING.md` only if live execution reveals a documented operational caveat.

- [ ] **Step 1: Generate the latest complete-window matrix**

Run:

```bash
rtk go run ./cmd/vke-profiler report \
  --input artifacts/vke-profile/omega-active.ndjson \
  --policy config/vkeprofile/omega.yaml \
  --window latest-complete-24h \
  --output docs/operations/vke-sizing-matrix-2026-08.md
```

Expected: every live controller/container and effective Pod request appears;
blocked decisions are explicit; missing metrics are not zero. The header records
raw SHA-256, cluster UID, interval, inclusive UTC bounds, sample/expected counts,
minimum coverage, and policy SHA-256. The matrix includes risk/rationale,
cohort/template changes, restart/OOM evidence, audited short-lived fit
concurrency, independent CPU/memory decisions,
and a pass-or-blocked two-core-plus-search fit projection respecting proposed
requests, taints, placement classes, supported affinity, topology, and capacity.

- [ ] **Step 2: Exact-diff matrix keys against current live inventory**

Run:

```bash
rtk go run ./cmd/vke-profiler inventory \
  --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig \
  --context omega-oidc \
  --policy config/vkeprofile/omega.yaml \
  --compare-matrix docs/operations/vke-sizing-matrix-2026-08.md \
  --output artifacts/vke-profile/final-inventory.md
rtk kubectl --kubeconfig /Users/benebsworth/projects/paprika/omega-oidc.kubeconfig --context omega-oidc get applications.pipelines.paprika.io -A -o custom-columns='NAMESPACE:.metadata.namespace,NAME:.metadata.name,HEALTH:.status.health,PHASE:.status.phase'
```

Expected: `policy_complete=true`, `matrix_complete=true`, no missing/stale keys,
and healthy Applications. A changed template/desired replica count blocks its
recommendation until a new complete cohort exists.

- [ ] **Step 3: Run final Phase A verification**

Run:

```bash
rtk make test-vke-profiler
rtk go test -tags=vke_profiler_e2e ./cmd/vke-profiler -run TestProfilerE2E -count=1
rtk go test ./... -count=1
rtk go vet ./internal/vkeprofile ./cmd/vke-profiler
rtk make build-vke-profiler
rtk git diff --check
rtk git status --short
```

Inspect the full matrix for raw Pod UIDs, secrets, tokens, kubeconfig data,
images, environment data, or annotations. Expected: PASS and only intended
source, policy, runbook, and matrix changes are tracked.

- [ ] **Step 4: Commit the evidence matrix**

Run:

```bash
rtk git add config/vkeprofile/omega.yaml docs/operations/VKE-RIGHTSIZING.md docs/operations/vke-sizing-matrix-2026-08.md
rtk git commit -m "docs(vke): record omega rightsizing evidence"
```

Expected: raw NDJSON and inventory artifacts remain ignored and unstaged.

- [ ] **Step 5: Stop for explicit human approval**

Present actual P95/P99/peak usage, every increase/decrease, CPU reprofile and
short-lived blocks, selective-shared candidates, fit totals, and Phase B risks.
Label approximately $20/month only as forecast run-rate reduction from a
$60/month to $40/month core pool. State that realized savings require a separate
non-blocking comparison after one complete Vultr billing month. Wait for explicit
approval; do not create or execute Phase B meanwhile.

- [ ] **Step 6: Record approval after it is received**

First obtain the exact provenance values:

```bash
rtk date -u '+%Y-%m-%dT%H:%M:%SZ'
rtk git rev-parse HEAD
rtk rg '^Raw evidence SHA-256:' docs/operations/vke-sizing-matrix-2026-08.md
```

Then create `docs/operations/vke-sizing-matrix-2026-08.approval.md` through
`apply_patch` with approver (`workspace user` unless the user supplies a name),
the exact UTC approval timestamp, matrix commit SHA, raw evidence SHA-256, and
the explicit decision that Phase B planning may begin. The approval file also
contains exactly one line in the form
`Raw evidence SHA-256: <64 lowercase hexadecimal characters>`. Run:

```bash
rtk git add docs/operations/vke-sizing-matrix-2026-08.approval.md
rtk git commit -m "docs(vke): approve omega sizing matrix"
```

Expected: the approval timestamp is the exact UTC command output, the recorded
matrix commit SHA exactly matches `git rev-parse HEAD` before the approval
commit, and the recorded evidence digest exactly matches the matrix line.

- [ ] **Step 7: Remove raw evidence and verify exclusion**

Only after Step 6, run this single fail-closed command. It validates that the
raw digest and the uniquely labeled matrix/approval digests are lowercase
64-character hexadecimal values and equal before it reaches `rm`:

```bash
rtk sh -euc '
raw_digest=$(shasum -a 256 artifacts/vke-profile/omega-active.ndjson | awk "{print \$1}")
matrix_digest=$(awk "/^Raw evidence SHA-256: / {print \$4}" docs/operations/vke-sizing-matrix-2026-08.md)
approval_digest=$(awk "/^Raw evidence SHA-256: / {print \$4}" docs/operations/vke-sizing-matrix-2026-08.approval.md)
for candidate_digest in "$raw_digest" "$matrix_digest" "$approval_digest"; do
  test "${#candidate_digest}" -eq 64
  case "$candidate_digest" in *[!0-9a-f]*) exit 1 ;; esac
done
test "$raw_digest" = "$matrix_digest"
test "$raw_digest" = "$approval_digest"
rm -- artifacts/vke-profile/omega-active.ndjson artifacts/vke-profile/omega-inventory.md artifacts/vke-profile/policy-validation.md artifacts/vke-profile/pre-collection-inventory.md artifacts/vke-profile/final-inventory.md
'
rtk git check-ignore artifacts/vke-profile/omega-active.ndjson
rtk git status --short
```

Expected: a missing/duplicate/malformed/mismatched digest exits before `rm` and
leaves every artifact intact; equality removes only the five literal paths.

Tell the user the raw local artifacts were permanently removed and that their
non-secret digest/summary remain in the committed matrix. The Phase B plan must
add a bounded provider-stabilization timeout and minimum post-scale observation
period before any workload or Vultr write.
