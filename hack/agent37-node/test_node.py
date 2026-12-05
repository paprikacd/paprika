import base64
import copy
import csv
import json
import os
import subprocess
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import Mock, call, patch

import controller
import lifecycle
import worker


class NodeContractTests(unittest.TestCase):
    def test_runtime_forwards_compatible_parent_and_preserves_docker_headers(self):
        prefix = "00-" + "12" * 16 + "-" + "34" * 8 + "-"
        headers = '"X-Worker=one,two",Traceparent=stale'
        for operation, flags, expected in (
            ("create", "01", "01"),
            ("start", "03", "01"),
            ("create", "02", "00"),
        ):
            with (
                self.subTest(operation=operation, flags=flags),
                patch.dict(os.environ, {"DOCKER_CUSTOM_HEADERS": headers}),
                patch("worker.subprocess.check_output", return_value="ok") as cmd,
            ):
                token = worker._runtime_parent.set(prefix + flags)
                try:
                    worker.docker(operation, "fixture")
                    injected = cmd.call_args.kwargs["env"]["DOCKER_CUSTOM_HEADERS"]
                    self.assertEqual(
                        next(csv.reader([injected])),
                        ["X-Worker=one,two", "traceparent=" + prefix + expected],
                    )
                    worker.docker("ps", "-q")
                    self.assertNotIn("env", cmd.call_args.kwargs)
                    self.assertEqual(os.environ["DOCKER_CUSTOM_HEADERS"], headers)
                finally:
                    worker._runtime_parent.reset(token)

    def test_probe_records_a_bounded_outcome_and_discards_diagnostic_text(self):
        diagnostics = (
            (b"", 0, {"probeOutcome": "ready", "probeExitCode": 0, "success": True}),
            (b"wget: can't connect to remote host: Connection refused", 1,
             {"probeOutcome": "connection_refused", "probeExitCode": 1, "success": False}),
            (b"wget: server returned error: HTTP/1.1 503 private diagnostic", 1,
             {"probeOutcome": "http_error", "httpStatus": 503, "probeExitCode": 1, "success": False}),
            (b"unrecognized diagnostic", 1,
             {"probeOutcome": "command_failed", "probeExitCode": 1, "success": False}),
        )
        for stderr, exit_code, expected in diagnostics:
            with self.subTest(outcome=expected["probeOutcome"]):
                event = {}
                worker.record_probe_result(event, subprocess.CompletedProcess([], exit_code, stderr=stderr))
                self.assertEqual(event, expected)

    def test_first_readiness_survives_flaps_and_bridge_restarts(self):
        created = "2026-12-03T00:00:00Z"
        ready = "2026-12-03T00:00:07Z"
        pod = {"metadata": {"creationTimestamp": created}}
        pending, duration = controller.first_readiness(pod, False, created)
        self.assertIsNone(duration)
        pod["status"] = {"conditions": [pending, {"type": "Ready", "status": "False"}]}
        first, duration = controller.first_readiness(pod, True, ready)
        self.assertEqual(duration, 7)
        pod["status"]["conditions"] = [first, {"type": "Ready", "status": "False"}]
        for observation in (False, True):
            self.assertEqual(
                controller.first_readiness(pod, observation, ready), (first, None)
            )
        pod["status"]["conditions"] = [{"type": "Ready", "status": "True"}]
        self.assertEqual(controller.first_readiness(pod, True, ready), (None, None))

    def test_first_readiness_omits_negative_duration(self):
        pod = {"metadata": {"creationTimestamp": "2026-12-03T00:00:01Z"}}
        first, duration = controller.first_readiness(pod, True, "2026-12-03T00:00:00Z")
        self.assertEqual(first["status"], "True")
        self.assertIsNone(duration)

    def test_restart_count_survives_engine_reset_and_repeated_observations(self):
        observation = {
            "id": "cid",
            "restartCount": 0,
            "state": {"running": {"startedAt": "2026-12-02T11:29:55.499Z"}},
        }
        previous = {
            "containerID": "docker://cid",
            "restartCount": 2,
            "state": {"running": {"startedAt": "2026-12-02T11:29:16Z"}},
        }
        self.assertEqual(controller.observed_restart_count(previous, observation), 3)
        previous.update(
            restartCount=3, state={"running": {"startedAt": "2026-12-02T11:29:55Z"}}
        )
        self.assertEqual(controller.observed_restart_count(previous, observation), 3)
        self.assertEqual(
            controller.observed_restart_count(previous, dict(observation, id="new")), 4
        )
        self.assertEqual(
            controller.observed_restart_count(
                previous, dict(observation, restartCount=7)
            ),
            7,
        )

    def setUp(self):
        self.pod = lifecycle.bundle("v1", 1)["spec"]["template"]
        self.pod["spec"].update(nodeName=lifecycle.NODE, restartPolicy="Always")

    def test_scheduled_template_maps_to_plain_docker(self):
        desired = controller.contract(self.pod, lifecycle.NODE)
        self.assertTrue(worker.valid_pod(desired))
        self.assertEqual(desired["env"], {"VERSION": "v1"})
        self.assertEqual(desired["probe"], 8080)
        self.assertEqual(desired["image"], worker.SAMPLE_IMAGE)

    def test_runtime_failures_preserve_pod_identity_and_readiness(self):
        pod = controller.contract(self.pod, lifecycle.NODE)
        inspected = {
            "Id": "cid",
            "Image": "sha256:one",
            "RestartCount": 3,
            "Config": {
                "Image": pod["image"],
                "Entrypoint": pod["command"][:1],
                "Cmd": pod["command"][1:] + pod["args"],
                "Env": ["VERSION=v1"],
            },
            "State": {"Running": False, "StartedAt": "2026-12-02T00:00:00Z"},
        }
        failed = subprocess.CalledProcessError(1, ["docker"])
        with patch.object(worker, "docker", side_effect=[failed]):
            result = worker.reconcile_pod("pool", "uid", pod, None)
            self.assertEqual(
                result["state"]["waiting"]["reason"], "CreateContainerError"
            )
            self.assertFalse(result["id"])
        with patch.object(
            worker, "docker", side_effect=[json.dumps([inspected]), failed]
        ):
            result = worker.reconcile_pod("pool", "uid", pod, "cid")
            self.assertEqual(
                result["state"]["waiting"]["reason"], "StartContainerError"
            )
            self.assertEqual(result["id"], "cid")
            self.assertEqual(result["restartCount"], 3)
        inspected["State"]["Running"] = True
        with (
            patch.object(worker, "docker", return_value=json.dumps([inspected])),
            patch.object(
                subprocess,
                "run",
                side_effect=subprocess.TimeoutExpired(["docker", "exec"], 8),
            ),
        ):
            result = worker.reconcile_pod("pool", "uid", pod, "cid")
            self.assertFalse(result["ready"])
            self.assertIn("running", result["state"])

    def test_missing_image_does_not_remove_the_node_heartbeat_or_peer_status(self):
        ctl = Mock(
            telemetry=None,
            uid="node-uid",
            node=lifecycle.NODE,
            ns=lifecycle.NS,
            ns_uid="ns-uid",
        )
        pods = []
        for name in ("healthy", "missing"):
            pod = copy.deepcopy(self.pod)
            pod["metadata"].update(name=name, uid=name)
            pods.append(pod)
        ctl.k.side_effect = [
            json.dumps({"metadata": {"uid": ctl.uid}}),
            json.dumps({"metadata": {"uid": ctl.ns_uid}}),
            json.dumps({"items": pods}),
        ]
        ctl.observe.return_value = {
            "pods": {
                "healthy": {
                    "ready": True,
                    "id": "container",
                    "imageID": "sha256:image",
                    "restartCount": 0,
                    "state": {"running": {"startedAt": "2026-12-02T00:00:00Z"}},
                },
                "missing": worker.waiting("CreateContainerError"),
            }
        }
        controller.Controller.sync(ctl)
        node, healthy, missing = [args.args[2] for args in ctl.status.call_args_list]
        self.assertEqual(node["conditions"][0]["status"], "True")
        self.assertEqual(healthy["phase"], "Running")
        self.assertTrue(healthy["containerStatuses"][0]["ready"])
        self.assertEqual(missing["phase"], "Pending")
        self.assertFalse(missing["containerStatuses"][0]["containerID"])
        self.assertFalse(missing["containerStatuses"][0]["ready"])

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
            [{"Id": "cid", "Config": {"Labels": {worker.LABEL: pool, worker.POD: uid}}}]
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


class ReconcileRaceTests(unittest.TestCase):
    def setUp(self):
        api = Mock()
        api.name = "agent37"
        with patch.object(controller.worker_telemetry, "configure", return_value=None):
            self.ctl = controller.Controller(
                SimpleNamespace(
                    instance="worker", node=lifecycle.NODE, namespace=lifecycle.NS,
                    kubeconfig="unused", context="unused",
                ),
                api,
            )
        self.ctl.uid, self.ctl.ns_uid = "node-uid", "ns-uid"
        self.ctl.hostname, self.ctl.worker = "worker", "/worker.py"
        self.ctl.metrics = Mock()
        self.pods = []
        for name in ("deleting", "contended", "healthy"):
            pod = lifecycle.bundle("v1", 1)["spec"]["template"]
            pod["spec"].update(nodeName=lifecycle.NODE, restartPolicy="Always")
            pod["metadata"].update(name=name, uid=name + "-uid", resourceVersion="2")
            self.pods.append(pod)
        self.pods[0]["metadata"]["deletionTimestamp"] = "2026-12-04T00:00:01Z"
        self.reads = [
            json.dumps({"metadata": {"name": lifecycle.NODE, "uid": "node-uid", "resourceVersion": "1"}}),
            json.dumps({"metadata": {"uid": "ns-uid"}}),
            json.dumps({"items": self.pods}),
        ]

    @staticmethod
    def reply(_instance, command):
        snapshot = json.loads(base64.b64decode(command.split()[1]))
        running = {
            "ready": True, "id": "existing-container", "imageID": "image",
            "restartCount": 0, "state": {"running": {"startedAt": "2026-12-04T00:00:00Z"}},
        }
        return json.dumps({
            "hostname": "worker",
            "sequence": snapshot["sequence"],
            "pods": {uid: running for uid in snapshot["pods"]},
        })

    @staticmethod
    def api_error(reason):
        return subprocess.CalledProcessError(
            1, ["kubectl"], stderr=f"Warning: test warning\nError from server ({reason}): details\n"
        )

    def test_stale_deletes_and_status_writes_do_not_block_healthy_peers(self):
        for delete_reason in ("NotFound", "Conflict"):
            with self.subTest(delete_reason=delete_reason):
                self.ctl.api.execute.side_effect = self.reply
                self.ctl.k = Mock(side_effect=[
                    *self.reads,
                    self.api_error(delete_reason),
                    self.api_error("Conflict"),
                    self.api_error("Conflict"),
                    "",
                ])
                self.ctl.sync()
                _, _, _, delete, node, contended, healthy = self.ctl.k.call_args_list
                self.assertEqual(delete.kwargs["data"]["preconditions"], {"uid": "deleting-uid"})
                self.assertIn("--type=strategic", node.args)
                self.assertEqual(json.loads(contended.args[-1])["metadata"], {
                    "uid": "contended-uid", "resourceVersion": "2",
                })
                status = json.loads(healthy.args[-1])["status"]
                self.assertEqual(status["containerStatuses"][0]["containerID"], "docker://existing-container")
                self.assertTrue(status["containerStatuses"][0]["ready"])

    def test_unconfirmed_observations_do_not_finalize_pods_or_publish_runtime_status(self):
        def incomplete(instance, command):
            result = json.loads(self.reply(instance, command))
            result["pods"]["healthy-uid"] = {}
            return json.dumps(result)

        failures = (
            (controller.hosted.ProviderError, Mock(side_effect=controller.hosted.ProviderError(503))),
            (RuntimeError, Mock(return_value="invalid JSON")),
            (RuntimeError, Mock(return_value='{"hostname":"worker","pods":null}')),
            (RuntimeError, incomplete),
        )
        for error, reply in failures:
            with self.subTest(error=error, reply=reply):
                self.ctl.api.execute.side_effect = reply
                self.ctl.k = Mock(side_effect=self.reads)
                with self.assertRaises(error):
                    self.ctl.sync()
                self.assertEqual(self.ctl.k.call_count, 3)
                self.ctl.metrics.bind.assert_not_called()
        self.ctl.api.execute.side_effect = self.reply
        self.ctl.k = Mock(side_effect=[*self.reads, "", "", "", ""])
        self.ctl.sync()
        self.assertEqual(self.ctl.k.call_count, 7)

    def test_other_api_errors_remain_visible(self):
        self.ctl.k = Mock(side_effect=self.api_error("Forbidden"))
        with patch("sys.stderr") as stderr, self.assertRaises(subprocess.CalledProcessError):
            self.ctl.mutate("patch", "node")
        self.assertIn("Forbidden", stderr.write.call_args.args[0])

    def test_ordinary_shutdown_retains_worker_inventory(self):
        self.ctl.close(drain=False)
        self.ctl.api.execute.assert_not_called()
        self.ctl.metrics.close.assert_called_once_with()

    def test_explicit_drain_surfaces_unconfirmed_cleanup(self):
        self.ctl.api.execute.side_effect = controller.hosted.ProviderError(503)
        with self.assertRaises(controller.hosted.ProviderError):
            self.ctl.close(drain=True)
        snapshot = json.loads(base64.b64decode(self.ctl.api.execute.call_args.args[1].split()[1]))
        self.assertEqual(snapshot["pods"], {})
        self.ctl.metrics.bind.assert_not_called()
        self.ctl.metrics.close.assert_called_once_with()


if __name__ == "__main__":
    unittest.main()
