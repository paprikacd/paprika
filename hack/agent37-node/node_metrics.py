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
        self.log_containers = {}
        self.raw = None
        self.vm_status = None
        self.sequence = 0
        self.closed = False

    def bind(self, objects, observations):
        inventory = {}
        log_containers = {}
        for uid, obs in observations.items():
            if obs["id"] and "waiting" not in obs["state"]:
                log_containers[uid] = obs["id"]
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
            self.log_containers = log_containers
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
                if (
                    "nanoCores" not in node
                    and "cpuNs" in node and "cpuNs" in before
                    and node.get("bootMs") == before.get("bootMs")
                    and 0 < elapsed <= MAX_AGE_MS
                ):
                    delta = node["cpuNs"] - before["cpuNs"]
                    if delta >= 0:
                        node["nanoCores"] = delta * 1000 // elapsed
                agent, previous = raw.get("micropod"), self.raw.get("micropod")
                if (
                    agent and previous and agent["generation"] == previous["generation"]
                    and node.get("bootMs") == before.get("bootMs")
                    and 0 < elapsed <= MAX_AGE_MS
                ):
                    delta = agent["cpuNs"] - previous["cpuNs"]
                    if delta >= 0:
                        agent["nanoCores"] = delta * 1000 // elapsed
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
                        and node.get("bootMs") == before.get("bootMs")
                    ):
                        sample["usageNanoCores"] = delta * 1000 // elapsed
            self.raw = raw
            self.sequence += 1
            self.changed.notify_all()

    def sample(self, read, stopped, read_vm=None):
        next_vm_read = 0
        while not stopped.is_set():
            with self.changed:
                if self.closed:
                    return
                ids = list(self.inventory or ())
            if read_vm and time.monotonic() >= next_vm_read:
                next_vm_read = time.monotonic() + 30
                try:
                    observation = read_vm()
                    with self.changed:
                        self.vm_status = {"observedAt": iso(time.time_ns() // 1_000_000), **observation}
                        self.sequence += 1
                        self.changed.notify_all()
                except (OSError, http.client.HTTPException, RuntimeError, ValueError, KeyError, TypeError):
                    pass  # Keep an independently timestamped provider observation.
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
                # Keep the last observation and its original timestamp. The
                # freshness check expires it even if the provider stays down.
                print(f"Node metrics sample failed ({type(err).__name__})", flush=True)
            stopped.wait(INTERVAL)

    def close(self):
        with self.changed:
            self.closed = True
            self.changed.notify_all()

    def container_for(self, uid):
        with self.changed:
            if not self.closed:
                return self.log_containers.get(uid)

    def frame(self, after=None):
        with self.changed:
            if after is not None:
                self.changed.wait_for(
                    lambda: self.closed or self.sequence != after, timeout=INTERVAL
                )
            if self.closed:
                return None
            raw, inventory, seq, vm_status = self.raw, self.inventory, self.sequence, self.vm_status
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
        if vm_status:
            frame["providerVM"] = vm_status
        if (
            raw is None
            or not -CLOCK_SKEW_MS <= now - raw["node"]["timeMs"] <= MAX_AGE_MS
        ):
            return frame
        node = raw["node"]
        if "capacity" in node:
            frame["nodeCapacity"] = node["capacity"]
        stamp = iso(node["timeMs"])
        cpu = {"time": stamp}
        if "cpuNs" in node:
            cpu["usageCoreNanoSeconds"] = node["cpuNs"]
        if "nanoCores" in node:
            cpu["usageNanoCores"] = node["nanoCores"]
        summary = {
            "node": {
                "nodeName": self.node,
                "cpu": cpu,
                "memory": {"time": stamp, **node["memory"]},
            },
            "pods": [],
        }
        if "bootMs" in node:
            summary["node"]["startTime"] = iso(node["bootMs"])
        if "capacity" in node:
            summary["node"]["capacity"] = node["capacity"]
        if "disk" in node:
            summary["node"]["disk"] = node["disk"]
        if agent := raw.get("micropod"):
            summary["agent"] = {"memory": {"time": stamp, "usageBytes": agent["rssBytes"]}}
            if "nanoCores" in agent:
                summary["agent"]["cpu"] = {"time": stamp, "usageNanoCores": agent["nanoCores"]}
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
            if path.startswith("/logs/") and self.server.read_logs:
                self.send_logs(path.removeprefix("/logs/"))
                return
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
                summary = frame["summary"] or {"status": "unavailable"}
                if provider_vm := frame.get("providerVM"):
                    summary = {**summary, "providerVM": provider_vm}
                    if not frame["summary"]:
                        summary["node"] = {"nodeName": frame["node"]}
                self.wfile.write(json.dumps(summary).encode())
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

    def send_logs(self, uid):
        if not self.server.log_reads.acquire(blocking=False):
            self.send_error(503)
            return
        try:
            feed = self.server.feed
            found = feed.container_for(uid)
            if not found:
                self.send_error(404)
                return
            text = self.server.read_logs(found)
            if feed.container_for(uid) != found:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(text.encode("utf-8")[-65536:])
        except (OSError, RuntimeError, ValueError):
            self.send_error(503)
        finally:
            self.server.log_reads.release()

def serve(feed, port, *, read_logs=None):
    http = ThreadingHTTPServer(("127.0.0.1", port), MetricsHandler)
    http.feed = feed
    http.subscribers = threading.BoundedSemaphore(16)
    http.read_logs = read_logs
    http.log_reads = threading.BoundedSemaphore(4)
    threading.Thread(target=http.serve_forever, daemon=True).start()
    return http
