"""Check a real agent and a mounted volume on both sides of an external VM stop/start."""
import argparse
import concurrent.futures
import copy
import hashlib
import json
import os
import platform
import secrets
from pathlib import Path

from agent_pod_fixture import PodFixture, check, cluster_client, create, delete_uid, wait_for


def save(path, state):
    temp = path.with_suffix(".tmp")
    temp.write_text(json.dumps(state, indent=2) + "\n")
    temp.replace(path)


def uid(obj):
    return obj["metadata"]["uid"]


def get(kube, kind, name):
    return json.loads(kube("get", kind, name, "-o", "json"))


def snapshot(f):
    pod = f.ready("durable")
    container = pod["status"]["containerStatuses"][0]
    check(container.get("containerID") and container.get("imageID") and "running" in container["state"],
          "kubelet has not reported a running container")
    check(any(m["manager"] == "paprika" and m["operation"] == "Apply"
              for m in pod["metadata"]["managedFields"]), "Pod has no Paprika apply ownership")
    pvc = f.get("pvc", "data")
    pv = get(f.kube, "pv", pvc["spec"]["volumeName"])
    check(pvc["status"]["phase"] == "Bound" and pv["spec"]["claimRef"]["uid"] == uid(pvc),
          "volume is not bound to our claim")
    proof = f.kube("exec", "-n", f.ns, "durable", "-c", "workload", "--", "cat", "/data/proof")
    return {
        "bootID": Path("/proc/sys/kernel/random/boot_id").read_text().strip(),
        "podUID": uid(pod), "controllerUID": pod["metadata"]["ownerReferences"][0]["uid"],
        "node": pod["spec"]["nodeName"], "imageID": container["imageID"],
        "containerID": container["containerID"], "restartCount": container["restartCount"],
        "pvcUID": uid(pvc), "pvName": pv["metadata"]["name"], "pvUID": uid(pv),
        "dataSHA256": hashlib.sha256(proof.encode()).hexdigest(),
    }


def prepare(kube, args):
    check(not args.state.exists(), f"checkpoint already exists: {args.state}")
    state = {"phase": "creating", "context": args.context, "host": platform.node(),
             "clusterUID": uid(get(kube, "namespace", "kube-system"))}
    ns = create(kube, {"apiVersion": "v1", "kind": "Namespace",
                       "metadata": {"generateName": "paprika-recovery-"}})["metadata"]
    state.update(namespace=ns["name"], namespaceUID=ns["uid"])
    save(args.state, state)
    f = PodFixture(kube, ns["name"])
    agent = f.install_agent(args.agent_image)
    peer = copy.deepcopy(agent)
    peer["metadata"]["name"] = "paprika-peer"
    create(kube, peer)
    for name in ("paprika-agent", "paprika-peer"):
        f.ready(name)
    create(kube, {"apiVersion": "v1", "kind": "PersistentVolumeClaim",
                  "metadata": {"namespace": f.ns, "name": "data"},
                  "spec": {"accessModes": ["ReadWriteOnce"], "resources": {"requests": {"storage": "32Mi"}}}})
    pod = f.workload("durable", f.owner("owner"), ["/bin/sleep", "7200"])
    pod["spec"]["restartPolicy"] = "Always"
    pod["spec"]["securityContext"]["fsGroup"] = 65532
    pod["spec"]["volumes"] = [{"name": "data", "persistentVolumeClaim": {"claimName": "data"}}]
    pod["spec"]["containers"][0]["volumeMounts"] = [{"name": "data", "mountPath": "/data"}]
    f.applied(pod)
    f.ready("durable")
    # The workload's entrypoint only sleeps. Restarting it cannot recreate the proof.
    proof = secrets.token_hex(32)
    kube("exec", "-n", f.ns, "durable", "-c", "workload", "--", "sh", "-ec",
         'set -C; umask 077; printf %s "$1" > /data/proof; sync', "sh", proof)
    before = snapshot(f)
    check(before["dataSHA256"] == hashlib.sha256(proof.encode()).hexdigest(), "initial volume readback differs")
    state.update(phase="prepared", manifest=pod, before=before)
    save(args.state, state)
    print(f"Prepared {f.ns} Pod {before['podUID']} and volume {before['pvUID']}", flush=True)


def ownership_race(f, suffix):
    name = "contended-" + suffix
    pods = []
    for label in ("red", "blue"):
        obj = f.workload(name, f.owner(label + "-" + suffix), ["/bin/sleep", "300"])
        obj["metadata"]["labels"] = {"claimant": label}
        obj["spec"]["schedulingGates"] = [{"name": "paprika.io/acceptance"}]
        pods.append(obj)
    requests = [(pods[i % 2], ("paprika-agent", "paprika-peer")[(i // 2) % 2]) for i in range(12)]
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(requests)) as pool:
        results = list(pool.map(lambda pair: f.apply(*pair), requests))
    observed = f.get("pod", name)
    owners = observed["metadata"]["ownerReferences"]
    check(len(owners) == 1 and owners[0].get("controller"), "expected one controller")
    winner = owners[0]["uid"]
    accepted = refused = 0
    for (pod, _agent), result in zip(requests, results):
        if pod["metadata"]["ownerReferences"][0]["uid"] == winner:
            check(result.get("applied") == 1 and not result.get("errors"), f"winning claim failed: {result}")
            check(observed["metadata"]["labels"]["claimant"] == pod["metadata"]["labels"]["claimant"],
                  "losing claimant changed the winning Pod")
            accepted += 1
        else:
            check(result.get("applied") == 0 and "not managed by Paprika" in str(result.get("errors")),
                  f"unexpected competing-owner response: {result}")
            refused += 1
    check((accepted, refused) == (6, 6), "unexpected totals in owner race")
    return {"podUID": uid(observed), "accepted": accepted, "refused": refused}


def quota_retry(f, suffix):
    name = "retry-" + suffix
    pod = f.workload(name, f.owner(name), ["/bin/sh", "-ec", "echo post-resume; exec sleep 300"])
    pod_count = len(json.loads(f.kube("get", "pods", "-n", f.ns, "-o", "json"))["items"])
    hard = {"count/pods": str(pod_count)}
    quota = create(f.kube, {"apiVersion": "v1", "kind": "ResourceQuota",
                            "metadata": {"name": name, "namespace": f.ns}, "spec": {"hard": hard}})
    try:
        read = lambda: f.get("quota", name)
        at_limit = wait_for("quota usage did not reach its limit", read,
                            lambda q: q.get("status", {}).get("hard") == hard and q["status"].get("used") == hard)
        def quota_denied(response):
            return response.get("applied") == 0 and "exceeded quota" in str(response.get("errors"))
        denied = f.apply(pod)
        check(quota_denied(denied), f"expected admission rejection: {denied}")
        check(not f.kube("get", "pod", name, "-n", f.ns, "--ignore-not-found", "-o", "name").strip(),
              "quota-denied Pod exists")
        new_hard = {"count/pods": str(pod_count + 1)}
        patch = {"metadata": {"uid": uid(quota), "resourceVersion": at_limit["metadata"]["resourceVersion"]},
                 "spec": {"hard": new_hard}}
        f.kube("patch", "quota", name, "-n", f.ns, "--type=merge", "-p", json.dumps(patch))
        wait_for("new quota limit did not propagate", read, lambda q: q.get("status", {}).get("hard") == new_hard)
        def admitted(reply):
            if quota_denied(reply):
                return False
            check(reply.get("applied") == 1 and not reply.get("errors"), f"unexpected resubmit response: {reply}")
            return True
        wait_for("resubmission was never admitted", lambda: f.apply(pod, "paprika-peer"), admitted)
        live = f.ready(name)
        check(f.kube("logs", name, "-n", f.ns).strip() == "post-resume", "post-resume command did not run")
        return {"denied": True, "admitted": True, "podUID": uid(live),
                "containerID": live["status"]["containerStatuses"][0]["containerID"], "stdout": "post-resume"}
    finally:
        delete_uid(f.kube, f"/api/v1/namespaces/{f.ns}/resourcequotas/{name}", uid(quota))


def verify(f, state, path):
    check(state["phase"] == "prepared", "prepare the workload before verifying it")
    for name in ("paprika-agent", "paprika-peer"):
        f.ready(name)
    before = state["before"]
    after = snapshot(f)
    for key in ("podUID", "controllerUID", "imageID", "pvcUID", "pvUID", "pvName", "node", "dataSHA256"):
        check(after[key] == before[key], f"{key} changed across the VM lifecycle")
    f.applied(state["manifest"], "paprika-peer")
    replay = snapshot(f)
    check(after == replay, "cross-agent replay changed the resumed workload")
    suffix = secrets.token_hex(3)
    state.update(after=after, replayContainerID=replay["containerID"], ownerRace=ownership_race(f, suffix))
    save(path, state)
    state["quota"] = quota_retry(f, suffix)
    check(snapshot(f) == after, "other submissions disturbed the durable workload")
    state["phase"] = "verified"
    save(path, state)
    print("Verified volume contents, workload identity, cross-agent replay, competing owners and quota recovery.")


def cleanup(f, state, path):
    ns = f.ns
    found = f.kube("get", "namespace", ns, "--ignore-not-found", "-o", "name")
    if found.strip():
        delete_uid(f.kube, f"/api/v1/namespaces/{ns}", state["namespaceUID"])
        wait_for("test namespace still present", lambda: f.kube("get", "namespace", ns, "--ignore-not-found",
                 "-o", "name"), lambda value: not value.strip())
    if "before" in state:
        pv = state["before"]["pvName"]
        wait_for("test persistent volume still present", lambda: f.kube("get", "pv", pv, "--ignore-not-found",
                 "-o", "name"), lambda value: not value.strip())
    state["cleaned"] = True
    save(path, state)
    print("Verified cleanup of checkpointed namespace and volume.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=("prepare", "verify", "cleanup"))
    parser.add_argument("--context", required=True)
    parser.add_argument("--kubeconfig", required=True, type=Path)
    parser.add_argument("--state", required=True, type=Path)
    parser.add_argument("--agent-image", default="paprika-sandbox-agent:local")
    args = parser.parse_args()
    os.umask(0o077)
    check(args.state.parent.is_dir(), "create the checkpoint directory first")
    kube = cluster_client(args.kubeconfig, args.context)
    if args.phase == "prepare":
        prepare(kube, args)
        return
    state = json.loads(args.state.read_text())
    check(state["host"] == platform.node() and state["context"] == args.context
          and state["clusterUID"] == uid(get(kube, "namespace", "kube-system")), "checkpoint host or cluster changed")
    f = PodFixture(kube, state["namespace"])
    if args.phase == "cleanup":
        cleanup(f, state, args.state)
    else:
        check(uid(get(kube, "namespace", f.ns)) == state["namespaceUID"], "test namespace changed")
        verify(f, state, args.state)


if __name__ == "__main__":
    main()
