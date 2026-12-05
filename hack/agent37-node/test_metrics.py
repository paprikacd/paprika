import http.client
import io
import json
import socket
import tempfile
import threading
import time
import unittest
from contextlib import contextmanager
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import guest_metrics as guest
import lifecycle
import node_metrics as metrics

CID = "a" * 64


@contextmanager
def request(feed, path, subscribers=None, timeout=3):
    # Use a connected client and server so the test needs no host listen port.
    client, peer = socket.socketpair()
    client.settimeout(timeout)
    server = SimpleNamespace(
        feed=feed, subscribers=subscribers or threading.BoundedSemaphore(1)
    )

    def handle():
        with peer:
            metrics.MetricsHandler(peer, ("127.0.0.1", 1), server)

    thread = threading.Thread(target=handle, daemon=True)
    thread.start()
    try:
        with client:
            client.sendall(f"GET {path} HTTP/1.0\r\n\r\n".encode())
            with http.client.HTTPResponse(client) as response:
                response.begin()
                yield response
    finally:
        if path == "/stats/stream":
            thread.join(0.01)
        else:
            thread.join(2)


class MetricsTests(unittest.TestCase):
    def test_provider_vm_state_remains_visible_without_guest_metrics(self):
        self.feed.vm_status = {"state": "stopped", "observedAt": metrics.iso(self.ms)}
        with request(self.feed, "/stats/summary") as response:
            summary = json.load(response)
        self.assertEqual(summary["status"], "unavailable")
        self.assertEqual(summary["node"], {"nodeName": "node"})
        self.assertEqual(summary["providerVM"]["state"], "stopped")

    def setUp(self):
        self.ms = time.time_ns() // 1_000_000 - 1000
        self.row = {
            "id": CID,
            "state": "running",
            "started_unix_ms": self.ms - 2000,
            "latest": {
                "t_unix_ms": self.ms,
                "cpu_cores": 0.025,
                "mem_bytes": 64,
                "mem_working_set_bytes": 32,
            },
        }
        self.proc = tempfile.TemporaryDirectory()
        self.addCleanup(self.proc.cleanup)
        proc = Path(self.proc.name)
        (proc / "stat").write_text("cpu  2 3 4 100 7 5 6 9 1 2\nbtime 100\n")
        (proc / "meminfo").write_text(
            "MemTotal: 100 kB\nMemFree: 10 kB\nMemAvailable: 30 kB\n"
        )
        self.feed = metrics.NodeMetrics("node", socket.gethostname(), "sail")
        self.addCleanup(self.feed.close)
        self.objects = {
            "uid": {
                "metadata": {
                    "namespace": "ns",
                    "name": "web",
                    "creationTimestamp": metrics.iso(self.ms - 3000),
                },
                "spec": {"containers": [{"name": "server"}]},
            }
        }
        self.bind(self.ms - 2000)

    def bind(self, start):
        self.feed.bind(
            self.objects,
            {
                "uid": {
                    "id": CID,
                    "state": {"running": {"startedAt": metrics.iso(start)}},
                }
            },
        )

    def collect(self, *rows):
        with patch.object(
            guest,
            "read_engine",
            return_value={"schema": "micropod.stats.v1", "containers": list(rows)},
        ) as read:
            value = guest.collect([CID], Path(self.proc.name))
        read.assert_called_once_with()
        return value

    def test_micropod_footprint_excludes_workload_processes(self):
        proc = Path(self.proc.name)
        processes = proc / "unit-pids"
        processes.write_text("101\n102\n103\n")
        commands = (
            b"/opt/paprika-micropod/runner\0engine\0",
            b"containerd\0--config\0/opt/paprika-micropod/containerd.toml\0",
            b"busybox\0httpd\0",
        )
        for pid, args in enumerate(commands, 101):
            entry = proc / str(pid)
            entry.mkdir()
            (entry / "cmdline").write_bytes(args)
            fields = ["0"] * 22
            fields[11], fields[12], fields[19], fields[21] = "3", "2", "50", "4"
            (entry / "stat").write_text(f"{pid} (process) " + " ".join(fields))
        with patch.object(guest.os, "sysconf", side_effect={"SC_CLK_TCK": 100, "SC_PAGE_SIZE": 4096}.__getitem__):
            result = guest.micropod_footprint(proc, processes)
        self.assertEqual(result, {"generation": "101/50:102/50", "cpuNs": 100000000, "rssBytes": 32768})

    def test_micropod_cpu_requires_a_sample_from_the_same_processes(self):
        def sample(age, generation, cpu):
            return {
                "hostname": socket.gethostname(), "source": "idle", "containers": {},
                "node": {"timeMs": self.ms + age, "memory": {}, "bootMs": 123},
                "micropod": {"generation": generation, "rssBytes": 1024, "cpuNs": cpu},
            }
        self.feed.publish(sample(-200, "first", 1000000))
        self.assertNotIn("cpu", self.feed.frame()["summary"]["agent"])
        self.feed.publish(sample(-100, "first", 3000000))
        self.assertEqual(self.feed.frame()["summary"]["agent"]["cpu"]["usageNanoCores"], 20000000)
        self.feed.publish(sample(0, "replacement", 4000000))
        self.assertNotIn("cpu", self.feed.frame()["summary"]["agent"])

    def test_failed_sample_keeps_original_timestamp_until_expiry(self):
        self.feed.publish({
            "hostname": socket.gethostname(), "source": "idle", "containers": {},
            "node": {"timeMs": self.ms, "memory": {}, "bootMs": 123},
        })
        stopped = threading.Event()

        def fail(_ids):
            stopped.set()
            raise TimeoutError("transient failure")

        self.feed.sample(fail, stopped)
        self.assertEqual(self.feed.frame()["summary"]["node"]["memory"]["time"], metrics.iso(self.ms))
        with patch.object(metrics.time, "time_ns", return_value=(self.ms + guest.MAX_AGE_MS + 1) * 1000000):
            self.assertIsNone(self.feed.frame()["summary"])

    def test_batch_filters_foreign_containers_and_keeps_source_units(self):
        raw = self.collect(self.row, dict(self.row, id="b" * 64))
        self.assertEqual(set(raw["containers"]), {CID})
        self.assertEqual(
            raw["node"]["cpuNs"], 20 * 1_000_000_000 // guest.os.sysconf("SC_CLK_TCK")
        )
        self.feed.publish(raw)
        frame = self.feed.frame()
        self.assertEqual(
            (frame["nodeType"], frame["node"], frame["provider"]),
            ("sandbox", "node", "sail"),
        )
        self.assertEqual(
            self.feed.frame()["nodeCapacity"],
            {
                "cpuCores": guest.os.sysconf("SC_NPROCESSORS_ONLN"),
                "memoryBytes": 100 * 1024,
            },
        )
        with request(self.feed, "/stats/summary?only_cpu_and_memory=true") as response:
            self.assertEqual(
                (response.status, response.getheader("X-Paprika-Metrics-State")),
                (200, "ok"),
            )
            summary = json.load(response)
        self.assertEqual(summary["node"]["memory"]["availableBytes"], 30 * 1024)
        (pod,) = summary["pods"]
        self.assertEqual(pod["cpu"]["usageNanoCores"], 25_000_000)
        self.assertEqual(pod["memory"]["workingSetBytes"], 32)
        self.assertEqual(pod["containers"][0]["cpu"], pod["cpu"])

    def test_empty_partial_and_source_failure_are_distinct(self):
        with patch.object(guest, "read_engine", side_effect=OSError):
            self.feed.publish(guest.collect([CID], Path(self.proc.name)))
        self.assertEqual(self.feed.frame()["status"], "partial")
        self.assertEqual(self.feed.frame()["podSource"], "unavailable")
        self.assertEqual(self.feed.frame()["summary"]["pods"], [])
        partial = dict(self.row, latest=dict(self.row["latest"], cpu_cores=None))
        self.feed.publish(self.collect(partial))
        frame = self.feed.frame()
        self.assertEqual(frame["status"], "partial")
        self.assertNotIn("cpu", frame["summary"]["pods"][0])
        self.feed.bind({}, {})
        with patch.object(guest, "read_engine") as read:
            self.feed.publish(guest.collect([], Path(self.proc.name)))
            read.assert_not_called()
        self.assertEqual(self.feed.frame()["status"], "ok")
        self.assertEqual(self.feed.frame()["runningPods"], 0)

    def test_restart_removal_and_source_outage_stream_without_replaying_old_usage(self):
        self.feed.publish(self.collect(self.row))
        with request(self.feed, "/stats/stream") as response:
            frame = lambda: json.loads(response.readline())
            self.assertEqual(frame()["completePods"], 1)
            self.bind(self.ms - 1000)
            self.assertEqual(frame()["summary"]["pods"], [])
            self.feed.publish(
                self.collect(dict(self.row, started_unix_ms=self.ms - 1000))
            )
            self.assertEqual(frame()["completePods"], 1)
            self.feed.bind({}, {})
            self.assertEqual(frame()["runningPods"], 0)
            self.feed.publish(None)
            self.assertEqual(frame()["status"], "unavailable")
        with self.assertRaisesRegex(ValueError, "instance changed"):
            self.feed.publish(dict(self.collect(), hostname="elsewhere"))

    def test_clock_expiry_reboot_and_runtime_retention(self):
        raw = self.collect(self.row)
        self.feed.publish(raw)
        advanced = dict(
            raw,
            node=dict(
                raw["node"],
                timeMs=raw["node"]["timeMs"] + 1000,
                cpuNs=raw["node"]["cpuNs"] + 125_000_000,
            ),
        )
        self.feed.publish(advanced)
        self.assertEqual(advanced["node"]["nanoCores"], 125_000_000)
        rebooted = dict(raw, node=dict(raw["node"], bootMs=101000))
        self.feed.publish(rebooted)
        self.assertNotIn("nanoCores", rebooted["node"])
        with patch.object(
            time,
            "time_ns",
            return_value=(raw["node"]["timeMs"] + guest.MAX_AGE_MS + 1) * 1_000_000,
        ):
            with request(self.feed, "/stats/summary") as response:
                self.assertEqual(response.status, 503)
            self.assertFalse(self.collect(self.row)["containers"])
        self.assertFalse(self.collect(dict(self.row, state="exited"))["containers"])
        self.assertFalse(
            self.collect(dict(self.row, started_unix_ms=self.ms + 1))["containers"]
        )

    def test_parallel_subscribers_and_reconnect_share_latest_sample(self):
        raw = self.collect(self.row)
        self.feed.publish(raw)
        with (
            request(self.feed, "/stats/stream") as first,
            request(self.feed, "/stats/stream") as second,
        ):
            a, b = json.loads(first.readline()), json.loads(second.readline())
            self.assertEqual(a, b)
            self.feed.publish(None)
            self.assertEqual(json.loads(first.readline())["status"], "unavailable")
            self.assertEqual(json.loads(second.readline())["status"], "unavailable")
        self.feed.publish(raw)
        with request(self.feed, "/stats/stream") as resumed:
            latest = json.loads(resumed.readline())
            self.assertEqual(latest["completePods"], 1)
            self.assertGreater(latest["sequence"], a["sequence"])

    def test_bad_row_cannot_hide_other_pods_and_true_zero_is_preserved(self):
        idle = dict(self.row, latest=dict(self.row["latest"], cpu_cores=0))
        raw = self.collect({}, None, dict(self.row, latest={"t_unix_ms": None}), idle)
        self.assertEqual(raw["source"], "micropod")
        self.assertEqual(raw["containers"][CID]["usageNanoCores"], 0)

    def test_hosted_acceptance_checks_exact_uids_and_source(self):
        raw = self.collect(self.row)
        self.feed.publish(raw)
        frame = self.feed.frame()
        frame["summary"]["node"]["nodeName"] = lifecycle.NODE

        def observe(data, pods):
            response = io.BytesIO(json.dumps(data).encode() + b"\n")
            with patch.object(lifecycle, "urlopen", return_value=response):
                return lifecycle.metrics_observation("http://127.0.0.1:10450", pods)

        with patch.dict("os.environ", {"PAPRIKA_AGENT37_RUNTIME": "micropod"}):
            self.assertEqual(observe(frame, [{"uid": "uid"}]), frame)
            self.assertIsNone(observe(frame, [{"uid": "replaced"}]))
            self.assertIsNone(
                observe(dict(frame, podSource="unavailable"), [{"uid": "uid"}])
            )

    def test_stream_limit_and_unknown_paths(self):
        slots = threading.BoundedSemaphore(1)
        slots.acquire()
        with request(self.feed, "/stats/stream", slots) as response:
            self.assertEqual(response.status, 503)
        with request(self.feed, "/unknown") as response:
            self.assertEqual(response.status, 404)
