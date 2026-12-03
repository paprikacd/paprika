"""Exercise the in-cluster agent and scheduler in a disposable namespace."""
import argparse
import concurrent.futures
import copy
from pathlib import Path

from agent_pod_fixture import PodFixture, check, cluster_client, condition, create, delete_uid, wait_for


def check_scheduling(kube, ns, agent_image):
    fixture = PodFixture(kube, ns)
    agent = fixture.install_agent(agent_image)
    agent_uid = fixture.ready("paprika-agent")["metadata"]["uid"]
    pod = fixture.workload("work", fixture.owner("owner"), ["/bin/sh", "-c", "echo scheduled; sleep 600"])
    pod["spec"]["schedulingGates"] = [{"name": "paprika.io/acceptance"}]

    with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
        list(pool.map(fixture.applied, [pod] * 8))
    gated = wait_for("scheduler did not observe the gate", lambda: fixture.get("pod", "work"),
                     lambda p: condition(p, "PodScheduled", "False", "SchedulingGated"))
    uid = gated["metadata"]["uid"]
    check(not gated["spec"].get("nodeName"), "gated Pod was assigned to a node")

    pending = copy.deepcopy(pod)
    pending["metadata"]["name"] = "no-matching-node"
    del pending["spec"]["schedulingGates"]
    pending["spec"]["nodeSelector"] = {"scheduling-test.paprika.io/node": ns}
    fixture.applied(pending)
    wait_for("scheduler did not report Unschedulable", lambda: fixture.get("pod", "no-matching-node"),
             lambda p: condition(p, "PodScheduled", "False", "Unschedulable"))

    foreign = copy.deepcopy(pod)
    foreign["metadata"] = {"namespace": ns, "name": "occupied"}
    foreign_uid = create(kube, foreign)["metadata"]["uid"]
    collision = copy.deepcopy(pod)
    collision["metadata"]["name"] = "occupied"
    refused = fixture.apply(collision)
    untouched = fixture.get("pod", "occupied")["metadata"]
    check(refused.get("applied") == 0 and refused.get("errors") and untouched["uid"] == foreign_uid
          and not untouched.get("ownerReferences") and "app.paprika.io/managed-by" not in untouched.get("labels", {}),
          "an occupied Pod name was accepted or modified")

    pod["spec"]["schedulingGates"] = []
    fixture.applied(pod)
    running = fixture.ready("work")
    container = running["status"]["containerStatuses"][0]
    check(running["metadata"]["uid"] == uid and running["spec"].get("nodeName") and container.get("containerID")
          and container.get("imageID") and "running" in container["state"], "missing scheduling or kubelet evidence")
    check(kube("logs", "work", "-n", ns).strip() == "scheduled", "unexpected workload output")

    delete_uid(kube, f"/api/v1/namespaces/{ns}/pods/paprika-agent", agent_uid)
    wait_for("original agent still exists", lambda: kube("get", "pod", "paprika-agent", "-n", ns,
             "--ignore-not-found", "-o", "name"), lambda value: not value.strip())
    create(kube, agent)
    check(fixture.ready("paprika-agent")["metadata"]["uid"] != agent_uid, "agent instance did not change")
    fixture.applied(pod)
    replayed = fixture.ready("work")
    check(replayed["metadata"]["uid"] == uid and
          replayed["status"]["containerStatuses"][0]["containerID"] == container["containerID"],
          "agent restart or replay replaced the running workload")
    print("Eight concurrent applies converged. Observed SchedulingGated and Unschedulable, "
          "refused a foreign Pod, verified container output, and replayed after an agent restart.", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", type=Path, required=True)
    parser.add_argument("--context", required=True)
    parser.add_argument("--agent-image", default="paprika-sandbox-agent:local",
                        help="agent image already loaded on the test nodes")
    args = parser.parse_args()
    kube = cluster_client(args.kubeconfig, args.context)
    namespace = {"apiVersion": "v1", "kind": "Namespace", "metadata": {"generateName": "paprika-scheduling-"}}
    created = create(kube, namespace)["metadata"]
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
