"""Check the native layout in a disposable helper without touching a regular desk."""

import itertools
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


def test_desktop():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        binary = Path(tmp) / "pilot"
        subprocess.run(
            [sys.executable, "kindle/offline/build.py", binary, "--desktop"], check=True
        )
        with subprocess.Popen(
            [
                binary,
                "-supervised",
                "-isolated-port",
                "-create",
                "-store",
                Path(tmp) / "desk",
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        ) as proc:
            try:
                url = proc.stdout.readline().strip()
                assert url.startswith("http://127.0.0.1:") and urlsplit(url).port
                shells = sorted(
                    (Path.home() / "Library/Caches/ms-playwright").glob(
                        "chromium_headless_shell-*/*/chrome-headless-shell"
                    )
                )
                browser = pw.chromium.launch(
                    executable_path=str(shells[-1]) if shells else None
                )
                page = browser.new_page(viewport={"width": 1040, "height": 720})
                page.add_init_script("window.deskLayout = 'wide'")
                errors = []
                origins = set()
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.on("request", lambda req: origins.add(urlsplit(req.url).netloc))
                page.goto(url)
                page.set_default_timeout(30000)
                saved = page.locator("#connect")
                expect(saved).to_have_text("Saved here")
                page.click(".row button + button")
                page.fill("#task", "Read the first page")
                page.press("#task", "Enter")
                page.click("#start")
                end = page.evaluate("state.end")
                assert end
                page.click(".row:nth-child(2) button + button")
                page.fill("#task", "A draft kept during layout changes")
                for index in [2, 3, 1]:
                    page.click("#faces")
                    page.click(f"#rotationOptions button:nth-child({index})")
                    expect(page.locator("#task")).to_have_value(
                        "A draft kept during layout changes"
                    )
                    assert page.evaluate("state.end") == end
                    assert (
                        page.evaluate(
                            "getComputedStyle(document.querySelector('#frame')).transform"
                        )
                        == "none"
                    )
                expect(saved).to_have_text("Saved here")
                page.reload()
                expect(saved).to_have_text("Saved here")
                assert page.evaluate("state.end") == end
                page.click(".row:nth-child(2) button + button")
                expect(page.locator("#task")).to_have_value(
                    "A draft kept during layout changes"
                )
                page.click("#edit button[type=button]")
                page.click("#start")
                assert page.evaluate("!state.end")
                expect(page.locator("#remaining")).to_have_text(
                    re.compile(r"^\d{2}:\d{2}$")
                )
                page.click("#faces")
                page.click("#daylightSetup")
                page.fill("#sunLatitude", "91")
                page.fill("#sunLongitude", "-0.12")
                page.click("#applyDaylight")
                expect(page.locator("#solarStatus")).to_contain_text("latitude")
                assert page.evaluate("!state.solar")
                page.fill("#sunLatitude", "51.51")
                expect(page.locator("#solarStatus")).to_contain_text("Sunrise")
                expect(page.locator("#applyDaylight")).to_be_in_viewport(ratio=1)
                page.click("#applyDaylight")
                expect(saved).to_have_text("Saved here")
                page.reload()
                expect(saved).to_have_text("Saved here")
                assert page.evaluate("state.solar") == [515, -1]
                expect(page.locator("#rise")).to_have_text(
                    re.compile(r"Sunrise \d+:\d\d [AP]M")
                )
                assert page.evaluate("""()=>{
                    const at = solarTimes("2026-06-21",[515,-1],()=>3600000);
                    return at[0]>278 && at[0]<289 && at[1]>1275 && at[1]<1288;
                }""")
                assert page.evaluate(
                    'solarTimes("2028-02-29",[0,0],()=>0).every(Number.isFinite)'
                )
                assert page.evaluate('solarTimes("2026-12-21",[890,0],()=>0)') == [
                    None,
                    None,
                ]
                for width, height in [(1040, 720), (860, 605), (660, 940), (1280, 800)]:
                    page.set_viewport_size({"width": width, "height": height})
                    for theme in ["quiet", "clean", "press", "pixel", "auto"]:
                        for face in ["digital", "analogue", "both"]:
                            for rotation in ["portrait", "left", "right"]:
                                failed = page.evaluate(
                                    """([theme,face,rotation])=>{
                                    Object.assign(state,{theme,face,rotation});tick();
                                    const frame=document.querySelector('#frame');
                                    if(frame.scrollWidth>innerWidth+1)return 'width';
                                    if(innerWidth>=800&&frame.scrollHeight>innerHeight+1)return 'height';
                                    for(const id of ['faces','theme','display','start','due','minutes','planning','agenda','peerSync']){
                                      const b=document.getElementById(id),r=b.getBoundingClientRect();
                                      if(!r.width||r.height<44||r.left<0||r.right>innerWidth+1)return id;
                                      if(innerWidth>=800&&!b.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)))return id+' covered';
                                    }
                                    return '';
                                }""",
                                    [theme, face, rotation],
                                )
                                assert not failed, (
                                    width,
                                    height,
                                    theme,
                                    face,
                                    rotation,
                                    failed,
                                )
                # The calendar under the priorities must not push the last row away.
                kept = page.evaluate(
                    "JSON.stringify([state.slot,state.events,state.rotation])"
                )
                page.evaluate("""()=>{state.slot='calendar';state.rotation='portrait';
                    state.events=['09:00','13:00','18:00'].map((time,i)=>({id:String(i+1).repeat(32),time:offset(1)+'T'+time,title:'A plan with a rather long name '+i}));
                    rows();update();tick()}""")
                expect(page.locator("#soonList p")).to_have_count(3)
                for width, height in [
                    (1040, 720),
                    (860, 605),
                    (1280, 800),
                    (1440, 900),
                ]:
                    page.set_viewport_size({"width": width, "height": height})
                    for theme in [
                        "quiet",
                        "clean",
                        "press",
                        "pixel",
                        "auto",
                        "shelf",
                        "type",
                        "blueprint",
                        "botanical",
                        "month",
                    ]:
                        for rotation in ["portrait", "right"]:
                            hidden = page.evaluate(
                                """([theme,rotation])=>{Object.assign(state,{theme,rotation});update();tick();
                                return [...document.querySelectorAll('#home nav button, #soon button')].filter(b=>{
                                  const r=b.getBoundingClientRect();return r.height&&(r.height<44||r.bottom>innerHeight||!b.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)))}).map(b=>b.textContent)}""",
                                [theme, rotation],
                            )
                            assert not hidden, (width, height, theme, rotation, hidden)
                # Closing the calendar returns to the button that is on show.
                for theme, button in [
                    ("quiet", "#soon button:last-child"),
                    ("press", "#soon button:last-child"),
                    ("clean", "#soon button:last-child"),
                    ("pixel", "#agenda"),
                ]:
                    page.evaluate(
                        "theme=>{state.theme=theme;state.rotation='portrait';update();tick()}",
                        theme,
                    )
                    page.click(button)
                    expect(page.locator("#schedule")).to_be_visible()
                    page.click("#panel > button")
                    expect(page.locator(button)).to_be_focused()
                # Nor may one long title in the Calendar button itself.
                page.evaluate("""()=>{delete state.slot;state.events=[{id:'9'.repeat(32),time:offset(1)+'T09:00',title:'Weekly product and engineering roadmap review with everyone'}];
                    rows();update();tick()}""")
                for width, height in [
                    (1040, 720),
                    (1040, 692),
                    (800, 572),
                    (860, 605),
                    (1280, 800),
                ]:
                    page.set_viewport_size({"width": width, "height": height})
                    for theme in [
                        "quiet",
                        "clean",
                        "press",
                        "pixel",
                        "auto",
                        "shelf",
                        "type",
                        "blueprint",
                        "botanical",
                        "month",
                    ]:
                        for rotation in ["portrait", "right"]:
                            low = page.evaluate(
                                """([theme,rotation])=>{Object.assign(state,{theme,rotation});update();tick();
                                return [...document.querySelectorAll('#home nav button')].filter(b=>{const r=b.getBoundingClientRect();
                                  return r.height&&r.bottom>innerHeight+1}).map(b=>b.id+' '+Math.round(b.getBoundingClientRect().bottom-innerHeight))}""",
                                [theme, rotation],
                            )
                            assert not low, (width, height, theme, rotation, low)
                page.set_viewport_size({"width": 1440, "height": 900})
                page.evaluate(
                    "kept=>{[state.slot,state.events,state.rotation]=JSON.parse(kept);if(!state.slot)delete state.slot;rows();update();tick()}",
                    kept,
                )
                # The Productivity quote is a card like the others, without a stripe.
                assert page.evaluate("""()=>{
                    state.theme='clean';tick();
                    const c=getComputedStyle(el('message'));
                    return ['Top','Right','Bottom'].every(s=>
                      c['border'+s+'Width']===c.borderLeftWidth &&
                      c['border'+s+'Color']===c.borderLeftColor);
                }""")
                for key in ["due", "planning", "minutes", "agenda", "theme", "faces"]:
                    page.click("#" + key)
                    expect(page.locator("#panel")).to_be_visible()
                    page.click("#panel > button")
                    expect(page.locator("#home")).to_be_visible()
                    expect(page.locator("#" + key)).to_be_focused()
                for width, height in [(660, 940), (860, 605), (1040, 720)]:
                    page.set_viewport_size({"width": width, "height": height})
                    for theme in [
                        "quiet",
                        "press",
                        "clean",
                        "pixel",
                        "shelf",
                        "type",
                        "blueprint",
                        "botanical",
                        "month",
                        "auto",
                    ]:
                        page.click("#theme")
                        expect(page.locator("#choices .pv")).to_have_count(10)
                        page.locator("#choices button").filter(
                            has=page.locator(".pv-" + theme)
                        ).click()
                        assert page.evaluate("state.theme") == theme
                        page.click("#faces")
                        expect(page.locator("#faceOptions .mini")).to_have_count(3)
                        expect(page.locator("#rotationOptions .mini")).to_have_count(3)
                        drawn = page.evaluate("illustrated(state.theme)")
                        expect(page.locator(".drawnNote")).to_have_count(2)
                        for note in page.locator(".drawnNote").all():
                            assert note.is_visible() == drawn, theme
                        page.get_by_role("button", name="Combined", exact=True).click()
                        expect(page.locator("#faceOptions .mini")).to_have_count(3)
                        assert page.evaluate("el('frame').scrollWidth<=innerWidth")
                        page.click("#panel > button")
                page.click("#due")
                page.click("#reveal")
                expect(page.locator("#answer")).to_be_focused()
                page.click("#grade button")
                page.click("#panel > button")
                expect(page.locator("#due")).to_be_focused()
                page.click("#minutes")
                expect(page.locator("#bars .track")).to_have_count(0)
                page.evaluate("""()=>{
                    const saved=state.history;
                    state.history={[offset(-3)]:10,[day()]:5};
                    week();
                    state.history=saved;
                }""")
                expect(page.locator("#bars .amount")).to_have_text(["10 min", "5 min"])
                expect(page.locator("#bars .today")).to_have_count(1)
                page.evaluate("""()=>{
                    const saved=state.history;
                    state.history={};
                    for(let i=0;i<7;i++) state.history[offset(-i)]=i+1;
                    week();
                    state.history=saved;
                }""")
                expect(page.locator("#bars .track")).to_have_count(7)
                page.click("#panel > button")
                page.click("#agenda")
                page.fill("#when", page.evaluate("offset(1)"))
                page.fill("#hour", "18:00")
                page.fill("#title", "Synthetic calendar check")
                page.click("#event button")
                page.click("#agenda")
                page.fill("#when", page.evaluate("offset(1)"))
                page.fill("#hour", "08:00")
                page.fill("#title", "Earlier calendar check")
                page.click("#event button")
                expect(page.locator("#connect")).to_have_text("Saved here")
                page.click("#agenda")
                expect(page.locator("#events .title")).to_have_text(
                    ["Earlier calendar check", "Synthetic calendar check"]
                )
                page.get_by_role(
                    "button", name="Remove Earlier calendar check"
                ).dblclick()
                expect(page.locator("#connect")).to_have_text("Saved here")
                assert page.evaluate("state.events.map(e=>e.title)") == [
                    "Synthetic calendar check"
                ]
                page.get_by_role(
                    "button", name="Remove Synthetic calendar check"
                ).dblclick()
                expect(page.locator("#events")).to_have_text(
                    "You have not added any events."
                )
                page.click("#panel > button")
                expect(page.locator("#agenda")).to_be_focused()
                page.click("#faces")
                page.click("#daylightSetup")
                page.click("#clearDaylight")
                expect(saved).to_have_text("Saved here")
                page.reload()
                expect(saved).to_have_text("Saved here")
                assert page.evaluate("!state.solar")
                # Drawn digits keep their words, and every design draws its own.
                page.evaluate("page('home');deskLook.layout('wide')")
                seen = set()
                for digits in ["plain", "flip", "segment", "pixel"]:
                    page.evaluate(
                        """d=>{const at=new Date(day()+'T14:10:00Z');window.now=()=>at;
                        Object.assign(state,{digits:d,format:'12',theme:'pixel'});tick()}""",
                        digits,
                    )
                    assert page.get_attribute("#deskTime", "aria-label") == "2:10 PM"
                    assert page.locator("#deskTime svg").count() == (digits != "plain")
                    if digits == "flip":
                        cards = page.locator("#deskTime svg text").all_text_contents()
                        assert cards == ["0", "2", "1", "0"]
                    seen.add(page.inner_html("#deskTime"))
                assert len(seen) == 4
                # Blueprint has white ink, so the numbers on its white cards are blue.
                blue = page.evaluate(
                    """()=>{Object.assign(state,{digits:'flip',theme:'blueprint'});tick();
                    return getComputedStyle(document.querySelector('#clock svg text')).fill}"""
                )
                assert blue == "rgb(23, 74, 128)"
                for theme in ["blueprint", "pixel"]:
                    chosen = page.evaluate(
                        """t=>{state.theme=t;tick();page('watches');
                        const ink=getComputedStyle(document.querySelector('.pick.art .selected .digitArt text')).fill;
                        page('home');return ink}""",
                        theme,
                    )
                    assert chosen == "rgb(255, 255, 255)", theme
                # A wallpaper's plaque keeps black cards with white numbers.
                plaque = page.evaluate(
                    """()=>{const box=document.createElement('div');box.className='viewPlaque';
                    box.innerHTML=document.querySelector('#deskTime').innerHTML;state.theme='blueprint';tick();
                    document.body.appendChild(box);const ink=getComputedStyle(box.querySelector('svg text')).fill;
                    box.remove();return ink}"""
                )
                assert plaque == "rgb(255, 255, 255)"
                # A page button that cannot be used can still be read.
                worn = page.evaluate(
                    """()=>{state.theme='blueprint';tick();wallpapers();
                    const b=document.querySelector('.turn button:disabled'), c=getComputedStyle(b);
                    let paper=b,bg;do{bg=getComputedStyle(paper).backgroundColor.match(/[\\d.]+/g).map(Number);paper=paper.parentElement}while(bg[3]===0&&paper);
                    const lum=v=>v.slice(0,3).map(x=>(x/=255)<=.04045?x/12.92:Math.pow((x+.055)/1.055,2.4)).reduce((n,x,i)=>n+x*[.2126,.7152,.0722][i],0);
                    const ink=c.color.match(/[\\d.]+/g).map(Number).slice(0,3).map((x,i)=>x*c.opacity+bg[i]*(1-c.opacity));
                    const [a,d]=[lum(ink),lum(bg)].sort((x,y)=>y-x);page('home');return (a+.05)/(d+.05)}"""
                )
                assert worn >= 4.5, worn
                # Short windows keep the bottom row, even with four long priorities.
                page.evaluate("window.keptSave=save;save=()=>{}")
                for width, height in [(860, 605), (800, 600), (1040, 720)]:
                    page.set_viewport_size({"width": width, "height": height})
                    for theme, slot in itertools.product(
                        ["quiet", "press", "clean", "pixel", "auto"],
                        ["timer", "calendar"],
                    ):
                        low = page.evaluate(
                            """([theme,slot])=>{
                          Object.assign(state,{theme,slot,quote:'off',face:'both',rotation:'portrait',tasks:Array(4).fill('W'.repeat(56)),
                            events:[1,2,3].map(i=>({id:String(i).repeat(32),time:offset(1)+'T1'+i+':00',title:'Study group'}))});
                          rows();tick();
                          return Math.max(...[...document.querySelectorAll('#home button')].map(b=>b.getBoundingClientRect().bottom))-innerHeight;
                        }""",
                            [theme, slot],
                        )
                        assert low <= 1, (width, height, theme, slot, low)
                # An old calendar still says so in the shortest list.
                page.set_viewport_size({"width": 860, "height": 605})
                for theme, note in itertools.product(
                    ["quiet", "press", "clean"],
                    ["Calendar last updated Monday", "Calendar access is off"],
                ):
                    page.evaluate(
                        """([theme,note])=>{const kept=readerDesk.agenda;
                        window.freshAgenda=window.freshAgenda||kept;
                        readerDesk.agenda=Object.assign({},freshAgenda,{old:()=>note});
                        Object.assign(state,{theme,slot:'calendar'});rows();tick()}""",
                        [theme, note],
                    )
                    expect(page.locator("#soonList .soonNote")).to_have_text(note)
                    expect(page.locator("#soonList .soonNote")).to_be_in_viewport(
                        ratio=1
                    )
                    first = page.locator("#soonList p").first
                    expect(first).to_contain_text("Study group")
                    expect(first).to_be_in_viewport(ratio=1)
                    expect(page.locator("#soonList .soonExtra")).to_be_hidden()
                page.evaluate("readerDesk.agenda=freshAgenda;tick()")
                # Busy times stay on the desk while the list shows the next events.
                page.set_viewport_size({"width": 1040, "height": 720})
                for theme in ["quiet", "press", "clean"]:
                    page.evaluate(
                        """theme=>{const t=Math.floor(deskEpoch()/1000);
                      Object.assign(state,{theme,slot:'calendar',events:[]});connected=true;
                      busy={status:'ok',source:'Calendar',checked:t,asof:t,until:t+7200,intervals:[[t,t+600]]};tick()}""",
                        theme,
                    )
                    expect(page.locator("#agenda")).to_contain_text("Busy")
                    expect(page.locator("#agenda")).to_be_in_viewport(ratio=1)
                page.evaluate("connected=false;busy=null;tick()")
                expect(page.locator("#agenda")).to_be_hidden()
                # A smaller window never leaves the field in use out of sight.
                for before, after in [
                    ((1040, 720), (860, 605)),
                    ((860, 605), (600, 560)),
                ]:
                    page.set_viewport_size(dict(zip(("width", "height"), before)))
                    page.evaluate("page('home');schedule();el('title').focus()")
                    page.set_viewport_size(dict(zip(("width", "height"), after)))
                    expect(page.locator("#title")).to_be_focused()
                    expect(page.locator("#title")).to_be_in_viewport(ratio=1)
                page.evaluate("page('home');save=keptSave")
                page.set_viewport_size({"width": 1040, "height": 720})
                # Every dial shows its hands in every theme.
                for theme in ["pixel", "quiet", "press", "clean"]:
                    for dial in [
                        "classic",
                        "numbers",
                        "roman",
                        "railway",
                        "dots",
                        "minimal",
                        "night",
                    ]:
                        page.evaluate(
                            "v=>{Object.assign(state,v,{face:'both'});tick()}",
                            {"theme": theme, "dial": dial},
                        )
                        assert page.evaluate("""()=>['shortHand','longHand'].every(id=>{
                          for(let e=el(id);e&&e.id!=='dial';e=e.parentElement)if(getComputedStyle(e).opacity==='0')return false;
                          return el(id).getBoundingClientRect().height>0})"""), (
                            theme,
                            dial,
                        )
                # The app passes on the macOS choice for less transparency.
                glass = "()=>{state.theme='pixel';tick();return getComputedStyle(document.body).getPropertyValue('--glass')}"
                # Set the browser's own copy of that choice too. GitHub's Macs have it on.
                # Only Chromium lets a test do that. WebKit keeps the plain check.
                chromium = browser.browser_type.name == "chromium"
                if chromium:
                    media = page.context.new_cdp_session(page)
                for choice in ["reduce", "no-preference"] if chromium else []:
                    media.send(
                        "Emulation.setEmulatedMedia",
                        {
                            "features": [
                                {
                                    "name": "prefers-reduced-transparency",
                                    "value": choice,
                                }
                            ]
                        },
                    )
                    assert ("gradient" in page.evaluate(glass)) == (choice != "reduce")
                assert "gradient" in page.evaluate(glass)
                page.evaluate("document.documentElement.setAttribute('data-solid','')")
                assert "gradient" not in page.evaluate(glass)
                # And for more contrast: strong lines and no pale words, in every theme.
                page.evaluate("document.documentElement.removeAttribute('data-solid')")
                strength = """()=>{
                  const c=document.createElement('canvas').getContext('2d',{willReadFrequently:true});
                  const rgb=(v,under)=>{c.fillStyle=under||'#000';c.fillRect(0,0,1,1);c.fillStyle=v;c.fillRect(0,0,1,1);return [...c.getImageData(0,0,1,1).data].slice(0,3)};
                  const light=p=>p.map(x=>{x/=255;return x<=.04045?x/12.92:((x+.055)/1.055)**2.4}).reduce((s,x,i)=>s+x*[.2126,.7152,.0722][i],0);
                  const ratio=(a,b)=>{const [x,y]=[light(a),light(b)].sort((p,q)=>q-p);return (x+.05)/(y+.05)};
                  const probe=document.body.appendChild(document.createElement('i'));
                  const of=v=>{probe.style.color='var('+v+')';return getComputedStyle(probe).color};
                  const sheet=rgb(of('--sheet')),css=v=>rgb(v,`rgb(${sheet})`);
                  const got=[ratio(css(of('--mid')),sheet),ratio(css(of('--line')),sheet)];
                  probe.remove();return got}"""
                weak = {}
                for on in [False, True]:
                    page.evaluate(
                        "v=>document.documentElement.toggleAttribute('data-contrast',v)",
                        on,
                    )
                    for theme in [
                        "pixel",
                        "auto",
                        "quiet",
                        "press",
                        "clean",
                        "shelf",
                        "type",
                        "blueprint",
                        "botanical",
                        "month",
                    ]:
                        page.evaluate("v=>{state.theme=v;tick()}", theme)
                        text, line = page.evaluate(strength)
                        if on and (text < 7 or line < 3):
                            weak[theme] = (text, line)
                assert not weak, weak
                assert "gradient" not in page.evaluate(glass)
                page.evaluate(
                    "document.documentElement.removeAttribute('data-contrast')"
                )
                assert not errors, errors
                assert origins == {urlsplit(url).netloc}
                browser.close()
            finally:
                proc.stdin.close()
                assert proc.wait(timeout=10) == 0


if __name__ == "__main__":
    test_desktop()
    print(
        "180 desktop layouts, navigation, timer and draft across resize and reload passed"
    )
