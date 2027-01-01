"""Old years that left the desk can still be read on the evening page."""

import hashlib
import json
import subprocess
import sys
import tempfile
from datetime import date
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_sync import desk, open_page


def packed(value):
    """JSON as the helper writes it. The test uses no letters that it escapes."""
    return json.dumps(value, separators=(",", ":"))


def with_archive(server, root, archive, last):
    """Make a desk by restoring a backup that has old years."""

    def transfer(action, file, *args):
        command = [server, "-transfer", action, "-file", file, *args]
        return subprocess.run(command, check=True, capture_output=True).stdout

    with desk(server, root / "first"):
        pass
    transfer("export", root / "first.json", "-store", root / "first")
    record = json.loads((root / "first.json").read_text())["record"]
    record["format"] = "pixel-companion/3"
    record["state"]["archived"] = last
    record["archive"] = archive
    checksum = hashlib.sha256(packed(record).encode()).hexdigest()
    file = root / "old.json"
    file.write_text(packed({"record": record, "checksum": checksum}))
    digest = json.loads(transfer("preview", file))["Digest"]
    transfer("restore", file, "-store", root / "desk", "-expected", digest)
    return root / "desk"


def test_archive():
    this = date.today().year
    old, older = str(this - 2), str(this - 3)
    archive = {
        older: {"journal": {f"{older}-05-06": "Older words"}, "history": {}},
        old: {
            "journal": {
                f"{old}-03-04": "Read chapter six",
                f"{old}-03-05": "",
                f"{old}-11-30": "Slept well",
            },
            "history": {f"{old}-03-04": 50, f"{old}-03-05": 25},
        },
    }
    with tempfile.TemporaryDirectory(prefix="px") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        server = root / "server"
        subprocess.run([sys.executable, "kindle/offline/build.py", server], check=True)
        folder = with_archive(server, root, archive, f"{old}-12-31")
        errors = []
        with desk(server, folder) as (_, url):
            browser = pw.chromium.launch()
            page = open_page(browser, url, 600, 800, errors)
            page.evaluate("plan()")
            years = page.locator("#oldYears button")
            expect(years).to_have_text([f"Show {old}", f"Show {older}"])
            box = years.first.bounding_box()
            assert box["height"] >= 44 and box["x"] + box["width"] <= 600, box

            years.first.tap()
            shown = page.locator("#oldYears div")
            expect(shown.locator("h2")).to_have_text(
                [f"{old} · 1h 15m of focus", f"{old}-11-30", f"{old}-03-04"]
            )
            expect(shown.locator("p")).to_have_text(["Slept well", "Read chapter six"])
            expect(years).to_have_text([f"Show {older}"])

            # A damaged year says so and leaves the others alone.
            file = folder / "archive" / f"{older}.json"
            sound = file.read_bytes()
            file.write_bytes(sound[:-9])
            years.first.tap()
            expect(years).to_have_text([f"{older} could not be read. Tap to retry"])
            file.write_bytes(sound)
            years.first.tap()
            expect(page.locator("#oldYears p")).to_have_text(
                ["Slept well", "Read chapter six", "Older words"]
            )

            # Saving still works, and the evening page can be opened again.
            page.fill("#notes", "Tonight")
            page.evaluate("commitPlan(true)")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.evaluate("plan()")
            expect(years).to_have_count(2)
            browser.close()
        assert not errors, errors


if __name__ == "__main__":
    test_archive()
    print("Archive checks passed")
