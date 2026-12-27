"""Synthetic snapshots only. No calendar permission needed."""

import json
import subprocess
import unittest
from datetime import datetime
from pathlib import Path
from unittest.mock import patch

import agenda


@patch("agenda.APP", Path("/missing-calendar-app-for-test"))
@patch("agenda.subprocess.run")
class CalendarTests(unittest.TestCase):
    def test_poll_never_requests_access(self, run):
        run.return_value.stdout = b"[]"
        self.assertEqual(agenda.snapshot(), {"status": "ok", "intervals": []})
        command = run.call_args.args[0]
        self.assertEqual(len(command), 2)
        self.assertTrue(command[1].endswith("/agenda.swift"))
        self.assertEqual(run.call_args.kwargs["stderr"], subprocess.DEVNULL)
        self.assertTrue(run.call_args.kwargs["check"])

    def test_local_window(self, run):
        now = int(datetime(2026, 12, 31, 23, 55).timestamp())
        limit = int(datetime(2027, 1, 2).timestamp())
        ongoing = [now - 60, now + 60]
        future = [limit - 60, limit + 60]
        run.return_value.stdout = json.dumps(
            [future, ongoing, [now - 60, now], ongoing, [limit, limit + 60]]
        )
        with patch("agenda.time.time", return_value=now):
            self.assertEqual(
                agenda.snapshot(), {"status": "ok", "intervals": [ongoing, future]}
            )

    def test_legacy_helper_cannot_extend_feed_coverage(self, run):
        run.return_value.stdout = b"[[10,40],[80,125],[100,140]]"
        self.assertEqual(
            agenda.snapshot(window=(20, 100))["intervals"], [[20, 40], [80, 100]]
        )

    def test_continuous_busy_times(self, run):
        run.return_value.stdout = b"[[30,60],[10,40],[12,15],[60,70],[75,90]]"
        with patch("agenda.time.time", return_value=20):
            self.assertEqual(agenda.snapshot()["intervals"], [[10, 70], [75, 90]])

    def test_invalid_data_fails_closed(self, run):
        for data in [
            b"broken",
            b"{}",
            b'[[1,2,"title"]]',
            b'[[1,2],["name",4]]',
            b"[[true,5]]",
            b"[[10,1]]",
            b"[[1,1]]",
            b"[[1,1e40]]",
            b"\xff",
        ]:
            with self.subTest(data=data):
                run.return_value.stdout = data
                self.assertEqual(
                    agenda.snapshot(), {"status": "unavailable", "intervals": []}
                )

    def test_no_access_no_swift_or_timeout(self, run):
        for failure in [
            subprocess.CalledProcessError(1, "swift"),
            FileNotFoundError(),
            subprocess.TimeoutExpired("swift", 8),
        ]:
            run.side_effect = failure
            self.assertEqual(
                agenda.snapshot(), {"status": "unavailable", "intervals": []}
            )


if __name__ == "__main__":
    unittest.main()
