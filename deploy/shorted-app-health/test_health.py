import unittest
from datetime import datetime, timezone
from unittest.mock import patch

import health


def iso(at):
    return datetime.fromtimestamp(at, timezone.utc).isoformat()


def monitor(label="api_token", status="HEALTHY", **changes):
    return {"name": "paid-feature: " + label, "status": "CRON_MONITOR_STATUS_" + status,
            "armed": True, "lastRunAt": iso(1000), "nextExpectedAt": iso(1700),
            "gracePeriodSeconds": "150", **changes}


def results(*rows, now=1500):
    return health.telesis_observation(lambda _: {"monitors": rows, "pageInfo": {}}, now)


class StockTests(unittest.TestCase):
    def test_checks_actual_stock_identity_and_values(self):
        point = {"timestamp": iso(1200), "totalProductInIssue": "100", "shortPosition": 1.4}
        data = {"productCode": "BHP", "points": [point]}
        self.assertEqual(health.stock_result("BHP", data, 1300), 1200)
        for invalid in ({"productCode": "CBA"}, {"points": []}, {"points": [dict(point, shortPosition=False)]},
                        {"points": [dict(point, timestamp=iso(1400))]}, {"points": [dict(point, shortPosition=101)]},
                        {"points": [{"timestamp": iso(1200), "reportedShortPositions": 25, "totalProductInIssue": 100}]}):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                health.stock_result("BHP", {**data, **invalid}, 1300)

    def test_protobuf_zero_position_is_valid(self):
        self.assertEqual(health.stock_result("CBA", {"productCode": "CBA", "points": [{
            "timestamp": iso(1000), "totalProductInIssue": 100}]}, 1300), 1000)


class PageTests(unittest.TestCase):
    def test_requires_visible_stock_heading_and_percentage(self):
        heading = "<h1>BHP Group (<span>BHP</span>) Short Interest</h1>"
        position = "<span>Short interest</span><b>1.63%</b>"
        for html, expected in [(heading + position, True), (heading + position.replace("1.63", "0"), True),
                               (heading + "<script>" + position + "</script>", False),
                               ("<h1>Not found</h1>" + position, False),
                               (heading + position.replace("1.63", "101"), False)]:
            with self.subTest(html=html):
                page = health.StockPage()
                page.feed(html)
                self.assertEqual(page.serves_bhp(), expected)


class MonitorTests(unittest.TestCase):
    def test_failed_and_late_and_deadline(self):
        self.assertEqual(results(monitor())["telesis_monitor_ok"], {"Paid BHP API": 1})
        for status in ["LATE", "FAILING"]:
            self.assertEqual(results(monitor(status=status))["telesis_monitor_ok"], {"Paid BHP API": 0})
        self.assertEqual(results(monitor(), now=1851)["telesis_monitor_ok"], {"Paid BHP API": 0})

    def test_unknown_has_no_pass_or_failure(self):
        for row in [monitor(armed=False), monitor(paused=True), monitor(lastRunAt=""),
                    monitor(status="RUNNING"), monitor(status="WAITING"), monitor(label="other")]:
            self.assertEqual(results(row)["telesis_monitor_ok"], {})
        self.assertEqual(results()["telesis_read_ok"], {"Telesis": 1})

    def test_no_partial_results_or_duplicate_monitors(self):
        pages = {"": {"monitors": [monitor("all")], "pageInfo": {"hasNextPage": True, "nextPageToken": "next"}},
                 "next": {"monitors": [monitor()], "pageInfo": {}}}
        data = health.telesis_observation(pages.__getitem__, now=1500)
        self.assertEqual(set(data["telesis_monitor_ok"]), {"Full paid journey", "Paid BHP API"})
        pages["next"]["pageInfo"] = {"hasNextPage": True}
        with self.assertRaises(ValueError):
            health.telesis_observation(pages.__getitem__, now=1500)
        with self.assertRaises(ValueError):
            results(monitor(), monitor())

    def test_token_only_goes_to_fixed_telesis_endpoint(self):
        with patch.object(health, "TOKEN") as token, patch.object(health, "read_json", return_value={}) as read:
            token.read_text.return_value = "fixture-read-key"
            health.monitor_page("")
            self.assertEqual(read.call_args.args[0].full_url, health.MONITORS)
            self.assertEqual(read.call_args.args[0].get_header("Authorization"), "Bearer fixture-read-key")
            with self.assertRaises(ValueError):
                health.stock_observation("BHP")
            self.assertIsNone(read.call_args.args[0].get_header("Authorization"))
            self.assertIsNone(health.NoRedirect().redirect_request(None, None, 302, "", {}, "https://other.test"))
