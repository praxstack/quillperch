"""Exercise the real local Kitestring companion in isolation. No personal timers."""

import json
import os
import shutil
import socket
import subprocess
import tempfile
import threading
import time
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright

import desk
import kitestring
import pairing


def check(root):
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as p:
        home = Path(tmp)
        for source, destination in [
            ("desktop/alert-files.cjs", "desktop/alert-files.cjs"),
            ("scripts/companion.mjs", "scripts/companion.mjs"),
            ("public/_headers", "dist/_headers"),
        ]:
            (home / destination).parent.mkdir(exist_ok=True)
            shutil.copyfile(root / source, home / destination)
        state = home / "Library/Application Support/CustomPomodoro/alarm.json"
        state.parent.mkdir(parents=True)
        state.write_text(
            json.dumps(
                {
                    "kind": "focus-done",
                    "volume": 0,
                    "speak": False,
                    "alertSound": "none",
                    "at": int(time.time() * 1000) + 1200000,
                    "text": "fixture only",
                }
            )
        )
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]
        proc = subprocess.Popen(
            ["node", str(home / "scripts/companion.mjs"), str(port)],
            env=dict(os.environ, HOME=tmp),
            stdout=subprocess.DEVNULL,
        )
        try:
            with (
                patch.object(kitestring, "_PORT", port),
                patch.object(kitestring, "_desktop_start", return_value=None),
                patch.object(pairing, "ROOT", home / "pair"),
                patch.object(desk, "settings", {}),
                patch.object(
                    desk.agenda, "snapshot", return_value={"status": "unavailable"}
                ),
                patch.object(desk, "DATA", home),
                desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk) as server,
            ):
                threading.Thread(target=server.serve_forever, daemon=True).start()
                shells = sorted(
                    (Path.home() / "Library/Caches/ms-playwright").glob(
                        "chromium_headless_shell-*/*/chrome-headless-shell"
                    )
                )
                b = p.chromium.launch(
                    executable_path=str(shells[-1]) if shells else None
                )
                t = b.new_page(viewport={"width": 600, "height": 680})
                t.goto(
                    "http://127.0.0.1:" + str(server.server_port),
                    wait_until="networkidle",
                )
                assert proc.poll() is None
                t.click("#connect")
                t.fill("#pairCode", pairing.issue())
                t.click("#pairForm button")
                expect(t.locator("#timerInfo")).to_contain_text(
                    "Kitestring · focus · 20 min"
                )
                t.click("text=Back to desk")
                assert t.inner_text("#remaining") == "20 min"
                assert "fixture only" not in t.evaluate("JSON.stringify(alarm)")
                proc.terminate()
                proc.wait(timeout=4)
                t.evaluate("refreshFeeds()")
                expect(t.locator("#mode")).to_have_text("Focus")
                assert t.inner_text("#remaining") == "25 min"
                assert not t.evaluate("state.count || state.end")
                b.close()
                server.shutdown()
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=4)
    print("Isolated Kitestring companion → paired dashboard → offline recovery passed")


if __name__ == "__main__":
    import sys

    check(Path(sys.argv[1]))
