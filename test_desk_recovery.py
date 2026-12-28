"""Read-only offline recovery in isolated profiles with fake display commands."""

import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_offline import running
from test_watchdog import build_fixture


def test_desk_recovery():
    with tempfile.TemporaryDirectory() as folder, sync_playwright() as pw:
        root = Path(folder).resolve()
        binary = build_fixture(root)
        store = root / "original"
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        with running(binary, store, True) as (proc, url):
            page = browser.new_page()
            page.goto(url)
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.evaluate("state.tasks[0]='Synthetic-only';save()")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.click("#display")
            assert proc.wait(timeout=5) == 0
            page.close()

        def transfer(*args, valid=True):
            result = subprocess.run(
                [binary, "-transfer", *args],
                capture_output=True,
                check=False,
                timeout=5,
            )
            assert (result.returncode == 0) == valid
            return result.stdout

        def preserve():
            return {p.name: p.read_bytes() for p in store.iterdir()}

        def inspect(title, target=store):
            before = preserve()
            proc = subprocess.Popen(
                [
                    binary,
                    "-supervised",
                    "-display-watch",
                    "-recovery-ui",
                    "-store",
                    target,
                ],
                env={"PATH": str(root)},
                cwd=root,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                text=True,
            )
            page = browser.new_page(has_touch=True)
            try:
                url = proc.stdout.readline().strip()
                assert url.startswith("http://127.0.0.1:8788/#")
                with page.expect_response("**/v2/session") as reply:
                    page.goto(url)
                result = reply.value.json()
                assert set(result) == {"display", "recovery"}
                assert set(result["recovery"]) == {"Generation", "Reason"}
                expect(page.get_by_role("heading")).to_have_text(title)
                assert not page.is_visible("#frame") and not (root / "actions").exists()
                assert "Synthetic-only" not in page.content()
                if target != store:
                    assert result["recovery"]["Reason"] == "missing"
                    expect(page.locator("#recovery")).to_contain_text(
                        "Create Empty Reader Copy"
                    )
                    expect(page.locator("#recovery")).to_contain_text(
                        "Create Reader Copy from Backup"
                    )
                    assert page.locator("#recovery button").count() == 1
                for route in ("save", "commands", "lease"):
                    status = page.evaluate(
                        """async ([route,key])=>(await fetch('/v2/'+route,
                      {method:'POST',headers:{'X-Pixel':key},body:''})).status""",
                        [route, result["display"]],
                    )
                    assert status == 403
                page.reload()
                expect(page.get_by_role("heading")).to_have_text(title)
                for width, height in [
                    (600, 800),
                    (600, 680),
                    (680, 600),
                    (800, 600),
                    (320, 480),
                ]:
                    page.set_viewport_size({"width": width, "height": height})
                    assert page.evaluate("""()=>{
                      const box=document.querySelector('#recovery'), b=document.querySelector('#recoveryExit');
                      const header=box.querySelector("header").getBoundingClientRect();
                      const pet=box.querySelector("header span").getBoundingClientRect();
                      if(pet.top<header.top-1 || pet.bottom>header.bottom-3) return false;
                      if(innerWidth>=600 && box.scrollHeight>box.clientHeight+1) return false;
                      b.scrollIntoView({block:'nearest'});
                      const r=b.getBoundingClientRect();
                      return box.scrollWidth<=box.clientWidth && r.height>=44 && r.top>=0 &&
                        r.bottom<=innerHeight+1 && document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)===b;
                    }""")
                page.tap("#recoveryExit")
                expect(page.locator("body")).to_contain_text("Desk closed")
                assert proc.wait(timeout=5) == 0
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait(timeout=5)
                proc.stdin.close()
                proc.stdout.close()
                page.close()
            assert before == preserve()
            assert not (root / "actions").exists()

        # Shorten only the disposable reader's recovery window. Keep the
        # supervisor pipe open while the tab disappears, then reuse its URL.
        src = root / "src/kindle/offline"
        main = src / "main.go"
        original = main.read_text()
        limit = "const readerRecoveryLimit = 2 * time.Minute"
        assert original.count(limit) == 1
        main.write_text(
            original.replace(limit, "const readerRecoveryLimit = 2 * time.Second")
        )
        startup = "const readerRecoveryStartup = lifetime"
        assert original.count(startup) == 1
        main.write_text(
            main.read_text().replace(
                startup, "const readerRecoveryStartup = time.Second"
            )
        )
        short = root / "short-recovery"
        subprocess.run([sys.executable, src / "build.py", short], check=True)
        target = root / "missing-relaunch"
        before = preserve()
        reused = browser.new_page(has_touch=True)
        for mode in ("unopened", "abandon", "lost-exit", "reopen"):
            with subprocess.Popen(
                [
                    short,
                    "-supervised",
                    "-display-watch",
                    "-recovery-ui",
                    "-store",
                    target,
                ],
                env={"PATH": str(root)},
                cwd=root,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                text=True,
            ) as child:
                try:
                    url = child.stdout.readline().strip()
                    assert url.startswith("http://127.0.0.1:8788/#")
                    if mode == "unopened":
                        assert child.wait(timeout=4) != 0
                        continue
                    with reused.expect_response(
                        "**/v2/session", timeout=3000
                    ) as session:
                        if mode == "abandon":
                            reused.goto(url)
                        else:
                            reused.evaluate(
                                "fragment=>location.hash=fragment", url.split("#")[1]
                            )
                    assert session.value.status == 200 and not reused.evaluate(
                        "!!location.hash"
                    )
                    expect(reused.locator("#recoveryExit")).to_be_visible()
                    if mode == "lost-exit":

                        def lose_reply(route):
                            assert route.fetch().status == 204
                            route.abort("failed")

                        reused.route("**/v2/exit", lose_reply, times=1)
                        reused.tap("#recoveryExit")
                        expect(
                            reused.get_by_text("Exit unconfirmed", exact=False)
                        ).to_be_visible()
                    elif mode == "reopen":
                        reused.tap("#recoveryExit")
                        expect(reused.locator("body")).to_contain_text("Desk closed")
                    assert child.wait(timeout=5) == 0
                finally:
                    if child.poll() is None:
                        child.terminate()
        reused.close()
        assert (
            before == preserve()
            and not target.exists()
            and not (root / "actions").exists()
        )

        output = root / "recovered.json"

        def extract(path, valid):
            transfer("salvage", "-store", store, "-file", path, valid=valid)

        missing = root / "missing"
        inspect("No desk folder found", missing)
        assert not missing.exists()
        refused = subprocess.run(
            [binary, "-new-reader-copy", root / "Reader Copy denied"],
            capture_output=True,
            timeout=5,
            check=False,
        )
        assert refused.returncode != 0 and not (root / "Reader Copy denied").exists()
        extract(output, False)
        marker = store / "display.pending"
        marker.write_text("unresolved")
        inspect("Check sleep settings")
        marker.unlink()
        (store / "state.A").write_text("damaged")
        before = preserve()
        extract(store / "another", False)
        alias = root / "alias"
        alias.symlink_to(store, target_is_directory=True)
        extract(alias / "nested.json", False)
        extract(output, True)
        extract(output, False)
        assert preserve() == before

        preview = json.loads(transfer("preview", "-file", output))
        assert preview["Priorities"] == 1
        copy = root / "copy"
        transfer(
            "restore", "-store", copy, "-file", output, "-expected", preview["Digest"]
        )
        with running(binary, copy) as (proc, url):
            page = browser.new_page()
            page.goto(url)
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate("state.tasks[0]==='Synthetic-only'")
            page.click("#display")
            assert proc.wait(timeout=5) == 0
            page.close()
        # Away from the Kindle nothing is rebuilt: the recovery screen stays
        # and the folder is left exactly as it was.
        mac = root / "mac-copy"
        shutil.copytree(store, mac)
        held = {p.name: p.read_bytes() for p in mac.iterdir()}
        proc = subprocess.Popen(
            [binary, "-supervised", "-recovery-ui", "-store", mac],
            env={"PATH": str(root)},
            cwd=root,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        )
        page = browser.new_page(has_touch=True, viewport={"width": 600, "height": 800})
        try:
            page.goto(proc.stdout.readline().strip())
            expect(page.get_by_role("heading")).to_have_text("One copy is readable")
            page.tap("#recoveryExit")
            assert proc.wait(timeout=5) == 0
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)
            proc.stdin.close()
            proc.stdout.close()
            page.close()
        assert held == {p.name: p.read_bytes() for p in mac.iterdir()}
        # One damaged copy used to close the Kindle desk until the folder
        # was copied to a Mac. It now opens from the whole copy and says so.
        cut = root / "cut"
        shutil.copytree(store, cut)
        # An open desk holds the display, so the stand-in sleep setting has to
        # be there. Without it this launch passed or failed by timing.
        (root / "flag").write_text("0\n")
        proc = subprocess.Popen(
            [binary, "-supervised", "-display-watch", "-recovery-ui", "-store", cut],
            env={"PATH": str(root)},
            cwd=root,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        )
        page = browser.new_page(has_touch=True, viewport={"width": 600, "height": 800})
        try:
            page.goto(proc.stdout.readline().strip())
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert page.evaluate("state.tasks[0]==='Synthetic-only'")
            note = page.locator("[role=status]", has_text="rebuilt from the other")
            expect(note).to_be_visible()
            # A reload before anyone read it says it again.
            page.reload()
            expect(note).to_be_visible()
            with page.expect_response("**/v2/kept"):
                note.get_by_role("button", name="Close").tap()
            expect(note).to_be_hidden()
            # Said until then. A later reload does not bring it back.
            page.reload()
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert note.count() == 0
            page.evaluate("state.tasks[1]='After the repair';save()")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#display")
            assert proc.wait(timeout=5) == 0
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)
            proc.stdin.close()
            proc.stdout.close()
            page.close()
        # If the open desk changed the sleep setting, it put it back. The
        # recovery launches below must again leave no trace.
        assert (root / "flag").read_text() == "0\n"
        for name in ("actions", "flag", "light"):
            (root / name).unlink(missing_ok=True)
        kept = [p for p in cut.iterdir() if p.name.startswith("damaged-state.A-")]
        assert len(kept) == 1 and kept[0].read_text() == "damaged"
        transfer("salvage", "-store", cut, "-file", root / "healthy.json", valid=False)
        (store / "state.B").write_text("also damaged")
        inspect("Desk unavailable")
        extract(root / "invalid.json", False)
        assert not (root / "invalid.json").exists()
        # Only a USB launch may offer creation. It closes the read only
        # helper with a restart request after the first pair is durable.
        (root / "flag").write_text("0\n")
        usb = root / "usb"
        (usb / "pixel-versions").mkdir(parents=True)
        fresh = usb / "pixel-data/desk"
        for choice in ("Exit", "Start a new desk", "Save report", "Both", "Missing"):
            env = {"PATH": str(root), "PIXEL_USB": str(usb)}
            old = usb / "pixel-offline/desk"
            if choice == "Both":
                old.mkdir(parents=True)
                (old / "state.A").write_text("keep this")
                before = {
                    p.name: p.read_bytes() for p in fresh.iterdir() if p.is_file()
                }
                env["PIXEL_PREVIOUS"] = "a" * 64
                (usb / "pixel-versions/back").write_text("b" * 64)
            if choice == "Missing":
                fresh.rename(usb / "kept")
            child = subprocess.Popen(
                [
                    binary,
                    "-supervised",
                    "-display-watch",
                    "-recovery-ui",
                    "-store",
                    fresh,
                ],
                env=env,
                cwd=root,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                text=True,
            )
            page = browser.new_page(
                has_touch=True, viewport={"width": 600, "height": 800}
            )
            try:
                page.goto(child.stdout.readline().strip())
                if choice == "Save report":
                    page.tap("#peerSync")
                    page.get_by_role("button", name=choice).tap()
                    expect(page.locator("#peerTold")).to_contain_text("Report saved")
                    report = json.loads((usb / "Pixel-report.txt").read_text())
                    assert report["battery"] == 16 and not report["paired"]
                    page.tap("#panel > button")
                    page.tap("#display")
                elif choice == "Both":
                    box = page.locator("#recovery")
                    for text in (
                        "pixel-data/desk",
                        "pixel-offline/desk",
                        "Neither was changed",
                    ):
                        expect(box).to_contain_text(text)
                    buttons = box.locator("button")
                    expect(buttons).to_have_text(["Use the newer version", "Exit"])
                    assert buttons.evaluate_all("bs=>bs.every(b=>b.offsetHeight>=44)")
                    buttons.first.tap()
                    expect(buttons.first).to_contain_text("open Quillperch again")
                    assert not (usb / "pixel-versions/back").exists()
                    buttons.last.tap()
                else:
                    buttons = page.locator("#recovery button")
                    if choice == "Missing":
                        expect(page.locator("#recovery h1")).to_contain_text(
                            "saved desk is missing"
                        )
                        expect(buttons).to_have_text(["Exit"])
                    else:
                        expect(buttons).to_have_text(["Start a new desk", "Exit"])
                    assert not fresh.exists()
                    assert buttons.evaluate_all("bs=>bs.every(b=>b.offsetHeight>=44)")
                    page.get_by_role(
                        "button",
                        name="Exit" if choice == "Missing" else choice,
                        exact=True,
                    ).tap()
                assert child.wait(timeout=8) == (
                    20 if choice == "Start a new desk" else 0
                )
                if choice == "Both":
                    assert before == {
                        p.name: p.read_bytes() for p in fresh.iterdir() if p.is_file()
                    }
                    assert (old / "state.A").read_text() == "keep this"
                    old.rename(usb / "kept-old")
                else:
                    assert fresh.exists() == (
                        choice in ("Start a new desk", "Save report")
                    )
            finally:
                page.close()
                if child.poll() is None:
                    child.terminate()
                    child.wait(timeout=10)
                child.stdin.close()
                child.stdout.close()
        browser.close()


if __name__ == "__main__":
    test_desk_recovery()
    print(
        "Read-only recovery, marker preservation, isolated salvage and safe exit passed"
    )
