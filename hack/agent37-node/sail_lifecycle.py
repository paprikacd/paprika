#!/usr/bin/env python3
"""Exercise a Deployment on one disposable Sail worker and verify its termination."""

import argparse
import json
import os
import re
import shutil
import signal
import subprocess
import time
import uuid
from contextlib import nullcontext
from pathlib import Path
from urllib.parse import urlencode

import worker_telemetry
from sail_provider import Sail, SailHTTPError, box_path

SERVER = Path(__file__).with_name("server.sh")
BOOTSTRAP = """set -eu
test "$(id -u)" = 0
if ! command -v docker >/dev/null || ! command -v python3 >/dev/null; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    apt-get install -y -qq docker.io python3
fi
systemctl start docker
docker info >/dev/null
"""


def save(path, journal):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(journal, indent=2) + "\n")
    tmp.replace(path)


def assert_owner(info, journal):
    marker = journal["external_id"]
    if (
        not re.fullmatch(r"paprika-[0-9a-f]{32}", marker)
        or info.get("external_id") != marker
        or info.get("name") != marker
        or info.get("app_id") != journal["app_id"]
    ):
        raise RuntimeError("Sailbox ownership mismatch")
    instance = info["sailbox_id"]
    box_path(instance)
    if journal.get("instance") and journal["instance"] != instance:
        raise RuntimeError("Sailbox ID changed")
    return instance


def cleanup(api, path, journal, timeout=100):
    if journal.get("terminated") or journal.get("create_rejected"):
        return
    end = time.monotonic() + timeout
    marker = journal["external_id"]
    query = urlencode({"app": journal["app_id"], "external_id": marker})
    while True:
        try:
            if not journal.get("instance"):
                # Create may have committed before the response reached Paprika.
                found = api.request("GET", "/sailboxes?" + query)
                if found.get("has_more") or len(found["data"]) > 1:
                    raise RuntimeError("Ambiguous Sailbox inventory")
                if found["data"]:
                    journal["instance"] = assert_owner(found["data"][0], journal)
                    save(path, journal)
            if journal.get("instance"):
                route = box_path(journal["instance"])
                info = api.request("GET", route)
                assert_owner(info, journal)
                if info["state"] == "terminated":
                    journal["terminated"] = True
                    save(path, journal)
                    return
                if info["state"] != "terminating":
                    api.request(
                        "POST",
                        route + "/terminate",
                        idempotency_key=marker + "-terminate",
                    )
        except SailHTTPError as error:
            if (
                error.status not in (404, 408, 409, 429)
                and not 500 <= error.status < 600
            ):
                raise
        except OSError:
            pass
        if time.monotonic() >= end:
            raise RuntimeError(
                f"Sailbox termination unconfirmed. Retry cleanup using {path.parent}"
            )
        time.sleep(2)


def preflight():
    for program in ("go", "kind", "docker", "kubectl", "curl", "python3"):
        if not shutil.which(program):
            raise RuntimeError(f"Missing local dependency: {program}")
    subprocess.run(
        ["docker", "info"], stdout=subprocess.DEVNULL, check=True, timeout=20
    )


def run_server(env):
    with subprocess.Popen(["bash", str(SERVER), "verify"], env=env) as process:
        try:
            if process.wait(timeout=1300):
                raise RuntimeError("Paprika Deployment verification failed")
        finally:
            if process.poll() is None:
                # Let server.sh drain the worker and delete its management cluster.
                process.terminate()
                try:
                    process.wait(timeout=210)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
                    raise RuntimeError(
                        "Management cluster cleanup unconfirmed"
                    ) from None


def verify(api, directory, app):
    telemetry = worker_telemetry.configure(
        "paprika-provisioner", "sail", "paprika-sail", "paprika-lifecycle"
    )
    try:
        with telemetry.operation("provider.lifecycle") if telemetry else nullcontext():
            return verify_worker(api, directory, app, telemetry)
    finally:
        if telemetry:
            telemetry.close()


def verify_worker(api, directory, app, telemetry):
    if not re.fullmatch(r"app_[A-Za-z0-9-]{1,96}", app):
        raise ValueError("Pass the ID of an existing Sail app")
    preflight()
    api.request("GET", "/whoami")
    directory.mkdir(mode=0o700, parents=True, exist_ok=False)
    marker = "paprika-" + uuid.uuid4().hex
    journal = {"app_id": app, "external_id": marker, "terminated": False}
    path = directory / "sailbox.json"
    if telemetry:
        journal["traceparent"] = telemetry.headers().get("traceparent")
    save(path, journal)
    payload = {
        "app_id": app,
        "name": marker,
        "external_id": marker,
        "image": {"base": "BASE_IMAGE_DEBIAN"},
        "vcpu_count": 2,
        "memory_limit_gib": 16,
        "disk_limit_gib": 8,
        "max_lifetime_seconds": 1800,
    }
    try:
        try:
            with telemetry.operation("provider.create") if telemetry else nullcontext():
                reply = api.request(
                    "POST", "/sailboxes", payload, timeout=240, idempotency_key=marker
                )
        except SailHTTPError as error:
            if error.status in (400, 401, 402, 403, 404, 413, 422):
                journal["create_rejected"] = error.status
                save(path, journal)
            raise
        instance = reply["sailbox_id"]
        box_path(instance)
        journal["instance"] = instance
        save(path, journal)
        item = api.request("GET", box_path(instance))
        assert_owner(item, journal)
        if item["state"] != "running":
            raise RuntimeError("Sailbox failed to start")
        api.node_hostname(instance)
        with telemetry.operation("provider.bootstrap") if telemetry else nullcontext():
            api.execute(instance, BOOTSTRAP, timeout=300)
        env = dict(
            os.environ,
            PAPRIKA_NODE_PROVIDER="sail",
            PAPRIKA_NODE_INSTANCE=instance,
            PAPRIKA_NODE_RUNTIME="docker",
            PAPRIKA_NODE_EVIDENCE=str(directory),
        )
        if telemetry:
            env.update(
                PAPRIKA_NODE_TRACEPARENT=telemetry.headers().get("traceparent", "")
            )
        run_server(env)
        receipt = json.loads((directory / "deployment-receipt.json").read_text())
        if (
            receipt["worker"]["instanceID"] != instance
            or receipt["worker"]["provider"] != "sail"
            or receipt["worker"]["node"] != "paprika-sail"
            or not receipt["cleanup"]["workerContainersAbsent"]
            or not receipt["cleanup"]["kindClusterAbsent"]
        ):
            raise RuntimeError(
                "Deployment receipt does not match the Sail worker or its drain"
            )
    finally:
        with telemetry.operation("provider.terminate") if telemetry else nullcontext():
            cleanup(api, path, journal)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    create = modes.add_parser(
        "verify", help="create, verify and terminate a billable test Sailbox"
    )
    create.add_argument("--app-id", required=True)
    create.add_argument(
        "--evidence", type=Path, required=True, help="new private output directory"
    )
    modes.add_parser("cleanup", help="recover an interrupted run").add_argument(
        "--evidence", type=Path, required=True
    )
    args = parser.parse_args()
    api = Sail(os.environ.get("SAIL_API_KEY"))
    path = args.evidence.resolve()
    signal.signal(signal.SIGTERM, interrupt)
    if args.mode == "verify":
        verify(api, path, args.app_id)
    else:
        journal = path / "sailbox.json"
        cleanup(api, journal, json.loads(journal.read_text()))


def interrupt(_signal, _frame):
    raise KeyboardInterrupt


if __name__ == "__main__":
    main()
