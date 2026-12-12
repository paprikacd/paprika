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

## Open the Workloads console

From the repository root, build the console and start a private cluster with the compute emulator.

```sh
(cd ui && npm ci && npm run build -- --webpack)
task sandbox:local -- -serve -console-dir ui/out
```

Open the printed loopback URL. Choose **Fleet → Workloads** and select `build-session`. **Overview** shows resource requests, the latest provider sample, conditions and the last run. Open **Lifetime** for creation and expiry times. A failed readiness condition appears directly under the instance actions. On a narrow screen, **Inventory** returns to the selected row. **Runs** includes attempts, exit codes and published artifact names. **Placement** shows the adapter, opaque instance ID, selector and reported capabilities.

To create another local instance, enter namespace `paprika-sandbox-local`, project `research-team`, image `busybox:1.37`, and choose **Deny** for network egress. The emulator accepts up to 2 CPU and 1 GiB memory. Leave provider labels empty or use `provider=local-emulator`. Once Ready, submit `/bin/echo` with one argument per line. **Terminate** requests cleanup of the selected instance. The lab exposes only the five workload RPCs with the namespace's editor identity. Interrupt the lab to remove its private control plane.

To run the browser acceptance check, set `PAPRIKA_WORKLOADS_URL` to the URL printed by the lab and run `node ui/e2e/workloads-console.e2e.mjs` with Playwright Chromium installed. The check creates its own workload, submits an echo run and requests cleanup. Set `PAPRIKA_SCREENSHOTS` to a directory to capture the 1440 px and 390 px layouts.

### Provider observations

Console RBAC rules grant `read` or `write` on the `workloads` resource in the permitted namespace and AppProject. A reader can inspect runs and conditions. A writer can submit and terminate instances in that project.

An adapter reconciler reads the requested image, CPU, memory, lifecycle and provider selector from `Sandbox.spec`. At binding it sets `status.providerRef` to its adapter name and opaque instance ID, plus a region when available. The binding is immutable for that Sandbox UID. It publishes supported capabilities and lifecycle conditions on `Sandbox.status`. The console discovers adapter names and capabilities from those observations, so adding an adapter requires no frontend registration. An adapter with metering can publish `status.usage.observedAt` with one or more of `cpuMillicores`, `memoryBytes` and `accruedCharge`. The charge is cumulative for the Sandbox UID, expressed in millionths of the three-letter currency in the same object. Omitted fields display as **Not reported**. A reported zero remains visible. The local emulator models execution and lifecycle and ordinarily leaves usage unreported.

## Use a Kind cluster

With Kind, kubectl and a running container engine available, use `task sandbox:kind`. Add `-- -serve` for interactive use. Each invocation creates a uniquely named cluster and a private kubeconfig, installs the same objects, runs the same checks, then deletes that cluster on exit. Your active kubeconfig is independent of the lab.

## Run containers through a Paprika agent

The agent acceptance test builds the current `./cmd` manager, loads it into a fresh Kind cluster, and starts `/manager --mode=agent` in its own namespace. An opt-in lab provider sends the workload Pod manifest to that agent over its real apply endpoint. It uses the Kubernetes exec API to run commands inside the bound Pod. The workload has no service account token, runs as a non-root user and has a read-only root filesystem. A namespace NetworkPolicy denies workload ingress and egress.

A Docker host with Buildx, Kind, kubectl, Go and Node can run the test. Use an unprefixed export of the UI. Build and run from the repository root.

```sh
(cd ui && npm ci && npm run build -- --webpack && npx playwright install chromium --only-shell)
bash hack/sandbox-agent-e2e.sh
```

Chromium creates a BusyBox workload and submits a unique echo argument, a hostname lookup and a failing command. A direct Connect client and an authenticated fleet MCP client each submit their own echo command. Chromium displays both outputs. The MCP client checks reader scope and confirmation before execution. The Connect client retries the same run name and expects HTTP 409. The test matches the output, exit codes and browser run history to the original Sandbox UID, the agent-managed Pod UID and the kubelet's container and image IDs. It terminates the workload through the console, waits for both Kubernetes objects to disappear, and confirms deletion of the private cluster. The printed evidence directory contains the JSON receipt and desktop and mobile screenshots. Set `PAPRIKA_SCREENSHOTS` to choose the directory. The Kind provider supports BusyBox 1.37, a maximum lifetime, deny egress and the four acceptance commands. It leaves usage unreported.

The [recorded Kind run](https://github.com/paprikacd/paprika/actions/runs/46790147733) includes the [execution and cleanup receipt](../../.deslop-reviews/workloads-2026-12-02/live-agent/agent-receipt.json).

### Verify Pod scheduling on Kind or Micropod

The Kind test also exercises concurrent Pod submission and an agent restart. Eight submissions for one gated Pod must converge. The scheduler must report the gate and an unmatched node selector, and the agent must reject a name occupied by another owner. Clearing the gate must produce container output. Replaying the submission through a fresh agent must preserve both the Pod UID and the running container ID.

To run just the scheduling check on a ready Micropod k3s cluster, load a locally built Linux agent image for the node architecture and point the check at that cluster. The image archive must contain the tag supplied to `--agent-image`. The test creates a temporary namespace, verifies its removal, and leaves the nodes and their labels alone.

```sh
micropod k8s load ./agent.tar
kubeconfig="$(micropod k8s kubeconfig)"
context="$(kubectl --kubeconfig "$kubeconfig" config current-context)"
python3 hack/test-agent-pod-scheduling.py --kubeconfig "$kubeconfig" --context "$context" \
  --agent-image paprika-sandbox-agent:local
```

### Run the same test on Agent37

Start with the [read-only workspace check and provider capability matrix](agent37-capabilities.md). It can verify inventory access and summarize compute spending without starting a VM.

Use a funded Agent37 workspace and provide its API key in the invoking process's environment. The runner creates one metered Ubuntu VM with 4 vCPUs, 16 GB of RAM and 56 GB of disk. It fetches the exact public Paprika commit, builds the agent and console inside the VM, and exercises the loopback console, Connect API and fleet MCP. The guest requires no workspace key or GitHub credential.

```sh
python3 hack/agent37-e2e.py --commit "$(git rev-parse HEAD)" --output ./agent37-evidence
```

Choose a new output directory and a commit already available in `paprikacd/paprika`. Set `AGENT37_API_KEY` in a secret store before starting. The runner records its ownership marker before provisioning. It retrieves the receipt, both viewport captures and the command history, deletes only the VM matching that marker, and verifies its absence in the provider inventory. A failed or interrupted run retains the receipt with the last known VM state. If the provider cannot confirm deletion, use the receipt's name and ID to find the VM in your workspace.

The **Agent37 hosted workload acceptance** GitHub Actions workflow runs this command on a typed repository dispatch from the default branch (`gh api repos/paprikacd/paprika/dispatches --method POST -f event_type=agent37-e2e`). Configure the same secret in the repository environment named `agent37-e2e` to enable it.

The same guest bootstrap works through the signed-in Agent37 Playground's **Exec** operation. Clone the pinned revision on a disposable `agent37-ubuntu` VM, run `bash hack/agent37-vm-e2e.sh` there, collect the printed evidence directory, then delete the test VM. Hosting Kind on Agent37 exercises the real Paprika agent and container runtime. Per-workload Agent37 provisioning and placement are tracked in [#282](https://github.com/paprikacd/paprika/issues/282). [Agent37 VM documentation](https://www.agent37.com/docs/agents-api/vm-instances).

The 2 December 2026 hosted acceptance run executed five commands on one container. It verified the UI, direct Connect and authenticated MCP results, including a failing command and duplicate-run rejection. The test VM was absent from Agent37 after teardown. The [independent Kind run](https://github.com/paprikacd/paprika/actions/runs/46796274565) repeats the protocol and non-root image checks.

### Test recovery across an Agent37 VM stop and start

Inside the disposable VM, use a persistent Kind cluster with the agent image loaded, a default storage class that dynamically provisions and deletes volumes, and a kubeconfig saved on the VM's disk. Supply the same checkpoint file to all three phases.

```sh
state="$PWD/recovery.json"
context="$(kubectl --kubeconfig "$kubeconfig" config current-context)"
recovery() {
  python3 hack/test-agent37-vm-recovery.py "$1" --kubeconfig "$kubeconfig" --context "$context" --state "$state"
}
recovery prepare
```

After `prepare` exits successfully, use Agent37 to stop the VM, confirm its stopped state, start the same instance, and wait for its original Kind node and Kubernetes API. Record those provider transitions alongside the checkpoint. The guest checks alone cannot establish that a provider stop occurred.

From the same directory on the resumed VM, rerun the shell definitions above and run `recovery verify`, then `recovery cleanup`. The checkpoint records both boot IDs, the Pod, PVC and PV identities, the proof file's SHA-256, container IDs and restart counts. Verification replays the workload through a second agent, races two different owners for one Pod, and retries a quota-denied Pod through the peer after capacity becomes available. Cleanup waits for namespace deletion and volume reclamation. Collect the checkpoint before deleting the cluster and test VM.

## What the emulator smoke test covers

| Check | Evidence |
| --- | --- |
| Provision and run | The sample becomes Ready, the provider records one execution by run UID, and SandboxRun reports the same exit code. |
| Recover an interrupted reconciliation | The test discards the controller and client after the provider commits the result. A fresh client reapplies both samples. The instance UID, provider resource version and execution attempt stay the same. |
| Fail a command or reject a target | The simulated nonzero command reports exit 1. A stale Sandbox UID and an unsupported command fail before execution and have no exit code. |
| Replace a lost instance | The test removes a provider record after the run claims its target. The Sandbox becomes Degraded and the run becomes Unknown. Recreating the Sandbox with the same name gives it a new UID and an empty execution ledger. |
| Reclaim instances | Idle expiry and maximum lifetime each remove the Sandbox and its provider record. A deliberately held provider deletion keeps the Sandbox finalizer in place until cleanup finishes. The one-shot run checks for an empty inventory. |

Kubernetes handles discovery, authentication, RBAC, schema validation, server-side apply, status writes and persistence. The emulator represents each instance and its execution receipts in one namespace-scoped ConfigMap. It models the sample BusyBox image, deny egress, up to 2 CPUs and 1 GiB, and the `/bin/echo`, `/bin/true` and `/bin/false` command fixtures. The provider simulates the command results in memory and commits them to Kubernetes. Workload containers, guest agents, cloud networking and resource isolation need a compute adapter. Production lifecycle and run controllers are tracked in [#281](https://github.com/paprikacd/paprika/issues/281) and [#283](https://github.com/paprikacd/paprika/issues/283).

## Inspect registered sandbox workers

For the local Micropod demo and the steps to attach a hosted worker, see [Compute provider demo](compute-console.md).
