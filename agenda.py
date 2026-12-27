"""Read local Calendar as anonymous busy intervals. Never request access on a poll."""

import json
import subprocess
import tempfile
import time
from datetime import datetime, timedelta
from pathlib import Path

APP = Path.home() / "Library/Application Support/KindleDesk/Kindle Desk Calendar.app"


def _read():
    if APP.is_dir():
        with tempfile.TemporaryDirectory() as folder:
            output = Path(folder) / "times.json"
            # LaunchServices keeps permission attribution on the same named app.
            subprocess.run(
                ["/usr/bin/open", "-n", "-W", "-g", "--stdout", str(output), str(APP)],
                stdin=subprocess.DEVNULL,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                timeout=8,
                check=True,
            )
            return output.read_bytes()
    return subprocess.run(
        ["/usr/bin/swift", str(Path(__file__).resolve().with_suffix(".swift"))],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        check=True,
        timeout=8,
    ).stdout


def merged_intervals(rows):
    """Combine overlapping or adjacent blocks from either calendar source."""
    result = []
    for start, end in sorted(rows):
        if result and start <= result[-1][1]:
            result[-1][1] = max(result[-1][1], end)
        else:
            result.append([start, end])
    return result


def window_end(now):
    midnight = datetime.fromtimestamp(now).replace(
        hour=0, minute=0, second=0, microsecond=0
    )
    return int((midnight + timedelta(days=2)).timestamp())


def snapshot(*, window=None):
    """Include ongoing events and those starting before the end of tomorrow."""
    try:
        rows = json.loads(_read())
        if not isinstance(rows, list):
            raise TypeError
        if window is None:
            now = time.time()
            until = window_end(now)
        else:
            now, until = window
        intervals = set()
        for row in rows:
            if (
                not isinstance(row, list)
                or len(row) != 2
                or any(type(value) is not int for value in row)
            ):
                raise ValueError
            start, end = row
            if not 0 <= start < end <= 253402300799:
                raise ValueError
            if start < until and end > now:
                if window is not None:
                    # Older installed helpers return whole events across either boundary.
                    start, end = max(start, now), min(end, until)
                intervals.add((start, end))
        return {"status": "ok", "intervals": merged_intervals(intervals)}
    except (OSError, subprocess.SubprocessError, TypeError, ValueError, RecursionError):
        return {"status": "unavailable", "intervals": []}
