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
