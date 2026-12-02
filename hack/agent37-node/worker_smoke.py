"""Run on one Docker-only worker to verify real containers, replay and cleanup."""

import shutil
import uuid
from pathlib import Path

import worker


def check(value, message):
    if not value:
        raise RuntimeError(message)


def main():
    pool = str(uuid.uuid4())
    first, second, replaced = (str(uuid.uuid4()) for _ in range(3))
    revision = 0

    def pod(version):
        return {
            "image": worker.SAMPLE_IMAGE,
            "command": ["sh", "-ec"],
            "args": [
                'echo "$VERSION" > /tmp/index.html; exec httpd -f -p 8080 -h /tmp'
            ],
            "env": {"VERSION": version},
            "probe": 8080,
        }

    def step(operation, pods):
        nonlocal revision
        revision += 1
        snapshot = {"pool": pool, "sequence": revision, "pods": pods}
        state = worker.reconcile(snapshot)
        # Also cover an identical retry after loss of a provider exec response.
        replay = worker.reconcile(snapshot)
        for uid, obs in replay["pods"].items():
            check(obs["id"] == state["pods"][uid]["id"], "container changed on replay")
            content = worker.docker(
                "exec", obs["id"], "wget", "-qO-", "http://127.0.0.1:8080/"
            )
            check(
                obs["ready"] and content == pods[uid]["env"]["VERSION"],
                "HTTP check failed",
            )
        print(
            operation,
            [
                (v["id"][:12], pods[k]["env"]["VERSION"])
                for k, v in replay["pods"].items()
            ],
            flush=True,
        )
        return replay

    print(
        "Worker",
        worker.os.uname().nodename,
        worker.docker("version", "--format", "{{.Server.Version}}"),
        flush=True,
    )
    for exe in ("kube-apiserver", "kubelet", "k3s", "kind"):
        check(not shutil.which(exe), exe + " is installed on the worker")
    check(
        not any(
            "kube-apiserver" in p.read_bytes().decode(errors="replace").split("\0")[0]
            for p in Path("/proc").glob("[0-9]*/cmdline")
            if p.exists()
        ),
        "Kubernetes API server on worker",
    )
    try:
        one = step("create", {first: pod("v1")})
        two = step("scale", {first: pod("v1"), second: pod("v1")})
        check(
            one["pods"][first]["id"] == two["pods"][first]["id"],
            "scale replaced healthy replica",
        )
        step("update", {replaced: pod("v2")})
        step("rollback", {first: pod("v1"), second: pod("v1")})
    finally:
        step("delete", {})
        check(
            not worker.docker(
                "ps", "-aq", "--filter", "label=" + worker.LABEL + "=" + pool
            ),
            "container leak",
        )
    print("DOCKER_WORKER_PASS", pool, flush=True)


if __name__ == "__main__":
    main()
