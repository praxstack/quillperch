"""An edit from the command line and one from an open page must both survive."""

import calendar
import json
import os
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from playwright.sync_api import expect, sync_playwright


def test_control():
    # Run where it is about noon, so midnight never passes during the test.
    ahead = 12 - time.gmtime().tm_hour
    zone = f"Etc/GMT{-ahead:+d}"
    os.environ["TZ"] = zone
    time.tzset()
    # Socket paths hold 103 bytes, so use the shortest private folder there is.
    with tempfile.TemporaryDirectory(prefix="px") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        server, tool, sock = root / "server", root / "pixel", root / "c.sock"
        for script, output in (("offline", server), ("pixel", tool)):
            subprocess.run(
                [sys.executable, f"kindle/{script}/build.py", output], check=True
            )
        # The Mac app hears that the socket could not open. It used to go to
        # an error output that nobody reads.
        (root / "open").mkdir()
        (root / "open").chmod(0o755)
        lost = subprocess.Popen(
            [server, "-supervised", "-isolated-port", "-create", "-store",
             root / "other", "-control", root / "open/c.sock"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        )  # fmt: skip
        try:
            assert lost.stdout.readline().startswith(b"http://127.0.0.1:")
            assert lost.stdout.readline() == b"control failed\n"
        finally:
            lost.stdin.close()
            lost.wait(timeout=10)
        proc = subprocess.Popen(
            [server, "-supervised", "-isolated-port", "-create", "-store",
             root / "desk", "-control", sock],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        )  # fmt: skip

        def pixel(*args):
            reply = subprocess.run(
                [tool, *args, "--json"],
                env=dict(os.environ, PIXEL_SOCKET=str(sock)),
                capture_output=True,
                check=True,
            )
            return json.loads(reply.stdout)

        try:
            url = proc.stdout.readline().decode().strip()
            browser = pw.chromium.launch()
            page = browser.new_page(
                viewport={"width": 600, "height": 800}, timezone_id=zone
            )
            errors, commands = [], []
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.on(
                "response",
                lambda r: r.url.endswith("/v2/commands") and commands.append(r.status),
            )
            # The page has not heard of the edit when it saves its own.
            page.route("**/v2/changes", lambda route: route.abort())
            page.goto(url)
            saved = page.locator("#connect")
            expect(saved).to_have_text("Saved here")
            pixel("task", "set", "1", "From the tool")
            page.evaluate("state.tasks[1]='From the page';save();rows();tick()")
            expect(page.locator("#rows")).to_contain_text("From the tool")
            expect(saved).to_have_text("Saved here")
            assert 409 in commands and commands[-1] == 200, commands
            tasks = pixel("show")["tasks"]
            assert [t["text"] for t in tasks[:2]] == ["From the tool", "From the page"]

            # Both writers in turn, with the page listening as usual.
            page.unroute("**/v2/changes")
            for n in range(5):
                pixel("note", "set", f"tool {n}", "--append")
                page.evaluate(f"state.tasks[2]='page {n}';save();tick()")
                pixel("event", "add", "tomorrow", "10:00", f"tool {n}")
            expect(saved).to_have_text("Saved here")

            desk = pixel("show")
            assert desk["note"].split("\n") == [f"tool {n}" for n in range(5)]
            assert len(desk["events"]) == 5 and desk["tasks"][2]["text"] == "page 4"
            # A change from elsewhere that the Faces page does not show leaves
            # its buttons alone. One that it shows arrives.
            page.evaluate("page('watches')")
            page.evaluate(
                "window.button = document.querySelector('#dialOptions button')"
            )
            pixel("note", "set", "Something else", "--append")
            page.wait_for_function(
                "() => JSON.stringify(state.journal).indexOf('Something else') > 0"
            )
            page.wait_for_timeout(200)
            assert page.evaluate("document.contains(window.button)")
            # The Pixel theme's line is written once, not twice every few seconds.
            page.evaluate(
                "page('home'); state.theme = 'pixel'; state.fixed = true; save(); tick()"
            )
            expect(page.locator("#phase")).to_have_text("My desk")
            assert (
                page.evaluate("""() => { var n = 0, see = new MutationObserver(function () {});
              see.observe(el('phase'), {childList: true, characterData: true, subtree: true});
              tick(); tick(); n = see.takeRecords().length; see.disconnect(); return n; }""")
                == 0
            )
            page.evaluate("state.theme = 'shelf'; save(); tick()")
            expect(saved).to_have_text("Saved here")
            # An open page hears of a new or withdrawn calendar copy at once.
            now = int(time.time())
            # Tomorrow as a whole day is one row.
            tomorrow = calendar.timegm(time.localtime(now)[:3] + (0, 0, 0)) + 86400
            feed = {
                "asof": now,
                "calendars": [{"id": "a" * 64, "name": "Study", "account": "One"}],
                "events": [
                    {"id": "b" * 64, "calendar": "a" * 64, "title": "Tutorial",
                     "start": tomorrow, "end": tomorrow + 86400, "allDay": True}
                ],
            }  # fmt: skip
            page.click("#agenda")
            for n, copy in enumerate((feed, dict(feed, calendars=[], events=[]))):
                body = json.dumps(dict(copy, asof=now + n))
                subprocess.run(
                    ["curl", "-sSf", "--unix-socket", sock, "-X", "PUT",
                     "-H", "Content-Type: application/json", "-d", body, "http://desk/agenda"],
                    check=True,
                )  # fmt: skip
                expect(page.locator("#agendaDays .what")).to_have_count(
                    1 - n, timeout=2000
                )
            # A quit that was given up must not happen when the save ends later.
            held, left = [], []
            page.route("**/v2/commands", held.append)
            page.on("request", lambda r: r.url.endswith("/v2/exit") and left.append(r))
            page.evaluate(
                "page('home');state.tasks[3]='late';save();el('display').click()"
            )
            while not held:
                page.wait_for_timeout(20)
            page.evaluate("readerDesk.stay()")
            held.pop().continue_()
            page.unroute("**/v2/commands")
            expect(saved).to_have_text("Saved here")
            page.wait_for_timeout(300)
            assert left == [] and pixel("show")["tasks"][3]["text"] == "late"
            assert page.locator("[role=dialog]").count() == 0 and errors == []
            browser.close()
        finally:
            proc.stdin.close()
            proc.wait(timeout=10)
    print("PASS an edit from the tool and an edit from the page both survive")


if __name__ == "__main__":
    test_control()
