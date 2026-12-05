#!/usr/bin/env python3
"""Run Paprika on this host and verify deployments on one disposable Agent37 Docker worker."""

import argparse
import base64
import importlib.util
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
import uuid
from contextlib import nullcontext
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener


CONTROL = "https://api.agent37.com/v1/instances"
DATA = "https://sandbox.agent37.app/v1/instances"


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class ProviderError(Exception):
    def __init__(self, status):
        super().__init__(f"Agent37 returned HTTP {status}")
        self.status = status


class Agent37:
    name = "agent37"

    def node_hostname(self, instance):
        if not re.fullmatch("[a-z0-9][a-z0-9-]{0,62}", instance):
            raise ValueError("invalid Agent37 instance id")
        info = self.request("GET", "/" + instance)
        if info.get("id") != instance or info.get("status") != "running":
            raise RuntimeError("Agent37 worker is unavailable")
        return instance

    def vm_status(self, instance):
        if not re.fullmatch("[a-z0-9][a-z0-9-]{0,62}", instance):
            raise ValueError("invalid Agent37 instance id")
        try:
            info = self.request("GET", "/" + instance, timeout=3)
        except ProviderError as err:
            if err.status == 404:
                return {"state": "not-found"}
            raise OSError("Agent37 VM status unavailable") from None
        if not isinstance(info, dict) or info.get("id") != instance:
            raise ValueError("invalid Agent37 VM status identity")
        state = info.get("status")
        return {"state": state} if isinstance(state, str) else {}

    def __init__(self, key):
        self.key = key
        self.http = build_opener(NoRedirect())

    def request(self, method, path="", payload=None, *, guest=False, timeout=180):
        headers = {"Content-Type": "application/json"}
        if guest:
            headers["X-Agent37-Key"] = self.key
        else:
            headers["Authorization"] = "Bearer " + self.key
        body = None if payload is None else json.dumps(payload).encode()
        req = Request((DATA if guest else CONTROL) + path, body, headers, method=method)
        try:
            with self.http.open(req, timeout=timeout) as response:
                return json.load(response)
        except HTTPError as error:
            raise ProviderError(error.code) from None

    def execute(self, instance_id, command, *, timeout=180):
        reply = self.request("POST", "/" + instance_id + "/exec", {"user": "root", "command": command}, guest=True, timeout=timeout)
        if reply.get("exit_code") != 0 or reply.get("truncated") is not False:
            raise RuntimeError(f"Guest exec failed or truncated its result (exit={reply.get('exit_code')})")
        return reply["stdout"]

    def inventory(self):
        return self.request("GET")["data"]


def owned_id(item, name, marker):
    instance_id = item.get("id", "")
    if (item.get("name") == name and (item.get("metadata") or {}).get("paprika_test") == marker
            and re.fullmatch("[a-z0-9][a-z0-9-]{0,63}", instance_id)):
        return instance_id
    return None


def remove_owned(api, instance_id, name, marker):
    path = "/" + instance_id
    deadline = time.monotonic() + 90
    acknowledged = False
    while time.monotonic() < deadline:
        try:
            try:
                item = api.request("GET", path)
            except ProviderError as error:
                if error.status != 404:
                    raise
                item = None
            if item is None or (item.get("id") == instance_id and item.get("status") == "deleted"):
                if all(i.get("id") != instance_id for i in api.inventory()):
                    return
            elif owned_id(item, name, marker) != instance_id:
                raise RuntimeError("Instance ownership changed during cleanup")
            elif not acknowledged and item.get("status") != "deleting":
                ack = api.request("DELETE", path)
                if ack.get("id") != instance_id or ack.get("deleted") is not True:
                    raise RuntimeError("Agent37 did not acknowledge deletion of the owned VM")
                acknowledged = True
                continue
        except ProviderError as error:
            if error.status not in (404, 408, 429) and not 500 <= error.status < 600:
                raise
        except (URLError, TimeoutError):
            # The provider may have committed the DELETE. Re-read the instance before retrying.
            pass
        time.sleep(2)
    raise RuntimeError(f"Deletion of {instance_id} is unverified")


def run_guest(api, instance_id, commit, dest):
    # commit is a validated full SHA. The guest has neither the workspace
    # key nor a GitHub credential. Localhost serves the console and MCP.
    script = (
        "set -eu; umask 077; cd \"$HOME\"; mkdir paprika-test; cd paprika-test; "
        "nohup bash -c 'trap \"echo \\$? > finished\" EXIT; set -e; "
        f"git init -q src; git -C src fetch -q --depth=1 https://github.com/paprikacd/paprika.git {commit}; "
        f"git -C src checkout -q --detach FETCH_HEAD; test \"$(git -C src rev-parse HEAD)\" = {commit}; "
        "export PAPRIKA_SCREENSHOTS=\"$PWD/evidence\"; timeout 70m bash src/hack/agent37-vm-e2e.sh"
        "' </dev/null > run.log 2>&1 &"
    )
    api.execute(instance_id, script)
    deadline = time.monotonic() + 75 * 60
    while time.monotonic() < deadline:
        state = api.execute(instance_id, 'cd "$HOME/paprika-test"; if test -f finished; then cat finished; else echo running; fi').strip()
        if state == "0":
            break
        if state != "running":
            diagnostic = api.execute(instance_id, 'tail -c 4500 "$HOME/paprika-test/run.log"')
            raise RuntimeError("Hosted test failed:\n" + diagnostic)
        time.sleep(12)
    else:
        raise TimeoutError("Timed out waiting for the hosted test")
    root = '"$HOME/paprika-test/evidence/'
    result = json.loads(api.execute(instance_id, "cat " + root + 'agent-receipt.json"'))
    if (result.get("host", {}).get("commit") != commit or result["host"].get("hostname") != instance_id
            or not result.get("cleanup", {}).get("kindClusterAbsent")
            or {run["surface"] for run in result["runs"]} != {"api", "mcp", "ui"}):
        raise RuntimeError("Guest receipt does not match the provider VM, checkout or expected surfaces")
    for file in ("workloads-1440.png", "workloads-390.png", "workloads-runs.png"):
        image = base64.b64decode(api.execute(instance_id, "base64 -w0 " + root + file + '"'), validate=True)
        if not image.startswith(b"\x89PNG\r\n\x1a\n"):
            raise RuntimeError(f"Invalid screenshot {file}")
        (dest / file).write_bytes(image)
    return result


def run_node(instance_id, commit, dest, traceparent=None):
    checkout = Path(__file__).resolve().parent.parent
    env = dict(os.environ, PAPRIKA_NODE_PROVIDER="agent37", PAPRIKA_NODE_INSTANCE=instance_id,
               PAPRIKA_AGENT37_INSTANCE=instance_id, PAPRIKA_NODE_EVIDENCE=str(dest.resolve()))
    # The provider owner verifies both backends after releasing the billable VM.
    env.pop("PAPRIKA_VERIFY_PROMETHEUS_URL", None)
    env.pop("PAPRIKA_VERIFY_TEMPO_URL", None)
    if traceparent:
        env["PAPRIKA_NODE_TRACEPARENT"] = traceparent
    with subprocess.Popen(["bash", "hack/agent37-node/server.sh", "verify"], env=env, cwd=checkout) as process:
        try:
            if process.wait(timeout=3600):
                raise RuntimeError(f"External Paprika server test failed; see {dest}")
        finally:
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=180)
    result = json.loads((dest / "deployment-receipt.json").read_text())
    if (result["worker"]["hostname"] != instance_id or result["worker"]["instanceID"] != instance_id
            or result["commit"] != commit or not result["cleanup"]["workerContainersAbsent"]
            or not result["cleanup"]["kindClusterAbsent"]):
        raise RuntimeError("Deployment receipt does not match the worker, server checkout or cleanup")
    return result


def acceptance(api, commit, dest, suite="node"):
    prometheus = os.environ.get("PAPRIKA_VERIFY_PROMETHEUS_URL")
    tempo = os.environ.get("PAPRIKA_VERIFY_TEMPO_URL")
    verify_backends = suite == "node" and bool(prometheus or tempo)
    if verify_backends and not (prometheus and tempo and os.environ.get("PAPRIKA_NODE_OTLP_ENDPOINT")):
        raise ValueError("Hosted telemetry verification requires the collector and both backend read URLs")
    telemetry = None
    if suite == "node" and os.environ.get("PAPRIKA_NODE_OTLP_ENDPOINT"):
        path = Path(__file__).parent / "agent37-node" / "worker_telemetry.py"
        spec = importlib.util.spec_from_file_location("worker_telemetry", path)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        telemetry = module.configure("paprika-provisioner", "agent37", "paprika-agent37", "paprika-lifecycle")
    try:
        with telemetry.operation("provider.lifecycle") if telemetry else nullcontext():
            verify_instance(api, commit, dest, suite, telemetry)
    finally:
        if telemetry:
            telemetry.close()
    if verify_backends:
        verifier = Path(__file__).parent / "agent37-node" / "verify_observability.py"
        report = subprocess.check_output([sys.executable, str(verifier), str(dest / "deployment-receipt.json")])
        pending = dest / "telemetry-receipt.tmp"
        pending.write_bytes(report)
        pending.replace(dest / "telemetry-receipt.json")


def verify_instance(api, commit, dest, suite, telemetry):
    marker = uuid.uuid4().hex
    name = "paprika-e2e-" + marker[:12]
    template = os.environ.get("PAPRIKA_AGENT37_TEMPLATE") if suite == "node" else None
    template = template or "agent37-ubuntu"
    journal = {"template": template, "suite": suite, "name": name, "ownershipMarker": marker, "commit": commit, "provider": "agent37", "vmDeleted": False}

    if telemetry:
        journal["traceparent"] = telemetry.headers().get("traceparent")

    def save():
        pending = dest / "receipt.tmp"
        pending.write_text(json.dumps(journal, indent=2) + "\n")
        pending.replace(dest / "receipt.json")

    save()
    instance_id = None
    may_have_created = True
    create_started = time.monotonic()
    try:
        try:
            with telemetry.operation("provider.create") if telemetry else nullcontext():
                item = api.request("POST", payload={"name": name, "type": "vm", "template": template,
                    "resources": {"cpu": 4, "memory": 16, "disk": 40 if suite == "node" else 56}, "auto_sleep": True,
                    "idle_timeout_seconds": 1800, "metadata": {"paprika_test": marker}})
        except ProviderError as error:
            if 400 <= error.status < 500 and error.status != 408:
                may_have_created = False
            raise
        instance_id = owned_id(item, name, marker)
        if not instance_id:
            raise RuntimeError("Create returned no verifiable ownership binding")
        journal["instanceID"] = instance_id
        save()
        print(f"Agent37 VM {instance_id} ({name})", flush=True)
        deadline = time.monotonic() + 180
        while True:
            inspected = api.request("GET", "/" + instance_id)
            if owned_id(inspected, name, marker) != instance_id:
                raise RuntimeError("The VM ownership changed during startup")
            if inspected.get("status") == "running":
                journal["vmCreateToRunningMs"] = (time.monotonic() - create_started) * 1000
                save()
                break
            if inspected.get("status") in ("failed", "deleted", "error") or time.monotonic() >= deadline:
                raise RuntimeError(f"The owned VM did not start: {inspected.get('status')}")
            time.sleep(3)
        if suite == "node":
            if template != "agent37-ubuntu" and (
                os.environ.get("PAPRIKA_NODE_RUNTIME")
                or os.environ.get("PAPRIKA_AGENT37_RUNTIME")
            ) == "micropod":
                with telemetry.operation("provider.bootstrap") if telemetry else nullcontext():
                    since = time.monotonic()
                    last_exec_error = ""
                    while True:
                        try:
                            reply = api.request(
                                "POST", "/" + instance_id + "/exec",
                                {"user": "root", "command": "test ! -f /run/paprika-worker-ready || echo ready"},
                                guest=True, timeout=10,
                            )
                            if (reply.get("exit_code") == 0 and reply.get("truncated") is False
                                    and reply.get("stdout", "").strip() == "ready"):
                                break
                            if reply.get("exit_code") != 0:
                                last_exec_error = str(reply.get("stderr", ""))[-1024:]
                        except ProviderError as error:
                            if error.status not in (404, 409, 425, 429, 502, 503, 504):
                                raise
                        info = api.request("GET", "/" + instance_id)
                        if owned_id(info, name, marker) != instance_id:
                            raise RuntimeError("VM ownership changed during worker startup")
                        if info.get("status") in ("failed", "deleted", "error", "stopped") or time.monotonic() - since >= 90:
                            details = {"status": info.get("status"), "reason": info.get("status_reason"),
                                       "execError": last_exec_error}
                            try:
                                details["logs"] = api.request("GET", "/" + instance_id + "/logs?tail=40", guest=True, timeout=10)
                            except (ProviderError, URLError, TimeoutError):
                                pass
                            (dest / "template-startup.json").write_text(
                                json.dumps(details, indent=2).replace(api.key, "[redacted]") + "\n"
                            )
                            raise TimeoutError("Micropod template did not become ready. See template-startup.json.")
                        time.sleep(0.5)
                    ready = time.monotonic()
                    journal["templateReadinessMs"] = (ready - since) * 1000
                    journal["vmCreateToReadyMs"] = (ready - create_started) * 1000
                    save()
            journal["workload"] = run_node(instance_id, commit, dest, journal["traceparent"]) if telemetry else run_node(instance_id, commit, dest)
        else:
            journal["workload"] = run_guest(api, instance_id, commit, dest)
        save()
    finally:
        if may_have_created and not instance_id:
            # A timed-out POST may have allocated a billable VM. Never issue a second create.
            for _ in range(6):
                matches = list(filter(None, (owned_id(i, name, marker) for i in api.inventory())))
                if matches:
                    if len(matches) != 1:
                        raise RuntimeError(f"Multiple VMs matched {name}, inspect the ownership marker in the receipt")
                    instance_id = matches[0]
                    journal["instanceID"] = instance_id
                    save()
                    break
                time.sleep(5)
            if not instance_id:
                print(f"Create outcome unconfirmed. Check {name} in Agent37.", file=sys.stderr)
        if instance_id:
            with telemetry.operation("provider.terminate") if telemetry else nullcontext():
                remove_owned(api, instance_id, name, marker)
            journal["vmDeleted"] = True
            save()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--commit", required=True, help="Full SHA of the server checkout (the workloads suite fetches a public commit)")
    parser.add_argument("--output", type=Path, required=True, help="New directory for the receipt and screenshots")
    parser.add_argument("--suite", choices=("node", "workloads"), default="node",
                        help="node runs Paprika locally and only Docker workloads on Agent37")
    args = parser.parse_args()
    if not re.fullmatch("[0-9a-f]{40}", args.commit):
        parser.error("a full lowercase Git commit SHA is required")
    key = os.environ.get("AGENT37_API_KEY")
    if not key:
        parser.error("set AGENT37_API_KEY for the funded test workspace")
    if args.suite == "node":
        checkout = Path(__file__).resolve().parent.parent
        if subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=checkout, text=True).strip() != args.commit:
            parser.error("external Paprika server checkout must match --commit")
        for tool in ("go", "docker", "kind", "kubectl", "curl"):
            if not shutil.which(tool):
                parser.error(f"missing {tool} on the Paprika server host")
        subprocess.run(["docker", "info", "--format", "{{.ServerVersion}}"], check=True)
    args.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    def terminate(_signum, _frame):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, terminate)
    acceptance(Agent37(key), args.commit, args.output, args.suite)
    print("Verified hosted workloads and VM deletion:", args.output / "receipt.json")


if __name__ == "__main__":
    main()
