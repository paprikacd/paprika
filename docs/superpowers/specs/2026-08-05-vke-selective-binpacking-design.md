# VKE Selective Bin-Packing and Core Scale-Down Design

**Date:** 2026-08-05  
**Status:** Approved for implementation planning  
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
- Keep rollback to three core nodes straightforward and tested.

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
ReplicaSets to their owning Deployment, StatefulSet, DaemonSet, or standalone
Pod and records:

- observation time;
- namespace, controller kind, and controller name;
- replica and ready counts;
- per-container and controller CPU usage;
- per-container and controller memory working set;
- current requests and limits;
- node and node-pool placement;
- restart count and last termination reason.

The profiler writes bounded NDJSON locally outside source control. It never
reads application logs, Secret values, environment values, labels, annotations,
or container images. The operator kubeconfig's normal OIDC flow provides
authentication. No new in-cluster component or long-lived service is added.

The evidence window is valid only when it contains at least 24 hours and at
least 90% of the expected five-minute samples. Missing metrics remain unknown;
they are never converted to zero.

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
- No request decreases by more than 50% in one rollout.
- Under-requested workloads increase before node consolidation.
- Trusted bursty APIs may omit CPU limits to avoid CFS throttling. Batch,
  untrusted, or potentially noisy workloads retain a reviewed CPU limit.
- Memory limits remain fail-closed and are normally 25-50% above the proposed
  request. Known caches receive workload-specific headroom.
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

## Data and Rollout Flow

```text
Metrics API + Core API
        |
        v
24-hour local workload profile
        |
        v
reviewed P95/P99 sizing report
        |
        v
source chart / Application changes
        |
        v
one-workload rollout and health gate
        |
        v
cordon + non-forced drain of one core node
        |
        v
two-hour compacted-layout soak
        |
        v
Terraform/Vultr core pool 3 -> 2
        |
        v
runtime, health, cost, and billing verification
```

## Rollout Gates

### Before resource changes

- The profile window is at least 24 hours with at least 90% sample coverage.
- All selected workloads have usable CPU and memory evidence.
- Current restarts, OOMs, health failures, and pending Pods are understood.
- Proposed values render successfully from the owning chart or Application.
- The rendered diff changes only the intended resources and placement fields.

### Before drain

- Every scheduled workload has explicit CPU and memory requests.
- All Deployments and StatefulSets are available and all Paprika Applications
  report healthy.
- There are no unexplained OOM kills, restart increases, pending Pods, or node
  pressure conditions.
- Search-node P99 memory is below 75% of allocatable capacity.
- Core-pool P99 memory is below 75% and P95 CPU is below 65% of the post-change
  allocatable capacity.
- Hard affinity, volume topology, PDB, and taint constraints are satisfiable on
  two core nodes plus search.
- No workload or platform component references a concrete core hostname.

### Drain and soak

- Cordon one core node.
- Drain without `--force`, without deleting unmanaged Pods, and without
  bypassing PDB safety. DaemonSets are ignored through the standard drain
  mechanism.
- Require every evicted workload to become Ready and every public and internal
  health check to pass.
- Exercise a Paprika repository fetch, reconciliation, and release cycle.
- Hold the compacted layout for at least two hours while monitoring usage,
  restarts, scheduling, node pressure, Gateway routes, and Application health.
- Any failed gate stops the rollout and uncordons the node.

### Provider scale-down

- Apply the reviewed Terraform change from three core nodes to two.
- The removed node is treated as provider-selected; therefore every core node
  must be fungible before the change.
- Wait for the VKE pool, Kubernetes nodes, and all workloads to stabilize.
- Repeat the health and Paprika workflow checks after provider reconciliation.

## Failure Handling and Rollback

Resource changes roll out one workload at a time. A failed health check,
rollout timeout, OOM, restart increase, pending Pod, or node pressure condition
immediately stops the sequence and reverts that workload's GitOps change.

Before provider scale-down, rollback is to uncordon the drained node and revert
the relevant workload commit. After provider scale-down, rollback is to restore
the Terraform baseline and maximum to three, apply it, wait for the replacement
node to become Ready, and then revert placement or sizing changes if required.
No rollback deletes persistent volumes or changes the search pool.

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
- Realized savings are confirmed from later Vultr billing data rather than
  forecast alone.

## Security and Privacy

- No Vultr API keys, kubeconfig material, Secret values, environment values, or
  Helm secret overrides enter profiler output, commits, logs, or command lines.
- The profiler uses read-only access to Pods, owner resources, nodes, and the
  Metrics API.
- Local evidence files are excluded from source control and removed after the
  rollout evidence is retained in summarized form.
- Application logs and payloads are outside the profiler's scope.

## Acceptance Criteria

- Two core nodes and one search node are Ready.
- All workloads are scheduled with no unexpected pending Pods.
- All Paprika Applications and public health checks are healthy.
- Search P99 memory remains below 75%; compacted core P99 memory remains below
  75% and P95 CPU below 65% during the validation window.
- No increase in OOMs, restarts, node pressure, or failed Paprika workflows.
- Workload requests and limits are backed by the recorded evidence table.
- Meilisearch remains search-pinned and its persistent volume remains intact.
- Cloud Guardian shows the expected inventory and approximately $20/month lower
  recurring compute cost.
- The documented rollback to three core nodes has been validated through a
  Terraform plan and runbook review.
