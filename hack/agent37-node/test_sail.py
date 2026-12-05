import argparse
import base64
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch
from urllib.error import HTTPError

import controller
import lifecycle
import sail_lifecycle as managed
from sail_provider import API, NoRedirect, Sail, SailHTTPError, exec_output


def events(*frames):
    return io.BytesIO(b"".join(json.dumps(frame).encode() + b"\n" for frame in frames))


START = {"type": "started", "exec_request_id": "exec_1"}
EXIT = {"type": "exit", "status": "succeeded", "return_code": 0}


def chunk(kind, seq, data):
    return {"type": kind, "seq": seq, "data": base64.b64encode(data).decode()}


class TransportTests(unittest.TestCase):
    def test_exec_authenticates_only_control_host_and_decodes_stdout(self):
        api = Sail("fixture-token")
        api.http = Mock()
        api.http.open.return_value = events(
            START,
            chunk("stdout", 1, b"wor"),
            chunk("stderr", 1, b"diagnostic"),
            {"type": "heartbeat"},
            chunk("stdout", 2, b"ker\n"),
            EXIT,
        )
        self.assertEqual(api.execute("sb_abc", "hostname", timeout=8), "worker\n")
        request = api.http.open.call_args.args[0]
        self.assertEqual(request.full_url, API + "/sailboxes/sb_abc/exec")
        self.assertEqual(request.get_header("Authorization"), "Bearer fixture-token")
        body = json.loads(request.data)
        self.assertEqual(body["command"], ["sh", "-c", "hostname"])
        self.assertEqual(body["timeout"], 8)
        self.assertTrue(body["idempotency_key"])
        self.assertNotIn(b"fixture-token", request.data)
        self.assertIsNone(
            NoRedirect().redirect_request(
                request, None, 307, "", {}, "https://example.test"
            )
        )
        with self.assertRaises(ValueError):
            api.execute("sb_abc/../../whoami", "hostname")
        self.assertEqual(api.http.open.call_count, 1)

    def test_incomplete_reordered_and_failed_streams_fail_closed(self):
        for frames in (
            (START,),
            (EXIT,),
            (START, chunk("stdout", 2, b"bad"), EXIT),
            (START, dict(chunk("stdout", 1, b""), data="?"), EXIT),
            (START, dict(EXIT, return_code=7)),
            (START, {"type": "error", "message": "private detail"}),
        ):
            with self.subTest(frames=frames), self.assertRaises(RuntimeError) as caught:
                exec_output(events(*frames))
            self.assertNotIn("private detail", str(caught.exception))

    def test_http_error_does_not_report_header_body_or_guest_command(self):
        api = Sail("fixture-token")
        api.http = Mock()
        api.http.open.side_effect = HTTPError(
            API, 401, "private detail", {}, io.BytesIO(b"private detail")
        )
        with self.assertRaisesRegex(SailHTTPError, "^Sail returned HTTP 401$"):
            api.request("GET", "/whoami")

    def test_guest_hostname_is_independent_of_sailbox_id(self):
        api = Sail("fixture")
        api.request = Mock(return_value={"sailbox_id": "sb_abc", "state": "running"})
        api.execute = Mock(return_value="guest-host\n")
        self.assertEqual(api.node_hostname("sb_abc"), "guest-host")
        api.execute.assert_called_once_with(
            "sb_abc", 'test "$SAILBOX_ID" = "sb_abc" && hostname'
        )
        for info in (
            {"sailbox_id": "sb_other", "state": "running"},
            {"sailbox_id": "sb_abc", "state": "sleeping"},
        ):
            api.request.return_value = info
            with self.assertRaises(RuntimeError):
                api.node_hostname("sb_abc")
        self.assertEqual(api.execute.call_count, 1)


class BridgeTests(unittest.TestCase):
    def setUp(self):
        self.args = argparse.Namespace(
            node="paprika-sail",
            instance="sb_abc",
            namespace="work",
            kubeconfig="fixture",
            context="fixture",
        )
        self.api = Mock()
        self.api.name = "sail"
        self.api.node_hostname.return_value = "guest-host"
        self.ctl = controller.Controller(self.args, self.api)
        self.ns = json.dumps({"metadata": {"uid": "ns-uid"}})

    def test_runtime_selection_keeps_legacy_agent37_settings_scoped(self):
        with patch.dict(
            os.environ, {"PAPRIKA_AGENT37_RUNTIME": "micropod"}, clear=True
        ):
            self.assertEqual(controller.engine_env("sail"), "")
            self.assertIn("micropod/docker.sock", controller.engine_env("agent37"))
            os.environ["PAPRIKA_NODE_RUNTIME"] = "micropod"
            self.assertIn("micropod/docker.sock", controller.engine_env("sail"))

    def test_node_registration_and_workload_selection(self):
        def kubectl(*args, data=None):
            if args[:2] == ("get", "ns"):
                return self.ns
            if args[:2] == ("get", "node"):
                return ""
            self.assertEqual(data["spec"]["providerID"], "sail://sb_abc")
            self.assertEqual(
                data["metadata"]["labels"]["compute.paprika.io/provider"], "sail"
            )
            self.assertEqual(
                data["metadata"]["annotations"]["compute.paprika.io/instance"], "sb_abc"
            )
            data["metadata"]["uid"] = "node-uid"
            return json.dumps(data)

        self.ctl.k = kubectl
        with patch.dict(os.environ, {"PAPRIKA_NODE_RUNTIME": "docker"}):
            self.ctl.setup()
        self.assertEqual(self.ctl.metrics.instance, "guest-host")
        self.assertEqual(self.ctl.metrics.node, "paprika-sail")
        self.assertTrue(
            all(c.args[0] == "sb_abc" for c in self.api.execute.call_args_list)
        )
        pod = lifecycle.bundle("v1", 3, self.args.node)["spec"]["template"]
        pod["spec"].update(nodeName=self.args.node, restartPolicy="Always")
        self.assertEqual(pod["spec"]["tolerations"][0]["value"], self.args.node)
        self.assertEqual(
            controller.contract(pod, self.args.node)["env"]["VERSION"], "v1"
        )
        with self.assertRaises(ValueError):
            controller.contract(pod, "paprika-agent37")

    def test_legacy_agent37_node_cannot_be_claimed_by_sail(self):
        node = {
            "metadata": {
                "annotations": {
                    "compute.paprika.io/instance": "sb_abc",
                    "compute.paprika.io/namespace-uid": "ns-uid",
                }
            }
        }
        self.ctl.k = Mock(side_effect=[self.ns, json.dumps(node)])
        with self.assertRaisesRegex(RuntimeError, "identity conflicts"):
            self.ctl.setup()
        self.api.execute.assert_not_called()


class ManagedTests(unittest.TestCase):
    def setUp(self):
        self.root = tempfile.TemporaryDirectory()
        self.addCleanup(self.root.cleanup)
        self.directory = Path(self.root.name) / "run"
        self.api = Mock()
        self.info = {}
        self.lost_create = False
        self.lost_delete = False
        self.api.request.side_effect = self.request

    def request(self, method, path, body=None, **kwargs):
        if path == "/whoami":
            return {}
        if method == "POST" and path == "/sailboxes":
            self.assertEqual(body["external_id"], kwargs["idempotency_key"])
            self.assertEqual(body["max_lifetime_seconds"], 1800)
            self.info.update(
                sailbox_id="sb_fixture",
                name=body["name"],
                app_id=body["app_id"],
                external_id=body["external_id"],
                state="running",
            )
            if self.lost_create:
                raise TimeoutError("create response lost")
            return {"sailbox_id": "sb_fixture"}
        if path.startswith("/sailboxes?"):
            self.assertIn("external_id=" + self.info["external_id"], path)
            self.assertIn("app=app_fixture", path)
            return {"data": [self.info], "has_more": False}
        if path == "/sailboxes/sb_fixture":
            return self.info.copy()
        if path == "/sailboxes/sb_fixture/terminate" and method == "POST":
            self.assertEqual(
                kwargs["idempotency_key"], self.info["external_id"] + "-terminate"
            )
            self.info["state"] = "terminated"
            if self.lost_delete:
                raise TimeoutError("terminate response lost")
            return {}
        self.fail((method, path))

    def run_fixture(self, server):
        with (
            patch.object(managed, "preflight"),
            patch.object(managed, "run_server", side_effect=server),
            patch.object(managed.time, "sleep"),
        ):
            managed.verify(self.api, self.directory, "app_fixture")

    def journal(self):
        return json.loads((self.directory / "sailbox.json").read_text())

    def test_creation_drains_and_verifies_provider_termination(self):
        def server(env):
            self.assertEqual(
                (env["PAPRIKA_NODE_PROVIDER"], env["PAPRIKA_NODE_INSTANCE"]),
                ("sail", "sb_fixture"),
            )
            (self.directory / "deployment-receipt.json").write_text(
                json.dumps(
                    {
                        "worker": {
                            "provider": "sail",
                            "node": "paprika-sail",
                            "instanceID": "sb_fixture",
                        },
                        "cleanup": {
                            "workerContainersAbsent": True,
                            "kindClusterAbsent": True,
                        },
                    }
                )
            )

        self.lost_delete = True
        self.run_fixture(server)
        self.assertTrue(self.journal()["terminated"])
        calls = self.api.request.call_count
        managed.cleanup(self.api, self.directory / "sailbox.json", self.journal())
        self.assertEqual(self.api.request.call_count, calls)

    def test_ambiguous_create_recovers_original_and_does_not_create_another(self):
        self.lost_create = True
        with self.assertRaisesRegex(TimeoutError, "create response lost"):
            self.run_fixture(AssertionError("server must not start"))
        self.assertTrue(self.journal()["terminated"])
        self.assertEqual(
            sum(
                c.args[:2] == ("POST", "/sailboxes")
                for c in self.api.request.call_args_list
            ),
            1,
        )

    def test_failed_deployment_still_terminates_worker(self):
        with self.assertRaisesRegex(RuntimeError, "rollout failed"):
            self.run_fixture(RuntimeError("rollout failed"))
        self.assertTrue(self.journal()["terminated"])

    def test_terminal_create_rejection_preserves_provider_error(self):
        self.api.request.side_effect = [{}, SailHTTPError(402)]
        with self.assertRaisesRegex(SailHTTPError, "402"):
            self.run_fixture(AssertionError("server must not start"))
        self.assertEqual(self.journal()["create_rejected"], 402)
        self.assertEqual(self.api.request.call_count, 2)

    def test_existing_worker_with_wrong_marker_or_app_is_never_terminated(self):
        marker = "paprika-" + "a" * 32
        journal = {
            "app_id": "app_fixture",
            "instance": "sb_fixture",
            "external_id": marker,
        }
        self.info.update(
            name=marker,
            external_id=marker,
            app_id="app_other",
            sailbox_id="sb_fixture",
            state="running",
        )
        with self.assertRaisesRegex(RuntimeError, "ownership mismatch"):
            managed.cleanup(
                self.api, self.directory / "sailbox.json", journal, timeout=0
            )
        self.assertTrue(
            all(c.args[0] == "GET" for c in self.api.request.call_args_list)
        )
