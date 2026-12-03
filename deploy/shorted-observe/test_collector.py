import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

import collector


class Fixture(BaseHTTPRequestHandler):
    data = {}
    reads = []

    def log_message(self, *args):
        pass

    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.reads.append((self.path, request, self.headers.get("Authorization")))
        if self.path == "/redirect":
            self.send_response(307)
            self.send_header("Location", "/unexpected")
        else:
            self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(self.data).encode())

    def do_GET(self):
        self.send_response(200)
        if self.path == "/edge":
            self.send_header("X-Shorted-Edge", "cloudflare")
        self.end_headers()
        self.wfile.write(json.dumps(self.data).encode() if self.path == "/reporter" else b"OK")


class Integration(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Fixture)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.url = "http://127.0.0.1:%d/" % self.server.server_port
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        secret = Path(tmp.name) / "secret"
        secret.write_text("fixture")
        self.enterContext(patch.object(collector, "WEB", self.url))
        self.enterContext(patch.object(collector, "SECRET", secret))
        Fixture.reads = []

    def test_billing_aggregates_only(self):
        row = {"customerId": "cust-private", "email": "private@example.com",
               "status": "active", "tier": "premium", "cancelAtPeriodEnd": True}
        Fixture.data = {"subscriptions": [row, row, dict(row, status="trialing"),
                        dict(row, tier="unknown", customerId="other")], "truncated": False}
        counts = collector.billing_counts(collector.admin_summary("billing", "alive"))
        self.assertEqual(counts, {"active_paid_plan": 1, "trialing": 1, "past_due": 0,
                         "unpaid": 0, "cancelling": 1, "active_unmapped": 1})
        self.assertEqual(Fixture.reads, [("/billing", {"action": "alive"}, "Bearer fixture")])
        with self.assertRaises(ValueError):
            collector.billing_counts({"subscriptions": [dict(row, customerId=None)]})

    def test_accounts(self):
        summary = dict(total=4, signedInLast30Days=2, signedUpLast7Days=0,
                       signedUpLast30Days=1, emailVerified=2, disabled=1, truncated=False)
        Fixture.data = summary
        counts = collector.account_counts(collector.admin_summary("admin-users", "summary"))
        self.assertEqual((counts["registered"], counts["signed_up_7d"]), (4, 0))
        with self.assertRaises(ValueError):
            collector.account_counts(dict(summary, signedUpLast7Days=True))

    def test_incomplete_sources_and_redirects(self):
        for payload in [{"truncated": True}, {}, [], {"truncated": 0}]:
            Fixture.data = payload
            with self.assertRaises(ValueError):
                collector.admin_summary("admin-users", "summary")
        with self.assertRaises(collector.urllib.error.HTTPError) as raised:
            collector.admin_summary("redirect", "summary")
        raised.exception.close()
        self.assertNotIn("/unexpected", [r[0] for r in Fixture.reads])

    def test_edge_requires_route_identity(self):
        self.assertEqual(collector.probe("Cloudflare API", self.url + "edge"), {"Cloudflare API": 1})
        self.assertEqual(collector.probe("Cloudflare API", self.url + "origin"), {"Cloudflare API": 0})
        self.assertEqual(collector.probe("Cloud Run API", self.url + "origin"), {"Cloud Run API": 1})


    def test_job_checkins_use_the_reporter_response(self):
        for pending, expected in ((0, 1), (3, 0), (None, None), (True, None), (-1, None)):
            with self.subTest(pending=pending):
                Fixture.data = {"healthy": True}
                if pending is not None:
                    Fixture.data["kubernetes_jobs_pending_retry"] = pending
                result = {"Job reporter": 1}
                if expected is not None:
                    result["Job check-ins"] = expected
                self.assertEqual(collector.probe("Job reporter", self.url + "reporter"), result)
        Fixture.data = {"healthy": False, "kubernetes_jobs_pending_retry": 0}
        self.assertEqual(collector.probe("Job reporter", self.url + "reporter"), {"Job reporter": 0})
