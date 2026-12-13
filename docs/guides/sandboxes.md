# Sandbox Execution Control Plane

Paprika manages provider-backed isolated compute sandboxes through the `sandboxes.paprika.io/v1alpha1` API (`Sandbox` and `SandboxRun`) while keeping native Kubernetes Jobs as the default pipeline execution backend.

## Architecture & Control-Plane Guarantees

| Capability | Implementation | Invariant |
| --- | --- | --- |
| Lifecycle & Orphan Sweeper (`#281`) | `internal/controller/sandboxes/sandbox_controller.go`, `orphan_sweeper.go` | Adds `sandboxes.paprika.io/finalizer` before any external call, recovers lost create responses via `ListOwnedSandboxes` by Sandbox UID, enforces `maxLifetimeSeconds`/`idleTTLSeconds`, and keeps finalizers until provider deletion is confirmed |
| Provider SPI & Agent37 (`#282`) | `internal/sandboxes/provider.go`, `agent37.go` | Capability negotiation via `compute.SandboxOffer`, fail-closed `VerifiedAPISupport` gate, `Idempotency-Key` headers, automatic secret redaction in logs/errors |
| Execution Fencing & Artifacts (`#283`) | `internal/controller/sandboxes/sandboxrun_controller.go` | Pins `status.sandboxUID`, `attempt`, `leaseEpoch`, and `executionID` before dispatch; inspects before retry; blocks replay on `RunUnknown` (`exitCode == nil`); exports validated absolute paths into same-namespace `Artifact` CRs |
| Multi-Tenancy, Quotas & Policy (`#284`) | `internal/sandboxes/policy.go` | Enforces `AppProject` allowed namespaces, providers, egress policies (`restricted`/`deny`), concurrent/CPU/memory/spend caps, and same-namespace credential secret isolation |
| Opt-In Pipeline Bridge (`#285`) | `internal/sandboxes/pipeline_bridge.go` | Default `Pipeline` execution stays on Kubernetes Jobs; setting `sandboxes.paprika.io/executor: sandbox` + `sandboxes.paprika.io/project` routes steps to same-namespace `Sandbox` + `SandboxRun` |
| OTel Metrics & Warm-Pool Gate (`#286`) | `internal/sandboxes/telemetry.go`, `warm_pool.go` | Emits OpenTelemetry SDK histograms/counters/gauges (`paprika_sandbox_*`); warm pooling is feature-gated off by default and strictly bounded by `MaxHourlyBudgetMicros` |
| Virtual Kubelet Prototype (`#287`) | `internal/sandboxes/vk_projection.go`, [sandbox-vk-conformance.md](../architecture/sandbox-vk-conformance.md) | Feature-flagged restricted single-container Pod projector with explicit rejection matrix for unsupported CNI/CSI/host/privileged/probe/DaemonSet features |

## CLI Inspection & Verification

```sh
# Check AppProject policy and provider capability negotiation
paprika sandboxes check-policy --project team-alpha --ns alpha-ns --image alpine:3.20 --egress restricted -o json

# Run reproducible cold vs warm pool latency & budget benchmark
paprika sandboxes benchmark --samples 10 --warm-enabled=true --target-size 2 --budget-micros 150000

# Validate a Pod manifest against the restricted Virtual Kubelet subset
paprika sandboxes vk-check ./pod.yaml
```
