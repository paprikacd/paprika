# Inspect compute providers in Paprika

Open **Fleet → Compute** to see every machine in the namespaces you can access, or enter a namespace to filter. The tabs above the list narrow it to machines that need a look, or to one runtime: **Sandboxes**, **Kubernetes**, **Instances** or **Unassigned**. A tab shows only when something reports that runtime. Switch from **Machines** to **Pods** to list Pods by the machine that runs them. A Pod that no machine runs yet is listed on its own.

Each machine shows its Ready condition, last heartbeat, Pod capacity and price, and resource samples when available. Select a machine to open its own page, which adds what it can allocate, its worker agent and its Pods. Select a Pod to inspect its containers, recent logs, and provisioning trace. Native Kubernetes samples come from Metrics Server. The worker bridge reports Micropod samples and serves the latest 100 log lines, up to 64 KiB. A configured Insights trace source provides the waterfall for a recorded trace ID.

## Compare providers

Open **Fleet → Compute → Compare providers**. Each provider is a lane, and each Pod it started is a line as long as it took. Choose what to race on and which runtime to race among. Choose a line to see that Pod's stages and open it.

| Reading | Population and units |
| --- | --- |
| Startup | Current Pods with a first start time for every app container. Time from Pod creation to the latest of those starts. Excludes restarts, missing starts and negative intervals. The text beside each provider gives nearest-rank p50 and p95. One sample gives identical ranks. Kubernetes can round to whole seconds. |
| CPU and memory | Latest whole-worker usage in millicores and bytes. Shared nodes include other tenants. Samples older than 60 seconds on native nodes or 20 seconds on guest VMs are omitted. Only complete sums get bars. |
| Rate per hour | Sum of operator-supplied prices for the visible workers with rates, grouped by currency. Applies once per worker regardless of Pod count or uptime. |
| Accrued charges | Cumulative provider charges per visible Sandbox, grouped by adapter and currency. Shown only in the all-runtime view because a Sandbox and a Pod cannot be joined by name. |

Set both Node annotations through the worker registration system to display prices. For example, `compute.paprika.io/hourly-rate-currency: "USD"` and `compute.paprika.io/hourly-rate-micros: "125000"` represent USD 0.125 per worker hour. Use a three-letter uppercase code and a nonnegative integer in millionths. A missing or invalid rate stays unknown. Explicit zero is a valid reading. Paprika applies no exchange rates or uptime extrapolation.

**By what started them** compares Jobs, ReplicaSets and other controlling resources separately. Paprika measures creation to the true PodScheduled transition and that transition to the last app container's first start. The second interval can include pulls, init work and other delays. It cannot isolate any one cause. Stage statistics require both timestamps in order. Percentiles are calculated per stage and cannot be added together. Select the slowest observed Pod to inspect its individual intervals, logs and trace.

Choose **Get it as JSON** to keep a point-in-time report with namespace, filters, observation times, sample counts and amounts. Integers for bytes, CPU and micros are decimal strings. Deleted Pods and Sandboxes require history from a telemetry or billing source. Use the provisioning waterfall to separate API calls, scheduling, runtime work and readiness.

For a repeatable UI check, build the console, serve its exported files on loopback and run `PAPRIKA_COMPUTE_URL=http://127.0.0.1:3000/dashboard/compute/ node ui/e2e/compute-providers.e2e.mjs`. This exercises fixtures. Use `ui/e2e/compute-console.e2e.mjs` with the isolated compute demo to check real container logs and spans.

## Inspect sandbox VM health

Open **Fleet → Compute → Sandbox machines** for the machines of each sandbox provider and the places taken on them. The resource bars use guest CPU, memory and disk capacity. Memory shows guest total minus available memory, and disk shows capacity minus available space on the filesystem that backs workload volumes. Reserved scratch space can therefore increase disk usage before a build writes its files.

Select a machine to see its instance ID, guest boot time, worker heartbeat, sample times and assigned Pods. Click an assigned Pod to open its containers, logs and trace. **Needs a look** on the machine list shows workers with an expired heartbeat, workers that report a readiness problem, and machines whose fresh provider status reports a problem. The provider can report a VM as running while Paprika marks its worker heartbeat overdue. The machine page keeps these observations separate from the CPU, memory and Pod slots available for scheduling.

The provider choices show Agent37, Sail and Boat with their registered worker counts. A count of zero means Paprika sees no registered workers for that provider in the current view. **All** includes local and other registered workers. Boat also reports a provider health verdict when available. A stale provider observation and a missing guest sample have separate indicators.

## Deploy the demo with kubectl

Use a machine with Kind, an engine that can host Kind, and a running Micropod Docker-compatible endpoint. Install the worker telemetry requirements in the Python environment used by the launcher. Build the embedded UI before launching from a source checkout.

```sh
python3 -m pip install -r hack/agent37-node/requirements-telemetry.txt
make build-ui
PAPRIKA_NODE_PROVIDER=micropod-local \
  PAPRIKA_NODE_EVIDENCE="$(mktemp -d)" \
  bash hack/agent37-node/server.sh serve
```

If your current Docker context points at Micropod, set `DOCKER_CONTEXT` to the separate engine that runs Kind for the launcher. The local worker uses `PAPRIKA_MICROPOD_SOCKET` when supplied and otherwise opens `~/.micropod/hvf/run/docker.sock`.

In a second terminal, use the private kubeconfig printed by the launcher.

```sh
export KUBECONFIG=/path/printed/by/the/launcher
kubectl apply -f config/samples/compute/workloads.yaml
kubectl -n paprika-lifecycle wait --for=condition=Ready pod/micropod-web pod/kubernetes-web --timeout=120s
```

Open `/dashboard/compute/?namespace=paprika-lifecycle` on the printed Paprika address. **Sandbox → Local** contains the Pod run by the Micropod agent. **Kubernetes → Kind** contains the Pod run by kubelet. Open **Logs** to see which runtime started the server. Stop the launcher to drain the sandbox Pods and delete the private Kind cluster.

## Include the client timing in the trace

Start the launcher with `PAPRIKA_NODE_OTLP_ENDPOINT` pointing to your collector. Configure the collector to send traces to a Tempo source in Insights. The operator uses its usual `PAPRIKA_INSIGHTS_URL` and `PAPRIKA_INSIGHTS_TOKEN` settings. Configure Metrics Server on Kind if you also want native worker and Pod CPU and memory samples.

On a fresh demo cluster with a local OTLP HTTP receiver, use the measured apply helper in place of the two commands above:

```sh
python3 hack/agent37-node/compute_apply_demo.py \
  --kubeconfig "$KUBECONFIG" \
  --context "$(kubectl config current-context)" \
  --otlp http://127.0.0.1:4318
```

The helper runs the same `kubectl apply -f` and records when each Pod became Ready. It adds client spans to the Micropod Pod's trace after the bridge publishes the trace ID. Open the Pod's **Trace** tab to see those timings alongside the bridge and guest worker spans. Micropod's inner image and CRI spans appear when the engine exports them to the same trace backend.

## Access and worker registration

Grant `read` on the `compute` resource to readers authorized for the entire namespace. AppProject-only grants do not authorize this inventory. The trace tab also requires the usual Insights read permission.

A bridge registers its provider on the Kubernetes Node with `compute.paprika.io/provider` and binds it to the namespace UID. For a co-located bridge, configure `PAPRIKA_COMPUTE_BRIDGE_PORTS` on the Paprika API as comma-separated `node-name=port` entries. The API connects only to loopback. The demo launcher sets its entry automatically. Provider inventory and health come from Kubernetes even when metrics or logs are unavailable.

The bridge records its execution mode in `compute.paprika.io/runtime` and its agent in `compute.paprika.io/node-agent`. Kubernetes workers can report their infrastructure provider through `spec.providerID`. **Instance** shows registered workers explicitly classified as `instance`. Cloud instances outside the worker inventory are not discovered by this view.

## Attach a Boat sandbox

A running Boat Ubuntu VM can be attached as a dedicated worker. Use a scoped Boat key with `sandbox.read` and `exec` for the selected sandbox. Load it as `BOAT_API_KEY` on the management host. Paprika verifies the sandbox ID before running the worker. [Boat API](https://docs.boat.dev/api/v1)

```sh
PAPRIKA_NODE_PROVIDER=boat \
  PAPRIKA_NODE_INSTANCE=bx_23456789 \
  PAPRIKA_NODE_EVIDENCE="$(mktemp -d)" \
  bash hack/agent37-node/server.sh verify
```

The default verification uses Boat's included Docker engine. To run Micropod, copy the Linux AMD64 runner and Micropod's `ci/runner/agent37-bootstrap.sh` into a dedicated directory in the guest as `runner` and `bootstrap.sh`. Run the bootstrap as root with `MICROPOD_OCI_RUNTIME=runc` so it uses Boat's bundled runtime and discovers the installed CNI plugins. Set `PAPRIKA_NODE_RUNTIME=micropod` on the management host. The bridge verifies that the socket identifies itself as Micropod before reporting Ready. A running worker appears under **Sandbox → Boat**. The verification drains its containers and leaves VM ownership with the caller.

### Bake a Boat worker snapshot

Use a dedicated Boat sandbox with no account environment secrets. Stage the Linux AMD64 Micropod binary as `runner`, Micropod's `ci/runner/agent37-bootstrap.sh` as `bootstrap.sh`, and Paprika's `hack/agent37-node/template/boat-install.sh` in the same guest directory. Run the installer as root and pass the pinned workload image to seed it and the CRI pause image. [Boat snapshot templates](https://docs.boat.dev/platform-guide/templates-and-sizing)

```sh
sudo sh /tmp/paprika-stage/boat-install.sh /tmp/paprika-stage \
  docker.io/library/busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e
```

The installer stops Micropod after seeding so its image store is synced before capture. It leaves the systemd service enabled. Save the template with `boat snapshot <builder-id> <versioned-name>` before registering the builder with Paprika. Start workers with `boat new --from <versioned-name> --type small --no-env`. The enabled systemd service starts Micropod on boot. On the management host, run `hack/agent37-node/template/boat-ready.sh <sandbox-id>` before attaching each VM as its own worker. It waits for Boat to finish hydrating the disk and checks the Micropod socket from the Boat command API. If the socket stopped responding during restore, it restarts the service once and verifies the socket again. The snapshot preserves Micropod's image store under `/opt/paprika-micropod`. [Boat readiness](https://docs.boat.dev/readiness) [What Boat snapshots save](https://docs.boat.dev/snapshots/whats-saved)

### Read Boat worker footprint and capacity

The Compute worker card shows the VM's aggregate use, the number of assigned Pods, and CPU plus RSS for the Micropod runner and its private containerd. Their RSS is summed and may include shared pages. This sample covers the two persistent guest processes. The management bridge, short-lived reconcile commands, runtime shims and other VM services are outside that figure. Pod rows show workload container usage from the runtime.

The service profile advertises 12 Pod slots, 1,200 millicores and 384 MiB. A worker configured for build jobs advertises the CPU and memory of its selected build profile. Each build requests the profile's full budget, so the scheduler fits one active build per worker. A BusyBox test that fills the service slots measures placement and startup, and sustained throughput depends on the containers' resource use.

Worker installation verifies the Micropod socket and uploads both guest programs in one provider call. The bridge uses Pod watch events and periodic reconciliation, publishes a steady-state Node heartbeat every 15 seconds when reconciliation succeeds, and reports readiness as Unknown after three consecutive reconcile failures. A successful observation restores Ready. Metric samples retain their original timestamps after a transient read failure and expire after 20 seconds.

### Run build jobs on a Boat worker

Use bounded `emptyDir` for checkouts, temporary files and intermediate build output on workers that will be deleted after a batch. Enable Micropod's cache profile for package downloads and reusable build data between Jobs on that worker. For a disposable execution VM, restore a clean template with `--no-env --no-snapshots`. Publish any outputs you need after teardown before the Job exits.

Run `hack/agent37-node/template/boat-ci-network.sh` as root inside the dedicated Boat worker after snapshot hydration and before starting Jobs. It sets the bind workspace to `/opt/paprika-ci` and adds DNS and outbound HTTPS forwarding for Micropod's bridge. Paprika reads `/opt/paprika-ci/resolvers` and passes those DNS servers at container creation.

Start the bridge with the Boat credentials and sandbox ID described above. For the sample Job, choose the `small` build profile. Configure `PAPRIKA_NODE_OTLP_ENDPOINT` and an Insights trace reader before starting the bridge if you want a waterfall.

```sh
PAPRIKA_NODE_PROVIDER=boat \
PAPRIKA_NODE_INSTANCE="${BOAT_SANDBOX_ID:?}" \
PAPRIKA_NODE_RUNTIME=micropod \
PAPRIKA_NODE_BUILD_PROFILE=small \
PAPRIKA_NODE_STORAGE=1 \
PAPRIKA_NODE_EVIDENCE="$(mktemp -d)" \
  bash hack/agent37-node/server.sh serve
```

Each build Job runs one digest-pinned image as UID/GID 65532 with an explicit command and `restartPolicy: Never`. Set both its resource requests and limits to the selected profile. Use the private kubeconfig printed by the launcher when applying the sample.

| Pod template cache profile | Micropod-managed caches |
| --- | --- |
| `go` | Go module downloads and compiler objects |
| `go-lint` | Go caches plus the golangci-lint cache |
| `npm` | npm tarball cache |
| `nextjs` | npm tarballs plus `.next/cache` under the container's client working directory |

Set `compute.paprika.io/cache-profile` on the Pod template. Use `compute.paprika.io/cache-key` to identify the project and compatible toolchain. Paprika derives the Micropod scope from the namespace UID, cache family and key. Use the same key for a Go build and its lint Job. For `nextjs`, set `workingDir` to the client directory and make its build output writable by UID 65532. Mount scratch at a separate path, such as `/scratch`. A volume covering `.next/cache` takes precedence over Micropod's cache mount. Use `npm ci` to validate the lockfile on every run.

```sh
kubectl config current-context
kubectl apply -f config/samples/compute/build-job.yaml
kubectl -n paprika-lifecycle wait --for=condition=Complete job/micropod-go --timeout=5m
```

The sample uses a 128 MiB `emptyDir` scratch workspace. To measure reuse, submit it as a new Job with a different name and the same cache key on the same worker. Select either completed Pod in **Fleet → Compute** to read its logs and open its trace. The bridge retains successful and failed container logs until the Pod is deleted. Cache attachment confirms the store was mounted, and the Job timings show how much reuse saved. Stop the bridge to drain workloads, then delete the VM when the batch is finished. [Read cache and disk spans](provider-worker-observability.md#follow-a-build-job-into-micropod)

#### Size the build worker

| Bridge profile | Boat VM | Job requests and limits | Verified workload sizing |
| --- | --- | --- | --- |
| `small` | 2 vCPU, 4 GB | 2 CPU, 3 GiB | Go server build and changed-package lint with `GOMAXPROCS=2`, Go build `-p=2` and lint concurrency 2 |
| `default` | 4 vCPU, 8 GB | 4 CPU, 6 GiB | Next.js production build with webpack, TypeScript and Node `--max-old-space-size=4096` |

The separate sizing trial ran Go and lint on the small VM. Next.js hit the 3 GiB container limit on that VM, including with webpack memory optimization enabled. Size for total container memory, which includes subprocesses and filesystem cache.

#### Boat benchmark on 5 December 2026

These runs applied Kubernetes Jobs for `sfh-next` at `ef5bb2d82` on the `default` Boat VM with the 4-CPU, 6-GiB Job profile. Both columns include scheduling, startup and terminal status. Every run used a fresh container. Go and lint used the same compiler cache, so the first lint run started with caches populated by the earlier Go build. The benchmark staged its fixed source fixture on a read-only local PVC. The sample Job above uses scratch alone.

| Job | First run | Cached repeat |
| --- | ---: | ---: |
| Go server build | 193.3 s | 11.1 s |
| golangci-lint on four changed packages | 26.3 s | 6.8 s |
| `npm ci` and Next.js production build | 145.7 s | 85.0 s |

The Go compile stage took 174 s cold and 6 s warm, writing a new binary each time. Both lint Jobs reported zero issues. Both npm Jobs ran TypeScript checks and produced the standalone server. For Next.js, Micropod's cache planning span fell from 66.246 ms to 0.246 ms. That span measures engine startup work. The Job row includes the build itself.

### Use scratch disk for a short-lived worker

Set `emptyDir.sizeLimit` between `16Mi` and `16Gi`. Micropod reserves that space and mounts a bounded ext4 filesystem owned by UID/GID 65532. Filesystem metadata consumes some of the reservation. The disk survives container restarts inside the same Pod. Paprika removes it when the Pod is deleted, and deleting the VM removes the worker's local data. The Boat test wrote past the filesystem limit and got `ENOSPC`. The cleanup check confirmed the deleted Pod's scratch volume was gone.

To prewarm replacement Boat workers, seed a clean template worker with pinned images and public dependencies in the desired Micropod cache scope. Stop Micropod cleanly and save the template. Keep workload data out of templates. In the validation run, a newly restored VM packed `lodash@4.17.21` with networking disabled and image pulls disabled. A template provides an initial snapshot of the selected cache scope. Later writes stay on the worker that made them. [Boat snapshot contents](https://docs.boat.dev/snapshots/whats-saved)

### Optional local PVC for data that outlives a Pod

Apply [the local storage example](../../config/samples/compute/local-storage.yaml) only if a replacement Pod on the same worker needs the previous data. Mount the `micropod-data` PVC in that Pod. The PVC's worker label selects the Micropod worker. The bridge provisions the disk and prebinds a `ReadWriteOnce` PV with node affinity and a `Retain` reclaim policy. The Boat test read the data from a replacement Pod after restarting Micropod.

If a bound disk goes missing, the Pod stays pending with `StorageUnavailable`. `Retain` preserves the volume on the existing worker after claim deletion. Live disk reattachment after deleting a Boat VM requires an independent storage service.
