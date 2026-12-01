# Run a Sandbox locally

Start this from the Paprika checkout with Go and Task installed. It creates a private Kubernetes API server and etcd, installs the AppProject, Sandbox and SandboxRun CRDs, applies the shipped samples as a namespace editor, and prints a JSON receipt. It removes the control plane and its temporary kubeconfig on exit.

```sh
task sandbox:local
```

The first run downloads the Kubernetes 1.37.0 envtest binaries into the standard setup-envtest cache. For an offline run, set `KUBEBUILDER_ASSETS` to a directory containing `kube-apiserver`, `etcd` and `kubectl` for your OS and architecture. The equivalent Go command is `go run ./hack/sandbox-local`.

## Submit a run with kubectl

Keep the control plane and emulator running in one terminal. The sample Sandbox stays available until its TTL expires, you delete it, or you stop the lab with Ctrl+C.

```sh
task sandbox:local -- -serve
```

Copy the kubeconfig path printed by the lab into the second terminal. Use it on each command. The sample lives in `paprika-sandbox-local` and belongs to the `research-team` AppProject.

```sh
PAPRIKA_LAB_CONFIG='/path/printed/by/the/lab/kubeconfig'
labctl() { kubectl --kubeconfig "$PAPRIKA_LAB_CONFIG" -n paprika-sandbox-local "$@"; }

labctl get sandboxes,sandboxruns
labctl --as=paprika-local-editor --as-group=system:authenticated apply --server-side --validate=strict -f - <<'YAML'
apiVersion: sandboxes.paprika.io/v1alpha1
kind: SandboxRun
metadata:
  name: interactive-client
spec:
  sandboxRef:
    name: build-session
  command: ["/bin/echo", "independently submitted"]
YAML
labctl wait --for=condition=Succeeded sandboxrun/interactive-client --timeout=30s
labctl get sandboxrun interactive-client -o jsonpath='{.status.phase}{" exit="}{.status.exitCode}{"\n"}'
labctl get configmap -l sandboxes.paprika.io/local-instance=local-emulator -o yaml
```

The run reports `Succeeded exit=0`. The provider record contains the stdout under the key matching `status.executionID`. The last command uses the lab administrator's access to inspect that record. Submit a new run name to request another execution.

## Use a Kind cluster

With Kind, kubectl and a running container engine available, use `task sandbox:kind`. Add `-- -serve` for interactive use. Each invocation creates a uniquely named cluster and a private kubeconfig, installs the same objects, runs the same checks, then deletes that cluster on exit. Your active kubeconfig is independent of the lab.

## What the smoke test covers

| Check | Evidence |
| --- | --- |
| Provision and run | The sample becomes Ready, the provider records one execution by run UID, and SandboxRun reports the same exit code. |
| Recover an interrupted reconciliation | The test discards the controller and client after the provider commits the result. A fresh client reapplies both samples. The instance UID, provider resource version and execution attempt stay the same. |
| Fail a command or reject a target | The simulated nonzero command reports exit 1. A stale Sandbox UID and an unsupported command fail before execution and have no exit code. |
| Replace a lost instance | The test removes a provider record after the run claims its target. The Sandbox becomes Degraded and the run becomes Unknown. Recreating the Sandbox with the same name gives it a new UID and an empty execution ledger. |
| Reclaim instances | Idle expiry and maximum lifetime each remove the Sandbox and its provider record. A deliberately held provider deletion keeps the Sandbox finalizer in place until cleanup finishes. The one-shot run checks for an empty inventory. |

Kubernetes handles discovery, authentication, RBAC, schema validation, server-side apply, status writes and persistence. The local provider represents each instance and its execution receipts in one namespace-scoped ConfigMap. It models the sample BusyBox image, deny egress, up to 2 CPUs and 1 GiB, and the `/bin/echo`, `/bin/true` and `/bin/false` command fixtures. The provider simulates the command results in memory and commits them to Kubernetes. Workload containers, guest agents, cloud networking and resource isolation need a compute adapter. Production lifecycle and run controllers are tracked in [#281](https://github.com/paprikacd/paprika/issues/281) and [#283](https://github.com/paprikacd/paprika/issues/283).
