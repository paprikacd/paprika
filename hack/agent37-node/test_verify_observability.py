import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

import verify_observability as verification


class BackendChecks(unittest.TestCase):
    def test_tempo_request_carries_one_tenant(self):
        with patch.object(verification, "build_opener") as opener:
            send = opener.return_value.open
            send.return_value.__enter__.return_value.read.return_value = b"{}"
            verification.read(
                "https://tempo.example", "/api/traces/123", None, "paprika"
            )
            request = send.call_args.args[0]
            self.assertEqual(dict(request.header_items())["X-scope-orgid"], "paprika")
            for tenant in ("paprika|other", "bad\r\nheader", "..", "x" * 151):
                with self.subTest(tenant=tenant), self.assertRaises(ValueError):
                    verification.read(
                        "https://tempo.example", "/api/traces/123", None, tenant
                    )
            send.assert_called_once()

    def test_partial_trace_and_stale_pod_cannot_satisfy_acceptance(self):
        span = {
            "name": "runtime.create",
            "spanId": "3",
            "parentSpanId": "unrelated",
            "attributes": [{"key": "k8s.pod.uid", "value": {"stringValue": "uid"}}],
        }
        doc = {
            "batches": [
                {
                    "scopeSpans": [
                        {"spans": [span, {"name": "provider.exec", "spanId": "2"}]}
                    ]
                }
            ]
        }
        self.assertEqual(verification.check_trace(doc, {"uid"})[1], [])
        span["parentSpanId"] = "2"
        self.assertEqual(verification.check_trace(doc, {"uid"})[1], ["uid"])
        self.assertEqual(verification.check_trace(doc, {"old"})[1], [])
        rows = [
            {"metric": {"__name__": metric, "pod": "old"}, "values": [[1, "0"]]}
            for metric in ("paprika_worker_pod_cpu", "paprika_worker_pod_memory_bytes")
        ]
        self.assertFalse(verification.check_metrics(rows, {"new"})[1])
        self.assertEqual(verification.check_metrics(rows, {"old"})[1], ["old"])
        rows[1]["values"] = [[1, "NaN"]]
        self.assertFalse(verification.check_metrics(rows, {"old"})[1])

    def test_sandbox_correlation_checks_type_provider_and_name_on_both_spans(self):
        identity = {"node_type": "sandbox", "provider": "sail", "node": "shared-name"}

        def span(name, span_id, parent, attrs):
            return {
                "name": name,
                "spanId": span_id,
                "parentSpanId": parent,
                "attributes": [
                    {"key": k, "value": {"stringValue": v}} for k, v in attrs.items()
                ],
            }

        dispatch = span("node.dispatch", "d", "p", identity)
        create = span("runtime.create", "c", "d", {**identity, "k8s.pod.uid": "uid"})
        doc = {"batches": [{"scopeSpans": [{"spans": [dispatch, create]}]}]}
        self.assertEqual(verification.check_trace(doc, {"uid"}, identity)[1], ["uid"])
        for target in (dispatch, create):
            for attr in target["attributes"][:3]:
                with self.subTest(span=target["name"], key=attr["key"]):
                    previous = attr["value"]
                    attr["value"] = {"stringValue": "other"}
                    self.assertEqual(
                        verification.check_trace(doc, {"uid"}, identity)[1], []
                    )
                    attr["value"] = previous

    def test_accepted_receipt_ties_trace_and_backend_samples_to_the_same_pod(self):
        trace_id = "a" * 32
        receipt = {
            "traceparent": "00-" + trace_id + "-" + "b" * 16 + "-01",
            "namespace": "work",
            "worker": {"provider": "sail", "node": "worker"},
            "steps": [{"pods": [{"name": "web-1", "uid": "pod-uid"}]}],
            "observationWindow": {"start": 100, "end": 120},
        }

        def response(_origin, path, _token, tenant=None):
            if path.startswith("/api/traces/"):
                self.assertEqual(tenant, "paprika")
                self.assertEqual(path, "/api/traces/" + trace_id)
                spans = [
                    {"name": n, "spanId": n}
                    for n in (
                        "/ApplyBundle",
                        "/RollbackRelease",
                        "Release.process",
                        "provider.exec",
                        "runtime.ready",
                        "runtime.start",
                    )
                ]
                spans.append(
                    {
                        "name": "runtime.create",
                        "parentSpanId": "provider.exec",
                        "attributes": [
                            {"key": "k8s.pod.uid", "value": {"stringValue": "pod-uid"}}
                        ],
                    }
                )
                if receipt["worker"].get("nodeType") == "sandbox":
                    for span in spans:
                        span.setdefault("attributes", []).extend(
                            {"key": k, "value": {"stringValue": v}}
                            for k, v in {"node_type": "sandbox", "node": "worker", "provider": "sail"}.items()
                        )
                return {"batches": [{"scopeSpans": [{"spans": spans}]}]}
            if path.startswith("/api/search?"):
                self.assertEqual(tenant, "paprika")
                params = parse_qs(urlsplit(path).query)
                self.assertEqual((params["start"], params["end"]), (["100"], ["125"]))
                for condition in ('span.node_type = "sandbox"', 'span.node = "worker"', 'span.provider = "sail"', 'span.k8s.pod.uid = "pod-uid"'):
                    self.assertIn(condition, params["q"][0])
                return {"traces": [{"traceID": search_hit}]}
            self.assertIsNone(tenant)
            expr = parse_qs(urlsplit(path).query)["query"][0]
            if "paprika_worker_" in expr:
                self.assertIn('provider="sail"', expr)
                metrics = [
                    "paprika_worker_" + n
                    for n in (
                        "node_cpu",
                        "node_memory_bytes",
                        "operations_total",
                        "scheduling_duration_seconds_count",
                        "pod_cpu",
                        "pod_memory_bytes",
                    )
                ]
            else:
                metrics = [expr.split("{")[0]]
            return {
                "status": "success",
                "data": {
                    "result": [
                        {
                            "metric": {"__name__": n, "pod": "web-1"},
                            "values": [[105, "1"]],
                        }
                        for n in metrics
                    ]
                },
            }

        with (
            patch.dict("os.environ", {"PAPRIKA_TEMPO_TENANT": "paprika"}),
            patch.object(verification, "read", side_effect=response),
        ):
            result = verification.verify(receipt, "http://metrics", "http://traces")
        self.assertEqual(result["correlatedPods"], {"web-1": "pod-uid"})
        self.assertEqual(result["traceID"], trace_id)
        self.assertEqual(result["tempoTenant"], "paprika")
        self.assertNotIn("sandboxTraceSearchVerified", result)

        receipt["worker"]["nodeType"] = "sandbox"
        with (
            patch.dict("os.environ", {"PAPRIKA_TEMPO_TENANT": "paprika"}),
            patch.object(verification, "read", side_effect=response),
        ):
            search_hit = "c" * 32
            with (
                patch.object(verification.time, "monotonic", side_effect=[0, 91]),
                self.assertRaisesRegex(RuntimeError, "dashboardTraceMatched=False"),
            ):
                verification.verify(receipt, "http://metrics", "http://traces")
            search_hit = trace_id
            self.assertTrue(verification.verify(receipt, "http://metrics", "http://traces")["sandboxTraceSearchVerified"])

    def test_unsampled_receipt_never_queries_backends(self):
        with (
            patch.object(verification, "read") as read,
            self.assertRaisesRegex(ValueError, "sampled"),
        ):
            verification.verify(
                {"traceparent": "00-" + "a" * 32 + "-" + "b" * 16 + "-00"},
                "http://metrics",
                "http://traces",
            )
        read.assert_not_called()
