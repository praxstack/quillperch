"""Test command identity and real same-profile writer conflicts without a live desk."""

import json
import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_offline import running


def test_commands():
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
        context = browser.new_context(
            has_touch=True, viewport={"width": 600, "height": 680}
        )
        with running(binary, folder, True) as (proc, url):
            page = context.new_page()
            errors = []
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.goto(url)
            saved = page.locator("#connect")
            expect(saved).to_have_text("Saved here")
            assert page.evaluate(
                "nextCounter('9999999999999999')==='10000000000000000'"
            )
            assert page.evaluate(
                "fetch('/v2/health').then(r=>r.json()).then(v=>v.ready && Object.keys(v).length===2)"
            )
            assert page.evaluate("""() => {
              const old = {...state, tasks:['Read','','','']};
              const mark = {kind:'SetDone',day:old.day,index:0,value:true};
              return rebaseEdits([mark],old,{...old,tasks:['Study','','','']}) === null;
            }""")
            assert page.evaluate("""() => {
              const run = {...state,end:deskEpoch()+1499500,left:1500,duration:25,
                localSelected:true,follow:{id:'early',credit:25}};
              return deskEdits(run,{...run,end:0})[0].kind === 'Pause';
            }""")
            assert page.evaluate("""() => {
              const old = {...state,quote:'pick',quotePick:'A',wallpaper:'A',
                myQuotes:[{id:'A'}],wallpapers:[{id:'A'}]};
              const after = {...old,quote:'mix',quotePick:'',wallpaper:'',myQuotes:[],wallpapers:[]};
              return !rebaseEdits(deskEdits(old,after),old,
                {...after,quote:'pick',quotePick:'B',wallpaper:'B'}).length;
            }""")
            attempts = []

            def intercept(route):
                attempts.append(route.request.post_data)
                response = route.fetch()
                assert response.status == 200
                if len(attempts) == 1:
                    route.abort("failed")
                else:
                    route.fulfill(response=response)

            page.route("**/v2/commands", intercept)
            page.tap(".mark")
            expect(saved).to_have_text("Unsaved")
            page.tap(".mark")
            page.get_by_role("button", name="Retry").tap()
            expect(saved).to_have_text("Saved here")
            assert len(attempts) == 3 and attempts[0] == attempts[1]
            first, last = map(json.loads, (attempts[0], attempts[2]))
            assert [first["seq"], last["seq"]] == ["1", "2"] and first["id"] != last[
                "id"
            ]
            assert [
                op["value"]
                for cmd in (first, last)
                for op in cmd["args"]
                if op["kind"] == "SetDone"
            ] == [True, False]
            assert all(
                "history" not in body and "journal" not in body for body in attempts
            )
            page.unroute("**/v2/commands", intercept)
            page.reload()
            expect(saved).to_have_text("Saved here")
            assert page.evaluate("state.done[0]===false")
            for rotation in (2, 3, 1):
                page.tap("#faces")
                page.tap(f"#rotationOptions button:nth-child({rotation})")
                expect(saved).to_have_text("Saved here")
                newer = context.new_page()
                newer.goto(page.url)
                expect(newer.locator("#connect")).to_have_text("Saved here")
                newer.tap(".row button + button")
                newer.fill("#task", f"Saved in tab {rotation}")
                newer.tap("#edit button")
                expect(newer.locator("#connect")).to_have_text("Saved here")
                page.tap(".row button + button")
                page.fill("#task", "Unsent <b>draft</b>")
                expect(saved).to_have_text("Unsaved")
                page.get_by_role("button", name="Review edits").tap()
                dialog = page.get_by_role("dialog", name="Unsaved changes")
                expect(dialog).to_contain_text("Unsent <b>draft</b>")
                assert dialog.locator("b").count() == 0
                dialog.get_by_role("button", name="Keep this desk open").tap()
                assert page.input_value("#task") == "Unsent <b>draft</b>"
                page.get_by_role("button", name="Review edits").tap()
                dialog.get_by_role("button", name="Reload saved desk").tap()
                dialog.get_by_role("button", name="Back to changes").tap()
                dialog.get_by_role("button", name="Reload saved desk").tap()
                with page.expect_navigation():
                    dialog.get_by_role(
                        "button", name="Discard changes and reload"
                    ).tap()
                expect(saved).to_have_text("Saved here")
                assert page.evaluate("state.tasks[0]") == f"Saved in tab {rotation}"
                newer.close()
            page.tap("#display")
            assert proc.wait(timeout=5) == 0
            assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_commands()
    print("Exact retry, ordered edits and three rotated conflict recovery paths passed")
