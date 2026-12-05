#!/usr/bin/env python3
"""Apply the compute sample and add the measured kubectl timings to its Micropod trace."""

import argparse
import json
import re
import secrets
import subprocess
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parents[2]
NAMESPACE = "paprika-lifecycle"
LOCAL_WORKER = "paprika-micropod-local"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", type=Path, required=True)
    parser.add_argument("--context", required=True)
    parser.add_argument("--otlp", required=True, help="Loopback OTLP HTTP origin")
    parser.add_argument("--sandbox-worker", default=LOCAL_WORKER, help="Registered Micropod worker name")
    args = parser.parse_args()
    if not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", args.sandbox_worker):
        parser.error("--sandbox-worker must be a DNS label")
    endpoint = urlsplit(args.otlp)
    if (endpoint.scheme != "http" or endpoint.hostname != "127.0.0.1"
            or not endpoint.port or endpoint.path not in ("", "/")
            or endpoint.username is not None or endpoint.query or endpoint.fragment):
        parser.error("--otlp must be a loopback HTTP origin with a port")
    if not re.fullmatch(r"kind-paprika-(deploy|compute)-[0-9a-f]{8,12}", args.context):
        parser.error("use an isolated Paprika demo cluster")
    k = ["kubectl", "--kubeconfig", str(args.kubeconfig), "--context", args.context]
    active = subprocess.check_output([*k, "config", "current-context"], text=True).strip()
    if active != args.context:
        parser.error("the demo context must be current in the supplied kubeconfig")
    existing = subprocess.check_output(
        [*k, "-n", NAMESPACE, "get", "pod", "micropod-web", "kubernetes-web",
         "--ignore-not-found", "-o", "name"], text=True,
    ).strip()
    if existing:
        parser.error("use a fresh demo namespace for apply-to-ready timings")

    manifest = (ROOT / "config/samples/compute/workloads.yaml").read_text()
    manifest = manifest.replace(LOCAL_WORKER, args.sandbox_worker)
    start = time.time_ns()
    subprocess.run([*k, "apply", "-f", "-"], input=manifest, text=True, check=True, stdout=subprocess.PIPE)
    acknowledged = time.time_ns()

    def observe(name):
        subprocess.run([*k, "-n", NAMESPACE, "wait", "--for=condition=Ready",
                        "--timeout=120s", "pod/" + name], check=True, stdout=subprocess.PIPE)
        ready = time.time_ns()
        pod = json.loads(subprocess.check_output([*k, "-n", NAMESPACE, "get", "pod", name, "-o", "json"]))
        trace_id = next((c["message"] for c in pod["status"]["conditions"]
                         if c["type"] == "compute.paprika.io/Trace"), "")
        return name, (ready, pod, trace_id)

    with ThreadPoolExecutor(max_workers=2) as pool:
        observed = dict(pool.map(observe, ["micropod-web", "kubernetes-web"]))
    ready, _, trace_id = observed["micropod-web"]
    if not re.fullmatch(r"[0-9a-f]{32}", trace_id) or int(trace_id, 16) == 0:
        raise RuntimeError("the Micropod Pod has no recorded provisioning trace")

    # The bridge assigns its trace ID after observing the scheduled Pod. Publish
    # the measured client intervals afterward without inventing a parent edge.
    def span(name, end, parent=None):
        result = {"traceId": trace_id, "spanId": secrets.token_hex(8), "name": name,
                  "kind": 3, "startTimeUnixNano": str(start), "endTimeUnixNano": str(end),
                  "status": {"code": 1}}
        if parent:
            result["parentSpanId"] = parent
        return result

    client = span("kubectl.apply_to_ready", ready)
    data = {"resourceSpans": [{
        "resource": {"attributes": [{"key":"service.name","value":{"stringValue":"paprika-kubectl-demo"}}]},
        "scopeSpans": [{"spans": [client, span("kubectl.apply", acknowledged, client["spanId"])]}],
    }]}
    request = Request(args.otlp.rstrip("/") + "/v1/traces",
                      data=json.dumps(data).encode(), headers={"Content-Type": "application/json"})
    with urlopen(request, timeout=5):
        pass
    print(json.dumps({
        "applyAcknowledgedMs": round((acknowledged - start) / 1e6, 2),
        "pods": {name: {"applyToReadyMs": round((end - start) / 1e6, 2),
                        "uid": pod["metadata"]["uid"], "worker": pod["spec"]["nodeName"], "traceId": tid}
                 for name, (end, pod, tid) in observed.items()},
    }, indent=2))


if __name__ == "__main__":
    main()
