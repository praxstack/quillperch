"""Run the packaged supervisor with disposable local stand-ins for reader commands."""

import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from playwright.sync_api import expect, sync_playwright


def build_fixture(root):
    # Keep the production architecture gate intact. Change only the copy in this
    # disposable source tree, with an isolated PATH containing just three fakes.
    source = root / "src"
    offline = source / "kindle/offline"
    shutil.copytree("kindle/offline", offline)
    shutil.copytree("kindle/internal", source / "kindle/internal")
    for ext in ("*.js", "*.css", "index.html"):
        for path in Path.cwd().glob(ext):
            shutil.copy(path, source / path.name)
    watch = offline / "watch.go"
    check = 'runtime.GOOS == "linux" && runtime.GOARCH == "arm"'
    assert watch.read_text().count(check) == 1
    watch.write_text(watch.read_text().replace(check, 'runtime.GOOS != ""'))
    binary = root / "pilot"
    subprocess.run([sys.executable, offline / "build.py", binary], check=True)
    for name, body in {
        "panel": """
[ "$1" = check ] && exit 0
[ "$1" = keyboard ] && exit 0
[ "$2" = app ] || exit 1
echo "$1" >>actions
if [ "$1" = leave ] && [ -f fail-leave ]; then exit 1; fi
""",
        "lipc-get-prop": """
case "$2" in
activeApp) echo com.lab126.KPPMainApp ;;
state) echo active ;;
isCharging) echo 0 ;;
battLevel) echo 16 ;;
flIntensity) read -r value <light; echo "$value" ;;
preventScreenSaver) read -r value <flag; echo "$value" ;;
*) exit 1 ;;
esac""",
        "lipc-set-prop": """
if [ "$2" = flIntensity ]; then echo "$3" >light; exit 0; fi
[ "$2" = preventScreenSaver ] || exit 1
echo "$3" >>actions
if [ "$3" = 0 ] && [ -f fail-restore ]; then exit 1; fi
echo "$3" >flag""",
    }.items():
        command = root / name
        command.write_text("#!/bin/sh\nset -eu\n" + body + "\n")
        command.chmod(0o700)
    return binary


def wait_for(path, expected, timeout=5):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if path.exists() and path.read_text().splitlines() == expected:
            return
        time.sleep(0.05)
    raise AssertionError("Unexpected display actions or missed cleanup deadline")


def test_watchdog():
    with tempfile.TemporaryDirectory() as parent, sync_playwright() as pw:
        root = Path(parent).resolve()
        binary = build_fixture(root)
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        actions = root / "actions"
        # An explicit Exit must report a failed cleanup on the same page.
        for failure in ("fail-leave", "fail-restore"):
            marker = root / failure
            marker.touch()
            (root / "light").write_text("4\n")
            (root / "flag").write_text("0\n")
            actions.write_text("")
            target = root / failure.replace("fail-", "desk-")
            with subprocess.Popen(
                [binary, "-create", "-store", target, "-supervised", "-display-watch"],
                env={"PATH": str(root)},
                cwd=root,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                text=True,
            ) as proc:
                page = browser.new_page(
                    has_touch=True, viewport={"width": 600, "height": 680}
                )
                try:
                    page.goto(proc.stdout.readline().strip())
                    expect(page.locator("#connect")).to_have_text("Saved here")
                    wait_for(actions, ["enter", "1"])
                    # The real panel, route and light command, up to its own Exit.
                    page.tap("#date")
                    expect(page.locator("#pull .level")).to_have_text("4 of 24")
                    expect(page.locator("#pull .power")).to_have_text(
                        "Battery 16%", timeout=20000
                    )
                    page.tap("#pull .step >> nth=1")
                    expect(page.locator("#pull .level")).to_have_text("6 of 24")
                    wait_for(root / "light", ["6"])
                    with page.expect_response("**/v2/exit") as response:
                        page.tap("#pull button:has-text('Exit desk')")
                    assert response.value.status == 503, response.value.status
                    expect(page.get_by_role("heading")).to_have_text(
                        "Check sleep settings"
                    )
                    expect(page.locator("body")).not_to_contain_text("Desk closed")
                    expect(page.locator("body")).to_contain_text("browser size")
                    # A reused reader tab stays alive after the server stops.
                    page.evaluate("tick(); update()")
                    expect(page.get_by_role("heading")).to_have_text(
                        "Check sleep settings"
                    )
                    assert proc.wait(timeout=6) != 0
                    assert (target / "display.pending").is_file()
                    if failure == "fail-restore":
                        wait_for(actions, ["enter", "1", "0", "0", "0", "leave"])
                        assert (root / "flag").read_text() == "1\n"
                    else:
                        wait_for(actions, ["enter", "1", "0", "leave"])
                        assert (root / "flag").read_text() == "0\n"
                finally:
                    page.close()
                    if proc.poll() is None:
                        proc.stdin.close()
                        proc.wait(timeout=8)
            marker.unlink()
        # The watchdog finished, but the tab cannot assume that if the
        # response was lost. A preexisting override belongs to another app.
        (root / "flag").write_text("1\n")
        actions.write_text("")
        preexisting = root / "already-awake"
        with subprocess.Popen(
            [binary, "-create", "-store", preexisting, "-supervised", "-display-watch"],
            env={"PATH": str(root)},
            cwd=root,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        ) as proc:
            page = browser.new_page(has_touch=True)
            try:
                page.goto(proc.stdout.readline().strip())
                expect(page.locator("#connect")).to_have_text("Saved here")
                wait_for(actions, ["enter"])

                def lose_exit_response(route):
                    response = route.fetch()
                    assert response.status == 204
                    assert actions.read_text().splitlines() == ["enter", "leave"]
                    assert not (preexisting / "display.pending").exists()
                    route.abort("failed")

                page.route("**/v2/exit", lose_exit_response)
                page.tap("#display")
                expect(page.get_by_role("heading")).to_have_text("Check sleep settings")
                assert proc.wait(timeout=6) == 0
                assert (root / "flag").read_text() == "1\n"
            finally:
                page.close()
                if proc.poll() is None:
                    proc.stdin.close()
                    proc.wait(timeout=8)
        for scenario in ("exit", "server-death", "supervisor-death", "expiry"):
            (root / "flag").write_text("0\n")
            actions.write_text("")
            store = root / scenario
            args = [binary, "-create", "-store", store, "-supervised", "-display-watch"]
            env = {"PATH": str(root)}
            proc = subprocess.Popen(
                args,
                cwd=root,
                env=env,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                text=True,
            )
            page = browser.new_page(has_touch=True)
            try:
                url = proc.stdout.readline().strip()
                assert url.startswith("http://127.0.0.1:8788/#")
                page.goto(url)
                expect(page.locator("#connect")).to_have_text("Saved here")
                wait_for(actions, ["enter", "1"])
                if scenario == "exit":
                    other = subprocess.run(
                        args,
                        cwd=root,
                        env=env,
                        capture_output=True,
                        timeout=5,
                        check=False,
                    )
                    assert other.returncode != 0 and not other.stdout
                    with page.expect_response("**/v2/lease") as response:
                        page.reload()
                    assert response.value.status == 204
                    page.route(
                        "**/v2/lease", lambda route: route.fulfill(status=503), times=1
                    )
                    renew = "document.dispatchEvent(new Event('visibilitychange'))"
                    page.evaluate(renew)
                    warning = page.get_by_text("Display unavailable", exact=False)
                    expect(warning).to_be_visible()
                    with page.expect_response("**/v2/lease") as restored:
                        page.evaluate(renew)
                    assert restored.value.status == 204
                    expect(warning).not_to_be_visible()
                    page.tap("#display")
                    expect(page.locator("body")).to_have_text(
                        "Desk closed. Return to the reader menu."
                    )
                    assert proc.wait(timeout=5) == 0
                elif scenario == "server-death":
                    proc.kill()
                    assert proc.wait(timeout=5) != 0
                elif scenario == "supervisor-death":
                    proc.stdin.close()
                    assert proc.wait(timeout=8) == 0
                else:
                    with page.expect_response("**/v2/lease", timeout=12000) as pulse:
                        pass
                    assert pulse.value.status == 204
                    last = time.monotonic()
                    page.close()
                    assert proc.wait(timeout=30) != 0
                    assert 23.5 <= time.monotonic() - last < 30
                wait_for(actions, ["enter", "1", "0", "leave"])
                assert (root / "flag").read_text() == "0\n"
                # The marker goes just after the last display action.
                deadline = time.monotonic() + 5
                while (store / "display.pending").exists():
                    assert time.monotonic() < deadline, scenario
                    time.sleep(0.05)
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait(timeout=5)
                proc.stdin.close()
                proc.stdout.close()
                page.close()
        marker = store / "display.pending"
        marker.write_text("unknown prior ownership")
        rejected = subprocess.run(
            [binary, "-store", store, "-supervised", "-display-watch"],
            cwd=root,
            env=env,
            input=b"",
            capture_output=True,
            timeout=5,
            check=False,
        )
        assert rejected.returncode != 0 and not rejected.stdout
        assert b"cleanup uncertain" in rejected.stderr
        assert marker.read_text() == "unknown prior ownership"
        browser.close()


if __name__ == "__main__":
    test_watchdog()
    print(
        "Watchdog exit, duplicate launch, helper death, supervisor EOF and 24-second expiry passed"
    )
