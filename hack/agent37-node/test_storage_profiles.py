import copy
import json
import unittest
from unittest.mock import patch

import controller
import lifecycle
import worker


NAMESPACE = "11111111-1111-1111-1111-111111111111"
POD = "22222222-2222-2222-2222-222222222222"


class StorageProfileTests(unittest.TestCase):
    def setUp(self):
        self.pod = lifecycle.bundle("build", 1)["spec"]["template"]
        self.pod["metadata"]["annotations"] = {controller.CACHE_PROFILE: "go"}
        spec = self.pod["spec"]
        spec.update(nodeName=lifecycle.NODE, restartPolicy="Never")
        self.container = spec["containers"][0]
        self.container.pop("readinessProbe")
        self.container.pop("ports")
        self.container["resources"] = {
            "requests": {"cpu": "2", "memory": "3Gi"},
            "limits": {"cpu": "2", "memory": "3Gi"},
        }
        self.container["command"] = ["/bin/sh", "-ec", "date=$(date +%s); echo $(VERSION)"]

    def contract(self, namespace=NAMESPACE, resolve_claim=None):
        return controller.contract(self.pod, lifecycle.NODE, "small", namespace, resolve_claim)

    def test_related_jobs_share_a_namespace_scoped_compiler_cache(self):
        go = self.contract()
        self.pod["metadata"]["annotations"][controller.CACHE_PROFILE] = "go-lint"
        lint = self.contract()
        self.assertEqual(go["cache"]["scope"], lint["cache"]["scope"])
        self.assertNotEqual(lint["cache"]["scope"], self.contract(POD)["cache"]["scope"])
        self.assertEqual(lint["cache"]["tools"], "go,+golangci")
        self.assertEqual(lint["command"][-1], "date=$(date +%s); echo build")

    def test_scratch_requires_a_bound_and_safe_mount(self):
        self.pod["spec"]["volumes"] = [{"name": "out", "emptyDir": {"sizeLimit": "32Mi"}}]
        self.container["volumeMounts"] = [{"name": "out", "mountPath": "/work"}]
        self.assertEqual(self.contract(resolve_claim=lambda _: {})["mounts"][0]["bytes"], 32 << 20)
        self.container["volumeMounts"][0]["mountPath"] = "/proc"
        with self.assertRaises(ValueError):
            self.contract(resolve_claim=lambda _: {})

    def test_foreign_volume_never_becomes_a_mount(self):
        mount = {
            "name": "data", "mount": "/data", "readOnly": False,
            "volume": "paprika-pvc-data", "claim": POD, "namespace": NAMESPACE, "minBytes": 32 << 20,
        }
        own = {"Name": mount["volume"], "Labels": {
            "io.paprika.claim-uid": POD, "io.paprika.namespace-uid": NAMESPACE,
            worker.VOLUME_BYTES: str(32 << 20),
        }}
        foreign = copy.deepcopy(own)
        foreign["Labels"]["io.paprika.namespace-uid"] = POD
        with patch("worker.docker", side_effect=[json.dumps([foreign]), json.dumps([own])]) as docker:
            with self.assertRaises(ValueError):
                worker.volume_flags(NAMESPACE, POD, [mount])
            self.assertIn("io.micropod.volume.require-existing=true", worker.volume_flags(NAMESPACE, POD, [mount]))
            self.assertEqual(docker.call_count, 2)

    def test_finished_job_is_never_restarted_by_reconcile(self):
        spec = self.contract()
        info = {
            "Config": {"Image": spec["image"], "Entrypoint": spec["command"][:1],
                       "Cmd": spec["command"][1:], "Env": ["VERSION=build"]},
            "State": {"Status": "exited", "Running": False, "ExitCode": 7,
                      "StartedAt": "2026-12-05T00:00:02Z", "FinishedAt": "2026-12-05T00:00:03Z"},
            "Id": "a" * 64, "Image": "sha256:" + "b" * 64, "RestartCount": 0,
        }
        with patch("worker.docker") as docker:
            result = worker.reconcile_pod(NAMESPACE, POD, spec, info["Id"], info)
        docker.assert_not_called()
        self.assertEqual(result["state"]["terminated"]["exitCode"], 7)


if __name__ == "__main__":
    unittest.main()
