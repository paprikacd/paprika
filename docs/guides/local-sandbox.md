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

The agent acceptance test builds the current `./cmd` manager, loads it into a fresh Kind cluster, and starts `/manager --mode=agent` in its own namespace. A separate namespace-scoped compute controller selects an operator-defined pool and sends the workload Pod manifest to the agent over its apply endpoint. The [compute pool guide](sandbox-compute.md) includes a kubectl example and the controller configuration for an existing agent. It uses the Kubernetes exec API to run commands inside the bound Pod. The workload has no service account token, runs as a non-root user and has a read-only root filesystem. A namespace NetworkPolicy denies workload ingress and egress.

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

### Run the sandbox cluster fixture on Agent37

Use a funded Agent37 workspace and provide its API key in the invoking process's environment. The runner creates one metered Ubuntu VM with 4 vCPUs, 16 GB of RAM and 56 GB of disk. It fetches the exact public Paprika commit, builds the agent and console inside the VM, and exercises the loopback console, Connect API and fleet MCP. The guest requires no workspace key or GitHub credential.

```sh
python3 hack/agent37-e2e.py --suite workloads --commit "$(git rev-parse HEAD)" --output ./agent37-evidence
```

Choose a new output directory and a commit already available in `paprikacd/paprika`. Set `AGENT37_API_KEY` in a secret store before starting. The runner records its ownership marker before provisioning. It retrieves the receipt, both viewport captures and the command history, deletes only the VM matching that marker, and verifies its absence in the provider inventory. A failed or interrupted run retains the receipt with the last known VM state. If the provider cannot confirm deletion, use the receipt's name and ID to find the VM in your workspace.

Select `workloads` in the **Agent37 hosted workload acceptance** workflow to run this cluster fixture. The default `node` suite runs [Paprika against a Docker-only Agent37 worker](#run-paprika-against-a-docker-only-agent37-worker). Configure the secret in the repository environment named `agent37-e2e`.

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

## Run Paprika against a Docker-only Agent37 worker

Run the `node` suite on the machine that hosts Paprika. It starts the Paprika operator and a private Kind **management** cluster on that machine. The Agent37 VM runs Docker and a small Python worker. Its only input is the desired set of containers for its assigned Node UID. The workspace credential stays with the external controller.

```sh
python3 hack/agent37-e2e.py --suite node \
  --commit "$(git rev-parse HEAD)" --output ./agent37-node-evidence
```

The caller needs Docker, Kind, kubectl, Go, curl, Python 3.11+ and a funded Agent37 workspace key supplied in `AGENT37_API_KEY`. This command creates one metered VM and verifies VM deletion on exit. The manual **Agent37 hosted workload acceptance** workflow also accepts the `node` suite. The workflow uses the `agent37-e2e` environment secret of the same name.

For an existing dedicated worker, set `PAPRIKA_AGENT37_INSTANCE` to its instance ID. To leave the server running for interactive requests, use the following command on the management machine.

```sh
PAPRIKA_NODE_EVIDENCE="$(mktemp -d)" bash hack/agent37-node/server.sh serve
```

The server prints its loopback URL and private kubeconfig. Submit a Deployment through `paprika apply` in the `paprika-lifecycle` namespace. The sample generator below writes a Kubernetes manifest with the selector, toleration, container settings and readiness probe supported by this pilot. The server launcher installs a namespace-local default AppProject for the sample.

```sh
PYTHONPATH=hack/agent37-node python3 -c 'import json, lifecycle; print(json.dumps(lifecycle.bundle("v1", 1)))' > deployment.json
paprika apply -f deployment.json --namespace paprika-lifecycle --name lifecycle-web --server "$PAPRIKA_SERVER"
```

Set `PAPRIKA_SERVER` to the printed URL. Ctrl-C tears down the private management cluster and asks the worker to remove its containers. The existing VM remains billable until its owner deletes it. A failed drain requires checking the worker inventory or deleting the dedicated test VM.

**What the acceptance run observes.** The Kubernetes Deployment controller creates ReplicaSets and Pods on the management plane. The scheduler binds the Pods to the tainted Agent37 Node. The bridge translates the selected Pods into Docker containers and reports their container IDs and readiness back to Kubernetes. The test independently calls the running container's HTTP endpoint through Agent37 exec. It checks one `v1` replica, three `v1` replicas, a rolling change to `v2`, rollback to the scaled release and Application deletion. It checks both Kubernetes ownership and Docker inventory before tearing down the management cluster. The receipt includes the Kubernetes and worker identities.

**Docker-only service fixture.** Use one bridge and one trusted, disposable management cluster with a dedicated worker and namespace. Each Pod runs one digest-pinned OCI image with an explicit command, literal environment variables, and a 100m CPU and 32 MiB limit. Containers use an isolated network namespace, a read-only root filesystem and writable `/tmp`. The optional HTTP readiness check calls `wget` inside the container on loopback port 8080, so the image must include `wget` to use that check. The live worker test used BusyBox. Services, cross-Pod networking, kubelet exec/log streaming, Kubernetes volume mounts and Secrets require capabilities beyond this Docker-only fixture. Unsupported workloads report `UnsupportedPodSpec`. The bridge reconciles again after provider outages. Workloads already started can continue running while a worker is unreachable. [Micropod build and scratch profiles](compute-console.md#run-build-jobs-on-a-boat-worker)

### Node ownership and scale-down

The acceptance runner owns VM creation and deletion. A Pending Pod by itself does not provision a VM. The external bridge creates the Kubernetes Node, binds its identity to the Agent37 instance ID and namespace UID, and reports Ready after it successfully reconciles the worker inventory. The pilot advertises capacity for 12 Pods, 1200m CPU and 384 MiB.

On each reconciliation the bridge reads Pods already bound to the Node, sends their desired state through Agent37 exec and patches Kubernetes status from the reply. The small program on the VM runs for one snapshot at a time. It persists the last sequence, labels containers with the Node and Pod UIDs, and reuses the matching containers on retry.

When the worker reply is missing or invalid, the bridge waits for a new observation before publishing runtime status or finalizing terminating Pods. Status writes include the object UID and resource version. If Kubernetes rejects a stale write, the bridge continues with the other Pods and reads fresh objects on the next pass. A terminating Pod's final delete uses its UID, so a Pod recreated under the same name keeps its own lifecycle.

The workload waterfall shows the bridge's identity checks, assigned Pod list, and Release lookup before provider exec. The guest reports time spent waiting for the inventory lock. After a failed readiness probe, the trace shows how long the bridge waited and whether a Pod watch event or the fallback timer woke it. Open a span's details to see the recorded probe result or status write outcome.

Stopping a standalone bridge leaves containers running. Start the replacement after the old process has exited and use the same Node, namespace and worker identity to resume reconciliation. The disposable server launcher uses `--drain-on-exit` to remove owned containers at shutdown.

Scaling a Deployment to zero removes its containers on the next reconciliation. The managed acceptance run also deletes the VM at teardown, including after a workload failure. It checks the instance ID, name and ownership marker before deletion and confirms absence through the instance endpoint and inventory. If a delete request times out, it reads the instance again before retrying. The `serve` command attaches an existing VM and leaves its lifetime with the caller. A long-lived pool needs a separate controller to create nodes on demand and reclaim idle, owned VMs.

### Micropod as the node runtime

The integration point is the container engine inside the provider VM. Micropod's Linux guest runner serves a Docker-compatible API on `/var/lib/micropod/docker.sock` and uses containerd's CRI. Set `PAPRIKA_AGENT37_RUNTIME=micropod` on the management host when the guest has this engine installed. The bridge checks the engine identity before reporting readiness and routes the worker, HTTP probes and final inventory checks to the same socket. [Engine socket](https://github.com/castlemilk/micropod/blob/ded6407fa4a2a8160209b16e67ddf17d83c7bd9b/guest/runner/docker_engine_linux.go) and [version response](https://github.com/castlemilk/micropod/blob/ded6407fa4a2a8160209b16e67ddf17d83c7bd9b/guest/runner/docker_http_linux.go).

The hosted Ubuntu fixture uses the native Linux AMD64 Micropod runner with containerd, an OCI runtime and CNI inside the worker VM. Keep the image store on the guest disk so a new container can reuse pulled layers. The hosted Agent37 template revision 3 test confirmed one-to-three replica scaling, rollout, rollback and cleanup through Micropod. [Hosted fixture and acceptance backlog](../architecture/sandbox-native-control-plane-prd.md#p5-worker-reliability-backlog)

The earlier 2 December ARM64 fixture verified the service-profile request parser and guest isolation settings. For service startup comparisons, record Kubernetes binding, first worker observation, image availability, container start and first successful HTTP readiness separately. For build Jobs, also record completion and report cache planning and attachment separately from build time. [Boat build benchmark](compute-console.md#boat-benchmark-on-5-december-2026)

To exercise the Paprika worker against a running Micropod engine, select its Docker endpoint and run the following command. Allow capacity for 12 test Pods and one container in a separate ownership pool. The default fixture uses the digest-pinned BusyBox image above and requires it to be cached or pullable.

```sh
DOCKER_HOST="unix://$HOME/.micropod/docker.sock" python3 -B hack/agent37-node/micropod_battle.py \
  --receipt ./micropod-worker-receipt.json
```

The test checks the engine identity, eight concurrent replays, a missing image beside a healthy replica, the 12-Pod limit, stale and conflicting snapshots, stopped and lost containers, HTTP responses after version changes, and cleanup of both pools. To use an offline fixture, supply `--image` with its digest and put `--server-command` last. The fixture must serve its literal `VERSION` on loopback port 8080 and provide `wget`.

The [local Micropod receipt](../../hack/agent37-node/micropod-battle-2026-12-02.json) also records a separate abrupt VM restart and in-container observations of the Linux resource and isolation settings. Paprika retained the original container identity after the restart. The engine reported a new process start time and a zero restart count, so the bridge also compares the last published Kubernetes status to preserve observed restarts.

### Stream node and Pod metrics

The bridge serves a kubelet-style resource summary and a live NDJSON feed on the management host's loopback interface. The `serve` command prints both URLs. For a repeatable port, set `PAPRIKA_NODE_METRICS_PORT=10450` before starting it.

```sh
curl -fsS http://127.0.0.1:10450/stats/summary
curl -fsSN http://127.0.0.1:10450/stats/stream | jq --unbuffered -c \
  '{sequence, status, node: .summary.node.cpu, pods: [.summary.pods[]? | {pod: .podRef.name, cpu: .cpu.usageNanoCores, workingSet: .memory.workingSetBytes}]}'
```

| Source | Measurements | Collection |
| --- | --- | --- |
| Linux node | Cumulative busy CPU in core-nanoseconds, usage rate in nanocores between observations from the same boot, used and available memory in bytes | Reads aggregate `/proc/stat` and `/proc/meminfo` once per sample |
| Docker on cgroup v2 | Per-Pod CPU in nanocores, memory usage and working set in bytes | Verifies each assigned container’s process and cgroup. CPU needs two fresh observations of the same process. |
| Micropod | CPU in nanocores, memory usage and working set in bytes for each running Pod and its one container | Reads the native `/micropod/stats/containers` sampler once per batch and matches full container ID, process start and Kubernetes Pod UID |

The bridge samples independently of reconciliation, with a five-second delay between reads. All subscribers share that sample. Each line is a current snapshot. A reconnect immediately receives the latest state, and a slow reader can skip intermediate sequences. An unchanged sequence is a heartbeat. The bridge keeps one snapshot and admits up to 16 simultaneous streams. The listener is local to the management host. Aggregated Kubernetes Metrics API registration for `kubectl top` is outside this pilot.

A stream frame reports `runningPods`, `completePods`, `podSource`, and a timestamp on each measurement. `partial` means the node is reporting and at least one expected CPU or working-set measurement is missing, or the bridge is still discovering its assignments. A Docker worker reports Pod usage when the container cgroup is identifiable. If the provider is unreachable or the node observation exceeds 20 seconds, the stream emits `unavailable` with a null summary and the summary endpoint returns HTTP 503. Old Pod samples expire after 20 seconds and are discarded immediately when the bridge observes a removal, replacement or restart. The summary endpoint returns its coverage state in the `X-Paprika-Metrics-State` header.

The [local stream receipt](../../hack/agent37-node/metrics-stream-2026-12-02.json) follows one real Micropod container from idle through HTTP load, restart and drain. It records node and Pod source timestamps and how the HTTP handler was exercised. The hosted lifecycle harness also checks the stream against the scheduled Pod UIDs at create, scale, rollout, rollback and deletion when Micropod is selected.

### Sailbox worker Nodes

A Sailbox supplies one Linux worker. The Paprika operator and Kubernetes scheduler run on the management host. The bridge verifies the Sailbox ID against the guest identity, registers a tainted Node labelled `compute.paprika.io/provider=sail`, and uses Sail's authenticated exec stream to reconcile Pods bound to that Node. The credential belongs on the management host. The guest needs Python 3, a Docker CLI and a running Docker-compatible engine. [Sailbox HTTPS API](https://docs.sailresearch.com/sailboxes-http-api)

From the checkout, check the management host's `SAIL_API_KEY` against Sail's read-only identity endpoint.

```sh
python3 hack/agent37-node/sail_provider.py
```

For a disposable hosted test, set `SAIL_APP_ID` to an existing Sail app ID and use a fresh evidence directory. The host needs Docker, Kind, kubectl, Go, curl and Python 3. The command provisions one metered Debian Sailbox with two vCPUs and a 30-minute maximum lifetime, starts Docker, then runs Paprika's create, scale, update, rollback and delete checks.

```sh
python3 hack/agent37-node/sail_lifecycle.py verify \
  --app-id "$SAIL_APP_ID" --evidence "$PWD/output/sail-run-1"
```

`deployment-receipt.json` records the worker ID, scheduled Pods, HTTP responses, metrics and drain. `sailbox.json` records the app, unique run identity, Sailbox ID and observed termination. If the host stops mid-run, the cleanup command uses the journal to identify the original Sailbox and wait for termination.

```sh
python3 hack/agent37-node/sail_lifecycle.py cleanup --evidence "$PWD/output/sail-run-1"
```

To run Paprika against an **existing** worker, select its provider and immutable ID. The following starts a disposable management cluster and leaves the supplied Sailbox under its owner's control when the server stops. Use `server.sh verify` for a one-shot Deployment test against the same worker.

```sh
PAPRIKA_NODE_PROVIDER=sail PAPRIKA_NODE_INSTANCE="$SAILBOX_ID" \
  PAPRIKA_NODE_EVIDENCE="$PWD/output/sail-attach" \
  bash hack/agent37-node/server.sh serve
```

For a shared management cluster, run one `controller.py` process per worker with that cluster's kubeconfig and context. Give each worker its own `--node` and `--instance`. Deployment templates use the matching `compute.paprika.io/worker` node selector and toleration. The Sail example uses `paprika-sail`. Set `PAPRIKA_NODE_RUNTIME=micropod` when attaching a guest already running the Micropod engine on its native socket. The Docker fixture collects node and cgroup v2 Pod metrics. A Micropod worker supplies its native per-Pod samples.

This checkout configures the credential-free `sail-docs` HTTP MCP at `https://docs.sailresearch.com/mcp`. Codex loads project configuration when the checkout is trusted. [Sail AI quickstart](https://docs.sailresearch.com/ai-quickstart)

To export distributed traces and host, provider and Pod metrics to Paprika Insights, see [Provider worker investigation](provider-worker-observability.md).

To attach Boat, apply a Pod with kubectl or inspect its logs and provisioning trace, see [Compute provider demo](compute-console.md). For short-lived build sandboxes, use the [Job profile with scoped caches and scratch disk](compute-console.md#run-build-jobs-on-a-boat-worker).
