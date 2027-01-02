"""Run the reader page with old date parsing and without modern layout."""

import itertools
import os
import subprocess
import sys
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_parity import DESK, ROTATIONS, SETTLED, THEMES, VIEWS, opened, server

PANELS = [(600, 800), (758, 1024), (1072, 1448), (1236, 1648), (1264, 1680)]

CHECK = """([theme,rotation,view])=>{
  Object.assign(state,{theme,rotation,view});
  tick();
  const out=[], boxes=[];
  const root=el(view==='desk'?'home':'view');
  if(!root.clientWidth || (shown.view||'desk')!==view)out.push('wrong view');
  const content={desk:'#rows button',simple:'.viewTime',clock:'.viewTime',analogue:'.viewDial svg',
    wallpaper:'.viewPlaque',photo:'#viewArt svg',now:'.nowTitle'};
  const main=root.querySelector(content[view]);
  if(!main || !main.getBoundingClientRect().width)out.push('missing '+content[view]);
  if(view!=='desk' && (Math.abs(root.clientWidth-(rotation==='portrait'?innerWidth:innerHeight))>1 ||
      Math.abs(root.clientHeight-(rotation==='portrait'?innerHeight:innerWidth))>1))out.push('view size');
  const items='header button,#home button,#date,#clock,#remaining,#mode,#message,#score,#dial,'+
    '#watchTime,#watchSun,#watchPhase,#phase,#paper,#sun,#view button,.nowTitle,.viewTime,.viewDay,.viewDate,'+
    '.viewDial,.viewQuote,#viewHint,#viewArt svg';
  for(const e of document.querySelectorAll(items)){
    let r=e.getBoundingClientRect();
    const name=e.id||e.getAttribute('class')||e.textContent.slice(0,10)||e.tagName;
    if(!r.width||!r.height)continue;
    if(r.left<-.5 || r.top<-.5 || r.right>innerWidth+.5 || r.bottom>innerHeight+.5)
      out.push(name+' outside '+[r.left,r.top,r.right,r.bottom].map(Math.round));
    const art=e.querySelector('svg');
    if(art && e.matches('#pet,#dial')){
      // An inline SVG leaves a blank line descent. Check the actual picture.
      const a=art.getBoundingClientRect();
      if(a.left<r.left-1 || a.top<r.top-1 || a.right>r.right+1 || a.bottom>r.bottom+1)
        out.push(name+' clipped picture');
    }else{
      // Chromium includes the font descent below a short line in scrollHeight.
      // Only a box that cuts off that overflow can hide it.
      const clipped=e.scrollHeight>e.clientHeight+1 && getComputedStyle(e).overflowY!=='visible';
      if(e.scrollWidth>e.clientWidth+1 || clipped)out.push(name+' clipped');
    }
    if(e.id==='mode'){
      // The timer label can be a full row with a button floated beside it.
      const text=document.createRange();
      text.selectNodeContents(e);
      r=text.getBoundingClientRect();
    }
    if(e.matches('button')){
      if(Math.min(r.width,r.height)<Math.max(44,44*innerWidth/600-1))out.push(name+' small '+Math.min(r.width,r.height));
      if(!e.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)))out.push(name+' covered');
    }
    if(e.closest('#viewArt')){
      if(Math.abs(r.width-innerWidth)>1 || Math.abs(r.height-innerHeight)>1)out.push('picture size');
      continue;
    }
    for(const [other,s] of boxes)
      if(Math.min(s.right,r.right)-Math.max(s.left,r.left)>1 &&
         Math.min(s.bottom,r.bottom)-Math.max(s.top,r.top)>1)out.push(name+' overlaps '+other);
    boxes.push([name,r]);
  }
  for(const span of root.querySelectorAll('#viewBox span')){
    const r=span.getBoundingClientRect();
    if(r.left<-.5 || r.top<-.5 || r.right>innerWidth+.5 || r.bottom>innerHeight+.5)
      out.push('text outside '+span.textContent);
  }
  return out;
}"""


def steady_rows(browser, url, errors):
    """The drawn rows have their final height as soon as the desk can be seen."""
    # Without the five second tick, a late correction never comes.
    still = """window.deskLegacy=true;
      const every=window.setInterval;
      window.setInterval=(f,ms,...rest)=>ms===5000?0:every.call(window,f,ms,...rest);"""
    page = opened(browser, url, still, errors, old=True)
    # The calendar's answer would paint the desk again too.
    page.route("**/v2/agenda", lambda route: None)
    room = "document.body.getAttribute('data-room')"
    # The banner that opens the desk is as tall as what this quote leaves free.
    quote = "The best way to understand a new idea is to explain it in your own words to a friend."
    for theme, view in (("shelf", "desk"), ("type", "desk"), ("shelf", "clock")):
        page.evaluate(
            """([theme,view,id,text])=>{Object.assign(state,{theme,rotation:'portrait',view,quote:'mine',
              myQuotes:[{id:id.repeat(32),text,by:''}],events:[],tasks:['Read','Solve','Draw','Plan']});save();tick()}""",
            [theme, view, *(("2", quote) if theme == "type" else ("1", "One step."))],
        )
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.wait_for_function("window.readerDesk.readyForBackup()")
        page.reload()
        expect(page.locator("#connect")).to_have_text("Saved here")
        assert page.evaluate("[state.theme,state.view]") == [theme, view]
        if view == "clock":
            expect(page.locator("#view")).to_be_visible()
            page.evaluate("leaveView()")
        expect(page.locator("#home")).to_be_visible()
        assert page.evaluate(room) == "yes", (theme, view)
    page.close()


def test_screens():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        root, errors, failures = Path(tmp), [], []
        subprocess.run(
            [sys.executable, "kindle/offline/build.py", root / "pilot"], check=True
        )
        browser = pw.chromium.launch()
        with server(root / "pilot", root / "desk", create=True) as url:
            page = opened(browser, url, "window.deskLegacy = true", errors, old=True)
            assert page.evaluate("deskPanels") == [list(size) for size in PANELS]
            page.evaluate(DESK)
            folder = os.environ.get("SCREEN_SHOTS")
            if folder:
                Path(folder).mkdir(parents=True, exist_ok=True)
            for w, h in PANELS:
                page.set_viewport_size({"width": w, "height": h})
                page.evaluate(SETTLED)
                for case in itertools.product(THEMES, ROTATIONS, VIEWS):
                    issues = page.evaluate(CHECK, case)
                    if issues:
                        failures.append((w, case, issues))
                    if w == 600 and folder:
                        page.screenshot(
                            path=Path(folder) / ("-".join(case) + ".png"),
                            animations="disabled",
                        )
                print(
                    f"{w}x{h} checked {len(THEMES) * len(ROTATIONS) * len(VIEWS)} layouts",
                    flush=True,
                )
            page.close()
        with server(root / "pilot", root / "steady", create=True) as url:
            steady_rows(browser, url, errors)
        browser.close()
        assert not errors, errors
        for problem in failures:
            print(problem)
        assert not failures, len(failures)


if __name__ == "__main__":
    test_screens()
