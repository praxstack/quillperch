"""Exercise the embedded offline pilot in a disposable profile and directory."""

import subprocess
import sys
import tempfile
from contextlib import contextmanager
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

from test_faces import matrix


@contextmanager
def running(binary, folder, create=False):
    args = [binary, "-store", folder]
    if create:
        args.append("-create")
    proc = subprocess.Popen(args, stdout=subprocess.PIPE, text=True)
    try:
        url = proc.stdout.readline().strip()
        if not url.startswith("http://127.0.0.1:8788/#"):
            raise AssertionError("No private launch grant")
        yield proc, url
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=5)
        proc.stdout.close()


def load(browser, url, height, requests, errors):
    page = browser.new_page(has_touch=True, viewport={"width": 600, "height": height})
    page.set_default_timeout(30000)
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.on("request", lambda req: requests.append(urlsplit(req.url).netloc))
    page.goto(url)
    expect(page.locator("#connect")).to_have_text("Saved here")
    assert page.url == "http://127.0.0.1:8788/"
    assert page.evaluate("localStorage.length===0")
    return page


def test_offline():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        binary = Path(tmp) / "pilot"
        folder = Path(tmp) / "desk"
        subprocess.run([sys.executable, "kindle/offline/build.py", binary], check=True)
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        errors, requests = [], []
        with running(binary, folder, True) as (proc, url):
            page = load(browser, url, 680, requests, errors)
            assert page.evaluate(
                "state.face==='both' && state.format==='12' && state.quote==='start'"
            )
            # Only a successful dismissal removes recovery text.
            entry = {"name": "A", "items": [{"kind": "priority", "text": "Saved A"}]}
            page.route(
                "**/v2/kept",
                lambda r: (
                    r.fulfill(status=503)
                    if r.request.post_data
                    else r.fulfill(json={"kept": [entry], "pairDays": -1})
                ),
            )
            page.reload()
            page.get_by_role("button", name="See it").click()
            expect(page.locator("#editConflict")).to_contain_text("Saved A")
            page.get_by_role("button", name="Do not show again").click()
            expect(page.get_by_role("button", name="See it")).to_be_visible()
            page.unroute("**/v2/kept")
            page.reload()
            expect(page.locator("#connect")).to_have_text("Saved here")
            matrix(page)
            page.reload()
            expect(page.locator("#connect")).to_have_text("Saved here")
            for position in (2, 3, 1):
                page.tap("#faces")
                page.tap(f"#rotationOptions button:nth-child({position})")
                page.tap("#faces")
                page.tap("#daylightSetup")
                page.tap("#sunLatitude")
                if position != 1:
                    expect(page.locator("#keyboardBack")).to_be_visible()
                page.fill("#sunLatitude", "-33.9")
                page.fill("#sunLongitude", "151.2")
                expect(page.locator("#solarStatus")).to_contain_text("Sunrise")
                page.tap("#applyDaylight")
                expect(page.locator("#connect")).to_have_text("Saved here")
                expect(page.locator("#home")).to_be_visible()
                expect(page.locator("#keyboardBack")).to_be_hidden()
                assert page.evaluate("state.solar") == [-339, 1512]
            stranger = browser.new_page()
            stranger.goto(url)
            expect(stranger.get_by_role("status").first).to_contain_text("Desk locked")
            assert not stranger.is_visible("#home")
            stranger.close()

            def lose_reply(route):
                result = route.fetch()
                assert result.status == 200
                route.abort("failed")

            page.route("**/v2/commands", lose_reply, times=1)
            page.tap(".row button + button")
            page.fill("#task", "A synthetic priority ✓")
            assert not page.evaluate("readerDesk.readyForBackup()")
            page.tap("#edit button")
            expect(page.locator("#connect")).to_have_text("Unsaved")
            assert not page.evaluate("readerDesk.readyForBackup()")
            page.evaluate("location.hash='a'.repeat(48)")
            page.wait_for_function("!location.hash")
            expect(page.locator("#connect")).to_have_text("Unsaved")
            assert page.evaluate("state.tasks[0]") == "A synthetic priority ✓"
            page.tap(".mark")
            # A failed save must not hold the owner in the desk. Exit offers a
            # way out and keeps Retry.
            page.get_by_role("button", name="Exit desk").tap()
            expect(
                page.get_by_role("button", name="Exit without saving")
            ).to_be_visible()
            page.get_by_role("button", name="Retry").tap()
            expect(page.locator("#connect")).to_have_text("Saved here")
            expect(
                page.get_by_role("button", name="Exit without saving")
            ).to_have_count(0)
            assert page.evaluate("readerDesk.readyForBackup()")
            page.reload()
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate(
                "state.done[0] && state.tasks[0]==='A synthetic priority ✓'"
            )
            page.tap("#planning")
            page.fill("#notes", "A test reflection")
            page.locator("#next input").nth(2).fill("Review tomorrow")
            page.tap("#journal button")
            page.tap("#due")
            page.tap("#reveal")
            # Not "text=Good": between 5 and 10 in the morning that finds the greeting first.
            page.get_by_role("button", name="Good", exact=True).tap()
            page.tap("#panel > button")
            page.tap("#faces")
            page.tap("#rotationOptions button:nth-child(2)")
            page.tap("#start")
            expect(page.locator("#connect")).to_have_text("Saved here")
            saved = page.evaluate(
                "[state.tasks,state.done,state.journal,state.tomorrow,state.reviews,state.end,state.rotation]"
            )
            assert (
                saved[0][0] == "A synthetic priority ✓"
                and saved[1][0]
                and saved[4]["0"]["days"] == 2
            )
            assert saved[5] > 0 and saved[6] == "left"
            page.reload()
            expect(page.locator("#start")).to_have_text("Pause")
            page.close()
            proc.kill()
            proc.wait(timeout=5)
        with running(binary, folder) as (proc, url):
            page = load(browser, url, 800, requests, errors)
            assert saved == page.evaluate(
                "[state.tasks,state.done,state.journal,state.tomorrow,state.reviews,state.end,state.rotation]"
            )
            page.tap("#start")
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate("!state.end && state.left>0")
            for index in [3, 1]:
                page.tap("#faces")
                page.tap(f"#rotationOptions button:nth-child({index})")
                expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#due")
            # A card of spaces could be added and never removed.
            cards = page.evaluate("state.extra.length")
            for q, a in ((" ", " "), ("A question", "  "), ("", "An answer")):
                page.fill("#q", q)
                page.fill("#a", a)
                page.tap("#addcard button")
                expect(page.locator("#cardHint")).to_be_visible()
                assert page.evaluate("state.extra.length") == cards
            page.fill("#a", "")
            page.fill("#q", "Draft question")
            page.tap("#panel > button")
            page.tap("#agenda")
            page.fill("#title", "Draft event")
            page.tap("#panel > button")
            page.tap(".row button + button")
            page.fill("#task", "Unsubmitted task")
            page.tap("#planning")
            page.fill("#notes", "Unsubmitted draft")
            page.locator("#next input").first.fill("Draft for tomorrow")
            page.tap("#display")
            expect(page.locator("body")).to_have_text(
                "Desk closed. Return to the reader menu."
            )
            assert proc.wait(timeout=5) == 0
            page.close()
        with running(binary, folder) as (proc, url):
            page = load(browser, url, 680, requests, errors)
            page.tap("#due")
            assert page.input_value("#q") == "Draft question"
            page.tap("#panel > button")
            page.tap("#agenda")
            assert page.input_value("#title") == "Draft event"
            page.tap("#panel > button")
            page.tap(".row button + button")
            assert page.input_value("#task") == "Unsubmitted task"
            page.tap("#edit button[type=button]")
            page.tap("#planning")
            assert page.input_value("#notes") == "Unsubmitted draft"
            assert (
                page.locator("#next input").first.input_value() == "Draft for tomorrow"
            )
            # Reopened drafts remember which fields were untouched.
            page.evaluate("state.tomorrow.tasks[3]='Later fourth';save();plan()")
            expect(page.locator("#next input").nth(3)).to_have_value("Later fourth")
            assert page.evaluate("state.journal[day()]") == "A test reflection"
            page.tap("#journal button")
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate(
                "!state.drafts.plan && state.journal[day()]==='Unsubmitted draft'"
            )
            assert page.evaluate("state.tomorrow.tasks[3]") == "Later fourth"
            page.tap("#display")
            assert proc.wait(timeout=5) == 0
            page.close()
        # Reuse the same tab across a dead server and a locked bootstrap.
        # Only the launch fragment changes, so the browser need not navigate.
        with running(binary, folder) as (proc, url):
            reused = load(browser, url, 680, requests, errors)
            proc.kill()
            proc.wait(timeout=5)
        for mode in ("stale", "locked"):
            with running(binary, folder) as (proc, url):
                if mode == "locked":
                    reused.goto(url.split("#")[0])
                    expect(reused.get_by_role("status").first).to_contain_text(
                        "Desk locked"
                    )
                with reused.expect_response("**/v2/session", timeout=4000) as reply:
                    reused.evaluate(
                        "fragment=>location.hash=fragment", url.split("#")[1]
                    )
                assert reply.value.status == 200
                expect(reused.locator("#connect")).to_have_text("Saved here")
                assert not reused.evaluate("!!location.hash")
                reused.tap("#display")
                assert proc.wait(timeout=5) == 0
        reused.close()
        # Pending changes belong to the old process. Preserve them through a
        # relaunch, then consume the new grant only on explicit discard.
        with running(binary, folder) as (proc, url):
            dirty = load(browser, url, 680, requests, errors)
            dirty.route("**/v2/commands", lambda route: route.abort("failed"), times=1)
            dirty.evaluate("state.tasks[0]='Keep this pending change';save()")
            expect(dirty.locator("#connect")).to_have_text("Unsaved")
            proc.kill()
            proc.wait(timeout=5)
        with running(binary, folder) as (proc, url):
            dirty.evaluate("fragment=>location.hash=fragment", url.split("#")[1])
            dirty.wait_for_function("!location.hash")
            dirty.get_by_role("button", name="Retry", exact=True).tap()
            dirty.get_by_role("button", name="Review edits").tap()
            expect(dirty.locator("#editConflict")).to_contain_text(
                "Keep this pending change"
            )
            dirty.get_by_role("button", name="Reload saved desk").tap()
            dirty.get_by_role("button", name="Discard changes and reload").tap()
            expect(dirty.locator("#connect")).to_have_text("Saved here", timeout=3000)
            assert dirty.evaluate("state.tasks[0]") != "Keep this pending change"
            assert not dirty.evaluate("!!location.hash")
            dirty.tap("#display")
            assert proc.wait(timeout=5) == 0
            dirty.close()
        with running(binary, folder) as (proc, url):
            stuck = load(browser, url, 680, requests, errors)
            stuck.route("**/v2/commands", lambda route: route.fulfill(status=503))
            stuck.evaluate("state.tasks[0]='This cannot be saved';save()")
            expect(stuck.locator("#connect")).to_have_text("Unsaved")
            stuck.get_by_role("button", name="Retry").tap()
            expect(stuck.locator("#connect")).to_have_text("Unsaved")
            stuck.tap("#display")
            assert proc.poll() is None
            # The exit itself is refused once. The person keeps working, so
            # the next Exit has to ask again before it drops anything.
            stuck.route("**/v2/exit", lambda route: route.fulfill(status=500))
            stuck.get_by_role("button", name="Exit without saving").tap()
            expect(stuck.locator("#frame")).to_be_visible()
            stuck.unroute("**/v2/exit")
            stuck.tap("#display")
            expect(
                stuck.get_by_role("button", name="Exit without saving")
            ).to_be_visible()
            assert proc.poll() is None
            stuck.get_by_role("button", name="Exit without saving").tap()
            assert proc.wait(timeout=5) == 0
            stuck.close()
        assert requests and set(requests) == {"127.0.0.1:8788"}
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_offline()
    print("Offline desk survived process restart, profile replacement and rotation")
