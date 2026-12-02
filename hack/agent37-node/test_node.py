import copy
import json
import tempfile
import unittest
from unittest.mock import call, patch

import controller
import lifecycle
import worker


class NodeContractTests(unittest.TestCase):
    def setUp(self):
        self.pod = lifecycle.bundle("v1", 1)["spec"]["template"]
        self.pod["spec"].update(nodeName=lifecycle.NODE, restartPolicy="Always")

    def test_scheduled_template_maps_to_plain_docker(self):
        desired = controller.contract(self.pod, lifecycle.NODE)
        self.assertTrue(worker.valid_pod(desired))
        self.assertEqual(desired["env"], {"VERSION": "v1"})
        self.assertEqual(desired["probe"], 8080)
        self.assertEqual(desired["image"], worker.SAMPLE_IMAGE)

    def test_other_workload_images_keep_digest_and_pull_policy(self):
        container = self.pod["spec"]["containers"][0]
        container["image"] = "registry.example:5000/team/app:v2@sha256:" + "a" * 64
        container["imagePullPolicy"] = "Never"
        desired = controller.contract(self.pod, lifecycle.NODE)
        self.assertEqual(desired["image"], container["image"])
        self.assertEqual(desired["pullPolicy"], "Never")

    def test_worker_rejects_other_nodes_and_unsupported_features(self):
        for extra in (
            {"nodeName": "elsewhere"},
            {"hostNetwork": True},
            {"volumes": [{"name": "host", "hostPath": {"path": "/"}}]},
            {"automountServiceAccountToken": True},
            {"readinessGates": [{"conditionType": "another"}]},
        ):
            with self.subTest(extra=extra):
                pod = copy.deepcopy(self.pod)
                pod["spec"].update(extra)
                with self.assertRaises(ValueError):
                    controller.contract(pod, lifecycle.NODE)

    def test_container_settings_do_not_silently_disappear_in_translation(self):
        for extra in (
            {"envFrom": [{"secretRef": {"name": "foo"}}]},
            {"image": "busybox:latest"},
            {"command": ["echo", "$(SECRET)"]},
            {"livenessProbe": {"exec": {"command": ["true"]}}},
            {"securityContext": {"privileged": True}},
            {
                "readinessProbe": {
                    "httpGet": {"path": "/", "port": 8080},
                    "initialDelaySeconds": 60,
                }
            },
        ):
            with self.subTest(extra=extra):
                pod = copy.deepcopy(self.pod)
                pod["spec"]["containers"][0].update(extra)
                with self.assertRaises(ValueError):
                    controller.contract(pod, lifecycle.NODE)

    def test_malformed_snapshot_fails_before_docker_or_state_writes(self):
        with patch.object(worker, "docker") as docker, patch("os.makedirs") as mkdir:
            with self.assertRaises(ValueError):
                worker.reconcile({"pool": "foreign", "sequence": 1, "pods": {}})
            docker.assert_not_called()
            mkdir.assert_not_called()

    def test_lifecycle_receipt_rejects_replacement_on_scale_and_shared_containers(self):
        def step(generation, release, replica_set, ids):
            return {
                "generation": generation,
                "deploymentUID": "deployment",
                "release": release,
                "pods": [
                    {"uid": uid, "containerID": uid, "replicaSetUID": replica_set}
                    for uid in ids
                ],
            }

        steps = [
            step(1, "create", "a", ["p1"]),
            step(2, "scale", "a", ["p1", "p2"]),
            step(3, "update", "b", ["p3", "p4"]),
            step(4, "update", "a", ["p5", "p6"]),
        ]
        lifecycle.verify_transitions(steps)
        steps[1]["pods"][0]["containerID"] = "replacement"
        with self.assertRaisesRegex(RuntimeError, "Scaling replaced"):
            lifecycle.verify_transitions(steps)
        steps[1]["pods"][0]["containerID"] = "p1"
        steps[1]["pods"][1]["containerID"] = "p1"
        with self.assertRaisesRegex(RuntimeError, "Duplicate containerID"):
            lifecycle.verify_transitions(steps)

    def test_snapshot_orders_retries_and_refuses_conflicts(self):
        base = {
            "pool": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
            "sequence": 10,
            "pods": {},
        }
        with (
            tempfile.TemporaryDirectory() as directory,
            patch.object(worker, "docker", return_value="") as docker,
        ):
            for _ in range(2):
                self.assertEqual(worker.reconcile(base, directory)["sequence"], 10)
            docker.reset_mock()
            pod = controller.contract(self.pod, lifecycle.NODE)
            for conflict in (
                dict(base, sequence=9),
                dict(base, pods={base["pool"]: pod}),
            ):
                with self.assertRaisesRegex(ValueError, "stale or conflicting"):
                    worker.reconcile(conflict, directory)
            docker.assert_not_called()

    def test_failed_stop_retries_before_removing_the_owned_container(self):
        pool = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
        uid = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
        snapshot = {"pool": pool, "sequence": 1, "pods": {}}
        inspect = json.dumps(
            [{"Config": {"Labels": {worker.LABEL: pool, worker.POD: uid}}}]
        )
        with (
            tempfile.TemporaryDirectory() as directory,
            patch.object(worker, "docker") as docker,
        ):
            docker.side_effect = ["cid", inspect, RuntimeError("stop failed")]
            with self.assertRaisesRegex(RuntimeError, "stop failed"):
                worker.reconcile(snapshot, directory)
            self.assertNotIn(call("rm", "cid"), docker.call_args_list)
            docker.reset_mock()
            docker.side_effect = ["cid", inspect, "cid", "cid"]
            self.assertEqual(worker.reconcile(snapshot, directory)["pods"], {})
            self.assertEqual(
                docker.call_args_list,
                [
                    call(
                        "ps",
                        "-aq",
                        "--no-trunc",
                        "--filter",
                        "label=" + worker.LABEL + "=" + pool,
                    ),
                    call("inspect", "cid"),
                    call("stop", "cid"),
                    call("rm", "cid"),
                ],
            )


if __name__ == "__main__":
    unittest.main()
