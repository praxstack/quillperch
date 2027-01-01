"""The desk helper alone, as on a computer without the Mac app.

A second helper stands in for the Kindle. This never runs on a Mac, where the
app has the desk.
"""

import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_sync import desk, open_page, pair, until


@contextmanager
def helper(binary, tool, port):
    proc = subprocess.Popen([binary, "-headless", "-sync-listen", f"127.0.0.1:{port}"])
    try:
        deadline = time.monotonic() + 10
        while subprocess.run(
            [tool, "status"], capture_output=True, check=False
        ).returncode:
            assert proc.poll() is None and time.monotonic() < deadline
            time.sleep(0.05)
        yield
    finally:
        proc.send_signal(signal.SIGTERM)
        assert proc.wait(timeout=15) == 0


def test_headless():
    if sys.platform == "darwin":
        return
    with tempfile.TemporaryDirectory(prefix="px") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        binary, tool, reader_app = root / "desk-server", root / "pixel", root / "pilot"
        subprocess.run([sys.executable, "kindle/offline/build.py", binary], check=True)
        subprocess.run([sys.executable, "kindle/pixel/build.py", tool], check=True)
        shutil.copy(binary, reader_app)
        port = 9447
        homes = pair(binary, reader_app, root, port)
        data = root / "data"
        data.mkdir(mode=0o700)
        homes["mac"].rename(data / "Sync")
        os.environ["QUILLPERCH_DATA"] = str(data)
        browsers = root / "browsers"
        browsers.mkdir()
        opener = browsers / "xdg-open"
        opener.write_text('#!/bin/sh\necho "$1" >"${0%/*}/address"\n')
        opener.chmod(0o700)
        path = f"{browsers}:{os.environ['PATH']}"

        def pixel(*args):
            done = subprocess.run(
                [tool, "--json", *args],
                capture_output=True,
                check=False,
                env=dict(os.environ, PATH=path),
            )
            return json.loads(done.stdout)

        def address():
            assert pixel("open")["open"] is True
            return (browsers / "address").read_text().strip()

        errors = []
        reader_args = ["-sync-home", homes["reader"]]
        with helper(binary, tool, port):
            browser = pw.chromium.launch()
            page = open_page(browser, address(), 900, 900, errors)
            pixel("task", "set", "1", "Written in a terminal")
            until(page, "state.tasks[0]==='Written in a terminal'")

            with desk(reader_app, root / "reader desk", *reader_args) as (_, url):
                kindle = open_page(browser, url, 600, 800, errors)
                until(kindle, "state.tasks[0]==='Written in a terminal'", 40000)
                kindle.evaluate("state.tasks[1]='Written on the Kindle';save();rows()")
                until(page, "state.tasks[1]==='Written on the Kindle'", 20000)
                assert pixel("status")["peer"]["state"] == "connected"
                page.locator("#peerSync").tap()
                words = page.locator("#peerWords")
                expect(words).to_contain_text("Your Kindle is connected")
                page.evaluate("page('home')")
                kindle.close()

            # Only what works without a Mac is offered.
            page.evaluate("page('watches')")
            page.locator("#openConnectors").tap()
            rows = page.locator(".connectorRow strong")
            expect(rows).to_have_text(
                [
                    "Calendar link",
                    "Obsidian or Markdown",
                    "Kindle highlights",
                    "Todoist",
                    "Notion",
                    "Claude Code",
                    "Codex",
                ]
            )

            # A newer page takes over. The older one keeps its words and saves nothing.
            newer = open_page(browser, address(), 900, 900, errors)
            page.evaluate("page('home');state.tasks[2]='Too late';save()")
            expect(page.locator("[role=status]").first).to_contain_text("Review edits")
            assert "Too late" not in json.dumps(pixel("show", "--raw"))

            # Closing the page leaves the desk running.
            newer.evaluate("page('watches')")
            newer.locator("#display").tap()
            expect(newer.locator("body")).to_contain_text("It still syncs")
            assert pixel("status")["ok"] is True
            browser.close()
        assert not errors, errors


if __name__ == "__main__":
    test_headless()
    print("Headless checks passed")
