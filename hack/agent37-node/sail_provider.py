"""Sail's authenticated VM and streaming exec transport for Paprika worker Nodes."""

import base64
import http.client
import json
import os
import re
import uuid
from urllib.error import HTTPError
from urllib.request import HTTPRedirectHandler, Request, build_opener

API = "https://sailbox-api.sailresearch.com/v1"
MAX_OUTPUT = 8 * 1024 * 1024


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class SailHTTPError(OSError):
    def __init__(self, status):
        self.status = status
        super().__init__(f"Sail returned HTTP {status}")


def box_path(instance):
    if not re.fullmatch(r"sb_[A-Za-z0-9-]{1,96}", instance):
        raise ValueError("invalid Sailbox ID")
    return "/sailboxes/" + instance


def exec_output(response):
    stdout = bytearray()
    seen = {"stdout": 0, "stderr": 0}
    total = 0
    started = False
    while line := response.readline(MAX_OUTPUT + 1):
        if len(line) > MAX_OUTPUT:
            raise RuntimeError("Sail exec frame exceeded the output limit")
        try:
            event = json.loads(line)
            kind = event["type"]
            if kind == "started" and not started and event["exec_request_id"]:
                started = True
            elif started and kind in seen:
                data = base64.b64decode(event["data"], validate=True)
                if event["seq"] != seen[kind] + 1:
                    raise ValueError
                seen[kind] += 1
                total += len(data)
                if total > MAX_OUTPUT:
                    raise RuntimeError("Sail exec exceeded the output limit")
                if kind == "stdout":
                    stdout.extend(data)
            elif started and kind == "exit":
                if event["status"] != "succeeded" or event["return_code"] != 0:
                    raise RuntimeError("Sail guest command failed")
                return stdout.decode()
            elif kind != "heartbeat":
                raise ValueError
        except (ValueError, TypeError, KeyError):
            raise RuntimeError("Invalid or incomplete Sail exec stream") from None
    raise RuntimeError("Sail exec disconnected before exit")


class Sail:
    name = "sail"

    def __init__(self, key):
        if not key:
            raise ValueError("set SAIL_API_KEY on the management host")
        self.key = key
        self.http = build_opener(NoRedirect())

    def _open(self, method, path, body=None, *, timeout=30, idempotency_key=None):
        headers = {
            "Authorization": "Bearer " + self.key,
            "Content-Type": "application/json",
        }
        if idempotency_key:
            headers["Idempotency-Key"] = idempotency_key
        req = Request(
            API + path,
            None if body is None else json.dumps(body).encode(),
            headers,
            method=method,
        )
        try:
            return self.http.open(req, timeout=timeout)
        except http.client.HTTPException:
            raise OSError("Sail connection interrupted") from None
        except HTTPError as error:
            error.close()
            raise SailHTTPError(error.code) from None

    def request(self, method, path, body=None, **kwargs):
        with self._open(method, path, body, **kwargs) as response:
            try:
                raw = response.read(MAX_OUTPUT + 1)
            except http.client.HTTPException:
                raise OSError("Sail API response interrupted") from None
            if len(raw) > MAX_OUTPUT:
                raise RuntimeError("Oversized Sail API response")
            try:
                result = json.loads(raw)
                if not isinstance(result, dict):
                    raise TypeError
                return result
            except (TypeError, ValueError):
                raise RuntimeError("Invalid Sail API response") from None

    def execute(self, instance, command, *, timeout=180):
        body = {
            "command": ["sh", "-c", command],
            "timeout": timeout,
            "idempotency_key": str(uuid.uuid4()),
        }
        with self._open(
            "POST", box_path(instance) + "/exec", body, timeout=timeout + 10
        ) as response:
            try:
                return exec_output(response)
            except http.client.HTTPException:
                raise OSError("Sail exec stream interrupted") from None

    def node_hostname(self, instance):
        info = self.request("GET", box_path(instance))
        if info.get("sailbox_id") != instance or info.get("state") != "running":
            raise RuntimeError("Sail worker is unavailable")
        hostname = self.execute(
            instance, f'test "$SAILBOX_ID" = "{instance}" && hostname'
        ).strip()
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,252}", hostname):
            raise RuntimeError("Invalid Sail worker hostname")
        return hostname

    def vm_status(self, instance):
        try:
            info = self.request("GET", box_path(instance), timeout=3)
        except SailHTTPError as err:
            if err.status == 404:
                return {"state": "not-found"}
            raise
        if info.get("sailbox_id") != instance:
            raise ValueError("invalid Sailbox status identity")
        state = info.get("state")
        return {"state": state} if isinstance(state, str) else {}


if __name__ == "__main__":
    Sail(os.environ.get("SAIL_API_KEY")).request("GET", "/whoami")
    print("Sail authentication succeeded")
