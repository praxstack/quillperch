"""The calendar under the priorities and the clock designs, on the reader's page."""

import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_parity import opened, server

DIALS = ["classic", "numbers", "roman", "railway", "dots", "minimal", "night"]
DIGITS = ["plain", "flip", "segment", "pixel"]
THEMES = [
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
SET = "v=>{Object.assign(state,v);save();rows();update();tick()}"
# The layout sweeps only draw. Hundreds of saves would still be queued at the end.
SHOW = SET.replace("save();", "")
DAY = """()=>{const at=new Date(day()+'T15:07:00Z');window.now=()=>at;
  state.tasks=['Read one chapter','Solve ten problems','Tidy the desk','Walk outside'];
  state.events=[['T18:30',0,'Lab check'],['T09:00',2,'Dentist'],['T10:00',1,'Mock interview with the whole study group today'],
    ['T08:00',0,'Already over'],['T11:00',3,'Fourth']].map(e=>({id:newEventID(),time:offset(e[1])+e[0],title:e[2]}));
  save();rows();update();tick()}"""
FAULTS = """()=>{const out=[],f=el('frame');
  if(f.scrollHeight>f.clientHeight+1)out.push(['tall',f.scrollHeight]);
  const ids=[...document.querySelectorAll('[id]')].map(e=>e.id);
  if(new Set(ids).size!==ids.length)out.push('one id twice');
  const w=innerWidth,h=innerHeight;
  for(const e of document.querySelectorAll('#home button,#feed button,nav button,#dial,.digitArt,#soonList p')){
    const r=e.getBoundingClientRect();
    if(r.width&&(r.left<-1||r.right>w+1||r.top<-1||r.bottom>h+1))out.push([e.id||e.className||e.textContent,r.left,r.top,r.right,r.bottom]);}
  return out}"""


def test_clocks():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        tmp, errors = Path(tmp), []
        subprocess.run(
            [sys.executable, "kindle/offline/build.py", tmp / "page"], check=True
        )
        browser = pw.chromium.launch()
        with server(tmp / "page", tmp / "desk", create=True) as url:
            page = opened(browser, url, "window.deskLegacy=true", errors, old=True)
            page.evaluate(DAY)
            # Every theme and turn holds both contents and every digit style.
            for theme in THEMES:
                for turn in ["portrait", "left"]:
                    for slot in ["timer", "calendar"]:
                        for face, digits, dial in [
                            ("both", *p) for p in zip(DIGITS, DIALS)
                        ] + [
                            ("digital", "flip", "dots"),
                            ("analogue", "segment", "night"),
                        ]:
                            for size in ["12", "24"]:
                                look = {
                                    "theme": theme,
                                    "rotation": turn,
                                    "slot": slot,
                                    "face": face,
                                    "digits": digits,
                                    "dial": dial,
                                    "format": size,
                                }
                                page.evaluate(SHOW, look)
                                assert not page.evaluate(FAULTS), (
                                    look,
                                    page.evaluate(FAULTS),
                                )
            # The longest line of one's own, with the calendar beside it.
            page.evaluate("""()=>{state.myQuotes=['a','b'].map((c,i)=>({id:c.repeat(32),by:i?'':'N'.repeat(60),
              text:i?'Word next '.repeat(8).trim():'Word next '.repeat(16).trim()}));state.quote='pick'}""")
            wrong = []
            for theme in THEMES:
                for turn in ["portrait", "left"]:
                    for line in ["a" * 32, "b" * 32]:
                        look = {
                            "theme": theme,
                            "rotation": turn,
                            "slot": "calendar",
                            "face": "both",
                            "quotePick": line,
                        }
                        page.evaluate(SHOW, look)
                        wrong += [(look, f) for f in [page.evaluate(FAULTS)] if f]
            assert not wrong, wrong
            page.evaluate(SET, {"quote": "off"})
            page.evaluate(
                SET,
                {
                    "theme": "pixel",
                    "rotation": "portrait",
                    "face": "both",
                    "format": "12",
                    "slot": "auto",
                },
            )
            # The next three events, in order. A finished one is left out.
            assert page.locator("#soonList p").all_inner_texts() == page.evaluate(
                """()=>{const d=new Date(offset(2)+'T00:00:00Z');return [
                'Today6:30 PMLab check','Tomorrow10:00 AMMock interview with the whole study group today',
                'Sun Mon Tue Wed Thu Fri Sat'.split(' ')[d.getUTCDay()]+' '+d.getUTCDate()+'9:00 AMDentist']}"""
            )
            expect(page.locator("#controls")).to_be_hidden()
            page.click("#soonStart")
            expect(page.locator("#controls")).to_be_visible()
            expect(page.locator("#soon")).to_be_hidden()
            page.click("#start")
            # A paused timer still needs its buttons. A reset one gives way.
            page.evaluate("()=>{state.left=600;tick()}")
            expect(page.locator("#controls")).to_be_visible()
            page.evaluate("()=>reset(25)")
            expect(page.locator("#soon")).to_be_visible()
            # Events added here can be left out as well, in the list and the line below.
            page.evaluate(
                SET, {"hide": page.evaluate("deskMark('e','desk\\nLab check')")}
            )
            expect(page.locator("#soonList")).not_to_contain_text("Lab check")
            expect(page.locator("#agenda")).not_to_contain_text("Lab check")
            page.evaluate(SET, {"hide": page.evaluate("deskMark('c','desk')")})
            expect(page.locator("#soonList")).to_contain_text("Nothing coming up")
            page.evaluate(SET, {"hide": ""})
            # The oldest event gives way when the list is full, never the new one.
            assert page.evaluate("""()=>{
              const c=n=>'c'+String(n).padStart(8,'0'),out=[];
              state.hide=['e00000000',...Array.from({length:79},(_,i)=>c(i))].join(' ');switchMark('e11111111');
              out.push(state.hide.split(' ').length,state.hide.includes('e00000000'),state.hide.includes('e11111111'));
              state.hide=Array.from({length:80},(_,i)=>c(i)).join(' ');switchMark('e11111111');
              out.push(state.hide.split(' ').length,state.hide.includes('e11111111'),deskMark('c','\\udc00\\udc00')===deskMark('c','\\ufffd\\ufffd'));
              state.hide='';save();tick();return out}""") == [
                80,
                False,
                True,
                80,
                True,
                True,
            ]
            # A finished break offers the focus block that the button starts.
            page.evaluate(SHOW, {"rest": True, "duration": 5, "left": 0})
            expect(page.locator("#soonStart")).to_have_text("Focus 25 min")
            page.evaluate("()=>reset(25)")
            # Always the calendar: its first button then runs the timer.
            page.evaluate(SET, {"slot": "calendar"})
            page.click("#soonStart")
            expect(page.locator("#soonStart")).to_contain_text("min · Pause")
            page.evaluate("()=>reset(25)")
            # Auto comes back once the timer has finished, but not over KiteString.
            page.evaluate(SHOW, {"slot": "auto", "left": 0})
            expect(page.locator("#soonStart")).to_have_text("Focus 25 min")
            # Read it at once: the page's own tick clears a mark that has no timer.
            slot = page.evaluate("""()=>{document.body.setAttribute('data-remote','');
              paintSlot();return document.body.getAttribute('data-slot')}""")
            assert slot == "timer"
            page.evaluate(
                "()=>{document.body.removeAttribute('data-remote');reset(25);tick()}"
            )
            page.click("#soon button:nth-of-type(2)")
            expect(page.locator("#title")).to_be_visible()
            page.evaluate("()=>{page('home');state.events=[];tick()}")
            expect(page.locator("#soonList")).to_contain_text("Nothing coming up")
            # Hands point at 3:07 in every design, and the words stay readable aloud.
            for dial in DIALS:
                page.evaluate(SET, {"dial": dial})
                assert (
                    page.get_attribute("#dial #shortHand", "transform")
                    == "rotate(93.5 60 60)"
                ), dial
                assert (
                    page.get_attribute("#dial #longHand", "transform")
                    == "rotate(42 60 60)"
                ), dial
            drawings = page.evaluate(
                "()=>['flip','segment','pixel'].map(k=>new Set([...'0123456789'].map(n=>digitArt(n,k).svg)).size)"
            )
            assert drawings == [10, 10, 10]
            for digits in DIGITS[1:]:
                page.evaluate(SET, {"digits": digits})
                assert page.get_attribute("#watchTime", "aria-label") == "3:07 PM"
            page.evaluate(SET, {"digits": "plain"})
            assert page.inner_text("#watchTime") == "3:07 PM"
            assert page.get_attribute("#watchTime", "aria-label") is None
            # Choosing by hand, then the saved choice after a restart.
            page.click("#faces")
            page.click("#dialOptions button:has-text('Roman')")
            page.click("#digitsOptions button:has-text('Flip')")
            page.click("#slotOptions button:has-text('then timer')")
            assert not page.evaluate(
                "()=>{const a=[...document.querySelectorAll('[id=shortHand]')];return a.length>1}"
            )
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.close()
        with server(tmp / "page", tmp / "desk") as url:
            page = opened(browser, url, "window.deskLegacy=true", errors, old=True)
            assert page.evaluate("[state.dial,state.digits,state.slot]") == [
                "roman",
                "flip",
                "auto",
            ]
            # Full screen shows the chosen design, and changes with it.
            for view, key, names in [
                ("clock", "digits", DIGITS),
                ("analogue", "dial", DIALS),
            ]:
                page.evaluate("v=>useView(v)", view)
                drawn = set()
                for name in names:
                    page.evaluate("v=>{state[v[0]]=v[1];tick()}", [key, name])
                    drawn.add(page.inner_html("#viewBox"))
                assert len(drawn) == len(names), view
            for view in ["clock", "simple", "analogue"]:
                for digits, dial in zip(DIGITS + DIGITS[1:], DIALS):
                    page.evaluate(
                        "v=>{Object.assign(state,v);useView(v.view)}",
                        {"view": view, "digits": digits, "dial": dial},
                    )
                    assert page.evaluate(
                        "()=>{const b=el('viewBox').getBoundingClientRect();return b.bottom<=innerHeight+1&&b.right<=innerWidth+1&&el('viewBox').scrollWidth<=innerWidth+1}"
                    ), (view, digits, dial)
            # The flip clock keeps four cards, so 6:11 reads 06 11 and nothing jumps at ten.
            for turn in ["portrait", "left"]:
                for size, words in [("12", "6:11"), ("24", "06:11")]:
                    for hour, cards in [("06", "0611"), ("10", "1011")]:
                        page.evaluate(
                            """v=>{const at=new Date(day()+'T'+v.hour+':11:00Z');window.now=()=>at;
                            Object.assign(state,v.look);useView('clock');tick()}""",
                            {
                                "hour": hour,
                                "look": {
                                    "rotation": turn,
                                    "format": size,
                                    "digits": "flip",
                                    "face": "both",
                                },
                            },
                        )
                        for place in ["#viewBox", "#watchTime"]:
                            seen = page.locator(place + " .digitArt text")
                            assert "".join(seen.all_text_contents()) == cards, (
                                place,
                                turn,
                                size,
                                hour,
                            )
                            # Tight type would push a digit off the middle of its card.
                            assert (
                                seen.first.evaluate(
                                    "e=>parseFloat(getComputedStyle(e).letterSpacing)||0"
                                )
                                == 0
                            ), place
                        if hour == "06":
                            # Read aloud, the time stays as people say it.
                            label = page.get_attribute("#watchTime", "aria-label")
                            assert label.split(" ")[0] == words
        browser.close()
        assert not errors, errors


if __name__ == "__main__":
    test_clocks()
