"""Check the embedded Capture panel against a disposable Mac helper and vault."""

import json
import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_sync import desk, open_page, until


def test_notes():
    with tempfile.TemporaryDirectory(prefix="px") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        server, tool, sock = root / "server", root / "pixel", root / "c.sock"
        vault = root / "Study 🐈"
        vault.mkdir()
        for name, binary in (("offline", server), ("pixel", tool)):
            subprocess.run(
                [sys.executable, f"kindle/{name}/build.py", binary], check=True
            )

        def pixel(*args):
            return json.loads(
                subprocess.check_output([tool, "--socket", sock, "--json", *args])
            )

        errors = []
        with desk(server, root / "desk", "-control", sock) as (_, url):
            browser = pw.chromium.launch()
            page = open_page(browser, url, 600, 800, errors)
            button = page.locator("#capture")
            rect = button.bounding_box()
            assert rect["height"] >= 44 and rect["width"] >= 44
            button.tap()
            page.fill("#thought", "Read the chapter")
            page.tap("#captureForm button")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.reload()
            button.tap()
            tick = page.locator("#captureList [aria-pressed]")
            expect(tick).to_contain_text("Read the chapter")
            tick.tap()
            expect(tick).to_have_attribute("aria-pressed", "true")
            page.fill("#thought", "Review optics")
            page.tap("#captureForm button")
            page.get_by_role("button", name="Make priority").tap()
            expect(page.locator("#connect")).to_have_text("Saved here")
            linked = pixel("notes", "link", vault)
            daily = vault / linked["daily"]
            assert "- [ ] Review optics" in daily.read_text()
            assert (vault / "Inbox.md").read_text().count("Review optics") == 1
            expect(
                page.locator('#captureList [aria-pressed="true"]')
            ).to_have_count(2)
            pixel("park", "Read the next chapter")
            pixel("notes", "status")
            expect(
                page.locator('#captureList [aria-pressed="true"]')
            ).to_have_count(3)
            assert (vault / "Inbox.md").read_text().count("Read the next chapter") == 1
            assert page.evaluate("!parked()")
            daily.write_text(
                daily.read_text().replace("[ ] Review optics", "[x] Light")
            )
            pixel("notes", "status")
            until(page, "state.tasks[0]==='Light' && state.done[0]")
            note = vault / "Light.md"
            note.write_text("# Optics\n- [ ] <img src=x>\nQ:: Speed?\nA:: c")
            page.fill("#thought", "Still typing")
            pixel("notes", "pin", note.name)
            page.get_by_role("button", name=note.name).tap()
            expect(page.locator("#pinText")).to_contain_text("<img src=x>")
            expect(page.locator("#pinText img, #pinText input")).to_have_count(0)
            expect(page.locator("#thought")).to_have_value("Still typing")
            pixel("notes", "unlink")
            expect(page.locator("#pinText")).to_be_empty()
            assert not errors, errors
            browser.close()


if __name__ == "__main__":
    test_notes()
