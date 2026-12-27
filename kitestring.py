"""Read Kitestring's armed deadline. Neither alarm source distinguishes pause from idle."""

import http.client
import json
import math
import os
import subprocess
import sys
import time
from pathlib import Path

_STATE = Path.home() / "Library/Application Support/Kitestring/pending-alarm.json"
_LIMIT = 16384
_PORT = 4747


def _desktop_start():
    if sys.platform != "darwin":
        return None
    # comm excludes command-line arguments. Ignore helper processes and other users.
    rows = subprocess.check_output(
        ["/bin/ps", "-ww", "-U", str(os.getuid()), "-o", "lstart=,comm="],
        env={"LC_ALL": "C"},
        timeout=1,
        stderr=subprocess.DEVNULL,
    )
    for row in rows.splitlines():
        if row.endswith(b"/Kitestring.app/Contents/MacOS/Kitestring"):
            return time.mktime(time.strptime(row[:24].decode("ascii")))
    return None


def _read(stream):
    data = stream.read(_LIMIT + 1)
    if len(data) > _LIMIT:
        raise ValueError
    return json.loads(data)


def _companion():
    # Direct loopback only, with no proxy, redirects, cookies or mutation requests.
    conn = http.client.HTTPConnection("127.0.0.1", _PORT, timeout=0.6)
    try:
        conn.request("GET", "/api/health")
        with conn.getresponse() as response:
            if (
                response.status != 200
                or response.headers.get_content_type() != "application/json"
            ):
                raise ValueError
            health = _read(response)
            if (
                not isinstance(health, dict)
                or health.get("ok") is not True
                or type(health.get("version")) is not int
                or health["version"] != 1
                or "alarm" not in health
            ):
                raise ValueError
            return health["alarm"]
    finally:
        conn.close()


def snapshot():
    """Prefer the running desktop. Never infer completion from an elapsed alarm."""
    try:
        started = _desktop_start()
        if started is None:
            alarm = _companion()
            hours = 24
        else:
            with _STATE.open("rb") as stream:
                # Desktop clears its file on launch and never restores old alarms.
                if os.fstat(stream.fileno()).st_mtime < started:
                    raise ValueError
                alarm = _read(stream)
            hours = 48
        if alarm is None:
            return {"status": "idle", "kind": "focus", "remaining": 0}
        if not isinstance(alarm, dict) or type(alarm.get("at")) not in (float, int):
            raise ValueError
        kind = alarm.get("kind")
        left = alarm["at"] / 1000 - time.time()
        if kind not in ("focus-done", "break-over") or not 0 < left <= hours * 3600:
            raise ValueError
        return {
            "status": "running",
            "kind": "focus" if kind == "focus-done" else "break",
            "remaining": math.ceil(left),
        }
    except (
        OSError,
        subprocess.SubprocessError,
        http.client.HTTPException,
        ValueError,
        OverflowError,
        RecursionError,
    ):
        return {"status": "unavailable", "kind": "focus", "remaining": 0}
