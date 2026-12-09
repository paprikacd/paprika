"""Read public stock charts and the five service-scoped Telesis paid-feature monitors."""
import json
import math
import re
import threading
import time
import urllib.request
from datetime import datetime
from html.parser import HTMLParser
from pathlib import Path

STOCKS = ("BHP", "CBA")
FEATURES = {"paid-feature: " + name: label for name, label in (
    ("api_token", "Paid BHP API"), ("entitlement", "Entitlement"),
    ("chat", "Chat stock tool"), ("gates", "Access gates"), ("all", "Full paid journey"))}
TOKEN = Path("/var/run/telesis/token")
ORG = "2571efb1-144c-4ec4-9757-30cdc23c920f"
SERVICE = "2d6332a1-f560-4a54-9032-4ef174cd0256"
MONITORS = "https://api.telesis.dev/uptimeapi.v1.CronMonitorService/ListCronMonitors"
INTERVAL = 60
LIMIT = 1 << 20


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())


def read_json(request):
    with client.open(request, timeout=10) as response:
        if response.status != 200 or response.headers.get_content_type() != "application/json":
            raise ValueError("expected a JSON response")
        body = response.read(LIMIT + 1)
    if len(body) > LIMIT:
        raise ValueError("oversized response")
    return json.loads(body)


def timestamp(value):
    instant = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if not instant.tzinfo:
        raise ValueError("timestamp without timezone")
    return instant.timestamp()


def stock_result(code, data, now):
    points = data.get("points")
    if data.get("productCode") != code or not isinstance(points, list) or not points:
        raise ValueError("wrong stock or empty history")
    latest = 0
    for point in points:
        at = timestamp(point["timestamp"])
        position = point.get("shortPosition", 0)  # Protobuf JSON omits numeric zero.
        if (type(position) not in (float, int) or not math.isfinite(position)
                or not 0 <= position <= 100 or not 0 < at <= now
                or type(point.get("totalProductInIssue")) not in (int, str)
                or int(point["totalProductInIssue"]) <= 0
                or ("shortPosition" not in point and int(point.get("reportedShortPositions", 0)) != 0)):
            raise ValueError("invalid short-position observation")
        latest = max(latest, at)
    return latest


def stock_observation(code):
    request = urllib.request.Request(
        f"https://api.shorted.com.au/edge/v1/stock/{code}/data?period=1m",
        headers={"User-Agent": "Paprika-Shorted-Health/1", "Accept": "application/json"})
    latest = stock_result(code, read_json(request), time.time())
    return {"stock_serving_ok": {code: 1}, "stock_observation_timestamp_seconds": {code: latest}}


class StockPage(HTMLParser):
    """Check user-facing markup, ignoring metadata, scripts and dehydrated data."""
    hidden = {"head", "script", "style", "template", "noscript"}

    def __init__(self):
        super().__init__()
        self.skip = 0
        self.in_heading = False
        self.heading = []
        self.visible = []

    def handle_starttag(self, tag, attrs):
        if tag in self.hidden:
            self.skip += 1
        if tag == "h1" and not self.skip:
            self.in_heading = True

    def handle_endtag(self, tag):
        if tag in self.hidden:
            self.skip = max(self.skip - 1, 0)
        if tag == "h1":
            self.in_heading = False

    def handle_data(self, data):
        if not self.skip:
            self.visible.append(data)
            if self.in_heading:
                self.heading.append(data)

    def serves_bhp(self):
        heading = " ".join(" ".join(self.heading).split())
        visible = " ".join(" ".join(self.visible).split())
        position = re.search(r"\bShort interest\s+(\d+(?:\.\d+)?)\s*%", visible, re.I)
        return bool(re.search(r"\bBHP Group\s*\(\s*BHP\s*\)\s*Short Interest", heading, re.I)
                    and position and 0 <= float(position[1]) <= 100)


def stock_page_observation():
    req = urllib.request.Request("https://shorted.com.au/shorts/BHP", headers={
        "User-Agent": "Paprika-Shorted-Health/1", "Accept": "text/html"})
    with client.open(req, timeout=12) as response:
        if response.status != 200 or response.headers.get_content_type() != "text/html":
            raise ValueError("expected stock HTML")
        data = response.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError("oversized stock page")
    page = StockPage()
    page.feed(data.decode("utf-8"))
    page.close()
    return {"stock_page_ok": {"BHP page": int(page.serves_bhp())}}


def monitor_page(cursor):
    body = {"orgId": ORG, "serviceId": SERVICE, "page": {"pageSize": 100, "pageToken": cursor}}
    req = urllib.request.Request(MONITORS, json.dumps(body).encode(), headers={
        "Content-Type": "application/json", "User-Agent": "Paprika-Shorted-Health/1",
        "Connect-Protocol-Version": "1", "Authorization": "Bearer " + TOKEN.read_text().strip()})
    return read_json(req)


def telesis_observation(read_page=monitor_page, now=None):
    now = time.time() if now is None else now
    health, runs, seen = {}, {}, set()
    cursor = ""
    for _ in range(5):
        page = read_page(cursor)
        for row in page.get("monitors", []):
            label = FEATURES.get(row.get("name"))
            if not label:
                continue
            if label in seen:
                raise ValueError("duplicate expected monitor")
            seen.add(label)
            if row.get("paused") or not row.get("armed"):
                continue
            status = row.get("status")
            if row.get("lastRunAt"):
                at = timestamp(row["lastRunAt"])
                if not 0 < at <= now + 30:
                    raise ValueError("invalid last run time")
                runs[label] = at
            if status in ("CRON_MONITOR_STATUS_LATE", "CRON_MONITOR_STATUS_FAILING"):
                health[label] = 0
            elif status == "CRON_MONITOR_STATUS_HEALTHY" and label in runs and row.get("nextExpectedAt"):
                due = timestamp(row["nextExpectedAt"])
                grace = int(row.get("gracePeriodSeconds", 0))
                if grace < 0 or due < runs[label]:
                    raise ValueError("invalid monitor deadline")
                health[label] = int(now <= due + grace)
        info = page["pageInfo"]
        if not info.get("hasNextPage"):
            return {"telesis_monitor_ok": health, "telesis_last_run_timestamp_seconds": runs,
                    "telesis_read_ok": {"Telesis": 1}}
        new_cursor = info.get("nextPageToken")
        if not new_cursor or new_cursor == cursor:
            break
        cursor = new_cursor
    raise ValueError("incomplete monitor inventory")


def serve():
    from opentelemetry.exporter.prometheus import PrometheusMetricReader
    from opentelemetry.metrics import Observation
    from opentelemetry.sdk.metrics import MeterProvider
    from prometheus_client import start_http_server

    meter = MeterProvider(metric_readers=[PrometheusMetricReader()]).get_meter("shorted.app.health")
    lock, snapshots = threading.Lock(), {}

    def observe(metric, label_key):
        def callback(_options):
            with lock:
                values = list(snapshots.values())
            return [Observation(value, {label_key: label}) for updated, cadence, sample in values
                    if time.monotonic() - updated <= 2 * cadence
                    for label, value in sample.get(metric, {}).items()]
        return callback

    def poll(source, read, failed, cadence=INTERVAL):
        while True:
            try:
                sample = read()
            except Exception as exc:
                print(f"{source} read failed ({type(exc).__name__})", flush=True)
                sample = failed
            with lock:
                snapshots[source] = (time.monotonic(), cadence, sample)
            time.sleep(cadence)

    for metric, label in (("stock_page_ok", "page"), ("stock_serving_ok", "stock"), ("stock_observation_timestamp_seconds", "stock"),
                          ("telesis_monitor_ok", "check"), ("telesis_last_run_timestamp_seconds", "check"),
                          ("telesis_read_ok", "source")):
        meter.create_observable_gauge("shorted_app_" + metric, callbacks=[observe(metric, label)])
    threading.Thread(target=poll, args=("Stock page", stock_page_observation,
                     {"stock_page_ok": {"BHP page": 0}}, 300), daemon=True).start()
    for code in STOCKS:
        threading.Thread(target=poll, args=(code, lambda code=code: stock_observation(code),
                         {"stock_serving_ok": {code: 0}}), daemon=True).start()
    threading.Thread(target=poll, args=("Telesis", telesis_observation,
                     {"telesis_read_ok": {"Telesis": 0}}), daemon=True).start()
    start_http_server(9464, addr="127.0.0.1")
    threading.Event().wait()


if __name__ == "__main__":
    serve()
