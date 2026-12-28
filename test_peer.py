"""The sync button and its page, in every state, on both desks."""

import os
import socket
import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_sync import OLD_DATES, desk, pair

# What the page must say in each state: the button, then its page.
STATES = {
    "": ("{} sync: off", "To turn it on"),
    "connected": ("{} connected", "saved here and on your {}"),
    "timer": ("{} connected", "except the timer"),
    "away": ("{} away", "will be shared when it is back"),
    "clock": ("Check clock", "Check the date and time"),
    "pair": ("Pair again", "unpair and pair them again"),
    "copy": ("Not synced", "Free some space"),
    "deaf": ("Not synced", "copy of Quillperch may be open"),
    "update": ("Not synced", "Update Quillperch on both"),
}
# Nothing in the row may touch, be cut or leave the screen, in any rotation.
FITS = """scrolls=>{
  const row=[...document.querySelectorAll('#agenda,#peerSync,#connect')].filter(e=>e.getClientRects().length);
  const box=row.map(e=>e.getBoundingClientRect()), bad=[];
  const others=[...document.querySelectorAll('#home button:not(#feed button)')].filter(e=>e.getClientRects().length&&!row.includes(e));
  const meet=(a,b)=>Math.min(a.right,b.right)-Math.max(a.left,b.left)>1&&Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top)>1;
  row.forEach((e,i)=>{const b=box[i];
    if(Math.min(b.width,b.height)<43.9)bad.push(e.id+' small '+b.width+'x'+b.height);
    if(e.id!=='agenda'&&e.scrollWidth>e.clientWidth+1)bad.push(e.id+' cut '+e.scrollWidth+'>'+e.clientWidth);
    if(b.left<-1||b.top<-1||b.right>innerWidth+1||(b.bottom>innerHeight+1&&!scrolls))bad.push(e.id+' off screen');
    box.forEach((o,j)=>{if(j>i&&meet(b,o))bad.push(e.id+' on '+row[j].id)});
    others.forEach(o=>{if(meet(b,o.getBoundingClientRect()))bad.push(e.id+' on '+(o.id||o.textContent))});
  });return bad}"""
PAGE_FITS = """()=>{
  const all=[...document.querySelectorAll('#peerPanel>*')].filter(e=>e.getClientRects().length), bad=[];
  all.forEach((e,i)=>{if(e.scrollWidth>e.clientWidth+1)bad.push(e.id+' cut');
    if(e.tagName==='BUTTON'&&Math.min(e.offsetWidth,e.offsetHeight)<44)bad.push(e.id+' small');
    if(i&&e.offsetTop<all[i-1].offsetTop+all[i-1].offsetHeight-1)bad.push(e.id+' overlaps')});
  const f=document.getElementById('frame');if(f.scrollWidth>f.clientWidth+1)bad.push('wide');return bad}"""


def shot(page, name):
    if folder := os.environ.get("SYNC_SHOTS"):
        page.screenshot(path=f"{folder}/{name}.png")


def visit(browser, url, size, errors, script=""):
    page = browser.new_page(
        has_touch=True, viewport=dict(zip(("width", "height"), size, strict=True))
    )
    page.set_default_timeout(30000)
    page.on("pageerror", lambda e: errors.append(str(e)))
    if script:
        page.add_init_script(script)
    page.goto(url)
    expect(page.locator("#connect")).to_have_text("Saved here")
    return page


def every_state(page, other, name, rotations):
    """Answer for the helper, so each state can be drawn at will."""
    now = {"peer": "", "last": 0, "done": False}
    page.route("**/v2/peer", lambda route: route.fulfill(json=now))
    # The page hears of a change through this request, so answer that too.
    waiting = []

    def changes(route):
        if route.request.post_data.split(" ")[1] != now["peer"]:
            route.fulfill(json={"revision": "0", "peer": now["peer"]})
        else:
            waiting.append(route)

    page.route("**/v2/changes", changes)
    button, words = page.locator("#peerSync"), page.locator("#peerWords")
    for state, (label, text) in STATES.items():
        now.update(peer=state, last=1767225600 if state else 0)
        # A listener already waits with the old state. Start the next one.
        while waiting:
            waiting.pop().abort()
        page.reload()
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.evaluate("readerDesk.save=()=>{}")
        expect(button).to_have_text(label.format(other))
        assert page.locator("#connect").is_hidden()
        for theme in ("quiet", "press", "clean", "pixel"):
            for rotation in rotations:
                page.evaluate(
                    "([t,r])=>{Object.assign(state,{theme:t,rotation:r});tick()}",
                    [theme, rotation],
                )
                # The Mac window scrolls, and always did in one theme.
                bad = page.evaluate(FITS, other == "Kindle")
                assert not bad, (name, state, theme, rotation, bad)
                if theme == "pixel":
                    shot(page, f"{name}-{state or 'off'}-{rotation}")
                page.evaluate("el('peerSync').click()")
                expect(words).to_contain_text(text.format(other))
                bad = page.evaluate(PAGE_FITS)
                assert not bad, (name, state, theme, rotation, bad)
                if theme == "pixel":
                    shot(page, f"{name}-{state or 'off'}-{rotation}-page")
                page.evaluate("page('home')")
        page.evaluate("el('peerSync').click()")
        paired = state not in ("", "pair")
        assert page.locator("#peerNow").is_visible() == paired
        picture = page.locator("#peerPicture")
        assert picture.is_visible() == (
            other == "Mac" and state in ("connected", "timer")
        )
        if state == "connected" and name == "kindle":
            expect(picture).to_have_text("Send a picture to the Mac")
            for confirmed in (False, True):
                with page.expect_request(lambda req: req.post_data == "picture"):
                    picture.click()
                    expect(page.locator("#home")).to_be_visible()
                    now["sent"] = confirmed
                    expect(page.locator("#peerTold")).not_to_have_text("Sent")
                expect(page.locator("#peerTold")).to_have_text(
                    "Sent" if confirmed else "The Mac did not confirm the picture."
                )
            # A draft remains local, even during a delayed capture.
            page.evaluate(
                "page('home');openPriority(0,'Private words');el('peerSync').click()"
            )
            held = []
            delay = held.append
            page.route("**/v2/peer", delay)
            with page.expect_request(lambda req: req.post_data == "picture"):
                picture.click()
            expect(page.locator("#edit")).to_be_hidden()
            while not any(r.request.post_data == "picture" for r in held):
                page.wait_for_timeout(20)
            sent = next(r for r in held if r.request.post_data == "picture")
            held.remove(sent)
            sent.fulfill(json={"sent": True})
            expect(page.locator("#peerTold")).to_have_text("Sent")
            page.evaluate("page('home')")
            expect(page.locator("#task")).to_have_value("Private words")
            expect(page.locator("#edit")).to_be_visible()
            page.evaluate("show('edit',false);el('peerSync').click()")
            expect(page.locator("#peerPanel")).to_be_visible()
            picture.click()
            page.evaluate("openPriority(1,'New draft')")
            page.wait_for_timeout(800)
            assert all(route.request.post_data != "picture" for route in held)
            expect(page.locator("#task")).to_have_value("New draft")
            page.evaluate("show('edit',false);page('peerPanel')")
            while held:
                held.pop().fulfill(json=now)
            page.unroute("**/v2/peer", delay)
            del now["sent"]
        assert page.locator("#peerWhen").is_visible() == bool(state)
        shown = page.locator("#peerPanel").inner_text()
        assert not any(c in shown for c in ("192.", "9444", "BEGIN", ".local"))
        if paired:
            expect(page.locator("#peerWhen")).to_contain_text("Last synced")
    while waiting:
        waiting.pop().abort()
    page.unroute("**/v2/changes")
    page.unroute("**/v2/peer")


def unsaved(page):
    """A save that fails is always said, whatever sync has to say."""
    page.evaluate("page('home')")
    page.route("**/v2/commands", lambda route: route.fulfill(status=503))
    page.evaluate("state.pet='owl';save();tick()")
    expect(page.locator("#connect")).to_have_text("Unsaved")
    expect(page.locator("#connect")).to_be_visible()
    expect(page.locator("#peerSync")).to_be_hidden()
    expect(page.locator("body > [role=status]")).to_contain_text("Save unconfirmed")
    bad = page.evaluate(FITS, False)
    assert not bad, bad
    shot(page, "unsaved")
    # Even a finished exchange is no success while something here is not saved.
    page.route(
        "**/v2/peer",
        lambda route: route.fulfill(
            json={"peer": "connected", "last": 1, "done": True}
        ),
    )
    page.evaluate("page('home');el('peerSync').click()")
    expect(page.locator("body > [role=status]")).to_be_visible()
    expect(page.locator("#peerWords")).to_contain_text("not saved yet")
    expect(page.locator("#peerNow")).to_be_visible()
    page.evaluate("el('peerNow').click()")
    expect(page.locator("#peerTold")).to_contain_text("not saved yet")
    assert "same" not in page.locator("#peerPanel").inner_text()
    page.unroute("**/v2/peer")
    page.evaluate("page('home')")
    page.unroute("**/v2/commands")
    page.get_by_role("button", name="Retry").click()
    expect(page.locator("#connect")).to_be_hidden()
    expect(page.locator("#peerSync")).to_be_visible()


def saves_while_syncing(page):
    """A save that starts or fails during the exchange is no success either."""
    # Sync now is only offered once the panel knows about the other device.
    page.route("**/v2/peer", lambda route: route.fulfill(json={"peer": "away"}))
    page.evaluate("page('home');el('peerSync').click()")
    expect(page.locator("#peerNow")).to_be_visible()
    page.unroute("**/v2/peer")
    # Answer the earlier panel request last.
    late = []
    page.route("**/v2/peer", late.append)
    with page.expect_request("**/v2/peer"):
        page.evaluate("page('home');el('peerSync').click()")
    with page.expect_request(lambda req: req.post_data == "now"):
        page.evaluate("el('peerNow').click()")
    # The request is seen a moment before the route holds it.
    while len(late) < 2:
        page.wait_for_timeout(20)
    now = [route for route in late if route.request.post_data == "now"]
    assert len(now) == 1, [route.request.post_data for route in late]
    now[0].fulfill(json={"peer": "connected", "done": True})
    expect(page.locator("#peerTold")).to_contain_text("Both desks are the same")
    for route in late:
        if route is not now[0]:
            route.fulfill(json={"peer": "away"})
    page.wait_for_timeout(100)
    expect(page.locator("#peerWords")).to_contain_text("is connected")
    page.unroute("**/v2/peer")
    peer = {"peer": "connected", "last": 1, "done": True}
    page.route("**/v2/peer", lambda route: route.fulfill(json=peer))
    page.evaluate("page('home');el('peerSync').click();el('peerNow').click()")
    expect(page.locator("#peerTold")).to_have_text("Synced. Both desks are the same.")
    peer.update(peer="deaf", done=False)
    page.evaluate("el('peerNow').click()")
    expect(page.locator("#peerTold")).to_contain_text("cannot listen for the Kindle")
    peer["peer"] = "connected"
    page.evaluate("el('peerNow').click()")
    expect(page.locator("#peerTold")).to_have_text(
        "Still syncing. Try again in a moment."
    )
    peer.update(peer="timer", done=True)
    page.evaluate("el('peerNow').click()")
    expect(page.locator("#peerTold")).to_contain_text("everything except the timer")
    assert "are the same" not in page.locator("#peerPanel").inner_text()
    peer["peer"] = "connected"
    held = []
    page.route("**/v2/commands", held.append)
    page.evaluate("state.pet='rabbit';save();el('peerNow').click()")
    expect(page.locator("#peerTold")).to_contain_text("not saved yet")
    while held:
        held.pop(0).continue_()
    page.unroute("**/v2/commands")
    expect(page.locator("#peerTold")).to_have_text("")
    page.unroute("**/v2/peer")
    page.evaluate("page('home')")


def sync_now(page, label, result):
    held = []
    page.route("**/v2/peer", lambda route: held.append(route))
    page.evaluate("page('home');el('peerSync').click()")
    page.evaluate("el('peerNow').click()")
    expect(page.locator("#peerNow")).to_have_text("Syncing")
    expect(page.locator("#peerSync")).to_have_text("Syncing")
    while held:
        held.pop(0).continue_()
    page.unroute("**/v2/peer")
    expect(page.locator("#peerTold")).to_contain_text(result, timeout=5000)
    expect(page.locator("#peerSync")).to_have_text(label)
    expect(page.locator("#peerNow")).to_have_text("Sync now")


def test_peer():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        mac_app, reader_app = root / "desk-server", root / "pilot"
        build = [sys.executable, "kindle/offline/build.py"]
        subprocess.run([*build, mac_app, "--desktop"], check=True)
        subprocess.run([*build, reader_app], check=True)
        browser, errors = pw.chromium.launch(), []
        old = "window.deskLegacy=true;" + OLD_DATES
        turns = ("portrait", "left", "right")
        for name, app, size, other, script in (
            ("kindle", reader_app, (600, 800), "Mac", old),
            ("kindle-short", reader_app, (600, 680), "Mac", old),
            ("kindle-new", reader_app, (600, 800), "Mac", ""),
            ("mac", mac_app, (1040, 720), "Kindle", "window.deskLayout='wide'"),
            (
                "mac-kindle",
                mac_app,
                (1040, 720),
                "Kindle",
                "window.deskLayout='kindle'",
            ),
        ):
            with desk(app, root / name) as (_, url):
                page = visit(browser, url, size, errors, script)
                expect(page.locator("#peerSync")).to_have_text(f"{other} sync: off")
                if script == old:
                    # The real engine never looks at :empty again, so text that
                    # arrives later would stay hidden there.
                    assert not page.evaluate(
                        "[].some.call(document.querySelectorAll('style'),"
                        " function (x) { return x.textContent.indexOf(':empty') >= 0; })"
                    )
                unsaved(page)
                saves_while_syncing(page)
                every_state(page, other, name, turns)
                page.close()

        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]
        homes = pair(mac_app, reader_app, root, port)
        mac_args = ["-sync-home", homes["mac"], "-sync-listen", f"127.0.0.1:{port}"]
        with desk(reader_app, root / "r", "-sync-home", homes["reader"]) as (_, url):
            reader = visit(browser, url, (600, 800), errors, old)
            expect(reader.locator("#peerSync")).to_have_text("Mac away", timeout=15000)
            sync_now(reader, "Mac away", "No answer from your Mac")
            with desk(mac_app, root / "m", *mac_args) as (_, url):
                mac = visit(browser, url, (1040, 720), errors)
                sync_now(reader, "Mac connected", "Both desks are the same")
                expect(reader.locator("#peerWhen")).to_contain_text("today at")
                expect(mac.locator("#peerSync")).to_have_text("Kindle connected")
                sync_now(mac, "Kindle connected", "Both desks are the same")
                shot(mac, "mac-synced")
                shot(reader, "kindle-synced")
            sync_now(reader, "Mac away", "No answer from your Mac")
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_peer()
    print("The sync button and page passed in every state, rotation and engine")
