"""Attach Paprika to a running Boat sandbox using the documented HTTPS API."""

import base64
import json
import re
from urllib.error import HTTPError
from urllib.request import HTTPRedirectHandler, Request, build_opener

API = "https://boat.dev/api/v1"
MAX_REPLY = 4 << 20
SANDBOX_ID = re.compile(r"bx_[23456789abcdefghjkmnpqrstuvwxyz]{8}")
# The worker bridge uses this pipe for code, Pod snapshots, and metric requests.
# Boat's stdin field keeps their contents out of its command history.
PAYLOAD_PIPE = re.compile(r"(?<!\S)echo ([A-Za-z0-9+/=]+) \| base64 -d(?=\s|$)")


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class BoatHTTPError(OSError):
    def __init__(self, status):
        self.status = status
        super().__init__(f"Boat returned HTTP {status}")


class Boat:
    name = "boat"

    def __init__(self, key):
        if not key:
            raise ValueError("set BOAT_API_KEY on the management host")
        self.key = key
        self.http = build_opener(NoRedirect())

    def request(self, method, path, payload=None, *, timeout=15):
        req = Request(
            API + path, method=method,
            data=None if payload is None else json.dumps(payload).encode(),
            headers={"Authorization": f"Bearer {self.key}", "Content-Type": "application/json"},
        )
        try:
            with self.http.open(req, timeout=timeout) as response:
                raw = response.read(MAX_REPLY + 1)
        except HTTPError as err:
            raise BoatHTTPError(err.code) from None
        if len(raw) > MAX_REPLY:
            raise RuntimeError("Boat response exceeded the output limit")
        try:
            result = json.loads(raw)
        except (UnicodeError, ValueError):
            raise RuntimeError("invalid Boat response") from None
        if not isinstance(result, dict) or result.get("ok") is not True:
            raise RuntimeError("Boat rejected the worker request")
        return result

    @staticmethod
    def sandbox_path(instance):
        if not SANDBOX_ID.fullmatch(instance):
            raise ValueError("invalid Boat sandbox ID")
        return "/sandboxes/" + instance

    def node_hostname(self, instance):
        result = self.request("GET", self.sandbox_path(instance))
        sandbox = result.get("sandbox")
        if (
            not isinstance(sandbox, dict)
            or sandbox.get("id") != instance
            or sandbox.get("state") not in ("ready", "idle", "running")
        ):
            raise RuntimeError("Boat sandbox is unavailable or its identity changed")
        hostname = self.execute(instance, "hostname", timeout=10).strip()
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.-]{0,252}", hostname):
            raise RuntimeError("invalid Boat worker hostname")
        return hostname

    def vm_status(self, instance):
        try:
            result = self.request("GET", self.sandbox_path(instance), timeout=3)
        except BoatHTTPError as err:
            if err.status == 404:
                return {"state": "not-found"}
            raise
        sandbox = result.get("sandbox")
        if not isinstance(sandbox, dict) or sandbox.get("id") != instance:
            raise ValueError("invalid Boat sandbox status")
        states = {
            "pending", "creating", "provisioning", "hydrating", "ready", "idle", "running",
            "stopping", "stopped", "resuming", "recovering", "deleting", "deleted", "error", "failed",
        }
        return {key: sandbox[key] for key, allowed in (
            ("state", states), ("health", {"ok", "degraded", "unhealthy", "unknown"}),
        ) if isinstance(sandbox.get(key), str) and sandbox[key] in allowed}

    def execute(self, instance, command, *, timeout=180):
        path = self.sandbox_path(instance)
        payload = {"command": command, "user": "root", "timeoutSeconds": min(600, max(1, int(timeout)))}
        if match := PAYLOAD_PIPE.search(command):
            payload["command"] = command[:match.start()] + "cat" + command[match.end():]
            payload["stdin"] = base64.b64decode(match[1], validate=True).decode()
        result = self.request("POST", path + "/commands", payload, timeout=timeout + 5)
        stdout = result.get("stdout")
        if (
            result.get("type") != "command.finished"
            or result.get("success") is not True
            or type(result.get("exitCode")) is not int
            or result["exitCode"] != 0
            or result.get("timedOut") is not False
            or result.get("stdoutTruncated") is True
            or result.get("stderrTruncated") is True
            or not isinstance(stdout, str)
        ):
            raise RuntimeError("Boat worker command failed or returned incomplete output")
        return stdout
