"""Disposable helpers and synthetic notes only. No real accounts or credentials."""

import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_offline import running
from test_timer import opened, server


def open_list(page):
    pending = []
    page.route("**/v2/connect", lambda route: pending.append(route), times=1)
    page.evaluate("page('watches')")
    with page.expect_request("**/v2/connect"):
        page.locator("#openConnectors").click()
    panel = page.locator("#connectorPanel")
    expect(panel.locator(".connectorRow")).to_have_count(10)
    expect(panel).to_contain_text("Notion")
    expect(panel).to_contain_text("Checking")
    pending[0].continue_()
    expect(panel).not_to_contain_text("Checking")
    return panel


def back(page, label):
    control = page.locator(
        "#panel > button:visible, #connectorPanel button:visible"
    ).filter(has_text="‹")
    expect(control).to_have_count(1)
    expect(control).to_have_text("‹ " + label)
    assert (
        abs(
            control.bounding_box()["x"]
            - page.locator("#connectorPanel").bounding_box()["x"]
        )
        < 1
    )
    return control


def mac_rows(panel):
    expect(panel.locator(".connectorRow")).to_have_count(10)
    assert panel.evaluate("""panel => {
      const rows = Array.from(panel.querySelectorAll('.connectorRow'));
      const buttons = rows.map(row => row.querySelector('button').getBoundingClientRect());
      return buttons.every(b => b.width >= 44 && b.height >= 44 &&
        Math.abs(b.x - buttons[0].x) < 1 && b.right <= innerWidth) &&
        rows.every(row => {
          const r = row.getBoundingClientRect(), about = row.querySelector('small');
          return r.top >= 0 && r.bottom <= innerHeight && r.width > 0 && r.height > 0 &&
            about.textContent.length > 4 && about.scrollWidth <= about.clientWidth &&
            about.offsetHeight <= Math.ceil(parseFloat(getComputedStyle(about).lineHeight));
        });
    }""")


def test_connectors():
    with tempfile.TemporaryDirectory(prefix="pc") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        binary = root / "server"
        subprocess.run([sys.executable, "kindle/offline/build.py", binary], check=True)
        browser = pw.chromium.launch()
        errors = []
        with running(binary, root / "reader", True) as (_, url):
            page = opened(browser, url, errors)
            panel = open_list(page)
            expect(panel).to_contain_text("Connect these from the Mac app")
            expect(panel).not_to_contain_text("Available")
            expect(panel.locator("input,button")).to_have_count(0)

            def connected(route):
                reply = route.fetch().json()
                for row in reply["connectors"]:
                    if row["id"] == "notes":
                        row["status"] = "connected"
                route.fulfill(json=reply)

            page.route("**/v2/connect", connected, times=1)
            page.locator("#panel > button").click()
            page.evaluate("page('watches')")
            page.locator("#openConnectors").click()
            expect(panel.locator(".connectorRow").first).to_contain_text("Markdown")
            expect(panel.locator("h2")).to_have_text(["Connected", "Available"])
            expect(panel.locator(".connectorRow")).to_have_count(10)
            expect(panel.locator("input,button")).to_have_count(0)
            page.close()
        desktop = root / "desktop"
        subprocess.run(
            [sys.executable, "kindle/offline/build.py", desktop, "--desktop"],
            check=True,
        )
        mac = root / "mac"
        mac.mkdir(mode=0o700)
        folder = root / "notes"
        folder.mkdir()
        with server(desktop, mac) as (url, _, _):
            page = opened(browser, url, errors)
            page.set_viewport_size({"width": 1040, "height": 720})
            page.evaluate("deskLook.layout('wide')")
            panel = open_list(page)
            back(page, "Back to desk")
            mac_rows(panel)
            panel.locator("input").fill("Markdown")
            expect(panel.locator(".connectorRow")).to_have_count(1)
            panel.get_by_role("button", name="Connect", exact=True).click()
            expect(panel).to_contain_text(
                "What you connect also reaches your paired Kindle."
            )
            expect(panel.locator("table tr")).to_have_count(2)
            back(page, "Connectors")
            panel.locator("input").fill(str(folder))
            panel.get_by_role("button", name="Connect", exact=True).click()
            expect(panel).to_contain_text(str(folder))
            back(page, "Connectors").click()
            panel.locator("input").fill("")
            expect(panel.locator("h2")).to_have_text(["Connected", "Available"])
            expect(panel.locator(".connectorRow").first).to_contain_text("Markdown")
            mac_rows(panel)
            panel.locator("input").fill("Markdown")
            panel.get_by_role("button", name="Manage", exact=True).click()
            assert page.evaluate("""() => Array.from(document.querySelectorAll(
                '#connectorPanel button')).every(b => b.offsetWidth >= 44 && b.offsetHeight >= 44)""")
            panel.get_by_role("button", name="Disconnect").click()
            expect(panel.locator(".connectorRow")).to_have_count(1)
            assert list((folder / "Pixel").glob("*.md"))

            def managed(route):
                reply = route.fetch().json()
                reply["managed"] = "The managed settings cannot be trusted."
                for row in reply["connectors"]:
                    row["status"] = "Turned off by your organisation"
                route.fulfill(json=reply)

            page.route("**/v2/connect", managed, times=1)
            back(page, "Back to desk").click()
            page.evaluate("page('watches')")
            page.locator("#openConnectors").click()
            expect(panel).to_contain_text("cannot be trusted")
            expect(panel.locator(".connectorRow")).to_contain_text(
                ["Turned off by your organisation"]
            )
            expect(panel.locator(".connectorRow button")).to_have_count(0)
            page.close()
        browser.close()
        assert not errors, errors


if __name__ == "__main__":
    test_connectors()
