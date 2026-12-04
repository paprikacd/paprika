"""Exercise steady-state reconciliation with the same runtime inventory at each pass."""

import copy
import json
import tempfile
import unittest
import uuid
from unittest.mock import Mock, patch

import controller
import lifecycle
import worker


class IdleReconcileTests(unittest.TestCase):
    def setUp(self):
        self.pool = str(uuid.UUID(int=1))
        self.pods = []
        self.rows = {}
        self.desired = {}
        for index in range(12):
            pod = lifecycle.bundle("v1", 1)["spec"]["template"]
            pod["spec"].update(nodeName=lifecycle.NODE, restartPolicy="Always")
            uid = str(uuid.UUID(int=index + 2))
            cid = f"{index + 1:064x}"
            pod["metadata"].update(name=f"pod-{index}", uid=uid)
            self.pods.append(pod)
            desired = controller.contract(pod, lifecycle.NODE)
            self.desired[uid] = dict(desired, probe=None)
            self.rows[cid] = {
                "Id": cid,
                "Image": "sha256:image",
                "RestartCount": 0,
                "State": {"Running": True, "StartedAt": "2026-12-02T01:02:03.456789Z"},
                "Config": {
                    "Labels": {worker.LABEL: self.pool, worker.POD: uid},
                    "Image": desired["image"],
                    "Entrypoint": desired["command"][:1],
                    "Cmd": desired["command"][1:] + desired["args"],
                    "Env": ["VERSION=v1"],
                },
            }
        self.snapshot = {"pool": self.pool, "sequence": 1, "pods": self.desired}
        self.runtime = Mock(side_effect=self.docker)

    def docker(self, op, *args):
        if op == "ps":
            return "\n".join(self.rows)
        if op == "inspect":
            return json.dumps([self.rows[cid] for cid in args])
        self.fail(f"unexpected runtime mutation: {op}")

    def test_readiness_only_forwards_a_valid_sampled_dispatch_parent(self):
        uid = next(iter(self.desired))
        self.desired[uid]["probe"] = 8080
        sampled = "00-" + "a" * 32 + "-" + "b" * 16 + "-01"
        with (
            tempfile.TemporaryDirectory() as state,
            patch.object(worker, "docker", self.runtime),
            patch.object(
                worker.subprocess, "run", return_value=Mock(returncode=0)
            ) as run,
        ):
            for parent in (
                sampled,
                "",
                sampled[:-2] + "00",
                sampled.replace("b", "0"),
                sampled + "\r\n",
            ):
                run.reset_mock()
                worker.reconcile(
                    dict(
                        self.snapshot,
                        traceparent=sampled,
                        probeTraceparents={uid: parent},
                    ),
                    state,
                )
                args = run.call_args.args[0]
                self.assertEqual("--header" in args, parent == sampled)
                if parent == sampled:
                    self.assertEqual(
                        args[args.index("--header") + 1], "traceparent: " + sampled
                    )

    def test_stable_inventory(self):
        with (
            tempfile.TemporaryDirectory() as state,
            patch.object(worker, "docker", self.runtime),
        ):
            observations = worker.reconcile(self.snapshot, state)["pods"]
        self.assertEqual(len(observations), 12)
        self.assertTrue(all(p["ready"] for p in observations.values()))
        self.assertEqual(
            sum(call.args[0] == "inspect" for call in self.runtime.call_args_list), 1
        )

    def test_start_uses_a_fresh_post_start_observation(self):
        cid, row = next(iter(self.rows.items()))
        uid = row["Config"]["Labels"][worker.POD]
        stopped = copy.deepcopy(row)
        stopped["State"]["Running"] = False
        with (
            patch.object(
                worker,
                "docker",
                side_effect=[cid, json.dumps([stopped]), cid, json.dumps([row])],
            ) as runtime,
            tempfile.TemporaryDirectory() as state,
        ):
            result = worker.reconcile(
                dict(self.snapshot, pods={uid: self.desired[uid]}), state
            )
        self.assertTrue(result["pods"][uid]["ready"])
        self.assertEqual(
            [c.args[0] for c in runtime.call_args_list],
            ["ps", "inspect", "start", "inspect"],
        )

    def test_foreign_or_incomplete_inventory_never_mutates(self):
        orphan = next(iter(self.rows.values()))
        snapshot = dict(self.snapshot, pods={})
        corrupt = copy.deepcopy(list(self.rows.values()))
        corrupt[-1]["Config"]["Labels"][worker.LABEL] = str(uuid.UUID(int=100))
        for rows in ([orphan], corrupt, [orphan] * 12):
            with self.subTest(), tempfile.TemporaryDirectory() as state:
                with (
                    patch.object(
                        worker,
                        "docker",
                        side_effect=["\n".join(self.rows), json.dumps(rows)],
                    ) as runtime,
                    self.assertRaises(RuntimeError),
                ):
                    worker.reconcile(snapshot, state)
                self.assertEqual(
                    [c.args[0] for c in runtime.call_args_list], ["ps", "inspect"]
                )

    def test_status_writes_only_on_transitions(self):
        with (
            tempfile.TemporaryDirectory() as state,
            patch.object(worker, "docker", self.runtime),
        ):
            observed = worker.reconcile(self.snapshot, state)
        ctl = Mock(
            telemetry=None,
            node=lifecycle.NODE,
            ns=lifecycle.NS,
            uid=self.pool,
            ns_uid="ns",
        )
        ctl.observe.return_value = observed

        def sync():
            ctl.k.side_effect = [
                json.dumps({"metadata": {"uid": self.pool}}),
                json.dumps({"metadata": {"uid": "ns"}}),
                json.dumps({"items": self.pods}),
            ]
            ctl.status.reset_mock()
            controller.Controller.sync(ctl)
            return [c for c in ctl.status.call_args_list if c.args[0] == "pod"]

        first = sync()
        self.assertEqual(len(first), 12)
        returned = {c.args[1]["metadata"]["uid"]: c.args[2] for c in first}
        for pod in self.pods:
            pod["status"] = returned[pod["metadata"]["uid"]]
            pod["status"]["containerStatuses"][0]["state"]["running"]["startedAt"] = (
                "2026-12-02T01:02:03Z"
            )
            pod["status"]["containerStatuses"][0]["lastState"] = {}
        self.assertEqual(len(sync()), 0)
        self.assertEqual([c.args[0] for c in ctl.status.call_args_list], ["node"])
        observed["pods"][self.pods[0]["metadata"]["uid"]]["ready"] = False
        writes = sync()
        self.assertEqual(len(writes), 1)
        self.assertFalse(writes[0].args[2]["containerStatuses"][0]["ready"])


class PodWatchTests(unittest.TestCase):
    def test_wakes_on_spec_updates_and_deletion_but_not_our_status_writes(self):
        seen = {}
        pod = {"metadata": {"uid": "uid", "generation": 1}, "status": {"phase": "Pending"}}

        def change(event_type):
            return controller.pod_event_changed(seen, {"type": event_type, "object": pod})

        self.assertTrue(change("ADDED"))
        pod["status"].update(phase="Running", conditions=[{"type": "Ready", "status": "True"}])
        self.assertFalse(change("MODIFIED"))
        pod["metadata"]["generation"] = 2
        self.assertTrue(change("MODIFIED"))
        pod["metadata"]["deletionTimestamp"] = "2026-12-04T00:00:00Z"
        self.assertTrue(change("MODIFIED"))
        self.assertTrue(change("DELETED"))
        self.assertEqual(seen, {})
