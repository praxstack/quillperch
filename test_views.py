"""Check views, wallpapers and quotes on the hosted page and in the desk apps.

WebKit runs too when Playwright has it. The old-engine pass serves the compat
script with flex, grid and sticky rules removed, so only the fallbacks remain.
"""

import base64
import itertools
import json
import re
import struct
import subprocess
import sys
import tempfile
import threading
import zlib
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright

import desk
import pairing

ROOT = Path(__file__).parent
WEB = ROOT / "kindle/offline/web"
VIEWS = ["simple", "clock", "analogue", "wallpaper", "photo"]
SIZES = [(600, 800), (600, 680), (600, 525), (1040, 720)]
MODERN = r"display:\s*(flex|grid|contents)\b;?|position:\s*sticky;?"


class OldDesk(desk.Desk):
    """The page as the reader's 2011 engine sees it."""

    def do_GET(self):
        if self.path == "/desk.css":
            sheets = [ROOT / "desk.css"]
            sheets += [WEB / f"{n}.css" for n in ("guard", "recovery", "compat")]
            css = "".join(sheet.read_text() for sheet in sheets)
            return self.reply(200, re.sub(MODERN, "", css).encode(), "text/css")
        if self.path == "/":
            first = '<script src="/quotes.js">'
            html = (ROOT / "index.html").read_text()
            assert html.count(first) == 1
            html = html.replace("<!--desk-epoch-->", "1798728120")
            html = html.replace("<!--desk-clock-->", "0").replace(
                first,
                "<script>window.deskLegacy=true</script><script>"
                + (WEB / "compat.js").read_text()
                + "</script>"
                + first,
            )
            return self.reply(200, html.encode(), "text/html")
        return super().do_GET()


def library(page):
    # The command line tool is built from this list. The page must know every ID.
    script = [sys.executable, "-B", ROOT / "kindle/pixel/library.py"]
    tool = json.loads(subprocess.run(script, capture_output=True, check=True).stdout)
    assert tool["quotes"] == page.evaluate(
        "Object.keys(prompts).flatMap(s=>quoteList(s).map(q=>Object.assign(q,{set:s})))"
    )
    assert tool["wallpapers"] == page.evaluate("paperList()")
    assert page.evaluate(
        """tool=>tool.quotes.every(q=>findQuote(q.id).text===q.text) &&
        tool.wallpapers.every(w=>{state.wallpaper=w.id;return currentPaper()===w.id})""",
        tool,
    )
    page.evaluate("delete state.wallpaper")
    result = page.evaluate("""()=>{
      const all=Object.keys(prompts).flatMap(quoteList);
      return {total:all.length, ids:new Set(all.map(q=>q.id)).size,
        lines:new Set(all.map(q=>q.text)).size,
        bad:all.filter(q=>!/^[a-z]{2,12}-[0-9]{1,3}$/.test(q.id)||!q.text||q.text.length>160||q.by.length>60),
        found:all.every(q=>quoteLine(findQuote(q.id))===quoteLine(q)),
        kept:[findQuote('start-1'),findQuote('focus-7'),findQuote('hard-7')].map(q=>q.text),
        credited:quoteList('voices').every(q=>q.by)}
    }""")
    assert result["total"] >= 300
    assert result["ids"] == result["lines"] == result["total"], result
    assert result["found"] and result["credited"] and not result["bad"], result
    # Saved desks name lines by ID, so the first lines never move.
    assert result["kept"] == [
        "Open the book. Read just one line.",
        "Choose one problem and stay with it.",
        "You can start again from right here.",
    ]
    assert page.evaluate(
        "['voices-44','start-15','steady-12'].map(id=>quoteLine(findQuote(id)))"
    ) == [
        # A hard space keeps the dot with the name when the line wraps.
        "Life is long enough, if you know how to use it. ·\u00a0Seneca",
        "Begin before it feels like the right time.",
        "Leave yourself an easy way back in.",
    ]


def every_line_fits(page):
    page.evaluate("Object.assign(state,{theme:'pixel',face:'both',view:'desk'});tick()")
    for height in (680, 800):
        page.set_viewport_size({"width": 600, "height": height})
        failed = page.evaluate("""()=>{
          const failed=[], ids=Object.keys(prompts).flatMap(quoteList).map(q=>q.id);
          state.myQuotes=[{id:'a'.repeat(32),text:'Word next '.repeat(16).trim(),by:'N'.repeat(60)}];
          state.quote='pick';
          for (const rotation of ['portrait','right']) for (const id of ids.concat('a'.repeat(32))) {
            Object.assign(state,{rotation,quotePick:id});tick();
            const m=el('message'), f=el('frame');
            if (!m.clientWidth || m.scrollWidth>m.clientWidth+1 || m.scrollHeight>m.clientHeight+1 ||
              f.scrollHeight>f.clientHeight+1 || document.documentElement.scrollHeight>innerHeight+1)
              failed.push(rotation+' '+id);
          }
          Object.assign(state,{rotation:'portrait',myQuotes:[],quote:'start'});tick();
          return failed;
        }""")
        assert not failed, (height, failed)


def views(page, layout=""):
    failures = []
    # The Mac app always gives its Kindle layout this page size, whatever the
    # window measures. It turns the page with the device in the upright preview.
    kindle = [(600, 800, True), (600, 800, False)]
    sizes = [(*size, None) for size in SIZES] if layout != "kindle" else kindle
    for width, height, upright in sizes:
        flat = (width, height)
        for rotation in ("portrait", "left", "right"):
            width, height = (
                flat if not upright or rotation == "portrait" else flat[::-1]
            )
            page.set_viewport_size({"width": width, "height": height})
            if upright is not None:
                page.evaluate("on=>deskLook.upright(on)", upright)
            for view in VIEWS:
                for running in (False, True):
                    case = [view, rotation, running]
                    problems = page.evaluate(
                        """([view,rotation,running])=>{
                        Object.assign(state,{rotation,format:'12',quote:'pick',quotePick:'voices-20',
                          wallpaper:'builtin:moon',left:1500,end:running?deskEpoch()+1080000:0});
                        tick(); useView(view);
                        const root=el('view'),r=root.getBoundingClientRect(),out=[];
                        if(Math.abs(r.width-innerWidth)>1||Math.abs(r.height-innerHeight)>1||Math.abs(r.x)>1||Math.abs(r.y)>1)out.push('cover');
                        if(document.documentElement.scrollHeight>innerHeight+1)out.push('scrolls');
                        const text=el('viewBox').textContent;
                        if(running!==/18 min/.test(text))out.push('timer');
                        if((view==='wallpaper'||view==='photo')!==!!el('viewArt').querySelector('svg'))out.push('art');
                        const boxes=[...root.querySelectorAll('#viewBox span,.viewQuote,.viewDial,#viewHint')].map(e=>[e,e.getBoundingClientRect()]);
                        for(const [e,b] of boxes)
                          if(b.left<-1||b.top<-1||b.right>innerWidth+1||b.bottom>innerHeight+1)out.push('outside '+(e.className||e.textContent));
                        const main=[...root.querySelectorAll('.viewTime,.viewDial')];
                        if(view!=='photo'){
                          // Portrait digits and dials must be large enough to read across a room.
                          const turned=getComputedStyle(el('frame')).webkitTransform!=='none';
                          const tall=main.map(e=>e.getBoundingClientRect()).reduce((n,b)=>n+(turned?b.width:b.height),0);
                          if(tall<Math.min(innerWidth,innerHeight)*0.17)out.push('small '+tall);
                        }
                        const hint=el('viewHint').getBoundingClientRect();
                        for(const e of view==='photo'||view==='wallpaper'?[]:main){
                          const b=e.getBoundingClientRect();
                          if(Math.min(b.right,hint.right)-Math.max(b.left,hint.left)>3&&Math.min(b.bottom,hint.bottom)-Math.max(b.top,hint.top)>3)out.push('hint');
                        }
                        return out;
                    }""",
                        case,
                    )
                    if problems:
                        failures.append((width, height, case, problems))
                # One tap opens the desk, the next can exit or go back.
                page.mouse.click(width / 2, height / 2)
                expect(page.locator("#view")).to_be_hidden()
                for button in ("#display", "#viewBack"):
                    expect(page.locator(button)).to_be_in_viewport(ratio=0.99)
                page.click("#viewBack")
                expect(page.locator("#view")).to_be_visible()
                page.keyboard.press("Enter")
                expect(page.locator("#home")).to_be_visible()
    assert not failures, (len(failures), failures[:8])
    page.set_viewport_size({"width": 600, "height": 800})
    page.evaluate(
        "Object.assign(state,{rotation:'portrait',end:0});tick();useView('desk')"
    )
    expect(page.locator("#viewBack")).to_be_hidden()


def quiet_screen(page):
    """The clock may repaint once a minute. A choice repaints at once."""
    changes = page.evaluate("""async()=>{
      const real=Date.now, base=Math.floor(real()/60000)*60000+1000, shift=clockDelta;
      clockDelta=0; let at=base; Date.now=()=>at;
      Object.assign(state,{day:day(),view:'clock',left:120,duration:25,rest:false,end:0});
      state.end=base+85000; tick(); if(el('view').hidden)openView(); 
      await Promise.resolve();
      let count=0; const seen=[], watch=new MutationObserver(()=>count++);
      watch.observe(el('view'),{childList:true,subtree:true,attributes:true,characterData:true});
      const texts=[el('viewBox').textContent];
      for(let i=1;i<=36;i++){ at=base+i*5000; count=0; tick(); await Promise.resolve(); if(count){seen.push(i*5);texts.push(el('viewBox').textContent);} }
      count=0; state.format=state.format==='12'?'24':'12'; tick(); await Promise.resolve();
      const chosen=count; watch.disconnect(); Date.now=real; clockDelta=shift;
      state.end=0;state.left=1500; useView('desk');
      return {seen,chosen,texts};
    }""")
    # The timer ends at 85 s and says so at the next minute, not in between.
    assert changes["seen"] == [60, 120, 180], changes
    assert "2 min" in changes["texts"][0] and "1 min" in changes["texts"][1], changes
    assert "Focus done" in changes["texts"][2] and changes["chosen"], changes


def short_layout(page):
    page.set_viewport_size({"width": 600, "height": 525})
    for theme in ("pixel", "quiet", "press", "clean", "auto"):
        for face in ("analogue", "both"):
            gap = page.evaluate(
                """([theme,face])=>{
              Object.assign(state,{theme,face,rotation:'portrait',quote:'start'});tick();
              return el('message').getBoundingClientRect().top-el('dial').getBoundingClientRect().bottom;
            }""",
                [theme, face],
            )
            assert gap >= 0, (theme, face, gap)
    page.evaluate("state.theme='pixel';tick()")


def writing(page):
    """The native keyboard takes the lower part of a landscape desk."""
    fields = [
        ("openPriority(0,'')", "#task", "#edit button"),
        ("plan()", "#next input:last-child", "#journal button"),
        ("review()", "#a", "#addcard button"),
        ("schedule()", "#title", "#event button"),
        ("quoteLibrary('mine')", "#quoteBy", "#quoteForm button"),
    ]
    for rotation in ("left", "right"):
        for opener, field, submit in fields:
            page.set_viewport_size({"width": 600, "height": 800})
            page.evaluate("r=>{state.rotation=r;tick()}", rotation)
            page.evaluate(opener)
            page.focus(field)
            page.set_viewport_size({"width": 600, "height": 525})
            expect(page.locator(field)).to_be_focused()
            page.keyboard.type("typed")
            assert page.input_value(field).endswith("typed")
            for selector in (field, submit, "#keyboardBack"):
                expect(page.locator(selector).first).to_be_in_viewport(ratio=0.99)
            box = page.locator(field).bounding_box()
            back = page.locator("#keyboardBack").bounding_box()
            assert box["width"] > 540, (rotation, field, box)
            assert box["y"] >= back["y"] + back["height"], (rotation, field, box)
            page.fill(field, "")
            page.click("#keyboardBack")
            page.evaluate("page('home');show('edit',false)")
    page.set_viewport_size({"width": 600, "height": 800})
    page.evaluate("state.rotation='portrait';tick()")


def welcome_keyboard(page):
    for rotation in ("left", "right"):
        page.set_viewport_size({"width": 600, "height": 800})
        page.evaluate(
            """r=>{
          page('home'); Object.assign(state,{rotation:r,view:'desk',end:0});
          delete state.restartDay; welcomeDue=true; tick();
        }""",
            rotation,
        )
        page.fill("#focusText", "  Read  ")
        page.set_viewport_size({"width": 600, "height": 525})
        for selector in (
            "#focusText",
            "#focusForm .nowStart",
            "#focusForm [type=button]",
            "#keyboardBack",
        ):
            expect(page.locator(selector)).to_be_in_viewport(ratio=0.99)
            page.click(selector, trial=True)
        assert page.locator("#focusText").bounding_box()["width"] > 540
        page.click("#keyboardBack")
        expect(page.locator("#focusText")).to_have_value("  Read  ")
        page.evaluate("plan();tick()")
        expect(page.locator("#focusSheet")).to_be_hidden()
        page.focus("#notes")
        page.click("#keyboardBack")
        page.evaluate("page('home');tick()")
        expect(page.locator("#focusText")).to_have_value("  Read  ")
        page.fill("#focusText", "")
        page.click("#focusForm [type=button]")


def wide_focus(page):
    for width, height in ((1040, 720), (860, 605), (1280, 800)):
        page.set_viewport_size({"width": width, "height": height})
        assert page.evaluate("""()=>{
          useView('desk');
          Object.assign(state,{theme:'quiet',face:'digital',rotation:'portrait',
            tasks:['','','',''],done:[],end:0,left:1500,captures:[]});
          rows(); tick();
          const height=el('focus').offsetHeight;
          state.tasks[0]='Read'; rows();
          for (const label of ['Just 5 minutes','Park it','Parked thoughts']) {
            if(label==='Park it') state.end=deskEpoch()+60000;
            if(label==='Parked thoughts') {state.end=0; state.captures=[{text:'Later'}];}
            tick();
            const action=el('focusAction');
            if(action.textContent!==label || el('frame').scrollHeight>innerHeight+1 ||
               el('frame').scrollWidth>innerWidth+1 || el('focus').offsetHeight!==height) return false;
            for(const b of [action,...el('controls').children]) {
              const r=b.getBoundingClientRect();
              if(r.width<44 || r.height<44 || !b.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2))) return false;
            }
          }
          return true;
        }"""), (width, height)


def pickers(page, hosted=True):
    page.click("#faces")
    expect(page.locator("#viewOptions button")).to_have_count(7)
    expect(page.locator("#viewOptions button")).to_have_text(
        ["Desk", "Simple", "Clock", "Analogue", "Wallpaper", "Photo", "Now"]
    )
    page.click("#viewOptions button:nth-child(2)")
    expect(page.locator("#view")).to_be_visible()
    page.click("#view")
    expect(page.locator("#viewBack")).to_be_focused()
    page.click("#faces")
    page.get_by_role("button", name="Wallpapers", exact=True).click()
    names = page.evaluate("Object.keys(artworks)")
    assert len(names) >= 10
    assert all(re.fullmatch("[a-z][a-z0-9-]{0,31}", name) for name in names)
    page.click("#paperNext")
    page.click("#paperOptions button:nth-child(2)")
    assert page.evaluate("state.wallpaper") == "builtin:" + names[7]
    if hosted:
        assert page.evaluate(
            "JSON.parse(localStorage.desk).wallpaper===state.wallpaper"
        )
    page.get_by_role("button", name="Show with clock").click()
    expect(page.locator("#viewArt svg")).to_be_visible()
    page.click("#view")
    page.click("#faces")
    page.get_by_role("button", name="Quote library").click()
    page.get_by_role("button", name="Voices").click()
    page.click("#quoteRows .quotePick >> nth=1")
    assert page.evaluate("[state.quote,state.quotePick]") == ["pick", "voices-2"]
    page.get_by_role("button", name="Mine", exact=True).click()
    page.fill("#quoteText", "  My own <b>line</b>  ")
    page.fill("#quoteBy", "Me")
    page.click("#quoteForm button")
    expect(page.locator("#quoteRows .quotePick")).to_have_text("My own <b>line</b>Me")
    own = page.evaluate("state.myQuotes[0]")
    assert re.fullmatch("[0-9a-f]{32}", own["id"]) and own["by"] == "Me"
    page.click("#quoteRows .quotePick")
    page.click("#panel > button")
    expect(page.locator("#message")).to_have_text("My own <b>line</b> · Me")
    page.click("#faces")
    page.click("#quoteOptions button:nth-child(7)")
    expect(page.locator("#sample")).to_have_text("My own <b>line</b> · Me")
    if hosted:
        assert not page.is_visible("#addPicture")
        page.reload(wait_until="networkidle")
        expect(page.locator("#view")).to_be_visible()
        assert page.evaluate("[state.view,state.quote,state.myQuotes.length]") == [
            "wallpaper",
            "mine",
            1,
        ]
        # A picture that only another device holds falls back to a drawing.
        page.evaluate("state.wallpaper='f'.repeat(64);tick()")
        expect(page.locator("#viewArt svg")).to_be_visible()
        page.click("#view")
        page.click("#faces")
    page.get_by_role("button", name="Quote library").click()
    page.get_by_role("button", name="Mine", exact=True).click()
    # A line added on the other device appears while the library is open.
    page.evaluate("""()=>{
      const other={id:'b'.repeat(32),text:'From the Mac',by:''};
      state.myQuotes=state.myQuotes.concat([other]);tick();
    }""")
    expect(page.locator("#quoteRows .quotePick")).to_have_count(2)
    page.dblclick(".quoteDrop >> nth=1")
    page.dblclick(".quoteDrop")
    assert page.evaluate("state.myQuotes") == []
    page.click("#panel > button")
    page.evaluate("useView('desk')")


def pixels(data):
    """Decode a 4 bit grayscale PNG with every checksum verified."""
    assert data[:8] == b"\x89PNG\r\n\x1a\n"
    at, chunks = 8, {}
    while at < len(data):
        size = struct.unpack(">I", data[at : at + 4])[0]
        name, body = data[at + 4 : at + 8], data[at + 8 : at + 8 + size]
        assert (
            zlib.crc32(name + body)
            == struct.unpack(">I", data[at + 8 + size : at + 12 + size])[0]
        )
        chunks[name] = body
        at += 12 + size
    width, height, depth, color = struct.unpack(">IIBB", chunks[b"IHDR"][:10])
    assert (depth, color) == (4, 0)
    raw, stride = zlib.decompress(chunks[b"IDAT"]), width // 2 + 1
    assert len(raw) == stride * height
    return (
        width,
        height,
        lambda x, y: raw[y * stride + 1 + x // 2] >> (0 if x % 2 else 4) & 15,
    )


def picture(page, folder):
    """Add a real file through the picker and read it back from the server."""
    page.evaluate("""()=>{
      const c=document.createElement('canvas');c.width=900;c.height=300;
      const x=c.getContext('2d');x.fillStyle='#fff';x.fillRect(0,0,900,300);
      x.fillStyle='#000';x.fillRect(450,0,450,300);window.sample=c.toDataURL('image/png');
    }""")
    source = Path(folder) / "Two halves.png"
    source.write_bytes(
        __import__("base64").b64decode(page.evaluate("sample.split(',')[1]"))
    )
    page.click("#faces")
    page.get_by_role("button", name="Wallpapers", exact=True).click()
    with page.expect_file_chooser() as chooser:
        page.click("#addPicture")
    chooser.value.set_files(source)
    expect(page.locator("#paperNote")).to_have_text("Picture added.")
    expect(page.locator("#connect")).to_have_text("Saved here")
    row = page.evaluate("state.wallpapers[0]")
    assert row["name"] == "Two halves" and page.evaluate("state.wallpaper") == row["id"]
    data = bytes(
        page.evaluate(
            "async id=>[...new Uint8Array(await (await fetch('/v2/asset/'+id)).arrayBuffer())]",
            row["id"],
        )
    )
    width, height, at = pixels(data)
    assert (width, height) == (800, 600) and len(data) < 512 << 10
    assert at(20, 300) == 15 and at(780, 300) == 0
    page.get_by_role("button", name="Show picture only").click()
    expect(page.locator("#view")).to_be_visible()
    assert row["id"] in page.evaluate("el('viewArt').style.backgroundImage")
    page.reload()
    expect(page.locator("#view")).to_be_visible()
    page.click("#view")
    page.click("#faces")
    page.get_by_role("button", name="Wallpapers", exact=True).click()
    broken = Path(folder) / "broken.png"
    broken.write_text("not a picture")
    with page.expect_file_chooser() as chooser:
        page.click("#addPicture")
    chooser.value.set_files(broken)
    expect(page.locator("#paperNote")).to_contain_text("could not be read")
    # A browser draws the top of a file that was cut short. Do not keep that.
    photo = __import__("base64").b64decode(
        page.evaluate("""()=>{const c=document.createElement('canvas');c.width=c.height=300;
          c.getContext('2d').fillRect(9,9,99,250);return c.toDataURL('image/jpeg').split(',')[1]}""")
    )
    for name, whole in ("cut.png", source.read_bytes()), ("cut.jpg", photo):
        cut = Path(folder) / name
        cut.write_bytes(whole[: len(whole) * 2 // 3])
        with page.expect_file_chooser() as chooser:
            page.click("#addPicture")
        chooser.value.set_files(cut)
        expect(page.locator("#paperNote")).to_contain_text("incomplete")
        assert page.evaluate("b=>cutShort(new Uint8Array(b))===false", list(whole)), (
            name
        )
    assert page.evaluate("state.wallpapers.length") == 1
    page.click("#removePicture")
    assert page.evaluate("state.wallpapers.length") == 1
    page.click("#removePicture")
    assert page.evaluate("state.wallpapers.length") == 0
    page.click("#panel > button")
    page.evaluate("useView('desk')")
    expect(page.locator("#connect")).to_have_text("Saved here")


# Freeze the desk at one moment. The ordinary tick must not hide a missed repaint.
FREEZE = """at=>{
  for(let i=1;i<9999;i++)clearInterval(i);
  window.moment=Date.parse(at+'Z');now=()=>new Date(moment);
  state.day=day();rows();tick();
}"""
SHOW = """([view,change])=>{
  Object.assign(state,{theme:'pixel',face:'both',rotation:'portrait',format:'12',quote:'pick',
    quotePick:'voices-20',wallpaper:'builtin:moon',end:0,left:1500},change);
  finished=false;page('home');tick();useView(view);
}"""


def exact(page):
    """Every hand, digit and word at known moments."""
    line = page.evaluate("quoteLine(findQuote('voices-20'))")
    cases = [
        (
            "2026-12-22T20:19:40",
            "8:19",
            "PM",
            "20:19",
            "Tuesday",
            "22 December",
            249.5,
            114,
        ),
        (
            "2027-01-03T09:05:00",
            "9:05",
            "AM",
            "09:05",
            "Sunday",
            "3 January",
            272.5,
            30,
        ),
        (
            "2027-02-27T00:30:00",
            "12:30",
            "AM",
            "00:30",
            "Saturday",
            "27 February",
            15,
            180,
        ),
        ("2027-06-04T12:00:00", "12:00", "PM", "12:00", "Friday", "4 June", 0, 0),
    ]
    for at, short, half, long, weekday, date, hour, minute in cases:
        page.evaluate(FREEZE, at)
        for size in ((600, 800), (1040, 720)):
            page.set_viewport_size(dict(zip(("width", "height"), size, strict=True)))
            for form in ("12", "24"):
                time, day = (
                    (short, half) if form == "12" else (long, ""),
                    weekday[:3] + " " + date,
                )

                def texts(view, form=form):
                    page.evaluate(SHOW, [view, {"format": form}])
                    return page.evaluate(
                        """[...document.querySelectorAll('#viewBox .viewTime,#viewBox .viewDay,#viewBox .viewDate,#viewBox .viewQuote')].map(e=>e.textContent)"""
                    )

                whole = [time[0] + time[1]]
                rows = time[0].split(":") + [(time[1] and time[1] + " · ") + day]
                assert texts("clock") == (
                    whole + [day] if size[0] > size[1] else rows
                ) + [line], (at, size, form)
                assert texts("simple") == whole + [weekday, date], (at, form)
                assert texts("wallpaper") == whole + [weekday + " " + date], (at, form)
                assert texts("photo") == []
                assert texts("analogue") == [weekday, date, line], at
                hands = page.evaluate(
                    "[...document.querySelectorAll('.viewDial path[transform]')].map(p=>[p.getAttribute('transform'),p.getAttribute('d'),+p.getAttribute('stroke-width')])"
                )
                assert [h[0] for h in hands] == [
                    f"rotate({hour:g} 200 200)",
                    f"rotate({minute} 200 200)",
                ], (at, hands)
                # Both start upright. The first is the short, thick hour hand.
                assert [h[1:] for h in hands] == [
                    ["M200 222V108", 17],
                    ["M200 232V46", 10],
                ]
                label = page.get_attribute("#view", "aria-label")
                said = " ".join(filter(None, time))
                assert label == f"Analogue, {said}, {weekday} {date}. Open the desk"
    # The size follows the window at once, and Escape opens the desk.
    page.set_viewport_size({"width": 600, "height": 800})
    page.evaluate(SHOW, ["wallpaper", {}])
    page.set_viewport_size({"width": 600, "height": 680})
    expect(page.locator("#viewArt svg")).to_have_attribute(
        "height", "680", timeout=1500
    )
    page.keyboard.press("Escape")
    expect(page.locator("#view")).to_be_hidden()
    # The hint goes at the next minute.
    page.evaluate(SHOW, ["clock", {}])
    expect(page.locator("#viewHint")).to_be_visible()
    page.evaluate("moment+=60000;tick()")
    expect(page.locator("#viewHint")).to_be_hidden()
    # A picture alone has nothing to redraw while no timer runs.
    changed = page.evaluate(
        """async ([show])=>{
          eval('('+show+')')(['photo',{}]);moment+=60000;tick();
          let count=0;const watch=new MutationObserver(()=>count++);
          watch.observe(el('view'),{childList:true,subtree:true,attributes:true,characterData:true});
          for(let i=0;i<10;i++){moment+=60000;tick();await Promise.resolve();}
          const idle=count;state.end=deskEpoch()+600000;state.left=600;tick();await Promise.resolve();
          watch.disconnect();const text=el('viewBox').textContent;state.end=0;state.left=1500;
          return [idle,count>0,text];
        }""",
        [SHOW],
    )
    assert changed == [0, True, "10 min · Focus"], changed


def open_work(page):
    """A view chosen on the other device never covers work in progress."""
    page.evaluate(SHOW, ["desk", {}])
    work = [
        ("openPriority(0,'half typed')", "#task", "show('edit',false)"),
        ("plan()", "#notes", "page('home')"),
        ("quoteLibrary('mine')", "#quoteText", "page('home')"),
    ]
    for start, field, stop in work:
        page.evaluate("state.view=knownView='desk'")
        page.evaluate(start)
        page.focus(field)
        page.evaluate("state.view='clock';tick()")
        expect(page.locator("#view")).to_be_hidden()
        expect(page.locator(field)).to_be_focused()
        page.evaluate(stop + ";tick()")
        expect(page.locator("#view")).to_be_visible()
        page.evaluate("closeView()")
    page.evaluate("useView('desk')")


def ink(page):
    """Digits stay clear of the text below them, and drawings fill their box."""
    failures = []
    for width, height in SIZES:
        page.set_viewport_size({"width": width, "height": height})
        for theme in ("quiet", "press", "clean", "pixel", "auto"):
            for view in ("simple", "clock", "wallpaper", "analogue"):
                for at in ("2026-12-22T20:19", "2026-12-22T09:57", "2026-12-22T13:34"):
                    page.evaluate("at=>{moment=Date.parse(at+'Z')}", at)
                    page.evaluate(SHOW, [view, {"theme": theme}])
                    failures += page.evaluate(
                        """tag=>{
                      const out=[],pen=document.createElement('canvas').getContext('2d'),view=el('view').getBoundingClientRect();
                      const spans=[...document.querySelectorAll('#viewBox .viewTime span,#viewBox .viewDay span,#viewBox .viewDate span')].map(e=>{
                        const c=getComputedStyle(e),s=document.createElement('i');
                        pen.font=c.fontStyle+' '+c.fontWeight+' '+c.fontSize+' '+c.fontFamily;
                        const m=pen.measureText(e.firstChild.textContent);
                        s.style.cssText='display:inline-block;width:0;height:0';e.insertBefore(s,e.firstChild);
                        const base=s.getBoundingClientRect().bottom;e.removeChild(s);
                        const b=e.getBoundingClientRect();
                        return [b.left,b.right,base-m.actualBoundingBoxAscent,base+m.actualBoundingBoxDescent,e.textContent];
                      });
                      spans.forEach((a,i)=>spans.slice(i+1).forEach(b=>{
                        if(Math.min(a[1],b[1])-Math.max(a[0],b[0])>2&&Math.min(a[3],b[3])-Math.max(a[2],b[2])>1)out.push(tag+' '+a[4]+' x '+b[4]);
                      }));
                      const svg=document.querySelector('#viewArt svg,.viewDial svg');
                      if(svg){const s=svg.getBoundingClientRect(),b=svg.parentNode.getBoundingClientRect();
                        if(Math.abs(s.width-b.width)>1||Math.abs(s.height-b.height)>1)out.push(tag+' drawing '+s.width);}
                      return out;
                    }""",
                        f"{width}x{height} {theme} {view}",
                    )
    assert not failures, (len(failures), failures[:8])


def subjects(page):
    """In portrait the time stays off the cat, the umbrella and the lighthouse."""
    for height in (800, 680):
        page.set_viewport_size({"width": 600, "height": height})
        for name, low in ("cat", 0.7), ("rain", 0.755), ("lighthouse", 0.735):
            for minutes in (0, 18):
                change = {"wallpaper": "builtin:" + name}
                page.evaluate(SHOW, ["wallpaper", change])
                page.evaluate("m=>{state.end=m&&deskEpoch()+m*60000;tick()}", minutes)
                box = page.locator(".viewPlaque").bounding_box()
                assert box["y"] >= low * height, (name, height, box)
                assert box["y"] + box["height"] <= height, (name, height, box)
                text = page.locator(".viewPlaque").text_content()
                assert ("18 min" in text) == bool(minutes) and "Tuesday" in text, text
    page.evaluate("state.end=0")


def beside(page):
    """In landscape the time stays left of the umbrella and the cat."""
    page.set_viewport_size({"width": 600, "height": 800})
    page.evaluate(
        "()=>new Promise(d=>requestAnimationFrame(()=>requestAnimationFrame(d)))"
    )
    for form in ("12", "24"):
        for name in ("cat", "rain"):
            change = {"wallpaper": "builtin:" + name, "rotation": "right"}
            page.evaluate(SHOW, ["wallpaper", {**change, "format": form}])
            gap = page.evaluate(
                """name=>{
              const root=el('viewArt'),view=el('view').getBoundingClientRect();
              // The page is turned, so its left to right runs down the window.
              const turned=getComputedStyle(el('frame')).webkitTransform!=='none';
              const left=e=>{const b=e.getBoundingClientRect();return turned?b.top-view.top:b.left};
              const right=e=>{const b=e.getBoundingClientRect();return turned?b.bottom-view.top:b.right};
              let start,end;
              if(name==='cat'){
                const cat=root.querySelector('svg svg');
                const parts=[...cat.querySelectorAll('path,rect')];
                start=Math.min(...parts.map(left));end=Math.max(...parts.map(right));
              }else{
                const handle=[...root.querySelectorAll('path')].filter(p=>/a24 24 0 0 1-48 0$/.test(p.getAttribute('d')))[0];
                start=left(handle);end=right(handle);
              }
              const long=turned?view.height:view.width;
              return [start-right(document.querySelector('.viewPlaque')),long-end];
            }""",
                name,
            )
            assert gap[0] > 0 and gap[1] > 0, (name, form, gap)
    page.evaluate("state.rotation='portrait';state.format='12';tick()")


def quote_bar(page):
    """The Productivity quote keeps clear of its bar at every length."""
    for height in (800, 680, 525):
        page.set_viewport_size({"width": 600, "height": height})
        for rotation in ("portrait", "right"):
            for words in (4, 12, 16):
                pad = page.evaluate(
                    """([show,rotation,words])=>{
                  state.myQuotes=[{id:'a'.repeat(32),text:'Word next '.repeat(words).trim(),by:''}];
                  eval('('+show+')')(['desk',{theme:'clean',rotation,quotePick:'a'.repeat(32)}]);
                  return parseFloat(getComputedStyle(el('message')).paddingLeft);
                }""",
                    [SHOW, rotation, words],
                )
                assert pad >= 10, (height, rotation, words, pad)
    page.evaluate(
        "state.myQuotes=[];state.rotation='portrait';state.theme='pixel';tick()"
    )


def long_quotes(page):
    """Long lines get smaller, then the clock does. No word is ever cut off."""
    lines = {
        "words": ("Word next " * 16).strip(),
        "unbroken": "W" * 160,
        "short unbroken": "w" * 40,
        "wide": "漢" * 160,
        "address": "https://example.com/" + "a" * 60,
    }
    failures = []
    for width, height in SIZES:
        page.set_viewport_size({"width": width, "height": height})
        for rotation in ("portrait", "left"):
            for theme in ("quiet", "press", "clean", "pixel", "auto"):
                for name, text in lines.items():
                    for view in ("clock", "analogue", "desk"):
                        problems = page.evaluate(
                            """([show,view,text,change])=>{
                          state.myQuotes=[{id:'a'.repeat(32),text,by:'N'.repeat(60)}];
                          eval('('+show+')')([view,Object.assign({quotePick:'a'.repeat(32)},change)]);
                          const out=[],q=view==='desk'?el('message'):document.querySelector('.viewQuote');
                          if(!q||q.textContent!==quoteLine(state.myQuotes[0]))return ['missing'];
                          if(q.scrollWidth>q.clientWidth+1||q.scrollHeight>q.clientHeight+2)out.push('cut');
                          if(view==='desk'){
                            // Pixel hides this panel on the shortest windows.
                            if(!q.clientWidth)return [];
                            const b=q.getBoundingClientRect();if(b.left<-1||b.right>innerWidth+1)out.push('sideways');
                            return out;
                          }
                          if(parseFloat(getComputedStyle(q).fontSize)<16)out.push('tiny');
                          for(const e of document.querySelectorAll('#viewBox span,.viewQuote,.viewDial')){
                            const b=e.getBoundingClientRect();
                            if(b.left<-1||b.top<-1||b.right>innerWidth+1||b.bottom>innerHeight+1)out.push('outside '+e.className);
                          }
                          return out;
                        }""",
                            [SHOW, view, text, {"theme": theme, "rotation": rotation}],
                        )
                        if problems:
                            failures.append(
                                (width, height, rotation, theme, name, view, problems)
                            )
    assert not failures, (len(failures), failures[:8])
    page.evaluate("state.myQuotes=[]")
    page.evaluate(SHOW, ["desk", {}])


def own_quotes(page):
    """All 200 lines come round, the limit holds and a failed save says so."""
    page.set_viewport_size({"width": 600, "height": 800})
    seen = page.evaluate("""()=>{
      const count=quote=>{state.quote=quote;state.quoteStep=0;const seen=new Set();
        for(let i=0;i<400;i++){seen.add(quoteToday());nextQuote();}return seen.size;};
      state.myQuotes=[];for(let i=0;i<200;i++)state.myQuotes.push({id:('0'.repeat(32)+i).slice(-32),text:'Line '+i,by:''});
      return [count('mine'),count('mix')];
    }""")
    assert seen == [200, 160], seen
    page.evaluate("quoteLibrary('mine')")
    page.fill("#quoteText", "One too many")
    page.click("#quoteForm button")
    expect(page.locator("#quoteNote")).to_contain_text("200 lines is the limit")
    assert page.evaluate("state.myQuotes.length") == 200
    assert page.input_value("#quoteText") == "One too many"
    page.evaluate("""()=>{
      state.myQuotes=[];save();quoteLibrary('mine');
      for(const size of [1<<20,1000,1])try{for(let i=0;;i++)localStorage['f'+size+'-'+i]='x'.repeat(size)}catch(e){}
    }""")
    page.fill("#quoteText", "y" * 160)
    page.click("#quoteForm button")
    expect(page.locator("#quoteNote")).to_contain_text("Not saved")
    page.evaluate("""()=>{
      Object.keys(localStorage).filter(k=>k!=='desk').forEach(k=>localStorage.removeItem(k));state.myQuotes=[];
    }""")
    page.fill("#quoteText", "Fits")
    page.click("#quoteForm button")
    expect(page.locator("#quoteNote")).to_have_text("Line added.")
    page.evaluate("state.myQuotes=[];save();page('home')")


def touch_and_contrast(page):
    """Targets are at least 44 pixels and text has at least 7 to 1 contrast."""
    failures = []
    openers = ["page('home')", "openPriority(0,'')", "page('watches')", "wallpapers()"]
    openers += ["quoteLibrary('voices')", "quoteLibrary('mine')", "page('themes')"]
    openers += ["review()", "plan()", "schedule()", "week()"]
    for width, height in SIZES:
        page.set_viewport_size({"width": width, "height": height})
        for rotation in ("portrait", "left", "right"):
            for theme in ("quiet", "press", "clean", "pixel", "auto"):
                for opener in openers:
                    page.evaluate(
                        SHOW, ["desk", {"theme": theme, "rotation": rotation}]
                    )
                    page.evaluate("show('edit',false)")
                    page.evaluate(opener)
                    failures += page.evaluate(
                        """tag=>{
                      const out=[],rgb=c=>{const m=c.match(/[\\d.]+/g).map(Number);return m.length>3&&!m[3]?null:m};
                      const light=c=>c.slice(0,3).map(v=>(v/=255)<=.03928?v/12.92:Math.pow((v+.055)/1.055,2.4)).reduce((n,v,i)=>n+v*[.2126,.7152,.0722][i],0);
                      const check=(e,color)=>{let n=e,back;while(n&&!(back=rgb(getComputedStyle(n).backgroundColor)))n=n.parentElement;
                        const a=light(rgb(color)),b=light(back||[255,255,255]),ratio=(Math.max(a,b)+.05)/(Math.min(a,b)+.05);
                        if(ratio<7)out.push(tag+' contrast '+(e.id||e.className||e.tagName)+' '+ratio.toFixed(1));};
                      for(const e of document.querySelectorAll('#frame button,#frame input,#frame textarea')){
                        const b=e.getBoundingClientRect();if(!b.width)continue;
                        if(b.width<43.5||b.height<43.5)out.push(tag+' small '+(e.id||e.className)+' '+b.width+'x'+b.height);
                        if(e.placeholder)check(e,getComputedStyle(e,'::placeholder').color);
                      }
                      // The check mark is drawn as a box. Its own letter is hidden.
                      for(const e of document.querySelectorAll('#frame *:not(.mark)'))
                        if(!e.closest('svg')&&e.getClientRects().length&&[...e.childNodes].some(n=>n.nodeType===3&&n.textContent.trim()))check(e,getComputedStyle(e).color);
                      return out;
                    }""",
                        f"{width}x{height} {rotation} {theme} {opener}",
                    )
    assert not failures, (len(failures), failures[:8])


def levels(page):
    """Mid gray becomes an even mix of the two nearest levels."""
    data = page.evaluate("[...grayPng(new Float32Array(6400).fill(127.5),80,80)]")
    width, height, at = pixels(bytes(data))
    found = [at(x, y) for x in range(width) for y in range(height)]
    assert set(found) == {7, 8} and 7.4 < sum(found) / len(found) < 7.6
    # kindle/pixel/main_test.go has the same table.
    for source, stored in (
        ((3000, 4000), [600, 800]),
        ((4000, 3000), [800, 600]),
        ((3000, 2000), [800, 600]),
        ((1000, 1000), [800, 800]),
        ((900, 300), [800, 600]),
        ((1000, 900), [800, 720]),
        ((1, 1), [800, 800]),
    ):
        assert page.evaluate("s=>pictureSize(s[0],s[1])", source) == stored, source


def late_picture(page):
    """The desk can name a picture before sync has delivered the file."""
    name, there, asked = "f" * 64, [], []
    anywhere = re.compile("/v2/asset/[ef]{64}$")

    def answer(route):
        asked.append(1)
        if there:
            route.fulfill(status=200, content_type="image/png", body=there[0])
        else:
            route.fulfill(status=404)

    page.route(anywhere, answer)
    page.evaluate(
        """id=>{readerDesk.save=()=>{};const real=now;window.later=0;now=()=>new Date(real().getTime()+later);
        Object.assign(state,{wallpapers:[{id,name:'Late'}],wallpaper:id});useView('photo')}""",
        name,
    )
    art, tile = page.locator("#viewArt"), page.locator("#paperOptions .paperArt").first
    expect(page.locator("#viewArt svg")).to_be_visible()
    page.evaluate("page('home');wallpapers()")
    expect(tile).to_have_text("Not here yet")
    whole = bytes(page.evaluate("[...grayPng(new Float32Array(4800),60,80)]"))
    # The picked tile is black. The words need their own white.
    assert (
        tile.evaluate("e=>getComputedStyle(e).backgroundColor") == "rgb(255, 255, 255)"
    )
    there.append(whole)
    # The next minute brings the tile, and opening the view brings the picture.
    page.evaluate("later=60000;tick()")
    expect(tile).to_have_text("")
    assert name in tile.evaluate("e=>e.style.backgroundImage")
    expect(page.locator("#viewArt svg")).to_have_count(0)
    # The view alone recovers in the same way, on the minute and on opening.
    # Each has a name of its own, because the browser remembers loaded pictures.
    for name, wake in (
        ("e" * 64, "later+=60000;tick()"),
        ("ef" * 32, "leaveView();openView(true)"),
    ):
        there.clear()
        page.evaluate(
            "id=>{page('home');state.wallpaper=state.wallpapers[0].id=id;useView('photo')}",
            name,
        )
        expect(page.locator("#viewArt svg")).to_be_visible()
        there.append(whole)
        page.evaluate(wake)
        expect(page.locator("#viewArt svg")).to_have_count(0)
        assert name in art.evaluate("e=>e.style.backgroundImage")
    # Once it is here, nothing asks again.
    before = len(asked)
    page.evaluate("later+=60000;tick();later+=60000;tick()")
    page.wait_for_timeout(200)
    assert len(asked) == before
    page.unroute(anywhere)
    page.reload()
    expect(page.locator("#connect")).to_have_text("Saved here")


def picture_limit(page):
    page.evaluate("""()=>{readerDesk.save=()=>{};
      state.wallpapers=[];for(let i=0;i<24;i++)state.wallpapers.push({id:('0'.repeat(64)+i).slice(-64),name:'P'+i});
      page('home');wallpapers()}""")
    page.click("#addPicture")
    expect(page.locator("#paperNote")).to_contain_text("24 pictures is the limit")
    # The other device may add the last one while this file is being read.
    page.evaluate("""()=>{put('paperNote','');const c=document.createElement('canvas');c.width=c.height=60;
      c.toBlob(b=>addPictureFile(new File([b],'x.png')))}""")
    expect(page.locator("#paperNote")).to_contain_text("24 pictures is the limit")
    assert page.evaluate("state.wallpapers.length") == 24
    page.reload()
    expect(page.locator("#connect")).to_have_text("Saved here")


def after_midnight(page):
    """The first tap of a new day opens the desk. A tap on a row never lands."""
    page.evaluate("""()=>{
      readerDesk.save=()=>{};Object.assign(state,{tasks:['Old','','',''],done:[],tomorrow:{date:offset(1),tasks:['New','','','']}});
      rows();useView('clock');
      const wall=Date.now,steady=performance.now.bind(performance);
      const start=now().getTime(),jump=Math.ceil(start/86400000)*86400000+500-start;
      Date.now=()=>wall()+jump;performance.now=()=>steady()+jump;
    }""")
    assert page.evaluate("state.day!==day()")
    result = page.evaluate(
        """()=>{el('view').click();const opened=el('view').hidden&&!shown.view;
        const rolled=state.day===day()&&state.tasks[0]==='New';
        state.day=offset(-1);document.querySelector('#rows .mark').click();
        return [opened,rolled,!!state.done[0],!!document.getElementById('deskDecision')];}"""
    )
    assert result == [True, True, False, False], result
    page.reload()
    expect(page.locator("#connect")).to_have_text("Saved here")


def illustrated_taps(browser, url):
    """Chromium does the hit testing and generates the click after touchend."""
    page = browser.new_page(has_touch=True, viewport={"width": 600, "height": 800})
    page.goto(url, wait_until="networkidle")
    cdp = page.context.new_cdp_session(page)
    page.evaluate("""()=>{
      save=()=>{};
      window.positions=()=>[...document.querySelectorAll('#rows button,#message,#start,#due,#agenda')]
        .map(e=>{const r=e.getBoundingClientRect();return [r.x,r.y,r.width,r.height]});
      document.addEventListener('click',e=>{
        window.hit=e.target.closest('button');
        window.atClick=positions();
      },true);
    }""")
    for theme, target in itertools.product(
        ("shelf", "type", "blueprint", "botanical", "month"),
        ("#due", "#start", ".row:nth-child(4) .mark"),
    ):
        before = page.evaluate(
            """theme=>{
              window.hit=window.atClick=null;
              Object.assign(state,{theme,rotation:'portrait',tasks:['One','Two','Three','Four'],
                done:[false,false,false,false],end:0,left:1500,quote:'mine',
                myQuotes:[{id:'one',text:'W'.repeat(100),by:''}],
                events:[{time:offset(1)+'T12:00',title:'W'.repeat(60)}]});
              page('home');rows();tick();
              return positions();
            }""",
            theme,
        )
        expect(page.locator("body")).to_have_attribute("data-room", "no")
        expect(page.locator("#agenda")).to_contain_text("W" * 60)
        button = page.locator(target)
        button.evaluate("e=>{window.expected=e}")
        box = button.bounding_box()
        point = {a: box[a] + box[b] / 2 for a, b in (("x", "width"), ("y", "height"))}
        cdp.send(
            "Input.dispatchTouchEvent", {"type": "touchStart", "touchPoints": [point]}
        )
        during = page.evaluate("""()=>{
          state.events=[];
          state.myQuotes=[{id:'one',text:'Word next '.repeat(8),by:''}];
          state.quote='mine';tick();
          return positions();
        }""")
        cdp.send("Input.dispatchTouchEvent", {"type": "touchEnd", "touchPoints": []})
        assert during == before, (theme, target, "touch")
        expect(page.locator("#agenda")).not_to_contain_text("W" * 60)
        page.wait_for_function("window.atClick !== null", timeout=1500)
        assert page.evaluate("window.atClick") == before, (theme, target, "click")
        assert page.evaluate("hit===expected"), (theme, target)
        assert page.evaluate("[!el('home').hidden,!!state.end,state.done]") == [
            target != "#due",
            target == "#start",
            [False, False, False, target.startswith(".row")],
        ], (theme, target)
        if target == "#due":
            expect(page.locator("#review")).to_be_visible()
            page.wait_for_timeout(500)
            page.evaluate("page('home')")
        expect(page.locator("body")).to_have_attribute("data-room", "yes")
    page.close()


def wide_words(letter, *lengths):
    return " ".join(letter * n for n in lengths)


def illustrated_space(browser, url):
    """The rows use the free space, and never push the page past the screen."""
    page = browser.new_page(viewport={"width": 600, "height": 800})
    page.goto(url, wait_until="networkidle")
    short, long = ["Read", "Solve", "Draw", "Plan"], ["W" * 56] * 4
    days = {
        "usual": (
            short,
            "You only need the next step.",
            "Quarterly research planning and review of open study questions",
        ),
        "busy": (long, "W" * 50, "W" * 60),
        # Words that wrap badly need more lines than their length suggests.
        "upright": (long, wide_words("W", 6, 34, 6, 34, 6), "W" * 20),
        "turned": (long, wide_words("Œ", 24, 25), wide_words("Œ", 23, 17, 18)),
        "full": (long, "W" * 90, "W" * 60),
    }
    for theme, rotation, day in itertools.product(
        ("shelf", "type", "blueprint", "botanical", "month"),
        ("portrait", "left", "right"),
        days,
    ):
        left, above, over, aside = page.evaluate(
            """([theme,rotation,tasks,quote,title])=>{
          save=()=>{};
          Object.assign(state,{theme,rotation,format:'12',done:[true,false,false,false],end:0,left:1500,
            quote:'mine',tasks,myQuotes:[{id:'one',text:quote,by:''}],
            events:[{time:offset(1)+'T12:00',title}]});
          page('home');rows();tick();
          // Page units, whichever way the sheet is turned.
          const across=rotation==='portrait'?['top','bottom']:rotation==='left'?['left','right']:['right','left'];
          const sign=rotation==='right'?-1:1, end=e=>sign*e.getBoundingClientRect()[across[1]];
          const words=document.createRange();words.selectNodeContents(el('message'));
          const bottom=rotation==='portrait'?innerHeight:rotation==='left'?innerWidth:0;
          const root=document.documentElement, sheet=el('frame');
          return [bottom-Math.max(...[...document.querySelectorAll('#home button')].filter(e=>e.offsetWidth).map(end)),
            sign*el('controls').getBoundingClientRect()[across[0]]-end(words),
            Math.max(root.scrollHeight-innerHeight,sheet.scrollHeight-sheet.clientHeight),
            Math.max(root.scrollWidth-innerWidth,sheet.scrollWidth-sheet.clientWidth)];
        }""",
            [theme, rotation, *days[day]],
        )
        where = (theme, rotation, day, left, above, over, aside)
        assert left >= 0 and over <= 0 and aside <= 0, where
        assert above >= 8 or day not in ("usual", "busy"), where
        assert day != "usual" or left <= 80, where
    page.close()


def drawn_notes(browser, url):
    """Faces says which choices a drawn look leaves out, and keeps them."""
    page = browser.new_page(viewport={"width": 600, "height": 800})
    page.goto(url, wait_until="networkidle")
    for theme, rotation in itertools.product(
        ("pixel", "quiet", "shelf", "type", "blueprint", "botanical", "month"),
        ("portrait", "left", "right"),
    ):
        drawn = theme not in ("pixel", "quiet")
        page.evaluate(
            """([theme,rotation])=>{save=()=>{};
            Object.assign(state,{theme,rotation,slot:'auto',face:'both',end:0,left:1500});
            page('home');rows();tick()}""",
            [theme, rotation],
        )
        where = (theme, rotation)
        assert page.locator("#soon").is_visible() != drawn, where
        assert page.locator("#dial").is_visible() != drawn, where
        page.click("#faces")
        notes = page.locator(".drawnNote")
        assert notes.count() == 2, where
        for note in notes.all():
            assert note.is_visible() == drawn, where
        assert page.evaluate("el('frame').scrollWidth<=el('frame').clientWidth"), where
        assert page.evaluate("state.slot+state.face") == "autoboth", where
    page.close()


def illustrated_changes(browser, url):
    """The rows follow what happens to the desk, not only its words."""
    page = browser.new_page(viewport={"width": 600, "height": 800})
    page.goto(url, wait_until="networkidle")
    page.evaluate("""()=>{
      save=()=>{};
      window.fill=(theme,rotation,quote,title,task)=>Object.assign(state,{theme,rotation,format:'12',
        done:[false,false,false,false],end:0,left:1500,quote:'mine',tasks:Array(4).fill(task||'Read'),
        myQuotes:[{id:'one',text:quote,by:''}],events:title?[{time:offset(1)+'T12:00',title}]:[]});
      window.foot=()=>{const b=el('agenda').getBoundingClientRect();
        return Math.round(state.rotation==='left'?b.right:b.bottom)};
    }""")
    body = page.locator("body")

    # An editor left open for a while, then cancelled.
    page.evaluate(
        "()=>{fill('shelf','portrait','You only need the next step.');rows();tick();openPriority(0,'Read');tick()}"
    )
    page.evaluate("()=>{show('edit',false);tick()}")
    expect(body).to_have_attribute("data-room", "yes")

    # Another look is chosen on its own page. It opens at its final height.
    foot = page.evaluate(
        """([quote,title])=>{page('themes');fill('botanical','portrait',quote,title,'W'.repeat(56));
          rows();tick();page('home');return foot()}""",
        [wide_words("W", 6, 34, 6, 34, 6), "W" * 20],
    )
    assert foot <= 800, foot

    # A short window grows back.
    page.set_viewport_size({"width": 600, "height": 360})
    page.evaluate(
        "([quote,title])=>{fill('month','left',quote,title,'W'.repeat(56));rows();tick()}",
        [wide_words("Œ", 24, 25), wide_words("Œ", 23, 17, 18)],
    )
    page.set_viewport_size({"width": 600, "height": 800})
    page.wait_for_function("innerHeight===800 && el('frame').offsetWidth===800")
    foot = page.evaluate("()=>{tick();return foot()}")
    assert foot <= 600, foot

    # A quote too long for roomy rows keeps the height it always had.
    foot = page.evaluate(
        "([quote,title])=>{fill('blueprint','left',quote,title,'W'.repeat(56));rows();tick();return foot()}",
        [wide_words("W", 38, 38, 38, 38), wide_words("Œ", 23, 17, 18)],
    )
    assert foot <= 600, foot

    # So does a warning under the last button, as when the browser can't save.
    foot = page.evaluate(
        """([quote,title])=>{
          fill('blueprint','portrait',quote,title,'W'.repeat(56));rows();
          put('storage','Storage unavailable. Changes last only for this session.');tick();
          const end=Math.round(el('storage').getBoundingClientRect().bottom);
          put('storage','');tick();
          return end;
        }""",
        [wide_words("W", 24, 25, 24), "W" * 60],
    )
    assert foot <= 800, foot

    # A notice that stays covers the foot of the page.
    foot = page.evaluate("""()=>{
      const notice=document.createElement('div');
      notice.id='deskNotice';
      notice.style.cssText='position:fixed;bottom:0;left:0;right:0;height:66px';
      document.body.append(notice);
      fill('botanical','portrait','W'.repeat(50),'Study group');rows();tick();
      return foot();
    }""")
    assert foot <= 734, foot
    page.evaluate("()=>{el('deskNotice').remove();tick()}")
    expect(body).to_have_attribute("data-room", "yes")
    page.close()


def short_editing(page, theme):
    """An open editor scrolls in a short window. It never covers a priority."""
    for event in (False, True):
        found = page.evaluate(
            """event=>{
          Object.assign(state,{end:0,events:event?lookEvents:[],tasks:Array(4).fill('W'.repeat(56))});
          rows();tick();openPriority(0,state.tasks[0]);
          const box=id=>el(id).getBoundingClientRect();
          const save=document.querySelector('#edit button'), out=[];
          if(box('edit').top<el('rows').lastChild.getBoundingClientRect().bottom-1)out.push('editor over a priority');
          for(const e of [el('task'),save]){
            e.scrollIntoView({block:'nearest'});
            const r=e.getBoundingClientRect();
            if(!e.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)))out.push(e.tagName+' covered');
          }
          show('edit',false);
          el('work').scrollTop=0;
          return out;
        }""",
            event,
        )
        assert not found, (theme, page.viewport_size, event, found)


def narrow_desks(page):
    """A phone's width keeps the clock, the date and the timer apart."""
    before = page.viewport_size
    page.evaluate(
        "closeView();page('home');window.beforeNarrow={now,save,state};save=()=>{}"
    )
    for (width, height), rotation, theme, digits, form in itertools.product(
        ((320, 540), (375, 812)),
        ("portrait", "left", "right"),
        ("blueprint", "botanical", "month"),
        ("plain", "flip", "segment", "pixel"),
        ("12", "24"),
    ):
        # The longest timer goes with the longest clock.
        minutes = 120 if form == "12" else 25
        page.set_viewport_size({"width": width, "height": height})
        found = page.evaluate(
            """([rotation,theme,digits,format,minutes])=>{
          now=()=>new Date('2026-12-30T12:58:00Z');
          state=Object.assign({},beforeNarrow.state,{theme,digits,format,face:'both',view:'desk',
            rotation,end:0,duration:minutes,left:minutes*60});
          rows();tick();
          const out=[], range=document.createRange(), edge=el('hero').getBoundingClientRect();
          const box=id=>el(id).getBoundingClientRect();
          for(const id of ['date','remaining']){
            range.selectNodeContents(el(id));
            const tops=Array.from(range.getClientRects()).filter(r=>r.width).map(r=>Math.round(rotation==='portrait'?r.top:r.left));
            if(Math.max(...tops)-Math.min(...tops)>8)out.push(id+' wraps');
          }
          for(const id of ['clock','date','remaining','mode']){
            const r=box(id);
            if(r.left<edge.left-1||r.right>edge.right+1||r.top<edge.top-1||r.bottom>edge.bottom+1)out.push(id+' outside header');
          }
          // Measure the drawn digits themselves, not only the box around them.
          const over=(p,q)=>Math.min(p.right,q.right)-Math.max(p.left,q.left)>1 && Math.min(p.bottom,q.bottom)-Math.max(p.top,q.top)>1;
          const drawn=el('digits').querySelector('svg');
          if((digits!=='plain')!==!!drawn)out.push('digits not drawn');
          if(drawn){
            const r=drawn.getBoundingClientRect(), after=box('meridiem');
            if(r.left<edge.left-1||r.right>edge.right+1||r.top<edge.top-1||r.bottom>edge.bottom+1)out.push('digits outside header');
            if(after.width && over(r,after))out.push('digits over '+el('meridiem').textContent);
            for(const id of ['date','remaining','mode'])if(over(r,box(id)))out.push('digits over '+id);
          }
          for(const a of ['clock','date'])for(const b of ['remaining','mode']){
            const p=box(a), q=box(b);
            if(Math.min(p.right,q.right)-Math.max(p.left,q.left)>1 && Math.min(p.bottom,q.bottom)-Math.max(p.top,q.top)>1)out.push(a+' over '+b);
          }
          if(theme==='month'){
            const week=el('lookArt').querySelector('.today'), r=week.getBoundingClientRect(), a=box('lookArt');
            if(!r.width||!r.height)out.push('no calendar');
            if(a.left<edge.left-1||a.right>edge.right+1||a.top<edge.top-1||a.bottom>edge.bottom+1)out.push('calendar outside header');
            for(const id of ['clock','date','remaining','mode']){
              const q=box(id);
              if(Math.min(a.right,q.right)-Math.max(a.left,q.left)>1 && Math.min(a.bottom,q.bottom)-Math.max(a.top,q.top)>1)out.push('calendar over '+id);
            }
          }
          return out;
        }""",
            [rotation, theme, digits, form, minutes],
        )
        assert not found, (width, height, rotation, theme, digits, form, found)
    page.evaluate(
        "({now,save,state}=beforeNarrow);delete window.beforeNarrow;rows();tick()"
    )
    page.set_viewport_size(before)


def illustrated_desks(page, wide=False):
    """Stress the live controls in both layouts, including the 2011 CSS path."""
    sizes = (
        [(1100, 760), (1440, 900), (860, 605), (800, 550), (600, 760), (600, 550)]
        if wide
        else [(600, 800), (600, 680)]
    )
    rotations = ["portrait"] if wide else ["portrait", "left", "right"]
    page.evaluate("""()=>{
      closeView();page('home');show('edit',false);
      window.beforeLooks = state;
      // The offline desk has a fourth button here. Test the fuller row.
      if (!document.getElementById('capture')) {
        const capture = document.createElement('button');
        capture.id = 'capture'; capture.textContent = 'Capture';
        document.querySelector('#home nav').appendChild(capture);
        window.addedCapture = capture;
      }
      window.beforeSave = save;
      save = ()=>{};
      window.fallback = document.createElement('style');
      fallback.textContent = `
        body.type #home #clock, body.type #home #date, body.type #home #message,
        body.type #home .row button {font-family:"Absent face", monospace !important}
        body.shelf #home #clock, body.shelf #home #date, body.shelf #home #message,
        body.shelf #home .row button, body.botanical #home #clock, body.botanical #home .row button {font-family:"Absent face", serif !important}
        body.blueprint #home #clock, body.blueprint #home #date, body.blueprint #home #message, body.blueprint #home .row button,
        body.month #home #clock, body.month #home #date, body.month #home #message, body.month #home .row button {font-family:"Absent face", sans-serif !important}`;
      document.head.appendChild(fallback);
      state = {...state, view:'desk', face:'both', drafts:{}, captures:[], keepGoing:false,
        day:day(), restartDay:day(), done:[], duration:25, left:1500, rest:false, localSelected:true,
        quote:'mine', myQuotes:[{id:'one',text:'W'.repeat(160),by:'a'.repeat(60)}],
        events:['57','58','59'].map((m,i)=>({title:'Study group '+i,time:offset(1)+'T23:'+m}))};
      window.lookEvents=state.events;
    }""")
    for width, height in sizes:
        page.set_viewport_size({"width": width, "height": height})
        for theme in ("shelf", "type", "blueprint", "botanical", "month"):
            page.evaluate(
                "t=>{state.theme=t;state.done=[];rows();tick();page('themes')}", theme
            )
            expect(page.locator("#routine")).to_be_hidden()
            page.click("#choices [aria-pressed=true]")
            assert page.evaluate("state.theme") == theme
            page.click(".row .mark")
            expect(page.locator(".row .mark").first).to_have_attribute(
                "aria-pressed", "true"
            )
            page.click(".row .mark")
            page.click("#agenda")
            expect(page.locator("#events p")).to_have_count(3)
            page.click("#panel > button")
            page.wait_for_timeout(
                50
            )  # A press holds the layout until its click is over.
            for rotation in rotations:
                for fmt, fallback in itertools.product(("12", "24"), (False, True)):
                    for case in (
                        "empty",
                        "long",
                        "done",
                        "running",
                        "free",
                        "quote",
                        "events",
                    ):
                        tag = width, height, theme, rotation, fmt, fallback, case
                        page.evaluate(
                            """([rotation, format, useFallback, sample])=>{
                          fallback.disabled = !useFallback;
                          Object.assign(state,{rotation,format,
                            events:['free','quote'].includes(sample)?[]:lookEvents,
                            quote:['free','events'].includes(sample)?'off':'mine',
                            tasks:Array(4).fill(sample==='empty'?'':'W'.repeat(60)),
                            done:Array(4).fill(sample==='done'),
                            end:sample==='running'?deskEpoch()+1200000:0});
                          if(sample==='free'){
                            state.tasks[0]='Read a page';
                            state.done[0]=true;
                          }
                          rows();tick();
                        }""",
                            [rotation, fmt, fallback, case],
                        )
                        issues = page.evaluate(
                            r"""([sample,height])=>{
                          const out=[], boxes=[], frame=el('frame');
                          const light=c=>c.slice(0,3).map(v=>(v/=255)<=.04045?v/12.92:Math.pow((v+.055)/1.055,2.4))
                            .reduce((n,v,i)=>n+v*[.2126,.7152,.0722][i],0);
                          const rgb=c=>c.match(/[\d.]+/g).map(Number);
                          if(frame.scrollWidth>frame.clientWidth+1 || frame.scrollHeight>frame.clientHeight+1 ||
                             document.documentElement.scrollHeight>innerHeight+1 || document.documentElement.scrollWidth>innerWidth+1)out.push('frame');
                          const type=state.theme==='type', shelf=state.theme==='shelf', struck=['botanical','month'].includes(state.theme);
                          for(const id of ['date','clock','remaining','message','agenda','start','due','planning','minutes','faces','theme',type?'mode':'pet'])
                            if(!el(id).offsetWidth)out.push(id+' missing');
                          if(!type && !shelf){
                            const art=el('lookArt'), box=art.getBoundingClientRect(), edge=el('hero').getBoundingClientRect();
                            if(!box.width||!box.height||box.left<edge.left-1||box.right>edge.right+1||box.top<edge.top-1||box.bottom>edge.bottom+1)out.push('drawing outside header');
                            for(const id of ['timeCard','counter','pet']){
                              const r=el(id).getBoundingClientRect();
                              if(Math.min(r.right,box.right)-Math.max(r.left,box.left)>1&&Math.min(r.bottom,box.bottom)-Math.max(r.top,box.top)>1)out.push('drawing under '+id);
                            }
                            if(state.theme==='month'){
                              const today=art.querySelector('.today'), r=today.getBoundingClientRect();
                              if(today.textContent!==String(now().getUTCDate()) || !r.width || !r.height)out.push('today');
                            }
                            if(state.theme==='botanical'){
                              const drawn=Array.from(art.querySelectorAll('path')).filter(p=>{
                                const c=getComputedStyle(p), r=p.getBoundingClientRect();
                                return c.stroke!=='none' && r.width+r.height>0;
                              });
                              if(!drawn.length)out.push('no fern');
                              const mark=el('rows').querySelector('.mark'), was=mark.getAttribute('aria-pressed');
                              const leaf=()=>getComputedStyle(mark,'::before').backgroundImage, one=leaf();
                              mark.setAttribute('aria-pressed',String(was!=='true'));
                              if(leaf()===one)out.push('finished leaf looks the same');
                              mark.setAttribute('aria-pressed',was);
                            }
                          }
                          const events=!['free','quote'].includes(sample);
                          if(state.events.length!==(events?3:0))out.push('event count');
                          if(events && !el('agenda').textContent.includes('Study group 0'))out.push('next event');
                          if(!state.end && !['free','events'].includes(sample) && el('message').textContent!==quoteToday())out.push('quote');
                          if(el('meridiem').textContent.length!==(state.format==='12'?2:0))out.push('format');
                          if(type && document.querySelectorAll('#home nav button').length!==7)out.push('keys');
                          const rows=Array.from(el('rows').children);
                          if(rows.length!==4)out.push('rows');
                          const turned=state.rotation!=='portrait', wide=document.body.dataset.layout==='wide';
                          const axis=turned?['top','bottom']:['left','right'];
                          const range=document.createRange();
                          function lines(e){
                            range.selectNodeContents(e);
                            return Array.from(range.getClientRects()).filter(r=>r.width && r.height);
                          }
                          function inset(box,ink){
                            const [a,b]=axis;
                            return Math.min(ink[a]-box[a],box[b]-ink[b]);
                          }
                          const digits=el('digits').textContent, suffix=el('meridiem').textContent;
                          const clock=el('clock'), card=el('timeCard').getBoundingClientRect();
                          // The reader's old engine draws size zero text and gaps.
                          for(const row of rows)if(getComputedStyle(row.firstChild).color!=='rgba(0, 0, 0, 0)')out.push('speck in the box');
                          if(!wide){
                            const box=el('controls'), five=el('focusAction'), was=five.hidden, text=five.textContent;
                            five.hidden=false; five.textContent='Just 5 minutes';
                            const used=Array.from(box.querySelectorAll('button')).reduce((n,b)=>n+b.offsetWidth,0);
                            if(used>box.clientWidth*.965)out.push('timer row too full '+used+' of '+box.clientWidth);
                            if(five.scrollWidth>five.clientWidth+1)out.push('five minutes overflow');
                            five.hidden=was; five.textContent=text;
                          }
                          if(!type){
                            // The turned page swaps the sides, so measure in page units.
                            const top=el('timeCard').offsetTop, hero=el('hero');
                            if(top<0 || top+el('timeCard').offsetHeight>hero.offsetHeight)out.push('clock card outside header');
                            const first=el('start').offsetLeft, five=document.querySelector('#controls [data-minutes="5"]');
                            const was=five.hidden; five.hidden=!was;
                            if(!wide && el('start').offsetLeft!==first)out.push('timer buttons slide');
                            five.hidden=was;
                          }
                          for(const period of state.format==='12'?['AM','PM']:['']){
                            put('digits',period?'12:58':'23:58');
                            put('meridiem',period);
                            if(clock.scrollWidth>clock.clientWidth+1 || clock.scrollHeight>clock.clientHeight+1)
                              out.push(clock.textContent+' overflow');
                            for(const id of period?['digits','meridiem']:['digits']){
                              const ink=lines(el(id)), r=ink[0];
                              if(ink.length!==1 || inset(card,r)<(shelf?6:0) || r.top<card.top ||
                                 r.bottom>card.bottom || r.left<card.left || r.right>card.right)
                                out.push(id+' outside clock frame');
                            }
                          }
                          put('digits',digits);
                          put('meridiem',suffix);
                          if(['empty','running'].includes(sample)){
                            const real=now, was=state.digits;
                            const at=new Date(day()+'T22:58:00Z');now=()=>at;
                            for(const style of ['flip','segment','pixel']){
                              state.digits=style;tick();
                              const box=el('timeCard').getBoundingClientRect(), drawn=el('digits').querySelector('svg').getBoundingClientRect();
                              const past=el('meridiem').getBoundingClientRect();
                              for(const r of past.width?[drawn,past]:[drawn])
                                if(r.left<box.left-1||r.right>box.right+1||r.top<box.top-1||r.bottom>box.bottom+1)out.push(style+' digits outside card');
                              if(past.width&&Math.min(drawn.right,past.right)-Math.max(drawn.left,past.left)>1&&Math.min(drawn.bottom,past.bottom)-Math.max(drawn.top,past.top)>1)out.push(style+' digits over '+suffix);
                              for(const id of ['remaining','mode',type?'score':'pet']){
                                const s=el(id).getBoundingClientRect();
                                if(!s.width)continue;
                                for(const r of past.width?[drawn,past]:[drawn])
                                  if(Math.min(r.right,s.right)-Math.max(r.left,s.left)>1&&Math.min(r.bottom,s.bottom)-Math.max(r.top,s.top)>1)out.push(style+' digits over '+id);
                              }
                            }
                            now=real;state.digits=was;tick();
                          }
                          if(type){
                            if(turned && sample==='free' && lines(el('message')).length>2)
                              out.push('wrapped next priority');
                            const heading=getComputedStyle(el('priorities').querySelector('h2'));
                            for(const e of [el('message'),...rows.map(row=>row.lastChild)]){
                              const c=getComputedStyle(e);
                              if(!['600','700'].includes(c.fontWeight)||parseFloat(c.fontSize)<18)out.push('light text');
                              if(parseFloat(heading.fontSize)<=parseFloat(c.fontSize) &&
                                 +heading.fontWeight<=+c.fontWeight)out.push('heading');
                            }
                            for(const key of document.querySelectorAll('#home nav button')){
                              const label=key.querySelector('span')||key;
                              const original=label.textContent;
                              for(const text of key.id==='start'?[original,'Start','Pause','Resume']: [original]){
                                if(text!==label.textContent)label.textContent=text;
                                const ink=lines(label), border=parseFloat(getComputedStyle(key).borderLeftWidth);
                                if(ink.length!==1||inset(key.getBoundingClientRect(),ink[0])<6+border)
                                  out.push(text+' key clearance');
                              }
                              if(label.textContent!==original)label.textContent=original;
                            }
                          }
                          let ribbonEnd=0;
                          rows.forEach((row,i)=>{
                            const mark=row.querySelector('.mark'),title=row.lastChild;
                            const art=getComputedStyle(mark,'::before');
                            if(parseFloat(getComputedStyle(mark).fontSize)!==0)out.push('extra mark '+i);
                            if(!mark.offsetHeight||!title.offsetHeight||!title.textContent.includes(state.tasks[i]))out.push('priority '+i);
                            if(type?!art.content.includes(state.done[i]?'[x]':'[ ]'):art.backgroundImage==='none')out.push('mark '+i);
                            if(!wide){
                              const free=['free','events','running'].includes(sample);
                              const month=state.theme==='month';
                              const expected=height===800?(turned?(free?62:56):month?(free?66:56):(free?78:64)):
                                type?(turned?48:52):56;
                              if(mark.offsetHeight!==expected || title.offsetHeight!==expected)out.push('row height '+i);
                            }
                            if((height===680 || wide && height<=605) && parseFloat(getComputedStyle(title).fontSize)<18)
                              out.push('small priority '+i);
                            if(shelf){
                              const top=parseFloat(art.top), h=parseFloat(art.height);
                              if(mark.offsetParent!==row || art.position!=='absolute' || top!==0 ||
                                 h!==(state.done[i]?45:34) || top+h>row.clientHeight-4 ||
                                 row.offsetTop+top<ribbonEnd)out.push('ribbon '+i);
                              ribbonEnd=row.offsetTop+top+h;
                            }
                            const run=title.firstElementChild;
                            if(type && state.tasks[i].length===60){
                              const text=lines(run||title);
                              if(!text.length || text.length>2 || (!wide&&!turned&&text.length!==2))
                                out.push('priority lines '+i);
                            }
                            if(!state.done[i])return;
                            const marked=type?run:title;
                            if(struck?!getComputedStyle(run).textDecorationLine.includes('line-through'):!marked || getComputedStyle(marked).backgroundImage==='none')out.push('done '+i);
                            if(type && run){
                              const gray=e=>Math.round(rgb(getComputedStyle(e).color)[0]/17);
                              if((sample==='free' && gray(run)-gray(rows[1].lastChild)<3) ||
                                 1.05/(light(rgb(getComputedStyle(run).color))+.05)<4.5)
                                out.push('finished ink '+i);
                              const ink=lines(run), crosses=Array.from(run.getClientRects());
                              if(getComputedStyle(title).backgroundImage!=='none' ||
                                 getComputedStyle(run).display!=='inline' || !ink.length ||
                                 crosses.length!==ink.length || crosses.some((r,j)=>inset(ink[j],r)<-.5))
                                out.push('crosses beyond words '+i);
                            }
                          });
                          for(const e of document.querySelectorAll('header button, #home button, #clock, #date, #remaining, #mode, #message, #score')){
                            const r=e.getBoundingClientRect(), name=e.id||e.className||e.textContent.slice(0,8);
                            if(!r.width || !r.height)continue;
                            const c=getComputedStyle(e);
                            if(r.left<-.5||r.top<-.5||r.right>innerWidth+.5||r.bottom>innerHeight+.5||
                               e.scrollWidth>e.clientWidth+1||e.scrollHeight>e.clientHeight+1)out.push(name+' overflow');
                            if(e.matches('button')){
                              const size=type && e.closest('nav')?56:44;
                              if(Math.min(r.width,r.height)<size || (!type && e.closest('.row') && e.offsetHeight<56))out.push(name+' size');
                              if(!e.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)))out.push(name+' covered');
                            }
                            if(!e.matches('.mark,#pet')){
                              if(parseFloat(c.fontSize)<16)out.push(name+' font');
                              let b=e,bg;
                              do{bg=rgb(getComputedStyle(b).backgroundColor);b=b.parentElement;}while(bg[3]===0 && b);
                              if(bg[3]===0)bg=[255,255,255];
                              let shown=1;
                              for(let p=e;p;p=p.parentElement)shown*=+getComputedStyle(p).opacity;
                              // Faded ink lets the paper through. A hatch lies behind the words.
                              const words=getComputedStyle(e.closest('.row')&&e.querySelector('span')||e).color;
                              const ink=rgb(words).slice(0,3).map((v,i)=>v*shown+bg[i]*(1-shown));
                              const papers=[bg];
                              if(!type&&e.matches('.done'))for(const [,hex] of c.backgroundImage.matchAll(/stroke='(?:%23|#)([0-9a-f]+)'/g))
                                papers.push((hex.length===3?hex.replace(/./g,'$&$&'):hex).match(/../g).map(v=>parseInt(v,16)));
                              for(const paper of papers){
                                const a=light(ink),d=light(paper);
                                if((Math.max(a,d)+.05)/(Math.min(a,d)+.05)<4.5)out.push(name+' contrast');
                              }
                            }
                            for(const [other,s] of boxes)
                              if(Math.min(s.right,r.right)-Math.max(s.left,r.left)>1 &&
                                 Math.min(s.bottom,r.bottom)-Math.max(s.top,r.top)>1)out.push(name+' overlaps '+other);
                            boxes.push([name,r]);
                          }
                          return out;
                        }""",
                            [case, height],
                        )
                        assert not issues, (tag, issues)
                        png = base64.b64encode(page.screenshot()).decode()
                        dark, light = page.evaluate(
                            """async png=>{
                          const img=new Image(); img.src='data:image/png;base64,'+png; await img.decode();
                          const canvas=document.createElement('canvas'),ctx=canvas.getContext('2d');
                          canvas.width=img.width;canvas.height=img.height;ctx.drawImage(img,0,0);
                          const pixels=ctx.getImageData(0,0,img.width,img.height).data;
                          let n=0, light=0;
                          for(let i=0;i<pixels.length;i+=4){
                            const v=.2126*pixels[i]+.7152*pixels[i+1]+.0722*pixels[i+2];
                            if(v<128)n++;
                            if(v>200)light++;
                          }
                          return [n,light].map(v=>v/(img.width*img.height));
                        }""",
                            png,
                        )
                        # The Mac draws Blueprint on blue paper. E-ink keeps it white.
                        if wide and theme == "blueprint" and width >= 800:
                            assert light > 0.02, (tag, light)
                        else:
                            assert dark < 0.15, (tag, dark)
            if (
                wide
                and height <= 605
                and width >= 800
                and theme not in ("shelf", "type")
            ):
                short_editing(page, theme)
    page.evaluate(
        "fallback.remove();delete window.lookEvents;state=beforeLooks;save=beforeSave;rows();tick()"
    )


def hosted(engine, handler):
    with (
        tempfile.TemporaryDirectory() as temp,
        patch.object(pairing, "ROOT", Path(temp)),
        patch.object(desk, "settings", {}),
        patch.object(desk, "clock", return_value={"epoch": 1798728120, "offset": 0}),
        desk.ThreadingHTTPServer(("127.0.0.1", 0), handler) as server,
    ):
        threading.Thread(target=server.serve_forever, daemon=True).start()
        browser = engine.launch()
        page = browser.new_page(viewport={"width": 600, "height": 800})
        page.set_default_timeout(30000)
        errors = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.goto(f"http://127.0.0.1:{server.server_port}", wait_until="networkidle")
        old = page.evaluate("document.documentElement.hasAttribute('data-legacy')")
        assert old == (handler is OldDesk)
        if old:
            assert page.evaluate("getComputedStyle(el('watch')).display") != "flex"
            if engine.name == "chromium":
                illustrated_taps(browser, page.url)
            illustrated_space(browser, page.url)
            illustrated_changes(browser, page.url)
            drawn_notes(browser, page.url)
            illustrated_desks(page)
        narrow_desks(page)
        for check in (library, pickers, views, quiet_screen, short_layout, writing):
            check(page)
        every_line_fits(page)
        levels(page)
        own_quotes(page)
        exact(page)
        open_work(page)
        ink(page)
        subjects(page)
        beside(page)
        quote_bar(page)
        long_quotes(page)
        touch_and_contrast(page)
        welcome_keyboard(page)
        assert not errors, errors
        browser.close()
        server.shutdown()


def apps(engine, desktop, layout=""):
    with tempfile.TemporaryDirectory() as temp:
        binary = Path(temp) / "pilot"
        build = [sys.executable, "kindle/offline/build.py", binary]
        subprocess.run(build + ["--desktop"] * desktop, check=True)
        flags = ["-supervised", "-isolated-port", "-create", "-store"]
        with subprocess.Popen(
            [binary, *flags, Path(temp) / "desk"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        ) as process:
            browser = engine.launch()
            try:
                size = (1040, 720) if layout == "wide" else (600, 800)
                page = browser.new_page(
                    viewport=dict(zip(("width", "height"), size, strict=True))
                )
                page.set_default_timeout(30000)
                if layout:
                    page.add_init_script(f"window.deskLayout = '{layout}'")
                errors = []
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.goto(process.stdout.readline().strip())
                expect(page.locator("#connect")).to_have_text("Saved here")
                pickers(page, hosted=False)
                expect(page.locator("#connect")).to_have_text("Saved here")
                picture(page, temp)
                late_picture(page)
                picture_limit(page)
                after_midnight(page)
                # The matrix sets impossible timers. Keep them off the disk.
                page.evaluate("readerDesk.save=()=>{}")
                if layout:
                    assert page.evaluate("document.body.dataset.layout") == layout
                # A remote change invalidates the clock even within one minute.
                assert page.evaluate("""() => {
                  const before = {...state}, real = now;
                  const at = real(); now = () => at;
                  Object.assign(state,{view:'clock',quote:'mine',end:0,left:0,rest:false,
                    myQuotes:[{id:'one',text:'Private line'}]});
                  openView(); finished = true; shown.key = ''; renderView();
                  const box = el('viewBox'), done = box.textContent.includes('Focus done');
                  state.rest = true; state.left = 300; renderView();
                  const reset = !box.textContent.includes('done') && box.textContent.includes('Private line');
                  state.myQuotes = []; renderView();
                  const gone = !box.textContent.includes('Private line');
                  closeView(); state = before; now = real;
                  return done && reset && gone;
                }""")
                if layout != "kindle":
                    illustrated_desks(page, layout == "wide")
                views(page, layout)
                if layout == "wide":
                    wide_focus(page)
                page.reload()
                expect(page.locator("#connect")).to_have_text("Saved here")
                assert not errors, errors
            finally:
                browser.close()
                process.stdin.close()
                assert process.wait(timeout=10) == 0


def test_views():
    with sync_playwright() as playwright:
        ran = []
        for engine in (playwright.chromium, playwright.webkit):
            if (
                engine is playwright.webkit
                and not Path(engine.executable_path).exists()
            ):
                print("WebKit is not installed for Playwright. Skipped.")
                continue
            for handler in (desk.Desk, OldDesk):
                hosted(engine, handler)
            apps(engine, False)
            for layout in ("wide", "kindle"):
                apps(engine, True, layout)
            ran.append(engine.name)
        print("Views, wallpapers and quotes passed in", " and ".join(ran))


if __name__ == "__main__":
    test_views()
