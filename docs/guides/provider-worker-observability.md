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

```sh
python3 -m venv .venv-worker
. .venv-worker/bin/activate
python -m pip install -r hack/agent37-node/requirements-telemetry.txt
export PAPRIKA_NODE_OTLP_ENDPOINT=http://127.0.0.1:4318
```

Run the [hosted lifecycle or attach command](local-sandbox.md#sailbox-worker-nodes) in that environment. Use HTTPS for a remote Collector, and configure any Collector authentication on the host. Leaving the endpoint unset preserves the dependency-free bridge and its existing metrics stream. With tracing enabled, `deployment-receipt.json` contains a W3C `traceparent` at the root and for each rollout step. The 32 hex characters after `00-` are the trace ID.

## Follow a slow or failed Pod

1. Check running versus fully measured Pods and sample availability. A missing series can mean no active Pod or an unavailable exporter. The worker's local `/stats/summary` and `/stats/stream` expose the source and freshness independently of the Collector.
2. Compare API write latency, Release reconcile outcomes, and Pod creation-to-binding latency. The API and Release panels cover the whole management operator. The remaining panels follow the provider and node filters.
3. Open a matching trace in the waterfall, or retrieve the receipt's trace ID directly in Tempo. Apply and rollback persist W3C context on Release metadata. The controller resumes it at `Release.process`. For newly bound Pods, the bridge checks the Pod's ReplicaSet owner UID, the Deployment owner UID, the matching template and the applied Release. A single resolved context parents provider dispatch. Mixed origins are span links. An unresolved origin leaves an independent bridge trace.
4. Inspect `provider.exec`, then guest-timed `runtime.create`, `runtime.start` and `runtime.ready`. Runtime spans carry the Pod UID where known. A failing provider transport can prevent the guest from returning timings. The failed outer span remains. Credentials, workload commands, environment values and provider response bodies are excluded from worker telemetry. These spans cover orchestration. Application request traces require instrumentation in the workload.
5. Inspect node CPU and memory alongside per-Pod CPU and working set. Docker cgroup v2 CPU needs two fresh samples from the same process. Micropod supplies its native samples. Drained Pods disappear from fresh gauges. Check the lifecycle journal for provider termination after a managed run.

## Worker metrics

| Exported name | Instrument | Kind | Labels | Reading |
|---|---|---|---|---|
| `paprika_worker_sample_available` | `paprika.worker.sample_available` | Gauge | `node`, `provider`, `namespace` | Fresh guest sample available |
| `paprika_worker_running_pods` | `paprika.worker.running_pods` | Gauge | `node`, `provider`, `namespace` | Running Pods observed by the bridge |
| `paprika_worker_measured_pods` | `paprika.worker.measured_pods` | Gauge | `node`, `provider`, `namespace` | Running Pods with both CPU and working set |
| `paprika_worker_node_cpu` | `paprika.worker.node_cpu` | Gauge | `node`, `provider`, `namespace` | Linux CPU use in cores |
| `paprika_worker_node_memory_bytes` | `paprika.worker.node_memory` | Gauge | `node`, `provider`, `namespace` | Used Linux memory |
| `paprika_worker_pod_cpu` | `paprika.worker.pod_cpu` | Gauge | `node`, `provider`, `namespace`, `pod`, `runtime_source` | Container CPU in cores |
| `paprika_worker_pod_memory_bytes` | `paprika.worker.pod_memory` | Gauge | `node`, `provider`, `namespace`, `pod`, `runtime_source` | Container memory working set |
| `paprika_worker_operations_total` | `paprika.worker.operations` | Counter | `node`, `provider`, `namespace`, `operation`, `outcome` | Completed operations |
| `paprika_worker_operation_duration_seconds` | `paprika.worker.operation.duration` | Histogram | `node`, `provider`, `namespace`, `operation`, `outcome` | Wall time for each operation |
| `paprika_worker_scheduling_duration_seconds` | `paprika.worker.scheduling.duration` | Histogram | `node`, `provider`, `namespace` | Creation to scheduled condition, once per observed Pod per bridge lifetime |
| `paprika_worker_last_duration_seconds` | `paprika.worker.last.duration` | Gauge | `node`, `provider`, `namespace`, `operation`, `outcome` | Last completed lifecycle step duration |

## Verify ingestion for a hosted run

Set `PAPRIKA_VERIFY_PROMETHEUS_URL` and `PAPRIKA_VERIFY_TEMPO_URL` before running the lifecycle, with the OTLP endpoint enabled and parent-based sampling set to always sample the acceptance run. If the backends require bearer authentication, set their respective `PAPRIKA_PROMETHEUS_TOKEN` and `PAPRIKA_TEMPO_TOKEN` on the management host. The verifier waits up to 90 seconds for ingestion after drain. It requires the trace to contain apply, rollback, Release processing and runtime spans, a create span parented by provider dispatch for a Pod UID from this run, and finite node, Pod, scheduler, bridge and operator metrics. The resulting `telemetry-receipt.json` lists the trace ID, measured Pods and observed series. A run without these two backend URLs only verifies the local lifecycle and stream.

To repeat the read-only check against a retained Deployment receipt, run `python3 hack/agent37-node/verify_observability.py path/to/deployment-receipt.json` with the backend URLs set.
