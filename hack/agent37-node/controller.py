#!/usr/bin/env python3
"""Project Pods bound by the central Kubernetes scheduler onto one provider-backed container worker."""

import argparse
import base64
import datetime
import hashlib
import importlib.util
import json
import os
import re
import shlex
import signal
import subprocess
import sys
import threading
import time
from contextlib import ExitStack, nullcontext
from pathlib import Path
from urllib.parse import urlencode

import node_metrics
import worker
import worker_telemetry
from guest_metrics import MAX_PODS, SOCKET
from boat_provider import Boat, BoatHTTPError
from sail_provider import Sail, SailHTTPError

HERE = Path(__file__).resolve().parent
loader = importlib.util.spec_from_file_location(
    "hosted_agent37", HERE.parent / "agent37-e2e.py"
)
hosted = importlib.util.module_from_spec(loader)
loader.loader.exec_module(hosted)
ROLE = "compute.paprika.io/worker"
CACHE_PROFILE = "compute.paprika.io/cache-profile"
CACHE_KEY = "compute.paprika.io/cache-key"
LOCAL_STORAGE_CLASS = "micropod-local"
LOCAL_STORAGE_DRIVER = "storage.micropod.io"
FIRST_READY = "compute.paprika.io/FirstReady"
TRACE_CONDITION = "compute.paprika.io/Trace"
HEARTBEAT_SECONDS = 15
FAILURES_BEFORE_UNKNOWN = 3
STALE_WRITE_ERRORS = ("Error from server (Conflict):", "Error from server (NotFound):")


def valid_observation(obs):
    if (
        not isinstance(obs, dict)
        or not isinstance(obs.get("ready"), bool)
        or not isinstance(obs.get("id"), str)
        or not isinstance(obs.get("imageID"), str)
        or type(obs.get("restartCount")) is not int
        or obs["restartCount"] < 0
    ):
        return False
    state = obs.get("state")
    if not isinstance(state, dict) or len(state) != 1:
        return False
    phase, fields = next(iter(state.items()))
    return (
        phase in ("waiting", "running", "terminated")
        and isinstance(fields, dict)
        and all(
            isinstance(value, str)
            for key, value in fields.items()
            if key in ("startedAt", "finishedAt")
        )
    )


def first_readiness(pod, ready, stamp):
    """Latch the first successful readiness. Skip ambiguous pre-upgrade history."""
    previous = {c["type"]: c for c in pod.get("status", {}).get("conditions", [])}
    first = previous.get(FIRST_READY)
    if first and (first["status"] == "True" or not ready):
        return first, None
    if not first and "Ready" in previous:
        # Existing Pods can have recovered from an earlier successful probe.
        return None, None
    condition = {
        "type": FIRST_READY,
        "status": "True" if ready else "False",
        "reason": "ReadinessObserved" if ready else "AwaitingReadiness",
        "lastTransitionTime": stamp,
    }
    created = pod["metadata"].get("creationTimestamp")
    if not ready or not created:
        return condition, None
    elapsed = (
        node_metrics.milliseconds(stamp) - node_metrics.milliseconds(created)
    ) / 1000
    return condition, elapsed if elapsed >= 0 else None


def provider_client(provider):
    if provider == "boat":
        return Boat(os.environ.get("BOAT_API_KEY"))
    if provider == "sail":
        return Sail(os.environ.get("SAIL_API_KEY"))
    if provider == "agent37":
        return hosted.Agent37(os.environ["AGENT37_API_KEY"])
    raise ValueError("unknown worker provider")


def engine_env(provider="agent37"):
    if provider == "micropod-local":
        return ""
    default = (
        os.environ.get("PAPRIKA_AGENT37_RUNTIME", "docker")
        if provider == "agent37"
        else "docker"
    )
    runtime = os.environ.get("PAPRIKA_NODE_RUNTIME", default)
    if runtime == "micropod":
        return f"DOCKER_HOST=unix://{SOCKET} "
    if runtime != "docker":
        raise ValueError("PAPRIKA_NODE_RUNTIME must be docker or micropod")
    return ""


def now():
    return (
        datetime.datetime.now(datetime.UTC)
        .isoformat(timespec="seconds")
        .replace("+00:00", "Z")
    )


class StoragePending(ValueError):
    pass


def expand_build_value(value, env):
    # Kubernetes expands literal environment references and collapses escaped
    # dollars. Expressions such as $(date +%s) remain available to the shell.
    return re.sub(
        r"\$\$|\$\(([A-Za-z_][A-Za-z0-9_]*)\)",
        lambda match: "$" if match[0] == "$$" else env.get(match[1], match[0]),
        value,
    )


def storage_bytes(quantity):
    match = re.fullmatch(r"([1-9][0-9]{0,5})(Mi|Gi)", quantity or "")
    if match:
        size = int(match[1]) << (20 if match[2] == "Mi" else 30)
        if 16 << 20 <= size <= 16 << 30:
            return size
    raise ValueError("storage requires a size from 16Mi to 16Gi")


def storage_node_affinity(node):
    return {"required": {"nodeSelectorTerms": [{"matchExpressions": [
        {"key": ROLE, "operator": "In", "values": [node]},
    ]}]}}


def storage_mounts(spec, container, resolve_claim):
    volumes, mounts = spec.get("volumes", []), container.get("volumeMounts", [])
    if not volumes and not mounts:
        return []
    if not resolve_claim:
        raise ValueError("storage requires a Micropod storage worker")
    if len(volumes) > 4 or len(volumes) != len(mounts):
        raise ValueError("specify one mount per volume, up to four volumes")
    indexed = {volume["name"]: volume for volume in volumes}
    if len(indexed) != len(volumes) or {mount["name"] for mount in mounts} != set(indexed):
        raise ValueError("invalid volume or mount name")
    result = []
    for mount in mounts:
        if set(mount) - {"name", "mountPath", "readOnly"}:
            raise ValueError("volume subpaths and mount propagation are unsupported")
        volume = indexed[mount["name"]]
        requested = {"name": volume["name"], "mount": mount["mountPath"], "readOnly": mount.get("readOnly", False)}
        if set(volume) == {"name", "emptyDir"}:
            empty = volume["emptyDir"]
            if set(empty) - {"medium", "sizeLimit"} or empty.get("medium"):
                raise ValueError("disk emptyDir requires a Mi or Gi size limit")
            requested["bytes"] = storage_bytes(empty.get("sizeLimit"))
        elif set(volume) == {"name", "persistentVolumeClaim"}:
            claim = volume["persistentVolumeClaim"]
            if set(claim) - {"claimName", "readOnly"}:
                raise ValueError("unsupported PVC volume fields")
            requested["readOnly"] = requested["readOnly"] or claim.get("readOnly", False)
            requested.update(resolve_claim(claim["claimName"]))
        else:
            raise ValueError("only disk emptyDir and Micropod PVC volumes are supported")
        result.append(requested)
    if not worker.valid_mounts(result):
        raise ValueError("invalid storage size, mount path or claim identity")
    return result


def contract(pod, node, build_profile="", namespace_uid="", resolve_claim=None):
    spec = pod["spec"]
    job = spec.get("restartPolicy") == "Never" and build_profile in worker.BUILD_LIMITS
    if (
        spec.get("nodeName") != node
        or spec.get("nodeSelector") != {ROLE: node}
        or spec.get("automountServiceAccountToken") is not False
        or (spec.get("restartPolicy") != "Always" and not job)
        or spec.get("initContainers")
        or spec.get("ephemeralContainers")
        or any(
            spec.get(k)
            for k in (
                "hostPID",
                "hostIPC",
                "hostNetwork",
                "shareProcessNamespace",
                "runtimeClassName",
                "hostAliases",
                "imagePullSecrets",
                "resourceClaims",
            )
        )
        or len(spec["containers"]) != 1
    ):
        raise ValueError("unsupported Pod placement, identity, network or storage")
    if (
        spec.get("readinessGates")
        or spec.get("resources")
        or spec.get("os", {}).get("name", "linux") != "linux"
    ):
        raise ValueError("unsupported readiness gate, Pod-level resources or OS")
    sc = spec.get("securityContext", {})
    if sc not in ({}, {"seccompProfile": {"type": "RuntimeDefault"}}):
        raise ValueError("unsupported Pod security context")
    c = spec["containers"][0]
    allowed = {
        "name",
        "image",
        "command",
        "args",
        "env",
        "ports",
        "securityContext",
        "resources",
        "readinessProbe",
        "imagePullPolicy",
        "terminationMessagePath",
        "terminationMessagePolicy",
        "workingDir",
        "volumeMounts",
    }
    if set(c) - allowed:
        raise ValueError("unsupported container fields")
    sec = c.get("securityContext", {})
    if (
        set(sec)
        - {
            "allowPrivilegeEscalation",
            "runAsNonRoot",
            "runAsUser",
            "runAsGroup",
            "capabilities",
            "readOnlyRootFilesystem",
        }
        or sec.get("allowPrivilegeEscalation") is not False
        or sec.get("runAsUser") != 65532
        or sec.get("runAsGroup", 65532) != 65532
        or sec.get("capabilities") != {"drop": ["ALL"]}
    ):
        raise ValueError("worker requires non-root identity and dropped capabilities")
    resources = c.get("resources", {})
    if job:
        cpu, memory = worker.BUILD_LIMITS[build_profile]
        limits = {"cpu": cpu, "memory": memory}
        if resources.get("limits") != limits or resources.get("requests") != limits:
            raise ValueError("build job requests and limits must match the worker build profile")
        if sec.get("readOnlyRootFilesystem") or c.get("readinessProbe") or c.get("ports"):
            raise ValueError("build jobs require a writable root filesystem and no service ports or readiness probe")
    elif resources.get("limits") != {"cpu": "100m", "memory": "32Mi"}:
        raise ValueError("worker supports the 100m CPU / 32Mi memory profile")
    probe = c.get("readinessProbe")
    if probe:
        profile = {
            "timeoutSeconds": 2,
            "periodSeconds": 3,
            "successThreshold": 1,
            "failureThreshold": 1,
        }
        if set(probe) - {"httpGet", *profile} or any(
            probe.get(key, value) != value for key, value in profile.items()
        ):
            raise ValueError("unsupported readiness probe timing")
        http = probe.get("httpGet", {})
        if (
            http.get("path") != "/"
            or http.get("port") != 8080
            or http.get("scheme", "HTTP") != "HTTP"
            or set(http) - {"path", "port", "scheme"}
            or "httpGet" not in probe
        ):
            raise ValueError("supported readiness probe is HTTP GET / on port 8080")
    if any(
        p.get("hostPort") or p.get("hostIP") or p.get("protocol", "TCP") != "TCP"
        for p in c.get("ports", [])
    ):
        raise ValueError("unsupported port mapping")
    env = {}
    for var in c.get("env", []):
        if set(var) - {"name", "value"} or var["name"] in env:
            raise ValueError("only unique literal environment entries are supported")
        value = var.get("value", "")
        env[var["name"]] = expand_build_value(value, env) if job else value
    desired = {
        "image": c["image"],
        "pullPolicy": c.get("imagePullPolicy", "IfNotPresent"),
        "grace": spec.get("terminationGracePeriodSeconds", 30),
        "command": c.get("command", []),
        "args": c.get("args", []),
        "env": env,
        "probe": 8080 if probe else None,
    }
    mounts = storage_mounts(spec, c, resolve_claim)
    if mounts:
        desired["mounts"] = mounts
    annotations = pod["metadata"].get("annotations", {})
    cache = annotations.get(CACHE_PROFILE)
    key = annotations.get(CACHE_KEY, "")
    if job:
        for field in ("command", "args"):
            desired[field] = [expand_build_value(value, env) for value in desired[field]]
        if cache not in (None, *worker.CACHE_PROFILES):
            raise ValueError("unknown Micropod cache profile")
        if key and (not cache or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,95}", key)):
            raise ValueError("invalid Micropod cache key")
        desired["build"] = build_profile
        desired["workdir"] = c.get("workingDir", "")
        if cache:
            if not worker.UID.fullmatch(namespace_uid):
                raise ValueError("cache profiles require a verified namespace UID")
            family, tools, reserved = worker.CACHE_PROFILES[cache]
            if set(name.lower() for name in env) & reserved:
                raise ValueError("a cache profile owns its tool cache environment")
            if cache == "nextjs" and not desired["workdir"]:
                raise ValueError("Next.js cache requires the client working directory")
            scope = hashlib.sha256(f"{namespace_uid}/{family}/{key}".encode()).hexdigest()[:32]
            desired["cache"] = {"tools": tools, "scope": "p-" + scope}
    elif cache is not None or key or c.get("workingDir"):
        raise ValueError("cache profiles and custom working directories require a build job")
    if not job and any("$(" in v for v in [*desired["command"], *desired["args"], *env.values()]):
        raise ValueError("Kubernetes variable expansion is unsupported")
    if not worker.valid_pod(desired):
        raise ValueError("unsupported image, process or environment")
    return desired


def observed_restart_count(previous, observation):
    """Keep the Kubernetes counter monotonic when recovery resets the engine counter."""
    count = previous.get("restartCount", 0)
    current = observation["state"].get("running", {}).get("startedAt")
    before = previous.get("state", {})
    start = (before.get("running") or before.get("terminated") or {}).get("startedAt")
    previous_id = previous.get("containerID")
    if current and previous_id:
        changed_id = previous_id != "docker://" + observation["id"]
        # The Kubernetes API serializes metav1.Time at whole-second precision.
        changed_start = start and start[:19] != current[:19]
        if changed_id or changed_start:
            count += 1
    return max(count, observation["restartCount"])


def pod_event_changed(seen, event):
    event_type = event["type"]
    if event_type not in ("ADDED", "MODIFIED", "DELETED"):
        return False
    pod = event["object"]
    meta = pod["metadata"]
    uid = meta["uid"]
    if event_type == "DELETED":
        seen.pop(uid, None)
        return True
    state = (
        meta.get("generation", pod.get("spec")), meta.get("deletionTimestamp"),
        pod.get("status", {}).get("phase") in ("Failed", "Succeeded"),
    )
    previous = seen.get(uid)
    seen[uid] = state
    return previous != state


class Controller:
    def __init__(self, args, api):
        self.api, self.instance, self.node, self.ns = (
            api,
            args.instance,
            args.node,
            args.namespace,
        )
        self.kube = [
            "kubectl",
            "--kubeconfig",
            args.kubeconfig,
            "--context",
            args.context,
            "--request-timeout=15s",
        ]
        self.uid = None
        self.build_profile = os.environ.get("PAPRIKA_NODE_BUILD_PROFILE", "")
        self.storage = os.environ.get("PAPRIKA_NODE_STORAGE") == "1"
        micropod = engine_env(api.name) or api.name == "micropod-local"
        if self.build_profile and (self.build_profile not in worker.BUILD_LIMITS or not micropod):
            raise ValueError("a build profile requires a configured Micropod worker")
        if self.storage and not micropod:
            raise ValueError("storage requires a configured Micropod worker")
        self.pod_watch_lock = threading.Lock()
        self.pod_watch_process = None
        self.pending_trace_parents = {}
        self.direct_traces = {}
        self.telemetry = worker_telemetry.configure(
            "paprika-node", api.name, self.node, self.ns
        )

    def k(self, *args, data=None, capture_errors=False):
        return subprocess.check_output(
            [*self.kube, *args],
            input=None if data is None else json.dumps(data),
            text=True,
            stderr=subprocess.PIPE if capture_errors else None,
        )

    def mutate(self, *args, data=None):
        """Leave stale writes for a fresh reconcile and report other API failures."""
        try:
            self.k(*args, data=data, capture_errors=True)
        except subprocess.CalledProcessError as err:
            if any(
                line.startswith(STALE_WRITE_ERRORS)
                for line in (err.stderr or "").splitlines()
            ):
                return False
            if err.stderr:
                sys.stderr.write(err.stderr)
            raise
        return True

    def setup(self):
        self.hostname = self.api.node_hostname(self.instance)
        self.metrics = node_metrics.NodeMetrics(self.node, self.hostname, self.api.name)
        if self.telemetry:
            self.telemetry.observe_resources(self.metrics)
        self.ns_uid = json.loads(self.k("get", "ns", self.ns, "-o", "json"))[
            "metadata"
        ]["uid"]
        bindings = {
            "compute.paprika.io/instance": self.instance,
            "compute.paprika.io/provider": self.api.name,
            "compute.paprika.io/namespace-uid": self.ns_uid,
        }
        configuration = {
            "compute.paprika.io/build-profile": self.build_profile or None,
            "compute.paprika.io/scratch": "true" if self.storage else None,
        }
        engine = engine_env(self.api.name)
        labels = {
            "compute.paprika.io/runtime": "sandbox",
            "compute.paprika.io/node-agent": (
                "micropod" if engine or self.api.name == "micropod-local" else "paprika-bridge"
            ),
        }
        raw = self.k("get", "node", self.node, "--ignore-not-found", "-o", "json")
        if not raw.strip():
            node = {
                "apiVersion": "v1",
                "kind": "Node",
                "metadata": {
                    "name": self.node,
                    "labels": {
                        ROLE: self.node,
                        "compute.paprika.io/provider": self.api.name,
                        **labels,
                    },
                    "annotations": {**bindings, **{key: value for key, value in configuration.items() if value}},
                },
                "spec": {
                    "providerID": f"{self.api.name}://{self.instance}",
                    "taints": [
                        {"key": ROLE, "value": self.node, "effect": "NoSchedule"}
                    ],
                },
            }
            raw = self.k("create", "-f", "-", "-o", "json", data=node)
        node = json.loads(raw)
        annotations = dict(node["metadata"].get("annotations", {}))
        # Nodes registered before multi-provider support were always Agent37 VMs.
        annotations.setdefault("compute.paprika.io/provider", "agent37")
        if any(annotations.get(k) != v for k, v in bindings.items()):
            raise RuntimeError(
                "Node identity conflicts with the configured VM or namespace"
            )
        self.uid = node["metadata"]["uid"]
        # Install the checked-in worker in the provider VM. Only the controller holds the workspace key.
        self.worker = "/var/lib/paprika-docker-worker/worker-" + self.uid + ".py"
        self.metrics_worker = (
            "/var/lib/paprika-docker-worker/metrics-" + self.uid + ".py"
        )
        programs = {
            self.worker: (HERE / "worker.py").read_text(),
            self.metrics_worker: (HERE / "guest_metrics.py").read_text(),
        }
        payload = base64.b64encode(json.dumps(programs).encode()).decode()
        installer = shlex.quote(
            "import json, pathlib, sys, tempfile\n"
            "for name, source in json.load(sys.stdin).items():\n"
            "    path = pathlib.Path(name)\n"
            "    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as out:\n"
            "        out.write(source.encode())\n"
            "    temporary = pathlib.Path(out.name)\n"
            "    try: temporary.replace(path)\n"
            "    finally: temporary.unlink(missing_ok=True)\n"
        )
        verify = (
            f"""test "$({engine}docker version --format '{{{{.Server.Platform.Name}}}}')" = Micropod && """
            if engine else ""
        )
        self.api.execute(
            self.instance,
            "umask 077 && " + verify
            + "install -d -m 700 /var/lib/paprika-docker-worker && "
            + f"echo {payload} | base64 -d | python3 -c {installer}",
        )
        if (any(node["metadata"].get("labels", {}).get(key) != value for key, value in labels.items())
            or any(annotations.get(key) != value for key, value in configuration.items())):
            self.k("patch", "node", self.node, "--type=merge", "-p", json.dumps({
                "metadata": {"uid": self.uid, "labels": labels, "annotations": configuration},
            }))

    def read_metrics(self, ids):
        if self.api.name == "micropod-local":
            return self.api.read_metrics(ids)
        payload = base64.b64encode(json.dumps(ids).encode()).decode()
        try:
            with (
                self.telemetry.operation("provider.sample")
                if self.telemetry
                else nullcontext()
            ):
                mode = "micropod" if engine_env(self.api.name) else "docker"
                reply = self.api.execute(
                    self.instance,
                    f"echo {payload} | base64 -d | python3 {self.metrics_worker} {mode}",
                    timeout=8,
                )
        except hosted.ProviderError as err:
            raise OSError(str(err)) from err
        return json.loads(reply)

    def read_logs(self, container_id):
        if not re.fullmatch("[a-f0-9]{64}", container_id):
            raise ValueError("invalid container ID")
        command = (
            engine_env(self.api.name)
            + f"bash -o pipefail -c 'docker logs --tail 100 {container_id} 2>&1 | tail -c 65536'"
        )
        try:
            return self.api.execute(self.instance, command, timeout=6)
        except hosted.ProviderError as err:
            raise OSError("Worker logs unavailable") from err

    def status(self, kind, obj, status):
        meta = obj["metadata"]
        args = ["-n", self.ns] if kind == "pod" else []
        patch = {
            "metadata": {
                "uid": meta["uid"],
                "resourceVersion": meta["resourceVersion"],
            },
            "status": status,
        }
        return self.mutate(
            *args,
            "patch",
            kind,
            meta["name"],
            "--subresource=status",
            "--type=strategic" if kind == "node" else "--type=merge",
            "-p",
            json.dumps(patch),
        )

    def observe(self, desired, origins=None):
        telemetry = self.telemetry
        if not telemetry:
            return self.dispatch(desired)
        from opentelemetry import trace

        origins = origins or {}
        contexts = {}
        for parent in sorted(set(origins.values())):
            ctx = telemetry.propagator.extract({"traceparent": parent})
            if trace.get_current_span(ctx).get_span_context().is_valid:
                contexts[parent] = ctx
        links = (
            [
                trace.Link(trace.get_current_span(ctx).get_span_context())
                for ctx in contexts.values()
            ]
            if len(contexts) > 1
            else []
        )
        current = trace.get_current_span().get_span_context()
        if len(contexts) == 1 and current.is_valid:
            links.append(trace.Link(current))
        with (
            telemetry.operation(
                "provider.exec",
                context=next(iter(contexts.values())) if len(contexts) == 1 else None,
                links=links,
                attributes={"paprika.pods.desired": len(desired)},
            ) as dispatch,
            ExitStack() as handoffs,
        ):
            carriers = {}
            for parent, ctx in contexts.items():
                if len(contexts) == 1:
                    carriers[parent] = telemetry.headers().get("traceparent")
                else:
                    # A mixed snapshot needs separate node spans for each originating rollout.
                    span = telemetry.tracer.start_span(
                        "node.dispatch",
                        context=ctx,
                        links=[trace.Link(dispatch.get_span_context())],
                        attributes=telemetry.scope,
                    )
                    handoffs.callback(span.end)
                    carrier = {}
                    telemetry.propagator.inject(
                        carrier, context=trace.set_span_in_context(span)
                    )
                    carriers[parent] = carrier.get("traceparent")
            return self.dispatch(
                desired,
                {
                    uid: carriers[parent]
                    for uid, parent in origins.items()
                    if uid in desired and carriers.get(parent)
                },
            )

    def dispatch(self, desired, probes=None):
        snapshot = {"pool": self.uid, "sequence": time.time_ns(), "pods": desired}
        if getattr(self, "storage", False) is True:
            snapshot["storage"] = True
        if self.telemetry:
            snapshot.update(self.telemetry.headers())
            if probes:
                snapshot["probeTraceparents"] = probes
        payload = base64.b64encode(json.dumps(snapshot).encode()).decode()
        transport = "local" if self.api.name == "micropod-local" else "http"
        with (self.telemetry.operation("provider.exec." + transport) if self.telemetry else nullcontext()) as request:
            try:
                response = self.api.execute(
                    self.instance,
                    f"echo {payload} | base64 -d | {engine_env(self.api.name)}python3 {self.worker}",
                )
            except (hosted.ProviderError, SailHTTPError, BoatHTTPError) as err:
                if request:
                    request.set_attribute("http.response.status_code", err.status)
                raise
        with self.telemetry.operation("provider.exec.decode") if self.telemetry else nullcontext():
            try:
                result = json.loads(response)
            except (json.JSONDecodeError, TypeError) as err:
                raise RuntimeError("invalid worker response JSON") from err
            if (
                not isinstance(result, dict)
                or result.get("hostname") != self.hostname
                or result.get("sequence") != snapshot["sequence"]
                or not isinstance(result.get("pods"), dict)
                or result["pods"].keys() != desired.keys()
                or not all(valid_observation(obs) for obs in result["pods"].values())
            ):
                raise RuntimeError("worker response identity or inventory mismatch")
        parent = snapshot.get("traceparent")
        if parent and result.get("traceparent") == parent:
            self.telemetry.runtime_events(result.get("runtimeEvents", []), parent, probes or {})
        return result

    def watch_pods(self, stopped, changed):
        # Watches only wake reconciliation. The full list in sync remains the
        # inventory fence for destructive operations, including after reconnect.
        query = urlencode({
            "fieldSelector": "spec.nodeName=" + self.node,
            "watch": "true", "resourceVersion": "0", "timeoutSeconds": "55",
        })
        path = f"/api/v1/namespaces/{self.ns}/pods?{query}"
        while not stopped.is_set():
            try:
                with subprocess.Popen(
                    [*self.kube[:-1], "--request-timeout=60s", "get", "--raw", path],
                    stdout=subprocess.PIPE, text=True,
                ) as watch:
                    with self.pod_watch_lock:
                        self.pod_watch_process = watch
                    seen = {}
                    try:
                        while not stopped.is_set():
                            line = watch.stdout.readline()
                            if not line:
                                break
                            event = json.loads(line)
                            if event["type"] == "ERROR":
                                break
                            if pod_event_changed(seen, event):
                                changed.set()
                    finally:
                        with self.pod_watch_lock:
                            self.pod_watch_process = None
                            if watch.poll() is None:
                                watch.terminate()
            except (OSError, ValueError, KeyError) as err:
                print(f"Pod watch restarted: {type(err).__name__}", flush=True)
            stopped.wait(1)

    def resolve_claim(self, name):
        def object_for(kind, object_name, namespaced=False):
            if not re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,252}", object_name):
                raise ValueError("invalid storage object name")
            namespace = ["-n", self.ns] if namespaced else []
            raw = self.k(*namespace, "get", kind, object_name, "--ignore-not-found", "-o", "json")
            return json.loads(raw) if raw.strip() else {}

        claim = object_for("pvc", name, namespaced=True)
        spec = claim.get("spec", {})
        if claim.get("status", {}).get("phase") != "Bound" or not spec.get("volumeName"):
            raise StoragePending("waiting for the volume claim to bind")
        if spec.get("storageClassName") != LOCAL_STORAGE_CLASS or spec.get("volumeMode", "Filesystem") != "Filesystem":
            raise ValueError("only Micropod local filesystem claims are supported")
        pv = object_for("pv", spec["volumeName"])
        pv_spec = pv.get("spec", {})
        claim_ref = pv_spec.get("claimRef", {})
        csi = pv_spec.get("csi", {})
        identity = "pv", pv.get("metadata", {}).get("uid", "")
        attributes = csi.get("volumeAttributes", {})
        if pv.get("metadata", {}).get("annotations", {}).get("compute.paprika.io/storage-worker") == self.uid:
            if attributes != {"claimUID": claim["metadata"]["uid"]}:
                raise StoragePending("the managed disk identity does not match the claim")
            identity = "claim", claim["metadata"]["uid"]
        elif attributes:
            raise ValueError("unsupported volume attributes")
        if (
            pv.get("status", {}).get("phase") != "Bound"
            or (claim_ref.get("namespace"), claim_ref.get("name"), claim_ref.get("uid"))
            != (self.ns, name, claim["metadata"]["uid"])
            or pv_spec.get("storageClassName") != LOCAL_STORAGE_CLASS
            or pv_spec.get("persistentVolumeReclaimPolicy") != "Retain"
            or pv_spec.get("accessModes") != ["ReadWriteOnce"]
            or pv_spec.get("volumeMode", "Filesystem") != "Filesystem"
            or pv_spec.get("nodeAffinity") != storage_node_affinity(self.node)
            or set(csi) - {"driver", "volumeHandle", "readOnly", "fsType", "volumeAttributes"}
            or csi.get("driver") != LOCAL_STORAGE_DRIVER
            or csi.get("fsType", "ext4") != "ext4"
        ):
            raise StoragePending("waiting for a retained Micropod volume bound to this claim and worker")
        return {
            "volume": csi.get("volumeHandle", ""),
            identity[0]: identity[1],
            "namespace": self.ns_uid,
            "minBytes": storage_bytes(pv_spec.get("capacity", {}).get("storage")),
            **({"readOnly": True} if csi.get("readOnly") else {}),
        }

    def provision_local_claims(self):
        raw = self.k("-n", self.ns, "get", "pvc", "-l", f"{ROLE}={self.node}", "-o", "json")
        for claim in json.loads(raw)["items"]:
            spec, meta = claim["spec"], claim["metadata"]
            if (
                meta.get("deletionTimestamp") or not worker.UID.fullmatch(meta["uid"])
                or claim.get("status", {}).get("phase") != "Pending"
                or spec.get("volumeName") or spec.get("storageClassName") != LOCAL_STORAGE_CLASS
                or spec.get("volumeMode", "Filesystem") != "Filesystem" or spec.get("accessModes") != ["ReadWriteOnce"]
                or any(spec.get(key) for key in ("selector", "dataSource", "dataSourceRef"))
            ):
                continue
            quantity = spec.get("resources", {}).get("requests", {}).get("storage")
            try:
                size = storage_bytes(quantity)
            except ValueError:
                continue
            uid = meta["uid"]
            volume = "paprika-pvc-" + uid
            args = [
                "docker", "volume", "create",
                "--label", f"{worker.VOLUME_BYTES}={size}",
                "--label", f"io.paprika.claim-uid={uid}",
                "--label", f"io.paprika.namespace-uid={self.ns_uid}",
                *(f"--label={key}={value}" for key, value in worker.VOLUME_OWNER.items()),
                volume,
            ]
            try:
                if self.api.name == "micropod-local":
                    result = self.api.run(*args)
                else:
                    result = self.api.execute(self.instance, engine_env(self.api.name) + shlex.join(args), timeout=30)
                if result.strip() != volume:
                    raise RuntimeError("invalid disk provisioning receipt")
            except (OSError, RuntimeError, hosted.ProviderError):
                print("Persistent claim storage provisioning deferred", flush=True)
                continue
            self.mutate("apply", "--server-side", "--field-manager=paprika-micropod-storage", "-f", "-", data={
                "apiVersion": "v1", "kind": "PersistentVolume",
                "metadata": {"name": "micropod-" + uid, "annotations": {"compute.paprika.io/storage-worker": self.uid}},
                "spec": {
                    "capacity": {"storage": quantity}, "accessModes": ["ReadWriteOnce"],
                    "volumeMode": "Filesystem", "storageClassName": LOCAL_STORAGE_CLASS,
                    "persistentVolumeReclaimPolicy": "Retain",
                    "claimRef": {"namespace": self.ns, "name": meta["name"], "uid": uid},
                    "nodeAffinity": storage_node_affinity(self.node),
                    "csi": {"driver": LOCAL_STORAGE_DRIVER, "volumeHandle": volume, "fsType": "ext4",
                            "volumeAttributes": {"claimUID": uid}},
                },
            })

    def stop_pod_watch(self):
        with self.pod_watch_lock:
            if self.pod_watch_process is not None:
                self.pod_watch_process.terminate()

    def reconcile_until_stopped(self, stopped):
        changed = threading.Event()
        watcher = threading.Thread(target=self.watch_pods, args=(stopped, changed), daemon=True)
        watcher.start()
        failures = 0
        try:
            while not stopped.is_set():
                changed.clear()
                try:
                    with (
                        self.telemetry.operation("node.reconcile")
                        if self.telemetry
                        else nullcontext()
                    ):
                        self.sync()
                    failures = 0
                except (
                    subprocess.CalledProcessError,
                    OSError,
                    hosted.ProviderError,
                    json.JSONDecodeError,
                    RuntimeError,
                ) as err:
                    failures += 1
                    print(f"Reconcile failed ({type(err).__name__})", flush=True)
                    if failures >= FAILURES_BEFORE_UNKNOWN:
                        try:
                            self.publish_unreachable()
                        except (subprocess.CalledProcessError, OSError, ValueError, RuntimeError):
                            print("Worker health update unavailable", flush=True)
                pending = tuple(self.pending_trace_parents.values()) if self.telemetry else ()
                wait_started = time.time_ns() if pending else 0
                event_received = changed.wait(3)
                if pending and not stopped.is_set():
                    self.telemetry.record_intervals(
                        pending,
                        (("node.await_reconcile", wait_started, time.time_ns()),),
                        attributes={"paprika.reconcile.wake": "pod_watch" if event_received else "timer"},
                    )
        finally:
            stopped.set()
            self.stop_pod_watch()
            watcher.join(timeout=2)

    def publish_unreachable(self):
        node = json.loads(self.k("get", "node", self.node, "-o", "json"))
        if node["metadata"]["uid"] != self.uid:
            return
        ready = next((c for c in node.get("status", {}).get("conditions", [])
                      if c["type"] == "Ready"), {})
        if ready.get("status") != "Unknown":
            stamp = now()
            self.status("node", node, {"conditions": [{
                "type": "Ready", "status": "Unknown",
                "reason": "WorkerObservationFailed",
                "message": "Repeated worker reconciliation failures",
                "lastHeartbeatTime": stamp, "lastTransitionTime": stamp,
            }]})

    def close(self, *, drain):
        try:
            if drain:
                self.observe({})
                self.metrics.bind({}, {})
                if self.telemetry:
                    self.telemetry.metrics.force_flush(timeout_millis=4000)
        finally:
            for span in self.direct_traces.values():
                span.end()
            self.metrics.close()
            if self.telemetry:
                self.telemetry.close()

    def sync(self):
        started = time.time_ns() if self.telemetry else 0
        node = json.loads(self.k("get", "node", self.node, "-o", "json"))
        if node["metadata"]["uid"] != self.uid:
            self.metrics.close()
            raise RuntimeError("Node UID changed")
        ns = json.loads(self.k("get", "ns", self.ns, "-o", "json"))
        if ns["metadata"]["uid"] != self.ns_uid:
            self.metrics.close()
            raise RuntimeError("namespace UID changed")
        if self.storage is True:
            self.provision_local_claims()
        checked_identity = time.time_ns() if self.telemetry else 0
        raw = self.k(
            "-n",
            self.ns,
            "get",
            "pods",
            "--field-selector",
            "spec.nodeName=" + self.node,
            "-o",
            "json",
        )
        listed = time.time_ns() if self.telemetry else 0
        desired, objects, terminating = {}, {}, []
        build_profile = self.build_profile if self.build_profile in worker.BUILD_LIMITS else ""
        for pod in json.loads(raw)["items"]:
            if pod["metadata"].get("deletionTimestamp"):
                terminating.append(pod["metadata"])
                continue
            terminal = pod.get("status", {}).get("phase") in ("Failed", "Succeeded")
            if terminal and not (build_profile and pod["spec"].get("restartPolicy") == "Never"):
                continue
            try:
                spec = contract(pod, self.node, build_profile, self.ns_uid,
                                self.resolve_claim if self.storage is True else None)
                if terminal:
                    spec["retain"] = True
                desired[pod["metadata"]["uid"]] = spec
            except ValueError as err:
                reason = "StoragePending" if isinstance(err, StoragePending) else "UnsupportedPodSpec"
                if not terminal and pod.get("status", {}).get("reason") != reason:
                    self.status(
                        "pod",
                        pod,
                        {
                            "phase": "Pending",
                            "reason": reason,
                            "message": str(err),
                        },
                    )
                continue
            objects[pod["metadata"]["uid"]] = pod
        origins = {}
        if self.telemetry:
            for uid in self.direct_traces.keys() - objects.keys():
                self.direct_traces.pop(uid).end()
            new = {
                uid: pod
                for uid, pod in self.telemetry.track_schedule(objects).items()
                if uid not in self.pending_trace_parents
                and not desired[uid].get("retain")
                and not any(
                    c.get("ready")
                    for c in pod.get("status", {}).get("containerStatuses", [])
                )
            }
            if new:
                lookup_started = time.time_ns()
                parents = worker_telemetry.release_parents(self.k, self.ns, new)
                for uid in new.keys() - parents.keys():
                    span, parent = self.telemetry.begin_direct_pod_trace(uid, started)
                    self.direct_traces[uid] = span
                    parents[uid] = parent
                self.telemetry.record_intervals(
                    parents.values(),
                    (
                        ("node.verify_identity", started, checked_identity),
                        ("node.list_assigned_pods", checked_identity, listed),
                        ("node.resolve_release", lookup_started, time.time_ns()),
                    ),
                )
                self.pending_trace_parents.update(parents)
            origins = {
                uid: parent
                for uid, parent in self.pending_trace_parents.items()
                if uid in objects
            }
            reply = self.observe(desired, origins)
            self.pending_trace_parents = dict(origins)
        else:
            reply = self.observe(desired)
        self.metrics.bind(objects, reply["pods"])
        # A kubelet normally completes graceful Pod deletion. Here the worker's empty inventory is the fence.
        for meta in terminating:
            self.mutate(
                "delete",
                "--raw",
                f"/api/v1/namespaces/{self.ns}/pods/{meta['name']}",
                "-f",
                "-",
                data={
                    "apiVersion": "v1",
                    "kind": "DeleteOptions",
                    "gracePeriodSeconds": 0,
                    "preconditions": {"uid": meta["uid"]},
                },
            )
        stamp = now()
        ready = next(
            (
                c
                for c in node.get("status", {}).get("conditions", [])
                if c["type"] == "Ready"
            ),
            {},
        )
        cap = {"pods": str(MAX_PODS), "cpu": f"{100 * MAX_PODS}m", "memory": f"{32 * MAX_PODS}Mi"}
        if build_profile:
            cap["cpu"], cap["memory"] = worker.BUILD_LIMITS[build_profile]
        heartbeat = ready.get("lastHeartbeatTime")
        node_status = node.get("status", {})
        if (
            ready.get("status") != "True" or not heartbeat
            or node_status.get("allocatable") != cap
            or node_metrics.milliseconds(stamp) - node_metrics.milliseconds(heartbeat) >= HEARTBEAT_SECONDS * 1000
        ):
            heartbeat_started = time.time_ns() if origins else 0
            self.status(
                "node",
                node,
                {
                    "capacity": cap,
                    "allocatable": cap,
                    "conditions": [
                        {
                            "type": "Ready",
                            "status": "True",
                            "lastHeartbeatTime": stamp,
                            "lastTransitionTime": ready.get("lastTransitionTime", stamp)
                            if ready.get("status") == "True"
                            else stamp,
                            "reason": "DockerWorkerObserved",
                            "message": "Worker container inventory reconciled",
                        }
                    ],
                },
            )
            if origins:
                self.telemetry.record_intervals(
                    origins.values(), (("node.publish_heartbeat", heartbeat_started, time.time_ns()),)
                )
        for uid, obs in reply["pods"].items():
            pod = objects[uid]
            if desired[uid].get("retain"):
                continue
            ready = "True" if obs["ready"] else "False"
            flags = {
                "PodScheduled": "True",
                "Initialized": "True",
                "ContainersReady": ready,
                "Ready": ready,
            }
            old = pod.get("status", {})
            conditions = [
                c
                for c in old.get("conditions", [])
                if c["type"] not in flags and c["type"] != FIRST_READY
            ]
            origin = origins.get(uid)
            if origin:
                trace_id = origin.split("-")[1]
                previous_trace = next((c for c in conditions if c["type"] == TRACE_CONDITION), None)
                if previous_trace is None or previous_trace.get("message") != trace_id:
                    conditions = [c for c in conditions if c["type"] != TRACE_CONDITION]
                    conditions.append({"type": TRACE_CONDITION, "status": "True",
                                       "reason": "ProvisioningTrace", "message": trace_id,
                                       "lastTransitionTime": stamp})
            first, provisioning_seconds = first_readiness(pod, obs["ready"], stamp)
            if first:
                conditions.append(first)
            for key, value in flags.items():
                before = next(
                    (c for c in old.get("conditions", []) if c["type"] == key), {}
                )
                conditions.append(
                    {
                        **(before if before.get("status") == value else {}),
                        "type": key,
                        "status": value,
                        "lastTransitionTime": before.get("lastTransitionTime", stamp)
                        if before.get("status") == value
                        else stamp,
                    }
                )
            c = pod["spec"]["containers"][0]
            previous = next(
                (s for s in old.get("containerStatuses", []) if s["name"] == c["name"]),
                {},
            )
            # Kubernetes serializes metav1.Time with whole-second precision.
            state = {}
            for phase, fields in obs["state"].items():
                state[phase] = {
                    k: (
                        v[:19] + "Z"
                        if k in ("startedAt", "finishedAt") and v.endswith("Z")
                        else v
                    )
                    for k, v in fields.items()
                }
            states = [
                {
                    "name": c["name"],
                    "image": c["image"],
                    "imageID": obs["imageID"],
                    "containerID": "docker://" + obs["id"] if obs["id"] else "",
                    "ready": obs["ready"],
                    "started": "running" in obs["state"],
                    "restartCount": observed_restart_count(previous, obs),
                    "state": state,
                }
            ]
            phase = "Pending" if "waiting" in obs["state"] else "Running"
            if desired[uid].get("build") and "terminated" in obs["state"]:
                phase = "Succeeded" if obs["state"]["terminated"]["exitCode"] == 0 else "Failed"
            # The API adds fields such as lastState and can omit empty containerID.
            same_container = all(
                previous.get(key, "" if key == "containerID" else None) == value
                for key, value in states[0].items()
            )
            if (
                old.get("phase") == phase
                and old.get("startTime")
                and same_container
                and {c["type"]: c for c in conditions}
                == {c["type"]: c for c in old.get("conditions", [])}
            ):
                if self.telemetry:
                    if obs["ready"]:
                        self.pending_trace_parents.pop(uid, None)
                    self.telemetry.pod_status.add(
                        1, {**self.telemetry.scope, "decision": "unchanged"}
                    )
                continue
            with (
                self.telemetry.operation(
                    "node.pod.publish_status",
                    context=self.telemetry.propagator.extract({"traceparent": origin}) if origin else None,
                    attributes={"k8s.pod.uid": uid, "paprika.pod.ready": obs["ready"]},
                )
                if self.telemetry
                else nullcontext()
            ) as publish:
                patched = self.status(
                    "pod",
                    pod,
                    {
                        "phase": phase,
                        "startTime": old.get("startTime", stamp),
                        "containerStatuses": states,
                        "conditions": conditions,
                    },
                )
                if publish:
                    publish.set_attribute("paprika.pod.status_write", "patched" if patched else "stale")
                    publish.set_attribute("paprika.pod.readiness", "ready" if obs["ready"] else "pending")
            if self.telemetry:
                if patched and (obs["ready"] or phase in ("Succeeded", "Failed")):
                    self.pending_trace_parents.pop(uid, None)
                    if uid in self.direct_traces:
                        self.direct_traces.pop(uid).end()
                if patched and provisioning_seconds is not None:
                    self.telemetry.record_provisioning(
                        "pod_created_to_ready", provisioning_seconds
                    )
                self.telemetry.pod_status.add(
                    1,
                    {**self.telemetry.scope, "decision": "patched" if patched else "stale"},
                )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for field in ("kubeconfig", "context", "namespace", "node", "instance"):
        parser.add_argument("--" + field, required=True)
    parser.add_argument(
        "--metrics-port",
        type=int,
        default=0,
        help="Loopback port for /stats/summary and /stats/stream (default chooses a free port)",
    )
    parser.add_argument(
        "--metrics-url-file", type=Path, help="Write the bound local URL after startup"
    )
    parser.add_argument("--provider", choices=("agent37", "sail", "boat", "micropod-local"), default="agent37")
    parser.add_argument("--local-state-dir", type=Path)
    parser.add_argument(
        "--drain-on-exit",
        action="store_true",
        help="Remove owned containers at shutdown when tearing down a disposable worker",
    )
    args = parser.parse_args()
    if args.provider == "micropod-local":
        from local_micropod import LocalMicropod

        if not args.local_state_dir:
            parser.error("--local-state-dir is required for the local Micropod worker")
        api = LocalMicropod(args.local_state_dir)
    else:
        api = provider_client(args.provider)
    ctl = Controller(args, api)
    try:
        with (
            ctl.telemetry.operation(
                "node.register", context=ctl.telemetry.inherited_context()
            )
            if ctl.telemetry
            else nullcontext()
        ):
            ctl.setup()
    except BaseException:
        if ctl.telemetry:
            ctl.telemetry.close()
        raise

    def stop(_signum, _frame):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, stop)
    stopped = threading.Event()
    http = node_metrics.serve(ctl.metrics, args.metrics_port, read_logs=ctl.read_logs)
    sampler = threading.Thread(
        target=ctl.metrics.sample, args=(ctl.read_metrics, stopped,
            (lambda: api.vm_status(ctl.instance)) if api.name in ("boat", "sail", "agent37") else None), daemon=True
    )
    try:
        sampler.start()
        url = f"http://127.0.0.1:{http.server_port}"
        if args.metrics_url_file:
            args.metrics_url_file.write_text(url + "\n")
        print(f"Node metrics {url}/stats/stream", flush=True)
        ctl.reconcile_until_stopped(stopped)
    except KeyboardInterrupt:
        pass
    finally:
        stopped.set()
        http.shutdown()
        http.server_close()
        ctl.close(drain=args.drain_on_exit)
