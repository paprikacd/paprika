"""Cloudflare document cache decisions and frontend origin trips per UTC quarter."""
from collections import defaultdict
from datetime import datetime, timedelta, timezone
from functools import lru_cache
from pathlib import Path
import json
import sys
import urllib.request

import usage
from web import PERIOD, cutoff


TOKEN = Path("/var/run/shorted-cloudflare/token")
DECISIONS = ("hit", "kv-hit", "miss", "bypass", "unpublished", "unavailable")
MAP_PATHS = ["/ownership/connections", *("/housing/" + state for state in
                                         ("act", "nsw", "nt", "qld", "sa", "tas", "vic", "wa"))]
SCOPE = 'clientRequestHTTPHost:"shorted.com.au",clientRequestHTTPMethodName:"GET",userAgent_notlike:"%early hints%",datetime_geq:$start,datetime_lt:$end'
ROUTES = {"maps": "clientRequestPath_in:$maps", "charts": 'clientRequestPath_like:"/edge/v1/stock/%/data"'}
KINDS = {"visitors": 'requestSource:"eyeball"',
         "origin": 'requestSource_in:["eyeball","edgeWorkerFetch"],originResponseStatus_gt:0'}
GROUP_LIMIT = 128
ORIGIN_QUERY = (
    "query Cache($zone:string!,$start:Time!,$end:Time!,$maps:[string!]!) {viewer{zones(filter:{zoneTag:$zone}){"
    + "\n".join(
        f"{route}_{kind}:httpRequestsAdaptiveGroups(limit:{GROUP_LIMIT},filter:{{{SCOPE},{path},{condition}}})"
        "{dimensions{datetimeFifteenMinutes} count}"
        for route, path in ROUTES.items() for kind, condition in KINDS.items()
    ) + "}}}"
)


def window_time(raw, start, end):
    at = datetime.fromisoformat(raw.replace("Z", "+00:00"))
    if at.tzinfo is None:  # Analytics Engine returns UTC without an offset.
        at = at.replace(tzinfo=timezone.utc)
    if not start <= at < end or at.minute % 15 or at.second or at.microsecond:
        raise ValueError("Invalid quarter")
    return at


def origin_windows(start, end):
    response = usage.request("https://api.cloudflare.com/client/v4/graphql", TOKEN.read_text().strip(), {
        "query": ORIGIN_QUERY, "variables": {"zone": usage.ZONE, "start": start.isoformat(),
                                             "end": end.isoformat(), "maps": MAP_PATHS},
    })
    if response.get("errors"):
        raise ValueError("Cloudflare rejected the origin query")
    zone, = response["data"]["viewer"]["zones"]
    quarters = defaultdict(dict)
    for route in ROUTES:
        for kind in KINDS:
            groups = zone[f"{route}_{kind}"]
            if len(groups) >= GROUP_LIMIT:
                raise ValueError("Truncated origin result")
            for row in groups:
                at = window_time(row["dimensions"]["datetimeFifteenMinutes"], start, end)
                key = route, kind
                n = row["count"]
                if key in quarters[at] or type(n) is not int or n < 0:
                    raise ValueError("Invalid origin group")
                quarters[at][key] = n
    result = {}
    for at, counts in quarters.items():
        for route in ROUTES:
            if counts.get((route, "visitors"), 0) > 0:
                counts.setdefault((route, "origin"), 0)
        result[at] = [("cache_route_requests", n, {"route": route, "kind": kind})
                      for (route, kind), n in counts.items()]
    return result


def document_windows(start, end):
    sql = f"""SELECT toStartOfInterval(timestamp, INTERVAL '15' MINUTE) AS quarter,
        blob1 AS outcome, SUM(_sample_interval) AS n FROM shorted_document_cache_production
        WHERE timestamp >= toDateTime('{start:%Y-%m-%d %H:%M:%S}')
          AND timestamp < toDateTime('{end:%Y-%m-%d %H:%M:%S}')
        GROUP BY quarter, outcome LIMIT 1001 FORMAT JSON"""
    req = urllib.request.Request(
        f"https://api.cloudflare.com/client/v4/accounts/{usage.ACCOUNT}/analytics_engine/sql",
        data=sql.encode(), headers={"Authorization": "Bearer " + TOKEN.read_text().strip()},
    )
    with usage.client.open(req, timeout=20) as response:
        body = response.read(1024 * 1024 + 1)
    if len(body) > 1024 * 1024:
        raise ValueError("Oversized cache result")
    return document_rows(json.loads(body)["data"], start, end)


def document_rows(rows, start, end):
    if len(rows) >= 1001:
        raise ValueError("Truncated cache result")
    buckets = defaultdict(dict)
    for row in rows:
        at = window_time(row["quarter"], start, end)
        outcome = row["outcome"]
        if outcome in ("kv-error", "write-error"):
            continue  # Secondary events are not additional requests.
        if outcome not in DECISIONS:
            raise ValueError("Unknown document outcome")
        value = str(row["n"])
        if not value.isascii() or not value.isdecimal() or outcome in buckets[at]:
            raise ValueError("Invalid document group")
        buckets[at][outcome] = int(value)
    return {at: [("cache_document_requests", counts.get(d, 0), {"outcome": d}) for d in DECISIONS]
            for at, counts in buckets.items() if sum(counts.values()) > 0}


SOURCES = {"document": document_windows, "origin": origin_windows}


def collector(read):
    @lru_cache(maxsize=1)
    def completed(end):
        start = end - PERIOD
        return read(start, end).get(start, [])

    return lambda now: list(completed(cutoff(now)))  # usage.serve appends scrape health.


def seed(now, output):
    end = cutoff(now)
    samples = defaultdict(list)
    # One row per quarter per series; both APIs support these bounded ranges.
    for read in SOURCES.values():
        start = end - timedelta(days=1)
        for at, rows in sorted(read(start, end).items()):
            for name, value, attrs in rows:
                labels = {**attrs, "instance": "127.0.0.1:9464", "job": "shorted-cloud-usage",
                          "otel_scope_name": "shorted.cloud.usage"}
                tags = ",".join(f'{k}="{v}"' for k, v in sorted(labels.items()))
                samples[name].append(f"shorted_cloud_{name}{{{tags}}} {value} {int((at + PERIOD).timestamp())}\n")
    with output.open("w") as stream:
        for name, lines in samples.items():
            stream.write(f"# TYPE shorted_cloud_{name} gauge\n")
            stream.writelines(lines)
        stream.write("# EOF\n")


if __name__ == "__main__":
    if sys.argv[1:] == ["seed"]:
        seed(datetime.now(timezone.utc), Path("/seed/history.om"))
    else:
        usage.SOURCES = {name: (120, collector(read)) for name, read in SOURCES.items()}
        usage.NAMES = ["cache_document_requests", "cache_route_requests", "read_ok"]
        usage.serve()
