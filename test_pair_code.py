"""The digit pad on the Kindle, in both engines, every style and every turn."""

import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_peer import shot, visit
from test_sync import desk

# Every part of the pad is on the screen without scrolling, large enough to
# touch, not cut and not on top of another part.
PAD_FITS = """()=>{
  const bad=[], pad=document.getElementById('joinPad');
  const all=[...pad.querySelectorAll('button,h1,#joinWords,#joinCode')], box=all.map(e=>e.getBoundingClientRect());
  if(all.length!==17)bad.push('parts '+all.length);
  all.forEach((e,i)=>{const b=box[i],name=e.id||e.textContent;
    if(b.width<1||b.height<1)bad.push(name+' hidden');
    if(e.tagName==='BUTTON'&&Math.min(b.width,b.height)<44)bad.push(name+' small');
    if(b.left<0||b.top<0||b.right>innerWidth||b.bottom>innerHeight)
      bad.push(name+' off screen '+[b.left,b.top,b.right,b.bottom].map(Math.round));
    if(e.scrollWidth>e.clientWidth+1)bad.push(name+' cut');
    box.forEach((o,j)=>{if(j>i&&Math.min(b.right,o.right)-Math.max(b.left,o.left)>1&&
      Math.min(b.bottom,o.bottom)-Math.max(b.top,o.top)>1)bad.push(name+' on '+(all[j].id||all[j].textContent))});
  });return bad}"""


class Helper:
    """Answers for the program on the Kindle."""

    def __init__(self, page):
        self.peer = {"peer": "", "last": 0, "done": False, "pair": True}
        self.pair = {"state": "", "paired": False, "digits": 9}
        self.after = None  # what the next question about progress finds
        self.stopped = None  # what Cancel finds when it comes too late
        self.sent = []
        self.slow = None  # holds the answer to a code
        self.silent = None  # holds what the page asks about sync
        self.asked = []
        self.listening = []  # the page waits here for news
        page.route("**/v2/peer", self.answer_peer)
        page.route("**/v2/pair", self.answer)
        page.route("**/v2/changes", lambda route: self.listening.append(route))

    def answer_peer(self, route):
        self.asked.append(route.request.post_data or "")
        if self.silent is not None:
            self.silent.append(route)
        else:
            route.fulfill(json=self.peer)

    def news(self, page, state):
        """The program on the Kindle says that sync has another state."""
        self.peer["peer"] = state
        for _ in range(500):
            if self.listening:
                break
            page.wait_for_timeout(20)
        self.listening.pop().fulfill(json={"revision": "0", "peer": state})

    def answer(self, route):
        body = route.request.post_data or ""
        self.sent.append(body)
        if body.startswith("code "):
            self.pair = {**self.pair, "state": "working", "reason": ""}
            if self.slow is not None:
                self.slow.append((route, dict(self.pair)))
                return
        elif body == "" and self.pair["state"] == "working" and self.after:
            self.pair, self.after = {**self.pair, **self.after}, None
        elif body == "unpair":
            self.pair = {"state": "", "paired": False, "digits": 9}
            self.peer["peer"] = ""
        elif body == "stop":
            self.pair["state"] = "failed"
            self.pair.update(self.stopped or {})
        route.fulfill(json=self.pair)


def started(page):
    # The page's own rules can refuse wait_for_function.
    for _ in range(500):
        if page.evaluate("!!(window.state&&window.el&&el('peerNow'))"):
            return
        page.wait_for_timeout(10)
    raise AssertionError("the page did not start")


def press(page, digits):
    for digit in digits:
        page.locator("#joinKeys").get_by_text(digit, exact=True).click()


def pad(page, name):
    helper = Helper(page)
    # The first page already waits for the real program's news.
    page.reload()
    started(page)
    code, go = page.locator("#joinCode"), page.locator("#joinGo")
    words, told = page.locator("#joinWords"), page.locator("#peerTold")

    page.evaluate("el('peerSync').click()")
    expect(page.locator("#peerWords")).to_contain_text("pair this Kindle")
    expect(page.locator("#peerUnpair")).to_be_hidden()
    page.locator("#peerPair").click()
    expect(code).to_have_text("___ ___ ___")
    expect(page.locator("#peerWords")).to_be_hidden()
    expect(words).to_contain_text("Pair a Kindle")
    for theme in (
        "quiet",
        "press",
        "clean",
        "pixel",
        "shelf",
        "type",
        "blueprint",
        "botanical",
        "month",
    ):
        for rotation in ("portrait", "left", "right"):
            page.evaluate(
                "([t,r])=>{Object.assign(state,{theme:t,rotation:r});tick()}",
                [theme, rotation],
            )
            bad = page.evaluate(PAD_FITS)
            assert not bad, (name, theme, rotation, bad)
            if theme == "pixel":
                shot(page, f"pad-{name}-{rotation}")
    # A real touch must reach the right key in a turned desk as well.
    press(page, "0071234")
    expect(code).to_have_text("007 123 4__")
    expect(go).to_be_disabled()
    page.locator("#joinKeys").get_by_text("Delete").click()
    expect(code).to_have_text("007 123 ___")
    press(page, "890")
    expect(go).to_be_enabled()
    page.evaluate("Object.assign(state,{theme:'pixel',rotation:'portrait'});tick()")

    # A wrong code: say so, forget it and let the person try again.
    helper.after = {"state": "failed", "reason": "wrong", "message": "That code is not right. 2 tries are left."}  # fmt: skip
    go.click()
    expect(words).to_contain_text("Pairing with your Mac")
    expect(go).to_be_disabled()
    press(page, "5")  # ignored while it works
    expect(words).to_contain_text("2 tries are left")
    expect(code).to_have_text("___ ___ ___")
    assert helper.sent.count("code 007123890") == 1

    # One wrong digit in the first part: keep the rest. Longest message.
    press(page, "9" * 20)
    expect(code).to_have_text("999 999 999 999 99")
    assert not page.evaluate(PAD_FITS)
    helper.after = {
        "state": "failed", "reason": "absent",
        "message": "No Mac answered. Check the digits, and that the code is still on your Mac. If they are right, your Mac and Kindle are on different networks. Join both to the same Wi-Fi and get a new code.",
    }  # fmt: skip
    go.click()
    expect(words).to_contain_text("different networks")
    expect(code).to_have_text("999 999 999 999 99")
    for rotation in ("portrait", "left", "right"):
        page.evaluate("r=>{state.rotation=r;tick()}", rotation)
        bad = page.evaluate(PAD_FITS)
        assert not bad, (name, rotation, bad)
        shot(page, f"pad-{name}-absent-{rotation}")
    page.evaluate("state.rotation='portrait';tick()")
    helper.after = {"state": "failed", "reason": "cut", "message": "The connection was cut. Try the same code again."}  # fmt: skip
    go.click()
    expect(words).to_contain_text("was cut")
    expect(code).to_have_text("999 999 999 999 99")
    page.locator("#joinKeys").get_by_text("Clear").click()
    expect(code).to_have_text("___ ___ ___")

    # Leaving forgets the digits, and Cancel stops an attempt.
    press(page, "123")
    page.evaluate("page('home');el('peerSync').click()")
    expect(page.locator("#joinPad")).to_be_hidden()
    page.locator("#peerPair").click()
    expect(code).to_have_text("___ ___ ___")
    press(page, "007123456")
    go.click()
    page.locator("#joinCancel").click()
    expect(page.locator("#peerWords")).to_be_visible()
    assert helper.sent[-1] == "stop"

    # Cancel can come too late, after this Kindle was paired.
    page.locator("#peerPair").click()
    press(page, "007123456")
    helper.stopped = {"reason": "unconfirmed", "paired": True, "message": "This Kindle is paired, but your Mac did not confirm it."}  # fmt: skip
    go.click()
    page.locator("#joinCancel").click()
    expect(told).to_contain_text("your Mac did not confirm it")
    # Only news of the Mac itself settles that.
    helper.news(page, "away")
    expect(page.locator("#peerSync")).to_have_text("Mac away")
    expect(told).to_contain_text("your Mac did not confirm it")
    helper.news(page, "connected")
    expect(told).to_be_hidden()
    helper.news(page, "")
    expect(page.locator("#peerPair")).to_be_visible()
    # Cancel can overtake the code and find nothing to stop, so it asks again.
    helper.stopped, helper.slow = None, []
    page.locator("#peerPair").click()
    press(page, "007123456")
    go.click()
    page.locator("#joinCancel").click()
    expect(page.locator("#peerPair")).to_be_visible()
    assert helper.sent[-1] == "stop", helper.sent
    stops = helper.sent.count("stop")
    route, answer = helper.slow.pop()
    helper.slow = None
    route.fulfill(json=answer)
    page.wait_for_timeout(200)
    assert helper.sent.count("stop") == stops + 1, helper.sent
    # A new attempt is not stopped by an old cancel.
    helper.slow = []
    page.locator("#peerPair").click()
    press(page, "007123456")
    go.click()
    page.locator("#joinCancel").click()
    expect(page.locator("#peerPair")).to_be_visible()
    route, answer = helper.slow.pop()
    helper.slow, stops = None, helper.sent.count("stop")
    page.locator("#peerPair").click()
    press(page, "007123456")
    go.click()
    route.fulfill(json=answer)
    page.wait_for_timeout(200)
    assert helper.sent.count("stop") == stops, helper.sent
    page.locator("#joinCancel").click()
    expect(page.locator("#peerPair")).to_be_visible()
    helper.pair.update(reason="", paired=False)
    page.evaluate("page('home');el('peerSync').click()")

    # Success closes the pad and shows the shared desk.
    page.locator("#peerPair").click()
    press(page, "007123456")
    helper.after = {"state": "paired", "reason": "", "paired": True}
    helper.peer["peer"] = "connected"
    go.click()
    expect(told).to_contain_text("Paired. This desk is now shared")
    expect(page.locator("#joinPad")).to_be_hidden()
    expect(page.locator("#peerPair")).to_be_hidden()
    expect(page.locator("#peerWords")).to_contain_text("is connected")
    shot(page, f"pad-{name}-paired")

    # Pairing that ends while another page is read leaves that page alone.
    helper.pair.update(state="", paired=False)
    helper.peer["peer"] = ""
    page.evaluate("page('home');el('peerSync').click()")
    page.locator("#peerPair").click()
    press(page, "007123456")
    go.click()
    page.evaluate("page('revise')")
    page.evaluate("document.body.style.minHeight='3000px';scrollTo(0,400)")
    helper.after = {"state": "paired", "reason": "", "paired": True}
    page.wait_for_function(
        "()=>!el('joinPad').offsetHeight&&!el('peerPanel').classList.contains('pairing')"
    )
    assert page.evaluate("scrollY") == 400
    page.evaluate("document.body.style.minHeight='';scrollTo(0,0)")

    # Paired here, but the Mac did not confirm: say that and offer to unpair.
    helper.pair.update(state="", paired=False)
    helper.peer["peer"] = ""
    page.evaluate("page('home');el('peerSync').click()")
    page.locator("#peerPair").click()
    press(page, "007123456")
    helper.after = {"state": "failed", "reason": "unconfirmed", "paired": True, "message": "This Kindle is paired, but your Mac did not confirm it."}  # fmt: skip
    helper.peer["peer"] = "away"
    go.click()
    expect(told).to_contain_text("your Mac did not confirm it")
    expect(page.locator("#joinPad")).to_be_hidden()
    expect(page.locator("#peerUnpair")).to_be_visible()
    helper.peer["peer"] = "connected"

    # Unpairing takes two taps. A visit in between starts over.
    part = page.locator("#peerUnpair")
    part.click()
    expect(told).to_contain_text("Tap again")
    page.evaluate("page('home');el('peerSync').click()")
    expect(part).to_have_text("Unpair this Kindle")
    # So does another button that takes the warning off the page.
    part.click()
    expect(part).to_have_text("Unpair now")
    helper.peer["done"] = True
    page.locator("#peerNow").click()
    expect(part).to_have_text("Unpair this Kindle")
    expect(told).to_contain_text("Both desks are the same")
    assert "unpair" not in helper.sent
    # The brightness panel offers the same, before the first news of the Mac.
    page.evaluate("page('home')")
    page.reload()
    started(page)
    page.evaluate("el('peerSync').click();el('peerNow').click()")
    expect(told).to_contain_text("Both desks are the same")
    # A wish that never got an answer ends with that visit.
    helper.silent, helper.listening = [], []
    page.reload()
    started(page)
    page.evaluate("el('peerSync').click();el('peerNow').click();page('home')")
    helper.news(page, "away")
    expect(page.locator("#peerSync")).to_have_text("Mac away")
    helper.silent, helper.asked = None, []
    page.evaluate("el('peerSync').click()")
    expect(page.locator("#peerNow")).to_be_visible()
    page.wait_for_timeout(700)
    assert "now" not in helper.asked, helper.asked
    part.click()
    part.click()
    expect(told).to_contain_text("Unpaired")
    expect(page.locator("#peerPair")).to_be_visible()
    assert helper.sent.count("unpair") == 1
    assert "007123456" not in page.evaluate("location.href+document.cookie")
    assert not page.evaluate("Object.keys(localStorage).length")

    # Without Wi-Fi, and with an older helper that cannot pair.
    helper.pair = {"state": "", "paired": False, "digits": 0}
    page.locator("#peerPair").click()
    helper.after = {"state": "failed", "reason": "offline", "message": "This Kindle is not on Wi-Fi."}  # fmt: skip
    press(page, "007123456")
    go.click()
    expect(words).to_contain_text("not on Wi-Fi")
    page.locator("#joinCancel").click()
    del helper.peer["pair"]
    page.evaluate("page('home');el('peerSync').click()")
    expect(page.locator("#peerPair")).to_be_hidden()
    expect(part).to_be_hidden()


def test_pair_code():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        app = root / "pilot"
        subprocess.run([sys.executable, "kindle/offline/build.py", app], check=True)
        browser, errors = pw.chromium.launch(), []
        for name, size, script in (
            ("old", (600, 800), "window.deskLegacy=true"),
            ("new", (600, 800), ""),
            ("wide", (800, 600), "window.deskLegacy=true"),
        ):
            with desk(app, root / name) as (_, url):
                page = visit(browser, url, size, errors, script)
                pad(page, name)
                page.close()
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_pair_code()
    print("The digit pad fits, takes touches and explains itself in every turn")
