"""Deterministic watch and rotation checks on an isolated desk."""

import itertools
import os
import tempfile
import threading
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import sync_playwright

import desk
import pairing


def first_run(page):
    assert page.evaluate("state.tasks") == [""] * 4
    assert page.get_by_role("button", name="Add priority 1").is_visible()
    page.tap(".row button + button")
    page.fill("#task", "Read one section")
    page.tap("#edit button")
    page.locator(".mark").first.focus()
    page.keyboard.press("Space")
    assert page.evaluate(
        "document.activeElement === el('rows').querySelector('button')"
    )
    page.tap("#theme")
    assert page.locator("#choices [aria-pressed=false]").count() == 9
    page.tap("#panel > button")
    for index in (2, 3, 1):
        page.tap("#faces")
        page.locator("#faceOptions button").first.focus()
        page.keyboard.press("Space")
        assert page.evaluate("document.activeElement === el('faceOptions').firstChild")
        page.tap(f"#rotationOptions button:nth-child({index})")
        assert page.evaluate("document.activeElement === el('faces')")
        page.reload(wait_until="networkidle")
        assert page.evaluate("[state.rotation,state.tasks[0],state.done[0]]") == [
            ["portrait", "left", "right"][index - 1],
            "Read one section",
            True,
        ]
        for selector in [
            "#faces",
            "#theme",
            "#display",
            ".mark",
            "#start",
            "#planning",
        ]:
            box = page.locator(selector).first.bounding_box()
            assert min(box["height"], box["width"]) >= 44, (index, selector, box)


def timer_boundaries(page):
    mirror = page.evaluate("""()=>{
      generation++;
      const t=Math.floor((Date.now()+clockDelta)/1000);
      window.realNow=Date.now;
      Date.now=()=>t*1000-clockDelta;
      connected=true;
      alarm={status:"running",kind:"break",remaining:300,asof:t};
      return [-6,-5,39,40,41].map(age=>{
        alarm.asof=t-age; tick();
        return document.body.hasAttribute('data-remote')
      })
    }""")
    assert mirror == [False, True, True, False, False], mirror
    page.evaluate("""()=>{
      alarm.asof=Math.floor((Date.now()+clockDelta)/1000);
      alarm=null; tick(); state.localSelected=false;
      toggle(); toggle();
      alarm={status:"running",kind:"break",remaining:300,
        asof:Math.floor((Date.now()+clockDelta)/1000)};
      tick();
    }""")
    assert page.inner_text("#mode") == "Focus"
    assert "Kitestring" not in page.inner_text("#message")
    assert page.evaluate("state.localSelected && !state.end")
    page.evaluate("""()=>{
      Date.now=window.realNow;
      clearSources(); reset(25); toggle(); state.end=Date.now()-1;
      el('start').click(); tick();
    }""")
    assert page.evaluate("!state.end && state.history[day()]===25")
    assert page.inner_text("#start") == "Restart"
    # A one-shot expiry must repaint without waiting for the 5-second tick.
    page.evaluate("""()=>{
      connected=true;
      const sec=Math.floor(Date.now()/1000);
      clockDelta=sec*1000+750-Date.now();
      alarm={status:"running",kind:"focus",remaining:300,asof:sec-39};
      tick();
      if (!document.body.hasAttribute("data-remote")) throw Error("mirror absent");
    }""")
    page.wait_for_function("!document.body.hasAttribute('data-remote')", timeout=1500)
    assert "stale" in page.inner_text("#connect")


def calendar_boundaries(page):
    page.evaluate("""()=>{
      generation++;
      connected=true; alarm=null; state.format="12";
      const epoch=Math.floor(Date.now()/1000);
      clockDelta=epoch*1000+250-Date.now();
      busy={status:"snapshot",source:"Google Calendar",checked:epoch,
         asof:epoch-90,until:epoch+1,intervals:[[epoch-20,epoch+7200]]};
      tick();
    }""")
    assert "Google Calendar snapshot" in page.text_content("#busyInfo")
    assert page.evaluate(
        "el('busyInfo').textContent.includes('Until '+deskTime(busy.until))"
    )
    assert page.evaluate("el('busySlots').textContent.endsWith(deskTime(busy.until))")
    page.wait_for_function("!el('busySlots').textContent", timeout=1500)
    assert "expired" in page.text_content("#busyInfo")
    page.evaluate("""()=>{
      const t=Math.floor((Date.now()+clockDelta)/1000);
      busy={status:'ok',source:'Mac Calendar',checked:t,asof:t,intervals:[]};
      tick()
    }""")
    assert "Coverage unknown" in page.text_content("#busyInfo")
    assert "No busy times" not in page.text_content("#agenda")
    page.evaluate("busy.until=busy.checked+3600;tick()")
    assert "No busy times" in page.text_content("#busyInfo")
    page.evaluate("busy.asof-=361;tick()")
    assert "Stale" in page.text_content("#busyInfo")
    assert "No busy times" not in page.text_content("#busyInfo")


def matrix(page):
    errors = []
    for height in [680, 800]:
        page.set_viewport_size({"width": 600, "height": height})
        themes = [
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
        ]
        for theme, face, fmt, rotation in itertools.product(
            themes,
            ["digital", "analogue", "both"],
            ["12", "24"],
            ["portrait", "left", "right"],
        ):
            case = (height, theme, face, fmt, rotation)
            result = page.evaluate(
                """([theme,face,format,rotation])=>{
              Object.assign(state,{theme,face,format,rotation,quote:'hard'});
              daylight(state.sun); tick();
              const frame=el('frame'), issues=[];
              if(frame.scrollWidth>frame.clientWidth || frame.scrollHeight>frame.clientHeight ||
                 document.documentElement.scrollHeight>innerHeight ||
                 document.documentElement.scrollWidth>innerWidth)
                issues.push([frame.scrollWidth,frame.scrollHeight,document.documentElement.scrollHeight]);
              for(const b of document.querySelectorAll('header button,main button,#message,#dial,#watchTime,#clock,#sun')){
                const r=b.getBoundingClientRect();
                if(!r.width || !r.height) continue;
                const hit=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);
                if(r.x<-.5||r.y<-.5||r.right>innerWidth+.5||r.bottom>innerHeight+.5||
                  !b.contains(hit)||b.scrollWidth>b.clientWidth+1)
                  issues.push(b.id||b.className||b.textContent.slice(0,8));
              }
              return issues;
            }""",
                case[1:],
            )
            if result:
                errors.append((case, result))
            if os.getenv("FACE_SHOTS") and fmt == "12" and rotation != "left":
                page.screenshot(
                    path=Path(os.environ["FACE_SHOTS"])
                    / ("-".join(map(str, case)) + ".png")
                )
    assert not errors, (len(errors), errors[:12])


def interactions(page):
    page.set_default_timeout(30000)
    page.reload(wait_until="networkidle")
    assert page.evaluate("!state.format && !state.face")
    page.tap("#faces")
    page.tap("#faceOptions button:nth-child(3)")
    page.tap("#formatOptions button:nth-child(2)")
    page.tap("#quoteOptions button:nth-child(2)")
    assert page.locator("#faceOptions [aria-pressed=true]").inner_text() == "Combined"
    quotes = set()
    for _ in range(28):
        sample = page.inner_text("#sample")
        assert page.evaluate("el('message').scrollWidth<=el('message').clientWidth")
        assert sample not in quotes
        quotes.add(sample)
        page.tap("#another")
        assert sample != page.inner_text("#sample")
    page.tap("#watches .selected.right")
    for rotation in ("portrait", "left", "right"):
        assert page.evaluate(
            """rotation=>{
          state.rotation=rotation;
          for(let i=0;i<28;i++){
            nextQuote();
            const m=el('message');
            if (!m.clientWidth || m.scrollWidth>m.clientWidth || m.scrollHeight>m.clientHeight ||
                el('frame').scrollHeight>el('frame').clientHeight ||
                document.documentElement.scrollHeight>innerHeight) return false;
          }
          return true;
        }""",
            rotation,
        ), rotation
    page.tap("#faces")
    page.tap("#rotationOptions button:nth-child(2)")
    page.evaluate("""()=>{
        connected=true;
        const epoch=Math.floor(Date.now()/1000);
        busy={status:'ok',source:'Calendar',checked:epoch,asof:epoch,intervals:[[epoch,epoch+600]]};
        lastTimerCheck=epoch;alarm={status:'idle',asof:epoch};
        tick()
    }""")
    assert "10:59 PM" in page.inner_text("#agenda")
    assert "10:59 PM" in page.text_content("#timerInfo")
    assert "11:09 PM" in page.text_content("#busySlots")
    page.evaluate("""()=>{
        const start=busy.intervals[0][0];
        busy.offsets={};
        busy.offsets[start]=3600;
        busy.offsets[start+600]=3600;
        tick()
    }""")
    assert "11:59 PM" in page.inner_text("#agenda")
    assert "12:09 AM" in page.text_content("#busySlots")
    page.evaluate("""()=>{
        const start=busy.intervals[0][0]+60;
        busy.intervals=[[start,start+600]];
        busy.offsets={[start]:3600,[start+600]:3600};
        state.events=[{time:day()+'T23:30',title:'Manual first'}];tick()
    }""")
    assert "Manual first" in page.inner_text("#agenda")
    page.evaluate("busy.offsets={};tick()")
    assert "Busy" in page.inner_text("#agenda")
    page.evaluate("state.events=[];clearSources();tick()")
    page.tap("#planning")
    page.fill("#notes", "Keep this draft")
    page.locator("#next input").first.fill("Draft priority")
    page.tap("#faces")
    page.tap("#rotationOptions button:nth-child(3)")
    page.tap("#planning")
    assert page.input_value("#notes") == "Keep this draft"
    assert page.locator("#next input").first.input_value() == "Draft priority"
    page.tap("#journal button")
    assert page.inner_text("#planning") == "Plan saved"
    page.tap(".row button + button")
    page.fill("#task", "Edited while rotated")
    page.set_viewport_size({"width": 600, "height": 460})
    page.tap("#edit button")
    page.set_viewport_size({"width": 600, "height": 680})
    assert page.evaluate("state.tasks[0]") == "Edited while rotated"
    page.tap("#start")
    assert page.inner_text("#message") == "I’ll keep time."
    original = page.evaluate(
        "[state.tasks,state.tomorrow,state.journal,state.end,state.theme,state.history]"
    )
    for rotation in [1, 2, 3, 1]:
        page.tap("#faces")
        page.tap(f"#rotationOptions button:nth-child({rotation})")
        assert page.evaluate("el('frame').scrollTop===0 && !el('home').hidden")
    page.reload(wait_until="networkidle")
    assert original == page.evaluate(
        "[state.tasks,state.tomorrow,state.journal,state.end,state.theme,state.history]"
    )
    page.tap("#start")
    assert page.evaluate("!state.end && state.left>0")
    sample = page.inner_text("#message")
    page.reload(wait_until="networkidle")
    assert page.inner_text("#message") == sample
    page.tap("#faces")
    page.tap("#quoteOptions button:first-child")
    assert not page.is_visible("#another")
    page.tap("#quoteOptions button:nth-child(3)")
    page.tap("#watches .selected.right")
    for w, h in [(320, 540), (360, 600), (480, 640), (600, 680), (600, 800)]:
        page.set_viewport_size({"width": w, "height": h})
        assert page.evaluate(
            "document.documentElement.scrollWidth<=innerWidth && document.documentElement.scrollHeight<=innerHeight"
        ), (w, h)
        page.tap("#faces")
        page.tap("#rotationOptions button:nth-child(3)")
        assert page.evaluate(
            "el('frame').scrollHeight<=el('frame').clientHeight && el('frame').scrollWidth<=el('frame').clientWidth"
        ), (w, h)
        page.tap("#faces")
        page.tap("#rotationOptions button:first-child")
        assert page.get_attribute("body", "data-rotation") == "portrait"


def times(page):
    page.evaluate("""()=>{
      window.now=()=>new Date(window.instant);
      window.instant='2026-12-31T00:00:00Z';
      state.face='both';state.format='12';tick()
    }""")
    for hm, label in [
        ("00:00", "12:00 AM"),
        ("00:01", "12:01 AM"),
        ("03:15", "3:15 AM"),
        ("06:30", "6:30 AM"),
        ("11:59", "11:59 AM"),
        ("12:00", "12:00 PM"),
        ("12:01", "12:01 PM"),
        ("13:05", "1:05 PM"),
        ("23:59", "11:59 PM"),
    ]:
        page.evaluate("hm=>{instant='2026-12-31T'+hm+':00Z';tick()}", hm)
        assert page.inner_text("#watchTime") == label
        h, m = map(int, hm.split(":"))
        assert (
            page.get_attribute("#shortHand", "transform")
            == f"rotate({(h % 12) * 30 + m / 2:g} 60 60)"
        )
        assert page.get_attribute("#longHand", "transform") == f"rotate({m * 6} 60 60)"
        assert (
            page.evaluate(
                "hm=>{state.format='24';tick();state.format='12';return el('watchTime').textContent}",
                hm,
            )
            == hm
        )
    page.tap("#faces")
    previous = page.inner_text("#sample")
    page.route(
        "**/air",
        lambda route: route.fulfill(
            json={"current": {"us_aqi": 23, "time": "2027-01-01T13:05"}}
        ),
    )
    page.evaluate("instant='2027-01-01T00:00:00Z';tick()")
    assert previous != page.inner_text("#sample")
    assert page.text_content("#rise") == "Sunrise 6:02 AM"
    assert page.evaluate("state.tasks[0]") == "Draft priority"
    page.wait_for_function("airReading && airReading.us_aqi===23")
    page.tap("#formatOptions button:first-child")
    assert "13:05" in page.text_content("#air")
    page.tap("#formatOptions button:nth-child(2)")
    assert "1:05 PM" in page.text_content("#air")


def test_faces():
    with (
        tempfile.TemporaryDirectory() as temp,
        sync_playwright() as p,
        patch.object(pairing, "ROOT", Path(temp)),
        patch.object(desk, "settings", {}),
        patch.object(desk, "clock", return_value={"epoch": 1798757940, "offset": 0}),
        desk.ThreadingHTTPServer(("127.0.0.1", 0), desk.Desk) as server,
    ):
        threading.Thread(target=server.serve_forever, daemon=True).start()
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = p.chromium.launch(executable_path=str(shells[-1]) if shells else None)
        page = browser.new_page(has_touch=True, viewport={"width": 600, "height": 680})
        errors = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.add_init_script("Date.now=()=>1798757940000")
        page.goto(f"http://127.0.0.1:{server.server_port}", wait_until="networkidle")
        fresh = browser.new_page(has_touch=True, viewport={"width": 600, "height": 680})
        fresh.goto(page.url, wait_until="networkidle")
        first_run(fresh)
        timer_boundaries(fresh)
        calendar_boundaries(fresh)
        fresh.close()
        page.evaluate("""()=>{
          state.sun={time:[day(),offset(1)],sunrise:[day()+'T06:01',offset(1)+'T06:02'],sunset:[day()+'T18:30',offset(1)+'T18:31']};
          state.tasks[0]='A long priority for the next study session and review';
          rows();save();
        }""")
        matrix(page)
        interactions(page)
        times(page)
        assert not errors, errors
        browser.close()
        server.shutdown()


if __name__ == "__main__":
    test_faces()
    print("252 desk layouts passed")
