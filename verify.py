"""Run against the live desk with uv run --with playwright python verify.py URL."""

import glob
import os
import sys

from playwright.sync_api import sync_playwright

with sync_playwright() as p:
    shells = glob.glob(
        os.path.expanduser(
            "~/Library/Caches/ms-playwright/chromium_headless_shell-*/*/chrome-headless-shell"
        )
    )
    b = p.chromium.launch(executable_path=shells[-1] if shells else None)
    t = b.new_page(viewport={"width": 600, "height": 800})
    errors = []
    t.on("pageerror", lambda e: errors.append(str(e)))
    t.set_default_timeout(4000)
    t.goto(sys.argv[1], wait_until="networkidle")
    print(t.locator("body").inner_text())
    assert "Sunrise " in t.inner_text("#rise")
    assert t.evaluate("state.theme") == "pixel"
    t.evaluate(
        "delete state.pixelDefaultApplied; state.theme='auto'; state.journal.test='kept'; save()"
    )
    t.reload(wait_until="networkidle")
    assert t.evaluate("state.theme==='pixel' && state.journal.test==='kept'")

    def choose(i):
        t.click("#theme")
        t.locator("#choices button").nth(i).click()

    names = ["quiet", "press", "clean", "pixel", "auto"]
    shots = []
    for i, name in enumerate(names):
        choose(i)
        assert t.evaluate("state.theme") == name
        for w, h in [(320, 540), (360, 600), (480, 640), (600, 800)]:
            t.set_viewport_size({"width": w, "height": h})
            size = t.evaluate(
                "[document.documentElement.scrollWidth,document.body.scrollHeight]"
            )
            print(name, w, size)
            assert size[0] <= w
        shots.append(t.screenshot())
    for name in ["shelf", "type", "blueprint", "botanical", "month"]:
        choose(len(names))
        assert t.evaluate("state.theme") == name
        names.append(name)
        shots.append(t.screenshot())
    choose(names.index("auto"))
    gallery = b.new_page(viewport={"width": 960, "height": 1120})
    import base64

    cards = ""
    for name, label in zip(
        names,
        [
            "Japanese clock",
            "Vintage newspaper",
            "Productivity",
            "Pixel companion",
            "Day cycle · evening",
            "Bookshelf",
            "Typewriter",
            "Blueprint",
            "Botanical",
            "Month poster",
        ],
    ):
        data = base64.b64encode(shots[names.index(name)]).decode()
        cards += f'<div><h2>{label}</h2><img src="data:image/png;base64,{data}"></div>'
    gallery.set_content(
        "<style>body{background:#ddd;margin:0;display:flex;justify-content:center;flex-wrap:wrap;font:14px Arial}div{margin:0 10px}img{width:300px}h2{font-size:18px}</style>"
        + cards
    )
    gallery.set_viewport_size({"width": 960, "height": 1860})
    if "--preview" in sys.argv:
        gallery.screenshot(path="preview.png")
    for h, phase in [(9, "morning"), (10, "study"), (17, "study"), (18, "night")]:
        t.evaluate(
            "(h)=>{window.now=function(){var d=new Date(Date.now()+19800000);d.setUTCHours(h);return d};tick()}",
            h,
        )
        assert t.evaluate("document.body.className") == "auto " + phase
    t.reload(wait_until="networkidle")
    t.click(".mark")
    t.click("#start")
    for i in range(5):
        choose(i)
        assert t.inner_text("#start") == "Pause" and t.inner_text("#score") == "1 / 4"
    t.reload(wait_until="networkidle")
    assert t.evaluate("state.theme") == "auto" and t.inner_text("#start") == "Pause"
    t.evaluate("state.end=Date.now()-500;tick();tick()")
    assert t.inner_text("#minutes").startswith("25m")
    t.click("#due")
    t.click("#reveal")
    t.click("text=Good")
    assert t.evaluate("due().length") == 6
    t.click("text=Back to desk")
    t.click("#agenda")
    t.fill("#when", "2030-01-01")
    t.fill("#hour", "11:00")
    t.fill("#title", "Mock test")
    t.click("#event button")
    assert "Mock test" in t.inner_text("#agenda")
    t.click("text=Reflect & plan")
    t.fill("#notes", "A productive evening")
    t.locator("#next input").first.fill("Check errors")
    t.click("#journal button")
    t.evaluate("state.day=offset(-1);state.tomorrow.date=day();tick()")
    assert "Check errors" in t.inner_text("#rows")
    assert not errors, errors
    print("Checks passed")
    b.close()
