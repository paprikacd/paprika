import multiprocessing
import unittest
from datetime import datetime, timezone
from unittest.mock import patch
from urllib.request import urlopen

import usage

NOW = datetime(2026, 12, 2, 12, 3, tzinfo=timezone.utc)


class Providers(unittest.TestCase):
    def test_closed_hour_with_ingestion_lag(self):
        self.assertEqual(
            usage.window(NOW), ("2026-12-02T10:00:00Z", "2026-12-02T11:00:00Z")
        )

    def test_cache_statuses_and_worker_scope(self):
        groups = [
            {
                "dimensions": {"cacheStatus": "HIT"},
                "count": 8,
                "sum": {"edgeResponseBytes": 100},
            },
            {
                "dimensions": {"cacheStatus": "DYNAMIC"},
                "count": 2,
                "sum": {"edgeResponseBytes": 300},
            },
        ]
        with patch.object(
            usage.Path, "read_text", return_value="fixture"
        ), patch.object(usage, "request") as req:
            req.return_value = {
                "data": {"viewer": {"zones": [{"httpRequestsAdaptiveGroups": groups}]}}
            }
            self.assertEqual(
                usage.edge_usage(NOW)[0], ("edge_requests", 8, {"status": "hit"})
            )
            self.assertEqual(req.call_args.args[2]["variables"]["id"], usage.ZONE)
            req.return_value = {
                "data": {
                    "viewer": {
                        "accounts": [
                            {
                                "workersInvocationsAdaptive": [
                                    {"sum": {"requests": 10, "errors": 1}}
                                ]
                            }
                        ]
                    }
                }
            }
            self.assertEqual(
                usage.edge_usage(NOW, True),
                [("worker_requests", 10, {}), ("worker_errors", 1, {})],
            )
            self.assertIn(
                'scriptName:"shorted-edge-cache"', req.call_args.args[2]["query"]
            )
            req.return_value = {"errors": [{}], "data": {"viewer": {"zones": []}}}
            with self.assertRaises(ValueError):
                usage.edge_usage(NOW)

    def test_cloud_run_rejects_incomplete_aggregates(self):
        with patch.object(usage, "request", return_value={"nextPageToken": "more"}):
            with self.assertRaises(ValueError):
                usage.run_usage(NOW, "fixture")
        with patch.object(usage, "request", return_value={"timeSeries": []}):
            self.assertEqual(usage.run_usage(NOW, "fixture"), [])

    def test_zone_subscription_is_its_own_currency_and_period(self):
        record = {
            "success": True,
            "result": {"currency": "USD", "frequency": "yearly", "price": 60},
        }
        with patch.object(usage.Path, "read_text", return_value="test"), patch.object(
            usage, "request", return_value=record
        ) as req:
            self.assertEqual(
                usage.zone_subscription(NOW),
                [
                    (
                        "zone_subscription_price",
                        60,
                        {"currency": "USD", "frequency": "yearly"},
                    )
                ],
            )
            self.assertTrue(
                req.call_args.args[0].endswith(usage.ZONE + "/subscription")
            )
            del record["result"]["price"]
            with self.assertRaises(KeyError):
                usage.zone_subscription(NOW)

    def test_private_snapshot_uses_exact_hour_and_rejects_gaps(self):
        expected = "2026-12-02T11:00:00Z"
        with patch.object(usage, "google_token", return_value="test"), patch.object(
            usage, "request"
        ) as req:
            req.return_value = {"jobComplete": True, "totalRows": "0"}
            with self.assertRaises(ValueError):
                usage.edge_snapshot(expected)
            req.return_value = {
                "jobComplete": True,
                "totalRows": "1",
                "rows": [
                    {"f": [{"v": '[{"status":"hit","requests":"3","bytes":"120"}]'}]}
                ],
            }
            self.assertEqual(
                usage.edge_snapshot(expected),
                [
                    ("edge_requests", 3, {"status": "hit"}),
                    ("edge_bytes", 120, {"status": "hit"}),
                ],
            )
            self.assertEqual(
                req.call_args.args[2]["queryParameters"][0]["parameterValue"]["value"],
                expected,
            )

    def test_worker_snapshot_requires_observed_aggregate(self):
        with patch.object(usage, "google_token", return_value="test"), patch.object(
            usage, "request"
        ) as req:
            req.return_value = {"jobComplete": True, "totalRows": "0"}
            with self.assertRaises(ValueError):
                usage.edge_snapshot(usage.window(NOW)[1], True)
            self.assertIn("worker IS NOT NULL", req.call_args.args[2]["query"])
            req.return_value = {
                "jobComplete": True,
                "totalRows": "1",
                "rows": [{"f": [{"v": '{"requests":12,"errors":0}'}]}],
            }
            self.assertEqual(
                usage.edge_snapshot(usage.window(NOW)[1], True),
                [("worker_requests", 12, {}), ("worker_errors", 0, {})],
            )

    def test_billing_scope_and_completeness(self):
        records = [
            ["2026-11-30", "Cloud Run", "AUD", "0.9", "100"],
            ["2026-11-03", "Cloud Run", "AUD", "-0.3", "90"],
        ]
        data = {
            "jobComplete": True,
            "totalRows": "2",
            "rows": [{"f": [{"v": v} for v in row]} for row in records],
        }
        with patch.object(usage, "request", return_value=data) as req:
            rows = usage.net_cost(NOW, "fixture")
            self.assertAlmostEqual(next(v for k, v, a in rows if k == "cost_30d"), 0.6)
            self.assertEqual(next(v for k, v, a in rows if k == "cost"), 0.9)
            self.assertEqual(
                next(a for k, v, a in rows if k == "cost_daily"),
                {"day": "2026-11-30", "currency": "AUD"},
            )
            self.assertIn(usage.VIEW, req.call_args.args[2]["query"])
            data["pageToken"] = "more"
            with self.assertRaises(ValueError):
                usage.net_cost(NOW, "fixture")


def fixture(port):
    import prometheus_client

    start = prometheus_client.start_http_server

    def listen(_, addr):
        server, _thread = start(0, addr=addr)
        port.send(server.server_port)

    usage.SOURCES = {
        "cloud_run": (
            600,
            lambda now: [
                ("run_requests", 7, {"workload": "fixture", "kind": "service"})
            ],
        ),
        "cloudflare_zone": (600, lambda now: 1 / 0),
    }
    with patch.object(prometheus_client, "start_http_server", listen):
        usage.serve()


class Scrape(unittest.TestCase):
    def test_real_exposition(self):
        recv, send = multiprocessing.Pipe(duplex=False)
        proc = multiprocessing.Process(target=fixture, args=(send,))
        proc.start()
        try:
            self.assertTrue(recv.poll(10))
            with urlopen(f"http://127.0.0.1:{recv.recv()}/metrics", timeout=3) as r:
                body = r.read().decode()
            from prometheus_client.parser import text_string_to_metric_families

            samples = [
                s
                for family in text_string_to_metric_families(body)
                for s in family.samples
            ]
            self.assertTrue(
                any(
                    s.name == "shorted_cloud_run_requests"
                    and s.labels.get("workload") == "fixture"
                    and s.value == 7
                    for s in samples
                )
            )
            self.assertTrue(
                any(
                    s.name == "shorted_cloud_read_ok"
                    and s.labels.get("source") == "cloudflare_zone"
                    and s.value == 0
                    for s in samples
                )
            )
            self.assertFalse(
                any(s.name == "shorted_cloud_edge_requests" for s in samples)
            )
        finally:
            proc.terminate()
            proc.join(5)
            recv.close()
            send.close()
