import base64
import io
import json
import unittest
from unittest.mock import Mock
from urllib.error import HTTPError

from boat_provider import Boat, BoatHTTPError


class BoatTests(unittest.TestCase):
    def setUp(self):
        self.boat = Boat("fixture-secret")
        self.boat.http = Mock()
        self.instance = "bx_23456789"
        self.finished = {
            "ok": True, "type": "command.finished", "success": True,
            "exitCode": 0, "timedOut": False, "stdout": "boat-guest\n",
        }

    def response(self, *items):
        self.boat.http.open.side_effect = [io.BytesIO(json.dumps(item).encode()) for item in items]

    def test_verifies_provider_identity_before_running_a_command(self):
        self.response({"ok": True, "sandbox": {"id": self.instance, "state": "idle"}}, self.finished)
        self.assertEqual(self.boat.node_hostname(self.instance), "boat-guest")
        get, post = [call.args[0] for call in self.boat.http.open.call_args_list]
        self.assertEqual(get.get_method(), "GET")
        self.assertEqual(post.full_url, f"https://boat.dev/api/v1/sandboxes/{self.instance}/commands")
        self.assertEqual(json.loads(post.data), {"command": "hostname", "user": "root", "timeoutSeconds": 10})
        self.assertEqual(post.get_header("Authorization"), "Bearer fixture-secret")

    def test_accepts_all_documented_available_states(self):
        for state in ("ready", "idle", "running"):
            with self.subTest(state=state):
                self.response({"ok": True, "sandbox": {"id": self.instance, "state": state}}, self.finished)
                self.assertEqual(self.boat.node_hostname(self.instance), "boat-guest")

    def test_vm_status_uses_public_state_and_health_only(self):
        self.response({"ok": True, "sandbox": {
            "id": self.instance, "state": "stopped", "health": "degraded",
            "healthReason": "private detail", "desktopUrl": "private URL",
        }})
        self.assertEqual(self.boat.vm_status(self.instance), {"state": "stopped", "health": "degraded"})
        self.boat.http.open.side_effect = HTTPError("https://boat.dev/", 404, "private", {}, None)
        self.assertEqual(self.boat.vm_status(self.instance), {"state": "not-found"})

    def test_rejects_invalid_id_or_wrong_provider_identity(self):
        with self.assertRaises(ValueError):
            self.boat.node_hostname("../thing")
        self.boat.http.open.assert_not_called()
        self.response({"ok": True, "sandbox": {"id": "bx_abcdefgh", "state": "idle"}})
        with self.assertRaises(RuntimeError):
            self.boat.node_hostname(self.instance)
        self.assertEqual(self.boat.http.open.call_count, 1)

    def test_worker_snapshot_is_sent_on_stdin(self):
        self.response(self.finished)
        body = '{"pods":{"fixture":{"env":{"APP_PASSWORD":"do not log"}}}}'
        encoded = base64.b64encode(body.encode()).decode()
        self.boat.execute(self.instance, f"echo {encoded} | base64 -d | python3 worker.py")
        payload = json.loads(self.boat.http.open.call_args.args[0].data)
        self.assertEqual(payload["command"], "cat | python3 worker.py")
        self.assertEqual(payload["stdin"], body)

    def test_uncertain_or_failed_result_is_not_published(self):
        for flags in ({"exitCode": 1}, {"timedOut": True}, {"stdoutTruncated": True}, {"type": "command.started"}):
            with self.subTest(flags=flags):
                self.response({**self.finished, **flags})
                with self.assertRaisesRegex(RuntimeError, "incomplete output"):
                    self.boat.execute(self.instance, "hostname")

    def test_http_errors_withhold_provider_body(self):
        self.boat.http.open.side_effect = HTTPError("https://boat.dev/", 503, "private", {}, None)
        with self.assertRaisesRegex(BoatHTTPError, "^Boat returned HTTP 503$"):
            self.boat.execute(self.instance, "hostname")
