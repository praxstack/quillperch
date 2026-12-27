"""A recovery page must never run initialization or transfer browser contents."""

import json
import re
import tempfile
import threading
from pathlib import Path

from playwright.sync_api import sync_playwright

import desk


def test_recovery():
    with (
        tempfile.TemporaryDirectory() as td,
        desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk) as http,
        sync_playwright() as p,
    ):
        threading.Thread(target=http.serve_forever, daemon=True).start()
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = p.chromium.launch(executable_path=str(shells[-1]) if shells else None)
        url = f"http://127.0.0.1:{http.server_port}/recover"
        page = browser.new_page(viewport={"width": 600, "height": 680})
        requests = []
        page.on("request", lambda r: requests.append((r.method, r.url)))
        assert page.goto(url).status == 200
        assert "No desk" in page.inner_text("#result")
        for invalid in ("", "null", "[]", "{}", "{broken", '{"token":"unknown"}'):
            page.evaluate("v=>localStorage.desk=v", invalid)
            page.reload()
            assert not page.is_visible("#download")
            assert page.evaluate("localStorage.desk") == invalid
        data = {
            "day": "2020-01-02",
            "tasks": ["<script>test</script>", "β", "", ""],
            "done": [True],
            "journal": {"2020-01-01": "Private text"},
            "end": 123,
            "tomorrow": {"date": "2020-01-03", "tasks": ["Later", "", "", ""]},
        }
        # A field that the desk saves and this page does not know closes the
        # only way to get the writing out.
        known = (
            Path("kindle/offline/validate.go")
            .read_text()
            .split("func checkDesk")[1]
            .split("default:")[0]
        )
        saved = set(re.findall(r'"(\w+)"', known)) - {
            "lastTrustedMs",
            "clockHold",
            "follow",
            "followed",
        }
        listed = set(
            re.findall(
                r"\w+",
                Path("recover.js")
                .read_text()
                .split("var fields =")[1]
                .split(".split(")[0],
            )
        )
        assert saved <= listed, saved - listed
        unexpected = dict(data, drafts={"card": {"token": "fixture"}})
        page.evaluate("v=>localStorage.desk=v", json.dumps(unexpected))
        page.reload()
        assert not page.is_visible("#download")
        raw = json.dumps(data, ensure_ascii=False, indent=2)
        page.evaluate("v=>{localStorage.desk=v;localStorage.other='unrelated'}", raw)
        page.reload()
        assert "Private text" not in page.inner_text("body")
        assert "2020-01-02" in page.inner_text("#result")
        assert page.evaluate("document.documentElement.scrollWidth<=innerWidth")
        with page.expect_download() as download:
            page.click("#download")
        target = Path(td) / "saved.json"
        download.value.save_as(target)
        assert target.read_bytes() == raw.encode()
        assert page.evaluate("localStorage.desk") == raw
        assert page.evaluate("localStorage.other") == "unrelated"
        assert set(requests) == {("GET", url), ("GET", url + ".js")}
        page.goto(url.removesuffix("recover"), wait_until="networkidle")
        welcome = page.get_by_role("dialog", name="Welcome back")
        assert welcome.is_visible()
        assert "What is one small thing for today?" in welcome.inner_text()
        welcome.get_by_role("button", name="Skip").click()
        assert not welcome.is_visible()
        page.context.set_offline(True)
        page.evaluate("v=>localStorage.desk=v", raw)
        page.click("#theme")
        requests.clear()
        dialogs = []

        def respond(dialog):
            dialogs.append(dialog.message)
            if len(dialogs) == 1:
                dialog.dismiss()
            else:
                dialog.accept()

        page.on("dialog", respond)
        downloads = []
        page.on("download", lambda _: downloads.append(True))
        page.click("#backupDesk", timeout=2500)
        assert not downloads and "Private text" not in dialogs[0]
        for rotation in ("portrait", "left", "right"):
            page.evaluate("r=>{state.rotation=r;tick();page('themes')}", rotation)
            page.evaluate("v=>localStorage.desk=v", raw)
            with page.expect_download(timeout=3000) as download:
                page.click("#backupDesk", timeout=2500)
            dest = Path(td) / (rotation + ".json")
            download.value.save_as(dest)
            assert dest.read_bytes() == raw.encode()
            assert page.evaluate("localStorage.desk") == raw
        page.evaluate("localStorage.desk='{}'")
        page.click("#backupDesk")
        assert "Unrecognized" in page.inner_text("#backupStatus")
        assert not requests and len(downloads) == 3
        browser.close()
        http.shutdown()


if __name__ == "__main__":
    test_recovery()
    print("Read-only recovery passed")
