"""Read Linux node counters and one batch of Micropod samples inside the provider VM."""

import datetime
import http.client
import json
import math
import os
import re
import socket
import subprocess
import sys
import time
from pathlib import Path

SOCKET = "/var/lib/micropod/docker.sock"
CONTAINERS = "/micropod/stats/containers?state=running&labels=none"
MAX_RESPONSE = 1024 * 1024
MAX_AGE_MS = 20_000
MAX_PODS = 12
MICROPOD_UNIT_PROCESSES = Path("/sys/fs/cgroup/system.slice/paprika-micropod.service/cgroup.procs")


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
    sample = {
        "timeMs": time.time_ns() // 1_000_000,
        "bootMs": boot * 1000,
        "cpuNs": ticks * 1_000_000_000 // os.sysconf("SC_CLK_TCK"),
        "capacity": {
            "cpuCores": os.sysconf("SC_NPROCESSORS_ONLN"),
            "memoryBytes": mem["MemTotal"],
        },
        "memory": {
            "usageBytes": mem["MemTotal"] - mem["MemFree"],
            "availableBytes": mem["MemAvailable"],
        },
    }
    return sample


def micropod_footprint(proc, processes=MICROPOD_UNIT_PROCESSES):
    # Count only the runner and its private containerd. Container tasks,
    # shims, Boat services and transient reconciliation are measured separately.
    runner = b"/opt/paprika-micropod/runner"
    config = b"/opt/paprika-micropod/containerd.toml"
    samples = {}
    try:
        pids = processes.read_text().split()
    except OSError:
        return None
    for pid in pids:
        if not pid.isdecimal():
            continue
        try:
            entry = proc / pid
            args = (entry / "cmdline").read_bytes().rstrip(b"\0").split(b"\0")
            if args == [runner, b"engine"]:
                name = "runner"
            elif len(args) == 3 and args[0].rsplit(b"/", 1)[-1] == b"containerd" and args[1:] == [b"--config", config]:
                name = "containerd"
            else:
                continue
            if name in samples:
                return None
            fields = (entry / "stat").read_text().rsplit(") ", 1)[1].split()
            ticks = int(fields[11]) + int(fields[12])
            samples[name] = (pid, int(fields[19]), ticks, int(fields[21]))
        except (OSError, IndexError, ValueError):
            continue
    if len(samples) != 2:
        return None
    ordered = sorted(samples.values())
    return {
        "generation": ":".join(f"{pid}/{started}" for pid, started, _, _ in ordered),
        "cpuNs": sum(sample[2] for sample in ordered) * 1_000_000_000 // os.sysconf("SC_CLK_TCK"),
        "rssBytes": sum(sample[3] for sample in ordered) * os.sysconf("SC_PAGE_SIZE"),
    }


class EngineConnection(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(SOCKET)


def read_engine(path=CONTAINERS):
    conn = EngineConnection("localhost", timeout=2)
    try:
        conn.request("GET", path, headers={"Connection": "close"})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError("stats endpoint unavailable")
        body = response.read(MAX_RESPONSE + 1)
        if len(body) > MAX_RESPONSE:
            raise ValueError("stats response too large")
        return json.loads(body)
    finally:
        conn.close()


def container_cgroup(proc, root, pid, cid):
    group = next(
        line[3:]
        for line in (proc / pid / "cgroup").read_text().splitlines()
        if line.startswith("0::/")
    )
    path = (root / group.lstrip("/")).resolve()
    if path == root or not path.is_relative_to(root) or cid not in path.name:
        raise ValueError("unexpected container cgroup")
    return path


def docker_samples(ids, proc, root=Path("/sys/fs/cgroup")):
    root = root.resolve()
    # Inspect exactly the assigned IDs. A vanished container cannot invalidate its peers.
    rows = subprocess.run(
        [
            "docker",
            "inspect",
            "--format",
            "{{.Id}} {{.State.Pid}} {{.State.StartedAt}}",
            *ids,
        ],
        capture_output=True,
        text=True,
        timeout=3,
        check=False,
    ).stdout.splitlines()
    samples = {}
    for row in rows:
        try:
            cid, pid, started = row.split()
            if cid not in ids or not pid.isdigit() or int(pid) < 1:
                continue

            directory = container_cgroup(proc, root, pid, cid)
            cpu = dict(
                line.split()
                for line in (directory / "cpu.stat").read_text().splitlines()
            )
            memory = dict(
                line.split()
                for line in (directory / "memory.stat").read_text().splitlines()
            )
            used = int((directory / "memory.current").read_text())
            start = datetime.datetime.fromisoformat(started)
            if container_cgroup(proc, root, pid, cid) == directory:
                samples[cid] = {
                    "timeMs": time.time_ns() // 1_000_000,
                    "startMs": int(start.timestamp()) * 1000
                    + start.microsecond // 1000,
                    "cpuNs": int(cpu["usage_usec"]) * 1000,
                    "usageBytes": used,
                    "workingSetBytes": max(0, used - int(memory["inactive_file"])),
                }
        except (OSError, StopIteration, ValueError, KeyError):
            continue
    return samples


def micropod_samples(data, container_ids):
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
    return samples


def collect(container_ids, proc=Path("/proc"), runtime="micropod"):
    if len(container_ids) > MAX_PODS or any(
        not re.fullmatch("[0-9a-f]{64}", cid) for cid in container_ids
    ):
        raise ValueError("invalid container inventory")
    node = node_counters(proc)
    # Sample the filesystem that backs the runtime's volumes and scratch.
    root = Path("/var/lib/micropod" if runtime == "micropod" else "/var/lib/docker")
    try:
        disk = os.statvfs(root if root.is_dir() else "/")
        node["disk"] = {"capacityBytes": disk.f_blocks * disk.f_frsize,
                        "availableBytes": disk.f_bavail * disk.f_frsize}
    except OSError:
        pass
    result = {
        "hostname": socket.gethostname(),
        "node": node,
        "source": "idle",
        "containers": {},
    }
    if runtime == "micropod" and (footprint := micropod_footprint(proc)) is not None:
        result["micropod"] = footprint
    if not container_ids:
        return result
    try:
        if runtime == "docker":
            result.update(
                source="docker-cgroup-v2",
                containers=docker_samples(container_ids, proc),
            )
            return result
        samples = micropod_samples(read_engine(), container_ids)
        result.update(source="micropod", containers=samples)
    except (
        OSError,
        subprocess.TimeoutExpired,
        http.client.HTTPException,
        ValueError,
        TypeError,
        KeyError,
    ):
        result["source"] = "unavailable"
    return result


if __name__ == "__main__":
    print(
        json.dumps(
            collect(
                json.load(sys.stdin),
                runtime=sys.argv[1] if len(sys.argv) > 1 else "micropod",
            ),
            allow_nan=False,
        )
    )
