"""The panel that the reader pulls down from the top of the desk."""

import os
import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_parity import opened, server

SHOTS = os.environ.get("PULL_SHOTS")
# A light that answers a little later, as the Kindle does.
# It counts the questions still open and the looks at the glass already answered.
SETUP = """()=>{window.lamp=4;window.asked=[];window.waiting=0;window.seen=0;
  window.pull=deskPull((v,done)=>{asked.push(v);waiting++;setTimeout(()=>{if(window.dark)done(503);else{if(v!=='')lamp=Number(v);done(200,{light:lamp})}waiting--},20)},()=>window.left=true,
    done=>{window.looks=(window.looks||0)+1;setTimeout(()=>{window.noGlass?done(404):done(200,window.glass||{x:0,y:0,down:false,seen:false});seen++},5)});
  pull.battery(83)}"""
# Fingers as the old engine reports them, at a distance from the page's own top.
DRAG = """([from,to])=>{const t=state.rotation,p=y=>t==='left'?{clientX:y,clientY:300}:t==='right'?{clientX:innerWidth-y,clientY:300}:{clientX:300,clientY:y};
  const fire=(name,y)=>{const e=new Event(name,{bubbles:true,cancelable:true});e.touches=name==='touchend'?[]:[p(y)];e.changedTouches=[p(y)];document.body.dispatchEvent(e)};
  fire('touchstart',from);fire('touchmove',(from+to)/2);fire('touchend',to)}"""

TOUCH = """()=>{const e=new Event('touchstart',{bubbles:true});e.touches=[{clientX:300,clientY:300}];document.body.dispatchEvent(e);
  const f=new Event('touchend',{bubbles:true});f.touches=[];f.changedTouches=[{clientX:300,clientY:300}];document.body.dispatchEvent(f)}"""

# The real Kindle's swipe: one wheel event, given as distance from the top and direction.
WHEEL = """([at,down,text])=>{const t=document.body.hasAttribute('data-writing')?'':state.rotation,e=new Event('mousewheel',{bubbles:true,cancelable:true});
  Object.assign(e,t==='left'?{clientX:at,clientY:300,wheelDeltaX:down,wheelDeltaY:0}:t==='right'?{clientX:innerWidth-at,clientY:300,wheelDeltaX:-down,wheelDeltaY:0}:{clientX:300,clientY:at,wheelDeltaX:0,wheelDeltaY:down});
  let on=document.elementFromPoint(e.clientX,Math.min(e.clientY,innerHeight-1))||document.body;
  if(text){on=document.createTreeWalker(on,4).nextNode();if(!on)throw Error('no text here')}
  on.dispatchEvent(e)}"""


def calm(page):
    """Wait until the light has answered everything, however slow the machine."""
    page.wait_for_function("()=>waiting===0")


def glance(page, script):
    """Run a script that looks at the glass, and wait for what it saw."""
    before = page.evaluate("seen")
    page.evaluate(script)
    page.wait_for_function("n=>seen>n", arg=before)
    calm(page)


def swipe_then(page, span, late):
    """Swipe, and click in the same breath, so that no pause can come between."""
    page.evaluate(f"span=>{{({DRAG})(span);{late}}}", span)


def test_pull():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        tmp, errors = Path(tmp), []
        subprocess.run(
            [sys.executable, "kindle/offline/build.py", tmp / "page"], check=True
        )
        browser = pw.chromium.launch()
        with server(tmp / "page", tmp / "desk", create=True) as url:
            page = opened(browser, url, "window.deskLegacy=true", errors, old=True)
            page.evaluate(SETUP)
            # The old engine rings whatever a script focuses. On a touch screen
            # that left a dotted box around the priority after Save or Cancel.
            page.evaluate("""()=>{const old=new CSSStyleSheet();old.replaceSync(':focus{outline:1px dotted}');
              document.adoptedStyleSheets=[old]}""")
            for name in ["Save", "Cancel"]:
                page.evaluate("openPriority(0,'Read')")
                page.locator("#edit button", has_text=name).click()
                expect(page.locator("#edit")).to_be_hidden()
                ring = "(()=>{const x=document.activeElement;return [x.parentNode.className,getComputedStyle(x).outlineStyle]})()"
                assert page.evaluate(ring) == ["row", "none"], (
                    name,
                    page.evaluate(ring),
                )
            page.evaluate("state.tasks[0]='';save();rows()")
            box, level = page.locator("#pull"), page.locator("#pull .level")
            expect(box).to_be_hidden()
            # A short pull, or one that starts lower down, is not for the panel.
            page.evaluate(DRAG, [10, 40])
            page.evaluate(DRAG, [200, 500])
            expect(box).to_be_hidden()
            for theme in [
                "pixel",
                "quiet",
                "press",
                "clean",
                "auto",
                "shelf",
                "type",
                "blueprint",
                "botanical",
                "month",
            ]:
                for turn in ["portrait", "left", "right"]:
                    page.evaluate(
                        "v=>{Object.assign(state,v);save();rows();update();tick()}",
                        {"theme": theme, "rotation": turn},
                    )
                    page.evaluate(DRAG, [8, 160])
                    expect(level).to_have_text("4 of 24")
                    faults = page.evaluate("""()=>[...document.querySelectorAll('#pull button')].filter(b=>{const r=b.getBoundingClientRect(),
                      long=Math.max(r.width,r.height),short=Math.min(r.width,r.height);
                      return r.left<-1||r.top<-1||r.right>innerWidth+1||r.bottom>innerHeight+1||long<44||short<30||
                        document.elementFromPoint(r.left+r.width/2,r.top+r.height/2)!==b}).map(b=>[b.textContent,b.className,JSON.stringify(b.getBoundingClientRect())])""")
                    assert not faults, (theme, turn, faults)
                    if SHOTS:
                        page.screenshot(path=f"{SHOTS}/pull-{theme}-{turn}.png")
                    page.evaluate(DRAG, [150, 20])
                    expect(box).to_be_hidden()
                    # Ordinary scrolling stays with the page.
                    page.evaluate(WHEEL, [300, 120])
                    expect(box).to_be_hidden()
                    page.evaluate(WHEEL, [80, -120])
                    expect(box).to_be_hidden()
                    page.evaluate(WHEEL, [79, 120])
                    expect(level).to_have_text("4 of 24")
                    page.evaluate(WHEEL, [300, -120])
                    expect(box).to_be_hidden()
            page.evaluate(
                "()=>{Object.assign(state,{theme:'pixel',rotation:'portrait'});save();rows();update();tick()}"
            )
            page.wait_for_timeout(650)
            # Every priority has the same size, however long one of them is.
            sizes = "()=>[...new Set([...document.querySelectorAll('#rows .mark + button')].map(b=>getComputedStyle(b).fontSize))]"
            for theme in [
                "pixel",
                "quiet",
                "press",
                "clean",
                "auto",
                "shelf",
                "type",
                "blueprint",
                "botanical",
                "month",
            ]:
                for turn in ["portrait", "left"]:
                    page.evaluate(
                        """([theme,rotation])=>{window.keep=window.keep||state.tasks;Object.assign(state,{theme,rotation,
                      tasks:['Short one','Finish the elective reading, notes and design plan','','Go out']});rows();update();tick();}""",
                        [theme, turn],
                    )
                    assert len(page.evaluate(sizes)) == 1, (
                        theme,
                        turn,
                        page.evaluate(sizes),
                    )
            page.evaluate(
                "()=>{state.tasks=keep;state.theme='pixel';state.rotation='portrait';rows();update();tick()}"
            )
            # The date opens it too, for anyone who does not know the swipe.
            page.click("#date")
            expect(page.locator("#pull .power")).to_have_text("Battery 83%")
            page.click("#pull .step >> nth=1")
            expect(level).to_have_text("6 of 24")
            # A level set elsewhere moves to the next cell, never by less.
            for start, nth, end in [
                (5, 1, "6 of 24"),
                (5, 0, "4 of 24"),
                (24, 1, "24 of 24"),
                (1, 0, "Off"),
            ]:
                calm(page)
                page.keyboard.press("Escape")
                page.evaluate("v=>{lamp=v}", start)
                page.click("#date")
                expect(level).to_have_text(f"{start} of 24")
                page.click(f"#pull .step >> nth={nth}")
                expect(level).to_have_text(end)
                calm(page)
                assert page.evaluate("lamp") == (
                    0 if end == "Off" else int(end.split()[0])
                )
            page.click("#pull .cell >> nth=8")
            expect(level).to_have_text("16 of 24")
            assert page.locator("#pull .cell.on").count() == 9
            # Quick taps end where the last one pointed.
            page.evaluate(
                "()=>{const c=document.querySelectorAll('#pull .cell');c[12].click();c[3].click()}"
            )
            calm(page)
            page.wait_for_timeout(120)  # An older tap must not come back later.
            expect(level).to_have_text("6 of 24")
            assert (
                page.evaluate("lamp") == 6
                and page.evaluate("asked[asked.length-1]") == "6"
            )
            page.click("#pull .cell >> nth=0")
            expect(level).to_have_text("Off")
            page.click("#pull .step >> nth=0")
            expect(level).to_have_text("Off")
            page.evaluate("()=>{window.dark=true}")
            page.click("#pull .step >> nth=1")
            expect(level).to_have_text("Not available")
            page.evaluate("()=>{window.dark=false}")
            page.keyboard.press("Escape")
            # The bar follows a finger, whichever way the desk is turned.
            for turn in ["portrait", "left", "right"]:
                page.evaluate(
                    "v=>{state.rotation=v;save();update();tick();lamp=4;glass=null}",
                    turn,
                )
                page.click("#date")
                expect(level).to_have_text("4 of 24")
                on = "([cell,down])=>{const r=document.querySelectorAll('#pull .cell')[cell].getBoundingClientRect();window.glass={x:(r.left+r.width/2)/innerWidth,y:(r.top+r.height/2)/innerHeight,down,seen:true}}"
                sideways = """()=>{const e=new Event('mousewheel',{bubbles:true,cancelable:true}),side=state.rotation==='portrait';
                  Object.assign(e,{clientX:1,clientY:1,wheelDeltaX:side?120:0,wheelDeltaY:side?0:120});document.querySelectorAll('#pull .cell')[3].dispatchEvent(e)}"""
                page.evaluate(on, [3, True])
                page.evaluate(sideways)
                for cell in [3, 7, 12, 1, 9]:
                    page.evaluate(on, [cell, True])
                    expect(level).to_have_text(f"{cell * 2} of 24")
                # Past the end stays at the end, and lifting stops it.
                page.evaluate(
                    "r=>{const t=state.rotation;glass={x:t==='portrait'?.99:glass.x,y:t==='left'?.01:t==='right'?.99:glass.y,down:true,seen:true}}"
                )
                expect(level).to_have_text("24 of 24")
                page.evaluate(on, [5, False])
                expect(level).to_have_text("10 of 24")
                calm(page)
                seen = page.evaluate("[looks,lamp]")
                page.wait_for_timeout(150)
                assert page.evaluate("[looks,lamp]") == seen == [seen[0], 10]
                # An untidy tap on + is not a slide to full light.
                page.evaluate(
                    "r=>{const t=state.rotation;glass={x:t==='portrait'?.97:glass.x,y:t==='left'?.03:t==='right'?.97:glass.y,down:false,seen:true}}"
                )
                glance(page, sideways)
                expect(level).to_have_text("10 of 24")
                expect(box).to_be_visible()
                page.keyboard.press("Escape")
            page.evaluate(
                "()=>{state.rotation='portrait';save();update();tick();window.noGlass=true}"
            )
            page.click("#date")
            glance(page, sideways)
            page.click("#pull .cell >> nth=2")
            expect(level).to_have_text("4 of 24")
            # A tap still on its way survives closing and opening the panel.
            page.evaluate("""()=>{const c=document.querySelectorAll('#pull .cell');c[5].click();c[10].click();
              const e=new Event('keydown',{bubbles:true});e.keyCode=27;document.body.dispatchEvent(e);el('date').click()}""")
            calm(page)
            expect(level).to_have_text("20 of 24")
            assert page.evaluate("lamp") == 20
            # A lost lift does not keep the glass busy for good.
            page.evaluate(
                "()=>{window.noGlass=false;glass={x:.5,y:.1,down:true,seen:true}}"
            )
            first = page.evaluate("looks")
            page.evaluate(sideways)
            page.wait_for_timeout(1000)
            early = page.evaluate("looks")
            page.wait_for_function("n=>looks>n", arg=early)
            # It gives up after 100 repeats, however long the machine needs for them.
            page.wait_for_function("n=>looks>=n", arg=first + 101, timeout=60000)
            page.wait_for_timeout(1000)
            assert page.evaluate("looks") == first + 101
            page.evaluate("()=>{lamp=4}")
            # The late click of the opening swipe must not close it again.
            page.keyboard.press("Escape")
            expect(box).to_be_hidden()
            swipe_then(page, [8, 160], "document.querySelector('#rows').click()")
            expect(box).to_be_visible()
            page.wait_for_timeout(650)
            # A tap beside it closes it and does nothing else.
            before = page.evaluate("JSON.stringify([state.done,state.tasks,state.pet])")
            page.mouse.click(300, 620)
            expect(box).to_be_hidden()
            assert (
                page.evaluate("JSON.stringify([state.done,state.tasks,state.pet])")
                == before
            )
            expect(page.locator("#home")).to_be_visible()
            # The late click of a closing swipe must not tick a priority.
            page.evaluate(DRAG, [8, 160])
            swipe_then(page, [150, 20], "document.querySelector('#rows .mark').click()")
            assert (
                page.evaluate("JSON.stringify([state.done,state.tasks,state.pet])")
                == before
            )
            page.wait_for_timeout(650)
            # Closed, it leaves no dialog behind for other sheets to wait on.
            assert (
                page.evaluate("document.querySelectorAll('[role=dialog]').length") == 0
            )
            # On a scrolled page the panel still opens where the reader looks.
            for turn in ["portrait", "left"]:
                page.evaluate(
                    "v=>{state.rotation=v;save();update();tick();page('watches')}", turn
                )
                page.evaluate("()=>{scrollTo(0,400);el('frame').scrollTop=400}")
                assert page.evaluate("pageYOffset+el('frame').scrollTop") > 100
                page.evaluate(DRAG, [8, 160])
                expect(box).to_be_visible()
                assert page.evaluate("""()=>[...document.querySelectorAll('#pull button')].every(b=>{const r=b.getBoundingClientRect();
                  return r.left>=0&&r.top>=0&&r.right<=innerWidth&&r.bottom<=innerHeight})"""), (
                    turn
                )
                page.keyboard.press("Escape")
                page.evaluate("()=>{scrollTo(0,0);page('home')}")
            # One swipe turns most of a page. The browser's own step is 40 pixels.
            where = "()=>pageYOffset+el('frame').scrollTop"
            for turn in ["portrait", "left", "right"]:
                page.evaluate(
                    "v=>{state.rotation=v;save();update();tick();page('watches')}", turn
                )
                tall = page.evaluate(
                    "state.rotation==='portrait'?innerHeight:innerWidth"
                )
                for at, down, least, most in [
                    (500, -120, 0.7, 0.9),
                    (500, 120, 0, 0),
                    (100, -120, 0.7, 0.9),
                    (131, 120, 0, 0),
                ]:
                    page.evaluate(WHEEL, [at, down])
                    assert least * tall <= page.evaluate(where) <= most * tall, (
                        turn,
                        at,
                        down,
                        page.evaluate(where),
                        tall,
                    )
                    expect(box).to_be_hidden()
                # Old WebKit sends the swipe to the text under the finger.
                page.evaluate(WHEEL, [500, -120, True])
                assert page.evaluate(where) >= 0.7 * tall, (turn, "text")
                page.evaluate(WHEEL, [500, 120, True])
                assert page.evaluate(where) == 0, (turn, "text")
                # A sideways swipe is not for the page.
                page.evaluate("""()=>{const e=new Event('mousewheel',{bubbles:true}),side=state.rotation==='portrait';
                  Object.assign(e,{clientX:300,clientY:300,wheelDeltaX:side?-120:0,wheelDeltaY:side?0:-120});el('frame').dispatchEvent(e)}""")
                assert page.evaluate(where) == 0, turn
                # The end of the page and the way back to the desk are both in reach.
                for down in [-120, 120]:
                    for _ in range(12):
                        page.evaluate(WHEEL, [500, down])
                    end = page.evaluate(
                        "()=>{const f=el('frame'),b=document.scrollingElement;return state.rotation==='portrait'?b.scrollHeight-innerHeight:f.scrollHeight-f.clientHeight}"
                    )
                    assert abs(page.evaluate(where) - (end if down < 0 else 0)) <= 1, (
                        turn,
                        down,
                        end,
                    )
                page.evaluate("page('home')")
            # A question over an upright page keeps that page where it is.
            page.evaluate(
                "()=>{state.rotation='portrait';save();update();tick();page('watches')}"
            )
            for mark in ["role=dialog", "id=editConflict"]:
                page.evaluate(
                    """mark=>{const s=document.createElement('div');s.setAttribute(...mark.split('='));s.className='over';s.textContent='Which one?';
                  s.style.cssText='position:fixed;z-index:20;top:0;left:0;width:100%;height:100%;background:white';document.body.appendChild(s)}""",
                    mark,
                )
                page.evaluate(WHEEL, [500, -120, True])
                assert page.evaluate(where) == 0, mark
                page.evaluate("document.querySelector('.over').remove()")
            page.evaluate("page('home')")
            page.evaluate("()=>{state.rotation='left';save();update();tick()}")
            # A long sheet over a hidden desk moves by itself, then hands over.
            page.evaluate("""()=>{const s=document.createElement('div');s.id='sheet';s.style.cssText='position:fixed;top:0;left:0;width:600px;height:500px;overflow:auto';
              s.innerHTML='<p style="height:1200px;margin:0">x</p>';document.body.appendChild(s);el('frame').hidden=true}""")
            for down, top in [(-120, 400), (-120, 700), (120, 300)]:
                page.evaluate(
                    """down=>{const e=new Event('mousewheel',{bubbles:true,cancelable:true});Object.assign(e,{clientX:300,clientY:300,wheelDeltaX:down,wheelDeltaY:0});
                  document.querySelector('#sheet p').dispatchEvent(e)}""",
                    down,
                )
                assert abs(page.evaluate("el('sheet').scrollTop") - top) <= 2, (
                    down,
                    page.evaluate("el('sheet').scrollTop"),
                )
            page.evaluate("()=>{el('sheet').remove();el('frame').hidden=false}")
            # Typing on a turned desk stands the page up, and the swipe with it.
            page.evaluate("document.body.setAttribute('data-writing','edit')")
            page.evaluate(DRAG, [40, 160])
            page.evaluate(
                "()=>{const e=new Event('mousewheel',{bubbles:true});Object.assign(e,{clientX:79,clientY:300,wheelDeltaX:120,wheelDeltaY:0});document.body.dispatchEvent(e)}"
            )
            expect(box).to_be_hidden()
            page.evaluate(
                "()=>{document.body.removeAttribute('data-writing');state.rotation='portrait';save();update();tick()}"
            )
            page.wait_for_timeout(650)
            # A question that hides the desk keeps its first tap.
            page.evaluate(DRAG, [8, 160])
            page.evaluate("""()=>{const b=document.createElement('button');b.id='ask';b.textContent='Keep both';b.onclick=()=>window.kept=true;
              document.body.appendChild(b);el('frame').hidden=true}""")
            page.click("#ask")
            assert page.evaluate("window.kept") is True
            page.evaluate("()=>{el('ask').remove();el('frame').hidden=false}")
            expect(box).to_be_hidden()
            page.wait_for_timeout(650)
            # Full screen views have no header, so only the swipe opens it there.
            page.evaluate("useView('clock')")
            # The late click may land on the panel. It must press nothing there.
            swipe_then(
                page,
                [5, 140],
                "asked.length=0;document.querySelectorAll('#pull button').forEach(b=>b.click())",
            )
            expect(box).to_be_visible()
            assert page.evaluate("asked.length") == 0
            # A finger on the glass is a real tap, however soon it comes.
            page.evaluate(TOUCH)
            page.click("#pull button:has-text('Faces')")
            expect(page.locator("#watches")).to_be_visible()
            expect(box).to_be_hidden()
            page.evaluate(DRAG, [5, 140])
            page.evaluate(TOUCH)
            page.click("#pull button:has-text('Exit desk')")
            assert page.evaluate("window.left") is True
        browser.close()
        assert not errors, errors


if __name__ == "__main__":
    test_pull()
    print("Pull-down panel, brightness, turns and themes passed")
