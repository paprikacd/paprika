# Multi-Cluster Kubernetes Deployments: Topologies, Ring Promotion, and Failure Isolation

Multi-cluster Kubernetes delivery reduces blast radius across regions and environments, but only when promotion rings, credential boundaries, and failure isolation prevent a broken change or target outage from cascading across clusters.

## Three Connection Topologies

| Topology | How Control Plane Reaches Target | Tradeoffs |
| --- | --- | --- |
| **In-cluster** | Local ServiceAccount | Simplest; suitable for dev/management cluster only |
| **Direct kubeconfig** | Management cluster dials target Kubernetes API | Simple setup; requires reachable target API endpoint and rotated least-privilege credentials |
| **Agent / Satellite** | Outbound pull/heartbeat from private target cluster | Works behind NAT/firewalls; separates inventory observation from write credentials |

## Ring-Based Multi-Cluster Stage Example

```yaml
apiVersion: pipelines.paprika.io/v1alpha1
kind: Stage
metadata:
  name: prod-eu
  namespace: fleet
spec:
  name: prod-eu
  ring: 2
  cluster:
    name: eu-west-prod
    mode: agent
  templates:
    - storefront
  approvalGates:
    - name: prod-eu-approval
      type: manual
      required: true
```

## Failure Modes and Operational Boundaries

- **Stale inventory vs write reachability:** A satellite reporting healthy node/pod inventory proves read/telemetry connectivity — not that deployment write credentials or RBAC roles are valid. Run a target-aware preflight check before promoting.
- **Unreachable cluster stalling other rings:** Isolate cluster health checks and provider API enrichment so a cloud provider API timeout degrades only that cluster's enrichment state without failing unrelated cluster reconciliations.
- **Blast-radius recovery:** Keep separate `Stage` records per failure domain (staging -> canary region -> remaining production regions) with explicit approval or automated SLO gates between rings.

## Running This in Paprika

Read the [Multi-Cluster Delivery Guide](../../../docs/guides/multi-cluster.md) and try [Example 04: Multi-Cluster Staged Release & Recovery](/paprika/examples/).
