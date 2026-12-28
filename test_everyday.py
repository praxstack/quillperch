"""Everyday mistakes on the desk: a slip of the finger, a typo, a card nobody needs."""

import subprocess
import sys
import tempfile
from datetime import date, timedelta
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_sync import desk, open_page


def test_everyday():
    with tempfile.TemporaryDirectory(prefix="px") as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        server = root / "server"
        subprocess.run([sys.executable, "kindle/offline/build.py", server], check=True)
        errors, wrong = [], []
        with desk(server, root / "desk") as (_, url):
            browser = pw.chromium.launch()
            page = open_page(browser, url, 600, 800, errors)
            page.set_default_timeout(30000)

            def check(name):
                def run(step):
                    try:
                        step()
                    except Exception as error:  # noqa: BLE001 Every step reports, not only the first.
                        wrong.append(
                            f"{name}: {(str(error) or repr(error)).splitlines()[0]}"
                        )
                        page.evaluate("page('home');show('edit',false)")

                return run

            def saved():
                expect(page.locator("#connect")).to_have_text("Saved here")

            def row(n):
                return page.locator("#rows .row").nth(n).locator("button").nth(1)

            def write(n, text):
                row(n).tap()
                page.fill("#task", text)
                page.locator("#edit button").first.tap()
                saved()

            write(0, "Read chaptr two")
            page.evaluate(
                "state.step0={task:'Read chaptr two',text:'Open the book'};save()"
            )
            page.locator("#rows .mark").first.tap()

            @check("a corrected typo keeps the tick and the next step")
            def _():
                write(0, "Read chapter two")
                assert (
                    page.evaluate(
                        "[state.done[0],state.step0.task,state.step0.text].join()"
                    )
                    == "true,Read chapter two,Open the book"
                )

            @check("saving with nothing changed keeps the tick")
            def _():
                row(0).tap()
                page.locator("#edit button").first.tap()
                saved()
                assert page.evaluate("state.done[0]") is True

            @check("the keyboard stays on the priority after Save and Cancel")
            def _():
                assert page.evaluate(
                    "document.activeElement===el('rows').children[0].lastChild"
                )
                row(1).tap()
                page.get_by_role("button", name="Cancel").tap()
                assert page.evaluate(
                    "document.activeElement===el('rows').children[1].lastChild"
                )

            @check("another number or name is another priority")
            def _():
                said = "[%s].map(function(x){return sameWork(x[0],x[1])}).join()"
                other = [
                    ("Read chapter 3", "Read chapter 4"),
                    ("Problem set 1", "Problem set 2"),
                    ("Set 12", "Set 1"),
                    ("Email Prof Rao", "Email Prof Das"),
                    ("Write essay", "Write essay plan"),
                    ("Essay part A", "Essay part B"),
                    ("Call Mum", "Call Tom"),
                    ("Solve 1.5", "Solve 15"),
                    ("Read part II", "Read part III"),
                    ("Section IV", "Section VI"),
                ]
                slip = [
                    ("Problem st 1", "Problem set 1"),
                    ("Teh essay", "The essay"),
                    ("read notes", "Read notes."),
                    ("Lab report", "Lab  report"),
                ]
                for pairs, want in ((other, "false"), (slip, "true")):
                    assert page.evaluate(
                        said % ",".join(str(list(p)) for p in pairs)
                    ) == ",".join([want] * len(pairs)), want

            @check("the box says what an empty Save does")
            def _():
                row(0).tap()
                assert (
                    page.get_attribute("#task", "placeholder")
                    == "Leave empty to remove"
                )
                page.get_by_role("button", name="Cancel").tap()
                row(2).tap()
                assert (
                    page.get_attribute("#task", "placeholder")
                    == "What do you want to finish?"
                )
                page.get_by_role("button", name="Cancel").tap()

            @check("tomorrow is the day after today")
            def _():
                assert page.evaluate("isNaN(Date.parse('2026-12-27'))")
                assert (
                    page.evaluate(
                        "(Date.parse(offset(1)+'T00:00:00Z')-Date.parse(day()+'T00:00:00Z'))/86400000"
                    )
                    == 1
                )

            @check("the next event says its day in words")
            def _():
                for days, word in ((0, "Today"), (1, "Tomorrow")):
                    page.evaluate(
                        "n=>{state.events=[{id:'c'.repeat(32),time:offset(n)+'T23:58',title:'Quiz'}];save();tick()}",
                        days,
                    )
                    expect(page.locator("#agenda")).to_contain_text(word)
                page.evaluate(
                    "state.events=[{id:'c'.repeat(32),time:offset(3)+'T23:58',title:'Quiz'}];save();tick()"
                )
                expect(page.locator("#agenda")).to_have_text(
                    __import__("re").compile("(Sun|Mon|Tue|Wed|Thu|Fri|Sat) [0-9]+ ")
                )
                page.evaluate("state.events=[];save();tick()")

            @check("other words are another priority")
            def _():
                write(0, "Buy milk")
                assert page.evaluate("state.done[0]") is False
                assert page.evaluate("state.step0.task") != "Buy milk"

            @check("an empty Save removes a priority")
            def _():
                write(0, "")
                assert page.evaluate("state.tasks[0]") == ""
                assert not page.locator("#edit").is_visible()
                page.reload()
                expect(row(0)).to_have_text("Add priority 1")

            @check("a running session asks before another length ends it")
            def _():
                page.locator("#start").tap()
                for name, minutes in (("50 min", 50), ("Break", 5)):
                    button = page.locator(f'#controls [data-minutes="{minutes}"]')
                    button.tap()
                    expect(button).to_have_text("Tap again")
                    assert page.evaluate("!!state.end && state.duration===25")
                    page.locator("#date").tap()
                    expect(button).to_have_text(name)
                button.tap()
                button.tap()
                assert page.evaluate("!state.end && state.rest && state.duration===5")
                expect(button).to_have_text("Break")
                page.locator('#controls [data-minutes="25"]').tap()
                assert page.evaluate("state.duration") == 25

            @check("a ticked thought can come back")
            def _():
                page.locator("#capture").tap()
                page.fill("#thought", "Ask about the exam")
                page.tap("#captureForm button")
                page.locator("#captureList [aria-pressed=false]").tap()
                page.locator("#captureList [aria-pressed=true]").tap()
                expect(
                    page.locator("#captureList [aria-pressed=false]")
                ).to_contain_text("Ask about the exam")
                page.locator("#captureList [aria-pressed=true]").tap()
                expect(page.locator("#captureList [aria-pressed=false]")).to_have_count(
                    1
                )
                saved()

            @check("an event and a line of your own need a second tap to go")
            def _():
                page.evaluate(
                    "state.events=[{id:newEventID([]),time:day()+'T23:50',title:'Quiz'}];state.myQuotes=[{id:'a'.repeat(32),text:'Slow is smooth',by:''}];save();schedule()"
                )
                page.locator("#events button").first.tap()
                expect(page.locator("#events")).to_contain_text("Quiz")
                page.locator("#events button").first.tap()
                expect(page.locator("#events")).not_to_contain_text("Quiz")
                page.evaluate("quoteLibrary('mine')")
                page.locator(".quoteDrop").tap()
                expect(page.locator(".quoteDrop")).to_have_count(1)
                page.locator(".quoteDrop").tap()
                expect(page.locator(".quoteDrop")).to_have_count(0)
                saved()

            @check("coming events are listed first and past ones on request")
            def _():
                page.evaluate(
                    "state.events=[[-2,'Old quiz'],[0,'Lab'],[1,'Exam']].map(function(x,i){return {id:(''+i).repeat(32),time:offset(x[0])+'T09:00',title:x[1]}});save();schedule()"
                )
                assert "Old quiz" not in page.locator("#events").inner_text()
                page.get_by_role("button", name="Show 1 past event").tap()
                expect(page.locator("#events")).to_contain_text("Old quiz")
                text = page.locator("#events").inner_text()
                assert text.index("Lab") < text.index("Exam") < text.index("Old quiz")

            @check("a card can be corrected and removed, and the samples can go")
            def _():
                page.evaluate(
                    "state.extra=[['My revision','Capital of Peru','Lma']];save();tick();review()"
                )
                page.get_by_role("button", name="Hide the sample cards").tap()
                saved()
                expect(page.locator("#question")).to_have_text("Capital of Peru")
                page.get_by_role("button", name="Correct").tap()
                assert page.input_value("#a") == "Lma"
                page.fill("#a", "Lima")
                page.locator("#addcard button").tap()
                saved()
                assert (
                    page.evaluate("due().map(function(c){return c.answer}).join()")
                    == "Lima"
                )
                gone = page.get_by_role("button", name="Remove card")
                gone.tap()
                page.get_by_role("button", name="Tap again to remove").tap()
                saved()
                expect(page.locator("#question")).to_have_text(
                    "No cards due right now."
                )
                page.reload()
                saved()
                assert page.evaluate("due().length") == 0
                page.evaluate("review()")
                page.get_by_role("button", name="Bring back the sample cards").tap()
                assert page.evaluate("due().length") == 7

            @check("a correction stays with its own card")
            def _():
                page.evaluate(
                    "state.extra=state.extra.concat([['My revision','First','1'],['My revision','Second','2']]);retire(sampleCards());save();review()"
                )
                expect(page.locator("#question")).to_have_text("First")
                page.fill("#q", "Half typed")
                page.get_by_role("button", name="Correct").tap()
                assert page.input_value("#q") == "Half typed"
                page.get_by_role(
                    "button", name="Tap again to replace what you typed"
                ).tap()
                assert page.input_value("#q") == "First"
                expect(page.locator("#addcard button")).to_have_text("Save correction")
                # The other device adds a card in front and this page shows another one.
                page.evaluate(
                    "state.extra.splice(state.extra.length-2,0,['My revision','Between','0']);active=due().filter(function(c){return c.question==='Second'})[0];page('home');review()"
                )
                page.fill("#a", "one")
                page.locator("#addcard button").tap()
                saved()
                assert (
                    page.evaluate(
                        "due().map(function(c){return c.question+c.answer}).sort().join()"
                    )
                    == "Between0,Firstone,Second2"
                )
                expect(page.locator("#addcard button")).to_have_text("Add card")
                page.get_by_role("button", name="Correct").tap()
                page.get_by_role("button", name="Cancel correction").tap()
                assert (
                    page.input_value("#q") == "" and page.evaluate("due().length") == 3
                )
                page.get_by_role("button", name="Correct").tap()
                page.fill("#q", "")
                page.fill("#a", "")
                expect(page.locator("#addcard button")).to_have_text("Add card")

            @check("the card tools act on the card on show")
            def _():
                page.evaluate(
                    "active=due().filter(function(c){return c.question==='Second'})[0]"
                )
                page.get_by_role("button", name="Remove card").tap()
                page.get_by_role("button", name="Tap again to remove").tap()
                saved()
                assert (
                    page.evaluate(
                        "due().some(function(c){return c.question==='Second'})"
                    )
                    is False
                )

            @check("a plan left as suggested is no plan")
            def _():
                page.evaluate("page('home')")
                write(0, "Draft essay")
                write(1, "Wash up")
                page.locator("#rows .mark").nth(1).tap()
                page.locator("#planning").tap()
                boxes = page.locator("#next input")
                assert [boxes.nth(i).input_value() for i in range(2)] == [
                    "Draft essay",
                    "",
                ]
                page.fill("#notes", "Good day")
                page.tap("#journal button")
                saved()
                assert (
                    page.evaluate("!state.tomorrow && state.journal[day()]")
                    == "Good day"
                )

            @check("a saved day one ahead does not lock the desk")
            def _():
                ahead = (date.today() + timedelta(days=1)).isoformat()
                after = (date.today() + timedelta(days=2)).isoformat()
                assert page.evaluate(f"state.day='{ahead}';[day(),offset(1)]") == [
                    ahead,
                    after,
                ]

            @check("a desk without a location shows no empty sunrise")
            def _():
                bare = page.evaluate(
                    """()=>{var bad=[];state.solar=null;['quiet','press','clean','auto','pixel','shelf','type','blueprint','botanical','month'].forEach(function(theme){
                      ['digital','both','analogue'].forEach(function(face){ state.theme=theme;state.face=face;tick();
                        ['sun','watchSun'].forEach(function(id){ var e=el(id); if(e&&e.offsetHeight&&/Sunrise/.test(e.innerText)) bad.push(theme+' '+face) }) }) });return bad}"""
                )
                assert not bare, bare

            browser.close()
        assert not errors, errors
        assert not wrong, "\n" + "\n".join(wrong)


if __name__ == "__main__":
    test_everyday()
