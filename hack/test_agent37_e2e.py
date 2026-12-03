import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.error import URLError


spec = importlib.util.spec_from_file_location("agent37_e2e", Path(__file__).with_name("agent37-e2e.py"))
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)


class Workspace:
    def __init__(self, lose_create_response=False):
        self.lose_create_response = lose_create_response
        self.items = {"neighbor": {"id": "neighbor", "name": "another-test", "metadata": {}}}
        self.created = 0
        self.deleted = []

    def inventory(self):
        return list(self.items.values())

    def request(self, method, path="", payload=None):
        if method == "POST":
            self.created += 1
            self.items["testvm"] = dict(payload, id="testvm", status="running")
            if self.lose_create_response:
                raise URLError("lost create response")
            return dict(self.items["testvm"])
        instance_id = path.removeprefix("/")
        if instance_id not in self.items:
            raise runner.ProviderError(404)
        if method == "GET":
            return self.items[instance_id]
        if method == "DELETE":
            self.deleted.append(instance_id)
            del self.items[instance_id]
            return {"id": instance_id, "deleted": True}
        raise AssertionError(method)


class HostedCleanupTests(unittest.TestCase):
    def test_lost_create_is_reconciled_without_a_second_vm(self):
        api = Workspace(lose_create_response=True)
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaises(URLError):
                runner.acceptance(api, "a" * 40, Path(tmp))
            receipt = json.loads((Path(tmp) / "receipt.json").read_text())
        self.assertEqual(api.created, 1)
        self.assertEqual(api.deleted, ["testvm"])
        self.assertIn("neighbor", api.items)
        self.assertTrue(receipt["vmDeleted"])

    def test_failed_guest_is_cleaned_up_and_error_propagates(self):
        api = Workspace()
        with tempfile.TemporaryDirectory() as tmp:
            with patch.object(runner, "run_guest", side_effect=RuntimeError("failed workload")):
                with self.assertRaisesRegex(RuntimeError, "failed workload"):
                    runner.acceptance(api, "a" * 40, Path(tmp), suite="workloads")
            self.assertTrue(json.loads((Path(tmp) / "receipt.json").read_text())["vmDeleted"])
        self.assertEqual(api.deleted, ["testvm"])
        self.assertIn("neighbor", api.items)

    def test_changed_owner_blocks_delete(self):
        api = Workspace()
        with self.assertRaisesRegex(RuntimeError, "ownership changed"):
            runner.remove_owned(api, "neighbor", "another-test", "owned-by-this-run")
        self.assertEqual(api.deleted, [])

    def test_ambiguous_delete_is_observed_before_retry(self):
        for outcome, attempts in (("lost request", 2), ("lost response", 1), ("changed owner", 1)):
            with self.subTest(outcome=outcome):
                api = Workspace()
                api.request("POST", payload={"name": "owned", "metadata": {"paprika_test": "marker"}})
                request = api.request
                methods = []

                def interrupted(method, path):
                    methods.append(method)
                    if method == "DELETE" and methods.count("DELETE") == 1:
                        if outcome == "lost response":
                            request(method, path)
                        if outcome == "changed owner":
                            api.items["testvm"]["metadata"]["paprika_test"] = "different"
                        raise URLError(outcome)
                    return request(method, path)

                with patch.object(api, "request", side_effect=interrupted), patch.object(runner.time, "sleep"):
                    if outcome == "changed owner":
                        with self.assertRaisesRegex(RuntimeError, "ownership changed"):
                            runner.remove_owned(api, "testvm", "owned", "marker")
                    else:
                        runner.remove_owned(api, "testvm", "owned", "marker")
                self.assertEqual(methods.count("DELETE"), attempts)
                self.assertEqual(methods[:3], ["GET", "DELETE", "GET"])
                self.assertEqual("testvm" in api.items, outcome == "changed owner")
                self.assertIn("neighbor", api.items)

    def test_delayed_inventory_is_checked_even_after_delete_ack(self):
        api = Workspace()
        owned = api.request("POST", payload={"name": "owned", "metadata": {"paprika_test": "marker"}})
        observations = [runner.ProviderError(503), [owned], []]
        with patch.object(api, "inventory", side_effect=observations) as inventory, patch.object(runner.time, "sleep"):
            runner.remove_owned(api, "testvm", "owned", "marker")
        self.assertEqual(inventory.call_count, 3)
        self.assertEqual(api.deleted, ["testvm"])

    def test_partial_backend_configuration_never_provisions(self):
        api = Workspace()
        with tempfile.TemporaryDirectory() as tmp, patch.dict("os.environ", {"PAPRIKA_VERIFY_TEMPO_URL": "https://tempo.example"}, clear=True):
            with self.assertRaisesRegex(ValueError, "both backend"):
                runner.acceptance(api, "a" * 40, Path(tmp))
        self.assertEqual(api.created, 0)

    def test_backend_check_runs_after_vm_deletion_and_export_flush(self):
        api = Workspace()
        with tempfile.TemporaryDirectory() as tmp:
            dest = Path(tmp)
            config = {"PAPRIKA_VERIFY_TEMPO_URL": "https://tempo.example", "PAPRIKA_VERIFY_PROMETHEUS_URL": "https://metrics.example",
                      "PAPRIKA_NODE_OTLP_ENDPOINT": "http://localhost:4318"}
            with patch.dict("os.environ", config), patch.object(runner.importlib.util, "module_from_spec") as module, \
                    patch.object(runner.importlib.util, "spec_from_file_location"), patch.object(runner, "run_node", return_value={}), \
                    patch.object(runner.subprocess, "check_output") as backend:
                telemetry = module.return_value.configure.return_value
                telemetry.headers.return_value = {}
                def observe(_argv):
                    self.assertTrue(json.loads((dest / "receipt.json").read_text())["vmDeleted"])
                    self.assertEqual(api.deleted, ["testvm"])
                    telemetry.close.assert_called_once()
                    return b'{"verified": true}'
                backend.side_effect = observe
                runner.acceptance(api, "a" * 40, dest)
                self.assertTrue(json.loads((dest / "telemetry-receipt.json").read_text())["verified"])

    def test_default_runs_external_server_and_removes_only_its_worker(self):
        api = Workspace()
        with tempfile.TemporaryDirectory() as tmp:
            with patch.object(runner, "run_node", return_value={"steps": []}) as node, patch.object(runner, "run_guest") as guest:
                runner.acceptance(api, "a" * 40, Path(tmp))
                node.assert_called_once_with("testvm", "a" * 40, Path(tmp))
                guest.assert_not_called()
            receipt = json.loads((Path(tmp) / "receipt.json").read_text())
        self.assertEqual(receipt["suite"], "node")
        self.assertTrue(receipt["vmDeleted"])
        self.assertEqual(api.deleted, ["testvm"])
        self.assertIn("neighbor", api.items)


if __name__ == "__main__":
    unittest.main()
