"""Two desks, two helpers, one pairing. Edits cross both ways without a tap."""

import json
import os
import socket
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path

from playwright.sync_api import expect, sync_playwright


def link(binary, *args, data=None):
    return subprocess.run(
        [binary, "-link", *args], input=data, capture_output=True, check=True
    ).stdout


def pair(mac, reader, root, port):
    """Exchange only public cards, as the pairing script does."""
    homes = {"mac": root / "MacKeys", "reader": root / "ReaderKeys"}
    tools = {"mac": mac, "reader": reader}
    prints = {
        role: link(tools[role], "create", "-role", role, "-home", home).strip()
        for role, home in homes.items()
    }
    for role, other in (("mac", "reader"), ("reader", "mac")):
        card = link(tools[other], "public", "-role", other, "-home", homes[other])
        link(
            tools[role], "enroll", "-role", role, "-home", homes[role],
            "-public", "-", "-fingerprint", prints[other], data=card,
        )  # fmt: skip
    link(
        reader, "addresses", "-role", "reader", "-home", homes["reader"],
        "-public", "-", data=f"127.0.0.1:{port}\n".encode(),
    )  # fmt: skip
    return homes


@contextmanager
def desk(binary, folder, *args):
    command = [binary, "-supervised", "-isolated-port", "-store", folder, *args]
    if not folder.exists():
        command.append("-create")
    proc = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    try:
        yield proc, proc.stdout.readline().decode().strip()
    finally:
        proc.stdin.close()
        try:
            proc.wait(timeout=8)
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
            proc.stdout.close()


# The Kindle's 2011 browser does not read a bare date, and writes a bad one as
# text instead of stopping. Do so here too.
OLD_DATES = """(() => {
  const real = Date, parse = Date.parse, iso = Date.prototype.toISOString, bare = /^\\d{4}-\\d\\d-\\d\\d$/;
  Date.parse = (text) => bare.test(text) ? NaN : parse(text);
  Date.prototype.toISOString = function () { return isNaN(this) ? "Invalid Date" : iso.call(this); };
  window.Date = new Proxy(real, {construct(target, args) {
    return new target(...(args.length === 1 && bare.test(args[0]) ? [NaN] : args));
  }});
})()"""


def open_page(browser, url, width, height, errors):
    page = browser.new_page(has_touch=True, viewport={"width": width, "height": height})
    page.add_init_script(OLD_DATES)
    page.set_default_timeout(30000)
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.goto(url)
    expect(page.locator("#connect")).to_have_text("Saved here")
    return page


def until(page, condition, timeout=6000):
    """The page forbids eval, so ask from outside instead of polling inside."""
    deadline = time.monotonic() + timeout / 1000
    while not page.evaluate(condition):
        assert time.monotonic() < deadline, condition
        page.wait_for_timeout(20)


def crossing(source, target, change, seen):
    """Milliseconds from an edit on one page to the other page showing it."""
    target.evaluate(
        """()=>{window.arrival=new Promise(done=>{
          const check=()=>{if(SEEN)done(Date.now());else setTimeout(check,4)};check()})}""".replace(
            "SEEN", seen
        )
    )
    started = source.evaluate("()=>{const t=Date.now();" + change + ";return t}")
    return target.evaluate("()=>arrival") - started


def drafts(browser, root, mac_desk, reader_desk, errors):
    """A reflection can be saved long after it was started, over a newer note."""
    folders = {"mac": root / "draft mac", "reader": root / "draft reader"}
    note = "state.journal[day()]"

    def reopen():
        return desk(reader_desk[0], folders["reader"], *reader_desk[1])

    def put_away(page, *texts):
        expect(page.locator("body > [role=status]")).to_contain_text(
            "Some text did not fit", timeout=25000
        )
        page.get_by_role("button", name="See it").click()
        for text in texts:
            expect(page.locator("#editConflict")).to_contain_text(text)
        page.get_by_role("button", name="Do not show again").click()

    with desk(mac_desk[0], folders["mac"], *mac_desk[1]) as (_, url):
        mac = open_page(browser, url, 1040, 720, errors)
        with reopen() as (_, url):
            reader = open_page(browser, url, 600, 800, errors)
            expect(mac.locator("#peerSync")).to_have_text(
                "Kindle connected", timeout=20000
            )
            reader.evaluate("plan()")
            reader.fill("#notes", "Kindle half note")
            reader.wait_for_timeout(900)
            expect(reader.locator("#connect")).to_have_text("Saved here")
        mac.evaluate(f"{note}='Mac note';save()")
        expect(mac.locator("#connect")).to_have_text("Saved here")
        with reopen() as (_, url):
            # The draft opens over a note it knows nothing about. Both stay.
            reader = open_page(browser, url, 600, 800, errors)
            until(reader, f"{note}==='Mac note'", timeout=20000)
            reader.evaluate("plan()")
            assert reader.input_value("#notes") == "Kindle half note"
            reader.evaluate("el('journal').requestSubmit()")
            until(mac, f"{note}==='Mac note\\n\\nKindle half note'")

            # A note changed only here is replaced, not joined to itself.
            reader.evaluate("plan()")
            reader.fill("#notes", "Rewritten")
            reader.wait_for_timeout(900)
        with reopen() as (_, url):
            reader = open_page(browser, url, 600, 800, errors)
            reader.evaluate("plan()")
            assert reader.input_value("#notes") == "Rewritten"
            reader.evaluate("el('journal').requestSubmit()")
            until(mac, f"{note}==='Rewritten'", timeout=20000)

            # Only the priorities changed here, so the newer note stays as it is.
            reader.evaluate("plan()")
            reader.locator("#next input").first.fill("Read chapter 4")
            mac.evaluate(f"{note}='Mac again';save()")
            until(reader, f"{note}==='Mac again'")
            reader.evaluate("el('journal').requestSubmit()")
            until(mac, "state.tomorrow && state.tomorrow.tasks[0]==='Read chapter 4'")
            assert mac.evaluate(note) == "Mac again"

            # Each priority follows its own edits, even while a sibling has focus.
            reader.evaluate("plan()")
            reader.locator("#next input").nth(1).fill("Reader second")
            mac.evaluate("""state.tomorrow.tasks=['First','', 'Third','Fourth'];
                         state.journal[day()]='Changed note';save()""")
            until(reader, "state.tomorrow.tasks[3]==='Fourth'")
            expect(reader.locator("#notes")).to_have_value("Changed note")
            expect(reader.locator("#next input").nth(1)).to_be_focused()
            reader.evaluate("el('journal').requestSubmit()")
            until(mac, "state.tomorrow.tasks[1]==='Reader second'")
            assert mac.evaluate("state.tomorrow.tasks") == [
                "First",
                "Reader second",
                "Third",
                "Fourth",
            ]

            # Too long together: nothing stops, nothing is asked, and the text
            # that was cut is kept on both.
            reader.evaluate("plan()")
            reader.fill("#notes", "r" * 1400)
            mac.evaluate("state.tomorrow.tasks[1]='Mac second'")
            mac.evaluate(f"{note}='m'.repeat(1400);save()")
            until(reader, f"{note}[0]==='m'")
            reader.evaluate("el('journal').requestSubmit()")
            reader.evaluate("state.tasks[3]='Written after';save();rows()")
            until(mac, "state.tasks[3]==='Written after'")
            expect(reader.locator("#connect")).to_have_text("Saved here")
            assert mac.evaluate("state.tomorrow.tasks[1]") == "Mac second"
            joined = mac.evaluate(note)
            assert len(joined) == 1500 and joined.endswith("r" * 1400)
            assert reader.evaluate("!state.drafts || !state.drafts.plan")
            for page in (reader, mac):
                put_away(page, "m" * 1400)
            for folder in folders.values():
                # Putting it away reaches the disk a moment after the tap.
                limit = time.monotonic() + 5
                while (
                    len(list(folder.glob("read-*.json"))) != 1
                    or list(folder.glob("kept-*.json"))
                ) and time.monotonic() < limit:
                    mac.wait_for_timeout(50)
                assert len(list(folder.glob("read-*.json"))) == 1
                assert not list(folder.glob("kept-*.json"))


def test_sync():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        mac_app, reader_app = root / "desk-server", root / "pilot"
        build = [sys.executable, "kindle/offline/build.py"]
        subprocess.run([*build, mac_app, "--desktop"], check=True)
        subprocess.run([*build, reader_app], check=True)
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]
        homes = pair(mac_app, reader_app, root, port)
        mac_args = ["-sync-home", homes["mac"], "-sync-listen", f"127.0.0.1:{port}"]
        reader_args = ["-sync-home", homes["reader"]]
        browser = pw.chromium.launch()
        errors = []
        reader_folder = root / "reader desk"
        with desk(reader_app, reader_folder, *reader_args) as (_, reader_url):
            # The reader works alone and says so quietly.
            reader = open_page(browser, reader_url, 600, 800, errors)
            badge = reader.locator("#peerSync")
            expect(badge).to_have_text("Mac away", timeout=15000)
            assert reader.locator("[role=dialog],[role=alert]").count() == 0
            reader.evaluate("state.tasks[0]='Written alone';save();rows();tick()")
            expect(reader.locator("#connect")).to_have_text("Saved here")
            if folder := os.environ.get("SYNC_SHOTS"):
                reader.screenshot(path=f"{folder}/away.png")
                reader.evaluate("state.rotation='left';save();tick()")
                reader.screenshot(path=f"{folder}/away-left.png")
                reader.evaluate("state.rotation='portrait';save();tick()")

            with desk(mac_app, root / "mac desk", *mac_args) as (_, mac_url):
                mac = open_page(browser, mac_url, 1040, 720, errors)
                until(mac, "state.tasks[0]==='Written alone'", timeout=40000)
                expect(badge).to_have_text("Mac connected")
                reader.tap("#peerSync")
                expect(reader.locator("#peerWords")).to_contain_text(
                    "saved here and on your Mac"
                )
                reader.get_by_role("button", name="Back to desk").tap()

                times = {"mac": [], "reader": []}
                for n in range(12):
                    for name, source, target in (
                        ("mac", mac, reader),
                        ("reader", reader, mac),
                    ):
                        text = f"{name} {n}"
                        times[name].append(
                            crossing(
                                source,
                                target,
                                f"state.tasks[1]='{text}';state.done[1]=false;save();rows();tick()",
                                f"el('rows').textContent.includes('{text}')",
                            )
                        )
                for name, taken in times.items():
                    print(
                        f"From the {name}: median {sorted(taken)[6]} ms, slowest {max(taken)} ms"
                    )
                    assert max(taken) < 2000

                # Typing, the caret and an open editor survive an incoming edit.
                reader.tap(".row:nth-child(3) button + button")
                reader.fill("#task", "Half typed")
                reader.evaluate("el('task').setSelectionRange(4,4)")
                mac.evaluate(
                    "state.pet='owl';state.tasks[3]='From Mac';save();rows();tick()"
                )
                until(
                    reader,
                    "state.pet==='owl' && el('rows').textContent.includes('From Mac')",
                )
                assert reader.evaluate(
                    "document.activeElement===el('task') && el('task').value==='Half typed' && el('task').selectionStart===4"
                )
                reader.keyboard.type("!")
                reader.evaluate(
                    "el('edit').querySelector('[type=submit],button:not([type])').click()"
                )
                until(mac, "state.tasks[2]==='Half! typed'")
                assert mac.evaluate("!state.drafts || !state.drafts.task2")

                # An open panel redraws in place, and its form keeps its text.
                reader.evaluate("schedule()")
                reader.fill("#title", "Unfinished event")
                mac.evaluate(
                    """state.events.push({id:newEventID(),time:day()+'T23:30',title:'Exam'});save();tick()"""
                )
                expect(reader.locator("#events")).to_contain_text("Exam")
                assert reader.evaluate(
                    "document.activeElement===el('title') && el('title').value==='Unfinished event' && el('schedule').style.display==='block'"
                )
                reader.locator("#events button").tap()
                expect(reader.locator("#events button")).to_have_text("Tap again")
                reader.locator("#events button").tap()
                until(mac, "state.events.length===0")

                # A reflection written on both devices keeps both texts.
                reader.evaluate("plan()")
                reader.fill("#notes", "Reader note")
                mac.evaluate("state.journal[day()]='Mac note';save()")
                until(reader, "state.journal[day()]==='Mac note'")
                assert reader.input_value("#notes") == "Reader note"
                reader.evaluate("el('journal').requestSubmit()")
                until(
                    mac,
                    "state.journal[day()].includes('Mac note') && state.journal[day()].includes('Reader note')",
                )

                # Two notes too long to join: the older one is cut short, and its
                # whole text goes along to be kept.
                assert mac.evaluate("""()=>{
                  const a='a'.repeat(900), b='b'.repeat(900), d=day();
                  const old={journal:{},events:[],extra:[],day:d}, now={journal:{[d]:a},events:[],extra:[],day:d};
                  const [op]=rebaseEdits([{kind:'SaveNote',name:d,value:b}],old,now);
                  const face={value:'c'.repeat(1490)}; joinNote(face,'x'.repeat(6)+'\\ud83d\\ude00'.repeat(9));
                  return bothNotes(a,b)===null && bothNotes('x','y')==='x\\n\\ny' &&
                    op.cut===a && op.value.length===1500 && op.value.endsWith('a\\u2026\\n\\n'+b) &&
                    face.value.startsWith('x'.repeat(6)+'\\u2026')}""")

                # Two edits at the same moment: neither page asks a question.
                for n in range(8):
                    mac.evaluate(f"state.tasks[0]='M{n}';save();rows()")
                    reader.evaluate(
                        f"state.extra.push(['My revision','R{n}','a']);save();tick()"
                    )
                same = """x=>state.extra.length===8 && state.tasks[0]==='M7'"""
                for page in (mac, reader):
                    until(page, same)
                    expect(page.locator("#connect")).to_have_text("Saved here")
                    assert page.locator("#editConflict").count() == 0

                # The timer starts here and pauses there.
                mac.evaluate("reset(25);toggle()")
                until(reader, "el('start').textContent==='Pause'")
                # Each page rounds its clock to a second, so allow two.
                reader.wait_for_timeout(2500)
                reader.evaluate("toggle()")
                until(mac, "!state.end && state.left<1500")

                # A stale edit that cannot fit still asks. Nothing else does.
                assert mac.evaluate("""()=>{
                  const op={kind:'SetPriority',day:'2020-01-01',index:0,value:'Old'};
                  return rebaseEdits([op],state,state)===null &&
                    rebaseEdits([{kind:'SampleClock',value:1}],state,state).length===0}""")
                before = reader.evaluate("JSON.stringify(state.tasks)")
            # The Mac is gone. The reader keeps working and catches up later.
            expect(badge).to_have_text("Mac away", timeout=30000)
            assert reader.evaluate("JSON.stringify(state.tasks)") == before
            reader.evaluate("state.theme='press';save();tick()")
            # Both write a long note for the same day while they are apart.
            far = "2020-02-02"
            reader.evaluate(f"state.journal['{far}']='R'.repeat(1400);save()")
            expect(reader.locator("#connect")).to_have_text("Saved here")
            # Write without sync, or the Mac can catch up first and see no clash.
            with desk(mac_app, root / "mac desk") as (_, mac_url):
                mac = open_page(browser, mac_url, 1040, 720, errors)
                mac.evaluate(f"state.journal['{far}']='M'.repeat(1400);save()")
                expect(mac.locator("#connect")).to_have_text("Saved here")
            with desk(mac_app, root / "mac desk", *mac_args) as (_, mac_url):
                started = time.monotonic()
                mac = open_page(browser, mac_url, 1040, 720, errors)
                until(mac, "state.theme==='press'", timeout=40000)
                print(f"Caught up {time.monotonic() - started:.1f} s after reopening")
                strip = """()=>{const s=JSON.parse(JSON.stringify(state));
                  ['drafts','lastTrustedMs','clockHold'].forEach(k=>delete s[k]);
                  return s}"""
                reader.wait_for_timeout(500)
                a, b = mac.evaluate(strip), reader.evaluate(strip)
                assert json.dumps(a, sort_keys=True) == json.dumps(b, sort_keys=True)

                # Both say so in words, show the text, and put it away for good.
                for name, page in (("mac", mac), ("reader", reader)):
                    banner = page.locator("body > [role=status]")
                    expect(banner).to_contain_text(
                        "Some text did not fit", timeout=30000
                    )
                    if folder := os.environ.get("SYNC_SHOTS"):
                        page.screenshot(path=f"{folder}/left-{name}.png")
                    page.get_by_role("button", name="See it").click()
                    shown = page.locator("#editConflict")
                    expect(shown).to_contain_text(far)
                    text = shown.inner_text()
                    whole = page.evaluate(f"state.journal['{far}']") + text
                    assert "R" * 1400 in whole and "M" * 1400 in whole
                    if folder:
                        page.screenshot(path=f"{folder}/kept-{name}.png")
                    page.get_by_role("button", name="Keep for later").click()
                    expect(banner).to_be_hidden()
                    page.locator("#peerSync").click()
                    page.get_by_role("button", name="See text that did not fit").click()
                    page.get_by_role("button", name="Do not show again").click()
                    expect(page.locator("#peerLeft")).to_be_hidden()
                    page.get_by_role("button", name="Back to desk").click()
                    assert page.locator("#editConflict").count() == 0
                    page.wait_for_timeout(300)
                for folder in (reader_folder, root / "mac desk"):
                    assert len(list(folder.glob("read-*.json"))) == 1
                    assert not list(folder.glob("kept-*.json"))

                # The second page becomes ready after the first welcome was shown.
                reader.evaluate("welcomeDue=true;tick()")
                welcome = reader.get_by_role("dialog", name="Welcome back")
                expect(welcome).to_be_visible()
                until(mac, "state.restartDay===day()")
                mac.evaluate("welcomeDue=true;tick()")
                expect(mac.get_by_role("dialog", name="Welcome back")).to_have_count(0)
                welcome.get_by_role("button", name="Skip").tap()

                # A listener that hangs, as after sleep, is replaced by itself.
                held = []

                def hold_one(route):
                    held.append(route) if not held else route.continue_()

                reader.route("**/v2/changes", hold_one)
                mac.evaluate("state.pet='cat';save();tick()")
                until(reader, "state.pet==='cat'")
                mac.evaluate("state.pet='rabbit';save();tick()")
                reader.wait_for_timeout(1000)
                assert reader.evaluate("state.pet==='cat'")
                until(reader, "state.pet==='rabbit'", timeout=40000)

                # A pairing that ends soon is announced once.
                reader.route(
                    "**/v2/kept",
                    lambda route: route.fulfill(json={"kept": [], "pairDays": 12}),
                )
                mac.evaluate("state.pet='owl';save();tick()")
                banner = reader.locator("body > [role=status]")
                expect(banner).to_contain_text("ends in 12 days. Pair them again")
                reader.get_by_role("button", name="Close").tap()
                mac.evaluate("state.pet='cat';save();tick()")
                until(reader, "state.pet==='cat'")
                reader.wait_for_timeout(500)
                expect(banner).to_be_hidden()
        drafts(browser, root, (mac_app, mac_args), (reader_app, reader_args), errors)
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_sync()
    print("Two paired desks shared edits, kept typing and caught up after a break")
