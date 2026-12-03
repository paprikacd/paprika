"""Namespaced fixtures for exercising the production agent through the Kubernetes API."""
import base64
import json
import subprocess
import time
from pathlib import Path

FIXTURE = Path(__file__).with_name("sandbox-local") / "agent-fixture.yaml"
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


def cluster_client(kubeconfig, context):
    base = ["kubectl", "--kubeconfig", str(kubeconfig.resolve(strict=True))]
    current = subprocess.check_output([*base, "config", "current-context"], text=True).strip()
    check(current == context, f"expected context {context!r}, found {current!r}")

    def kube(*argv, data=None):
        return subprocess.check_output([*base, "--context", context, "--request-timeout=20s", *argv],
                                       input=data, text=True, timeout=35)
    return kube


def create(kube, obj):
    return json.loads(kube("create", "-f", "-", "-o", "json", data=json.dumps(obj)))


def delete_uid(kube, endpoint, uid):
    options = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": uid}}
    kube("delete", "--raw", endpoint, "-f", "-", data=json.dumps(options))


def condition(pod, name, status, reason=None):
    return any(c["type"] == name and c["status"] == status and (reason is None or c.get("reason") == reason)
               for c in pod.get("status", {}).get("conditions", []))


class PodFixture:
    def __init__(self, kube, namespace):
        self.kube = kube
        self.ns = namespace

    def get(self, kind, name):
        return json.loads(self.kube("get", kind, name, "-n", self.ns, "--show-managed-fields", "-o", "json"))

    def ready(self, name):
        return wait_for(f"{name} never became Ready", lambda: self.get("pod", name),
                        lambda pod: condition(pod, "Ready", "True"))

    def install_agent(self, image):
        # Reuse the executable, probes, identity and Pod Role from the console acceptance test.
        agent = None
        for document in FIXTURE.read_text().split("\n---\n"):
            obj = json.loads(self.kube("create", "--dry-run=client", "--validate=false", "-f", "-", "-o", "json",
                                       data=document))
            kind = obj["kind"]
            if (kind, obj["metadata"]["name"]) not in {
                ("Pod", "paprika-agent"), ("ServiceAccount", "paprika-agent"),
                ("Role", "agent-apply-pods"), ("RoleBinding", "agent-apply-pods")
            }:
                continue
            obj["metadata"]["namespace"] = self.ns
            if kind == "RoleBinding":
                obj["subjects"][0]["namespace"] = self.ns
            if kind == "Pod":
                agent = obj
                agent["spec"]["containers"][0]["image"] = image
            create(self.kube, obj)
        check(agent is not None, "agent Pod missing from the fixture")
        return agent

    def apply(self, manifest, agent="paprika-agent"):
        body = {"namespace": self.ns, "appName": "scheduling-test",
                "manifests": base64.b64encode(json.dumps(manifest).encode()).decode()}
        endpoint = f"/api/v1/namespaces/{self.ns}/pods/{agent}:8083/proxy/apply"
        return json.loads(self.kube("create", "--raw", endpoint, "-f", "-", data=json.dumps(body)))

    def applied(self, manifest, agent="paprika-agent"):
        result = self.apply(manifest, agent)
        check(result.get("applied") == 1 and not result.get("errors"), f"agent apply failed: {result}")

    def owner(self, name):
        cm = create(self.kube, {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": name, "namespace": self.ns}})
        return {"apiVersion": "v1", "kind": "ConfigMap", "name": name, "uid": cm["metadata"]["uid"], "controller": True}

    def workload(self, name, owner, command):
        return {
            "apiVersion": "v1", "kind": "Pod",
            "metadata": {"name": name, "namespace": self.ns, "ownerReferences": [owner]},
            "spec": {
                "restartPolicy": "Never", "automountServiceAccountToken": False, "terminationGracePeriodSeconds": 1,
                "securityContext": {"runAsNonRoot": True, "runAsUser": 65532, "seccompProfile": {"type": "RuntimeDefault"}},
                "containers": [{"name": "workload", "image": BUSYBOX, "command": command,
                                "resources": {"requests": {"cpu": "5m", "memory": "8Mi"}},
                                "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                                                    "capabilities": {"drop": ["ALL"]}}}]},
        }
