# Sandbox and SandboxRun API decisions

Proposed for maintainer review under #278. The admission and installation paths below ship with #280. The [control-plane PRD](sandbox-native-control-plane-prd.md) tracks the provider and controller milestones in epic #277.

## What an application submits

A namespaced `sandboxes.paprika.io/v1alpha1` Sandbox declares one isolated compute instance. Its project, acceptable providers, image, CPU, memory, network policy and execution mode describe what must run. A separate SandboxRun names that Sandbox and supplies an argv vector. Applications can omit the provider selector and leave placement to the platform. A platform operator configures provider access independently. The existing Application, Release and Pipeline APIs continue to use their current execution paths.

Install through the regular Helm CRD templates or the CRD Kustomization. In a namespace where the submitting identity can create both kinds, the following applies the two sample objects and inspects what Kubernetes stored.

```sh
kubectl apply --server-side --validate=strict -n my-team -k config/samples/sandboxes
kubectl get sandboxes,sandboxruns -n my-team
kubectl get sandbox build-session -n my-team -o yaml
```

The API server persists requests and applies defaults. Status starts empty. The opt-in [Kubernetes compute controller](../guides/sandbox-compute.md) places supported workloads on Kubernetes node pools and RuntimeClasses, enforces maximum lifetime, and executes bounded commands on the bound Pod. The broader lifecycle and execution milestones are tracked in #281 and #283. The [local sandbox guide](../guides/local-sandbox.md) exercises these contracts with a development compute emulator.

## Identity, ownership and recovery

- A Sandbox belongs to the AppProject named in its own namespace. A SandboxRun resolves its Sandbox in the run's namespace. A reference accepts a local object name. The run can also supply the expected Sandbox UID. Strict field validation rejects a namespace in the reference. Kubernetes can accept the objects in any order. Before any external action, the controller must resolve the object, verify its UID and project policy, and reserve quota.
- The Sandbox UID identifies one instance across reconcile retries and spec generations. Placement chooses an eligible adapter and records its non-secret instance ID in status. Once recorded, admission prevents removal or replacement of this binding. Only lifetime bounds can change in the spec. Moving an instance to another provider or project requires a new Sandbox.
- The lifecycle controller must persist its finalizer before the first provider call, reuse its original create key across retries and TTL edits, and recover a lost response by ownership identity. `Pending`, `Provisioning`, `Ready`, `Degraded`, `Failed` and `Terminating` describe observed phases. Deletion and expiry converge on the same cleanup path. Release the finalizer only after the provider confirms absence. An unreachable provider leaves cleanup pending.
- A run's entire spec is immutable. The execution controller must persist the resolved Sandbox UID, attempt and lease epoch before dispatch. A replacement Sandbox with the same name cannot inherit an active execution. A retry resumes or inspects the existing execution first. An ambiguous outcome yields `Unknown` when the provider cannot establish what happened. A new attempt requires a known retryable outcome, remaining time and an available attempt. `exitCode` is absent until known, including when the process never started. An observed exit of zero is stored explicitly.
- Conditions carry their observed generation. Readiness and completion require controller observations. The helper editor role can change desired state and read status. The status subresources isolate controller writes. Installers grant a tenant access by binding the helper role in the intended namespace. Neither helper installs a binding.

## Admission defaults and limits

| Field | Default | Accepted values |
| --- | --- | --- |
| Sandbox provider selector | Empty | Kubernetes label selector evaluated by placement |
| Sandbox CPU and memory | Both required | Positive Kubernetes quantities, such as `500m` and `256Mi`. Quote plain integers above 2,147,483,647 |
| Maximum lifetime | 7,200 seconds from creation | 1–86,400 seconds, including provisioning |
| Idle lifetime | Omitted | 1 second through the requested maximum lifetime |
| Egress policy | `restricted` | Project-restricted egress or `deny`. Both require closed ingress |
| Guest agent | `preferred` | `required`, `preferred`, `disabled` |
| Run timeout | 600 seconds | 1–86,400 seconds. Execution also ends at sandbox expiry |
| Run attempts | 1 total | 1–3 including the initial attempt |
| Run command and exports | Command required, exports optional | 1–128 ordered arguments, up to 32 distinct absolute guest paths |

These limits define the alpha API envelope. Project policy and provider capabilities may further limit a request. Credentials, access tokens, signed URLs and stdout do not belong in status. Exported results are identified by names of same-namespace Paprika Artifacts.

## Kubernetes compatibility

| Interface | Owner | Availability and semantics |
| --- | --- | --- |
| Namespaced CRUD, discovery, apply, watch, status | Kubernetes API server | Implemented for both CRDs. Samples, schema defaults, validation and status isolation are exercised by the contract tests |
| One instance, placement, TTL and deletion | Paprika lifecycle controller | #281. Finalized cleanup and confirmed absence precede release of ownership |
| Isolation, egress, quotas and credentials | Project policy and provider adapter | #279, #282, #284. Reject unmet requirements before dispatch, including restricted egress with no enforceable policy |
| Exec, exit codes, artifacts and logs | Paprika execution controller and adapter | #283. A guest argv targets the bound instance. Artifact resolution is guest-scoped. Delivery requires verified provider support |
| Ordinary Pods, Nodes and Services | Kubernetes scheduler, kubelet and network implementations | No Pod or Node is registered by this API. Native CNI routing, probes, host modes and Service discovery are outside this contract |
| Filesystem and volumes | Provider | Ephemeral guest storage for Sandbox resources. The attached-worker bridge supports bounded `emptyDir` and optional node-local PVCs on native Pods and Jobs. [Worker scratch storage](../guides/compute-console.md#use-scratch-disk-for-a-short-lived-worker) |
| Pipeline executor and optional Pod projection | Paprika integrations | #285 keeps the current Job default. #287 separately evaluates an opt-in pool node and a restricted Pod subset |

## Versioning and migration

Both CRDs initially serve and store only v1alpha1. Compatible additions need defaults or optional fields that allow existing stored objects to be read and updated. Preserve immutable spec and binding semantics across version conversions. An incompatible change needs a new served version, round-trip conversion tests for existing objects and a staged storage migration. Switch clients first, rewrite stored objects and verify `status.storedVersions` before retiring the old version. A schema migration must preserve Kubernetes UIDs and external identities and must never cause a fresh provision or execution.
