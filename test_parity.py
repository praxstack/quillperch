"""Check that the Mac Kindle layout shows the page that the reader shows.

Set PARITY_SHOT to a file path to save a side-by-side picture.
"""

import base64
import itertools
import os
import re
import shutil
import subprocess
import sys
import tempfile
from contextlib import contextmanager
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_sync import OLD_DATES

ROTATIONS = ["portrait", "left", "right"]
TURNS = {"portrait": 0, "left": 1, "right": -1}
FACES = ["digital", "analogue", "both"]
THEMES = [
    "quiet",
    "press",
    "clean",
    "pixel",
    "auto",
    "shelf",
    "type",
    "blueprint",
    "botanical",
    "month",
]
VIEWS = ["desk", "simple", "clock", "analogue", "wallpaper", "photo", "now"]
PANELS = ["watches", "themes", "review", "plan", "week", "schedule", "links"]
LIBRARIES = {"wallpapers": "wallpapers()", "quotes": "quoteLibrary('focus')"}
FLAT = {"width": 600, "height": 800}
TURNED = {"width": 800, "height": 600}
# The one sentence that differs on purpose: each names its own menu.
EMPTY = {
    "reader": "To see iCloud and Google events here, open Quillperch on your Mac and choose Calendars…",
    "mac": "To see iCloud and Google events here, open the Quillperch menu and choose Calendars…",
}
# The reader's engine has none of these. This list is separate from the rewrite
# in compat.js on purpose, so a broken rewrite shows up as a difference.
MODERN = r"display:\s*(flex|grid|contents)\b;?|position:\s*sticky;?"
# Rotated text is rasterised along the other axis, so its edges differ a little.
STRICT, SOFT = 0.0, 0.03

# Every rendered element in page order, in the reader's own coordinates.
SCENE = """()=>{
  const out=[];
  for(const e of document.querySelectorAll('#frame,#frame *')){
    if(e.id==='keyboardBack')continue;
    const r=e.getBoundingClientRect();
    if(!r.width&&!r.height)continue;
    const text=[...e.childNodes].filter(n=>n.nodeType===3)
      .map(n=>n.data.trim()).filter(Boolean).join('|');
    const css=getComputedStyle(e);
    out.push([e.tagName+'#'+e.id+'.'+(e.getAttribute('class')||''),text,css.fontFamily,
      css.fontSize,css.fontWeight,css.color,r.left,r.top,r.right,r.bottom]);
  }
  return out;
}"""

DESK = """()=>{
  Object.assign(state,{theme:'pixel',pet:'owl',face:'both',format:'12',quote:'focus',
    solar:[515,-1],rotation:'portrait',tasks:['Read chapter four','Finish problem set',
    'Sketch the next idea and note what is still missing','']});
  state.done=[true,false,false,false];
  state.journal[offset(-1)]='A synthetic note.';
  state.events=[{id:newEventID(),time:offset(1)+'T18:00',title:'Synthetic seminar'}];
  save();rows();update();tick();
}"""


# Full-screen views measure the window again after a resize event.
SETTLED = "()=>new Promise(d=>requestAnimationFrame(()=>requestAnimationFrame(d)))"


@contextmanager
def server(binary, store, create=False):
    args = [binary, "-supervised", "-isolated-port", "-store", store]
    with subprocess.Popen(
        args + ["-create"] * create,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        text=True,
    ) as proc:
        try:
            yield proc.stdout.readline().strip()
        finally:
            proc.stdin.close()
            assert proc.wait(timeout=10) == 0


def without_modern(route):
    """Serve a sheet to the reader as its 2011 engine understands it."""
    answer = route.fetch()
    route.fulfill(response=answer, body=re.sub(MODERN, "", answer.text()))


def opened(browser, url, script, errors, old=False):
    page = browser.new_page(viewport=FLAT)
    if old:
        page.route("**/*.css", without_modern)
        page.add_init_script(OLD_DATES)
    page.set_default_timeout(30000)
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.add_init_script(script)
    page.goto(url)
    expect(page.locator("#connect")).to_have_text("Saved here")
    # Hold both desks at one minute so a slow run compares the same picture.
    page.evaluate(
        "()=>{const at=day()+'T15:07:00Z';window.now=()=>new Date(at);tick()}"
    )
    return page


def shot(page):
    page.mouse.move(0, 0)
    data = base64.b64encode(page.screenshot(animations="disabled")).decode()
    return "data:image/png;base64," + data


# Draw the reader picture, turned as a person turns the reader, and the Mac one.
# Return the share of pixels that clearly differ, or a labelled comparison.
COMPARE = """async ([a,b,turn,keep])=>{
  const load=async u=>{const i=new Image();i.src=u;await i.decode();return i};
  const [x,y]=[await load(a),await load(b)];
  const w=turn?x.height:x.width,h=turn?x.width:x.height;
  if(w!==y.width||h!==y.height)return 1;
  const draw=(i,q)=>{
    const c=document.createElement('canvas');c.width=w;c.height=h;
    const g=c.getContext('2d',{willReadFrequently:true});
    g.translate(w/2,h/2);g.rotate(q*Math.PI/2);g.drawImage(i,-i.width/2,-i.height/2);
    return c;
  };
  const m=draw(x,turn),n=draw(y,0);
  if(keep){
    const c=document.createElement('canvas');c.width=w*2+60;c.height=h+60;
    const g=c.getContext('2d');g.fillStyle='#bbb';g.fillRect(0,0,c.width,c.height);
    g.fillStyle='black';g.font='20px sans-serif';
    g.fillText('Kindle page, upright',20,28);g.fillText('Mac, Kindle layout',w+40,28);
    g.drawImage(m,20,40);g.drawImage(n,w+40,40);
    return c.toDataURL();
  }
  const p=m.getContext('2d').getImageData(0,0,w,h).data;
  const q=n.getContext('2d').getImageData(0,0,w,h).data;
  let count=0;
  for(let i=0;i<p.length;i+=4)if(Math.abs(p[i]-q[i])>96)count++;
  return count/(w*h);
}"""


def upright(scene, rotation):
    """Undo the quarter turn that the reader applies to its frame."""
    if rotation == "portrait":
        return scene
    rows = []
    for *name, left, top, right, bottom in scene:
        box = (
            [800 - bottom, left, 800 - top, right]
            if rotation == "left"
            else [top, 600 - right, bottom, 600 - left]
        )
        rows.append([*name, *box])
    return rows


def same_scene(reader, mac, where):
    assert len(reader) > 10, where
    for r, m in itertools.zip_longest(reader, mac):
        assert r and m and r[:6] == m[:6], (where, r, m)
    for r, m in zip(reader, mac):
        gap = max(abs(a - b) for a, b in zip(r[6:], m[6:]))
        assert gap <= 1, (where, r, m)


class Pair:
    def __init__(self, reader, mac, easel):
        self.easel = easel
        self.reader, self.mac, self.worst, self.checks = reader, mac, 0, 0

    def both(self, script, value=None):
        for page in (self.reader, self.mac):
            page.evaluate(script, value)

    def different(self, turn=0, keep=False):
        shots = [shot(self.reader), shot(self.mac)]
        return self.easel.evaluate(COMPARE, [*shots, turn, keep])

    def compare(self, rotation, where):
        turned = rotation != "portrait"
        self.mac.set_viewport_size(TURNED if turned else FLAT)
        self.mac.evaluate(SETTLED)
        same_scene(
            upright(self.reader.evaluate(SCENE), rotation),
            self.mac.evaluate(SCENE),
            where,
        )
        gap = self.different(TURNS[rotation])
        self.worst = max(self.worst, gap)
        self.checks += 1
        assert gap <= (SOFT if turned else STRICT), (where, gap)


def wide_and_back(mac):
    """Wide layout rearranges the page. Returning must leave no trace."""
    frame = "document.getElementById('frame').innerHTML"
    mac.evaluate("()=>{state.rotation='portrait';state.view='desk';tick();rows()}")
    mac.click(".row:nth-child(4) button + button")
    mac.fill("#task", "Half a thought")
    before = mac.evaluate(frame)
    for _ in range(2):
        assert mac.evaluate("deskLook.layout('wide')")
        assert mac.locator("#hero canvas").count() == 1
        assert mac.evaluate("document.activeElement.id") == "task"
        expect(mac.locator("#task")).to_have_value("Half a thought")
        assert mac.evaluate("getComputedStyle(el('home')).display") == "flex"
        assert mac.evaluate("deskLook.layout('kindle')")
        assert mac.evaluate("document.activeElement.id") == "task"
        after = mac.evaluate(frame)
        assert after == before, next(
            (before[i - 80 : i + 80], after[i - 80 : i + 80])
            for i in range(len(before))
            if before[i : i + 1] != after[i : i + 1]
        )
    mac.click("#edit button[type=button]")
    # Panels opened in one layout continue in the other.
    for button in ["faces", "theme", "minutes", "agenda", "due", "planning"]:
        mac.click("#" + button)
        mac.evaluate("deskLook.layout('wide')")
        expect(mac.locator("#panel")).to_be_visible()
        mac.evaluate("deskLook.layout('kindle')")
        expect(mac.locator("#panel")).to_be_visible()
        assert mac.locator(".pv, .mini, #petChoice svg, .track, .when").count() == 0
        mac.click("#panel > button")


def test_parity():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        tmp, errors = Path(tmp), []
        for name, extra in [("reader", []), ("mac", ["--desktop"])]:
            subprocess.run(
                [sys.executable, "kindle/offline/build.py", tmp / name, *extra],
                check=True,
            )
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        with server(tmp / "reader", tmp / "first", create=True) as url:
            page = opened(browser, url, "", errors)
            page.evaluate(DESK)
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.close()
        shutil.copytree(tmp / "first", tmp / "second")
        # The reader's engine is old. This switch turns on the same code path.
        with (
            server(tmp / "reader", tmp / "first") as first,
            server(tmp / "mac", tmp / "second") as second,
        ):
            reader = opened(
                browser, first, "window.deskLegacy = true", errors, old=True
            )
            mac = opened(browser, second, "", errors)
            # Prove that the reader page has no flex or grid box left to lean on.
            assert reader.evaluate("""()=>[...document.styleSheets].every(s=>
              [...s.cssRules].every(r=>!/display: *(flex|grid|contents)/.test(r.cssText)))""")
            assert reader.evaluate("state.tasks") == mac.evaluate("state.tasks")
            assert mac.evaluate("document.body.dataset.layout") == "kindle"
            # Each desk names the other device. Give both one word, so that all
            # else, the button included, is still compared to the pixel.
            expect(reader.locator("#peerSync")).to_have_text("Mac sync: off")
            expect(mac.locator("#peerSync")).to_have_text("Kindle sync: off")
            # The page writes this label again at every sync check, so the shared
            # word has to survive later writes on a slow run.
            mac.evaluate("""()=>{
              const words=Object.getOwnPropertyDescriptor(Node.prototype,'textContent');
              Object.defineProperty(el('peerSync'),'textContent',{
                get(){return words.get.call(this)},
                set(v){words.set.call(this,v.replace('Kindle sync','Mac sync'))}});
              el('peerSync').textContent='Kindle sync: off';
            }""")
            expect(mac.locator("#peerSync")).to_have_text("Mac sync: off")
            pair = Pair(reader, mac, browser.new_page())
            # Study totals come only from finished timers, so show some unsaved ones.
            pair.both(
                "()=>{state.history[day()]=75;state.history[offset(-1)]=50;tick()}"
            )
            pair.compare("portrait", "opening")
            if path := os.environ.get("PARITY_SHOT"):
                picture = pair.different(keep=True).split(",", 1)[1]
                Path(path).write_bytes(base64.b64decode(picture))
                pair.both("()=>{state.rotation='left';tick()}")
                mac.set_viewport_size(TURNED)
                picture = pair.different(1, keep=True).split(",", 1)[1]
                Path(path).with_stem(Path(path).stem + "-turned").write_bytes(
                    base64.b64decode(picture)
                )
            for theme, face, rotation in itertools.product(THEMES, FACES, ROTATIONS):
                pair.both(
                    "([theme,face,rotation])=>{Object.assign(state,{theme,face,rotation});tick()}",
                    [theme, face, rotation],
                )
                pair.compare(rotation, (theme, face, rotation))
            for view, rotation in itertools.product(VIEWS, ROTATIONS):
                pair.both(
                    "([view,rotation])=>{Object.assign(state,{view,rotation,theme:'pixel'});tick()}",
                    [view, rotation],
                )
                pair.compare(rotation, (view, rotation))
            pair.both("()=>{state.view='desk';tick()}")
            for name, rotation in itertools.product(PANELS, ROTATIONS):
                pair.both(
                    """([name,rotation])=>{
                    state.rotation=rotation;tick();
                    ({review,plan,week,schedule}[name]||(()=>page(name)))();
                    document.activeElement.blur();
                }""",
                    [name, rotation],
                )
                if name == "schedule":
                    for page, text in ((reader, EMPTY["reader"]), (mac, EMPTY["mac"])):
                        expect(page.locator("#agendaInfo")).to_have_text(text)
                    # Everything else on the page must still match exactly.
                    mac.evaluate("text=>put('agendaInfo',text)", EMPTY["reader"])
                pair.compare(rotation, (name, rotation))
            for name, call in LIBRARIES.items():
                if not reader.evaluate("n=>!!document.getElementById(n)", name):
                    continue
                for rotation in ROTATIONS:
                    pair.both(
                        "([r,call])=>{state.rotation=r;tick();(0,eval)(call)}",
                        [rotation, call],
                    )
                    if name == "wallpapers":
                        # Only the Mac can open a file, so only it offers that.
                        assert not reader.is_visible("#addPicture")
                        assert mac.is_visible("#addPicture")
                        pair.both("()=>{show('addPicture',false);put('paperNote','')}")
                    pair.both("()=>document.activeElement.blur()")
                    pair.compare(rotation, (name, rotation))
            pair.both("()=>{page('home');document.activeElement.blur()}")
            # With the upright option off, the preview is the reader's own picture.
            mac.set_viewport_size(FLAT)
            mac.evaluate("deskLook.upright(false)")
            mac.evaluate(SETTLED)
            for rotation in ROTATIONS:
                pair.both("r=>{state.rotation=r;tick()}", rotation)
                same_scene(reader.evaluate(SCENE), mac.evaluate(SCENE), rotation)
                assert pair.different() == 0, rotation
            mac.evaluate("deskLook.upright(true)")
            wide_and_back(mac)
            # Menu choices are ordinary desk edits, so they save and sync.
            assert mac.evaluate("deskLook.choose('view','clock')")
            assert mac.evaluate("deskLook.choose('rotation','left')")
            expect(mac.locator("#connect")).to_have_text("Saved here")
            assert not mac.evaluate("'layout' in state || 'upright' in state")
            mac.reload()
            expect(mac.locator("#connect")).to_have_text("Saved here")
            assert mac.evaluate("[state.view,state.rotation]") == ["clock", "left"]
            assert mac.evaluate("deskLook.choose('view','desk')")
            expect(mac.locator("#connect")).to_have_text("Saved here")
        assert not errors, errors
        browser.close()
        return pair


if __name__ == "__main__":
    result = test_parity()
    print(
        f"{result.checks} reader and Mac pictures match. "
        f"Largest pixel difference {result.worst:.2%}"
    )
