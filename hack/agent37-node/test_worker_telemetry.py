import base64
import http.client
import io
import json
import os
import socket
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, patch

import controller
import guest_metrics
import worker
import worker_telemetry as telemetry
from sail_provider import Sail

try:
    import requests
    from opentelemetry.exporter.otlp.proto.http.metric_exporter import (
        OTLPMetricExporter,
    )
    from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
    from opentelemetry.proto.collector.metrics.v1.metrics_service_pb2 import (
        ExportMetricsServiceRequest,
    )
    from opentelemetry.proto.collector.trace.v1.trace_service_pb2 import (
        ExportTraceServiceRequest,
    )
except ImportError:
    requests = None


class GuestCounters(unittest.TestCase):
    def test_cgroup_v2_samples_only_assigned_process(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cid = "a" * 64
            (root / "proc/42").mkdir(parents=True)
            (root / "proc/42/cgroup").write_text("0::/docker-" + cid + ".scope\n")
            group = root / "cgroups" / ("docker-" + cid + ".scope")
            group.mkdir(parents=True)
            (group / "memory.current").write_text("128")
            (group / "memory.stat").write_text("inactive_file 16\n")
            (group / "cpu.stat").write_text("usage_usec 97\n")
            with patch.object(
                guest_metrics.subprocess,
                "run",
                return_value=SimpleNamespace(
                    stdout=cid + " 42 2026-12-02T05:20:00.123Z\n"
                ),
            ):
                sample = guest_metrics.docker_samples(
                    [cid], root / "proc", root / "cgroups"
                )[cid]
                self.assertEqual(
                    (sample["cpuNs"], sample["usageBytes"], sample["workingSetBytes"]),
                    (97000, 128, 112),
                )
                (root / "proc/42/cgroup").write_text("0::/\n")
                self.assertFalse(
                    guest_metrics.docker_samples([cid], root / "proc", root / "cgroups")
                )

    def test_direct_pod_handoff_requires_the_same_release_and_trace(self):
        root = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        handoff = root.replace("b" * 16, "c" * 16)
        meta = {
            "labels": {
                "app.paprika.io/managed-by": "paprika",
                "app.paprika.io/release": "r",
                "app.paprika.io/name": "web",
            },
            "annotations": {telemetry.APPLY_ANNOTATION: handoff},
        }
        release = {
            "metadata": {
                "name": "r",
                "labels": {"app.paprika.io/name": "web"},
                "annotations": {telemetry.ANNOTATION: root},
            }
        }

        def resolve():
            return telemetry.release_parents(
                lambda *_: json.dumps(release), "ns", {"uid": {"metadata": meta}}
            )

        self.assertEqual(resolve(), {"uid": handoff})
        meta["annotations"][telemetry.APPLY_ANNOTATION] = handoff.replace(
            "a" * 32, "e" * 32
        )
        self.assertFalse(resolve())
        meta["annotations"][telemetry.APPLY_ANNOTATION] = handoff
        release["metadata"]["labels"]["app.paprika.io/name"] = "other"
        self.assertFalse(resolve())

    def test_release_parent_requires_matching_owner_and_template(self):
        def owner(kind, name, uid):
            return {
                "kind": kind,
                "name": name,
                "uid": uid,
                "controller": True,
                "apiVersion": "apps/v1",
            }

        raw = {
            "rs": {
                "metadata": {
                    "name": "r",
                    "uid": "r1",
                    "ownerReferences": [owner("Deployment", "d", "d1")],
                },
                "spec": {
                    "template": {
                        "metadata": {
                            "labels": {"app": "demo", "pod-template-hash": "h"}
                        }
                    }
                },
            },
            "deploy": {
                "metadata": {
                    "name": "d",
                    "uid": "d1",
                    "labels": {
                        "app.paprika.io/name": "a",
                        "app.paprika.io/release": "v1",
                    },
                },
                "spec": {"template": {"metadata": {"labels": {"app": "demo"}}}},
            },
            "releases.pipelines.paprika.io": {
                "metadata": {
                    "name": "v1",
                    "labels": {"app.paprika.io/name": "a"},
                    "annotations": {telemetry.ANNOTATION: "parent"},
                }
            },
        }
        pods = {
            "p": {"metadata": {"ownerReferences": [owner("ReplicaSet", "r", "r1")]}}
        }

        def fetch(*args):
            return json.dumps(raw[args[3]])

        self.assertEqual(telemetry.release_parents(fetch, "ns", pods), {"p": "parent"})
        raw["deploy"]["spec"]["template"]["metadata"]["labels"]["app"] = "different"
        self.assertFalse(telemetry.release_parents(fetch, "ns", pods))
        raw["rs"]["metadata"]["uid"] = "recreated"
        self.assertFalse(telemetry.release_parents(fetch, "ns", pods))


@unittest.skipUnless(requests, "install the optional OTLP requirements")
class WireTest(unittest.TestCase):
    def test_mixed_rollouts_only_pass_each_pod_its_own_trace(self):
        from opentelemetry.sdk.trace.export.in_memory_span_exporter import (
            InMemorySpanExporter,
        )

        spans = InMemorySpanExporter()
        # Only trace export is exercised. The bridge's metrics stay in process.
        from opentelemetry.sdk.metrics.export import ConsoleMetricExporter

        tel = telemetry.Telemetry(
            "node",
            "local",
            "node",
            "ns",
            spans,
            ConsoleMetricExporter(out=io.StringIO()),
        )
        self.addCleanup(tel.close)
        ctl = controller.Controller.__new__(controller.Controller)
        ctl.telemetry = tel
        ctl.dispatch = Mock(return_value={})
        parents = {
            uid: "00-" + digit * 32 + "-" + "b" * 16 + "-01"
            for uid, digit in [("one", "1"), ("two", "2")]
        }
        desired = {"one": {}, "two": {}, "steady": {}}
        ctl.observe(desired, parents)
        _, probes = ctl.dispatch.call_args.args
        self.assertEqual(probes.keys(), parents.keys())
        tel.traces.force_flush()
        handoffs = {
            format(s.context.span_id, "016x"): s
            for s in spans.get_finished_spans()
            if s.name == "node.dispatch"
        }
        for uid, value in probes.items():
            _, trace_id, span_id, _ = value.split("-")
            self.assertEqual(trace_id, parents[uid].split("-")[1])
            self.assertEqual(format(handoffs[span_id].parent.span_id, "016x"), "b" * 16)
        batch = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        tel.runtime_events([
            {"op": "create", "pod": "one", "start": 1, "end": 2, "ok": True},
            {"op": "storage_prepare", "pod": "two", "start": 1, "end": 2, "ok": False},
            {"op": "ps", "pod": "", "start": 1, "end": 2, "ok": True},
        ], batch, probes)
        tel.traces.force_flush()
        runtime = {span.name: span for span in spans.get_finished_spans()
                   if span.name.startswith("runtime.")}
        for operation, carrier in (("create", probes["one"]),
                                   ("storage_prepare", probes["two"]), ("ps", batch)):
            _, trace_id, span_id, _ = carrier.split("-")
            self.assertEqual(runtime["runtime." + operation].context.trace_id, int(trace_id, 16))
            self.assertEqual(runtime["runtime." + operation].parent.span_id, int(span_id, 16))
        self.assertEqual(runtime["runtime.storage_prepare"].status.status_code.name, "ERROR")
        ctl.observe(desired)
        self.assertEqual(ctl.dispatch.call_args.args[1], {})

    def test_guest_runtime_spans_and_metrics_reach_otlp_receiver(self):
        # A real HTTP exchange over connected sockets needs no listening port.
        frames = []

        class Receiver(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                data = self.rfile.read(int(self.headers["Content-Length"]))
                msg = (
                    ExportTraceServiceRequest
                    if self.path == "/v1/traces"
                    else ExportMetricsServiceRequest
                )()
                msg.ParseFromString(data)
                frames.append((self.path, msg))
                self.send_response(200)
                self.send_header("Content-Length", "0")
                self.end_headers()

        class LocalTransport(requests.adapters.BaseAdapter):
            def send(self, request, **kwargs):
                client, peer = socket.socketpair()

                def receive():
                    with peer:
                        Receiver(peer, ("127.0.0.1", 1), None)

                thread = threading.Thread(target=receive)
                thread.start()
                conn = http.client.HTTPConnection("collector")
                try:
                    conn.sock = client
                    conn.request(
                        "POST", request.path_url, request.body, dict(request.headers)
                    )
                    raw = conn.getresponse()
                    resp = requests.Response()
                    resp.status_code = raw.status
                    resp._content = raw.read()
                    return resp
                finally:
                    conn.close()
                    thread.join(3)

            def close(self):
                pass

        session = requests.Session()
        session.mount("http://collector/", LocalTransport())
        t = telemetry.Telemetry(
            "paprika-node",
            "sail",
            "fixture",
            "ns",
            OTLPSpanExporter(endpoint="http://collector/v1/traces", session=session),
            OTLPMetricExporter(endpoint="http://collector/v1/metrics", session=session),
        )
        feed = Mock()
        feed.frame.return_value = {
            "runningPods": 1,
            "completePods": 1,
            "podSource": "micropod",
            "nodeCapacity": {"cpuCores": 2, "memoryBytes": 32768},
            "summary": {
                "node": {
                    "cpu": {"usageNanoCores": 500000000},
                    "memory": {"usageBytes": 8192, "availableBytes": 24576},
                },
                "pods": [
                    {
                        "podRef": {"name": "pod-a"},
                        "cpu": {"usageNanoCores": 100000000},
                        "memory": {"workingSetBytes": 1024},
                    }
                ],
            },
        }
        t.observe_resources(feed)
        t.record_provisioning("pod_created_to_ready", 7)
        t.record_provisioning("request_to_serving", 11.25)
        t.record_provisioning("request_to_serving", -1)
        traceparent = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        uid = "00000000-0000-4000-8000-000000000001"
        try:
            # The guest runs in a separate Python process. Only the Sail network
            # boundary and the Docker executable are fixtures here.
            with tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                guest = directory / "guest.py"
                guest.write_text(
                    "import json,sys,worker\n"
                    + "print(json.dumps(worker.reconcile(json.load(sys.stdin), "
                    + repr(tmp)
                    + ")))\n"
                )
                docker = directory / "docker"
                docker.write_text('#!/bin/sh\n[ "$1" = ps ]\n')
                docker.chmod(0o700)
                api = Sail("fixture-key")

                def exchange(method, path, body, **kwargs):
                    self.assertEqual(
                        (method, path), ("POST", "/sailboxes/sb_fixture/exec")
                    )
                    env = {
                        "PATH": str(directory)
                        + os.pathsep
                        + str(Path(sys.executable).parent)
                        + os.pathsep
                        + os.defpath,
                        "PYTHONPATH": str(Path(worker.__file__).parent),
                    }
                    run = subprocess.run(
                        body["command"],
                        env=env,
                        capture_output=True,
                        timeout=8,
                        check=True,
                    )
                    return io.BytesIO(
                        b"\n".join(
                            json.dumps(event).encode()
                            for event in [
                                {"type": "started", "exec_request_id": "fixture"},
                                {
                                    "type": "stdout",
                                    "data": base64.b64encode(run.stdout).decode(),
                                    "seq": 1,
                                },
                                {
                                    "type": "exit",
                                    "status": "succeeded",
                                    "return_code": 0,
                                },
                            ]
                        )
                    )

                ctl = controller.Controller(
                    SimpleNamespace(
                        instance="sb_fixture",
                        node="fixture",
                        namespace="ns",
                        kubeconfig="",
                        context="",
                    ),
                    api,
                )
                ctl.telemetry, ctl.hostname, ctl.uid, ctl.worker = (
                    t,
                    socket.gethostname(),
                    uid,
                    str(guest),
                )
                with patch.object(api, "_open", side_effect=exchange):
                    ctl.observe({}, {"fixture": traceparent})
                self.assertNotIn(
                    "traceparent", json.loads((directory / (uid + ".json")).read_text())
                )
            t.traces.force_flush()
            t.metrics.force_flush()
        finally:
            t.close()
        spans = {
            s.name: s
            for path, msg in frames
            if path == "/v1/traces"
            for r in msg.resource_spans
            for scope in r.scope_spans
            for s in scope.spans
        }
        self.assertEqual(spans["provider.exec"].parent_span_id.hex(), "b" * 16)
        self.assertEqual(
            spans["runtime.ps"].parent_span_id, spans["provider.exec"].span_id
        )
        self.assertEqual(spans["runtime.ps"].trace_id.hex(), "a" * 32)
        for op in ("provider.exec.http", "provider.exec.decode", "runtime.command"):
            self.assertEqual(spans[op].parent_span_id, spans["provider.exec"].span_id)
            self.assertLess(spans[op].start_time_unix_nano, spans[op].end_time_unix_nano)
        for span in spans.values():
            attrs = {a.key: a.value.string_value for a in span.attributes}
            self.assertEqual(
                (attrs["node_type"], attrs["provider"], attrs["node"]),
                ("sandbox", "sail", "fixture"),
            )
        for path, msg in frames:
            batches = (
                msg.resource_spans if path == "/v1/traces" else msg.resource_metrics
            )
            for batch in batches:
                attrs = {a.key: a.value.string_value for a in batch.resource.attributes}
                self.assertEqual(attrs["paprika.node.type"], "sandbox")
        exported = {
            m.name: m
            for path, msg in frames
            if path == "/v1/metrics"
            for r in msg.resource_metrics
            for scope in r.scope_metrics
            for m in scope.metrics
        }
        self.assertEqual(
            exported["paprika.worker.pod_cpu"].gauge.data_points[0].as_double, 0.1
        )
        for metric in exported.values():
            for point in getattr(metric, metric.WhichOneof("data")).data_points:
                attrs = {a.key: a.value.string_value for a in point.attributes}
                self.assertEqual(
                    (attrs["node_type"], attrs["provider"], attrs["node"]),
                    ("sandbox", "sail", "fixture"),
                )
        self.assertEqual(
            exported["paprika.worker.node_memory"].gauge.data_points[0].as_int, 8192
        )
        self.assertEqual(
            exported["paprika.worker.node_memory_capacity"].gauge.data_points[0].as_int,
            32768,
        )
        self.assertEqual(
            exported["paprika.worker.node_memory_available"]
            .gauge.data_points[0]
            .as_int,
            24576,
        )
        self.assertEqual(
            exported["paprika.worker.node_cpu_capacity"].gauge.data_points[0].as_int, 2
        )
        self.assertGreaterEqual(
            exported["paprika.worker.bridge.cpu"].sum.data_points[0].as_double, 0
        )
        points = exported["paprika.worker.provisioning.duration"].histogram.data_points
        observations = {
            next(a.value.string_value for a in p.attributes if a.key == "milestone"): (
                p.sum,
                p.count,
            )
            for p in points
        }
        self.assertEqual(
            observations,
            {"pod_created_to_ready": (7, 1), "request_to_serving": (11.25, 1)},
        )
        self.assertTrue(
            all(
                p.as_double > 0
                for p in exported[
                    "paprika.worker.provisioning.observed_at"
                ].gauge.data_points
            )
        )
        self.assertEqual(
            exported["paprika.worker.pod_memory"].gauge.data_points[0].as_int, 1024
        )
        operations = {
            next(a.value.string_value for a in point.attributes if a.key == "operation")
            for point in exported["paprika.worker.operations"].sum.data_points
        }
        self.assertTrue({"provider.exec", "provider.exec.http", "provider.exec.decode"} <= operations)
