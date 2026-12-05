# Provider worker investigation

Configure a Prometheus metrics reader and a Tempo trace reader in Paprika Insights for the worker management host. Use **Fleet → Compute** to find a registered worker and open a Pod’s trace.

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

## Omega HA and the Paprika tenant

Use a Collector with routes for the signals you enable. Give its trace exporter the tenant header `X-Scope-OrgID: paprika`. For the management-host Collector, merge the [tenant override](../../hack/agent37-node/otel-collector-paprika.yaml) after the base configuration. Keep the upstream endpoint and credentials on the Collector. For verification, set `PAPRIKA_TEMPO_TENANT=paprika`. The hosted receipt records the tenant used for the trace lookup.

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
