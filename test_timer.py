"""A focus app sends blocks of any length. The desk shows them and counts them once."""

import json
import os
import socket
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager
from http.client import HTTPConnection
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

VIEWS = ["simple", "clock", "analogue", "wallpaper", "photo"]
FITS = """()=>{
  const out=[], view=el('view'), covered=!view.hidden, w=innerWidth, h=innerHeight;
  const spots=covered ? [...view.querySelectorAll('.viewTimer span,.viewTime span')]
    : [el('remaining'),el('mode'),el('start')];
  for(const x of spots){
    const r=x.getBoundingClientRect();
    if(!r.width||r.left<-1||r.top<-1||r.right>w+1||r.bottom>h+1)out.push(x.id||x.textContent);
  }
  if(document.documentElement.scrollWidth>w+1)out.push('page is wider than the screen');
  if(!covered && el('frame').scrollHeight>el('frame').clientHeight+1)out.push('desk scrolls');
  return out}"""


class Local(HTTPConnection):
    def __init__(self, path):
        super().__init__("desk", timeout=10)
        self.path = str(path)

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect(self.path)


def ask(sock, method, path, body=None):
    link = Local(sock)
    link.request(method, path, json.dumps(body) if body is not None else None)
    reply = link.getresponse()
    data = json.loads(reply.read())
    link.close()
    return reply.status, data


@contextmanager
def server(binary, root):
    sock = root / "c.sock"
    args = [binary, "-supervised", "-isolated-port", "-store", root / "desk"]
    if not (root / "desk").exists():
        args.append("-create")
    proc = subprocess.Popen(
        [*args, "-control", sock], stdin=subprocess.PIPE, stdout=subprocess.PIPE
    )
    try:
        yield proc.stdout.readline().decode().strip(), sock, proc
    finally:
        proc.stdin.close()
        proc.wait(timeout=10)


def now():
    return int(time.time() * 1000)


def follow(sock, name, left, duration, rest=False, credit=None, end=None, **more):
    """left is in seconds. The block runs unless end is 0."""
    credit = (0 if rest else -(-left // 60)) if credit is None else credit
    op = dict(kind="Follow", id=name, end=now() + left * 1000 if end is None else end,
              left=left, duration=duration, rest=rest, credit=credit, **more)  # fmt: skip
    code, reply = ask(sock, "POST", "/ops", [op])
    assert code == 200, reply


def state(sock):
    return ask(sock, "GET", "/state")[1]["state"]


def opened(browser, url, errors):
    page = browser.new_page(viewport={"width": 600, "height": 800})
    page.set_default_timeout(30000)
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.goto(url)
    expect(page.locator("#connect")).to_have_text("Saved here")
    return page


def saved(page):
    expect(page.locator("#connect")).to_have_text("Saved here")
    assert page.locator("[role=dialog]").count() == 0


def pressed(page):
    return page.evaluate(
        """[...document.querySelectorAll('#controls [data-minutes]')]
        .filter(b=>b.getAttribute('aria-pressed')==='true').map(b=>b.textContent)"""
    )


def looks(page, sock, engine):
    shots = os.environ.get("TIMER_SHOTS")
    for name, left, duration, rest, text in (
        ("long", 5400, 90, False, "90 min · Focus"),
        ("short", 420, 7, True, "7 min · Break"),
        ("longest", 36000, 600, False, "600 min · Focus"),
    ):
        follow(sock, name, left, duration, rest, replace=True)
        length, word = text.split(" · ")
        expect(page.locator("#remaining")).to_have_text(length)
        expect(page.locator("#mode")).to_have_text(word)
        expect(page.locator("#start")).to_have_text("Pause")
        assert pressed(page) == []
        for rotation in ("portrait", "left", "right"):
            for view in ["desk", *VIEWS]:
                page.evaluate(
                    """([view,rotation])=>{state.rotation=rotation;
                    useView(view);tick()}""",
                    [view, rotation],
                )
                if view != "desk":
                    expect(page.locator("#view .viewTimer")).to_have_text(text)
                bad = page.evaluate(FITS)
                assert not bad, (engine, name, rotation, view, bad)
                if shots:
                    page.screenshot(
                        path=f"{shots}/{engine}-{name}-{rotation}-{view}.png"
                    )
        page.evaluate("state.rotation='portrait';useView('desk');tick()")
        saved(page)


def buttons(page, sock):
    follow(sock, "joined", 1200, 90, replace=True)
    remaining, start = page.locator("#remaining"), page.locator("#start")
    expect(remaining).to_have_text("20 min")
    start.click()
    expect(start).to_have_text("Start")
    saved(page)
    desk = state(sock)
    assert desk["end"] == 0 and 1190 <= desk["left"] <= 1200
    assert desk["follow"] == {"id": "joined", "credit": 20}
    start.click()
    expect(start).to_have_text("Pause")
    saved(page)
    assert state(sock)["end"] > now() and state(sock)["duration"] == 90
    # A running session asks first.
    page.locator('[data-minutes="50"]').dblclick()
    expect(remaining).to_have_text("50 min")
    assert pressed(page) == ["50 min"]
    saved(page)
    assert "follow" not in state(sock)
    # A focus block and a break of the same length are not the same preset.
    follow(sock, "five", 300, 5, end=0)
    # The mode already says Focus, so only the length shows that it arrived.
    expect(remaining).to_have_text("5 min")
    expect(page.locator("#mode")).to_have_text("Focus")
    assert pressed(page) == []
    page.locator('[data-minutes="5"]').click()
    expect(page.locator("#mode")).to_have_text("Break")
    assert pressed(page) == ["Break"]
    saved(page)


def restart(page, sock):
    """Starting a finished 5 minute focus block again must not make it a break."""
    follow(sock, "five", 1, 5, credit=1, replace=True)
    expect(page.locator("#remaining")).to_have_text("Done", timeout=15000)
    expect(page.locator("#start")).to_have_text("Restart")
    page.locator("#start").click()
    expect(page.locator("#mode")).to_have_text("Focus")
    saved(page)
    desk = state(sock)
    assert desk["duration"] == 5 and not desk["rest"] and desk["end"] > now()
    assert "follow" not in desk and desk["history"] == {}


def counted_once(page, sock):
    """The page notices the end, then the focus app confirms it twice."""
    follow(sock, "whole", 33 * 60, 90, end=0, replace=True)
    follow(sock, "whole", 1, 90, credit=33, end=now())
    expect(page.locator("#remaining")).to_have_text("Done", timeout=15000)
    saved(page)
    assert state(sock)["history"] == {}
    for _ in range(2):
        code, reply = ask(sock, "POST", "/ops", [{"kind": "Finish", "id": "whole"}])
        assert code == 200, reply
    expect(page.locator("#minutes")).to_contain_text("33m")
    page.evaluate("tick()")
    saved(page)
    assert list(state(sock)["history"].values()) == [33]
    assert state(sock)["count"] == 1


def now_view(page, sock):
    page.click(".row button + button")
    page.fill("#task", "Read chapter one")
    page.click("#edit button")
    page.click("#faces")
    page.locator("#viewOptions").get_by_role("button", name="Now", exact=True).click()
    view = page.locator("#viewBox")
    expect(view.locator(".nowTitle")).to_have_text("Read chapter one")
    view.get_by_role("button", name="Next step").click()
    page.fill("#focusText", "Open the book")
    page.locator("#focusForm").get_by_role("button", name="Save").click()
    view.get_by_role("button", name="Just 5 minutes").click()
    saved(page)
    desk = state(sock)
    assert desk["step0"] == {"task": "Read chapter one", "text": "Open the book"}
    assert desk["duration"] == 5 and not desk["rest"] and desk["end"] > now()
    view.get_by_role("button", name="Park it").click()
    page.fill("#focusText", "Library")
    expect(page.locator("#connect")).to_have_text("Saved here")
    assert state(sock)["drafts"]["park"] == {"text": "Library"}
    return desk["end"]


def recovered_thought(page, sock, deadline):
    view = page.locator("#viewBox")
    expect(page.locator("#focusText")).to_have_value("Library")
    page.locator("#focusForm").get_by_role("button", name="Save").click()
    saved(page)
    assert state(sock)["end"] == deadline
    assert "park" not in state(sock)["drafts"]
    assert state(sock)["captures"][0]["text"] == "Library"
    page.reload()
    expect(view.locator(".nowStep")).to_have_text("Open the book")
    assert view.locator("button").evaluate_all("""buttons=>buttons.every(b=>{
        const r=b.getBoundingClientRect();
        return r.width>=44 && r.height>=44 && r.top>=0 && r.bottom<=innerHeight &&
          b.contains(document.elementFromPoint(r.x+r.width/2, r.y+r.height/2))
    })""")
    view.get_by_role("button", name="Done", exact=True).click()
    expect(view.locator(".nowTitle")).to_contain_text("All done")
    saved(page)
    assert state(sock)["end"] == 0


def test_timer():
    # Socket paths hold 103 bytes, so use the shortest private folder there is.
    with tempfile.TemporaryDirectory(prefix="px") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        binary = root / "server"
        subprocess.run([sys.executable, "kindle/offline/build.py", binary], check=True)
        for engine in (pw.chromium, pw.webkit):
            if engine is pw.webkit and not Path(engine.executable_path).exists():
                print("WebKit is not installed for Playwright. Skipped.")
                continue
            browser, errors = engine.launch(), []
            home = root / engine.name[0]
            home.mkdir(mode=0o700)
            with server(binary, home) as (url, sock, _):
                assert "follow" in ask(sock, "GET", "/status")[1]["features"]
                page = opened(browser, url, errors)
                looks(page, sock, engine.name)
                buttons(page, sock)
                restart(page, sock)
                counted_once(page, sock)
                follow(sock, "abandoned", 2, 25, credit=1, replace=True)
                page.close()
            # Reset in the focus app while the desk was closed. The end passes.
            time.sleep(2.5)
            with server(binary, home) as (url, sock, proc):
                page = opened(browser, url, errors)
                # The page's clock runs up to a second late, so allow one more tick.
                expect(page.locator("#remaining")).to_have_text("Done", timeout=15000)
                saved(page)
                assert list(state(sock)["history"].values()) == [33]
                page.locator('[data-minutes="25"]').click()
                page.locator("#start").click()
                expect(page.locator("#start")).to_have_text("Pause")
                saved(page)
                page.locator('[data-minutes="25"]').dblclick()
                saved(page)
                deadline = now_view(page, sock)
                proc.kill()
                proc.wait(timeout=10)
                page.close()
            with server(binary, home) as (url, sock, _):
                recovered_thought(opened(browser, url, errors), sock, deadline)
            assert not errors, errors
            browser.close()
    print("Blocks of any length show, pause, restart and count once")


if __name__ == "__main__":
    test_timer()
