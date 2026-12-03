"""Optional management-host OTLP. Guest code receives only W3C trace context."""

import os
import subprocess
import time
from contextlib import contextmanager
from urllib.parse import urlsplit

ANNOTATION = "observability.paprika.io/traceparent"


def configure(service, provider, node, namespace):
    endpoint = os.getenv("PAPRIKA_NODE_OTLP_ENDPOINT")
    if not endpoint:
        return None
    url = urlsplit(endpoint)
    if (
        url.scheme not in ("http", "https")
        or not url.hostname
        or url.username
        or url.password
        or url.query
        or url.fragment
        or url.path not in ("", "/")
    ):
        raise ValueError(
            "PAPRIKA_NODE_OTLP_ENDPOINT must be an HTTP(S) collector origin"
        )
    try:
        from opentelemetry.exporter.otlp.proto.http.metric_exporter import (
            OTLPMetricExporter,
        )
        from opentelemetry.exporter.otlp.proto.http.trace_exporter import (
            OTLPSpanExporter,
        )
    except ImportError:
        raise RuntimeError(
            "Install hack/agent37-node/requirements-telemetry.txt to enable OTLP"
        ) from None
    base = endpoint.rstrip("/")
    return Telemetry(
        service,
        provider,
        node,
        namespace,
        OTLPSpanExporter(endpoint=base + "/v1/traces", timeout=3),
        OTLPMetricExporter(endpoint=base + "/v1/metrics", timeout=3),
    )


class Telemetry:
    def __init__(self, service, provider, node, namespace, spans, metrics):
        from opentelemetry.sdk.metrics import MeterProvider
        from opentelemetry.sdk.metrics.export import PeriodicExportingMetricReader
        from opentelemetry.sdk.metrics.view import (
            ExplicitBucketHistogramAggregation,
            View,
        )
        from opentelemetry.sdk.resources import Resource
        from opentelemetry.sdk.trace import TracerProvider
        from opentelemetry.sdk.trace.export import BatchSpanProcessor
        from opentelemetry.trace.propagation.tracecontext import (
            TraceContextTextMapPropagator,
        )

        self.scope = {"provider": provider, "node": node, "namespace": namespace}
        resource = Resource.create({"service.name": service})
        self.traces = TracerProvider(resource=resource, shutdown_on_exit=False)
        self.traces.add_span_processor(BatchSpanProcessor(spans))
        self.tracer = self.traces.get_tracer("paprika.worker")
        self.propagator = TraceContextTextMapPropagator()
        self.metrics = MeterProvider(
            resource=resource,
            shutdown_on_exit=False,
            views=[
                View(
                    instrument_name="paprika.worker.*.duration",
                    aggregation=ExplicitBucketHistogramAggregation(
                        [
                            0.005,
                            0.01,
                            0.025,
                            0.05,
                            0.1,
                            0.25,
                            0.5,
                            1,
                            2,
                            5,
                            10,
                            30,
                            60,
                            120,
                            300,
                        ]
                    ),
                )
            ],
            metric_readers=[
                PeriodicExportingMetricReader(
                    metrics, export_interval_millis=5000, export_timeout_millis=4000
                )
            ],
        )
        self.meter = self.metrics.get_meter("paprika.worker")
        self.last_duration = self.meter.create_gauge(
            "paprika.worker.last.duration", unit="s"
        )
        self.operations = self.meter.create_counter("paprika.worker.operations")
        self.duration = self.meter.create_histogram(
            "paprika.worker.operation.duration", unit="s"
        )
        self.scheduling = self.meter.create_histogram(
            "paprika.worker.scheduling.duration", unit="s"
        )
        self.pod_status = self.meter.create_counter("paprika.worker.pod_status")
        self.seen = set()

    def inherited_context(self):
        parent = os.environ.get("PAPRIKA_NODE_TRACEPARENT", "")
        return self.propagator.extract({"traceparent": parent}) if parent else None

    def close(self):
        try:
            self.metrics.shutdown(timeout_millis=5000)
        finally:
            self.traces.shutdown()

    def headers(self):
        carrier = {}
        self.propagator.inject(carrier)
        return (
            {"traceparent": carrier["traceparent"]} if "traceparent" in carrier else {}
        )

    @contextmanager
    def operation(self, name, *, context=None, links=(), attributes=None):
        from opentelemetry.trace import Status, StatusCode

        labels = {**self.scope, "operation": name}
        with self.tracer.start_as_current_span(
            name,
            context=context,
            links=links,
            attributes={**self.scope, **(attributes or {})},
            record_exception=False,
            set_status_on_exception=False,
        ) as span:
            start = time.monotonic()
            outcome = "ok"
            try:
                yield span
            except BaseException:
                outcome = "error"
                span.set_status(Status(StatusCode.ERROR))
                raise
            finally:
                labels["outcome"] = outcome
                self.operations.add(1, labels)
                elapsed = time.monotonic() - start
                self.duration.record(elapsed, labels)
                if name.startswith("deployment.") or name in (
                    "provider.create",
                    "provider.bootstrap",
                    "provider.terminate",
                ):
                    self.last_duration.set(elapsed, labels)

    def track_schedule(self, pods):
        from node_metrics import milliseconds

        new = {uid: pod for uid, pod in pods.items() if uid not in self.seen}
        self.seen.intersection_update(pods)
        for uid, pod in new.items():
            for condition in pod.get("status", {}).get("conditions", []):
                if (
                    condition.get("type") == "PodScheduled"
                    and condition.get("status") == "True"
                ):
                    try:
                        elapsed = milliseconds(
                            condition["lastTransitionTime"]
                        ) - milliseconds(pod["metadata"]["creationTimestamp"])
                    except (ValueError, KeyError, TypeError):
                        continue
                    if elapsed >= 0:
                        self.scheduling.record(elapsed / 1000, self.scope)
                        self.seen.add(uid)
        return new

    def observe_resources(self, feed):
        from opentelemetry.metrics import Observation

        def callback(field):
            def collect(_options):
                frame = feed.frame()
                if not frame:
                    return
                summary = frame["summary"]
                if field == "sample_available":
                    yield Observation(int(summary is not None), self.scope)
                if not summary:
                    return
                if field in ("running_pods", "measured_pods"):
                    key = "runningPods" if field == "running_pods" else "completePods"
                    if frame[key] is not None:
                        yield Observation(frame[key], self.scope)
                elif field == "node_cpu" and "usageNanoCores" in summary["node"]["cpu"]:
                    yield Observation(
                        summary["node"]["cpu"]["usageNanoCores"] / 1e9, self.scope
                    )
                elif field == "node_memory":
                    yield Observation(
                        summary["node"]["memory"]["usageBytes"], self.scope
                    )
                elif field in ("pod_cpu", "pod_memory"):
                    for pod in summary["pods"]:
                        attrs = dict(
                            self.scope,
                            pod=pod["podRef"]["name"],
                            runtime_source=frame["podSource"],
                        )
                        if field == "pod_cpu" and "usageNanoCores" in pod.get(
                            "cpu", {}
                        ):
                            yield Observation(pod["cpu"]["usageNanoCores"] / 1e9, attrs)
                        if field == "pod_memory" and "workingSetBytes" in pod.get(
                            "memory", {}
                        ):
                            yield Observation(pod["memory"]["workingSetBytes"], attrs)

            return collect

        for field, unit in (
            ("sample_available", ""),
            ("running_pods", ""),
            ("measured_pods", ""),
            ("node_cpu", ""),
            ("node_memory", "By"),
            ("pod_cpu", ""),
            ("pod_memory", "By"),
        ):
            self.meter.create_observable_gauge(
                "paprika.worker." + field, unit=unit, callbacks=[callback(field)]
            )

    def runtime_events(self, events, parent):
        from opentelemetry.trace import Status, StatusCode

        ctx = self.propagator.extract({"traceparent": parent})
        for event in events[:120]:
            op = event.get("op")
            start, end = event.get("start"), event.get("end")
            if (
                op
                not in {
                    "create",
                    "inspect",
                    "start",
                    "ready",
                    "stop",
                    "rm",
                    "ps",
                    "version",
                }
                or type(start) is not int
                or type(end) is not int
                or not 0 < start <= end
            ):
                continue
            outcome = "ok" if event.get("ok") is True else "error"
            attrs = dict(self.scope, operation="runtime." + op, outcome=outcome)
            self.operations.add(1, attrs)
            self.duration.record((end - start) / 1e9, attrs)
            span = self.tracer.start_span(
                "runtime." + op,
                context=ctx,
                start_time=start,
                attributes={**attrs, "k8s.pod.uid": event.get("pod", "")},
            )
            if outcome == "error":
                span.set_status(Status(StatusCode.ERROR))
            span.end(end_time=end)


def release_parents(k, namespace, pods):
    """Follow controller UIDs and the applied Release for newly bound pods in one namespace."""
    import json

    def refs(objects, kind):
        return {
            r["name"]: r["uid"]
            for obj in objects
            for r in obj["metadata"].get("ownerReferences", [])
            if r.get("controller")
            and r["kind"] == kind
            and r.get("apiVersion") == "apps/v1"
        }

    def fetch(kind, names):
        if not names:
            return []
        raw = json.loads(
            k(
                "-n",
                namespace,
                "get",
                kind,
                *sorted(names),
                "--request-timeout=2s",
                "--ignore-not-found",
                "-o",
                "json",
            )
            or "{}"
        )
        return raw.get("items", [raw] if "metadata" in raw else [])

    try:
        owners = refs(pods.values(), "ReplicaSet")
        replicas = [
            r
            for r in fetch("rs", owners)
            if owners.get(r["metadata"]["name"]) == r["metadata"]["uid"]
        ]
        owners = refs(replicas, "Deployment")
        deps = [
            d
            for d in fetch("deploy", owners)
            if owners.get(d["metadata"]["name"]) == d["metadata"]["uid"]
        ]
        # A rolling update may leave both templates present. Only correlate a matching template.
        templates = {}
        for rs in replicas:
            labels = rs["spec"]["template"]["metadata"].get("labels", {})
            labels.pop("pod-template-hash", None)
            for uid in refs([rs], "Deployment").values():
                templates.setdefault(uid, []).append(rs["spec"]["template"])
        releases = {}
        for dep in deps:
            labels = dep["metadata"].get("labels", {})
            if dep["spec"]["template"] in templates.get(
                dep["metadata"]["uid"], []
            ) and labels.get("app.paprika.io/release"):
                releases[labels["app.paprika.io/release"]] = labels.get(
                    "app.paprika.io/name"
                )
        return {
            r["metadata"]["annotations"][ANNOTATION]
            for r in fetch("releases.pipelines.paprika.io", releases)
            if r["metadata"].get("annotations", {}).get(ANNOTATION)
            and releases.get(r["metadata"]["name"])
            and releases[r["metadata"]["name"]]
            == r["metadata"].get("labels", {}).get("app.paprika.io/name")
        }
    except (ValueError, KeyError, TypeError, subprocess.SubprocessError, OSError):
        return set()
