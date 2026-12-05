"""Check the hosted receipt against Prometheus and Tempo after telemetry is flushed."""

import argparse
import json
import math
import os
import re
import time
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def read(origin, path, token, tenant=None):
    url = urlsplit(origin)
    if (
        url.scheme not in ("http", "https")
        or not url.hostname
        or url.username
        or url.password
        or url.query
        or url.fragment
    ):
        raise ValueError("Backend URL must be an HTTP(S) endpoint")
    headers = {"Accept": "application/json"}
    if tenant:
        if not re.fullmatch(r"[A-Za-z0-9!_.*'()-]{1,150}", tenant) or tenant in (
            ".",
            "..",
        ):
            raise ValueError("Expected one Tempo tenant ID")
        headers["X-Scope-OrgID"] = tenant
    if token:
        if url.scheme != "https" and url.hostname not in (
            "localhost",
            "127.0.0.1",
            "::1",
        ):
            raise ValueError("Remote backend tokens require HTTPS")
        headers["Authorization"] = "Bearer " + token
    try:
        with build_opener(NoRedirect()).open(
            Request(origin.rstrip("/") + path, headers=headers), timeout=5
        ) as response:
            data = response.read(8 * 1024 * 1024 + 1)
    except HTTPError as e:
        if e.code in (401, 403):
            raise RuntimeError(f"Backend refused query (HTTP {e.code})") from None
        raise
    if len(data) > 8 * 1024 * 1024:
        raise ValueError("Backend query exceeded response limit")
    return json.loads(data)


def check_trace(document, pods, sandbox=None):
    spans = [
        sp
        for batch in document.get("batches", document.get("resourceSpans", []))
        for group in batch.get(
            "scopeSpans", batch.get("instrumentationLibrarySpans", [])
        )
        for sp in group.get("spans", [])
    ]
    names = {s["name"] for s in spans}
    found = {
        k
        for k in (
            "Release.process",
            "provider.exec",
            "runtime.create",
            "runtime.start",
            "runtime.ready",
        )
        if k in names
    }
    if any(name.endswith("/ApplyBundle") for name in names):
        found.add("ApplyBundle")
    if any(name.endswith("/RollbackRelease") for name in names):
        found.add("RollbackRelease")

    def on_worker(span):
        if sandbox is None:
            return True
        attrs = {
            a["key"]: a.get("value", {}).get("stringValue")
            for a in span.get("attributes", [])
        }
        return (
            attrs.get("node_type") == "sandbox"
            and attrs.get("provider") == sandbox["provider"]
            and attrs.get("node") == sandbox["node"]
        )

    dispatch = {
        s["spanId"]
        for s in spans
        if s["name"] in ("provider.exec", "node.dispatch")
        and s.get("spanId")
        and on_worker(s)
    }
    owned = {
        a.get("value", {}).get("stringValue")
        for s in spans
        if s["name"] == "runtime.create"
        and s.get("parentSpanId") in dispatch
        and on_worker(s)
        for a in s.get("attributes", [])
        if a.get("key") == "k8s.pod.uid"
    } & pods
    return sorted(found), sorted(owned)


def check_metrics(rows, pods):
    measured = {}
    present = set()
    for row in rows:
        if not any(math.isfinite(float(v)) for _, v in row.get("values", [])):
            continue
        labels = row["metric"]
        name = labels["__name__"]
        present.add(name)
        if labels.get("pod") in pods:
            measured.setdefault(labels["pod"], set()).add(name)
    both = sorted(
        p
        for p, names in measured.items()
        if {"paprika_worker_pod_cpu", "paprika_worker_pod_memory_bytes"} <= names
    )
    return present, both


def sandbox_trace_search(tempo, trace_id, scope, pod_uid, start, end):
    selector = (
        '{ resource.service.name =~ "paprika-(node|node-bridge|deployment|provisioner)"'
        ' && span.node_type = "sandbox"'
        f' && span.node = {json.dumps(scope["node"])}'
        f' && span.provider = {json.dumps(scope["provider"])}'
        f' && span.k8s.pod.uid = {json.dumps(pod_uid)} }}'
    )
    params = {
        "q": selector,
        "start": math.floor(start),
        "end": math.ceil(end),
        "limit": 20,
    }
    result = read(
        tempo,
        "/api/search?" + urlencode(params),
        os.getenv("PAPRIKA_TEMPO_TOKEN"),
        os.getenv("PAPRIKA_TEMPO_TENANT"),
    )
    return any(
        row.get("traceID", "").lower() == trace_id for row in result.get("traces", [])
    )


def verify(receipt, prometheus, tempo):
    match = re.fullmatch(
        r"00-([0-9a-f]{32})-[0-9a-f]{16}-0[13]", receipt.get("traceparent") or ""
    )
    if not match:
        raise ValueError("Hosted verification requires a sampled receipt")
    trace_id = match[1]
    pods = {p["name"]: p["uid"] for step in receipt["steps"] for p in step["pods"]}
    scope = receipt["worker"]
    sandbox = scope if scope.get("nodeType") == "sandbox" else None
    series = (
        '{__name__=~"paprika_worker_(pod_cpu|pod_memory_bytes|node_cpu|node_memory_bytes|operations_total|scheduling_duration_seconds_count)",provider='
        + json.dumps(scope["provider"])
        + ",node="
        + json.dumps(scope["node"])
        + ",namespace="
        + json.dumps(receipt["namespace"])
        + (',node_type="sandbox"' if sandbox else "")
        + "}"
    )
    start = receipt["observationWindow"]["start"]
    end = receipt["observationWindow"]["end"] + 5

    def query(selector):
        result = read(
            prometheus,
            "/api/v1/query_range?"
            + urlencode({"query": selector, "start": start, "end": end, "step": 5}),
            os.getenv("PAPRIKA_PROMETHEUS_TOKEN"),
        )
        if result.get("status") != "success":
            raise ValueError("Prometheus query failed")
        return result["data"]["result"]

    deadline = time.monotonic() + 90
    pending = "waiting for ingestion"
    while True:
        try:
            spans, owned = check_trace(
                read(
                    tempo,
                    "/api/traces/" + trace_id,
                    os.getenv("PAPRIKA_TEMPO_TOKEN"),
                    os.getenv("PAPRIKA_TEMPO_TENANT"),
                ),
                set(pods.values()),
                sandbox,
            )
            present, both = check_metrics(query(series), pods)
            correlated = {name: pods[name] for name in both if pods[name] in owned}
            required = {
                "paprika_worker_node_cpu",
                "paprika_worker_node_memory_bytes",
                "paprika_worker_operations_total",
                "paprika_worker_scheduling_duration_seconds_count",
            }
            api, _ = check_metrics(
                query(
                    'paprika_api_request_total{job="paprika-worker-operator",path=~".*/(ApplyBundle|RollbackRelease)"}'
                ),
                {},
            )
            release, _ = check_metrics(
                query(
                    'paprika_reconcile_total{job="paprika-worker-operator",controller="release"}'
                ),
                {},
            )
            metrics_and_spans_ready = (
                len(spans) == 7
                and owned
                and correlated
                and required <= present
                and api
                and release
            )
            dashboard_match = None
            if metrics_and_spans_ready and sandbox:
                dashboard_match = sandbox_trace_search(
                    tempo, trace_id, scope, min(correlated.values()), start, end
                )
            if metrics_and_spans_ready and dashboard_match is not False:
                return {
                    "traceID": trace_id,
                    **(
                        {
                            "nodeType": "sandbox",
                            "provider": scope["provider"],
                            "node": scope["node"],
                            "sandboxTraceSearchVerified": dashboard_match,
                        }
                        if sandbox
                        else {}
                    ),
                    **(
                        {"tempoTenant": os.environ["PAPRIKA_TEMPO_TENANT"]}
                        if os.getenv("PAPRIKA_TEMPO_TENANT")
                        else {}
                    ),
                    "spans": spans,
                    "tracedPodUIDs": owned,
                    "measuredPods": both,
                    "correlatedPods": correlated,
                    "series": sorted(present | api | release),
                }
            pending = f"spans={spans}, tracedPods={len(owned)}, measuredPods={len(both)}, missingMetrics={sorted(required - present)}, api={bool(api)}, release={bool(release)}, dashboardTraceMatched={dashboard_match}"
        except HTTPError as error:
            if error.code not in (404, 429, 502, 503, 504):
                raise RuntimeError(
                    f"Backend query returned HTTP {error.code}"
                ) from None
            pending = f"HTTP {error.code}"
        except (OSError, TimeoutError) as error:
            pending = type(error).__name__
        if time.monotonic() >= deadline:
            raise RuntimeError("Hosted telemetry unverified: " + pending)
        time.sleep(3)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("receipt", type=Path)
    args = parser.parse_args()
    report = verify(
        json.loads(args.receipt.read_text()),
        os.environ["PAPRIKA_VERIFY_PROMETHEUS_URL"],
        os.environ["PAPRIKA_VERIFY_TEMPO_URL"],
    )
    print(json.dumps(report, indent=2))
