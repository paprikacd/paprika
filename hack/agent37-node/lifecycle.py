#!/usr/bin/env python3
"""Exercise the running Paprika operator and verify the workload against its Kubernetes API."""

import argparse
import base64
import json
import os
import re
import subprocess
import time
from contextlib import nullcontext
from functools import partial
from itertools import pairwise
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

import worker
import worker_telemetry
from controller import ROLE, engine_env, provider_client

APP = "lifecycle-web"
IMAGE = worker.SAMPLE_IMAGE
NODE = "paprika-agent37"
NS = "paprika-lifecycle"
GROUP = ".pipelines.paprika.io"


def bundle(version, replicas, node=NODE):
    labels = {"app.kubernetes.io/name": APP}
    container = {
        "name": "web",
        "image": IMAGE,
        "command": [
            "sh",
            "-ec",
            'echo "$VERSION" > /tmp/index.html; exec httpd -f -p 8080 -h /tmp',
        ],
        "env": [{"name": "VERSION", "value": version}],
        "ports": [{"containerPort": 8080}],
        "readinessProbe": {
            "httpGet": {"path": "/", "port": 8080},
            "periodSeconds": 3,
            "timeoutSeconds": 2,
            "failureThreshold": 1,
        },
        "resources": {
            "requests": {"cpu": "5m", "memory": "4Mi"},
            "limits": {"cpu": "100m", "memory": "32Mi"},
        },
        "securityContext": {
            "allowPrivilegeEscalation": False,
            "runAsNonRoot": True,
            "runAsUser": 65532,
            "capabilities": {"drop": ["ALL"]},
        },
    }
    return {
        "apiVersion": "apps/v1",
        "kind": "Deployment",
        "metadata": {"name": APP, "namespace": NS},
        "spec": {
            "replicas": replicas,
            "selector": {"matchLabels": labels},
            "template": {
                "metadata": {"labels": labels},
                "spec": {
                    "nodeSelector": {ROLE: node},
                    "tolerations": [
                        {
                            "key": ROLE,
                            "operator": "Equal",
                            "value": node,
                            "effect": "NoSchedule",
                        }
                    ],
                    "automountServiceAccountToken": False,
                    "terminationGracePeriodSeconds": 1,
                    "securityContext": {"seccompProfile": {"type": "RuntimeDefault"}},
                    "containers": [container],
                },
            },
        },
    }


def until(description, observe, timeout=240):
    end = time.monotonic() + timeout
    while True:
        result = observe()
        if result:
            return result
        if time.monotonic() >= end:
            raise TimeoutError(f"Timed out waiting for {description}")
        time.sleep(2)


def controller_uid(resource):
    return next(
        (
            owner["uid"]
            for owner in resource["metadata"].get("ownerReferences", [])
            if owner.get("controller")
        ),
        None,
    )


def metrics_observation(url, pods, node=NODE, provider="agent37"):
    with urlopen(url + "/stats/stream", timeout=8) as response:
        frame = json.loads(response.readline(65536))
    summary = frame["summary"]
    if (
        not summary
        or summary["node"]["nodeName"] != node
        or frame["runningPods"] != len(pods)
    ):
        return None
    measured = {p["podRef"]["uid"] for p in summary["pods"]}
    expected = {p["uid"] for p in pods}
    if not measured <= expected:
        return None
    if (engine_env(provider) or os.environ.get("PAPRIKA_NODE_OTLP_ENDPOINT")) and (
        frame["status"] != "ok"
        or measured != expected
        or (
            expected
            and frame["podSource"]
            != ("micropod" if engine_env(provider) else "docker-cgroup-v2")
        )
    ):
        return None
    return frame


def run(
    config, context, port, instance, metrics_url=None, provider="agent37", node=NODE
):
    started = time.time()
    telemetry = worker_telemetry.configure("paprika-deployment", provider, node, NS)
    try:
        with (
            telemetry.operation(
                "deployment.lifecycle", context=telemetry.inherited_context()
            )
            if telemetry
            else nullcontext()
        ):
            result = run_steps(
                config, context, port, instance, metrics_url, provider, node, telemetry
            )
            if telemetry:
                result["traceparent"] = telemetry.headers().get("traceparent")
                result["observationWindow"] = {"start": started, "end": time.time()}
            return result
    finally:
        if telemetry:
            telemetry.close()


def run_steps(config, context, port, instance, metrics_url, provider, node, telemetry):
    api = provider_client(provider)

    def kubectl(*args, stdin=None):
        return subprocess.check_output(
            [
                "kubectl",
                "--kubeconfig",
                config,
                "--context",
                context,
                "--request-timeout=20s",
                "-n",
                NS,
                *args,
            ],
            text=True,
            input=stdin,
        )

    def get(kind, name):
        raw = kubectl("get", kind, name, "--ignore-not-found", "-o", "json")
        return json.loads(raw) if raw.strip() else {}

    def items(kind, selector=None):
        args = ["-l", selector] if selector else []
        return json.loads(kubectl("get", kind, *args, "-o", "json"))["items"]

    request_started = None

    def rpc(method, **body):
        nonlocal request_started
        request = Request(
            f"http://127.0.0.1:{port}/paprika.v1.PaprikaService/{method}",
            data=json.dumps(body).encode(),
            headers={
                **(telemetry.headers() if telemetry else {}),
                "Content-Type": "application/json",
                "Connect-Protocol-Version": "1",
            },
        )
        try:
            if method in ("ApplyBundle", "RollbackRelease"):
                request_started = time.monotonic()
            with urlopen(request, timeout=25) as response:
                return json.load(response)
        except HTTPError as error:
            raise RuntimeError(
                f"{method} returned {error.code}: {error.read(2048).decode()}"
            ) from None

    def publish(version, replicas):
        manifest = base64.b64encode(
            json.dumps(bundle(version, replicas, node)).encode()
        ).decode()
        response = rpc("ApplyBundle", namespace=NS, name=APP, manifests=manifest)
        if response.get("blocked"):
            raise RuntimeError(f"ApplyBundle blocked: {response.get('blockReason')}")
        name = response["release"]["name"]
        until(f"Release {name} Complete", lambda: release_phase(name, "Complete"))
        return name

    def release_phase(name, phase):
        status = get("releases" + GROUP, name).get("status", {})
        if status.get("phase") == "Failed":
            raise RuntimeError(f"Release {name} failed: {status.get('conditions')}")
        return status if status.get("phase") == phase else None

    def workload(version, count, allowed_releases):
        deployment = get("deployments.apps", APP)
        if not deployment:
            return
        status, meta = deployment.get("status", {}), deployment["metadata"]
        labels = meta.get("labels", {})
        if (
            labels.get("app.paprika.io/name") != APP
            or labels.get("app.paprika.io/release") not in allowed_releases
        ):
            return
        if (
            status.get("observedGeneration") != meta["generation"]
            or any(
                status.get(key, 0) != count
                for key in (
                    "replicas",
                    "updatedReplicas",
                    "readyReplicas",
                    "availableReplicas",
                )
            )
            or deployment["spec"]["replicas"] != count
        ):
            return
        selector = "app.kubernetes.io/name=" + APP
        owned_sets = {
            rs["metadata"]["uid"]
            for rs in items("replicasets.apps", selector)
            if controller_uid(rs) == meta["uid"]
        }
        pods = [
            p
            for p in items("pods", selector)
            if not p["metadata"].get("deletionTimestamp")
        ]
        if len(pods) != count:
            return
        observed = []
        for pod in pods:
            containers = pod.get("status", {}).get("containerStatuses", [])
            if (
                controller_uid(pod) not in owned_sets
                or len(containers) != 1
                or not containers[0]["ready"]
                or not containers[0].get("containerID")
            ):
                return
            cid = containers[0]["containerID"].removeprefix("docker://")
            if pod["spec"]["nodeName"] != node or not re.fullmatch("[a-f0-9]{64}", cid):
                raise RuntimeError("Pod did not land on the selected provider node")
            body = api.execute(
                instance,
                engine_env(provider)
                + f"docker exec {cid} wget -qO- http://127.0.0.1:8080/",
            ).strip()
            if body != version:
                return
            observed.append(
                {
                    "uid": pod["metadata"]["uid"],
                    "name": pod["metadata"]["name"],
                    "node": pod["spec"]["nodeName"],
                    "replicaSetUID": controller_uid(pod),
                    "containerID": containers[0]["containerID"],
                    "imageID": containers[0]["imageID"],
                    "httpBody": body,
                }
            )
        return {
            "workloadRelease": labels["app.paprika.io/release"],
            "deploymentUID": meta["uid"],
            "generation": meta["generation"],
            "pods": observed,
        }

    observations = []
    for operation, version, count in (
        ("create", "v1", 1),
        ("scale", "v1", 3),
        ("update", "v2", 3),
        ("rollback", "v1", 3),
    ):
        with (
            telemetry.operation("deployment." + operation)
            if telemetry
            else nullcontext()
        ):
            print(f"Checking {operation}: {count} x {version}", flush=True)
            if operation == "rollback":
                name = observations[-1]["release"]
                rpc("RollbackRelease", namespace=NS, name=name)
                rolled_back = until(
                    "rollback", partial(release_phase, name, "RolledBack")
                )
                if rolled_back.get("rolledBackTo") != observations[1]["release"]:
                    raise RuntimeError(
                        f"Unexpected rollback target: {rolled_back.get('rolledBackTo')}"
                    )
            else:
                name = publish(version, count)
            # A rollback applies the earlier snapshot under the requesting release's ownership.
            allowed = (
                {name, observations[1]["release"]}
                if operation == "rollback"
                else {name}
            )
            observed = until(
                f"{count} ready Pods serving {version}",
                partial(workload, version, count, allowed),
            )
            # One client clock from RPC dispatch through confirmation of every replica.
            # Stop before GetApplication, resource sampling, and receipt collection.
            serving_seconds = time.monotonic() - request_started
            observed["requestToServingSeconds"] = serving_seconds
            if telemetry:
                telemetry.record_provisioning("request_to_serving", serving_seconds)
            if operation == "rollback":
                observed["rolledBackTo"] = rolled_back["rolledBackTo"]
            application = rpc("GetApplication", namespace=NS, name=APP)["application"]
            if application["name"] != APP or application["namespace"] != NS:
                raise RuntimeError("Server returned a different Application")
            observed.update(
                operation=operation,
                release=name,
                applicationPhase=application.get("phase"),
            )
            if metrics_url:
                observed["metrics"] = until(
                    "node and assigned Pod metrics",
                    partial(
                        metrics_observation,
                        metrics_url,
                        observed["pods"],
                        node,
                        provider,
                    ),
                )
            if telemetry:
                observed["traceparent"] = telemetry.headers().get("traceparent")
            observations.append(observed)
    verify_transitions(observations)
    # Check namespace contents before teardown so deleting the cluster cannot conceal a leaking finalizer.
    with telemetry.operation("deployment.delete") if telemetry else nullcontext():
        kubectl(
            "delete",
            "applications" + GROUP,
            APP,
            "--cascade=background",
            "--wait=false",
        )
        kinds = [
            "applications" + GROUP,
            "stages" + GROUP,
            "releases" + GROUP,
            "deployments.apps",
            "replicasets.apps",
            "pods",
        ]
        until(
            "application and workload cleanup",
            lambda: all(not items(kind) for kind in kinds),
        )
        node_uid = get("node", node)["metadata"]["uid"]
        remaining = api.execute(
            instance,
            engine_env(provider)
            + "docker ps -aq --filter label="
            + worker.LABEL
            + "="
            + node_uid,
        ).strip()
        if remaining:
            raise RuntimeError(
                "VM still contains owned containers after Application deletion"
            )
        cleanup = {"emptyResourceTypes": kinds, "workerContainersAbsent": True}
        if metrics_url:
            cleanup["metrics"] = until(
                "empty metrics inventory",
                partial(metrics_observation, metrics_url, [], node, provider),
            )
    return {
        "worker": {
            "nodeType": "sandbox",
            "provider": provider,
            "node": node,
            "instanceID": instance,
            "hostname": api.execute(instance, "hostname").strip(),
            "docker": api.execute(
                instance,
                engine_env(provider) + "docker version --format '{{.Server.Version}}'",
            ).strip(),
        },
        "commit": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], text=True
        ).strip(),
        "cluster": {
            "context": context,
            "uid": get("namespace", "kube-system")["metadata"]["uid"],
        },
        "namespace": NS,
        "steps": observations,
        "cleanup": cleanup,
    }


def verify_transitions(steps):
    create, scale, update, rollback = steps
    if len({step["deploymentUID"] for step in steps}) != 1:
        raise RuntimeError("Deployment identity changed")
    generations = [step["generation"] for step in steps]
    if any(a >= b for a, b in pairwise(generations)):
        raise RuntimeError(f"Deployment generations did not advance: {generations}")

    def sets(step):
        return {pod["replicaSetUID"] for pod in step["pods"]}

    if (
        sets(create) != sets(scale)
        or len(sets(scale)) != 1
        or sets(scale) & sets(update)
        or sets(rollback) != sets(scale)
    ):
        raise RuntimeError(
            "ReplicaSet identities do not match scale, template update and rollback"
        )
    if len({create["release"], scale["release"], update["release"]}) != 3:
        raise RuntimeError("Distinct bundles must produce distinct Paprika Releases")

    def identities(step):
        return {(pod["uid"], pod["containerID"]) for pod in step["pods"]}

    if not identities(create) < identities(scale):
        raise RuntimeError("Scaling replaced the original Pod or container")
    for step in steps:
        pods = step["pods"]
        for key in ("uid", "containerID"):
            if len({pod[key] for pod in pods}) != len(pods):
                raise RuntimeError(f"Duplicate {key} in observed replicas")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True)
    parser.add_argument("--context", required=True)
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--instance", required=True)
    parser.add_argument("--provider", choices=("agent37", "sail", "boat"), default="agent37")
    parser.add_argument("--node", default=NODE)
    parser.add_argument("--metrics-url")
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    args.receipt.write_text(
        json.dumps(
            run(
                args.kubeconfig,
                args.context,
                args.port,
                args.instance,
                args.metrics_url,
                args.provider,
                args.node,
            ),
            indent=2,
        )
        + "\n"
    )
