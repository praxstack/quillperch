"""Test the disposable loopback probe without a device or a live profile."""

import socket
import subprocess
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright


def test_probe():
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as p:
        binary = Path(tmp) / "probe"
        subprocess.run(
            ["go", "build", "-o", binary, "./probe"], cwd="kindle", check=True
        )
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = p.chromium.launch(executable_path=str(shells[-1]) if shells else None)
        page = browser.new_page(has_touch=True)
        page.set_default_timeout(30000)
        page.clock.install()
        errors = []
        requests = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.on("request", lambda req: requests.append(req.url))
        for h in (680, 800):
            proc = subprocess.Popen([binary], stdout=subprocess.PIPE, text=True)
            try:
                url = proc.stdout.readline().strip()
                assert url == "http://127.0.0.1:8788"
                duplicate = subprocess.run(
                    [binary], capture_output=True, timeout=4, check=False
                )
                assert duplicate.returncode != 0
                page.set_viewport_size({"width": 600, "height": h})
                page.goto(url)
                if h == 800:
                    assert page.inner_text("#status") == "Marker restored · portrait"
                page.evaluate("localStorage.desk='untouched'")
                for choice in ("left", "right", "portrait"):
                    page.tap("#" + choice)
                    assert page.get_attribute("#" + choice, "aria-pressed") == "true"
                    assert page.evaluate("""()=>Array.from(document.querySelectorAll('button,input')).every(b=>{
                        const r=b.getBoundingClientRect();
                        return r.x>=0 && r.y>=0 && r.right<=innerWidth && r.bottom<=innerHeight &&
                        Math.min(r.width,r.height)>=44 && document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)===b
                    })""")
                    page.fill("#text", "TEST")
                    page.tap("#save")
                    with page.expect_navigation():
                        page.tap("#reload")
                    assert page.inner_text("#status") == "Marker restored · " + choice
                    assert page.evaluate("localStorage.desk") == "untouched"
                # Kindle browsers can open a spare connection without sending
                # headers. An acknowledged exit must still stop cleanly.
                target = urlsplit(url)
                with socket.create_connection(
                    (target.hostname, target.port), timeout=5
                ):
                    page.tap("#exit")
                    page.wait_for_selector("text=Test ended", timeout=4000)
                    assert proc.wait(timeout=5) == 0
                page.clock.fast_forward(21000)
                assert (
                    page.inner_text("#screen")
                    == "Test ended. Return to the reader menu."
                )
                assert requests.count(url + "/ready") == requests.count(url + "/")
                if h == 800:
                    # A reused Kindle tab may receive only a new URL fragment
                    # after the probe exits. Simulate the next service at /.
                    page.route(
                        "**/*",
                        lambda route: route.fulfill(
                            content_type="text/html",
                            body="<h1>Fresh reader document</h1>",
                        ),
                    )
                    page.evaluate("location.hash='a'.repeat(48)")
                    page.wait_for_selector("text=Fresh reader document", timeout=3000)
                assert not errors, errors
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    proc.wait(timeout=4)
                proc.stdout.close()
        assert not errors, errors
        assert set(requests) == {url + "/", url + "/ready", url + "/exit"}
        assert requests.count(url + "/ready") == 8
        assert requests.count(url + "/") == 9
        browser.close()


def test_probe_launcher():
    """The reader check must stop before opening a browser on storage failure."""
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        launcher = root / "PixelCheck.sh"
        script = Path("kindle/probe/PixelCheck.sh").read_text()
        launcher.write_text(
            script.replace("/mnt/us/pixel-check", str(root))
            .replace("/tmp/pixel-desk.lock", str(root / "lock"))
            .replace("/usr/bin/lua", str(root / "lua"))
            .replace("flock -n 9", 'test "$LOCK" = free')
        )
        probe = root / "probe"
        probe.write_text("""#!/bin/sh
case "$1" in
--check-storage) test "$STORAGE" = ready ;;
--open-reader) echo "Browser requested exit." ;;
*) exit 1 ;;
esac
""")
        probe.chmod(0o700)
        report = root / "result.txt"
        for lock, storage, success in [
            ("held", "ready", False),
            ("free", "failed", False),
            ("free", "ready", True),
        ]:
            run = subprocess.run(
                ["sh", launcher, "--run"],
                check=False,
                env={"LOCK": lock, "STORAGE": storage, "PATH": "/bin:/usr/bin"},
                timeout=4,
            )
            assert (run.returncode == 0) == success
            if lock == "held":
                assert not report.exists()
                continue
            result = report.read_text()
            assert ("Browser requested exit." in result) == success
            assert ("Storage check stopped." in result) != success
            if success:
                assert "prerequisite missing" in result


if __name__ == "__main__":
    test_probe_launcher()
    test_probe()
    print("Loopback test passed at both heights, all orientations and relaunch")
