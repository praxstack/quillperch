"""Deterministic desk rollover and clock incidents using a disposable helper."""

import shutil
import subprocess
import sys
import tempfile
from datetime import UTC, datetime
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_offline import running


def test_rollover():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        binary = Path(tmp) / "pilot"
        store = Path(tmp) / "desk"
        # Drive the helper and the browser together. No clock override is
        # compiled into the distributed binary or exposed over HTTP.
        source = Path(tmp) / "src"
        offline = source / "kindle/offline"
        shutil.copytree("kindle/offline", offline)
        shutil.copytree("kindle/internal/store", source / "kindle/internal/store")
        for ext in ("*.js", "*.css", "index.html"):
            for path in Path.cwd().glob(ext):
                shutil.copy(path, source / path.name)
        sample = Path(tmp) / "time"

        def advance(seconds, elapsed=0):
            pending = sample.with_suffix(".new")
            pending.write_text(f"{seconds} {1000 + elapsed * 1000}")
            pending.replace(sample)

        main = offline / "main.go"
        real = "func deskNow() time.Time { return time.Now().In(deskZone()) }"
        assert main.read_text().count(real) == 1
        main.write_text(
            main.read_text().replace(
                real,
                f"""
        func fixtureTime() (int64, int64) {{
            var seconds, uptime int64
            b,err:=os.ReadFile(`{sample}`)
            if err!=nil {{panic(err)}}
            if _,err=fmt.Sscan(string(b),&seconds,&uptime);err!=nil {{panic(err)}}
            return seconds, uptime
        }}
        func deskNow() time.Time {{
            seconds,_:=fixtureTime()
            return time.Unix(seconds,0).UTC()
        }}
        func fixtureUptime() int64 {{
            _,up:=fixtureTime()
            return up
        }}""",
            )
        )
        # The browser, wall clock and continuous clock can move independently.
        for name in ("main.go", "commands.go"):
            source_file = offline / name
            source_file.write_text(
                source_file.read_text().replace("readerUptime()", "fixtureUptime()")
            )
        subprocess.run([sys.executable, offline / "build.py", binary], check=True)
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        # Match the initial desk day persisted by the helper before simulating UTC.
        day = datetime.now().date()
        stamp = int(
            datetime(day.year, day.month, day.day, 23, 50, tzinfo=UTC).timestamp()
        )
        advance(stamp)
        with running(binary, store, True) as (proc, url):
            page = browser.new_page(
                has_touch=True,
                viewport={"width": 600, "height": 680},
                timezone_id="UTC",
            )
            page.set_default_timeout(30000)
            errors = []
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.add_init_script("""window.elapsed=0; window.skew=0;
                const base=Date.now();
                Date.now=()=>base+elapsed+skew;
                Object.defineProperty(performance,"now",{value:()=>elapsed});""")
            page.goto(url)
            saved = page.locator("#connect")
            expect(saved).to_have_text("Saved here")
            page.evaluate("""()=>{
              state.solar=[515,-1];
              update();
              window.solarDays=[];
              const compute=solarTimes;
              window.solarTimes=(date,...args)=>{solarDays.push(date);return compute(date,...args)};
              state.tasks[0]="Old";
              state.tomorrow={date:offset(1),tasks:["New","","",""]};
              state.done=[true];
              rows();save();tick();
            }""")
            page.tap("#start")
            page.tap(".row button + button")
            page.fill("#task", "Private draft")
            expect(saved).to_have_text("Saved here")
            advance(stamp + 660, 660)
            page.evaluate("elapsed=11*60000")
            page.fill("#task", "Private draft after midnight")
            assert page.evaluate("state.drafts.task0.day") == day.isoformat()
            page.evaluate("tick()")
            assert page.evaluate(
                "state.tasks[0]==='New' && !state.done[0] && !state.tomorrow"
            )
            assert page.evaluate(
                "solarDays.includes(day()) && el('rise').textContent===solarLabels(state.solar)[0]"
            )
            assert not page.is_visible("#edit"), (
                "midnight left an old editor on a new task"
            )
            page.tap(".row button + button")
            expect(page.get_by_role("dialog")).to_contain_text(
                "Private draft after midnight"
            )
            page.get_by_role("button", name="Keep both").tap()
            assert page.evaluate(
                "state.tasks[0]==='New' && state.drafts.task0.value==='Private draft after midnight'"
            )
            advance(stamp + 1800, 1800)
            page.evaluate("elapsed=30*60000;tick();tick()")
            assert page.evaluate(
                "state.history[day()]===25 && state.count===1 && !state.end"
            )
            expect(saved).to_have_text("Saved here")
            for _ in range(2):
                page.reload()
                expect(saved).to_have_text("Saved here")
                assert page.evaluate("state.history[day()]===25 && state.count===1")
            page.tap("#faces")
            page.tap("#rotationOptions button:nth-child(3)")
            page.tap(".row button + button")
            page.get_by_role("button", name="Use draft today").tap()
            assert page.input_value("#task") == "Private draft after midnight"
            page.tap("#edit button")
            assert page.evaluate(
                "state.tasks[0]==='Private draft after midnight' && !state.drafts.task0"
            )
            page.evaluate("""()=>{
              state.drafts.plan={day:offset(-1),notes:"Yesterday's note",tasks:["Stale plan","","",""]};
              state.tomorrow={date:offset(1),tasks:["Keep tomorrow","","",""]};
              save();tick()
            }""")
            page.tap("#planning")
            page.tap("#journal button")
            expect(page.get_by_role("dialog")).to_contain_text("Earlier reflection")
            page.get_by_role("button", name="Keep draft").tap()
            assert page.evaluate("!!state.drafts.plan && !state.journal[offset(-1)]")
            page.tap("#journal button")
            page.get_by_role("button", name="Save note only").tap()
            assert page.evaluate("""state.journal[offset(-1)]==="Yesterday's note" &&
                state.tomorrow.tasks[0]==="Keep tomorrow" && !state.drafts.plan""")
            page.tap("#start")
            # A subsecond start can reload against a whole-second server epoch.
            advance(stamp + 1801, 1801)
            page.evaluate("elapsed=800")
            page.tap("#start")
            page.tap("#start")
            expect(saved).to_have_text("Saved here")
            page.reload()
            expect(page.locator("#start")).to_have_text("Pause")
            expect(page.locator("#remaining")).to_have_text("25 min")
            page.tap("#start")
            assert page.evaluate("state.left===1500")
            expect(saved).to_have_text("Saved here")
            page.tap("#start")
            advance(stamp + 1861, 1861)
            page.evaluate("elapsed=60000;tick();skew=86400000;tick();tick()")
            expect(page.get_by_role("dialog")).to_contain_text("Check clock")
            assert page.evaluate(
                "!state.end && state.left===1440 && Object.values(state.history).length===1"
            )
            page.evaluate("skew=0")
            page.get_by_role("button", name="Recheck").tap()
            expect(saved).to_have_text("Saved here")
            assert page.evaluate(
                "!state.end && state.left===1440 && state.history[day()]===25"
            )
            advance(stamp + 1800 - 86400, 1861)
            page.reload()
            expect(page.get_by_role("dialog")).to_contain_text("Check clock")
            assert page.evaluate(
                "state.day!==now().toISOString().slice(0,10) && state.tasks[0]==='Private draft after midnight'"
            )
            assert not page.get_by_role(
                "button", name="Use displayed date"
            ).is_visible()
            page.get_by_role("button", name="Exit desk").tap()
            assert proc.wait(timeout=5) == 0
            assert not errors, errors
        for season, utc, zone_offset, after in [
            ("spring", "2026-03-08T06:55:00+00:00", -5, "3:10 AM"),
            ("fall", "2026-11-01T05:55:00+00:00", -4, "1:10 AM"),
        ]:
            season_start = int(datetime.fromisoformat(utc).timestamp())
            advance(season_start)
            with running(binary, Path(tmp) / season, True) as (proc, url):
                page = browser.new_page(has_touch=True, timezone_id="America/New_York")
                page.on("pageerror", lambda e: errors.append(str(e)))

                def transition(route, *, instant=utc, offset=zone_offset):
                    response = route.fetch()
                    view = response.json()
                    view["epoch"] = int(datetime.fromisoformat(instant).timestamp())
                    view["offset"] = offset * 3600
                    view["state"].update(day=instant[:10], face="both", format="12")
                    route.fulfill(response=response, json=view)

                page.route("**/v2/session", transition)
                page.add_init_script("""window.elapsed=0;
                    const base=Date.now();
                    Date.now=()=>base+elapsed;
                    Object.defineProperty(performance,"now",{value:()=>elapsed});""")
                page.goto(url)
                expect(page.locator("#watchTime")).to_have_text("1:55 AM")
                page.tap("#start")
                # A save still on its way when the clock jumps is refused by design.
                expect(page.locator("#connect")).to_have_text("Saved here")
                advance(season_start + 900, 900)
                page.evaluate("elapsed=900000;tick()")
                expect(page.locator("#watchTime")).to_have_text(after)
                assert page.evaluate(
                    "state.end-deskEpoch()===600000 && day()===state.day"
                )
                page.tap("#start")
                expect(page.locator("#connect")).to_have_text("Saved here")
                assert page.evaluate("state.left===600 && !state.end")
                page.tap("#display")
                assert proc.wait(timeout=5) == 0
                assert not errors, errors
                page.close()
        browser.close()


if __name__ == "__main__":
    test_rollover()
    print("Midnight, draft choice, restart, clock jumps and single credit passed")
