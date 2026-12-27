"""Desktop-only enrollment and end-to-end delivery with synthetic loopback sources."""

import shutil
import socket
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

from playwright.sync_api import expect, sync_playwright


def test_link():
    with (
        tempfile.TemporaryDirectory() as work,
        sync_playwright() as pw,
        ExitStack() as stack,
    ):
        root = Path(work).resolve()
        binary = root / "pilot"
        subprocess.run([sys.executable, "kindle/offline/build.py", binary], check=True)
        mac, reader = root / "mac", root / "reader"
        backups = root / "copies"
        backups.mkdir(mode=0o700)

        def link(action, home, *args):
            result = subprocess.run(
                [binary, "-link", action, "-home", home, *args],
                capture_output=True,
                timeout=10,
                check=False,
            )
            assert result.returncode == 0, action
            return result.stdout.decode().strip()

        mac_id = link("create", mac, "-role", "mac")
        reader_id = link("create", reader, "-role", "reader")
        for home, role, other, expected in [
            (reader, "reader", mac, mac_id),
            (mac, "mac", reader, reader_id),
        ]:
            link(
                "enroll",
                home,
                "-role",
                role,
                "-public",
                other / "public.pem",
                "-fingerprint",
                expected,
            )
        script = root / "peer_feeds.py"
        shutil.copyfile("peer_feeds.py", script)
        (root / "desk.py").write_text("""import time
from pathlib import Path
def calendar_data():
    Path(__file__).with_name('calendar-called').touch()
    t=int(time.time())
    return dict(status='ok',checked=t,asof=t,source='Mac Calendar',until=t+3600,intervals=[[t+60,t+1800]],title='Never transmitted')
""")
        (root / "kitestring.py").write_text("""from pathlib import Path
def snapshot():
    Path(__file__).with_name('timer-called').touch()
    return dict(status='running',kind='focus',remaining=1200)
""")

        def start(*args):
            proc = subprocess.Popen(
                [binary, *args],
                cwd=root,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )

            def stop():
                if proc.poll() is None:
                    proc.terminate()
                    proc.wait(timeout=6)
                proc.stdout.close()
                proc.stderr.close()

            stack.callback(stop)
            return proc

        if sys.platform == "darwin":
            # The native receiver must stay off the LAN without an eligible
            # interface and exit as soon as its supervising app disappears.
            args = [
                binary,
                "-link",
                "receive",
                "-home",
                mac,
                "-accept-backups",
                backups,
                "-bonjour",
                "nonexistent-test-interface",
            ]
            with subprocess.Popen(
                args, cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE
            ) as waiting:
                try:
                    time.sleep(0.25)
                    assert waiting.poll() is None
                    waiting.stdin.close()
                    assert waiting.wait(timeout=5) == 0
                    assert waiting.stdout.read() == b""
                finally:
                    if waiting.poll() is None:
                        waiting.kill()
            # Feed-only sessions require no backup directory. Losing the
            # supervising pipe must close these sessions as well.
            feeds = args[:5] + ["-timer", "-calendar"] + args[-2:]
            with subprocess.Popen(
                feeds, cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE
            ) as sharing:
                try:
                    time.sleep(0.25)
                    assert sharing.poll() is None
                    sharing.stdin.close()
                    assert sharing.wait(timeout=5) == 0
                    assert sharing.stdout.read() == b""
                finally:
                    if sharing.poll() is None:
                        sharing.kill()
            for denied in (args[:5] + args[-2:], feeds + ["-adapter", script]):
                assert (
                    subprocess.run(
                        denied, input=b"", capture_output=True, timeout=5, check=False
                    ).returncode
                    != 0
                )
            assert (
                subprocess.run(
                    args,
                    cwd=root,
                    stdin=subprocess.DEVNULL,
                    capture_output=True,
                    check=False,
                ).returncode
                != 0
            )

        with socket.socket() as reserve:
            reserve.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(reserve.getsockname()[1])
        path = reader / "candidate"
        path.write_text(addr)
        path.chmod(0o600)
        server = start(
            "-link",
            "serve",
            "-home",
            mac,
            "-address",
            addr,
            "-adapter",
            script,
            "-timer",
            "-calendar",
            "-accept-backups",
            backups,
        )
        for _ in range(50):
            assert server.poll() is None
            with socket.socket() as probe:
                if probe.connect_ex(("127.0.0.1", int(addr.split(":")[1]))) == 0:
                    break
            time.sleep(0.05)
        desk_args = (
            "-store",
            root / "desk",
            "-peer-home",
            reader,
            "-mac-address-file",
            path,
        )
        proc = start("-create", *desk_args)
        url = proc.stdout.readline().strip()
        assert url.startswith("http://127.0.0.1:8788/#")
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        page = browser.new_page(has_touch=True, viewport={"width": 600, "height": 680})
        page.set_default_timeout(30000)
        errors = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.goto(url)
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.tap(".mark")
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.tap("#connect")
        expect(page.locator("#linkStatus")).to_contain_text("Paused")
        for rotation in (2, 3, 1):
            page.tap("#panel > button")
            page.tap("#faces")
            page.tap(f"#rotationOptions button:nth-child({rotation})")
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#connect")
            expect(page.locator("#linkStatus")).to_contain_text("Paused")
            assert page.evaluate("""Array.from(document.querySelectorAll('#delivery > div:first-child button')).every(function(b){
                var r=b.getBoundingClientRect();
                return Math.min(r.width,r.height)>=44 && b.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)) && b.scrollWidth<=b.clientWidth+1;
            })""")
        page.get_by_role("button", name="Manual").tap()
        expect(page.locator("#linkStatus")).to_contain_text("Sync only")
        assert (
            not (root / "calendar-called").exists()
            and not (root / "timer-called").exists()
        )
        page.get_by_role("button", name="Sync now").tap()
        expect(page.locator("#timerInfo")).to_contain_text(
            "Kitestring · focus", timeout=12000
        )
        expect(page.locator("#calendarInfo")).to_contain_text("Mac Calendar")
        expect(page.locator("#calendarInfo")).to_contain_text("Until ")
        assert page.evaluate(
            "el('calendarInfo').textContent.includes(deskTime(busy.until))"
        )
        assert not list(backups.iterdir())
        page.get_by_role("button", name="Enable backups…").tap()
        page.locator("#backupConsent").get_by_role("button", name="Cancel").tap()
        assert not list(backups.iterdir())
        page.get_by_role("button", name="Enable backups…").tap()
        page.get_by_role("button", name="Allow backup").tap()
        expect(page.locator("#delivery")).to_contain_text("Tap Sync now")
        assert not list(backups.iterdir())
        page.get_by_role("button", name="Automatic").tap()
        expect(page.locator("#delivery")).to_contain_text(
            "Mac copy verified", timeout=12000
        )
        page.tap("#panel > button")
        page.tap(".mark")
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.tap("#connect")
        expect(page.locator("#delivery")).to_contain_text(
            "Mac copy verified · Revision 6", timeout=15000
        )
        files = list(backups.glob("*.json"))
        assert len(files) == 2
        for file in files:
            data = file.read_bytes()
            for private in [
                b"Never transmitted",
                b"Mac Calendar",
                b"receipts",
                b"identity.key",
                b"remaining",
                b"intervals",
            ]:
                assert private not in data
        page.get_by_role("button", name="Paused").tap()
        expect(page.locator("#linkStatus")).to_contain_text("Paused")
        assert page.evaluate("!connected && !alarm && !busy")
        page.tap("#panel > button")
        page.tap(".mark")
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.tap("#connect")
        expect(page.locator("#delivery")).to_contain_text("Backup pending · Revision 7")
        expect(page.locator("#delivery")).to_contain_text("Choose Manual or Automatic")
        expect(page.locator("#delivery")).not_to_contain_text("Mac copy verified")
        page.tap("#panel > button")
        page.tap(".mark")
        expect(page.locator("#connect")).to_have_text("Saved here")
        page.tap("#connect")
        expect(page.locator("#delivery")).to_contain_text("Backup pending · Revision 8")
        assert len(list(backups.glob("*.json"))) == 2
        # A delayed status reply must neither swallow revocation nor undo it.
        held = []

        def hold_status(route):
            if route.request.post_data == "status":
                held.append((route, route.fetch()))
            else:
                route.continue_()

        page.route("**/v2/delivery", hold_status)
        with page.expect_request("**/v2/delivery"):
            page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
        page.get_by_role("button", name="Turn off backups").tap()
        expect(page.locator("#delivery")).to_contain_text("Backups off")
        assert len(held) == 1
        route, reply = held[0]
        with page.expect_response("**/v2/delivery"):
            route.fulfill(response=reply)
        page.unroute("**/v2/delivery", hold_status)
        expect(page.locator("#delivery")).to_contain_text("Backups off")
        page.tap("#panel > button")
        page.reload()
        expect(page.locator("#connect")).to_have_text("Saved here")
        assert page.evaluate("!alarm && !busy && !state.done[0]")
        page.tap("#display")
        assert proc.wait(timeout=5) == 0
        for verified in (False, True):
            proc = start(*desk_args)
            url = proc.stdout.readline().strip()
            assert url.startswith("http://127.0.0.1:8788/#")
            page.goto(url)
            page.wait_for_url("http://127.0.0.1:8788/", timeout=8000)
            expect(page.locator("#connect")).to_have_text("Saved here")
            page.tap("#connect")
            expect(page.locator("#linkStatus")).to_contain_text("Paused")
            expect(page.locator("#delivery")).to_contain_text("Backups off")
            page.get_by_role("button", name="Enable backups…").tap()
            page.get_by_role("button", name="Allow backup").tap()
            if not verified:
                expect(page.locator("#delivery")).to_contain_text(
                    "Backup pending · Revision 8"
                )
                assert len(list(backups.glob("*.json"))) == 2
                # A clock-only receiver must explain missing permissions and
                # retain the pending revision for a later authorized sync.
                with socket.socket() as reserve:
                    reserve.bind(("127.0.0.1", 0))
                    port = reserve.getsockname()[1]
                limited = f"127.0.0.1:{port}"
                restricted = start("-link", "serve", "-home", mac, "-address", limited)
                for _ in range(50):
                    assert restricted.poll() is None
                    with socket.socket() as probe:
                        if probe.connect_ex(("127.0.0.1", port)) == 0:
                            break
                    time.sleep(0.05)
                path.write_text("bonjour:missingAdapter\n")
                page.get_by_role("button", name="Manual").tap()
                expect(page.locator("#linkStatus")).to_contain_text("Sync only")
                assert link("network", reader, "-role", "reader") == "!paused-required"
                page.get_by_role("button", name="Sync now").tap()
                expect(page.locator("#linkStatus")).to_contain_text(
                    "Change Sender Network"
                )
                expect(page.locator("#delivery")).to_contain_text(
                    "Backup pending · Revision 8"
                )
                page.get_by_role("button", name="Paused").tap()
                expect(page.locator("#linkStatus")).to_contain_text(
                    "Paused · Sync stopped"
                )
                assert link("network", reader, "-role", "reader") == "missingAdapter"
                path.write_text(limited)
                page.get_by_role("button", name="Manual").tap()
                page.get_by_role("button", name="Sync now").tap()
                expect(page.locator("#delivery")).to_contain_text(
                    "Backups off on the paired Mac", timeout=12000
                )
                expect(page.locator("#linkStatus")).to_contain_text(
                    "Timer and calendar sharing are off"
                )
                assert len(list(backups.glob("*.json"))) == 2
                path.write_text(addr)
                page.get_by_role("button", name="Sync now").tap()
            expect(page.locator("#delivery")).to_contain_text(
                "Mac copy verified · Revision 8", timeout=12000
            )
            assert len(list(backups.glob("*.json"))) == 3
            page.tap("#panel > button")
            page.tap("#display")
            assert proc.wait(timeout=5) == 0
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_link()
    print(
        "Desktop enrollment, scoped feeds, manual sync, consent, automatic backup and pause passed"
    )
