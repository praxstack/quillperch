"""Test the reader probes without a device or a live profile."""

import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import urlsplit


def test_probe():
    from playwright.sync_api import sync_playwright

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


def test_sleep_screen_probe():
    source = Path("kindle/probe/sleep-screen.sh").read_text()
    # Only the interpreter and null device may use real absolute paths.
    script = re.sub(r"""(?<=[\s=":])/(?!dev/null\b)""", "./", source)
    # Starting the stand-in tools can alone use up the real limits on a busy
    # computer. Only the hanging case is about time, so only it keeps them.
    # The clock cases read a made-up clock.
    patient = script
    for limit, longer in (("KILL 15 ", "KILL 150 "), ("KILL 1 ", "KILL 30 ")):
        assert script.count(limit) == 1
        patient = patient.replace(limit, longer)
    props = {"active", "home", "released", "above15", "not_charging"}
    tools = {"xwininfo", "xprop", "lipc-probe"}
    present = tools | {"model_file", "x_socket", "rtc0_alarm", "rtc1_alarm"}
    checks = (
        props
        | present
        | {
            "firmware",
            "depth",
            "stride",
            "pan",
            "size",
            "mode_empty",
            "mode",
            "modes",
            "kernel_3_11_plus",
            "wake_bit",
            "rtc0_enabled",
            "rtc0_pending",
            "rtc1_enabled",
            "rtc1_pending",
        }
    )
    private = "PRIVATE@invalid.test 000-PRIVATE\nL:C_N:PRIVATE\n"
    files = {
        "etc/prettyversion.txt": "Kindle 5.18.1.1.1 (test)",
        "proc/device-tree/model": "sample",
        "tmp/.X11-unix/X0": "socket",
        "proc/sys/kernel/osrelease": "4.9.0",
        "proc/self/status": "CapEff:\t0000000800000000",
    }
    for key, value in {
        "bits_per_pixel": "8",
        "stride": "608",
        "pan": "0,0",
        "virtual_size": "608,1600",
        "mode": "",
        "modes": "U:600x800p-0",
    }.items():
        files["sys/class/graphics/fb0/" + key] = value
    for n in (0, 1):
        files[f"sys/class/rtc/rtc{n}/wakealarm"] = "1234"
        files[f"sys/class/rtc/rtc{n}/device/power/wakeup"] = "enabled"

    bash = shutil.which("bash")
    assert bash
    # Supply timeout even on hosts without coreutils. The inner shell needs
    # pipefail. A plain file stands in for the X socket without binding one.
    busybox = f"""#!{sys.executable} -S
import os, signal, sys
cmd, *args = sys.argv[1:]
assert cmd == "timeout" and args[:2] == ["-s", "KILL"]
seconds, program, *args = args[2:]
signal.alarm(int(seconds))
if program != "busybox":
    os.execvp(program, [program, *args])
cmd, *args = args
assert cmd == "sh" or not any(a.startswith("/") for a in args)
case = os.environ["CASE"]
def clock(value):
    with open("proc/uptime", "w") as f:
        f.write(value + " 0.00\\n")
if cmd == "grep":
    if args[-1].endswith("/stride") and case == "backwards":
        clock("101.20")
    if args[-1].endswith("/virtual_size"):
        if case == "midway":
            clock("116.00")
        elif case == "backwards":
            clock("101.19")
        elif case == "last":
            clock("115.89")
    if args[-1].endswith("/rtc1/wakealarm") and case == "last":
        clock("115.90")
if cmd == "test" and args[0] == "-S":
    args[0] = "-f"
exe = {{"sh": {bash!r}, "grep": {shutil.which("grep")!r},
        "head": {shutil.which("head")!r}, "test": {shutil.which("test")!r}}}[cmd]
os.execv(exe, [exe, *args])
"""
    getter = f"""#!{sys.executable} -S
import os, sys, time
mode = os.environ["CASE"]
if mode == "hang":
    time.sleep(60)
if mode == "private":
    print({private!r}, file=sys.stderr)
    print({private!r} * 100)
else:
    print({{"state":"active", "activeApp":"com.lab126.KPPMainApp",
           "preventScreenSaver":"0", "battLevel":"16", "isCharging":"0"}}[sys.argv[2]])
"""

    def put(target, text, executable=False):
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)
        if executable:
            target.chmod(0o700)

    # Last result before each failure. The last case reaches exactly 15.00s
    # in the final command, after a valid reading at 14.99s.
    clock_cases = {
        "midway": ["size=yes"],
        "last": ["rtc1_pending=yes"],
        "unreadable": [],
        "backwards": ["size=yes"],
        "malformed": [],
    }
    failures = []
    for case in (*clock_cases, "present", "missing", "private", "hang"):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            put(root / "probe.sh", script if case == "hang" else patient)
            if case != "unreadable":
                uptime = private if case == "malformed" else "100.90 0.00\n"
                put(root / "proc/uptime", uptime)
            put(root / "bin/busybox", busybox, True)
            forbidden = "#!/bin/sh\necho called >> forbidden\n"
            put(root / "bin/lipc-set-prop", forbidden, True)
            if case != "missing":
                put(root / "bin/lipc-get-prop", getter, True)
                for tool in tools:
                    put(root / "usr/bin" / tool, forbidden, True)
                for path, value in files.items():
                    put(root / path, private if case == "private" else value)
            run = subprocess.run(
                [bash, "probe.sh"],
                cwd=root,
                env={"CASE": case, "PATH": "./bin"},
                text=True,
                capture_output=True,
                timeout=20 if case == "hang" else 160,
                check=False,
            )
            assert not (root / "forbidden").exists()
            assert not run.stderr and "PRIVATE" not in run.stdout
            lines = run.stdout.splitlines()
            assert len(lines) <= 27
            if case in clock_cases:
                if (
                    run.returncode == 0
                    or "complete" in lines
                    or lines[-1:] != clock_cases[case]
                ):
                    failures.append((case, run.returncode, lines[-1:]))
                continue
            # The limit for the whole run may come first on a busy computer.
            stopped = case == "hang" and run.returncode == -signal.SIGALRM
            assert run.returncode == 0 or stopped, run
            if stopped:
                assert "complete" not in lines
                assert not {p + "=yes" for p in props} & set(lines)
                continue
            assert len(lines) == len(checks) + 1 and lines[-1] == "complete"
            results = dict(line.split("=") for line in lines[:-1])
            assert results.keys() == checks and set(results.values()) <= {"yes", "?"}
            positive = {k for k, v in results.items() if v == "yes"}
            if case == "missing":
                assert not positive
            elif case == "private":
                assert positive == present
            else:
                assert positive == checks - {"mode"} - (
                    props if case == "hang" else set()
                )
    assert not failures, failures


if __name__ == "__main__":
    test_sleep_screen_probe()
    test_probe_launcher()
    test_probe()
    print("Loopback test passed at both heights, all orientations and relaunch")
