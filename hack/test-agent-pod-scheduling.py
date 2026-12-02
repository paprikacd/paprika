"""Exercise the in-cluster agent and scheduler in a disposable namespace."""
import argparse
import base64
import concurrent.futures
import copy
import json
from pathlib import Path
import subprocess
import time

FIXTURE = Path(__file__).parent / "sandbox-local" / "agent-fixture.yaml"
BUSYBOX = "docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


def wait_for(description, read, predicate, timeout=120):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        item = read()
        if predicate(item):
            return item
        time.sleep(1)
    raise TimeoutError(description)


def check_scheduling(kube, ns, agent_image):
    def create(obj):
        return json.loads(kube("create", "-f", "-", "-o", "json", data=json.dumps(obj)))

    def get_pod(name):
        return json.loads(kube("get", "pod", name, "-n", ns, "-o", "json"))

    def condition(pod, name, status, reason=None):
        return any(c["type"] == name and c["status"] == status and (reason is None or c.get("reason") == reason)
                   for c in pod.get("status", {}).get("conditions", []))

    def ready(name):
        return wait_for(f"{name} never became Ready", lambda: get_pod(name),
                        lambda p: condition(p, "Ready", "True"))

    agent = None
    # Use the same agent command, probes, service account and Pod Role as the console test.
    for document in FIXTURE.read_text().split("\n---\n"):
        obj = json.loads(kube("create", "--dry-run=client", "--validate=false", "-f", "-", "-o", "json", data=document))
        kind = obj["kind"]
        if (kind, obj["metadata"]["name"]) not in {
            ("Pod", "paprika-agent"), ("ServiceAccount", "paprika-agent"),
            ("Role", "agent-apply-pods"), ("RoleBinding", "agent-apply-pods")
        }:
            continue
        obj["metadata"]["namespace"] = ns
        if kind == "RoleBinding":
            obj["subjects"][0]["namespace"] = ns
        if kind == "Pod":
            agent = obj
            agent["spec"]["containers"][0]["image"] = agent_image
        create(obj)

    check(agent is not None, "agent Pod missing from the fixture")
    agent_uid = ready("paprika-agent")["metadata"]["uid"]
    owner = create({"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "owner", "namespace": ns}})
    pod = {
        "apiVersion": "v1", "kind": "Pod",
        "metadata": {"name": "work", "namespace": ns, "ownerReferences": [
            {"apiVersion": "v1", "kind": "ConfigMap", "name": "owner", "uid": owner["metadata"]["uid"], "controller": True}]},
        "spec": {
            "restartPolicy": "Never", "automountServiceAccountToken": False, "terminationGracePeriodSeconds": 1,
            "schedulingGates": [{"name": "paprika.io/acceptance"}],
            "securityContext": {"runAsNonRoot": True, "runAsUser": 65532, "seccompProfile": {"type": "RuntimeDefault"}},
            "containers": [{"name": "workload", "image": BUSYBOX, "command": ["/bin/sh", "-c", "echo scheduled; sleep 600"],
                            "resources": {"requests": {"cpu": "5m", "memory": "8Mi"}},
                            "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                                                "capabilities": {"drop": ["ALL"]}}}]},
    }

    def apply(manifest):
        body = {"namespace": ns, "appName": "scheduling-test",
                "manifests": base64.b64encode(json.dumps(manifest).encode()).decode()}
        endpoint = f"/api/v1/namespaces/{ns}/pods/paprika-agent:8083/proxy/apply"
        return json.loads(kube("create", "--raw", endpoint, "-f", "-", data=json.dumps(body)))

    def applied(manifest):
        result = apply(manifest)
        check(result.get("applied") == 1 and not result.get("errors"), f"agent apply failed: {result}")

    with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
        list(pool.map(applied, [pod] * 8))
    gated = wait_for("scheduler did not observe the gate", lambda: get_pod("work"),
                     lambda p: condition(p, "PodScheduled", "False", "SchedulingGated"))
    uid = gated["metadata"]["uid"]
    check(not gated["spec"].get("nodeName"), "gated Pod was assigned to a node")

    pending = copy.deepcopy(pod)
    pending["metadata"]["name"] = "no-matching-node"
    del pending["spec"]["schedulingGates"]
    pending["spec"]["nodeSelector"] = {"scheduling-test.paprika.io/node": ns}
    applied(pending)
    wait_for("scheduler did not report Unschedulable", lambda: get_pod("no-matching-node"),
             lambda p: condition(p, "PodScheduled", "False", "Unschedulable"))

    foreign = copy.deepcopy(pod)
    foreign["metadata"] = {"namespace": ns, "name": "occupied"}
    foreign_uid = create(foreign)["metadata"]["uid"]
    collision = copy.deepcopy(pod)
    collision["metadata"]["name"] = "occupied"
    refused = apply(collision)
    untouched = get_pod("occupied")["metadata"]
    check(refused.get("applied") == 0 and refused.get("errors") and untouched["uid"] == foreign_uid
          and not untouched.get("ownerReferences") and "app.paprika.io/managed-by" not in untouched.get("labels", {}),
          "an occupied Pod name was accepted or modified")

    pod["spec"]["schedulingGates"] = []
    applied(pod)
    running = ready("work")
    container = running["status"]["containerStatuses"][0]
    check(running["metadata"]["uid"] == uid and running["spec"].get("nodeName") and container.get("containerID")
          and container.get("imageID") and "running" in container["state"], "missing scheduling or kubelet evidence")
    check(kube("logs", "work", "-n", ns).strip() == "scheduled", "unexpected workload output")

    delete_uid(kube, f"/api/v1/namespaces/{ns}/pods/paprika-agent", agent_uid)
    wait_for("original agent still exists", lambda: kube("get", "pod", "paprika-agent", "-n", ns,
             "--ignore-not-found", "-o", "name"), lambda value: not value.strip())
    create(agent)
    check(ready("paprika-agent")["metadata"]["uid"] != agent_uid, "agent instance did not change")
    applied(pod)
    replayed = ready("work")
    check(replayed["metadata"]["uid"] == uid and
          replayed["status"]["containerStatuses"][0]["containerID"] == container["containerID"],
          "agent restart or replay replaced the running workload")
    print("Eight concurrent applies converged. Observed SchedulingGated and Unschedulable, "
          "refused a foreign Pod, verified container output, and replayed after an agent restart.", flush=True)


def delete_uid(kube, endpoint, uid):
    options = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": uid}}
    kube("delete", "--raw", endpoint, "-f", "-", data=json.dumps(options))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", type=Path, required=True)
    parser.add_argument("--context", required=True)
    parser.add_argument("--agent-image", default="paprika-sandbox-agent:local",
                        help="agent image already loaded on the test nodes")
    args = parser.parse_args()
    base = ["kubectl", "--kubeconfig", str(args.kubeconfig.resolve(strict=True))]
    current = subprocess.check_output([*base, "config", "current-context"], text=True).strip()
    check(current == args.context, f"expected context {args.context!r}, found {current!r}")

    def kube(*argv, data=None):
        return subprocess.check_output([*base, "--context", args.context, "--request-timeout=20s", *argv],
                                       input=data, text=True, timeout=35)

    namespace = {"apiVersion": "v1", "kind": "Namespace", "metadata": {"generateName": "paprika-scheduling-"}}
    created = json.loads(kube("create", "-f", "-", "-o", "json", data=json.dumps(namespace)))["metadata"]
    ns = created["name"]
    print(f"Testing context {args.context} in {ns}", flush=True)
    try:
        check_scheduling(kube, ns, args.agent_image)
    finally:
        delete_uid(kube, f"/api/v1/namespaces/{ns}", created["uid"])
        wait_for("test namespace was not removed", lambda: kube("get", "namespace", ns, "--ignore-not-found",
                 "-o", "name"), lambda value: not value.strip())
        print("Verified test namespace cleanup.", flush=True)


if __name__ == "__main__":
    main()
