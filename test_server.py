import json
import tempfile
import threading
import time
import unittest
from datetime import datetime
from pathlib import Path
from unittest.mock import patch
from urllib.error import HTTPError
from urllib.request import HTTPCookieProcessor, ProxyHandler, Request, build_opener
from zoneinfo import ZoneInfo

import desk
import pairing


class DeskTest(unittest.TestCase):
    def setUp(self):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        self.base = Path(d.name)
        for obj, name, value in [
            (pairing, "ROOT", self.base / "codes"),
            (desk, "DATA", self.base),
            (desk, "cached", None),
            (desk, "panel_leases", {}),
        ]:
            m = patch.object(obj, name, value)
            m.start()
            self.addCleanup(m.stop)
        self.server = desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk)
        threading.Thread(
            target=self.server.serve_forever,
            kwargs={"poll_interval": 0.02},
            daemon=True,
        ).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.url = "http://127.0.0.1:" + str(self.server.server_port)
        self.client = build_opener(ProxyHandler({}), HTTPCookieProcessor())

    def req(self, path, status=200, data=None, **headers):
        req = Request(self.url + path, headers={"X-Desk": "1", **headers}, data=data)
        try:
            res = self.client.open(req, timeout=3)
        except HTTPError as e:
            res = e
        with res:
            self.assertEqual(res.code, status)
            self.assertEqual(res.headers["Cache-Control"], "no-store")
            return json.load(res)

    def test_panel_does_not_grant_reader_access(self):
        key = b"1" * 32
        with (
            patch("desk.time.monotonic", return_value=10) as now,
        ):
            self.req("/panel/pulse", 400, b"bad")
            self.assertEqual(self.req("/panel/pulse", data=key), 1)
            self.assertEqual(self.req("/panel/check", data=b"2" * 32), 0)
            self.req("/busy", 401)
            self.req("/timer", 401)
            now.return_value = 35
            self.assertEqual(self.req("/panel/check", data=key), 0)
            self.req("/panel/pulse", data=key)
            self.assertEqual(self.req("/panel/exit", data=key), 0)
            self.assertEqual(self.req("/panel/check", data=key), 0)

    def test_panel_independence(self):
        first, second = b"a" * 32, b"b" * 32
        self.req("/panel/pulse", data=first)
        self.req("/panel/pulse", data=second)
        self.assertEqual(self.req("/panel/check", data=first), 1)
        self.req("/panel/exit", data=first)
        self.assertEqual(self.req("/panel/check", data=second), 1)

    def test_panel_capacity_and_renewal(self):
        first, second, third = [letter * 32 for letter in (b"a", b"b", b"c")]
        with (
            patch("desk.MAX_PANELS", 2),
            patch("desk.time.monotonic", return_value=10) as now,
        ):
            self.assertEqual(desk.panel_state("pulse", first), 1)
            self.assertEqual(desk.panel_state("pulse", second), 1)
            now.return_value = 20
            self.assertEqual(desk.panel_state("pulse", third), 0)
            self.assertEqual(desk.panel_state("pulse", first), 1)
            now.return_value = 34
            self.assertEqual(desk.panel_state("pulse", third), 1)
            self.assertEqual(desk.panel_state("check", first), 1)
            self.assertEqual(desk.panel_state("check", second), 0)

    def test_calendar_transition_offsets(self):
        self.req("/pair", 200, pairing.issue().encode())
        with patch("desk.zone", ZoneInfo("Europe/London")):
            for date, expected in [
                ("2027-03-28", [0, 3600]),
                ("2027-10-31", [3600, 0]),
            ]:
                start = int(
                    datetime.fromisoformat(date + "T00:30:00+00:00").timestamp()
                )
                end = start + 3600
                desk.cached = None
                with patch(
                    "desk.agenda.snapshot",
                    return_value={"status": "ok", "intervals": [[start, end]]},
                ):
                    result = self.req("/busy")
                self.assertEqual(
                    [result["offsets"][str(x)] for x in (start, end)], expected
                )

    def test_auth(self):
        with patch("desk.agenda.snapshot") as check:
            self.req("/busy", 401)
            self.req("/timer", 401)
            self.req("/pair", 403, pairing.issue().encode(), Origin="http://elsewhere")
            self.req("/pair", 403, pairing.issue().encode(), Host="example.com")
            self.req("/config.json", 404)
            self.req("/pair", 200, pairing.issue().encode())
            self.req("/busy", 401, **{"X-Desk": "0"})
            pairing.revoke()
            self.req("/busy", 401)
            check.assert_not_called()

    def test_calendar_coverage(self):
        now = int(time.time())
        with patch("desk.agenda.snapshot", return_value={"status": "unavailable"}):
            (self.base / "google-busy.json").write_text(
                json.dumps(
                    {
                        "asof": now - 60,
                        "until": now + 60,
                        "intervals": [[now - 3600, now + 7200]],
                    }
                )
            )
            data = desk.calendar_data()
            self.assertEqual(data["intervals"], [[now - 60, now + 60]])
            self.assertIn(str(now + 60), data["offsets"])
            with patch("desk.time.time", return_value=now + 60):
                self.assertEqual(desk.calendar_data()["status"], "unavailable")

    def test_snapshot(self):
        with patch("desk.agenda.snapshot", return_value={"status": "unavailable"}):
            self.req("/pair", 200, pairing.issue().encode())
            p = self.base / "google-busy.json"
            now = int(time.time())
            for until, slots, expected in [
                (now - 1, [], "unavailable"),
                (now + 90, {}, "unavailable"),
                (now + 900, [[1, "private"]], "unavailable"),
                (now + 900, [[now, now + 60]], "snapshot"),
            ]:
                desk.cached = None
                p.write_text(
                    json.dumps(
                        {
                            "title": "secret",
                            "asof": now,
                            "until": until,
                            "intervals": slots,
                        }
                    )
                )
                result = self.req("/busy")
                self.assertEqual(result["status"], expected)
                self.assertNotIn("secret", str(result))
            self.req("/forget", 200, b"")
            self.req("/timer", 401)


if __name__ == "__main__":
    unittest.main()
