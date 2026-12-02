"""Read-only Shorted provider aggregates. Each observation describes a fixed UTC window."""
from collections import defaultdict
import json
import math
import threading
import time
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path

PROJECT = "rosy-clover-477102-t5"
ZONE = "41b338d2d75853d7bedb9a93f1e824f1"
ACCOUNT = "2132ccf47ceb5fff234c34d85490470a"
AUDIENCE = "//iam.googleapis.com/projects/334313144667/locations/global/workloadIdentityPools/vke-omega/providers/omega"
BQ = f"https://bigquery.googleapis.com/bigquery/v2/projects/{PROJECT}"
VIEW = f"{PROJECT}.shorted_observe.daily_net_cost"
CF_QUERY = """query Shorted($id: string!, $start: Time!, $end: Time!) {
 viewer { zones(filter:{zoneTag:$id}) { httpRequestsAdaptiveGroups(limit:64,
 filter:{requestSource:"eyeball",datetime_geq:$start,datetime_lt:$end}) {
 dimensions { cacheStatus } count sum { edgeResponseBytes } } } } }"""
WORKER_QUERY = """query Shorted($id: string!, $start: Time!, $end: Time!) {
 viewer { accounts(filter:{accountTag:$id}) { workersInvocationsAdaptive(limit:1,
 filter:{scriptName:"shorted-edge-cache",datetime_geq:$start,datetime_lt:$end}) {
 sum { requests errors } } } } }"""
# Cloud Monitoring publishes these DELTAs after sampling. Use a single aligned hour.
METRICS = {
    "cpu_seconds": "container/cpu/allocation_time",
    "gib_seconds": "container/memory/allocation_time",
    "billable_seconds": "container/billable_instance_time",
    "sent_bytes": "container/network/sent_bytes_count",
    "requests": "request_count",
}


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


client = urllib.request.build_opener(NoRedirect)


def request(url, token=None, body=None):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    with client.open(
        urllib.request.Request(
            url,
            headers=headers,
            data=json.dumps(body).encode() if body is not None else None,
        ),
        timeout=20,
    ) as response:
        data = response.read(1024 * 1024 + 1)
    if len(data) > 1024 * 1024:
        raise ValueError("response exceeded limit")
    return json.loads(data)


def google_token():
    jwt = Path("/var/run/shorted-google/token").read_text().strip()
    return request(
        "https://sts.googleapis.com/v1/token",
        body={
            "audience": AUDIENCE,
            "grantType": "urn:ietf:params:oauth:grant-type:token-exchange",
            "requestedTokenType": "urn:ietf:params:oauth:token-type:access_token",
            "subjectTokenType": "urn:ietf:params:oauth:token-type:jwt",
            "subjectToken": jwt,
            "scope": "https://www.googleapis.com/auth/cloud-platform",
        },
    )["access_token"]


def window(now):
    end = (now - timedelta(minutes=5)).replace(minute=0, second=0, microsecond=0)
    return tuple(
        t.isoformat().replace("+00:00", "Z") for t in (end - timedelta(hours=1), end)
    )


def number(value):
    if isinstance(value, bool) or not math.isfinite(v := float(value)):
        raise ValueError("invalid measurement")
    return v


def run_usage(now, token):
    start, end = window(now)
    rows = []
    for measure, metric in METRICS.items():
        for resource, label in (
            ("cloud_run_revision", "service_name"),
            ("cloud_run_job", "job_name"),
        ):
            if resource == "cloud_run_job" and measure == "requests":
                continue
            params = {
                "filter": f'metric.type="run.googleapis.com/{metric}" AND resource.type="{resource}"',
                "interval.startTime": start,
                "interval.endTime": end,
                "aggregation.alignmentPeriod": "3600s",
                "aggregation.perSeriesAligner": "ALIGN_SUM",
                "aggregation.crossSeriesReducer": "REDUCE_SUM",
                "aggregation.groupByFields": "resource.labels." + label,
                "pageSize": 500,
            }
            url = f"https://monitoring.googleapis.com/v3/projects/{PROJECT}/timeSeries?"
            data = request(url + urllib.parse.urlencode(params), token)
            if (
                data.get("nextPageToken")
                or data.get("executionErrors")
                or data.get("unreachable")
            ):
                raise ValueError("incomplete Cloud Monitoring result")
            for series in data.get("timeSeries", []):
                points = series["points"]
                if len(points) != 1 or points[0]["interval"]["endTime"] != end:
                    raise ValueError("unexpected alignment")
                value = points[0]["value"]
                rows.append(
                    (
                        "run_" + measure,
                        number(value.get("doubleValue", value.get("int64Value"))),
                        {
                            "workload": series["resource"]["labels"][label],
                            "kind": "service" if label == "service_name" else "job",
                        },
                    )
                )
    return rows


def edge_usage(now, worker=False):
    start, end = window(now)
    try:
        token = Path("/var/run/shorted-cloudflare/token").read_text().strip()
    except FileNotFoundError:
        return edge_snapshot(end, worker)
    data = request(
        "https://api.cloudflare.com/client/v4/graphql",
        token,
        {
            "query": WORKER_QUERY if worker else CF_QUERY,
            "variables": {
                "id": ACCOUNT if worker else ZONE,
                "start": start,
                "end": end,
            },
        },
    )
    if data.get("errors"):
        raise ValueError("analytics rejected query")
    (scope,) = data["data"]["viewer"]["accounts" if worker else "zones"]
    if worker:
        return [
            ("worker_" + k, number(row["sum"][k]), {})
            for row in scope["workersInvocationsAdaptive"]
            for k in ("requests", "errors")
        ]
    groups = scope["httpRequestsAdaptiveGroups"]
    if len(groups) >= 64:
        raise ValueError("cache status group limit")
    result = []
    for row in groups:
        labels = {"status": row["dimensions"]["cacheStatus"].lower()}
        result.extend(
            [
                ("edge_requests", number(row["count"]), labels),
                ("edge_bytes", number(row["sum"]["edgeResponseBytes"]), labels),
            ]
        )
    return result


def zone_subscription(_now):
    token = Path("/var/run/shorted-cloudflare-billing/token").read_text().strip()
    result = request(
        "https://api.cloudflare.com/client/v4/zones/" + ZONE + "/subscription", token
    )
    if result.get("success") is not True:
        raise ValueError("zone subscription unavailable")
    details = result["result"]
    frequency = details["frequency"]
    if details["currency"].upper() != "USD" or frequency not in (
        "monthly",
        "yearly",
        "quarterly",
        "weekly",
    ):
        raise ValueError("unexpected subscription terms")
    return [
        (
            "zone_subscription_price",
            number(details["price"]),
            {"currency": "USD", "frequency": frequency},
        )
    ]


def edge_snapshot(end, worker=False):
    # Only a snapshot for this exact hour can fill the dashboard. A delayed writer
    # leaves a gap rather than repeatedly counting the previous hour.
    field = "worker" if worker else "cache"
    available = "AND worker IS NOT NULL" if worker else ""
    sql = f"""SELECT TO_JSON_STRING({field}) FROM `{PROJECT}.shorted_observe.edge_hourly`
        WHERE window_end=@end_time {available} ORDER BY inserted_at DESC LIMIT 1"""
    result = request(
        BQ + "/queries",
        google_token(),
        {
            "query": sql,
            "useLegacySql": False,
            "location": "us-east1",
            "maximumBytesBilled": "16777216",
            "timeoutMs": 10000,
            "parameterMode": "NAMED",
            "queryParameters": [
                {
                    "name": "end_time",
                    "parameterType": {"type": "TIMESTAMP"},
                    "parameterValue": {"value": end},
                }
            ],
        },
    )
    if (
        not result.get("jobComplete")
        or result.get("errors")
        or result.get("pageToken")
        or result.get("totalRows") != "1"
    ):
        raise ValueError("no verified snapshot for this hour")
    groups = json.loads(result["rows"][0]["f"][0]["v"])
    if worker:
        return [("worker_" + k, number(groups[k]), {}) for k in ("requests", "errors")]
    if not isinstance(groups, list) or len(groups) >= 64:
        raise ValueError("invalid snapshot")
    rows = []
    for group in groups:
        labels = {"status": group["status"]}
        rows.extend(
            [
                ("edge_requests", number(group["requests"]), labels),
                ("edge_bytes", number(group["bytes"]), labels),
            ]
        )
    return rows


def net_cost(now, token):
    today = now.date()
    since = today - timedelta(days=30)
    week = today - timedelta(days=7)
    sql = f"""SELECT CAST(day AS STRING), service, currency, net_cost, last_usage FROM `{VIEW}`
    WHERE day >= @since AND day < @today ORDER BY day, service, currency"""
    params = [
        {
            "name": name,
            "parameterType": {"type": "DATE"},
            "parameterValue": {"value": day.isoformat()},
        }
        for name, day in (("since", since), ("today", today))
    ]
    data = request(
        BQ + "/queries",
        token,
        {
            "query": sql,
            "parameterMode": "NAMED",
            "queryParameters": params,
            "useLegacySql": False,
            "location": "us-east1",
            "maximumBytesBilled": "268435456",
            "timeoutMs": 15000,
            "maxResults": 3000,
        },
    )
    if (
        not data.get("jobComplete")
        or data.get("errors")
        or data.get("pageToken")
        or int(data["totalRows"]) != len(data.get("rows", []))
    ):
        raise ValueError("incomplete billing query")
    weekly, monthly, daily, last_usage = (defaultdict(float) for _ in range(4))
    for row in data.get("rows", []):
        day, service, currency, amount, last = (f["v"] for f in row["f"])
        key = (service, currency)
        monthly[key] += number(amount)
        last_usage[key] = max(last_usage[key], number(last))
        if day >= week.isoformat():
            weekly[key] += number(amount)
            daily[(day, currency)] += number(amount)
    out = [
        ("cost_daily", value, {"day": day, "currency": currency})
        for (day, currency), value in daily.items()
    ]
    for name, values in (
        ("cost", weekly),
        ("cost_30d", monthly),
        ("cost_last_usage_seconds", last_usage),
    ):
        out.extend(
            (name, value, {"service": service, "currency": currency})
            for (service, currency), value in values.items()
        )
    return out


SOURCES = {
    "cloudflare_billing": (21600, zone_subscription),
    "cloud_run": (600, lambda now: run_usage(now, google_token())),
    "gcp_billing": (21600, lambda now: net_cost(now, google_token())),
    "cloudflare_zone": (600, edge_usage),
    "cloudflare_worker": (600, lambda now: edge_usage(now, True)),
}
NAMES = [
    "zone_subscription_price",
    *("run_" + n for n in METRICS),
    "edge_requests",
    "edge_bytes",
    "worker_requests",
    "worker_errors",
    "cost",
    "cost_30d",
    "cost_daily",
    "cost_last_usage_seconds",
    "read_ok",
    "window_end_seconds",
]


def serve():
    from opentelemetry.exporter.prometheus import PrometheusMetricReader
    from opentelemetry.metrics import Observation
    from opentelemetry.sdk.metrics import MeterProvider
    from prometheus_client import start_http_server

    meter = MeterProvider(metric_readers=[PrometheusMetricReader()]).get_meter(
        "shorted.cloud.usage"
    )
    lock = threading.Lock()
    snapshots = {}

    def read(name):
        def callback(_):
            with lock:
                return [
                    Observation(v, attrs)
                    for expires, rows in snapshots.values()
                    if time.monotonic() < expires
                    for metric, v, attrs in rows
                    if metric == name
                ]

        return callback

    def poll(source, interval, collect):
        while True:
            now = datetime.now(timezone.utc)
            try:
                rows = collect(now)
                if source in ("cloud_run", "cloudflare_zone", "cloudflare_worker"):
                    rows.append(
                        (
                            "window_end_seconds",
                            datetime.fromisoformat(window(now)[1]).timestamp(),
                            {"source": source},
                        )
                    )
                ok = 1
            except Exception as exc:
                print(f"{source} read failed ({type(exc).__name__})", flush=True)
                ok, rows = 0, []
            rows.append(("read_ok", ok, {"source": source}))
            with lock:
                snapshots[source] = time.monotonic() + interval + 120, rows
            time.sleep(interval)

    for metric in NAMES:
        meter.create_observable_gauge(
            "shorted_cloud_" + metric, callbacks=[read(metric)]
        )
    for source, (interval, collect) in SOURCES.items():
        threading.Thread(
            target=poll, args=(source, interval, collect), daemon=True
        ).start()
    start_http_server(9464, addr="127.0.0.1")
    threading.Event().wait()


if __name__ == "__main__":
    serve()
