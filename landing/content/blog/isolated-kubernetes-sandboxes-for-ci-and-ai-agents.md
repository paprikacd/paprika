# Isolated Kubernetes sandboxes for untrusted CI steps and AI coding agents

Running trusted build scripts inside standard Kubernetes `Job` pods is fast, predictable, and well understood. Running **untrusted code**—third-party pull-request builds, dynamic package installs, or autonomous AI coding agents executing generated shell commands—on the same shared Kubernetes worker nodes is a completely different threat model.

A container escape, unrestricted outbound egress, or an orphaned remote VM left billing overnight turns a simple CI or agent experiment into a security and FinOps incident. Yet forcing *every* benign pipeline step onto heavy microVMs slows down routine builds and adds operational drag.

Paprika solves this with an **opt-in Sandbox Execution Control Plane** (`sandboxes.paprika.io/v1alpha1`) that keeps native Kubernetes `Job`s as the fast default while routing untrusted CI steps and agent workloads into policy-enforced, lease-fenced, provider-backed sandboxes on demand.

<Focus eyebrow="Review the Sandbox API" badge="sandboxes.paprika.io/v1alpha1" title="Inspect Paprika's Sandbox Execution Control Plane guide" href="../../../docs/guides/sandboxes.md" cta="Read Sandbox guide">
Review the `Sandbox` and `SandboxRun` CRD invariants, `AppProject` quotas, CLI verification commands, and restricted Virtual Kubelet conformance rules.
</Focus>

## Why standard Kubernetes Jobs are not enough for untrusted execution

Even with hardened `SecurityContext` settings and `NetworkPolicy`, shared Kubernetes nodes expose real blast-radius edges when running untrusted code:

- **Shared host kernel:** Standard containers share the worker node's Linux kernel, making kernel vulnerabilities a direct path to neighboring pods and node credentials.
- **Retry double-execution hazards:** When an external sandbox provider times out mid-dispatch, naive retry loops can spin up duplicate remote sandboxes or replay side-effecting commands blindly.
- **Orphaned cloud compute:** If a `Job` or `Pipeline` is deleted mid-flight—or the controller restarts after a provider `Create` call returns a dropped TCP connection—remote sandboxes leak silently and burn budget.
- **Cross-namespace secret leakage:** Giving a shared sandbox controller cluster-wide secret access risks letting one tenant reference another namespace's provider credentials.

## Keep Kubernetes Jobs as default; opt in with annotations

Paprika never forces a binary choice between native Kubernetes `Job`s and remote sandboxes. By default, `Pipeline` steps continue executing as standard Kubernetes `Job`s with zero extra hops.

When a specific step runs untrusted code—such as a PR test harness or an AI agent sandbox—opting in requires only two explicit annotations on the step:

- `sandboxes.paprika.io/executor: sandbox`
- `sandboxes.paprika.io/project: <app-project-name>`

Paprika's pipeline bridge (`internal/sandboxes/pipeline_bridge.go`) translates that step into same-namespace `Sandbox` and `SandboxRun` CustomResources governed by the target `AppProject`.

## Five control-plane invariants for safe sandbox execution

Every external execution boundary in Paprika is built to fail closed rather than assume happy-path provider APIs:

| Control-plane layer | Implementation invariant | What failure mode it prevents |
| --- | --- | --- |
| **Multi-tenancy & `AppProject` policy** | Enforces allowed namespaces, approved providers, egress modes (`restricted` / `deny`), concurrent/CPU/memory/spend caps, and **same-namespace** credential Secret isolation | Prevents runaway spend, unrestricted internet exfiltration, and cross-namespace credential theft |
| **Capability negotiation & SPI** | Negotiates provider capabilities via `compute.SandboxOffer` with a fail-closed `VerifiedAPISupport` gate, `Idempotency-Key` headers, and automatic secret redaction in logs/errors | Refuses to dispatch workloads when a provider cannot prove required isolation or egress enforcement |
| **Finalizer-first lifecycle & Orphan Sweeper** | Adds `sandboxes.paprika.io/finalizer` *before* any external provider call, recovers lost create responses via `ListOwnedSandboxes` keyed by Sandbox UID, and enforces `maxLifetimeSeconds` / `idleTTLSeconds` | Eliminates leaked remote VMs even across controller crashes or dropped HTTP responses |
| **Execution fencing (`SandboxRun`)** | Pins `status.sandboxUID`, `attempt`, `leaseEpoch`, and `executionID` before dispatch; inspects remote state before retrying; **blocks blind replay on `RunUnknown`** (`exitCode == nil`) | Prevents duplicate side-effecting executions after transient network partitions |
| **Validated output artifacts & telemetry** | Exports only validated absolute paths into same-namespace `Artifact` CRs and emits OpenTelemetry metrics (`paprika_sandbox_*`); optional warm pools are feature-gated off by default and bounded by `MaxHourlyBudgetMicros` | Stops path-traversal artifact exfiltration and keeps warm-pool standby spend strictly capped |

## Verify policy, warm-pool budgets, and Pod conformance from the CLI

Before enabling sandboxes for a team or AI agent workflow, platform engineers can verify every guardrail deterministically using the `paprika sandboxes` CLI:

```sh
# Validate AppProject policy, egress mode, and provider capability negotiation
paprika sandboxes check-policy \
  --project team-alpha \
  --ns alpha-ns \
  --image alpine:3.20 \
  --egress restricted \
  -o json

# Benchmark cold vs. warm pool latency under an explicit hourly budget cap
paprika sandboxes benchmark \
  --samples 10 \
  --warm-enabled=true \
  --target-size 2 \
  --budget-micros 150000

# Check a single-container Pod manifest against the restricted Virtual Kubelet subset
paprika sandboxes vk-check ./pod.yaml
```

The restricted Virtual Kubelet projector (`internal/sandboxes/vk_projection.go`) also maintains an explicit rejection matrix for unsupported features—host networking, privileged containers, hostPath mounts, CNI/CSI assumptions, and DaemonSets—so callers receive an immediate, explicit rejection rather than silently degraded isolation.

<Important title="Isolation complements RBAC—it does not replace it">
Running untrusted code inside a fenced `Sandbox` protects your Kubernetes nodes and outbound network. Combine it with Paprika's split-audience OAuth MCP (`/mcp` vs. `/observe/mcp`) so that even if an AI agent invokes sandboxed execution, its control-plane permissions remain strictly bounded by the human operator's RBAC.
</Important>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Blog · Security" title="Securing AI agents with split-audience OAuth MCP" href="kubernetes-mcp-security-split-audience-oauth-rbac.md" cta="Read article">
Keep telemetry reads and cluster mutations separated by OAuth audience and caller-delegated RBAC.
</Card>
<Card eyebrow="Docs · Sandboxes" title="Sandbox Execution Control Plane reference" href="../../../docs/guides/sandboxes.md" cta="Read reference">
Full CRD table, provider SPI details, and CLI inspection commands.
</Card>
<Card eyebrow="Docs · Pipelines" title="Configure Job-backed delivery Pipelines" href="../../../docs/guides/pipelines.md" cta="Read guide">
Build multi-step Kubernetes delivery pipelines and opt specific steps into sandboxed execution.
</Card>
</CardGrid>
