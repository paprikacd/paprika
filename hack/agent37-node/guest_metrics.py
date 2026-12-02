"""Read Linux node counters and one batch of Micropod samples inside the provider VM."""

import http.client
import json
import math
import os
import re
import socket
import sys
import time
from pathlib import Path

SOCKET = "/var/lib/micropod/docker.sock"
CONTAINERS = "/micropod/stats/containers?state=running&labels=none"
MAX_RESPONSE = 1024 * 1024
MAX_AGE_MS = 20_000


def node_counters(proc):
    with (proc / "stat").open() as stream:
        fields = next(stream).split()
        if fields[0] != "cpu":
            raise ValueError("missing aggregate CPU counters")
        # guest/guest_nice already contribute to user/nice. Exclude idle, iowait and steal.
        ticks = sum(int(fields[i]) for i in (1, 2, 3, 6, 7))
        boot = int(
            next(line for line in stream if line.startswith("btime ")).split()[1]
        )
    mem = {}
    for line in (proc / "meminfo").read_text().splitlines():
        key, _, value = line.partition(":")
        if key in ("MemTotal", "MemFree", "MemAvailable"):
            count, unit = value.split()
            if unit != "kB":
                raise ValueError("unexpected memory unit")
            mem[key] = int(count) * 1024
    return {
        "timeMs": time.time_ns() // 1_000_000,
        "bootMs": boot * 1000,
        "cpuNs": ticks * 1_000_000_000 // os.sysconf("SC_CLK_TCK"),
        "memory": {
            "usageBytes": mem["MemTotal"] - mem["MemFree"],
            "availableBytes": mem["MemAvailable"],
        },
    }


class EngineConnection(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(SOCKET)


def read_engine():
    conn = EngineConnection("localhost", timeout=2)
    try:
        conn.request("GET", CONTAINERS, headers={"Connection": "close"})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError("stats endpoint unavailable")
        body = response.read(MAX_RESPONSE + 1)
        if len(body) > MAX_RESPONSE:
            raise ValueError("stats response too large")
        return json.loads(body)
    finally:
        conn.close()


def collect(container_ids, proc=Path("/proc")):
    if len(container_ids) > 12 or any(
        not re.fullmatch("[0-9a-f]{64}", cid) for cid in container_ids
    ):
        raise ValueError("invalid container inventory")
    node = node_counters(proc)
    result = {
        "hostname": socket.gethostname(),
        "node": node,
        "source": "idle",
        "containers": {},
    }
    if not container_ids:
        return result
    try:
        data = read_engine()
        if data["schema"] != "micropod.stats.v1" or not isinstance(
            data["containers"], list
        ):
            raise ValueError("unsupported sampler")
        samples = {}
        for row in data["containers"]:
            if not isinstance(row, dict):
                continue
            cid = row.get("id")
            if (
                cid not in container_ids
                or row.get("state") != "running"
                or not isinstance(row.get("latest"), dict)
            ):
                continue
            latest = row["latest"]
            stamp = latest.get("t_unix_ms")
            start = row.get("started_unix_ms")
            # A retained sample may belong to the previous process under the same ID.
            if (
                type(stamp) is not int
                or type(start) is not int
                or not 0 < start <= stamp
                or not 0 <= time.time_ns() // 1_000_000 - stamp <= MAX_AGE_MS
            ):
                continue
            sample = {"timeMs": stamp, "startMs": start}
            for src, dst, scale in (
                ("cpu_cores", "usageNanoCores", 1_000_000_000),
                ("mem_bytes", "usageBytes", 1),
                ("mem_working_set_bytes", "workingSetBytes", 1),
            ):
                value = latest.get(src)
                if type(value) in (int, float) and math.isfinite(value) and value >= 0:
                    sample[dst] = round(value * scale)
            if len(sample) > 2:
                samples[cid] = sample
        result.update(source="micropod", containers=samples)
    except (OSError, http.client.HTTPException, ValueError, TypeError, KeyError):
        result["source"] = "unavailable"
    return result


if __name__ == "__main__":
    print(json.dumps(collect(json.load(sys.stdin)), allow_nan=False))
