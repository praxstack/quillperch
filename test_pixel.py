"""Browser acceptance against an isolated server. Uses no personal sources."""

import tempfile
import threading
import time
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright

import desk
import pairing


def test_pixel():
    with tempfile.TemporaryDirectory() as temp, sync_playwright() as p:
        pairing.ROOT = Path(temp) / "pairing"
        desk.settings = {}
        desk.cached = None
        server = desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk)
        url = "http://127.0.0.1:" + str(server.server_port)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = p.chromium.launch(executable_path=str(shells[-1]) if shells else None)
        # A clock outage must not let the reader consume the wrong day's plan.
        for seconds, skew, date in [
            (-120, 300, "2026-12-31"),
            (120, -300, "2027-01-01"),
        ]:
            stamp = 1798761600 + seconds
            reader = browser.new_page()
            reader.add_init_script(
                f"Date.now=()=>{(stamp + skew) * 1000};"
                "localStorage.desk=JSON.stringify({day:'2026-12-31',done:[true],"
                "tomorrow:{date:'2027-01-01',tasks:['Next','B','C','D']}})"
            )
            reader.route("**/clock", lambda route: route.abort())
            with patch("desk.clock", return_value={"epoch": stamp, "offset": 0}):
                reader.goto(url, wait_until="networkidle")
                assert reader.evaluate("state.day") == date
                assert reader.evaluate("!!state.done[0] && !!state.tomorrow") == (
                    seconds < 0
                )
                assert reader.evaluate("state.tasks[0]==='Next'") == (seconds > 0)
            reader.close()
        panel = browser.new_page(viewport={"width": 600, "height": 800})
        key = "a" * 32
        panel.goto(url + "/?panel=" + key, wait_until="networkidle")
        assert panel.url == url + "/"
        assert panel.evaluate(
            "state.face==='both' && state.format==='12' && state.rotation==='portrait' && state.quote==='start'"
        )
        assert desk.panel_state("check", key.encode()) == 1
        expect(panel.locator("#display")).to_have_text("Exit desk")
        with panel.expect_response("**/panel/exit"):
            panel.click("#display")
        assert desk.panel_state("check", key.encode()) == 0
        expect(panel.locator("#display")).to_have_text("Desk mode")
        panel.close()
        t = browser.new_page(viewport={"width": 600, "height": 680})
        errors = []
        t.on("pageerror", lambda e: errors.append(str(e)))
        t.add_init_script(
            "if(!localStorage.desk)localStorage.desk=JSON.stringify({sun:{}})"
        )
        t.goto(url, wait_until="networkidle")
        for w, h in [
            (320, 540),
            (360, 600),
            (480, 640),
            (600, 660),
            (600, 680),
            (600, 745),
            (600, 800),
            (758, 905),
        ]:
            t.set_viewport_size({"width": w, "height": h})
            height, width = t.evaluate(
                "[document.body.scrollHeight,document.documentElement.scrollWidth]"
            )
            assert height <= h and width <= w, (w, h, height, width)
            for selector in ["#start", ".mark", "#agenda", "#due"]:
                box = t.locator(selector).first.bounding_box()
                assert box["height"] >= 44, (selector, box)
        t.set_viewport_size({"width": 600, "height": 680})
        for h, period in [
            (4, "night"),
            (5, "morning"),
            (10, "study"),
            (18, "evening"),
            (22, "night"),
        ]:
            t.evaluate(
                "(h)=>{window.now=function(){var d=new Date(Date.now()+utcShift);d.setUTCHours(h);return d};tick()}",
                h,
            )
            assert t.get_attribute("body", "data-period") == period
        t.click("#pet")
        t.reload(wait_until="networkidle")
        assert t.evaluate("state.pet") == "rabbit"
        t.click("#pet")
        assert t.evaluate("state.pet") == "owl"
        for name in ["fox", "bear", "penguin", "frog"]:
            t.click("#pet")
            assert t.evaluate("state.pet") == name
        t.click("#pet")
        assert t.evaluate("state.pet") == "cat"
        t.click("#start")
        assert t.evaluate("drawn") == "catfocus"
        t.click("#start")
        t.click("text=Break")
        t.click("#start")
        assert t.evaluate("drawn") == "catbreak"
        t.click("text=25 min")
        for i in range(4):
            t.locator(".mark").nth(i).click()
        assert t.evaluate("drawn") == "catdone"
        t.evaluate("state.localSelected=false;save()")
        stamp = int(time.time())
        remote = {"status": "running", "remaining": 400, "kind": "focus"}
        with (
            patch("desk.kitestring.snapshot", return_value=remote),
            patch(
                "desk.agenda.snapshot",
                return_value={"status": "ok", "intervals": [[stamp - 10, stamp + 900]]},
            ),
        ):
            t.click("#connect")
            t.fill("#pairCode", pairing.issue())
            t.click("#pairForm button")
            expect(t.locator("#timerInfo")).to_contain_text("Kitestring · focus")
            expect(t.locator("#calendarInfo")).to_contain_text("Mac Calendar")
            expect(t.locator("#timerInfo")).to_contain_text("Checked")
            t.route("**/timer", lambda route: route.abort())
            t.evaluate("timerPoll(false)")
            t.wait_for_function("alarm===null")
            expect(t.locator("#timerInfo")).to_contain_text("unavailable · Checked")
            assert not t.evaluate("readMirror()")
            t.reload(wait_until="networkidle")
            expect(t.locator("#agenda")).to_contain_text("Busy")
            assert t.evaluate("connected && !alarm")
            t.unroute("**/timer")
            t.evaluate("timerPoll(false)")
            expect(t.locator("#agenda")).to_contain_text("Busy")
            expect(t.locator("#mode")).to_contain_text("Kitestring")
            assert not t.evaluate("state.end")
            t.evaluate("alarm.asof-=100;el('start').click()")
            assert t.evaluate("state.localSelected && !state.end && state.left===1500")
            t.click("text=50 min")
            assert t.inner_text("#remaining") == "50 min"
            t.click("text=Break")
            assert (
                t.inner_text("#mode") == "Break"
                and t.inner_text("#remaining") == "5 min"
            )
            assert "Busy" not in t.evaluate("localStorage.desk")
            t.evaluate("alarm.asof-=100;tick()")
            expect(t.locator("#connect")).to_contain_text("stale")
            assert t.evaluate("state.count") == 0
            t.evaluate("busy.checked-=400;tick()")
            expect(t.locator("#agenda")).to_contain_text("Stale")
            t.route(
                "**/busy",
                lambda route: route.fulfill(
                    json={
                        "checked": stamp,
                        "asof": 1e20,
                        "status": "ok",
                        "intervals": [],
                    }
                ),
            )
            t.evaluate("refreshFeeds()")
            t.wait_for_function("busy===null")
            assert t.inner_text("#agenda") == "Calendar unavailable"
            t.unroute("**/busy")
            t.route("**/forget", lambda route: route.abort())
            t.evaluate("forgetMac()")
            t.wait_for_function("state.disconnectPending && !disconnecting")
            t.reload(wait_until="networkidle")
            assert t.evaluate(
                "state.disconnectPending && !connected && !alarm && !busy"
            )
            t.unroute("**/forget")
            t.evaluate("refreshFeeds()")
            t.wait_for_function("!state.disconnectPending")
            t.evaluate("refreshFeeds()")
            t.wait_for_function("checked")
            assert not t.evaluate("connected")
            pairing.revoke()
            t.evaluate("refreshFeeds()")
            expect(t.locator("#connect")).to_have_text("Pair Mac")
            assert not t.evaluate("busy||alarm")
            t.click("#display")
            expect(t.locator("#displayStatus")).to_contain_text("Full")
            t.click("#display")
            expect(t.locator("#displayStatus")).to_be_empty()
        t.click("#faces")
        t.locator("#faceOptions button").nth(2).click()
        t.locator("#formatOptions button").nth(1).click()
        t.locator("#quoteOptions button").nth(1).click()
        t.locator("#rotationOptions button").nth(1).click()
        assert t.get_attribute("body", "data-face") == "both"
        assert t.get_attribute("body", "data-rotation") == "left"
        assert t.get_attribute("body", "data-quote") == "on"
        assert t.evaluate("el('frame').scrollWidth <= el('frame').clientWidth")
        t.reload(wait_until="networkidle")
        assert t.evaluate(
            "state.face==='both' && state.format==='12' && state.rotation==='left' && state.quote==='mix'"
        )
        t.click("#faces")
        t.locator("#faceOptions button").nth(0).click()
        t.locator("#formatOptions button").nth(0).click()
        t.locator("#quoteOptions button").nth(0).click()
        t.locator("#rotationOptions button").nth(0).click()
        assert not errors, errors
        browser.close()
        server.shutdown()
        server.server_close()


if __name__ == "__main__":
    test_pixel()
    print("Pixel checks passed")
