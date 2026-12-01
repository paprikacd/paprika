"""Fixed Shorted reads. Prometheus can scrape only the last bounded observation."""
import json
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path

WEB = "https://shorted-com-au-document-analyser.vercel.app/api/internal/"
PROBES = {
    "Cloudflare API": "https://api.shorted.com.au/health",
    "Cloud Run API": "https://shorts-uiekqxovma-km.a.run.app/health",
    "Cloud Run market data": "https://market-data-uiekqxovma-km.a.run.app/health",
    "Vercel web": "https://shorted-com-au-document-analyser.vercel.app/api/health",
    "Job reporter": "http://cronjob-reporter.shorted-jobs.svc.cluster.local:8080/healthz",
}
SECRET = Path("/var/run/shorted/service-token")
MAX_BYTES = 2 * 1024 * 1024


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())


def admin_summary(route, action):
    request = urllib.request.Request(
        WEB + route, json.dumps({"action": action}).encode(),
        {"Authorization": "Bearer " + SECRET.read_text().strip(),
         "Content-Type": "application/json"}, method="POST")
    with client.open(request, timeout=15) as response:
        if response.status != 200:
            raise ValueError("unexpected source status")
        payload = response.read(MAX_BYTES + 1)
    if len(payload) > MAX_BYTES:
        raise ValueError("source exceeded size limit")
    result = json.loads(payload)
    if not isinstance(result, dict) or result.get("truncated") is not False:
        raise ValueError("incomplete source")
    return result


def account_counts(summary):
    fields = {"registered": "total", "signed_in_30d": "signedInLast30Days",
              "signed_up_7d": "signedUpLast7Days", "signed_up_30d": "signedUpLast30Days",
              "email_verified": "emailVerified", "disabled": "disabled"}
    values = {label: summary[key] for label, key in fields.items()}
    if any(type(v) is not int or v < 0 or v > values["registered"] for v in values.values()):
        raise ValueError("invalid account counts")
    return values


def billing_counts(summary):
    customers = {state: set() for state in
                 ("active_paid_plan", "trialing", "past_due", "unpaid", "cancelling", "active_unmapped")}
    # Only the two plans mapped to a configured Shorted Stripe price qualify.
    # A customer with several subscriptions counts once in each applicable group.
    if not isinstance(summary["subscriptions"], list):
        raise ValueError("missing subscription list")
    for row in summary["subscriptions"]:
        state, customer = row["status"], row["customerId"]
        if not isinstance(customer, str) or not customer or type(row["cancelAtPeriodEnd"]) is not bool:
            raise ValueError("incomplete subscription")
        if state == "active":
            if row["tier"] in ("premium", "api_access"):
                customers["active_paid_plan"].add(customer)
                if row["cancelAtPeriodEnd"]:
                    customers["cancelling"].add(customer)
            else:
                customers["active_unmapped"].add(customer)
        elif state in ("trialing", "past_due", "unpaid"):
            customers[state].add(customer)
        else:
            raise ValueError("unexpected subscription state")
    return {state: len(ids) for state, ids in customers.items()}


def probe(name, url):
    with client.open(urllib.request.Request(url, headers={"User-Agent": "Paprika-Shorted-Health/1"}), timeout=8) as response:
        if response.status != 200:
            return {name: 0}
        if name == "Job reporter":
            payload = response.read(4097)
            if len(payload) > 4096:
                return {name: 0}
            status = json.loads(payload)
            if status.get("healthy") is not True:
                return {name: 0}
            result = {name: 1}
            pending = status.get("kubernetes_jobs_pending_retry")
            if type(pending) is int and pending >= 0:
                result["Job check-ins"] = int(pending == 0)
            return result
        if name in ("Cloud Run market data", "Vercel web"):
            payload = response.read(4097)
            if len(payload) > 4096:
                return {name: 0}
            status = json.loads(payload)
            key, expected = (("database", "connected") if name == "Cloud Run market data"
                             else ("service", "shorted-web"))
            return {name: int(status.get("status") == "healthy" and status.get(key) == expected)}
        ok = (response.read(64).strip() == b"OK" and
              (name != "Cloudflare API" or response.headers.get("X-Shorted-Edge") == "cloudflare"))
        return {name: int(ok)}


def serve():
    from opentelemetry.exporter.prometheus import PrometheusMetricReader
    from opentelemetry.metrics import Observation
    from opentelemetry.sdk.metrics import MeterProvider
    from prometheus_client import start_http_server

    meter = MeterProvider(metric_readers=[PrometheusMetricReader()]).get_meter("shorted.observe")
    lock, snapshots = threading.Lock(), {}

    def observe(source, max_age, key):
        def read(_options):
            with lock:
                snapshot = snapshots.get(source)
            if not snapshot or time.monotonic() - snapshot[0] > max_age:
                return []
            return [Observation(value, {key: label}) for label, value in snapshot[1].items()]
        return read

    def poll(name, interval, collect, *, probe_source=False):
        while True:
            try:
                values = collect()
                success = 1
            except Exception as exc:
                # Exceptions and bodies from private reads may contain identifiers.
                print(f"{name} read failed ({type(exc).__name__})", flush=True)
                success = 0
                values = {name: 0} if probe_source else {}
            now = time.monotonic()
            with lock:
                snapshots[name] = (now, values)
                snapshots[name + "_read"] = (now, {name: success})
            time.sleep(interval)

    sources = [
        ("accounts", "shorted_customer_accounts", "measure", 900,
         lambda: account_counts(admin_summary("admin-users", "summary"))),
        ("billing", "shorted_customer_billing", "measure", 900,
         lambda: billing_counts(admin_summary("billing", "alive"))),
    ]
    for name, metric, key, interval, collect in sources:
        meter.create_observable_gauge(metric, callbacks=[observe(name, interval + 60, key)])
        threading.Thread(target=poll, args=(name, interval, collect), daemon=True).start()
    meter.create_observable_gauge("shorted_customer_source_read_ok",
        callbacks=[observe(name + "_read", interval + 60, "source") for name, _, _, interval, _ in sources])
    meter.create_observable_gauge("shorted_platform_probe_ok",
        callbacks=[observe(name, 90, "target") for name in PROBES])
    for name, url in PROBES.items():
        threading.Thread(target=poll, args=(name, 30, lambda n=name, u=url: probe(n, u)),
                         kwargs={"probe_source": True}, daemon=True).start()
    start_http_server(9464, addr="127.0.0.1")
    threading.Event().wait()


if __name__ == "__main__":
    serve()
