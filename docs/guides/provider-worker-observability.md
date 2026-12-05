# Provider worker investigation

In Paprika Insights, open **New dashboard → Starters → Provider worker investigation**. Bind the metrics source to the Prometheus service receiving the worker and operator metrics, and the trace source to Tempo. Save the dashboard and select Sail or Agent37. On an existing installation, use **Import library** with the standalone JSON and choose the two providers in the import review. The starter is also available as [dashboard JSON](../../internal/insights/starters/provider-workers.json).

## Connect the management host

Use the [management-host Collector configuration](../../hack/agent37-node/otel-collector.yaml) with `otelcol-contrib`. Set `TEMPO_OTLP_HTTP_ENDPOINT` to the authorized trace ingestion origin, then run `otelcol-contrib --config hack/agent37-node/otel-collector.yaml`. The example accepts OTLP/HTTP at `127.0.0.1:4318`, scrapes the operator at `127.0.0.1:18081`, and exposes metrics at `127.0.0.1:9464`. Configure the Prometheus instance used in Insights to scrape this last endpoint from the same host or network namespace. Preserve the operator job label.

```yaml
scrape_configs:
  - job_name: paprika-worker-collector
    scrape_interval: 5s
    honor_labels: true
    static_configs:
      - targets: ["127.0.0.1:9464"]
```

Run one copy of the scrape job per management host. The Python bridge pushes OTLP every five seconds. The operator exposes its scrape listener on loopback when telemetry is enabled. Override its port with `PAPRIKA_OPERATOR_METRICS_PORT` and update the Collector’s operator scrape target to match.

For Omega's native OTLP metrics receiver, layer `hack/agent37-node/otel-collector-omega.yaml` after the base and tenant configurations on the management host. Set `PAPRIKA_OMEGA_METRICS_ENDPOINT` to the full authorized metrics write URL. For a collector inside Omega with write access this is `http://cuttlefish-controlplane-release-prometheus.cuttlefish.svc.cluster.local:9090/api/v1/otlp/v1/metrics`. This overlay pushes worker samples and operator scrapes, even after a short-lived sandbox is drained. Keep the collector running until its export queue drains. A runner outside Omega needs its own authorized network route. The separate trace destination must enforce the `paprika` tenant.

For the hosted Agent37 workflow, select the node suite and enable `verify_omega`. Configure the `agent37-e2e` environment variables `PAPRIKA_NODE_OTLP_ENDPOINT`, `PAPRIKA_VERIFY_PROMETHEUS_URL` and `PAPRIKA_VERIFY_TEMPO_URL`. The workflow checks configuration before allocating the VM and persists the run-specific backend receipt. Put optional ingest headers in `PAPRIKA_NODE_OTLP_HEADERS` and optional read credentials in the `PAPRIKA_PROMETHEUS_TOKEN` and `PAPRIKA_TEMPO_TOKEN` environment secrets. The sandbox workload does not need these credentials.

```sh
python3 -m venv .venv-worker
. .venv-worker/bin/activate
python -m pip install -r hack/agent37-node/requirements-telemetry.txt
export PAPRIKA_NODE_OTLP_ENDPOINT=http://127.0.0.1:4318
```

Run the [hosted lifecycle or attach command](local-sandbox.md#sailbox-worker-nodes) in that environment. Use HTTPS for a remote Collector, and configure any Collector authentication on the host. Leaving the endpoint unset preserves the dependency-free bridge and its existing metrics stream. With tracing enabled, `deployment-receipt.json` contains a W3C `traceparent` at the root and for each rollout step. The 32 hex characters after `00-` are the trace ID.

## Omega HA and the paprika tenant

[Paprika / Omega control plane](https://paprika.benebsworth.com/dashboard/insights/?dashboard=dashboard-d23021b4-234d-46a5-a86e-fd070ea51487) uses the Omega Prometheus reader. It opens in **sandbox** mode. **Node type** switches between provider-backed workers and Omega Kubernetes hosts. **Node name** lists only identities observed for that type in the selected interval. **All** combines the selected population. **Reporting nodes** counts sandbox bridges or hosts that exported a sample. Zero reporting nodes leaves capacity unknown.

- **Request → serving** measures from the lifecycle client's ApplyBundle or RollbackRelease dispatch until every requested replica is Ready and answers HTTP with the expected version. It uses one monotonic clock and includes polling delay. Each successful step records `requestToServingSeconds` before application lookup or metrics verification.
- **Pod creation → Ready** measures from the Kubernetes Pod's creation timestamp until the provider bridge first observes readiness and successfully patches status. It includes scheduling and startup. Kubernetes timestamps have whole-second precision. A persistent Pod condition prevents a restart or later readiness flap from contributing a second provisioning sample. Existing Pods with ambiguous readiness history produce no sample.
- Both timing cards choose the most recently observed event across the selected sandboxes using its completion timestamp. They apply in sandbox mode. A duration without a recent completed event stays empty. The 2.95 s local reference comes from the [pre-bound Micropod trace](../../hack/agent37-node/client-container-trace-2026-12-03.json). The Apply client and the HTTP handler used the same guest clock. This single run excludes scheduler queue time.
- **Node name** filters the CPU and memory stacks, headroom, bridge gauges, rollout timing and sandbox trace search. Each usage stack first pairs capacity and usage on the same node, then adds the reporting nodes. On Omega, the charts use Kubernetes allocatable capacity as the reference. The Pod usage band excludes the measured network-agent container. The host band is the node total less Pod usage. When a node-labelled kubelet process scrape is available and fits inside the host band, the chart breaks out kubelet CPU or RSS. Headroom is spare measured usage against allocatable capacity. Scheduling new Pods also depends on resource requests.
- For an instrumented provider VM the CPU denominator is the guest’s online core count, and memory headroom is Linux `MemAvailable`. The remainder is split into observed workload Pods and the guest host/runtime when coverage is complete. The separate **Provider bridge** gauges measure the bridge process on the management host. Linux exposes current process RSS. The Omega network-agent series measures `kube-system/konnectivity-agent`.
- The **Control-plane CPU** and **Control-plane memory** totals and stacks always include all reporting Paprika components in `paprika-e2e`, across all nodes. CPU uses a five-minute rate and memory uses working set. The replica and restart cards sit beside the totals.


The Omega operations dashboard definition pins the recorded Micropod run above the live metrics. Omega currently lists Tempo readers for Tautau and Telesis. Live sandbox search requires a reader for the `paprika` tenant.

Once `paprika-e2e/paprika` appears in Observe, look up a known Paprika trace ID to verify the read path. Add a **Traces** panel using that reader from the Insights data-source picker. To search the selected sandbox nodes, use the dashboard’s existing variables:

```traceql
{ resource.service.name =~ "paprika-(node|node-bridge|deployment|provisioner)" && span.node_type = "sandbox" && span.node_type = {{node_type}} && span.node =~ {{node_name}} }
```

Worker spans and metrics carry `node_type=sandbox`, `provider` and `node`. The exporter also sets the resource attribute `paprika.node.type=sandbox`. The NDJSON stream includes `nodeType` and `node` during sampling gaps. The **Provider worker investigation** starter can search older worker traces by service, provider and node.

Read **Which rollout signals reached Omega?** from client requests through Apply/Rollback, Release reconciliation, worker-node CPU and Pod memory. Each lane measures sample presence over time across this reader. Verifying that all four layers handled the *same* rollout requires a trace ID. The [Omega Observe Control Room](https://paprika.benebsworth.com/dashboard/insights/?dashboard=omega-observe-operations-control-room) provides a trace picker and waterfall for its configured readers. Looking up a Paprika production trace requires the `paprika` tenant reader.

To investigate a replica shortfall, select a sample in **Deployment availability history** and choose **Explore → Inspect deployment**. For memory pressure, choose the container under **Memory limit used by container → Series**, then **Explore → Inspect Pod**. Both paths carry the namespace, selected resource and dashboard time window. The restart card counts currently reporting containers with a restart increase during the past 15 minutes. The memory chart uses each container’s configured limit and the CPU chart shows its five-minute average in millicores.

The [dashboard definition](../../deploy/omega-paprika-operations-dashboard.json) and its [node inventory query](../../deploy/omega-paprika-node-inventory.json) contain the panels and filter definitions. For a new installation, import them together as a dashboard library with the dashboard in `dashboards` and the query in `savedQueries`. The [provisioning and capacity view](../design/insights/receipts/omega-paprika-2026-12-03/provisioning-capacity.jpg) shows these panels. The earlier [desktop view](../design/insights/receipts/omega-paprika-2026-12-03/desktop.jpg) and [phone view](../design/insights/receipts/omega-paprika-2026-12-03/phone.jpg) show the rollout coverage view with live samples on 3 December 2026.

Use a Collector with routes for the signals you enable. Give its trace exporter the tenant header `X-Scope-OrgID: paprika`. For the management-host Collector, merge the [tenant override](../../hack/agent37-node/otel-collector-paprika.yaml) after the base configuration. Keep the upstream endpoint and credentials on the Collector. For verification, set `PAPRIKA_TEMPO_TENANT=paprika`. The hosted receipt records the tenant used for the trace lookup.

The [Omega reader template](../../deploy/omega-paprika-tempo.yaml.tmpl) registers `paprika-e2e/paprika` with that same header. Use the read origin of a Tempo deployment enforcing multi-tenancy. A shared Tempo reader serving Uptime and BrandBrain is visible in Omega. Its checked-in server configuration leaves multi-tenancy unset. Verify the destination's tenant configuration before registering it as the Paprika reader. See [Tempo tenant configuration](https://grafana.com/docs/tempo/latest/operations/manage-advanced-systems/multitenancy/).

For the Paprika server release, enable `otel.enabled`, set `otel.endpoint` to the multi-signal Collector, and choose `otel.protocol=http/protobuf` or `grpc`. The split API, operator, agent, Insights, Observe gateway and repo server identify themselves in Tempo. An explicit `OTEL_SERVICE_NAME` overrides each default. With the Omega Insights NetworkPolicy, add the Collector's pod selector, namespace and OTLP port to `insights.networkPolicy.egress`. On the standalone satellite, set the standard OTLP environment variables in its deployment.

For the browser, route a same-origin OTLP/HTTP traces and metrics pair to an ingestion gateway that authenticates the browser and assigns the tenant server-side. For example, with paths `/telemetry/v1/traces` and `/telemetry/v1/metrics`, set `otel.browserTracePath=/telemetry/v1/traces` and `otel.browserTraceRatio=0.1`. These chart settings advertise an existing receiver to the browser at runtime. The ingress and its session authentication must be configured for both paths. The console emits a client span through response headers for sampled same-origin RPC and Insights requests. Its `paprika.console.request.duration` histogram records attempted request durations in seconds and groups by operation and outcome, including network failures. The browser exports delta histograms every 30 seconds. Use a delta-capable metrics pipeline. For a trace acceptance run, use ratio 1 on the browser and parent-based sampling downstream.

In **Console, control plane and agent traces**, open a console request to see the server and provider query underneath it, or follow a Release to the agent's manifest apply span. The agent records the number of applied manifests and application-level errors even when the transport returns HTTP 200. For a provider node, compare **Runtime inspection commands per second** with **Pod status decisions per second**. Healthy unchanged Pods reuse the validated inventory. A container start takes a fresh observation, and the Node heartbeat continues each pass.

## Follow a slow or failed Pod

1. Check running versus fully measured Pods and sample availability. A missing series can mean no active Pod or an unavailable exporter. The worker's local `/stats/summary` and `/stats/stream` expose the source and freshness independently of the Collector.
2. Compare API write latency, Release reconcile outcomes, and Pod creation-to-binding latency. The API and Release panels cover the whole management operator. The remaining panels follow the provider and node filters.
3. Open a matching trace in the waterfall, or retrieve the receipt's trace ID directly in Tempo. Apply and rollback persist W3C context on Release metadata. The controller resumes it at `Release.process`. For newly bound Pods, the bridge checks the Pod's ReplicaSet owner UID, the Deployment owner UID, the matching template and the applied Release. A single resolved context parents provider dispatch. Mixed origins are span links. An unresolved origin leaves an independent bridge trace.
4. Inspect `provider.exec`, then guest-timed `runtime.create`, `runtime.start` and `runtime.ready`. Runtime spans carry the Pod UID where known. A failing provider transport can prevent the guest from returning timings. The failed outer span remains. Credentials, workload commands, environment values and provider response bodies are excluded from worker telemetry. These spans cover orchestration. Application request traces require instrumentation in the workload.
5. Inspect node CPU and memory alongside per-Pod CPU and working set. Docker cgroup v2 CPU needs two fresh samples from the same process. Micropod supplies its native samples. Drained Pods disappear from fresh gauges. Check the lifecycle journal for provider termination after a managed run.

## Follow a build Job into Micropod

Open **Fleet → Compute**, select the Job's Pod and open **Trace**. The worker bridge and Micropod engine must export to the trace backend configured in Insights. Open span details for the recorded tool and mount outcomes.

| Operation | What it measures |
| --- | --- |
| `image.resolve` | Resolve the image before container creation. Separate this span from cache planning when comparing a template with a fresh guest. |
| `container.cache_plan` | Inspect image facts and choose each cache. The details list the selected tools and whether the plan uses an environment variable or a path mount. |
| `container.cache_attach` | Open the planned stores at container startup. The waterfall shows attached and skipped caches. Details show the outcome for each tool. |
| `volume.ensure` | Create or reuse a named disk. A bounded scratch disk reserves its capacity here. |
| `container.volume_attach` | Open the mounts used by the container. The waterfall reports the number of attached mounts. |

An attached cache can be empty. Compare Job completion and build-stage timings across fresh containers with the same namespace, compatible toolchain and cache key. Inspect scope and mount paths on the engine. Volume traces cover both scratch and optional retained disks. [Boat benchmark and worker setup](compute-console.md#boat-benchmark-on-5-december-2026)

## Follow a rollout into its application

In the trace waterfall, start at the client request and expand `ApplyBundle`, `Release.process` and `provider.exec`. The release controller places its span context on the applied Deployment or standalone Pod's top-level metadata. The bridge checks that context against the Release and workload identity. It sends a sampled W3C `traceparent` on the Pod's loopback HTTP readiness probe until the Pod reports ready. For a batch with several originating traces, each origin gets a `node.dispatch` span linked to the batch. Workloads with no resolved origin receive the ordinary readiness request.

An instrumented handler extracts the header and starts its own HTTP server span. The handler and `runtime.ready` can be siblings under node dispatch. Use the recorded parent IDs to follow the request when guest and bridge clocks differ. The [captured local Micropod trace](../../hack/agent37-node/client-container-trace-2026-12-03.json) includes the client, combined API/operator, node bridge, and container PID 1. Its Pod was pre-bound for the run.

### Recorded sandbox validation on 3 December 2026

[Open the three captured waterfalls and resource samples](../design/insights/receipts/omega-paprika-2026-12-03/sandbox-validation/validation.html) or inspect the [JSON receipts](../design/insights/receipts/omega-paprika-2026-12-03/sandbox-validation/receipts.json). Each run applied a pre-bound Pod to a real Kubernetes API through Paprika. Its Micropod container answered the readiness request as PID 1, the test adapter published the observed Ready condition to Kubernetes, and the driver read it back.

| Bridge at request time | Request to HTTP 200 | Request to Ready readback |
| --- | ---: | ---: |
| Attached late | 32.56 s | 33.12 s |
| Waiting for Pod | 1.65 s | 2.16 s |
| Waiting for Pod | 3.65 s | 4.28 s |

Both intervals use the guest clock. The resource table retains unique stream samples and removes repeated heartbeat frames. All three runs ended with zero owned containers and deletion of the Pod and logical Node. The shared test VM then powered off. The [OTLP capture](../design/insights/receipts/omega-paprika-2026-12-03/sandbox-validation/otlp-capture.zip) contains the three traces and worker metrics with original timestamps and the resource attribute `deployment.environment.name=local-validation`. The live dashboard queries Omega.

The [shutdown regression waterfall](../design/insights/receipts/omega-paprika-2026-12-03/shutdown-trace.html) and [its JSON receipt](../design/insights/receipts/omega-paprika-2026-12-03/shutdown-trace.json) capture a fourth pre-bound Pod on a fresh local VM. Its container served HTTP 200 at 5.11 s, and Kubernetes Ready read back at 6.17 s. The operator flushed telemetry during shutdown. The report includes 15 connected spans and 16 worker metric families. The VM powered off after cleanup.

On a release that supports `traceCapture`, open **Paprika / Omega control plane**. The **Recorded traces** table above the metric panels lists the Micropod runs, their start times and observed durations. Select a run to open its waterfall. Close the detail view to return to the list. The waterfall uses one elapsed-time axis, with each bar starting at the recorded offset and spanning the operation’s duration. The tree follows parent span IDs, including asynchronous children that started after their parent finished. Open **Details** on the container’s `GET /` row to inspect its HTTP status, process ID and parent.

The same capture can be opened as a [dedicated trace dashboard](../../deploy/omega-paprika-sandbox-trace.json). The recorded runs remain available across dashboard time windows and require no provider query. A live trace-list chart opens the same waterfall using its configured trace reader. An older Insights editor that rejects the `traceCapture` field needs the viewer release before it can import either definition.

## Worker metrics

All worker instruments include the `node_type` label. The table lists the other dimensions.

| Exported name | Instrument | Kind | Labels | Reading |
|---|---|---|---|---|
| `paprika_worker_sample_available` | `paprika.worker.sample_available` | Gauge | `node`, `provider`, `namespace` | Fresh guest sample available |
| `paprika_worker_running_pods` | `paprika.worker.running_pods` | Gauge | `node`, `provider`, `namespace` | Running Pods observed by the bridge |
| `paprika_worker_measured_pods` | `paprika.worker.measured_pods` | Gauge | `node`, `provider`, `namespace` | Running Pods with both CPU and working set |
| `paprika_worker_node_cpu` | `paprika.worker.node_cpu` | Gauge | `node`, `provider`, `namespace` | Linux CPU use in cores |
| `paprika_worker_node_memory_bytes` | `paprika.worker.node_memory` | Gauge | `node`, `provider`, `namespace` | Used Linux memory |
| `paprika_worker_pod_cpu` | `paprika.worker.pod_cpu` | Gauge | `node`, `provider`, `namespace`, `pod`, `runtime_source` | Container CPU in cores |
| `paprika_worker_pod_memory_bytes` | `paprika.worker.pod_memory` | Gauge | `node`, `provider`, `namespace`, `pod`, `runtime_source` | Container memory working set |
| `paprika_worker_node_cpu_capacity` | `paprika.worker.node_cpu_capacity` | Gauge | node scope | Online guest CPU cores |
| `paprika_worker_node_memory_capacity_bytes`, `paprika_worker_node_memory_available_bytes` | `paprika.worker.node_memory_capacity`, `paprika.worker.node_memory_available` | Gauges | node scope | Guest MemTotal and MemAvailable |
| `paprika_worker_bridge_cpu_seconds_total`, `paprika_worker_bridge_memory_bytes` | `paprika.worker.bridge.cpu`, `paprika.worker.bridge.memory` | Counter, gauge | node scope | Management bridge process CPU time and Linux RSS |
| `paprika_worker_provisioning_duration_seconds` | `paprika.worker.provisioning.duration` | Histogram | node scope, `milestone` | Once per observed completion |
| `paprika_worker_provisioning_last_seconds`, `paprika_worker_provisioning_observed_at_seconds` | `paprika.worker.provisioning.last`, `paprika.worker.provisioning.observed_at` | Gauges | node scope, `milestone` | Duration and Unix completion time of the last observed event |
| `paprika_worker_pod_status_total` | `paprika.worker.pod_status` | Counter | `node`, `provider`, `namespace`, `decision` | Pod status writes completed or skipped as unchanged |
| `paprika_worker_operations_total` | `paprika.worker.operations` | Counter | `node`, `provider`, `namespace`, `operation`, `outcome` | Completed operations |
| `paprika_worker_operation_duration_seconds` | `paprika.worker.operation.duration` | Histogram | `node`, `provider`, `namespace`, `operation`, `outcome` | Wall time for each operation |
| `paprika_worker_scheduling_duration_seconds` | `paprika.worker.scheduling.duration` | Histogram | `node`, `provider`, `namespace` | Creation to scheduled condition, once per observed Pod per bridge lifetime |
| `paprika_worker_last_duration_seconds` | `paprika.worker.last.duration` | Gauge | `node`, `provider`, `namespace`, `operation`, `outcome` | Last completed lifecycle step duration |

## Verify ingestion for a hosted run

Set `PAPRIKA_VERIFY_PROMETHEUS_URL` and `PAPRIKA_VERIFY_TEMPO_URL` before running the lifecycle, with the OTLP endpoint enabled and parent-based sampling set to always sample the acceptance run. If the backends require bearer authentication, set their respective `PAPRIKA_PROMETHEUS_TOKEN` and `PAPRIKA_TEMPO_TOKEN` on the management host. The hosted Agent37 runner releases its VM and flushes the outer trace before starting the 90-second backend check. It requires the trace to contain apply, rollback, Release processing and runtime spans, a create span parented by provider dispatch for a Pod UID from this run, and finite node, Pod, scheduler, bridge and operator metrics. For sandbox-typed receipts, the verifier also searches Tempo with the dashboard’s worker service and node filters, narrowed to the provider and a measured Pod UID. A matching trace ID sets `sandboxTraceSearchVerified` in the receipt. The resulting `telemetry-receipt.json` lists the trace ID, measured Pods and observed series. A run without these two backend URLs only verifies the local lifecycle and stream.

To repeat the read-only check against a retained Deployment receipt, run `python3 hack/agent37-node/verify_observability.py path/to/deployment-receipt.json` with the backend URLs set.
