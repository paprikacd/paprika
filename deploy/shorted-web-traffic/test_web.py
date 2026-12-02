from datetime import datetime, timedelta, timezone
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import web

AT = datetime(2026, 12, 2, 10, tzinfo=timezone.utc)


def group(status=200, cache="hit", count=9, size=1000):
    return {
        "dimensions": {
            "datetimeFifteenMinutes": AT.isoformat(),
            "edgeResponseStatus": status,
            "cacheStatus": cache,
        },
        "count": count,
        "sum": {"edgeResponseBytes": size},
    }


class WebTests(unittest.TestCase):
    def query(self, rows, errors=None):
        response = {
            "data": {"viewer": {"zones": [{"httpRequestsAdaptiveGroups": rows}]}},
            "errors": errors,
        }
        with patch.object(web.Path, "read_text", return_value="fixture"), patch.object(
            web.usage, "request", return_value=response
        ) as req:
            result = web.buckets(AT, AT + web.PERIOD)
            query = req.call_args.args[2]["query"]
            self.assertIn(
                'clientRequestHTTPHost_in:["shorted.com.au","www.shorted.com.au"]',
                query,
            )
            self.assertIn('requestSource:"eyeball"', query)
            return result

    def test_classes_and_cache_from_same_requests(self):
        groups = self.query(
            [group(), group(304, "revalidated", 2, 32), group(0, "unknown_new", 1, 0)]
        )[AT]
        web.observations(AT, groups)
        self.assertEqual(
            sum(v for (n, _, _), v in groups.items() if n == "web_responses"), 12
        )
        self.assertEqual(groups["web_responses", "class", "5xx"], 0)
        self.assertEqual(groups["web_responses", "class", "other"], 1)
        self.assertEqual(groups["web_cache_requests", "status", "hit"], 9)
        self.assertEqual(groups["web_cache_bytes", "status", "revalidated"], 32)

    def test_denied_truncated_and_missing(self):
        for rows, errors in [
            ([], ["denied"]),
            ([group()] * 1000, None),
            ([group(), group()], None),
            ([group(count=-1)], None),
        ]:
            with self.assertRaises(ValueError):
                self.query(rows, errors)
        self.assertEqual(self.query([]), {})
        self.assertEqual(
            [k for k, _, _ in web.observations(AT, {})], ["web_window_end_seconds"]
        )

    def test_cutoff_and_historical_labels(self):
        self.assertEqual(web.cutoff(AT + timedelta(minutes=18)), AT)
        self.assertEqual(web.cutoff(AT + timedelta(minutes=20)), AT + web.PERIOD)
        with tempfile.TemporaryDirectory() as root, patch.object(
            web, "buckets"
        ) as fetch:
            path = Path(root) / "history.om"
            fetch.side_effect = (
                lambda s, e: {AT: {("web_responses", "class", "2xx"): 9}}
                if s <= AT < e
                else {}
            )
            web.seed(AT + timedelta(hours=1), path)
            self.assertEqual(fetch.call_count, 8)
            data = path.read_text()
            self.assertIn('class="2xx"', data)
            self.assertIn('otel_scope_name="shorted.cloud.usage"', data)
            self.assertIn(" 9 " + str(int((AT + web.PERIOD).timestamp())), data)
            self.assertTrue(data.endswith("# EOF\n"))
