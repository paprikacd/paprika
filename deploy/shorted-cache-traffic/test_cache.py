from datetime import datetime, timedelta, timezone
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import cache

START = datetime(2026, 12, 4, 7, 45, tzinfo=timezone.utc)
END = START + cache.PERIOD


class CacheTrafficTests(unittest.TestCase):
    def test_decisions_and_empty_windows(self):
        row = {"quarter": "2026-12-04 07:45:00", "outcome": "kv-hit", "n": "5"}
        error = dict(row, outcome="write-error", n="8")
        rows = cache.document_rows([row, dict(row, outcome="bypass", n="12"), error], START, END)[START]
        self.assertEqual(sum(n for _, n, _ in rows), 17)
        self.assertEqual(dict((a["outcome"], n) for _, n, a in rows)["hit"], 0)
        self.assertEqual(cache.document_rows([error], START, END), {})
        for bad in [[row, row], [dict(row, n="-1")], [dict(row, outcome="new-outcome")],
                    [dict(row, quarter=END.isoformat())], [row] * 1001]:
            with self.assertRaises(ValueError):
                cache.document_rows(bad, START, END)

    def test_full_origin_trips_and_zero(self):
        def group(n):
            return {"dimensions": {"datetimeFifteenMinutes": START.isoformat()}, "count": n}
        zone = {"maps_visitors": [group(5)], "maps_origin": [group(6)],
                "charts_visitors": [group(2)], "charts_origin": []}
        with patch.object(cache.Path, "read_text", return_value="fixture"), patch.object(
            cache.usage, "request", return_value={"data": {"viewer": {"zones": [zone]}}}
        ) as request:
            rows = cache.origin_windows(START, END)[START]
            self.assertIn(("cache_route_requests", 6, {"route": "maps", "kind": "origin"}), rows)
            self.assertIn(("cache_route_requests", 0, {"route": "charts", "kind": "origin"}), rows)
            query = request.call_args.args[2]["query"]
            self.assertIn('requestSource_in:["eyeball","edgeWorkerFetch"],originResponseStatus_gt:0', query)
            self.assertNotIn("edgeWorkerCacheAPI", query)
            zone["charts_visitors"] = []
            self.assertFalse(any(a["route"] == "charts" for _, _, a in cache.origin_windows(START, END)[START]))
            for bad in [[group(2), group(3)], [group(-1)], [group(1)] * cache.GROUP_LIMIT]:
                zone["maps_origin"] = bad
                with self.assertRaises(ValueError):
                    cache.origin_windows(START, END)

    def test_poll_retries_failures_and_does_not_mutate_cached_observations(self):
        from unittest.mock import Mock
        read = Mock(side_effect=[ValueError("unavailable"), {START: [("metric", 2, {})]}])
        collect = cache.collector(read)
        with self.assertRaises(ValueError):
            collect(END + timedelta(minutes=6))
        collect(END + timedelta(minutes=6)).append(("extra", 7, {}))
        self.assertEqual(collect(END + timedelta(minutes=7)), [("metric", 2, {})])
        self.assertEqual(read.call_count, 2)

    def test_seed_uses_measurement_end_and_live_labels(self):
        with tempfile.TemporaryDirectory() as root, patch.dict(cache.SOURCES, {
            "fixture": lambda s, e: {START: [("cache_route_requests", 8, {"route": "maps", "kind": "origin"})]}
        }, clear=True):
            path = Path(root) / "history.om"
            cache.seed(END + timedelta(minutes=5), path)
            body = path.read_text()
            self.assertIn('job="shorted-cloud-usage"', body)
            self.assertIn('kind="origin"', body)
            self.assertIn(f" 8 {int(END.timestamp())}\n", body)
            self.assertTrue(body.endswith("# EOF\n"))
