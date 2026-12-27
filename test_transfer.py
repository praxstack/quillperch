"""End-to-end migration with synthetic data, a fresh profile and no real feeds."""

import json
import subprocess
import sys
import tempfile
import threading
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright

import desk
import pairing
from test_offline import load, running


def test_transfer():
    with (
        tempfile.TemporaryDirectory() as tmp,
        sync_playwright() as pw,
        patch.object(pairing, "ROOT", Path(tmp) / "pairing"),
        patch.object(desk, "settings", {}),
        patch.object(desk, "zone", None),
        desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk) as http,
    ):
        root = Path(tmp)
        binary = root / "pilot"
        subprocess.run([sys.executable, "kindle/offline/build.py", binary], check=True)
        threading.Thread(target=http.serve_forever, daemon=True).start()
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        page = browser.new_page()
        origin = f"http://127.0.0.1:{http.server_port}"
        page.goto(origin, wait_until="networkidle")
        exported = page.evaluate("""()=>{
          state.tasks=["Read a page","Write one line","",""];
          state.done=[true,null,false];
          state.journal[day()]="Private fixture";
          state.drafts={task2:{day:day(),value:"Priority still in progress"}};
          state.history[day()]=75;
          state.events=[{time:day()+"T18:00",title:"Test event"}];
          state.sun={time:[day()],sunrise:[day()+"T06:32"],sunset:[day()+"T18:30"],precipitation_probability_max:[0]};
          state.extra=[["Label","Prompt","Answer"]];
          state.reviews[7]={days:1,due:Date.now()+86400000};
          state.face="both";state.format="12";state.rotation="right";state.quote="focus";
          state.theme="quiet";state.pet="owl";
          state.tomorrow={date:offset(1),tasks:["One","","",""]};
          reset(50);toggle();return localStorage.desk;
        }""")
        page.goto(origin + "/recover")
        source = root / "old.json"
        with page.expect_download() as download:
            page.click("#download")
        download.value.save_as(source)
        assert source.read_text() == exported == page.evaluate("localStorage.desk")
        page.close()
        http.shutdown()
        errors, requests = [], []

        def transfer(action, file, *args):
            return subprocess.run(
                [binary, "-transfer", action, "-file", file, *args],
                check=True,
                capture_output=True,
            ).stdout

        def restore(file, target):
            raw = transfer("preview", file)
            assert b"Private fixture" not in raw and b"Test event" not in raw
            info = json.loads(raw)
            assert info["Entries"] == 1 and info["Minutes"] == 75 and info["Cards"] == 1
            assert (
                info["Events"] == 1 and info["Priorities"] == 2 and info["Interrupted"]
            )
            transfer("restore", file, "-store", target, "-expected", info["Digest"])
            return info

        starter = root / "Reader Copy first"
        subprocess.run([binary, "-new-reader-copy", starter], check=True, timeout=5)
        assert {path.name for path in starter.iterdir()} == {"state.A", "state.B"}
        with running(binary, starter) as (proc, url):
            page = load(browser, url, 800, requests, errors)
            assert page.evaluate("""() => state.tasks.join("") === "" &&
                state.theme === "pixel" && state.pet === "cat" && state.face === "both" &&
                state.format === "12" && state.rotation === "portrait" &&
                state.quote === "start" && !state.end && state.left === 1500 &&
                !state.extra.length && !state.events.length && !Object.keys(state.journal).length""")
            page.click("#display")
            assert proc.wait(timeout=5) == 0
            page.close()

        first = root / "first"
        info = restore(source, first)
        assert info["Legacy"] and info["Seconds"] == 3000
        backup = root / "backup.json"
        with running(binary, first) as (proc, url):
            page = load(browser, url, 680, requests, errors)
            saved = json.loads(exported)
            current = page.evaluate("state")
            for key in (
                "day",
                "tasks",
                "done",
                "journal",
                "drafts",
                "history",
                "tomorrow",
                "events",
                "extra",
                "reviews",
                "face",
                "format",
                "rotation",
                "quote",
                "theme",
                "pet",
            ):
                assert saved[key] == current[key], key
            assert page.evaluate("!state.end && state.left===3000")
            assert "6:32 AM" in page.text_content("#rise")
            # Rotate the presentation order after the original card opens.
            page.tap("#due")
            expect(page.locator("#question")).to_contain_text("P(A)")
            assert page.evaluate("deckV1.map(c => [c.id, c.subject])") == [
                [str(i), subject]
                for i, subject in enumerate(
                    [
                        "Probability",
                        "Linear algebra",
                        "Algorithms",
                        "Databases",
                        "Machine learning",
                        "Calculus",
                        "AI",
                    ]
                )
            ]
            page.evaluate("deck.reverse()")
            page.tap("#reveal")
            expect(page.locator("#answer")).to_contain_text("inclusion")
            page.tap("#grade button:last-child")
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate("state.reviews[0].days === 2 && !state.reviews[6]")
            assert page.evaluate("state.reviews[7].due") == saved["reviews"]["7"]["due"]
            page.tap("#panel > button")
            # Add a true duplicate using the UI and distinguish the two copies.
            page.evaluate("""() => reviewDeskEdits([[
              {kind:"IdentifyEvents"},
              {kind:"RemoveEvent",value:state.events[0]}
            ]], function(){})""")
            conflict = page.get_by_role("dialog", name="Unsaved changes")
            expect(conflict).to_contain_text("Test event")
            expect(conflict).not_to_contain_text("undefined")
            conflict.get_by_role("button", name="Keep this desk open").tap()
            page.tap("#agenda")
            page.fill("#when", saved["day"])
            page.fill("#hour", "18:00")
            page.fill("#title", "Test event")
            page.tap("#event button")
            # After six in the evening the desk asks before it keeps the time.
            if page.locator("#eventHint").is_visible():
                expect(page.locator("#eventHint")).to_contain_text("already past")
                page.tap("#event button")
            expect(page.locator("#connect")).to_have_text("Saved here")
            events = page.evaluate("state.events")
            assert len(events) == 2 and events[0]["id"] != events[1]["id"]
            assert events[0]["time"] == events[1]["time"]
            page.tap("#agenda")
            page.locator("#events button").first.tap()
            page.locator("#events button").first.tap()
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate("state.events") == events[1:]
            page.tap("#panel > button")
            page.tap("#start")
            expect(page.locator("#connect")).to_have_text("Saved here")
            transfer("export", backup, "-store", first)
            assert page.evaluate("state.end>0")
            page.tap("#display")
            assert proc.wait(timeout=5) == 0
            page.close()
        before = {p.name: p.read_bytes() for p in first.iterdir()}
        second = root / "second"
        info = restore(backup, second)
        assert not info["Legacy"] and 0 < info["Seconds"] <= 3000
        with running(binary, second) as (proc, url):
            page = load(browser, url, 800, requests, errors)
            assert page.evaluate("!state.end && state.history[day()]===75")
            assert page.evaluate("state.left") == info["Seconds"]
            assert page.evaluate("state.events") == events[1:]
            assert page.evaluate("state.reviews[0].days === 2 && !state.reviews[6]")
            assert page.evaluate("state.reviews[7].due") == saved["reviews"]["7"]["due"]
            page.tap(".mark")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#display")
            assert proc.wait(timeout=5) == 0
            page.close()
        assert {p.name: p.read_bytes() for p in first.iterdir()} == before
        assert source.read_text() == exported
        assert not errors and set(requests) == {"127.0.0.1:8788"}
        browser.close()


if __name__ == "__main__":
    test_transfer()
    print("Hosted export, isolated restore, portable backup and second restore passed")
