# Virtual Kubelet Sandbox Pool-Node Prototype & Non-Conformance Boundary

> **Non-Conformance Disclaimer (#287):** The Paprika Virtual Kubelet pool-node projector
> (`internal/sandboxes/vk_projection.go`) is an **experimental, feature-flagged adapter**
> (`VirtualKubeletConfig.Enabled = false` by default). It does **not** implement general
> Kubernetes node conformance, pod networking (CNI), CSI storage, or arbitrary DaemonSets.
> Workloads that require general Kubernetes Pod semantics must remain on native cluster nodes.

## Supported Restricted Pod Subset

A Pod targeting a sandbox pool node is accepted **only** when it satisfies all of:

1. **Single batch container** (`len(spec.containers) == 1`, no `initContainers`, no `ephemeralContainers`).
2. **Explicit command/args** suitable for translation to `SandboxRun.spec.command`.
3. **Unprivileged execution** (`privileged != true`, no added Linux capabilities).
4. **No host namespace sharing** (`hostNetwork`, `hostPID`, and `hostIPC` are all `false`).
5. **No CSI, PVC, or hostPath volumes** (artifact exchange uses `SandboxRun.spec.artifactPaths`).
6. **No kubelet lifecycle probes** (`livenessProbe`, `readinessProbe`, `startupProbe` omitted).
7. **Not owned by a DaemonSet**.

## Explicit Rejection Matrix

| Pod Feature | Sandbox Pool Behavior | Reason |
| --- | --- | --- |
| `hostNetwork`, `hostPID`, `hostIPC` | Rejected (`ErrPodSubsetUnsupported`) | External sandboxes enforce isolated tenant networks and default-deny ingress |
| `PersistentVolumeClaim`, `CSI`, `hostPath` | Rejected (`ErrPodSubsetUnsupported`) | External sandbox providers do not attach cluster CSI volumes |
| `securityContext.privileged` / `capabilities.add` | Rejected (`ErrPodSubsetUnsupported`) | Violates multi-tenant sandbox isolation |
| `initContainers`, `ephemeralContainers`, multi-container | Rejected (`ErrPodSubsetUnsupported`) | `SandboxRun` models a single fenced process invocation |
| `livenessProbe`, `readinessProbe`, `startupProbe` | Rejected (`ErrPodSubsetUnsupported`) | Health monitoring uses provider heartbeats, not kubelet probes |
| `DaemonSet` owner reference | Rejected (`ErrPodSubsetUnsupported`) | Pool nodes are elastic virtual capacity, not cluster hosts |

## Lifecycle Mapping

| `Sandbox` / `SandboxRun` State | Projected `Pod.status.phase` |
| --- | --- |
| `Sandbox` `Pending` / `Provisioning`, `RunPending` | `Pending` |
| `RunRunning` | `Running` |
| `RunSucceeded` | `Succeeded` |
| `SandboxFailed` / `SandboxTerminating` / `RunFailed` | `Failed` |
| `RunUnknown` (replay blocked) | `Unknown` |

Use `paprika sandboxes vk-check <pod.yaml>` to validate whether a Pod manifest fits inside the
supported sandbox subset before enabling the feature flag.
