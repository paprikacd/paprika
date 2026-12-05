# Run a Sandbox on a Kubernetes compute pool

The opt-in `manager sandbox-compute` process watches Sandboxes and SandboxRuns for one AppProject in one namespace. An operator supplies a pool catalogue and a Paprika apply agent reachable through the same Kubernetes API server. A pool maps workload-facing labels to a Kubernetes node selector, a RuntimeClass, or both. Kubernetes schedules the Pod onto eligible nodes. The compute controller observes its UID, readiness and running container before dispatching a run.

### Try the Kubernetes interface

With Kind, kubectl and an image archive containing the current Linux manager tagged `paprika-sandbox-agent:local`, start a disposable cluster and both manager processes. This also installs the sample namespace, project, roles, and network policy. It prints a private kubeconfig and deletes the cluster on exit.

```sh
task sandbox:local -- -kind -serve -agent-archive /path/to/agent.tar \
  -agent-pools config/samples/sandbox-compute/pools.yaml
```

In another terminal, use the printed kubeconfig. The sample requests the shared pool and submits one command. Read the binding and result directly from Kubernetes.

```sh
export KUBECONFIG=/path/printed/by/the/lab/kubeconfig
kubectl config current-context
kubectl apply --server-side -f config/samples/sandbox-compute/workload.yaml
kubectl -n paprika-sandbox-local wait --for=condition=Succeeded sandboxrun/pool-check-echo --timeout=120s
kubectl -n paprika-sandbox-local get sandbox pool-check \
  -o jsonpath='{.status.placement.pool}{" "}{.status.providerRef.id}{"\n"}'
kubectl -n paprika-sandbox-local get sandboxrun pool-check-echo \
  -o jsonpath='{.status.phase}{" exit="}{.status.exitCode}{" "}{.status.conditions[?(@.type=="Succeeded")].message}{"\n"}'
kubectl delete -f config/samples/sandbox-compute/workload.yaml
```

The example pools are `linux`, which selects Linux nodes, and `dedicated`, which requires the operator's `sandboxes.paprika.io/node-pool=dedicated` node label. A pool may also set `target.runtimeClassName` to a RuntimeClass installed on the cluster. Its runtime handler must be available on the eligible nodes. The catalogue matches Kubernetes label-selector expressions and considers pools in file order. Each pool exposes `pool=<name>` and defaults `provider` to `paprika-agent`. Operators can advertise a different provider label.

### Run against an existing agent

Use the updated Sandbox CRD and a manager image built from this revision. Provision a dedicated workload namespace, its AppProject, an enforcing network-policy implementation, and a Paprika agent restricted to applying Pods in that namespace. Restrict reachability of the agent's HTTP listener to trusted callers. The controller uses its Kubernetes identity to reach the named agent through the API server's Pod proxy.

[The controller manifest](../../config/samples/sandbox-compute/controller.yaml) includes the service account, namespace-scoped roles, lease permissions and Deployment. Set the controller image to your published digest. Adapt the workload namespace, project, agent namespace and Pod name in the arguments and RBAC together. Install a deny-ingress, deny-egress policy for workload Pods. Run the following in the intended context after adapting the example.

```sh
kubectl config current-context
kubectl -n paprika-agent-system create configmap paprika-compute-pools \
  --from-file=pools.yaml=config/samples/sandbox-compute/pools.yaml \
  --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f config/samples/sandbox-compute/controller.yaml
kubectl -n paprika-agent-system rollout status deployment/paprika-sandbox-compute
```

The catalogue loads at startup. Restart the controller deployment after a catalogue edit. Kubernetes leader election coordinates replicas in the workload namespace. Protect controller status writes, AppProject configuration, network policy and workload Pods with Kubernetes RBAC. Tenant editors only need the Sandbox and SandboxRun API.

| Observation | Meaning |
| --- | --- |
| `NoMatchingProvider` | No pool matches the selector. The workload has no placement or Pod. |
| `PoolSelected` | Status records the pool, adapter and a digest of its target settings before the agent receives a Pod. |
| `PoolUnavailable` | The selected pool was removed or its target changed before Pod submission completed. Restoring the original target resumes that Sandbox. |
| `NetworkPolicyPending` | The workload's matching Kubernetes policies do not deny both ingress and egress. Execution waits. The network plugin enforces the policy on nodes. |
| `Unschedulable` | A Pod exists and the Kubernetes scheduler found no eligible node. |
| `ContainerReady` | The controller observed Pod readiness and a running container ID on the bound Pod UID. |

An existing Pod keeps its binding across catalogue changes. Cleanup uses the bound Pod's ownership and UID, including when its pool has been removed. A run whose dispatch outcome cannot be established after interruption reports `Unknown`.

This first adapter accepts `busybox:1.37`, pins its image digest, and supports up to 2 CPUs and 1 GiB, deny egress, and a maximum lifetime. It executes a bounded echo, hostname, true or false command, with one attempt. Kubernetes node pools and RuntimeClasses supply compute. Per-workload VM creation through Agent37 is tracked in [#282](https://github.com/paprikacd/paprika/issues/282).

For native Deployments scheduled onto provider-backed worker Nodes, see the [worker guide](local-sandbox.md#micropod-as-the-node-runtime). Submit Kubernetes Jobs with Micropod caches and bounded scratch directly to an attached Boat worker. [Boat build Jobs](compute-console.md#run-build-jobs-on-a-boat-worker)
