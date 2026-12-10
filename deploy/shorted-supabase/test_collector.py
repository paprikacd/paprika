import os
import unittest
from unittest.mock import patch

import psycopg
from opentelemetry.exporter.prometheus import PrometheusMetricReader
from opentelemetry.sdk.metrics import MeterProvider
from prometheus_client import CollectorRegistry, generate_latest

import collector


class MetricsTests(unittest.TestCase):
    def setUp(self):
        self.snapshot = collector.Snapshot()
        self.registry = CollectorRegistry()
        provider = MeterProvider(metric_readers=[PrometheusMetricReader(registry=self.registry)])
        self.addCleanup(provider.shutdown)
        collector.register_metrics(self.snapshot, provider)

    def scrape(self):
        return generate_latest(self.registry).decode()

    def test_success_failure_and_expiration(self):
        fields = [field for metrics in (collector.GAUGES, collector.COUNTERS)
                  for labels in metrics.values() for field in labels.values()]
        with patch.object(collector, "collect", return_value=dict.fromkeys(fields, 0)):
            self.snapshot.sample()
        self.assertIn("shorted_pg_connections", self.scrape())
        self.assertIn("# TYPE shorted_pg_blocks_total counter", self.scrape())
        with patch.object(collector, "collect", side_effect=TimeoutError):
            self.snapshot.sample()
        failed = self.scrape()
        self.assertIn("shorted_pg_read_ok", failed)
        self.assertNotIn("shorted_pg_blocks_total", failed)
        self.assertNotIn("shorted_pg_connections", failed)
        with patch.object(collector.time, "monotonic", return_value=self.snapshot.at + 91):
            self.assertNotIn("shorted_pg_read_ok", self.scrape())

    @unittest.skipUnless(os.environ.get("SHORTED_TEST_PG_SOCKET"), "requires disposable local PostgreSQL")
    def test_database_to_exposition(self):
        connect = psycopg.connect
        def local(**options):
            self.assertEqual(options["sslmode"], "verify-full")
            self.assertEqual(options["sslrootcert"], str(collector.Path(collector.__file__).with_name("supabase-root.crt")))
            return connect(host=os.environ["SHORTED_TEST_PG_SOCKET"], dbname="postgres",
                           row_factory=options["row_factory"], autocommit=True)
        with patch.object(collector.Path, "read_text", return_value='{"username":"test","password":"test"}'), \
             patch.object(collector.psycopg, "connect", side_effect=local):
            self.snapshot.sample()
        data = self.scrape()
        self.assertEqual(self.snapshot.ok, 1)
        self.assertGreater(self.snapshot.row["database_bytes"], 0)
        for name in ("transactions", "row_writes", "blocks", "temp_bytes", "temp_files", "deadlocks"):
            self.assertIn("shorted_pg_" + name + "_total", data)
        self.assertNotIn("password", data)
