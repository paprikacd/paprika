# VKE Selective Bin-Packing and Core Scale-Down Design

**Date:** 2026-08-05  
**Status:** Approved design; independent review revisions incorporated
**Owners:** Paprika platform and application owners

## Summary

The omega VKE cluster runs three `vc2-2c-4gb` core nodes and one tainted
`vc2-6c-16gb` search node. The core pool costs approximately $60 per month and
is fixed at `min_nodes=3`, `max_nodes=3`, so its enabled autoscaler cannot
remove capacity. The target is two core nodes plus the existing search node,
reducing the recurring Vultr run rate by approximately $20 per month.

The scale-down must follow observed workload usage, not Kubernetes requests.
Requests remain a scheduler safety constraint and may either increase or
decrease when they do not reflect measured demand. The search taint remains in
place. Selected stateless workloads receive explicit permission and a
preference to use the search node as controlled overflow; stateful and
platform-critical workloads remain on core.

## Current Evidence

Evidence captured from the live cluster on 2026-08-04 showed:

| Scope | Actual CPU usage | Actual memory usage | Relevant cost |
|---|---:|---:|---:|
| Three-node core pool | 1.73 / 5.4 allocatable cores (32%) | 6.34 / 10.87 GiB (58%) | $60/month |
| Search node | 0.15 / 5.8 allocatable cores (2.5%) | 9.02 / 15.42 GiB (58%) | $80/month |
| Whole cluster | 1.88 / 11.2 allocatable cores (17%) | 15.36 / 26.29 GiB (58%) | $140/month compute |

These are point-in-time values, not sizing evidence. CPU is bursty: a nearby
sample placed one core node at 1.87 cores, approximately 104% of allocatable
CPU. Meilisearch has used approximately 8.6-9.5 GiB memory and its 160 GiB
volume was 87% full, so neither the search node nor its storage is a scale-down
target.

The live core pool reports `auto_scaler=true`, `min_nodes=3`, and
`max_nodes=3`. Terraform also currently declares a baseline and maximum of
three nodes. The Paprika manager is pinned to a specific core hostname in the
live Deployment even though that pin is absent from current Helm values. That
runtime drift must be removed before any node can be considered fungible.

Several Cuttlefish, Flaggr, and Telesis workloads already tolerate the search
taint. Greenveil API, web, and Cloudflare Tunnel replicas use required hostname
anti-affinity but do not currently tolerate the search node. This creates an
opportunity to place one replica on search and one on core without removing the
taint.

## Goals

- Reduce the core node pool from three nodes to two and save approximately
  $20/month when the cluster is at its baseline.
- Base resource changes on measured P95 CPU and P99 memory usage.
- Correct under-requested workloads as well as over-requested workloads.
- Preserve the search taint and explicit workload admission boundary.
- Make all core nodes fungible by removing hostname-specific placement.
- Apply changes through source charts, Paprika Applications, Helm values, and
  Terraform rather than persistent live patches.
- Prove the compacted layout through a real drain and soak before reducing
  provider capacity.
- Keep rollback to three core nodes straightforward and validate its Terraform
  plan and operator runbook before scale-down.

## Non-Goals

- Shrinking or removing the search node or Meilisearch volume.
- Removing the search taint and making the entire cluster unrestricted.
- Treating requests as observed consumption.
- Installing a permanent monitoring stack, VPA, Prometheus, or another
  always-on optimizer.
- Automatically modifying resources or node pools from Cloud Guardian.
- Guaranteeing full N+1 capacity after reducing the e2e cluster to two core
  nodes. The rollout instead preserves existing replicas, health checks, and
  an explicit rollback path.

## Architecture

### 1. Temporary workload profiler

A temporary operator-side profiler reads the existing Kubernetes Core and
Metrics APIs every five minutes for at least 24 hours. It resolves Pods through
ReplicaSets and Jobs to their owning Deployment, StatefulSet, DaemonSet,
CronJob, Job, or standalone Pod and records:

- observation time;
- namespace, controller kind, and controller name;
- replica and ready counts;
- per-container and controller CPU usage;
- per-container and controller memory working set;
- current requests and limits;
- node and node-pool placement;
- restart count and last termination reason.

The profiler writes bounded NDJSON locally outside source control. It never
reads application logs, Secret values, environment values, Pod labels,
annotations, or container images. It may read only the node labels required for
placement: `vke.vultr.com/node-pool`, `kubernetes.io/hostname`, and topology
labels referenced by a live scheduling constraint. The operator kubeconfig's
normal OIDC flow provides authentication. No new in-cluster component or
long-lived service is added.

Evidence and coverage are calculated independently for every logical container
template. At each timestamp, a replicated controller's container value is the
maximum usage across its Ready replicas; this conservative series is what the
resource value applied to every replica uses. A container is eligible only when
its series spans at least 24 hours and includes at least 90% of the expected
five-minute samples. A replica-count or container-template change starts a new
evidence cohort. Missing metrics remain unknown and are never converted to
zero.

Five-minute sampling can miss short-lived Jobs and startup peaks. The profiler
therefore inventories every Job and CronJob, including retained completed Pods,
but it never lowers their requests from sampled metrics alone. A short-lived or
infrequent workload keeps its current resources unless a representative
operator-triggered run is captured at higher cadence and reviewed. Every Job
and CronJob must still have explicit requests before scale-down.

### 2. Rightsizing policy

Each proposed resource value must include its current value, measured statistic,
safety factor, proposed value, and evidence coverage.

CPU request:

```text
max(workload_floor, ceil(P95 CPU usage * 1.25))
```

Memory request:

```text
max(workload_floor, observed peak working set, ceil(P99 memory usage * 1.20))
```

Additional rules:

- A request is a scheduler reservation, not a usage estimate.
- CPU values are rounded up to 5 millicores and memory values to 16 MiB.
- The default floors are 10m CPU and 32 MiB memory for lightweight agents,
  25m CPU and 64 MiB memory for stateless application containers, and 50m CPU
  and 128 MiB memory for control-plane, ingress, and continuous reconciliation
  containers. Databases, search, and vendor-managed system workloads retain
  their current requests unless a workload-specific reviewed rule replaces
  them. The evidence matrix assigns exactly one class to every container.
- No request decreases by more than 50% in one rollout.
- Under-requested workloads increase before node consolidation.
- A container with a CPU limit is considered potentially censored because the
  Metrics API does not report CFS throttling. Its request and limit cannot be
  lowered from that evidence. The first rollout either removes the CPU limit
  for an approved trusted service or raises it without lowering the request,
  then starts a new 24-hour evidence cohort. Batch, untrusted, and
  potentially noisy containers retain the greater of their current CPU limit
  or 125% of the observed peak.
- Trusted stateless API, web, and control-plane containers omit CPU limits after
  explicit classification in the evidence matrix. Jobs, batch workers,
  third-party containers, and databases retain reviewed limits.
- Memory limits are exactly 150% of the proposed request, rounded up to 16 MiB,
  unless the evidence matrix records an approved workload-specific exception.
  Databases, search, and known caches keep their current limit by default.
- A memory limit is never placed below the observed peak working set.
- Meilisearch retains approximately its current 10 GiB request unless the
  complete evidence window proves a safer value.
- Missing or incomplete evidence blocks a resource change.

The early snapshots are directional only. They suggest that Greenveil API
memory and Paprika repo-server CPU may need increases, while Greenveil web,
data-worker, repo-server memory, and some platform services may permit lower
reservations. The profiler determines the actual values.

### 3. Workload placement classes

Workloads are assigned to one of three explicit classes:

1. **Search-pinned:** Meilisearch and its storage remain selected to
   `vke.vultr.com/node-pool=greenveil-search` and tolerate
   `dedicated=search:NoSchedule`.
2. **Selective shared:** approved stateless workloads tolerate the search taint
   and prefer the search pool. Replicated Greenveil API, web, and Cloudflare
   Tunnel workloads are the first candidates because required hostname
   anti-affinity keeps their replicas on distinct nodes. Existing Cuttlefish,
   Flaggr, and Telesis tolerations are retained only when their profiling and
   health evidence pass.
3. **Core-only:** databases, volume-bound workloads, essential Paprika control
   plane services, and any workload lacking sufficient evidence remain on core.

Selective-shared placement is expressed as reusable chart values for
tolerations and preferred node affinity. It does not use hard search-node
affinity, so a workload can return to core if search lacks capacity.

### 4. GitOps and infrastructure ownership

Resource and placement changes are made in the repositories that own the live
manifests. Paprika Application source revisions then reconcile the resulting
Deployments. Paprika's own split-plane resources are changed in
`deploy/test-values.yaml` or the owning chart values. All work occurs in clean,
isolated worktrees because several source repositories contain unrelated user
changes.

Terraform remains authoritative for the VKE pool. Only after the workload
rollouts and drain soak pass are `vke_node_count` and `vke_core_max_nodes`
changed from three to two. The search pool plan, quantity, taint, and storage
are unchanged.

The known ownership roots are:

| Workload | Owning repository/path |
|---|---|
| Paprika split-plane and VKE pool | `paprikacd/paprika`: `deploy/test-values.yaml`, `charts/chart`, `terraform/main.tf` |
| BabyBub | `skunkworq/babybub`: `charts/babybub-api` |
| Brandbrain | `skunkworq/brandbrain`: `deploy/kubernetes/chart` |
| Cuttlefish | `skunkworq/cuttlefish`: `deploy/kubernetes/chart` |
| Flaggr | `skunkworq/flaggr`: `deploy/kubernetes/chart` |
| Greenveil | `skunkworq/greenviel`: `charts/greenveil-*` |
| Telesis | `skunkworq/uptime`: `deploy/kubernetes/chart` |

Implementation is split into two independently reviewed phases. Phase A ships
only the profiler and a committed sizing/ownership matrix containing every
controller and container, evidence coverage, current and proposed resources,
placement class, owning repository/file, and risk classification. It performs
no workload or infrastructure mutation. Phase B receives its own finite
implementation plan only after the matrix is reviewed and explicitly approved;
that plan contains the exact chart, Application, and Terraform edits.

## Data and Rollout Flow

```text
Metrics API + Core API
        |
        v
24-hour local workload profile
        |
        v
reviewed per-container P95/P99 sizing and ownership matrix
        |
        v
source chart / Application changes
        |
        v
one-workload rollout and health gate
        |
        v
sequential non-forced drain rehearsal for every core node
        |
        v
two-hour compacted-layout soak
        |
        v
Terraform/Vultr core pool 3 -> 2
        |
        v
runtime, health, and forecast-cost verification
```

## Rollout Gates

### Before resource changes

- The profile window is at least 24 hours with at least 90% sample coverage.
- Every long-running container has its own usable CPU and memory series. Every
  short-lived container has either a representative reviewed run or an explicit
  unchanged-resource decision.
- Current restarts, OOMs, health failures, and pending Pods are understood.
- The sizing/ownership matrix is committed and explicitly approved before any
  Phase B resource or placement change.
- Proposed values render successfully from the owning chart or Application.
- The rendered diff changes only the intended resources and placement fields.

### Before drain

- Every scheduled workload has explicit CPU and memory requests.
- All Deployments and StatefulSets are available and all Paprika Applications
  report healthy.
- There are no unexplained OOM kills, restart increases, pending Pods, or node
  pressure conditions.
- For each node and for each pool aggregate, P99 memory is below 75% and P95 CPU
  below 65% of post-change allocatable capacity over a complete 24-hour
  evidence cohort. Missing coverage blocks the drain.
- Hard affinity, volume topology, PDB, and taint constraints are satisfiable on
  two core nodes plus search.
- No workload or platform component references a concrete core hostname.

### Drain and soak

- Rehearse provider-selected removal by testing each core node sequentially.
  Cordon and drain one node, complete the soak, then uncordon it and wait for
  Ready scheduling before testing the next node.
- Drain without `--force`, without deleting unmanaged Pods, and without
  bypassing PDB safety. DaemonSets are ignored through the standard drain
  mechanism.
- Require every evicted workload to become Ready and every public and internal
  health check to pass.
- Exercise a Paprika repository fetch, reconciliation, and release cycle.
- Hold each compacted layout for at least two hours, producing 24 expected
  five-minute samples. At least 90% must be present. For every remaining node
  and pool aggregate, P95 CPU must stay below 65% and P99 memory below 75%.
- Monitor restarts, scheduling, node pressure, Gateway routes, and Application
  health throughout each soak.
- Any failed gate stops the rollout and uncordons the node.
- All core nodes must be uncordoned, Ready, and schedulable after the final
  rehearsal and before Terraform is applied.

### Provider scale-down

- Apply the reviewed Terraform change from three core nodes to two.
- The removed node is treated as provider-selected; therefore every core node
  must pass the individual drain rehearsal and be fungible before the change.
- Wait for the VKE pool, Kubernetes nodes, and all workloads to stabilize.
- Repeat the health and Paprika workflow checks after provider reconciliation.
- If the provider operation leaves any surviving node unschedulable, uncordon
  it immediately, re-read pool state before retrying any provider call, and
  restore the core pool to three if two Ready schedulable core nodes cannot be
  established.

## Failure Handling and Rollback

Resource changes roll out one workload at a time. A failed health check,
rollout timeout, OOM, restart increase, pending Pod, or node pressure condition
immediately stops the sequence and reverts that workload's GitOps change.

Before provider scale-down, rollback is to uncordon the rehearsal node and
revert the relevant workload commit. After provider scale-down, rollback is to
restore the Terraform baseline and maximum to three, apply it, wait for the
replacement node to become Ready and schedulable, and then revert placement or
sizing changes if required. The rollback Terraform plan and operator runbook
are validated before scale-down; an actual third-node purchase is performed
only when rollback is needed. No rollback deletes persistent volumes or changes
the search pool.

Transient Vultr or Kubernetes write timeouts are not retried blindly. The
operator first re-reads the pool, node, Deployment, and Application states to
determine whether the prior action completed.

## Validation and Testing

### Local and static validation

- Unit tests cover metrics parsing, owner resolution, missing-data handling,
  percentile calculations, safety margins, rounding, decrease caps, and
  under-requested workloads.
- Fixed fixtures prove that requests and usage are reported independently.
- Every affected Helm chart passes lint and deterministic template tests.
- Terraform passes formatting and validation; its plan changes only the core
  pool baseline and maximum.
- Kubernetes server-side dry-run accepts every rendered resource.

### Runtime validation

- Rollout status succeeds for each changed Deployment or StatefulSet.
- Desired, available, and ready replicas match.
- No new OOM, CrashLoopBackOff, scheduling, or node-pressure events occur.
- PDBs, PVCs, Services, Gateway, HTTPRoutes, Certificates, and public health
  endpoints remain healthy.
- A Paprika source refresh, repository render, reconciliation, and release
  completes during the compacted soak.
- Post-drain and post-scale samples remain inside the approved CPU and memory
  gates.

### Cost validation

- Cloud Guardian inventory reports two active core nodes and one search node.
- The Vultr pool reports baseline and maximum quantities of two for core.
- The estimated recurring compute run rate falls by approximately $20/month.
- Deployment acceptance uses the Vultr core-pool run rate: approximately $60
  before and $40 after scale-down. This forecast does not claim realized
  savings.
- A separate, non-blocking follow-up compares the core-pool invoice line items
  after one complete billing month against the pre-change baseline. Cloud
  Guardian records that result as realized savings or explains any variance.

## Security and Privacy

- No Vultr API keys, kubeconfig material, Secret values, environment values, or
  Helm secret overrides enter profiler output, commits, logs, or command lines.
- The profiler uses read-only access to Pods, owner resources, nodes, and the
  Metrics API.
- Local evidence files are excluded from source control and removed after the
  approved per-container sizing matrix retains the non-secret summary.
- Application logs and payloads are outside the profiler's scope.

## Acceptance Criteria

- Two core nodes and one search node are Ready.
- All workloads are scheduled with no unexpected pending Pods.
- All Paprika Applications and public health checks are healthy.
- During each two-hour compacted rehearsal, every remaining node and pool
  aggregate has at least 90% sample coverage, P99 memory below 75%, and P95 CPU
  below 65%.
- No increase in OOMs, restarts, node pressure, or failed Paprika workflows.
- Workload requests and limits are backed by the recorded evidence table.
- Meilisearch remains search-pinned and its persistent volume remains intact.
- Cloud Guardian shows the expected inventory and approximately $20/month lower
  recurring compute cost.
- Phase A's complete sizing/ownership matrix is committed and approved before
  Phase B begins.
- The documented rollback to three core nodes has been validated through a
  Terraform plan and operator runbook review.
- Deployment acceptance records forecast run-rate reduction. Realized savings
  are tracked separately after one complete Vultr billing month and do not
  block safe rollout completion.
