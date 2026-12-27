import json
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from unittest.mock import patch

import kitestring as k


class KitestringTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.state = Path(folder.name) / "pending-alarm.json"
        for mock in (
            patch.object(k, "_STATE", self.state),
            patch.object(k.time, "time", return_value=1000),
            patch.object(k.sys, "platform", "darwin"),
        ):
            mock.start()
            self.addCleanup(mock.stop)

    @patch.object(
        k.subprocess,
        "check_output",
        return_value=(
            b"Thu Dec 17 15:02:13 2020     /Applications/Kitestring.app/Contents/MacOS/Kitestring\n"
        ),
    )
    def test_desktop(self, ps):
        self.assertIsNotNone(k._desktop_start())
        data = b'{"at":1001001,"kind":"focus-done","text":"private","announcement":{"phase":"break"}}'
        self.state.write_bytes(data)
        with patch.object(k, "_companion") as companion:
            self.assertEqual(
                k.snapshot(), {"status": "running", "kind": "focus", "remaining": 2}
            )
            self.assertEqual(self.state.read_bytes(), data)
            self.state.write_bytes(b"null")
            self.assertEqual(k.snapshot()["status"], "idle")
            companion.assert_not_called()

    @patch.object(k, "_desktop_start", return_value=1)
    def test_reject_bad_or_expired_alarms(self, start):
        self.assertEqual(k.snapshot()["status"], "unavailable")
        for data in (
            b"{",
            b"[]",
            b"null" + b" " * k._LIMIT,
            b'{"at":true,"kind":"focus-done"}',
            b'{"at":1000000,"kind":"focus-done"}',
            b'{"at":1000100,"kind":"other"}',
            b'{"at":1e50,"kind":"break-over"}',
            b'{"at":NaN,"kind":"break-over"}',
        ):
            with self.subTest(data=data[:40]):
                self.state.write_bytes(data)
                self.assertEqual(k.snapshot()["status"], "unavailable")
        self.state.write_bytes(b'{"at":1001000,"kind":"break-over"}')
        start.return_value = self.state.stat().st_mtime + 1
        self.assertEqual(k.snapshot()["status"], "unavailable")

    @patch.object(k, "_desktop_start", return_value=None)
    def test_loopback_and_loss(self, start):
        calls = []
        health = {
            "version": 1,
            "ok": True,
            "alarm": {"kind": "break-over", "at": 1042000, "text": "private"},
        }

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                calls.append(self.path)
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps(health).encode())

            def log_message(self, *args):
                pass

        with HTTPServer(("127.0.0.1", 0), Handler) as server:
            thread = threading.Thread(
                target=server.serve_forever, args=(0.02,), daemon=True
            )
            thread.start()
            port = server.server_port
            try:
                with patch.object(k, "_PORT", port):
                    self.assertEqual(
                        k.snapshot(),
                        {"status": "running", "kind": "break", "remaining": 42},
                    )
                    health["alarm"] = None
                    self.assertEqual(k.snapshot()["status"], "idle")
                    health["version"] = True
                    self.assertEqual(k.snapshot()["status"], "unavailable")
                    self.assertEqual(calls, ["/api/health"] * 3)
            finally:
                server.shutdown()
                thread.join(1)
        with patch.object(k, "_PORT", port):
            self.assertEqual(k.snapshot()["status"], "unavailable")


if __name__ == "__main__":
    unittest.main()
