#!/usr/bin/env python3
"""Project Pods bound by the central Kubernetes scheduler onto one provider-backed container worker."""

import argparse
import base64
import datetime
import importlib.util
import json
import os
import signal
import subprocess
import threading
import time
from contextlib import ExitStack, nullcontext
from pathlib import Path
from urllib.parse import urlencode

import node_metrics
import worker
import worker_telemetry
from guest_metrics import SOCKET
from sail_provider import Sail

HERE = Path(__file__).resolve().parent
loader = importlib.util.spec_from_file_location(
    "hosted_agent37", HERE.parent / "agent37-e2e.py"
)
hosted = importlib.util.module_from_spec(loader)
loader.loader.exec_module(hosted)
ROLE = "compute.paprika.io/worker"
FIRST_READY = "compute.paprika.io/FirstReady"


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
    if provider == "sail":
        return Sail(os.environ.get("SAIL_API_KEY"))
    if provider == "agent37":
        return hosted.Agent37(os.environ["AGENT37_API_KEY"])
    raise ValueError("unknown worker provider")


def engine_env(provider="agent37"):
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


def contract(pod, node):
    spec = pod["spec"]
    if (
        spec.get("nodeName") != node
        or spec.get("nodeSelector") != {ROLE: node}
        or spec.get("automountServiceAccountToken") is not False
        or spec.get("restartPolicy") != "Always"
        or spec.get("volumes")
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
    if c.get("resources", {}).get("limits") != {"cpu": "100m", "memory": "32Mi"}:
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
        env[var["name"]] = var.get("value", "")
    desired = {
        "image": c["image"],
        "pullPolicy": c.get("imagePullPolicy", "IfNotPresent"),
        "grace": spec.get("terminationGracePeriodSeconds", 30),
        "command": c.get("command", []),
        "args": c.get("args", []),
        "env": env,
        "probe": 8080 if probe else None,
    }
    if any("$(" in v for v in [*desired["command"], *desired["args"], *env.values()]):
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
        self.pod_watch_lock = threading.Lock()
        self.pod_watch_process = None
        self.pending_trace_parents = {}
        self.telemetry = worker_telemetry.configure(
            "paprika-node", api.name, self.node, self.ns
        )

    def k(self, *args, data=None):
        return subprocess.check_output(
            [*self.kube, *args],
            input=None if data is None else json.dumps(data),
            text=True,
        )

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
                    },
                    "annotations": bindings,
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
        for source, dest in (
            ("worker.py", self.worker),
            ("guest_metrics.py", self.metrics_worker),
        ):
            program = base64.b64encode((HERE / source).read_bytes()).decode()
            self.api.execute(
                self.instance,
                "umask 077 && install -d -m 700 /var/lib/paprika-docker-worker && "
                f"echo {program} | base64 -d > {dest}.tmp && mv {dest}.tmp {dest}",
            )
        if engine_env(self.api.name):
            identity = self.api.execute(
                self.instance,
                engine_env(self.api.name)
                + "docker version --format '{{.Server.Platform.Name}}'",
            )
            if identity.strip() != "Micropod":
                raise RuntimeError("configured Micropod engine did not identify itself")

    def read_metrics(self, ids):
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
        self.k(
            *args,
            "patch",
            kind,
            meta["name"],
            "--subresource=status",
            "--type=merge",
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
        if self.telemetry:
            snapshot.update(self.telemetry.headers())
            if probes:
                snapshot["probeTraceparents"] = probes
        payload = base64.b64encode(json.dumps(snapshot).encode()).decode()
        with self.telemetry.operation("provider.exec.http") if self.telemetry else nullcontext():
            response = self.api.execute(
                self.instance,
                f"echo {payload} | base64 -d | {engine_env(self.api.name)}python3 {self.worker}",
            )
        with self.telemetry.operation("provider.exec.decode") if self.telemetry else nullcontext():
            result = json.loads(response)
        if (
            result.get("hostname") != self.hostname
            or result.get("sequence") != snapshot["sequence"]
            or result.get("pods", {}).keys() != desired.keys()
        ):
            raise RuntimeError("worker response identity or inventory mismatch")
        parent = snapshot.get("traceparent")
        if parent and result.get("traceparent") == parent:
            self.telemetry.runtime_events(result.get("runtimeEvents", []), parent)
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

    def stop_pod_watch(self):
        with self.pod_watch_lock:
            if self.pod_watch_process is not None:
                self.pod_watch_process.terminate()

    def reconcile_until_stopped(self, stopped):
        changed = threading.Event()
        watcher = threading.Thread(target=self.watch_pods, args=(stopped, changed), daemon=True)
        watcher.start()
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
                except (
                    subprocess.CalledProcessError,
                    OSError,
                    hosted.ProviderError,
                    RuntimeError,
                ) as err:
                    print("Reconcile failed:", err, flush=True)
                changed.wait(3)
        finally:
            stopped.set()
            self.stop_pod_watch()
            watcher.join(timeout=2)

    def sync(self):
        node = json.loads(self.k("get", "node", self.node, "-o", "json"))
        if node["metadata"]["uid"] != self.uid:
            self.metrics.close()
            raise RuntimeError("Node UID changed")
        ns = json.loads(self.k("get", "ns", self.ns, "-o", "json"))
        if ns["metadata"]["uid"] != self.ns_uid:
            self.metrics.close()
            raise RuntimeError("namespace UID changed")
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
        desired, objects, terminating = {}, {}, []
        for pod in json.loads(raw)["items"]:
            if pod["metadata"].get("deletionTimestamp"):
                terminating.append(pod["metadata"])
                continue
            if pod.get("status", {}).get("phase") in ("Failed", "Succeeded"):
                continue
            try:
                desired[pod["metadata"]["uid"]] = contract(pod, self.node)
            except ValueError as err:
                if pod.get("status", {}).get("reason") != "UnsupportedPodSpec":
                    self.status(
                        "pod",
                        pod,
                        {
                            "phase": "Pending",
                            "reason": "UnsupportedPodSpec",
                            "message": str(err),
                        },
                    )
                continue
            objects[pod["metadata"]["uid"]] = pod
        origins = {}
        if self.telemetry:
            new = {
                uid: pod
                for uid, pod in self.telemetry.track_schedule(objects).items()
                if uid not in self.pending_trace_parents
                and not any(
                    c.get("ready")
                    for c in pod.get("status", {}).get("containerStatuses", [])
                )
            }
            if new:
                self.pending_trace_parents.update(
                    worker_telemetry.release_parents(self.k, self.ns, new)
                )
            origins = {
                uid: parent
                for uid, parent in self.pending_trace_parents.items()
                if uid in objects
            }
            reply = self.observe(desired, origins)
            self.pending_trace_parents = {
                uid: parent
                for uid, parent in origins.items()
                if not reply["pods"][uid]["ready"]
            }
        else:
            reply = self.observe(desired)
        self.metrics.bind(objects, reply["pods"])
        # A kubelet normally completes graceful Pod deletion. Here the worker's empty inventory is the fence.
        for meta in terminating:
            self.k(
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
        cap = {"pods": "12", "cpu": "1200m", "memory": "384Mi"}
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
        for uid, obs in reply["pods"].items():
            pod = objects[uid]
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
                    self.telemetry.pod_status.add(
                        1, {**self.telemetry.scope, "decision": "unchanged"}
                    )
                continue
            origin = origins.get(uid)
            with (
                self.telemetry.operation(
                    "node.pod.publish_status",
                    context=self.telemetry.propagator.extract({"traceparent": origin}) if origin else None,
                    attributes={"k8s.pod.uid": uid, "paprika.pod.ready": obs["ready"]},
                )
                if self.telemetry
                else nullcontext()
            ):
                self.status(
                    "pod",
                    pod,
                    {
                        "phase": phase,
                        "startTime": old.get("startTime", stamp),
                        "containerStatuses": states,
                        "conditions": conditions,
                    },
                )
            if self.telemetry:
                if provisioning_seconds is not None:
                    self.telemetry.record_provisioning(
                        "pod_created_to_ready", provisioning_seconds
                    )
                self.telemetry.pod_status.add(
                    1, {**self.telemetry.scope, "decision": "patched"}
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
    parser.add_argument("--provider", choices=("agent37", "sail"), default="agent37")
    args = parser.parse_args()
    ctl = Controller(args, provider_client(args.provider))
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
    http = node_metrics.serve(ctl.metrics, args.metrics_port)
    sampler = threading.Thread(
        target=ctl.metrics.sample, args=(ctl.read_metrics, stopped), daemon=True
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
        try:
            ctl.observe({})
            ctl.metrics.bind({}, {})
            if ctl.telemetry:
                ctl.telemetry.metrics.force_flush(timeout_millis=4000)
        finally:
            ctl.metrics.close()
            if ctl.telemetry:
                ctl.telemetry.close()
