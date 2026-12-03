"""Exercise the real collector and OTel exposition with isolated upstream data."""
import multiprocessing
import unittest
from urllib.request import urlopen
from unittest.mock import patch

from prometheus_client import start_http_server
from prometheus_client.parser import text_string_to_metric_families

import collector


def fixture_collector(port):
    collector.admin_summary = lambda route, action: (
        dict(total=8, signedInLast30Days=4, signedUpLast7Days=0,
             signedUpLast30Days=1, emailVerified=2, disabled=1)
        if route == "admin-users" else
        {"subscriptions": [{"customerId": "private-fixture-id", "status": "active",
                            "tier": "premium", "cancelAtPeriodEnd": False}]})
    collector.probe = lambda name, _: ({name: 1, "Job check-ins": 0} if name == "Job reporter" else {name: 1})
    def start_fixture_listener(_default_port, addr):
        server, thread = start_http_server(0, addr=addr)
        port.send(server.server_port)
        return server, thread

    with patch("prometheus_client.start_http_server", start_fixture_listener):
        collector.serve()


class Scrape(unittest.TestCase):
    def test_publication(self):
        receive, send = multiprocessing.Pipe(duplex=False)
        process = multiprocessing.Process(target=fixture_collector, args=(send,))
        process.start()
        try:
            self.assertTrue(receive.poll(10), "collector listener did not start")
            with urlopen(f"http://127.0.0.1:{receive.recv()}/metrics", timeout=3) as response:
                text = response.read().decode()
            self.assertNotIn("private-fixture-id", text)
            samples = {(s.name, s.labels.get("measure") or s.labels.get("target")): s.value
                       for family in text_string_to_metric_families(text) for s in family.samples}
            self.assertEqual(samples["shorted_customer_accounts", "registered"], 8)
            self.assertEqual(samples["shorted_customer_billing", "active_paid_plan"], 1)
            self.assertEqual(samples["shorted_platform_probe_ok", "Cloudflare API"], 1)
            self.assertEqual(samples["shorted_platform_probe_ok", "Job check-ins"], 0)
        finally:
            process.terminate()
            process.join(timeout=5)
            send.close()
            receive.close()
