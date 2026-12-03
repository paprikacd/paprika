"""Shorted frontend traffic from completed Cloudflare quarter hours."""
from collections import defaultdict
from datetime import datetime, timedelta, timezone
from functools import lru_cache
from pathlib import Path
import re
import sys

import usage


PERIOD = timedelta(minutes=15)
LAG = timedelta(minutes=5)
QUERY = """query Web($zone:string!,$start:Time!,$end:Time!) {
 viewer {zones(filter:{zoneTag:$zone}) {
 httpRequestsAdaptiveGroups(limit:1000,filter:{
 clientRequestHTTPHost_in:["shorted.com.au","www.shorted.com.au"],requestSource:"eyeball",userAgent_notlike:"%early hints%",
 datetime_geq:$start,datetime_lt:$end}) {
 dimensions {datetimeFifteenMinutes cacheStatus edgeResponseStatus}
 count sum {edgeResponseBytes} }
 staticAssets:httpRequestsAdaptiveGroups(limit:1000,filter:{
 clientRequestHTTPHost_in:["shorted.com.au","www.shorted.com.au"],requestSource:"eyeball",userAgent_notlike:"%early hints%",
 clientRequestPath_like:"/_next/static/%",edgeResponseStatus:200,datetime_geq:$start,datetime_lt:$end}) {
 dimensions {datetimeFifteenMinutes cacheStatus edgeResponseStatus}
 count sum {edgeResponseBytes} }}}}"""
CACHE = (
    "hit",
    "miss",
    "expired",
    "revalidated",
    "dynamic",
    "bypass",
    "none",
    "stale",
    "updating",
    "other",
)
NAMES = [
    "web_responses",
    "web_cache_requests",
    "web_cache_bytes",
    "web_static_cache_requests",
    "web_window_end_seconds",
]


def cutoff(now):
    eligible = now - LAG
    return eligible.replace(minute=eligible.minute // 15 * 15, second=0, microsecond=0)


def buckets(start, end):
    token = Path("/var/run/shorted-cloudflare/token").read_text().strip()
    result = usage.request(
        "https://api.cloudflare.com/client/v4/graphql",
        token,
        {
            "query": QUERY,
            "variables": {
                "zone": usage.ZONE,
                "start": start.isoformat(),
                "end": end.isoformat(),
            },
        },
    )
    if result.get("errors"):
        raise ValueError("Cloudflare rejected the web query")
    (zone,) = result["data"]["viewer"]["zones"]
    groups = zone["httpRequestsAdaptiveGroups"]
    assets = zone["staticAssets"]
    if max(len(groups), len(assets)) >= 1000:
        quarters = (end - start) // PERIOD
        if quarters < 2:
            raise ValueError("Incomplete web response groups")
        mid = start + (quarters // 2) * PERIOD
        return {**buckets(start, mid), **buckets(mid, end)}
    totals = defaultdict(lambda: defaultdict(int))
    add_groups(totals, groups, start, end, static=False)
    add_groups(totals, assets, start, end, static=True)
    return totals


def add_groups(totals, groups, start, end, *, static):
    seen = set()
    for row in groups:
        dims = row["dimensions"]
        at = datetime.fromisoformat(
            dims["datetimeFifteenMinutes"].replace("Z", "+00:00")
        )
        status, cache = dims["edgeResponseStatus"], dims["cacheStatus"].lower()
        count, size = row["count"], row["sum"]["edgeResponseBytes"]
        key = at, status, cache
        if (
            not start <= at < end
            or at.minute % 15
            or at.second
            or at.microsecond
            or type(status) is not int
            or not 0 <= status <= 999
            or not re.fullmatch("[a-z0-9_-]{1,32}", cache)
            or key in seen
            or any(type(v) is not int or v < 0 for v in (count, size))
        ):
            raise ValueError("Invalid web response group")
        seen.add(key)
        outcome = f"{status//100}xx" if 100 <= status < 600 else "other"
        cache = cache if cache in CACHE else "other"
        bucket = totals[at]
        if static:
            if status != 200:
                raise ValueError("Unexpected static asset status")
            bucket[("web_static_cache_requests", "status", cache)] += count
            continue
        bucket[("web_responses", "class", outcome)] += count
        bucket[("web_cache_requests", "status", cache)] += count
        bucket[("web_cache_bytes", "status", cache)] += size


def observations(at, groups):
    # Fill the documented HTTP classes only against an observed request population.
    if sum(v for (metric, _, _), v in groups.items() if metric == "web_responses") > 0:
        for code in ["1xx", "2xx", "3xx", "4xx", "5xx", "other"]:
            groups.setdefault(("web_responses", "class", code), 0)
        for metric in ["web_cache_requests", "web_cache_bytes"]:
            for cache in CACHE:
                groups.setdefault((metric, "status", cache), 0)
    if sum(v for (metric, _, _), v in groups.items() if metric == "web_static_cache_requests") > 0:
        for cache in CACHE:
            groups.setdefault(("web_static_cache_requests", "status", cache), 0)
    return [(name, v, {label: value}) for (name, label, value), v in groups.items()] + [
        ("web_window_end_seconds", (at + PERIOD).timestamp(), {})
    ]


def latest(now):
    end = cutoff(now)
    return completed_window(end)


@lru_cache(maxsize=1)
def completed_window(end):
    start = end - PERIOD
    return observations(start, buckets(start, end).get(start, {}))


def seed(now, output):
    # Populate only actual historical buckets. Timestamps mark the end of the measurement.
    end = cutoff(now)
    start = end - timedelta(hours=24)
    lines = defaultdict(list)
    while start < end:
        stop = min(start + timedelta(hours=3), end)
        for at, groups in sorted(buckets(start, stop).items()):
            ts = int((at + PERIOD).timestamp())
            for name, v, attrs in observations(at, groups):
                attrs = {
                    **attrs,
                    "job": "shorted-cloud-usage",
                    "instance": "127.0.0.1:9464",
                    "otel_scope_name": "shorted.cloud.usage",
                }
                label = ",".join(f'{k}="{value}"' for k, value in attrs.items())
                lines[name].append(f"shorted_cloud_{name}{{{label}}} {v} {ts}\n")
        start = stop
    with output.open("w") as f:
        for name, samples in sorted(lines.items()):
            f.write(f"# TYPE shorted_cloud_{name} gauge\n")
            f.writelines(samples)
        f.write("# EOF\n")


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "seed":
        seed(datetime.now(timezone.utc), Path("/seed/history.om"))
    else:
        usage.SOURCES = {"cloudflare_web": (120, latest)}
        usage.NAMES = [*NAMES, "read_ok"]
        usage.serve()
