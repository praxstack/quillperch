"""Stress the reader with wide text, rotated editors and a shrinking viewport."""

import itertools
import tempfile
import threading
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright

import desk
import pairing


def wide_text(page):
    page.evaluate("""()=>{
      state.tasks=Array(4).fill("W".repeat(56));
      state.events=[{time:day()+'T23:59',title:'W'.repeat(60)}];
      state.format='12';state.quote='off';rows();
    }""")
    failures = []
    for height in [680, 800]:
        page.set_viewport_size({"width": 600, "height": height})
        for face, rotation in itertools.product(
            ["digital", "analogue", "both"], ["portrait", "left", "right"]
        ):
            problems = page.evaluate(
                """([face,rotation])=>{
                Object.assign(state,{face,rotation});tick();
                const frame=el("frame"),issues=[];
                if (document.documentElement.scrollHeight>innerHeight || frame.scrollHeight>frame.clientHeight+1) issues.push("height");
                for(const b of document.querySelectorAll(".row button + button,#message,#agenda,#connect,#start,#faces")){
                    const r=b.getBoundingClientRect();
                    if(b.scrollHeight>b.clientHeight+1 || b.scrollWidth>b.clientWidth+1 ||
                      !b.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)))issues.push(b.id||"priority");
                }
                return issues;
            }""",
                [face, rotation],
            )
            if problems:
                failures.append((height, face, rotation, problems))
    assert not failures, failures


def keyboard(page):
    for rotation, index in [("left", 2), ("right", 3)]:
        page.set_viewport_size({"width": 600, "height": 680})
        page.tap("#faces")
        page.tap(f"#rotationOptions button:nth-child({index})")
        page.tap(".row button + button")
        page.fill("#task", "Draft " + rotation)
        page.set_viewport_size({"width": 600, "height": 380})
        expect(page.locator("#keyboardBack")).to_be_visible()
        expect(page.locator("#task")).to_be_focused()
        assert page.evaluate("""()=>getComputedStyle(el('frame')).transform==='none' &&
            el('task').getBoundingClientRect().bottom<innerHeight &&
            el('edit').querySelector('button').getBoundingClientRect().bottom<innerHeight""")
        page.tap("#keyboardBack")
        page.set_viewport_size({"width": 600, "height": 680})
        expect(page.locator("#task")).to_have_value("Draft " + rotation)
        page.tap("#task")
        page.tap("#edit button")
        assert page.evaluate("state.tasks[0]") == "Draft " + rotation
        expect(page.locator("#keyboardBack")).to_be_hidden()
        assert page.evaluate("state.rotation") == rotation
        page.tap("#planning")
        page.fill("#notes", "Keep these words")
        page.set_viewport_size({"width": 600, "height": 355})
        page.locator("#next input").last.fill("Last field")
        expect(page.locator("#keyboardBack")).to_be_in_viewport()
        page.tap("#keyboardBack")
        page.set_viewport_size({"width": 600, "height": 680})
        page.tap("#panel > button")
        page.tap("#planning")
        expect(page.locator("#notes")).to_have_value("Keep these words")
        expect(page.locator("#next input").last).to_have_value("Last field")
        page.tap("#panel > button")
        page.tap("#faces")
        page.tap("#rotationOptions button:first-child")
        assert page.evaluate("state.rotation==='portrait'")


def draft_boundaries(page):
    page.tap(".row button + button")
    page.fill("#task", "Do not lose this")
    page.locator(".row button + button").nth(1).tap()
    page.fill("#task", "Second draft")
    page.tap(".row button + button")
    expect(page.locator("#task")).to_have_value("Do not lose this")
    page.evaluate("""()=>{
        state.tomorrow={date:offset(1),tasks:["Already planned","","",""]};
        window.now=()=>new Date('2027-01-01T00:00:01Z');
    }""")
    page.tap("#edit button")
    assert page.evaluate("state.tasks[0]") == "Already planned"
    assert page.evaluate("state.drafts.task0.day") == "2026-12-31"
    page.tap(".row button + button")
    page.get_by_role("button", name="Keep both").tap()
    assert page.evaluate("state.tasks[0]") == "Already planned"
    page.tap(".row button + button")
    page.get_by_role("button", name="Use draft today").tap()
    expect(page.locator("#task")).to_have_value("Do not lose this")
    page.click("#edit button")
    assert page.evaluate("state.tasks[0]") == "Do not lose this"
    page.click("#agenda")
    page.fill("#when", "2027-01-05")
    page.fill("#title", "Event draft")
    page.click("#panel > button")
    page.click("#agenda")
    expect(page.locator("#when")).to_have_value("2027-01-05")
    page.click("#panel > button")
    page.click("#due")
    page.click("#reveal")
    page.click("#grade button")
    page.click("#panel > button")
    expect(page.locator("#due")).to_be_focused()


def test_ink():
    with (
        tempfile.TemporaryDirectory() as tmp,
        sync_playwright() as pw,
        patch.object(pairing, "ROOT", Path(tmp)),
        patch.object(desk, "settings", {}),
        patch.object(desk, "clock", return_value={"epoch": 1798757940, "offset": 0}),
        desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk) as server,
    ):
        threading.Thread(target=server.serve_forever, daemon=True).start()
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        errors = []
        try:
            for case in (draft_boundaries, wide_text, keyboard):
                page = browser.new_page(
                    has_touch=True, viewport={"width": 600, "height": 680}
                )
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.add_init_script("Date.now=()=>1798757940000")
                page.set_default_timeout(30000)
                page.goto(
                    f"http://127.0.0.1:{server.server_port}", wait_until="networkidle"
                )
                case(page)
                page.close()
            assert not errors, errors
        finally:
            browser.close()
            server.shutdown()


if __name__ == "__main__":
    test_ink()
    print("Wide priorities, full calendar titles and both keyboard rotations passed")
