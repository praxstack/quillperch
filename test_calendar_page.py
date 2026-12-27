"""Check copied calendars on the desk with synthetic events only."""

import json
import os
import subprocess
import sys
import tempfile
import time
from datetime import UTC, datetime, timedelta
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_offline import running
from test_sync import OLD_DATES

SHOTS = os.environ.get("CALENDAR_SHOTS")
CALENDARS = [
    {"id": "home", "name": "Home", "account": "iCloud"},
    {"id": "one", "name": "Study", "account": "first@example.com"},
    {"id": "two", "name": "Study", "account": "second@example.com"},
]


def local(days, hour, minute=0):
    day = datetime.now().replace(hour=hour, minute=minute, second=0, microsecond=0)
    return int((day + timedelta(days=days)).timestamp())


def date(days):
    day = datetime.now().date() + timedelta(days=days)
    return int(datetime(day.year, day.month, day.day, tzinfo=UTC).timestamp())


def write(folder, events, age=0, calendars=CALENDARS, **more):
    rows = [
        dict(zip(["calendar", "title", "start", "end", "allDay"], row), id=f"event-{i}")
        for i, row in enumerate(events)
    ]
    data = {
        "asof": int(time.time()) - age,
        "calendars": calendars,
        "events": rows,
        **more,
    }
    fresh = folder / "agenda.new"
    fresh.write_text(json.dumps(data))
    fresh.replace(folder / "agenda.json")


def shot(page, name):
    if SHOTS:
        page.screenshot(path=str(Path(SHOTS) / f"{name}.png"))


def refresh(page):
    page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")


def fits(page):
    """Nothing may be cut off sideways, in either reading direction."""
    assert page.evaluate("""() => {
      const box = document.getElementById('agendaDays');
      return box.scrollWidth <= box.clientWidth + 1 &&
        Array.from(box.querySelectorAll('.when,.what')).every(x => x.scrollWidth <= x.clientWidth + 1);
    }"""), "calendar text is cut off"


def targets(page):
    """Every control is at least 44 points each way and wide enough for its words."""
    small = page.evaluate("""() => {
      const out = [], opens = {watches: () => page('watches'), themes: () => page('themes'),
        wallpapers, quotes: () => quoteLibrary('mine'), review, plan, week, schedule,
        links: () => page('links'), edit: () => { page('home'); openPriority(0, ''); }};
      for (const name in opens) {
        opens[name]();
        for (const e of document.querySelectorAll('#frame button, #frame input, #frame textarea')) {
          const r = e.getBoundingClientRect();
          if (r.width && (r.height < 43.9 || r.width < 43.9))
            out.push([name, e.id || e.textContent, r.width, r.height]);
          if (!r.width || e.tagName !== 'BUTTON') continue;
          // A grid cell with a squeezed button wraps its label word by word.
          const box = e.parentNode, columns = getComputedStyle(box);
          if (columns.display === 'grid' && box.matches('.pick') &&
              r.width < parseFloat(columns.gridTemplateColumns) * 0.95)
            out.push([name, e.textContent, 'narrow', r.width]);
          const text = document.createRange();
          text.selectNodeContents(e);
          const lines = new Set([...text.getClientRects()].map(b => Math.round(b.top)));
          // Seen once and never again, so a failure names its place and size.
          if (r.width < 150 && lines.size > 3)
            out.push([name, e.textContent, 'crowded', lines.size, e.id, box.id || box.className || box.tagName,
              innerWidth, r.width, r.height, r.top, document.body.className, {...document.body.dataset},
              [...text.getClientRects()].map(b => [b.left, b.top, b.width])]);
        }
      }
      show('edit', false);
      page('home');
      return out;
    }""")
    assert not small, small


def dates(browser):
    """Time zones and clock changes, on a fixed clock in a page of stubs."""
    script = Path("kindle/offline/web/agenda.js").read_text()
    context = browser.new_context(timezone_id="Europe/Berlin")
    page = context.new_page()
    page.set_content(
        "<section id=schedule style='display:block'><p id=agendaInfo></p><div id=agendaDays></div></section>"
    )

    def stamp(text):
        return int(datetime.fromisoformat(text).timestamp())

    events = [
        (
            "class",
            stamp("2026-10-24T10:00+02:00"),
            stamp("2026-10-24T11:00+02:00"),
            False,
        ),
        (
            "class",
            stamp("2026-10-25T10:00+01:00"),
            stamp("2026-10-25T11:00+01:00"),
            False,
        ),
        (
            "night",
            stamp("2026-10-24T22:00+02:00"),
            stamp("2026-10-25T01:30+02:00"),
            False,
        ),
        (
            "to midnight",
            stamp("2026-10-24T23:00+02:00"),
            stamp("2026-10-25T00:00+02:00"),
            False,
        ),
        (
            "holiday",
            stamp("2026-10-25T00:00+00:00"),
            stamp("2026-10-26T00:00+00:00"),
            True,
        ),
        (
            "over",
            stamp("2026-10-24T08:00+02:00"),
            stamp("2026-10-24T09:00+02:00"),
            False,
        ),
        (
            "trip",
            stamp("2026-10-20T00:00+00:00"),
            stamp("2026-10-25T00:00+00:00"),
            True,
        ),
    ]
    data = {
        "asof": stamp("2026-10-24T09:30+02:00"),
        "calendars": [CALENDARS[0]],
        "events": [
            {
                "id": str(i),
                "calendar": "home",
                "title": t,
                "start": a,
                "end": b,
                "allDay": d,
            }
            for i, (t, a, b, d) in enumerate(events)
        ],
    }
    page.add_script_tag(
        content="""
      var at, state = {}, el = function (id) { return document.getElementById(id); };
      function put(id, text) { el(id).textContent = text; }
      function deskEpoch() { return at * 1000; }
      function deskMillis(e) { return e * 1000 - new Date(e * 1000).getTimezoneOffset() * 60000; }
      function offset(n) { return new Date(deskMillis(at) + n * 86400000).toISOString().slice(0, 10); }
      function day() { return offset(0); }
      function timeText(t) { return t; }
      function screenText(t) { return t; }
      function deskLeaves() { return false; }
      function tick() { agenda.paint(); }
      var given, agenda;
      function send(route, key, body, done) { setTimeout(function () { done(200, given); }, 0); }
      function read() {
        return Array.prototype.map.call(el("agendaDays").children, function (x) {
          return x.tagName === "H2" ? "# " + x.textContent :
            x.tagName === "BUTTON" ? x.textContent :
            x.querySelector(".when").firstChild.textContent + " " + ((x.querySelector(".when small") || {}).textContent || "-") +
            " " + x.querySelector(".what").firstChild.textContent;
        });
      }"""
        + script
    )
    page.evaluate(
        "([data, now]) => { given = data; at = now; agenda = deskAgenda(send, () => ''); }",
        [data, stamp("2026-10-24T09:30+02:00")],
    )
    page.wait_for_function("read().length")
    assert page.evaluate("read()") == [
        "# Today · Sat 24 Oct",
        "All day - trip",
        "08:00 Ended over",
        "10:00 to 11:00 class",
        "22:00 - night",
        "23:00 to 00:00 to midnight",
        "# Tomorrow · Sun 25 Oct",
        "All day - holiday",
        "Until 01:30 - night",
        "10:00 to 11:00 class",
    ]
    # A browser that knows only one offset for the year, as the reader's may.
    # The program's own answer for each event decides.
    page.evaluate(
        """([events, hour]) => {
      window.real = deskMillis;
      deskMillis = e => e * 1000 + 7200000;
      given = {...given, offsets: {}};
      events.forEach(e => { given.offsets[e] = hour[e]; });
      agenda.refresh();
    }""",
        [
            [e for _, a, b, d in events if not d for e in (a, b)],
            {
                str(e): 7200 if e < stamp("2026-10-25T03:00+02:00") else 3600
                for _, a, b, d in events
                if not d
                for e in (a, b)
            },
        ],
    )
    page.wait_for_function("() => read().slice(-1)[0] === '10:00 to 11:00 class'")
    page.evaluate(
        "() => { deskMillis = real; given = {...given}; delete given.offsets; agenda.refresh(); }"
    )
    page.wait_for_function("() => read().slice(-1)[0] === '10:00 to 11:00 class'")
    assert page.evaluate("agenda.next(null).title") == "class"
    assert (
        page.evaluate("""() => {
      const old = given.events[0].title;
      given.events[0].title = "x".repeat(58) + "\\u{1F431}".repeat(20);
      const short = agenda.next(null).title;
      given.events[0].title = old;
      return short;
    }""")
        == "x" * 58 + "…"
    )
    own = page.evaluate("agenda.next({time:'2026-10-24T09:45', title:'own'}).title")
    assert own == "own"
    # Something that began and ended within this minute is over.
    page.evaluate(
        """t => { at = t + 45; given.events.push({id: 'blink', calendar: given.events[0].calendar,
        title: 'blink', start: t + 10, end: t + 20, allDay: false}); }""",
        stamp("2026-10-24T09:30+02:00"),
    )
    assert page.evaluate("agenda.next(null).title") == "class"
    page.evaluate("given.events.pop()")
    # After today's last event the next one is tomorrow's whole day.
    page.evaluate("t => { at = t; agenda.paint(); }", stamp("2026-10-24T23:30+02:00"))
    assert page.evaluate("[agenda.next(null).title, agenda.next(null).allDay]") == [
        "holiday",
        True,
    ]
    # A finished day still shows what was on it.
    assert page.evaluate("read()")[:6] == [
        "# Today · Sat 24 Oct",
        "All day - trip",
        "08:00 Ended over",
        "10:00 Ended class",
        "22:00 - night",
        "23:00 to 00:00 to midnight",
    ]
    # Many finished events never crowd out the rest of the day.
    page.evaluate("""() => {
      window.kept = given;
      given = JSON.parse(JSON.stringify(given));
      for (let i = 0; i < 40; i++) given.events.push({id: 'p' + i, calendar: 'home', title: 'past ' + (i + 10),
        start: at - 40000 + i, end: at - 30000 + i, allDay: false});
      agenda.refresh();
    }""")
    page.wait_for_function("read().join().includes('past 49')")
    crowded = page.evaluate("read()")
    assert len(crowded) < 15 and any("to midnight" in x for x in crowded), crowded
    assert not any("past 40" in x for x in crowded), crowded
    # Finished events take only spare room, and Show all goes to the first
    # row that was not there before.
    page.evaluate("""() => {
      const day = given.events.find(e => e.title === 'trip'), late = given.events.find(e => e.title === 'to midnight');
      given = {asof: given.asof, calendars: given.calendars, events: [late]};
      for (let i = 0; i < 11; i++) given.events.push(Object.assign({}, day, {id: 'd' + i, title: 'day ' + (i + 10)}));
      for (let i = 0; i < 4; i++) given.events.push({id: 'q' + i, calendar: 'home', title: 'gone ' + i,
        start: at - 40000 + i, end: at - 30000 + i, allDay: false});
      agenda.refresh();
    }""")
    page.wait_for_function("read().join().includes('day 20')")
    tight = page.evaluate("read()")
    assert any("to midnight" in x for x in tight) and not any(
        "gone" in x for x in tight
    ), tight
    page.evaluate("document.querySelector('#agendaDays button').click()")
    assert (
        page.evaluate(
            "document.activeElement.querySelector('.what').firstChild.textContent"
        )
        == "gone 0"
    )
    page.evaluate("given = kept; agenda.refresh()")
    page.wait_for_function("read().join().includes('holiday')")
    # Yesterday is gone after midnight, even from an older copy.
    page.evaluate("t => { at = t; agenda.paint(); }", stamp("2026-10-25T00:30+02:00"))
    assert page.evaluate("read()")[:5] == [
        "# Today · Sun 25 Oct",
        "All day - holiday",
        "Until 01:30 - night",
        "10:00 to 11:00 class",
    ]
    context.close()


def test_calendar_page():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        root = Path(tmp)
        binary, desktop, folder = root / "pilot", root / "desktop", root / "desk"
        build = [sys.executable, "kindle/offline/build.py"]
        subprocess.run([*build, binary], check=True)
        subprocess.run([*build, desktop, "--desktop"], check=True)
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        dates(browser)
        errors = []

        def visit(url, width, height, legacy=False):
            page = browser.new_page(
                has_touch=True, viewport={"width": width, "height": height}
            )
            page.set_default_timeout(30000)
            page.on("pageerror", lambda e: errors.append(str(e)))
            if legacy:
                page.add_init_script("window.deskLegacy = true;" + OLD_DATES)
            page.goto(url)
            expect(page.locator("#connect")).to_have_text("Saved here")
            return page

        title = "Tutorial with an unusually long name about conditional probability"
        events = [
            ("home", "Birthday", date(0), date(1), True),
            ("one", title, local(1, 9, 30), local(1, 10, 30), False),
            ("two", "<b>Lab</b> report", local(1, 14), local(1, 15), False),
            ("home", "Trip", date(2), date(4), True),
            ("one", "W" * 70, local(3, 11), local(3, 11), False),
        ]
        with running(binary, folder, True) as (_, url):
            page = visit(url, 600, 800)
            page.tap("#agenda")
            expect(page.locator("#agendaInfo")).to_contain_text(
                "open Quillperch on your Mac"
            )
            expect(page.locator("#busyInfo")).to_contain_text("Calendar unavailable")
            write(folder, events)
            refresh(page)
            expect(page.locator("#agendaDays h2")).to_have_count(4)
            expect(page.locator("#agendaDays h2").first).to_contain_text("Today")
            expect(page.locator("#agendaDays h2").nth(1)).to_contain_text("Tomorrow")
            what = page.locator("#agendaDays .what")
            expect(what).to_have_count(6)
            # The desk's own list: a trip of two days takes one row.
            soon = page.locator("#soonList p")
            page.evaluate("()=>{state.slot='calendar';save();page('home');tick()}")
            expect(soon).to_have_count(3)
            assert soon.all_inner_texts()[0].split("day")[0] == "To"
            expect(soon.nth(1)).to_contain_text("Tutorial")
            expect(soon.nth(2)).to_contain_text("<b>Lab</b> report")
            # Leave out one calendar, then one event. The page keeps both.
            page.tap("#soon button:nth-of-type(3)")
            page.tap("#pickDesk")
            picks = page.locator("#deskPick p")
            expect(picks).to_have_count(4 + 5)
            fits(page)
            assert page.evaluate("el('frame').scrollWidth <= innerWidth")
            shot(page, "pick")
            picks.nth(1).locator("button").tap()
            expect(picks.nth(1).locator("button")).to_have_text("Hidden")
            expect(picks.nth(4).locator("button")).to_have_text("Calendar hidden")
            picks.filter(has_text="Lab").locator("button").tap()
            # A choice made on the other device shows here at once.
            page.evaluate("()=>{window.kept=state.hide;state.hide='';tick()}")
            expect(picks.nth(1).locator("button")).to_have_text("Shown")
            page.evaluate("()=>{state.hide=window.kept;tick()}")
            expect(picks.nth(1).locator("button")).to_have_text("Hidden")
            # Calendars the Mac stops sharing leave the open list too.
            write(folder, [], calendars=[])
            refresh(page)
            expect(page.locator("#deskPick")).not_to_contain_text("Study")
            assert "Lab" not in page.text_content("#soonList")
            write(folder, events)
            refresh(page)
            expect(page.locator("#deskPick")).to_contain_text("Study")
            page.tap("#pickDesk")
            expect(page.locator("#deskPick")).to_be_hidden()
            assert page.inner_html("#deskPick") == ""
            expect(what).to_have_count(6)
            page.evaluate("()=>{page('home');tick()}")
            expect(soon).to_have_count(2)
            expect(soon.nth(0)).to_contain_text("Tutorial")
            expect(page.locator("#agenda")).to_contain_text("Tutorial")
            expect(page.locator("#connect")).to_have_text("Saved here")
            assert (
                "Lab" not in page.evaluate("state.hide")
                and len(page.evaluate("state.hide")) == 19
            )
            # An old copy says so. A long time never runs into the title.
            write(
                folder,
                [("one", "Overnight lab", local(-1, 9), local(1, 22, 30), False)],
                age=3 * 86400,
            )
            refresh(page)
            expect(soon.last).to_contain_text("Calendar last updated")
            page.evaluate(
                "()=>{document.body.className='quiet';document.body.setAttribute('data-length','small')}"
            )
            expect(soon.last).to_be_visible()
            assert page.evaluate(
                "[...document.querySelectorAll('.soonWhen')].every(e=>e.scrollWidth<=e.clientWidth+1)"
            )
            write(folder, events)
            refresh(page)
            expect(soon).to_have_count(2)
            # One meeting in two calendars. It leaves the desk only when both
            # are hidden, or when the meeting itself is.
            both = {
                "id": "both",
                "calendar": "one",
                "also": ["home"],
                "title": "Shared call",
                "start": local(1, 9),
                "end": local(1, 10),
                "allDay": False,
            }
            data = {
                "asof": int(time.time()),
                "calendars": CALENDARS[:2],
                "events": [both],
            }
            (folder / "agenda.new").write_text(json.dumps(data))
            (folder / "agenda.new").replace(folder / "agenda.json")
            refresh(page)
            hide = "marks=>{state.hide=marks.map(m=>deskMark(m[0],m[1])).join(' ');page('home');tick()}"
            for marks, shown in (
                ([], True),
                ([["c", "one"]], True),
                ([["c", "home"]], True),
                ([["c", "one"], ["c", "home"]], False),
                ([["e", "one\nShared call"]], False),
                ([["e", "home\nShared call"]], False),
            ):
                page.evaluate(hide, marks)
                assert ("Shared call" in page.text_content("#soonList")) == shown, marks
                assert ("Shared call" in page.text_content("#agenda")) == shown, marks
            # The picker agrees with the desk.
            page.evaluate(hide, [["c", "one"]])
            page.evaluate("()=>{schedule();pickDesk()}")
            call = picks.filter(has_text="Shared call").locator("button")
            expect(call).to_have_text("Shown")
            page.evaluate(
                "()=>{state.hide=[deskMark('c','one'),deskMark('c','home')].join(' ');tick()}"
            )
            expect(call).to_have_text("Calendar hidden")
            page.evaluate("()=>{pickDesk();state.hide='';page('home')}")
            # A calendar link that stopped answering says when it was read,
            # though the copy itself is new. The other calendar says nothing.
            stopped = int(time.time()) - 30 * 3600
            data["calendars"] = [
                dict(CALENDARS[0], read=str(int(time.time()) - 60)),
                dict(
                    CALENDARS[1],
                    name="Club",
                    account="Calendar link",
                    read=str(stopped),
                ),
            ]
            data["events"] = [
                dict(both, also=["home"], id="a", title="Class", calendar="home"),
                dict(both, id="b", title="Practice"),
            ]
            for row in data["events"]:
                del row["also"]
            (folder / "agenda.new").write_text(json.dumps(data))
            (folder / "agenda.new").replace(folder / "agenda.json")
            refresh(page)
            when = datetime.fromtimestamp(stopped)
            expect(soon.last).to_contain_text(
                f"Club last read {when:%a} {when.day} {when:%b}"
            )
            page.evaluate("schedule()")
            # A link is read every five minutes. That alone repaints nothing.
            keep = "() => ['agendaDays', 'deskPick'].map(id => { var e = el(id).firstChild; if (window.kept && window.kept[id] && !el(id).contains(window.kept[id])) return id + ' rebuilt'; (window.next = window.next || {})[id] = e; return '' }).join('')"
            page.evaluate(keep)
            page.evaluate("window.kept = window.next")
            for row in data["calendars"]:
                if "read" in row and row["name"] != "Club":
                    row["read"] = str(int(row["read"]) + 300)
            data["asof"] += 1
            (folder / "agenda.new").write_text(json.dumps(data))
            (folder / "agenda.new").replace(folder / "agenda.json")
            refresh(page)
            page.wait_for_timeout(300)
            assert (got := page.evaluate(keep)) == "", got
            assert page.evaluate("!!window.kept.agendaDays")
            page.evaluate("delete window.kept")
            expect(page.locator("#agendaInfo")).to_contain_text("Club was last read")
            expect(page.locator("#agendaInfo")).not_to_contain_text("Home")
            expect(what.filter(has_text="Practice")).to_contain_text("last read")
            expect(what.filter(has_text="Class")).not_to_contain_text("last read")
            fits(page)
            page.evaluate("()=>{state.hide=deskMark('c','one');page('home');tick()}")
            assert "last read" not in page.text_content("#soonList")
            write(folder, events)
            refresh(page)
            page.evaluate("()=>{state.hide='';tick()}")
            page.evaluate("()=>{state.hide='';state.slot='timer';save();schedule()}")
            expect(what).to_have_count(6)
            expect(what.nth(1)).to_have_text(title + "Study · first@example.com")
            # A title is text, whoever sent the invitation.
            expect(what.nth(2)).to_have_text(
                "<b>Lab</b> reportStudy · second@example.com"
            )
            expect(page.locator("#busyInfo")).to_be_hidden()
            assert "Calendar unavailable" not in page.text_content("#calendarInfo")
            fits(page)
            shot(page, "portrait-800")
            page.set_viewport_size({"width": 600, "height": 680})
            fits(page)
            shot(page, "portrait-680")

            # The person's own events stay separate, editable and saved.
            page.fill(
                "#when", (datetime.now() + timedelta(days=1)).strftime("%Y-%m-%d")
            )
            page.fill("#hour", "08:00")
            page.fill("#title", "Own event")
            page.tap("#event button")
            expect(page.locator("#agenda")).to_contain_text("Birthday")
            expect(page.locator("#agenda")).to_contain_text("Next · Today")
            shot(page, "home-680")
            write(folder, events[1:])
            refresh(page)
            expect(page.locator("#agenda")).to_contain_text("Own event")
            assert page.evaluate(
                "state.events.length === 1 && !JSON.stringify(state).includes('Birthday')"
            )
            page.tap("#agenda")
            page.tap("#events button")
            page.tap("#events button")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#panel > button")
            expect(page.locator("#agenda")).to_contain_text("Tutorial with")

            # The Kindle has no date or time picker. Both boxes are plain text
            # there, filled from the keyboard, so the owner types what they like.
            page.evaluate("schedule()")
            page.evaluate(
                "for (const id of ['when', 'hour']) document.getElementById(id).type = 'text'"
            )
            tomorrow = (datetime.now() + timedelta(days=1)).strftime("%Y-%m-%d")
            for typed, stored in (
                ("8:30", "08:30"),
                ("0830", "08:30"),
                ("10:30 PM", "22:30"),
                ("7pm", "19:00"),
                ("12 am", "00:00"),
                ("9.05", "09:05"),
            ):
                page.fill("#when", tomorrow)
                page.fill("#hour", typed)
                page.fill("#title", "Typed " + typed)
                page.tap("#event button")
                expect(page.locator("#connect")).to_have_text("Saved here")
                assert (
                    page.evaluate("state.events[state.events.length - 1].time")
                    == tomorrow + "T" + stored
                ), typed
                page.evaluate("schedule()")
            before = page.evaluate("state.events.length")
            for when, typed, title in (
                (tomorrow, "25:00", "x"),
                (tomorrow, "soon", "x"),
                (tomorrow, "", "x"),
                ("tomorrow", "09:00", "x"),
                ("2026-02-31", "09:00", "x"),
                (tomorrow, "09:00", "  "),
            ):
                page.fill("#when", when)
                page.fill("#hour", typed)
                page.fill("#title", title)
                page.tap("#event button")
                expect(page.locator("#eventHint")).to_be_visible()
                assert page.text_content("#eventHint").strip(), (when, typed, title)
                assert page.evaluate("state.events.length") == before
                expect(page.locator("#connect")).to_have_text("Saved here")
            page.evaluate(
                "page('home'); state.slot = 'calendar'; save(); rows(); tick()"
            )
            # Two whole days with one title are two events. One that lasts for
            # days, or comes back every day, is still one line.
            midnight = int(
                datetime.now()
                .replace(hour=0, minute=0, second=0, microsecond=0, tzinfo=UTC)
                .timestamp()
            )
            whole = lambda title, at, days=1: (
                CALENDARS[0]["id"],
                title,
                midnight + at * 86400,
                midnight + (at + days) * 86400,
                True,
            )
            write(
                folder,
                [whole("Bins", 2), whole("Bins", 9), whole("Camp", 3, 3)]
                + [whole("Pills", 4 + n) for n in range(5)],
            )
            refresh(page)
            until = time.time() + 5
            while (
                got := page.evaluate(
                    "readerDesk.agenda.upcoming(true).map(r => r.title).join()"
                )
            ) != "Bins,Camp,Pills,Bins":
                assert time.time() < until, got
                page.wait_for_timeout(50)
            # The Mac lost access. The desk says so and does not look empty.
            # The Mac says it once, so it still holds days later.
            write(folder, [], age=3 * 86400, calendars=[], off=True)
            refresh(page)
            expect(page.locator("#soonList")).to_contain_text("Calendar access is off")
            page.evaluate(
                "window.heldEvents = state.events; state.events = []; state.slot = 'timer'; rows(); tick()"
            )
            expect(page.locator("#agenda")).to_have_text("Calendar access is off")
            page.evaluate("schedule()")
            expect(page.locator("#agendaInfo")).to_contain_text("Calendars…")
            expect(page.locator("#agendaInfo")).to_contain_text("access is off")
            write(folder, events[1:])
            refresh(page)
            expect(page.locator("#agendaInfo")).not_to_contain_text("access is off")
            page.evaluate("state.events = heldEvents; rows(); tick()")
            # An unfinished event keeps its title for days, never its old date.
            yesterday = (datetime.now() - timedelta(days=1)).strftime("%Y-%m-%d")
            today = datetime.now().strftime("%Y-%m-%d")
            page.evaluate(
                "d => { page('home'); state.drafts = {event: {when: d, hour: '', title: 'Dentist'}}; el('when').value = d; el('title').value = 'Dentist'; whenGiven = undefined; schedule() }",
                yesterday,
            )
            assert (
                page.input_value("#when") == today
                and page.input_value("#title") == "Dentist"
            )
            # The Kindle slept on this page and woke the next day.
            page.evaluate(
                "d => { el('when').value = whenGiven = d; freshDate() }", yesterday
            )
            assert page.input_value("#when") == today
            # A date the owner typed stays, and a past one is asked about once.
            page.fill("#when", yesterday)
            page.evaluate("schedule()")
            assert page.input_value("#when") == yesterday
            page.fill("#hour", "09:00")
            page.tap("#event button")
            expect(page.locator("#eventHint")).to_contain_text("already past")
            assert page.evaluate("state.events.length") == before
            page.tap("#event button")
            assert page.evaluate("state.events.length") == before + 1
            page.evaluate(
                "state.events = state.events.filter(e => e.title !== 'Dentist'); save(); schedule()"
            )
            # A half-typed time is kept as a draft without being refused.
            page.fill("#hour", "10:30 PM")
            page.wait_for_timeout(700)
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.evaluate(
                "document.getElementById('event').reset(); for (const id of ['when', 'hour']) document.getElementById(id).type = id === 'when' ? 'date' : 'time'"
            )
            page.evaluate(
                "state.events = state.events.filter(e => e.title.indexOf('Typed ') !== 0); save()"
            )
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#panel > button")

            # Reading the same moment, the title wins over a plain busy time.
            page.evaluate(
                """start => {
              const t = Math.floor(Date.now() / 1000);
              connected = true;
              busy = {status: 'ok', source: 'Mac Calendar', checked: t, asof: t,
                until: start + 7200, intervals: [[start, start + 3600]]};
              tick();
            }""",
                events[1][2],
            )
            expect(page.locator("#agenda")).to_contain_text("Tutorial with")
            page.evaluate("busy.intervals[0][0] -= 600; tick()")
            expect(page.locator("#agenda")).to_contain_text("Busy")
            expect(page.locator("#busySlots")).not_to_be_empty()
            page.evaluate("clearSources(); tick()")

            # A device keeps 300 events. A fuller calendar is cut, and says where.
            many = [
                (
                    "home",
                    f"Class {i}",
                    midnight + i * 600,
                    midnight + i * 600 + 60,
                    False,
                )
                for i in range(300)
            ]
            write(folder, many[:299])
            refresh(page)
            page.evaluate("page('home');schedule()")
            expect(page.locator("#agendaDays button")).to_have_text("Show all 299")
            assert "not shown" not in page.locator("#agendaInfo").inner_text()
            write(folder, many)
            refresh(page)
            expect(page.locator("#agendaInfo")).to_contain_text(
                "are not shown. Choose fewer calendars"
            )
            page.evaluate("page('home')")
            write(folder, events)
            refresh(page)
            expect(page.locator("#agenda")).not_to_contain_text("Class")

            # Turned readers get the same page.
            for index in [2, 3]:
                page.tap("#faces")
                page.tap(f"#rotationOptions button:nth-child({index})")
                expect(page.locator("#connect")).to_have_text("Saved here")
                shot(page, f"home-turned-{index}")
                page.tap("#agenda")
                expect(what.first).to_be_visible()
                fits(page)
                shot(page, f"turned-{index}")
                page.tap("#panel > button")
            page.tap("#faces")
            page.tap("#rotationOptions button:nth-child(1)")

            # A busy fortnight starts short and opens in full on request.
            write(
                folder,
                [
                    (
                        "home",
                        f"Item {i}",
                        local(1 + i // 5, 8 + i % 5),
                        local(1 + i // 5, 9 + i % 5),
                        False,
                    )
                    for i in range(40)
                ],
            )
            refresh(page)
            page.tap("#agenda")
            expect(what).to_have_count(12)
            page.get_by_role("button", name="Show all 40").focus()
            page.keyboard.press("Enter")
            expect(what).to_have_count(40)
            focused = page.locator("#agendaDays .slot:focus .what")
            assert focused.evaluate("e => e.firstChild.textContent") == "Item 12"
            page.evaluate("el('frame').scrollTop = 0; scrollTo(0, 0)")
            expect(page.locator("#event")).not_to_be_in_viewport()
            page.tap("#addEvent")
            expect(page.locator("#when")).to_be_focused()
            expect(page.locator("#event")).to_be_in_viewport(ratio=0.99)
            page.tap("#panel > button")

            # Yesterday's copy still works and says how old it is.
            write(folder, events[1:], age=30 * 3600)
            refresh(page)
            expect(page.locator("#agenda")).to_contain_text("Stale · ")
            page.tap("#agenda")
            expect(page.locator("#agendaInfo")).to_contain_text("Last updated")
            expect(what).to_have_count(5)
            shot(page, "old-copy")
            write(folder, [], calendars=[])
            refresh(page)
            expect(what).to_have_count(0, timeout=4000)
            expect(page.locator("#agenda")).not_to_contain_text("Tutorial")
            write(folder, events)
            refresh(page)
            expect(what).to_have_count(6, timeout=4000)
            page.route("**/v2/agenda", lambda route: route.fulfill(status=403))
            refresh(page)
            expect(what).to_have_count(0, timeout=4000)
            expect(page.locator("#agenda")).not_to_contain_text("Birthday")
            page.unroute("**/v2/agenda")
            page.reload()
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#agenda")
            expect(what).to_have_count(6)
            # A damaged file is ignored, and unticking everything clears the page.
            (folder / "agenda.json").write_text('{"asof":1}')
            refresh(page)
            expect(what).to_have_count(0)
            write(folder, events)
            refresh(page)
            expect(what).to_have_count(6)
            write(folder, [], calendars=[])
            refresh(page)
            expect(what).to_have_count(0)
            write(folder, [])
            refresh(page)
            expect(page.locator("#agendaInfo")).to_have_text(
                "No events in the next 14 days."
            )
            write(folder, events)
            targets(page)
            page.close()
        # The copy survives a restart, and older engines draw it too.
        with running(binary, folder) as (_, url):
            page = visit(url, 600, 680, legacy=True)
            expect(page.locator("#agenda")).to_contain_text("Birthday")
            page.tap("#agenda")
            expect(page.locator("#agendaDays .what")).to_have_count(6)
            fits(page)
            shot(page, "older-engine")
            # Day cycle puts focus first in the working day, here as on the Mac.
            tops = page.evaluate("""() => {
              page('home');
              const look = theme => {
                state.theme = theme; tick();
                document.body.classList.remove('morning', 'evening', 'night');
                document.body.classList.add('study');
                const box = id => el(id).getBoundingClientRect(), a = box('focus'), b = box('priorities');
                return [a.top, a.bottom, b.top, b.bottom, a.width, b.width, el('work').getBoundingClientRect().width];
              };
              const was = state.theme, got = [look('auto'), look('quiet')];
              state.theme = was; tick();
              return got;
            }""")
            auto, quiet = tops
            assert auto[1] <= auto[2] + 1 and quiet[3] <= quiet[0] + 1, tops
            assert auto[4] == auto[5] == auto[6], tops
            targets(page)
            # Its fonts have no emoji. The saved words and event times stay.
            page.evaluate("state.tasks[0] = '🚀 Ship ✅'; save(); rows(); tick()")
            expect(page.locator("#rows")).to_contain_text("Ship ✔")
            expect(page.locator("#rows")).not_to_contain_text("🚀")
            assert page.evaluate("state.tasks[0]") == "🚀 Ship ✅"
            # Every way of drawing someone's words goes through the same rule.
            assert page.evaluate("""() => {
              const box = document.body.appendChild(document.createElement('div'));
              box.id = 'emojiCheck';
              renderPin(box, '# 🚀 Pin\\n\\n🚀 line');
              addNode(box, 'p', '', '🚀 view');
              node('p', 'emojiCheck', '🚀 node');
              const text = Array.from(box.children).map(x => x.textContent.trim());
              box.remove();
              return text;
            }""") == ["Pin", "line", "view", "node"]
            # A ten day reminder that repeats daily shows once a day, and an
            # event with the same words in another calendar still shows.
            write(
                folder,
                [("home", "⚠️ Renew 🪳", date(i), date(i + 10), True) for i in range(3)]
                + [("one", "⚠️ Renew 🪳", date(0), date(1), True)],
            )
            refresh(page)
            expect(page.locator("#agenda")).to_contain_text("⚠ Renew")
            expect(page.locator("#agenda")).not_to_contain_text("🪳")
            page.tap("#agenda")
            what = page.locator("#agendaDays .what")
            expect(what).to_have_count(12)
            expect(page.get_by_role("button", name="Show all 13")).to_be_visible()
            assert what.first.evaluate("e => e.firstChild.textContent") == "⚠ Renew"
            write(folder, events)
            refresh(page)
            page.close()
        with running(desktop, folder) as (_, url):
            page = visit(url, 1040, 720)
            page.click("#agenda")
            expect(page.locator("#agendaDays .what")).to_have_count(6)
            # Copied events are listed above, so this line speaks of one's own.
            expect(page.locator("#events")).to_have_text(
                "You have not added any events."
            )
            fits(page)
            shot(page, "mac")
            write(folder, [], calendars=[])
            refresh(page)
            expect(page.locator("#agendaInfo")).to_contain_text("choose Calendars…")
            shot(page, "mac-empty")
            targets(page)
            page.evaluate("deskLook.layout('wide')")
            for width, height in [(600, 550), (660, 940), (860, 605), (1040, 720)]:
                page.set_viewport_size({"width": width, "height": height})
                targets(page)
            page.click("#agenda")
            shot(page, "mac-wide-empty")
            write(folder, events)
            refresh(page)
            expect(page.locator("#agendaDays .what")).to_have_count(6)
            shot(page, "mac-wide")
            page.click("#addEvent")
            expect(page.locator("#when")).to_be_focused()
            expect(page.locator("#event")).to_be_in_viewport(ratio=0.99)
            page.close()
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_calendar_page()
    print("Copied calendars, own events, old copies, dates and layouts passed")
