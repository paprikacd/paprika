# One binary, six Kubernetes deployments: how Paprika avoids Helm chart and CRD operator sprawl

Platform teams adopting Kubernetes often end up running a second distributed system just to deploy their first one: one Helm chart and CRD suite for GitOps sync, a second operator for canary rollouts, a third controller for workflow pipelines, a fourth deployment stack for dashboards, and a fifth set of webhook relays and alert bots. Every quarterly Kubernetes upgrade turns into a multi-repo version-compatibility matrix.

Paprika takes a deliberately different engineering approach: **one versioned Go binary and one Helm chart**, deployed as **six focused, independently scaled Kubernetes Deployments** that share a single CRD system of record.

![Signal Line architectural illustration of six modular control-plane roles united on one shared datum line plugging into open backends](../../../docs/images/control-plane-six-roles.png)

<Focus eyebrow="Explore the full architecture" badge="Single Binary · 6 Split Roles" title="Read Paprika's Control Plane Architecture guide" href="../../../docs/guides/architecture-overview.md" cta="Read architecture guide">
Inspect all six deployment modes, CRD invariants, `negotiateProtobuf` transport guarantees, and measured steady-state pod footprints.
</Focus>

## The hidden maintenance tax of multi-operator sprawl

Running five independent CNCF/vendor operators inside `kube-system` or `platform` clusters creates four recurring costs that rarely show up in day-one evaluations:

1. **Cross-operator version skew:** Upgrading your GitOps controller breaks an annotation convention expected by your rollout controller or dashboard link generator.
2. **Duplicated informer caches in memory:** Five separate Go controllers each open their own LIST/WATCH streams against `kube-apiserver` for Pods, Deployments, ReplicaSets, and Services—multiplying cluster RAM overhead and apiserver CPU.
3. **Six RBAC and OIDC configurations:** Every time an engineer joins, changes teams, or leaves, access must stay synchronized across separate UIs, CLI tokens, and MCP servers.
4. **Upgrade choreography risk:** Upgrading six independent Helm releases in the right order—with separate CRD migration steps and rollback histories—creates fragile maintenance windows.

## Why one binary deployed as six roles solves both sprawl and blast radius

Building Paprika as a **modular monolith** in a single Go repository does *not* mean stuffing reconciliation, Git rendering, webhooks, streaming, and dashboard queries into one giant pod. In production (`deploymentMode: split`), the exact same immutable `ghcr.io/paprikacd/paprika@sha256:...` image runs six cleanly isolated roles:

| Deployment role | Why it is isolated | Typical live steady-state footprint (Omega VKE) |
| --- | --- | --- |
| **`controller-manager` (`--mode=operator`)** | Leader-elected CRD reconciliation never competes with user HTTP or dashboard queries | `~165 MiB` RAM, `~27m` CPU |
| **`repo-server` (`--mode=repo-server`)** | Isolates Git mirrors, Helm renders, and Kustomize builds from the operator loop | `~53 MiB` RAM |
| **`webhook-receiver` (`--mode=webhook`)** | Terminates external Git webhooks at the edge with minimal cluster permissions | `~21 MiB` RAM |
| **`api-server` (`--mode=api`)** | Serves One Line console, Connect-RPC API, `Paprika Stream`, and Fleet `/mcp` | `~82 MiB` RAM |
| **`observability-gateway`** | Isolates caller-delegated telemetry queries, Secret credentials, and `/observe/mcp` | Scoped per query load |
| **`insights`** | Stores validated dashboards, 20-revision ETag history, and 1:1 pure-Go chart renderer | `~31 MiB` RAM |

One `helm upgrade` rolls all six roles atomically to the exact same verified SHA256 digest with one rollback revision—while each deployment still scales horizontally and carries its own resource limits, readiness probes, and blast-radius boundary.

<Important title="Consolidate the control plane, never lock in the data plane">
Paprika replaces redundant control-plane glue without forcing you off open standards. Your existing Prometheus, Loki, Tempo, Pyroscope, OpenCost, Istio, and Gateway API infrastructure stays untouched and pluggable underneath one unified Kubernetes CRD model.
</Important>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Docs · Architecture" title="Control Plane Architecture & Modular Roles" href="../../../docs/guides/architecture-overview.md" cta="Read guide">
Full breakdown of all six deployment roles, CRD system of record, and open backend boundaries.
</Card>
<Card eyebrow="Blog · Performance" title="Six live pprof passes that cut RSS by 70%" href="profiling-a-go-kubernetes-operator-six-pprof-passes.md" cta="Read deep dive">
How continuous live production profiling kept Paprika's entire control plane lean on VKE.
</Card>
<Card eyebrow="Blog · Architecture" title="The case for monolith platform orchestration" href="the-case-for-monolith-platform-orchestration.md" cta="Read article">
Why unified CRD identity and split-audience OAuth beat stitched six-tool stacks.
</Card>
</CardGrid>
