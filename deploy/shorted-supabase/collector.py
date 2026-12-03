"""Publish one bounded pg_stat_database snapshot from the Shorted read-only role."""
import json
from pathlib import Path
import threading
import time

import psycopg
from opentelemetry.exporter.prometheus import PrometheusMetricReader
from opentelemetry.metrics import Observation
from opentelemetry.sdk.metrics import MeterProvider
from prometheus_client import start_http_server

HOST = "aws-0-ap-southeast-2.pooler.supabase.com"
CREDENTIAL = Path("/var/run/shorted-postgres/credentials")
QUERY = """
SELECT numbackends, pg_catalog.pg_database_size(datname) AS database_bytes,
       xact_commit, xact_rollback, blks_hit, blks_read, tup_inserted, tup_updated,
       tup_deleted, temp_bytes, temp_files, deadlocks
FROM pg_catalog.pg_stat_database WHERE datname = current_database()
"""
# Fixed columns and labels keep relation, session, and query identities out of telemetry.
GAUGES = {"connections": {"": "numbackends"}, "database_bytes": {"": "database_bytes"}}
COUNTERS = {
    "transactions": {"commit": "xact_commit", "rollback": "xact_rollback"},
    "blocks": {"hit": "blks_hit", "read": "blks_read"},
    "row_writes": {"insert": "tup_inserted", "update": "tup_updated", "delete": "tup_deleted"},
    "temp_bytes": {"": "temp_bytes"}, "temp_files": {"": "temp_files"}, "deadlocks": {"": "deadlocks"},
}


def collect():
    auth = json.loads(CREDENTIAL.read_text())
    with psycopg.connect(
        host=HOST, port=5432, dbname="postgres", user=auth["username"], password=auth["password"],
        sslmode="verify-full", sslrootcert=str(Path(__file__).with_name("supabase-root.crt")),
        connect_timeout=5, autocommit=True,
        application_name="paprika_shorted_stats", row_factory=psycopg.rows.dict_row,
    ) as conn:
        with conn.transaction():
            conn.execute("SET TRANSACTION READ ONLY")
            conn.execute("SET LOCAL statement_timeout = '4s'")
            row = conn.execute(QUERY).fetchone()
    if row is None or any(type(value) is not int or value < 0 for value in row.values()):
        raise ValueError("Incomplete database statistics")
    return row


class Snapshot:
    def __init__(self):
        self.lock = threading.Lock()
        self.row = None
        self.at = 0.0
        self.ok = None

    def sample(self):
        try:
            row = collect()
        except Exception as exc:
            print(f"Database statistics unavailable ({type(exc).__name__})", flush=True)
            row = None
        with self.lock:
            self.row, self.ok, self.at = row, int(row is not None), time.monotonic()

    def observations(self, fields):
        def read(_):
            with self.lock:
                if self.ok is None or time.monotonic() - self.at > 90:
                    return []
                if fields is None:
                    return [Observation(self.ok)]
                if self.row is None:
                    return []
                return [Observation(self.row[field], {"kind": kind} if kind else {})
                        for kind, field in fields.items()]
        return read


def register_metrics(snapshot, provider):
    meter = provider.get_meter("shorted.supabase")
    for name, fields in GAUGES.items():
        meter.create_observable_gauge("shorted_pg_" + name, callbacks=[snapshot.observations(fields)])
    for name, fields in COUNTERS.items():
        meter.create_observable_counter("shorted_pg_" + name, callbacks=[snapshot.observations(fields)])
    meter.create_observable_gauge("shorted_pg_read_ok", callbacks=[snapshot.observations(None)])


def serve():
    snapshot = Snapshot()
    register_metrics(snapshot, MeterProvider(metric_readers=[PrometheusMetricReader()]))
    start_http_server(9464, addr="127.0.0.1")
    while True:
        snapshot.sample()
        time.sleep(60)


if __name__ == "__main__":
    serve()
