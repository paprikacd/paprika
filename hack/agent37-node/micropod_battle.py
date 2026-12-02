"""Exercise worker reconciliation against a real Micropod engine selected by DOCKER_HOST."""

import argparse
import json
import tempfile
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import worker


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def run(image, command):
    server = json.loads(worker.docker("version", "--format", "{{json .Server}}"))
    require(
        server.get("Platform", {}).get("Name") == "Micropod",
        "Expected a Micropod server",
    )
    pool, neighbor = str(uuid.uuid4()), str(uuid.uuid4())
    uids = [str(uuid.uuid4()) for _ in range(15)]
    first, bad, other = uids[:3]
    result = {
        "engine": server["Version"],
        "architecture": server["Arch"],
        "pool": pool,
        "image": image,
        "steps": [],
    }

    def spec(version):
        return {
            "image": image,
            "command": command,
            "args": [],
            "env": {"VERSION": version},
            "probe": 8080,
            "grace": 1,
            "pullPolicy": "IfNotPresent",
        }

    def inventory(owner):
        return worker.docker(
            "ps", "-aq", "--no-trunc", "--filter", "label=" + worker.LABEL + "=" + owner
        ).split()

    with tempfile.TemporaryDirectory() as directory:

        def apply(sequence, pods, owner=pool):
            return worker.reconcile(
                {"pool": owner, "sequence": sequence, "pods": pods}, directory
            )["pods"]

        def healthy(step, sequence, desired):
            deadline = time.monotonic() + 30
            observed = apply(sequence, desired)
            while (
                not all(p["ready"] for p in observed.values())
                and time.monotonic() < deadline
            ):
                time.sleep(0.5)
                observed = apply(sequence, desired)
            require(set(observed) == set(desired), step + ": unexpected Pod inventory")
            ids = {uid: pod["id"] for uid, pod in observed.items()}
            require(
                len(set(ids.values())) == len(ids)
                and set(inventory(pool)) == set(ids.values()),
                step + ": wrong engine inventory",
            )
            for uid, pod in observed.items():
                require(pod["ready"], step + ": unready " + uid)
                body = worker.docker(
                    "exec", pod["id"], "wget", "-qO-", "http://127.0.0.1:8080/"
                )
                require(
                    body == desired[uid]["env"]["VERSION"],
                    step + ": incorrect HTTP response",
                )
            result["steps"].append({"operation": step, "containers": ids})
            return ids

        one = {first: spec("v1")}
        neighbor_id = None
        try:
            neighbor_id = apply(1, {other: spec("neighbor")}, neighbor)[other]["id"]
            initial = healthy("create", 1, one)
            with ThreadPoolExecutor(max_workers=8) as clients:
                for reply in clients.map(lambda _: apply(1, one), range(8)):
                    require(
                        reply[first]["id"] == initial[first],
                        "Concurrent replay changed identity",
                    )
            healthy("eight-replays", 1, one)
            unavailable = dict(
                spec("v1"),
                image="localhost/paprika/missing@sha256:" + "0" * 64,
                pullPolicy="Never",
            )
            reply = apply(2, {**one, bad: unavailable})
            require(
                reply[bad]["state"] == {"waiting": {"reason": "CreateContainerError"}},
                "Missing image was not reported",
            )
            require(
                reply[first]["id"] == initial[first] and reply[first]["ready"],
                "Healthy peer was lost",
            )
            result["steps"].append(
                {
                    "operation": "missing-image",
                    "healthyContainer": reply[first]["id"],
                    "failedPod": reply[bad]["state"],
                }
            )
            scaled = {uid: spec("v1") for uid in [first, *uids[3:14]]}
            ids = healthy("scale-to-12", 3, scaled)
            require(
                ids[first] == initial[first], "Scaling replaced the first container"
            )
            for seq, desired in ((2, {}), (3, {}), (4, {**scaled, bad: spec("v1")})):
                try:
                    apply(seq, desired)
                except ValueError:
                    pass
                else:
                    raise RuntimeError(
                        "Accepted stale, conflicting, or over-capacity desired state"
                    )
            require(
                set(inventory(pool)) == set(ids.values()),
                "Rejected snapshot changed live containers",
            )
            worker.docker("stop", ids[first])
            restored = healthy("restart-stopped", 4, scaled)
            require(restored == ids, "Restart changed container identity")
            worker.docker("rm", "-f", ids[first])
            replaced = healthy("replace-lost", 5, scaled)
            require(
                replaced[first] != ids[first]
                and all(replaced[k] == ids[k] for k in scaled if k != first),
                "Recovery replaced the wrong containers",
            )
            update = {uids[-1]: spec("v2")}
            healthy("update", 6, update)
            rollback = {str(uuid.uuid4()): spec("v1")}
            healthy("restore-v1", 7, rollback)
        finally:
            try:
                apply(99, {})
                require(not inventory(pool), "Worker containers remained")
                if neighbor_id:
                    require(
                        inventory(neighbor) == [neighbor_id],
                        "Cleanup changed the neighboring pool",
                    )
            finally:
                apply(99, {}, neighbor)
                require(not inventory(neighbor), "Neighbor cleanup failed")
        result["cleanup"] = {"poolEmpty": True, "neighborPreservedThenRemoved": True}
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", default=worker.SAMPLE_IMAGE)
    parser.add_argument(
        "--server-command",
        nargs=argparse.REMAINDER,
        help="Fixture command and arguments. Place this option last.",
        default=[
            "sh",
            "-ec",
            'echo "$VERSION" > /tmp/index.html; exec httpd -f -p 8080 -h /tmp',
        ],
    )
    parser.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    with args.receipt.open("x") as output:
        json.dump(run(args.image, args.server_command), output, indent=2)
        output.write("\n")
