"""Reconcile one validated controller snapshot against the local Docker daemon."""

import csv
import fcntl
import io
import ipaddress
import json
import os
import posixpath
import re
import subprocess
import sys
import time
from contextlib import contextmanager, nullcontext
from contextvars import ContextVar

COMMAND_STARTED_NS = time.time_ns() if __name__ == "__main__" else None

SAMPLE_IMAGE = "docker.io/library/busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
LABEL = "io.paprika.node-pool"
POD = "io.paprika.pod-uid"
UID = re.compile(r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}")
IMAGE_REF = re.compile(
    r"(?:(?:[a-z0-9]+(?:[.-][a-z0-9]+)*)(?::[0-9]+)?/)?"
    r"(?:[a-z0-9]+(?:[._-]+[a-z0-9]+)*/)*[a-z0-9]+(?:[._-]+[a-z0-9]+)*"
    r"(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?@sha256:[a-f0-9]{64}"
)
PULL_POLICIES = {"IfNotPresent": "missing", "Always": "always", "Never": "never"}
BUILD_LIMITS = {"small": ("2", "3Gi"), "default": ("4", "6Gi")}
GO_CACHE_ENV = {"gocache", "gomodcache"}
CACHE_PROFILES = {
    "go": ("go", "go", GO_CACHE_ENV),
    "go-lint": ("go", "go,+golangci", GO_CACHE_ENV | {"golangci_lint_cache", "xdg_cache_home"}),
    "npm": ("node", "npm", {"npm_config_cache"}),
    "nextjs": ("node", "npm,+nextjs", {"npm_config_cache"}),
}
CACHE_TOOLS = frozenset(profile[1] for profile in CACHE_PROFILES.values())
SCRATCH_POOL = "io.paprika.scratch-pool"
SCRATCH_PREFIX = "paprika-scratch-"
VOLUME_BYTES = "io.micropod.volume.bytes"
VOLUME_OWNER = {"io.micropod.volume.uid": "65532", "io.micropod.volume.gid": "65532"}
MOUNT_NAME = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")
VOLUME_NAME = re.compile(r"paprika-pvc-[a-z0-9][a-z0-9_.-]{0,78}")
MOUNT_ROOTS = ("/app", "/cache", "/data", "/mnt", "/scratch", "/source", "/work", "/workspace")
PROBE_OUTCOMES = frozenset({"ready", "connection_refused", "http_error", "timeout", "command_failed"})


def record_probe_result(event, probe):
    event["success"] = probe.returncode == 0
    event["probeExitCode"] = probe.returncode
    outcome = "ready"
    if probe.returncode != 0:
        # Keep only a known outcome and the status code. The actual diagnostic
        # can contain workload response text, URLs or addresses.
        diagnostic = probe.stderr[:2048].lower()
        status = re.search(rb"server returned error: http/\d(?:\.\d)? ([45]\d\d)(?=\s|$)", diagnostic)
        if status:
            event["httpStatus"] = int(status[1])
            outcome = "http_error"
        elif b"connection refused" in diagnostic:
            outcome = "connection_refused"
        elif b"timed out" in diagnostic:
            outcome = "timeout"
        else:
            outcome = "command_failed"
    event["probeOutcome"] = outcome


def valid_argv(values):
    return (
        isinstance(values, list)
        and len(values) <= 32
        and all(
            isinstance(value, str) and len(value) <= 4096 and "\0" not in value
            for value in values
        )
    )


def valid_mounts(mounts):
    if not isinstance(mounts, list) or len(mounts) > 4:
        return False
    names, targets = set(), set()
    for mount in mounts:
        if not isinstance(mount, dict):
            return False
        name, path = mount.get("name"), mount.get("mount")
        if (
            not isinstance(name, str) or not MOUNT_NAME.fullmatch(name) or name in names
            or not isinstance(path, str) or len(path) > 256
            or not re.fullmatch(r"/[A-Za-z0-9._/-]+", path)
            or posixpath.normpath(path) != path
            or not any(path == root or path.startswith(root + "/") for root in MOUNT_ROOTS)
            or any(path == prior or path.startswith(prior + "/") or prior.startswith(path + "/") for prior in targets)
            or type(mount.get("readOnly")) is not bool
        ):
            return False
        names.add(name)
        targets.add(path)
        fields = set(mount) - {"name", "mount", "readOnly"}
        if fields == {"bytes"}:
            size = mount["bytes"]
            if type(size) is not int or not 16 << 20 <= size <= 16 << 30 or size % 4096:
                return False
        elif fields in ({"volume", "pv", "namespace", "minBytes"}, {"volume", "claim", "namespace", "minBytes"}):
            identity = mount.get("pv", mount.get("claim"))
            size = mount["minBytes"]
            if type(size) is not int or not 16 << 20 <= size <= 16 << 30:
                return False
            if not all(isinstance(value, str) for value in (mount["volume"], identity, mount["namespace"])):
                return False
            if not VOLUME_NAME.fullmatch(mount["volume"]) or not UID.fullmatch(identity) or not UID.fullmatch(mount["namespace"]):
                return False
        else:
            return False
    return True


def valid_pod(pod):
    env = pod.get("env")
    build = pod.get("build", "")
    cache = pod.get("cache")
    workdir = pod.get("workdir", "")
    return (
        isinstance(pod.get("image"), str)
        and len(pod["image"]) <= 512
        and IMAGE_REF.fullmatch(pod["image"]) is not None
        and pod.get("pullPolicy", "IfNotPresent") in PULL_POLICIES
        and valid_argv(pod.get("command"))
        and pod["command"]
        and valid_argv(pod.get("args"))
        and isinstance(env, dict)
        and len(env) <= 32
        and all(
            re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", k)
            and isinstance(v, str)
            and len(v) <= 4096
            and "\0" not in v
            for k, v in env.items()
        )
        and pod.get("probe") in (None, 8080)
        and type(pod.get("grace", 1)) is int
        and 0 <= pod.get("grace", 1) <= 30
        and build in ("", *BUILD_LIMITS)
        and (not build or pod.get("probe") is None)
        and type(pod.get("retain", False)) is bool
        and (not pod.get("retain") or build)
        and isinstance(workdir, str)
        and (not workdir or (
            build and len(workdir) <= 256 and workdir.startswith("/")
            and not workdir.startswith("//") and posixpath.normpath(workdir) == workdir
            and not any(c in workdir for c in "\0\n\r")
        ))
        and (cache is None or (
            build and isinstance(cache, dict) and set(cache) == {"tools", "scope"}
            and cache["tools"] in CACHE_TOOLS and isinstance(cache["scope"], str)
            and re.fullmatch(r"p-[a-f0-9]{32}", cache["scope"])
        ))
        and valid_mounts(pod.get("mounts", []))
    )


_events = ContextVar("runtime_events", default=None)
_pod = ContextVar("pod", default="")
_runtime_parent = ContextVar("runtime_parent", default="")
_probe_parents = ContextVar("probe_parents", default=None)


@contextmanager
def timing(op, started_ns=None):
    events = _events.get()
    if events is None or len(events) >= 120:
        yield None
        return
    event = {"op": op, "pod": _pod.get(), "start": started_ns or time.time_ns(), "ok": False}
    try:
        yield event
        event.setdefault("success", True)
        event["ok"] = event.pop("success")
    finally:
        event["end"] = time.time_ns()
        events.append(event)


def docker(*args):
    op = "volume_" + args[1] if args[0] == "volume" else args[0]
    with timing(op):
        options = {}
        parent = (_probe_parents.get() or {}).get(_pod.get()) or _runtime_parent.get()
        if parent and op in ("create", "start", "volume_create"):
            headers = os.environ.get("DOCKER_CUSTOM_HEADERS", "")
            fields = next(csv.reader([headers]))
            fields = [h for h in fields if h.partition("=")[0].lower() != "traceparent"]
            buf = io.StringIO()
            # Micropod v0.14.6 rejects version-00 headers carrying both the
            # sampled and random flags. Keep the IDs and the sampling decision.
            compatible_parent = parent[:-2] + f"{int(parent[-2:], 16) & 1:02x}"
            csv.writer(buf).writerow([*fields, "traceparent=" + compatible_parent])
            options["env"] = {**os.environ, "DOCKER_CUSTOM_HEADERS": buf.getvalue().rstrip("\r\n")}
        return subprocess.check_output(["docker", *args], text=True, timeout=65, **options).strip()


def waiting(reason, inspected=None):
    return {
        "ready": False,
        "id": inspected["Id"] if inspected else "",
        "imageID": inspected["Image"] if inspected else "",
        "restartCount": inspected["RestartCount"] if inspected else 0,
        "state": {"waiting": {"reason": reason}},
    }


def workload_flags(pod):
    build = pod.get("build")
    if not build:
        return [
            "--network=none", "--read-only",
            "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=2m,mode=1777",
            "--pids-limit=32", "--memory=32m", "--cpus=0.1", "--restart=unless-stopped",
        ]
    cpu, memory = BUILD_LIMITS[build]
    flags = [
        "--network=bridge", "--pids-limit=512", "--memory=" + memory.removesuffix("Gi") + "g",
        "--cpus=" + cpu, "--restart=no",
    ]
    if os.path.isfile("/opt/paprika-ci/resolvers"):
        with open("/opt/paprika-ci/resolvers") as resolvers:
            for line in resolvers:
                flags.extend(["--dns", str(ipaddress.IPv4Address(line.strip()))])
    if pod.get("workdir"):
        flags.extend(["--workdir", pod["workdir"]])
    cache = pod.get("cache")
    flags.extend(["--label", "io.micropod.cache=" + (cache["tools"] if cache else "off")])
    if cache:
        flags.extend(["--label", "io.micropod.cache.scope=" + cache["scope"]])
    return flags


def volume_flags(pool, uid, mounts):
    if not mounts:
        return []
    flags = ["--label", "io.micropod.volume.require-existing=true"]
    for mount in mounts:
        if "bytes" in mount:
            name = SCRATCH_PREFIX + uid + "-" + mount["name"]
            required = {**VOLUME_OWNER, SCRATCH_POOL: pool, POD: uid, VOLUME_BYTES: str(mount["bytes"])}
            labels = [part for key, value in required.items() for part in ("--label", key + "=" + value)]
            docker("volume", "create", *labels, name)
        else:
            name = mount["volume"]
            identity = {"io.paprika.pv": mount["pv"]} if "pv" in mount else {"io.paprika.claim-uid": mount["claim"]}
            required = {**identity, "io.paprika.namespace-uid": mount["namespace"]}
        info = json.loads(docker("volume", "inspect", name))[0]
        if info["Name"] != name or any((info.get("Labels") or {}).get(k) != v for k, v in required.items()):
            raise ValueError("volume does not match the requested storage identity")
        if "minBytes" in mount and int((info.get("Labels") or {}).get(VOLUME_BYTES, "0")) < mount["minBytes"]:
            raise ValueError("disk capacity is below the claim's provisioned size")
        value = f"type=volume,source={name},target={mount['mount']},volume-nocopy"
        if mount["readOnly"]:
            value += ",readonly"
        flags.extend(["--mount", value])
    return flags


def reconcile_pod(pool, uid, pod, cid, inspected=None):
    env = [part for k, v in sorted(pod["env"].items()) for part in ("-e", k + "=" + v)]
    if not cid:
        if pod.get("retain"):
            return waiting("CompletedContainerUnavailable")
        try:
            mounts = pod.get("mounts", [])
            with timing("storage_prepare") if mounts else nullcontext():
                volumes = volume_flags(pool, uid, mounts)
        except (ValueError, subprocess.CalledProcessError, subprocess.TimeoutExpired):
            return waiting("StorageUnavailable")
        try:
            cid = docker(
                "create",
                "--pull=" + PULL_POLICIES[pod.get("pullPolicy", "IfNotPresent")],
                "--name",
                "paprika-" + uid,
                "--label",
                LABEL + "=" + pool,
                "--label",
                POD + "=" + uid,
                *workload_flags(pod),
                *volumes,
                "--user",
                "65532:65532",
                "--cap-drop=ALL",
                "--security-opt=no-new-privileges",
                "--stop-timeout",
                str(pod.get("grace", 1)),
                *env,
                "--entrypoint",
                pod["command"][0],
                pod["image"],
                *pod["command"][1:],
                *pod["args"],
            )
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            return waiting("CreateContainerError")
    if inspected is None:
        inspected = json.loads(docker("inspect", cid))[0]
    if (
        inspected["Config"]["Image"] != pod["image"]
        or inspected["Config"]["Entrypoint"] != pod["command"][:1]
        or (inspected["Config"]["Cmd"] or []) != pod["command"][1:] + pod["args"]
        or any(
            k + "=" + v not in inspected["Config"]["Env"] for k, v in pod["env"].items()
        )
    ):
        raise RuntimeError("existing container conflicts with immutable Pod")
    finished_job = pod.get("build") and inspected["State"]["Status"] in ("exited", "dead")
    if not inspected["State"]["Running"] and not finished_job and not pod.get("retain"):
        try:
            docker("start", cid)
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            return waiting("StartContainerError", inspected)
        inspected = json.loads(docker("inspect", cid))[0]
    info = inspected
    ready = info["State"]["Running"]
    if ready and pod["probe"]:
        with timing("ready") as event:
            parent = (_probe_parents.get() or {}).get(uid)
            try:
                probe = subprocess.run(
                    [
                        "docker",
                        "exec",
                        cid,
                        "wget",
                        *(["--header", "traceparent: " + parent] if parent else []),
                        "-T",
                        "2",
                        "-qO",
                        "/dev/null",
                        "http://127.0.0.1:8080/",
                    ],
                    capture_output=True,
                    timeout=8,
                    check=False,
                )
            except subprocess.TimeoutExpired:
                ready = False
                if event is not None:
                    event.update(success=False, probeOutcome="timeout")
            else:
                ready = probe.returncode == 0
                if event is not None:
                    record_probe_result(event, probe)
    state = info["State"]
    runtime_state = (
        {"running": {"startedAt": state["StartedAt"]}}
        if state["Running"]
        else {
            "terminated": {
                "startedAt": state["StartedAt"],
                "finishedAt": state["FinishedAt"],
                "exitCode": state["ExitCode"],
                "reason": ("Completed" if state["ExitCode"] == 0 else "Error")
                if pod.get("build") else state["Status"],
            }
        }
    )
    return {
        "state": runtime_state,
        "id": cid,
        "imageID": info["Image"],
        "startedAt": info["State"]["StartedAt"],
        "restartCount": info["RestartCount"],
        "ready": ready,
    }


def reconcile(snapshot, directory="/var/lib/paprika-docker-worker"):
    snapshot = dict(snapshot)
    parent = snapshot.pop("traceparent", "")
    traced = (
        isinstance(parent, str)
        and re.fullmatch(r"00-[0-9a-f]{32}-[0-9a-f]{16}-0[0-3]", parent)
        and int(parent[3:35], 16) != 0
        and int(parent[36:52], 16) != 0
    )
    # Only the dispatch span context crosses into the workload. Keep credentials,
    # baggage and guest environment out of the loopback readiness request.
    probes = snapshot.pop("probeTraceparents", {})
    sampled = {}
    if traced and isinstance(probes, dict) and len(probes) <= 12:
        for uid, value in probes.items():
            if (
                isinstance(value, str)
                and re.fullmatch(r"00-[0-9a-f]{32}-[0-9a-f]{16}-0[13]", value)
                and int(value[3:35], 16)
                and int(value[36:52], 16)
            ):
                sampled[uid] = value
    events = [] if traced else None
    token = _events.set(events)
    pod_token = _pod.set("")
    probe_token = _probe_parents.set(sampled)
    runtime_token = _runtime_parent.set(parent if traced else "")
    try:
        with timing("command", COMMAND_STARTED_NS):
            result = reconcile_inventory(snapshot, directory)
        if traced:
            result.update(traceparent=parent, runtimeEvents=events)
        return result
    finally:
        _runtime_parent.reset(runtime_token)
        _events.reset(token)
        _pod.reset(pod_token)
        _probe_parents.reset(probe_token)


def reconcile_inventory(snapshot, directory):
    pool = snapshot["pool"]
    generation = snapshot["sequence"]
    pods = snapshot["pods"]
    storage = snapshot.get("storage", False)
    if (
        not UID.fullmatch(pool)
        or not isinstance(generation, int)
        or generation < 1
        or not isinstance(pods, dict)
        or type(storage) is not bool
        or len(pods) > 12
        or any(
            not UID.fullmatch(uid) or not valid_pod(pod) or (pod.get("mounts") and not storage)
            for uid, pod in pods.items()
        )
    ):
        raise ValueError("invalid controller snapshot")
    os.makedirs(directory, mode=0o700, exist_ok=True)
    with open(directory + "/" + pool + ".lock", "a") as lock:
        with timing("inventory_lock"):
            fcntl.flock(lock, fcntl.LOCK_EX)
        path = directory + "/" + pool + ".json"
        previous = {}
        if os.path.isfile(path):
            with open(path) as stream:
                previous = json.load(stream)
        if previous.get("sequence", 0) > generation or (
            previous.get("sequence") == generation and previous != snapshot
        ):
            raise ValueError("stale or conflicting snapshot")
        with open(path + ".tmp", "w") as stream:
            json.dump(snapshot, stream)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(path + ".tmp", path)
        ids = docker(
            "ps", "-aq", "--no-trunc", "--filter", "label=" + LABEL + "=" + pool
        ).split()
        seen = {}
        inventory = json.loads(docker("inspect", *ids)) if ids else []
        if len(inventory) != len(ids) or {row["Id"] for row in inventory} != set(ids):
            raise RuntimeError("incomplete worker inventory")
        for details in inventory:
            labels = details["Config"]["Labels"]
            uid = labels.get(POD, "")
            if labels.get(LABEL) != pool or not UID.fullmatch(uid) or uid in seen:
                raise RuntimeError("foreign or duplicate identity in worker inventory")
            seen[uid] = details
        for uid, details in seen.items():
            if uid not in pods:
                _pod.set(uid)
                docker("stop", details["Id"])
                docker("rm", details["Id"])
        if storage or previous.get("storage") is True:
            names = docker("volume", "ls", "-q", "--filter", "label=" + SCRATCH_POOL + "=" + pool)
            for name in names.splitlines():
                uid = name[len(SCRATCH_PREFIX):len(SCRATCH_PREFIX) + 36]
                if name.startswith(SCRATCH_PREFIX) and UID.fullmatch(uid) and uid not in pods:
                    _pod.set(uid)
                    docker("volume", "rm", name)
        result = {}
        for uid, pod in sorted(pods.items()):
            _pod.set(uid)
            details = seen.get(uid)
            cid = details["Id"] if details else None
            result[uid] = reconcile_pod(pool, uid, pod, cid, details)
        if any("waiting" in obs["state"] and not pods[uid].get("retain") for uid, obs in result.items()):
            # A per-Pod error may also indicate a lost engine connection.
            docker("version", "--format", "{{.Server.Version}}")
        return {"hostname": os.uname().nodename, "sequence": generation, "pods": result}


if __name__ == "__main__":
    print(json.dumps(reconcile(json.load(sys.stdin))))
