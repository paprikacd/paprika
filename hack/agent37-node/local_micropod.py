"""Use a local Micropod engine for the disposable compute console demo."""

import base64
import os
import re
import socket
import subprocess
import sys
from pathlib import Path

import guest_metrics


class LocalMicropod:
    name = "micropod-local"

    def __init__(self, state):
        self.state = state
        engine = Path(os.environ.get(
            "PAPRIKA_MICROPOD_SOCKET",
            Path.home() / ".micropod/hvf/run/docker.sock",
        ))
        if not engine.is_socket():
            raise ValueError("PAPRIKA_MICROPOD_SOCKET must identify a local Micropod socket")
        guest_metrics.SOCKET = str(engine)
        self.env = {**os.environ, "DOCKER_HOST": f"unix://{engine}"}
        self.env.pop("DOCKER_CONTEXT", None)

    def node_hostname(self, _instance):
        engine = self.run("docker", "version", "--format", "{{.Server.Platform.Name}}")
        if engine.strip() != "Micropod":
            raise RuntimeError("the local engine did not identify itself as Micropod")
        return socket.gethostname()

    def run(self, *args, data=None, timeout=15):
        try:
            return subprocess.check_output(
                args, env=self.env, cwd=Path(__file__).resolve().parent,
                text=True, input=data, stderr=subprocess.STDOUT,
                timeout=timeout,
            )
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as err:
            raise OSError("local Micropod operation failed") from err

    def execute(self, _instance, command, *, timeout=180):
        if command.startswith("umask "):
            # The local runner reads the worker directly from this checkout.
            return ""
        logs = re.search(r"^bash -o pipefail -c 'docker logs --tail 100 ([a-f0-9]{64}) 2>&1 \| tail -c 65536'$", command)
        if logs:
            return self.run(
                "bash", "-o", "pipefail", "-c",
                f"docker logs --tail 100 {logs[1]} 2>&1 | tail -c 65536",
                timeout=timeout,
            )
        payload = re.fullmatch(
            r"echo ([A-Za-z0-9+/=]+) \| base64 -d \| python3 /var/lib/paprika-docker-worker/worker-[a-f0-9-]{36}\.py",
            command,
        )
        if not payload:
            raise ValueError("unexpected local Micropod command")
        script = "import json,sys,worker; print(json.dumps(worker.reconcile(json.load(sys.stdin),sys.argv[1])))"
        return self.run(sys.executable, "-B", "-c", script, str(self.state),
                        data=base64.b64decode(payload[1], validate=True).decode(), timeout=timeout)

    def read_metrics(self, container_ids):
        machine = guest_metrics.read_engine("/micropod/stats/machine")["machine"]
        latest = machine["latest"]
        node = {
            "timeMs": latest["t_unix_ms"],
            "memory": {"usageBytes": latest["mem_used_bytes"], "availableBytes": latest["mem_available_bytes"]},
            "capacity": {"cpuCores": machine["cpus"], "memoryBytes": machine["memory_bytes"]},
        }
        if latest.get("cpu_cores") is not None:
            node["nanoCores"] = round(latest["cpu_cores"] * 1_000_000_000)
        try:
            disk = guest_metrics.read_engine("/micropod/storage")
            node["disk"] = {"capacityBytes": disk["total_bytes"], "availableBytes": disk["available_bytes"]}
        except (OSError, ValueError, KeyError):
            pass
        return {
            "hostname": socket.gethostname(), "node": node, "source": "micropod",
            "containers": guest_metrics.micropod_samples(guest_metrics.read_engine(), container_ids),
        }
