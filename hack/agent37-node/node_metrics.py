"""Fan out one node sampler to local Summary API and NDJSON clients."""

import datetime
import http.client
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from guest_metrics import MAX_AGE_MS

INTERVAL = 5
CLOCK_SKEW_MS = 2000


def iso(ms):
    return (
        datetime.datetime.fromtimestamp(ms / 1000, datetime.UTC)
        .isoformat(timespec="milliseconds")
        .replace("+00:00", "Z")
    )


def milliseconds(stamp):
    dt = datetime.datetime.fromisoformat(stamp)
    return int(dt.timestamp()) * 1000 + dt.microsecond // 1000


class NodeMetrics:
    def __init__(self, node, instance, provider=None):
        self.node, self.instance = node, instance
        self.provider = provider
        self.changed = threading.Condition()
        self.inventory = None
        self.raw = None
        self.sequence = 0
        self.closed = False

    def bind(self, objects, observations):
        inventory = {}
        for uid, obs in observations.items():
            running = obs["state"].get("running")
            if running:
                pod = objects[uid]
                meta = pod["metadata"]
                inventory[obs["id"]] = {
                    "podRef": {
                        "uid": uid,
                        "namespace": meta["namespace"],
                        "name": meta["name"],
                    },
                    "startTime": pod.get("status", {}).get("startTime")
                    or meta["creationTimestamp"],
                    "container": pod["spec"]["containers"][0]["name"],
                    "processStartMs": milliseconds(running["startedAt"]),
                }
        with self.changed:
            if self.inventory != inventory:
                self.inventory = inventory
                self.sequence += 1
                self.changed.notify_all()

    def publish(self, raw):
        with self.changed:
            if raw is not None and raw["hostname"] != self.instance:
                raise ValueError("metrics source instance changed")
            if raw and self.raw:
                node, before = raw["node"], self.raw["node"]
                elapsed = node["timeMs"] - before["timeMs"]
                delta = node["cpuNs"] - before["cpuNs"]
                if (
                    node["bootMs"] == before["bootMs"]
                    and 0 < elapsed <= MAX_AGE_MS
                    and delta >= 0
                ):
                    node["nanoCores"] = delta * 1000 // elapsed
                for cid, sample in raw["containers"].items():
                    prev = self.raw["containers"].get(cid, {})
                    if (
                        "cpuNs" not in sample
                        or "cpuNs" not in prev
                        or sample["startMs"] != prev["startMs"]
                    ):
                        continue
                    elapsed = sample["timeMs"] - prev["timeMs"]
                    delta = sample["cpuNs"] - prev["cpuNs"]
                    if (
                        0 < elapsed <= MAX_AGE_MS
                        and delta >= 0
                        and node["bootMs"] == before["bootMs"]
                    ):
                        sample["usageNanoCores"] = delta * 1000 // elapsed
            self.raw = raw
            self.sequence += 1
            self.changed.notify_all()

    def sample(self, read, stopped):
        while not stopped.is_set():
            with self.changed:
                if self.closed:
                    return
                ids = list(self.inventory or ())
            try:
                self.publish(read(ids))
            except (
                OSError,
                http.client.HTTPException,
                RuntimeError,
                ValueError,
                KeyError,
                TypeError,
                IndexError,
            ) as err:
                # Provider failures are independent of workload reconciliation.
                print(f"Node metrics unavailable ({type(err).__name__})", flush=True)
                self.publish(None)
            stopped.wait(INTERVAL)

    def close(self):
        with self.changed:
            self.closed = True
            self.changed.notify_all()

    def frame(self, after=None):
        with self.changed:
            if after is not None:
                self.changed.wait_for(
                    lambda: self.closed or self.sequence != after, timeout=INTERVAL
                )
            if self.closed:
                return None
            raw, inventory, seq = self.raw, self.inventory, self.sequence
        now = time.time_ns() // 1_000_000
        frame = {
            "sequence": seq,
            "nodeType": "sandbox",
            "node": self.node,
            "status": "unavailable",
            "summary": None,
        }
        if self.provider:
            frame["provider"] = self.provider
        if (
            raw is None
            or not -CLOCK_SKEW_MS <= now - raw["node"]["timeMs"] <= MAX_AGE_MS
        ):
            return frame
        node = raw["node"]
        if "capacity" in node:
            frame["nodeCapacity"] = node["capacity"]
        stamp = iso(node["timeMs"])
        cpu = {"time": stamp, "usageCoreNanoSeconds": node["cpuNs"]}
        if "nanoCores" in node:
            cpu["usageNanoCores"] = node["nanoCores"]
        summary = {
            "node": {
                "nodeName": self.node,
                "startTime": iso(node["bootMs"]),
                "cpu": cpu,
                "memory": {"time": stamp, **node["memory"]},
            },
            "pods": [],
        }
        complete = 0
        for cid, ref in sorted((inventory or {}).items()):
            sample = raw["containers"].get(cid)
            if (
                not sample
                or sample["startMs"] != ref["processStartMs"]
                or not ref["processStartMs"] <= sample["timeMs"] <= now + CLOCK_SKEW_MS
                or now - sample["timeMs"] > MAX_AGE_MS
            ):
                continue
            stamp = iso(sample["timeMs"])
            usage = {}
            if "usageNanoCores" in sample:
                usage["cpu"] = {
                    "time": stamp,
                    "usageNanoCores": sample["usageNanoCores"],
                }
            memory = {
                k: sample[k] for k in ("usageBytes", "workingSetBytes") if k in sample
            }
            if memory:
                usage["memory"] = {"time": stamp, **memory}
            # The provider currently accepts one app container per Pod.
            container = {
                "name": ref["container"],
                "startTime": iso(ref["processStartMs"]),
                **usage,
            }
            summary["pods"].append(
                {
                    "podRef": ref["podRef"],
                    "startTime": ref["startTime"],
                    "containers": [container],
                    **usage,
                }
            )
            complete += "cpu" in usage and "workingSetBytes" in memory
        expected = len(inventory) if inventory is not None else None
        frame.update(
            status="ok" if complete == expected else "partial",
            podSource=raw["source"],
            runningPods=expected,
            completePods=complete,
            summary=summary,
        )
        return frame


class MetricsHandler(BaseHTTPRequestHandler):
    timeout = 5

    def log_message(self, *_args):
        pass

    def do_GET(self):
        path = self.path.partition("?")[0]
        subscribed = False
        try:
            if path not in ("/stats/summary", "/stats/stream"):
                self.send_error(404)
                return
            stream = path == "/stats/stream"
            if stream:
                subscribed = self.server.subscribers.acquire(blocking=False)
                if not subscribed:
                    self.send_error(503, "stream capacity reached")
                    return
            frame = self.server.feed.frame()
            if frame is None:
                self.send_error(503)
                return
            self.send_response(200 if stream or frame["summary"] else 503)
            self.send_header(
                "Content-Type", "application/x-ndjson" if stream else "application/json"
            )
            self.send_header("Cache-Control", "no-store")
            self.send_header("X-Paprika-Metrics-State", frame["status"])
            self.end_headers()
            if not stream:
                self.wfile.write(
                    json.dumps(frame["summary"] or {"status": "unavailable"}).encode()
                )
                return
            while frame is not None:
                self.wfile.write(
                    json.dumps(frame, separators=(",", ":")).encode() + b"\n"
                )
                self.wfile.flush()
                frame = self.server.feed.frame(after=frame["sequence"])
        except OSError:
            pass  # A slow or disconnected subscriber does not block the collector.
        finally:
            if subscribed:
                self.server.subscribers.release()


def serve(feed, port):
    http = ThreadingHTTPServer(("127.0.0.1", port), MetricsHandler)
    http.feed = feed
    http.subscribers = threading.BoundedSemaphore(16)
    threading.Thread(target=http.serve_forever, daemon=True).start()
    return http
