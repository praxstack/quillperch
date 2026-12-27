"""Run with uv run --with playwright python test_display.py."""

from pathlib import Path

from playwright.sync_api import expect, sync_playwright

SCRIPT = Path(__file__).with_name("display.js")
MOCK = """
window.calls = 0;
window.tokens = [];
function grant() {
    const token = new EventTarget();
    token.release = () => {
        token.released = true;
        token.dispatchEvent(new Event('release'));
        return Promise.resolve();
    };
    tokens.push(token);
    return token;
}
Object.defineProperty(navigator, 'wakeLock', {value: {
    request(kind) {
        if (kind !== 'screen') throw Error('wrong kind');
        calls++;
        return Promise.resolve(grant());
    }
}});
"""
WINDOWED = """
for (const key of ['requestFullscreen','webkitRequestFullscreen','webkitRequestFullScreen',
                   'mozRequestFullScreen','msRequestFullscreen']) document.documentElement[key] = null;
"""


def test_display():
    errors = []
    with sync_playwright() as p:
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = p.chromium.launch(executable_path=str(shells[-1]) if shells else None)

        def start(setup):
            page = browser.new_page()
            page.on("pageerror", lambda error: errors.append(str(error)))
            page.set_content(
                '<button id="display">Desk mode</button><span id="displayStatus"></span>'
            )
            page.add_script_tag(content=setup)
            page.add_script_tag(path=SCRIPT)
            page.evaluate("initDisplay()")
            button = page.locator("#display")
            expect(button).to_have_attribute("aria-pressed", "false")
            button.click()
            expect(page.locator("body")).to_have_attribute("data-desk", "on")
            return page.evaluate, button, page.locator("#displayStatus")

        # Real Chromium fullscreen, simulated wake lock.
        run, button, status = start(MOCK)
        expect(status).to_have_text("Full · wake locked")
        assert run("document.fullscreenElement === document.documentElement")
        run("tokens[0].release()")
        expect(status).to_have_text("Full · may sleep")
        run("window.dispatchEvent(new Event('focus'))")
        expect(status).to_have_text("Full · wake locked")
        run("document.exitFullscreen()")
        expect(status).to_have_text("Window · wake locked")
        run("""window.hide = hidden => {
            Object.defineProperty(document, 'hidden', {configurable:true, value:hidden});
            document.dispatchEvent(new Event('visibilitychange'));
        }; hide(true)""")
        assert run("tokens[1].released")
        expect(status).to_have_text("Window · may sleep")
        run("hide(false); hide(false)")
        assert run("calls") == 3
        expect(status).to_have_text("Window · wake locked")
        button.click()
        assert run("tokens[2].released && !document.body.hasAttribute('data-desk')")
        expect(status).to_be_empty()
        button.click()
        expect(status).to_have_text("Full · wake locked")
        button.click()
        expect(status).to_be_empty()
        assert run("!document.fullscreenElement && tokens[3].released")

        run, button, status = start(
            WINDOWED + "Object.defineProperty(navigator,'wakeLock',{value:null})"
        )
        expect(status).to_have_text("Window · may sleep")
        expect(status).to_have_attribute(
            "title", "Fullscreen unavailable. Wake lock unavailable"
        )
        button.click()
        expect(button).to_have_text("Desk mode")

        for failure in ["return Promise.reject(Error())", "throw Error()"]:
            run, button, status = start(
                MOCK
                + """
                navigator.wakeLock.request = document.documentElement.requestFullscreen =
                function () {"""
                + failure
                + "};"
            )
            expect(status).to_have_text("Window · may sleep")
            expect(status).to_have_attribute(
                "title", "Fullscreen request failed. Wake lock request failed"
            )
            button.click()
            expect(status).to_be_empty()

        run, button, status = start(
            WINDOWED
            + MOCK
            + """
            Object.defineProperty(document, "webkitIsFullScreen", {writable:true, value:false});
            document.documentElement.webkitRequestFullScreen = function () {
                document.webkitIsFullScreen = true;
                document.dispatchEvent(new Event('webkitfullscreenchange'));
            };
            document.webkitCancelFullScreen = function () {
                document.webkitIsFullScreen = false;
                document.dispatchEvent(new Event('webkitfullscreenchange'));
            };
            document.webkitExitFullscreen = null;
            document.exitFullscreen = null;
            navigator.wakeLock.request = () => new Promise(resolve => window.finish = resolve);
        """
        )
        expect(status).to_have_text("Full · may sleep")
        button.click()
        run("finish(grant())")
        assert run("tokens[0].released && !document.webkitIsFullScreen")
        expect(status).to_be_empty()
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_display()
    print("Display checks passed")
