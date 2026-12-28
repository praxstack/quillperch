"""Run the installed CLI's actual BusyBox commands against a synthetic Kindle."""

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


def test_kindle_cli():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp).resolve()
        tool = root / "pixel"
        # A machine that has not built it before needs longer than a warm one.
        subprocess.run(
            [sys.executable, "kindle/pixel/build.py", tool], timeout=600, check=True
        )
        assert Path("mac/pair_reader.py").read_bytes() in tool.read_bytes()
        env = dict(os.environ, HOME=str(root), PATH=f"{root}:/usr/bin:/bin")
        env.pop("PIXEL_SOCKET", None)

        def script(name, body):
            target = root / name
            if name == "sleep":
                body = 'advance "$1"\n' + body
            target.write_text("#!/bin/sh\nset -e\n" + body)
            target.chmod(0o700)

        uptime = root / "proc/uptime"
        uptime.parent.mkdir()
        uptime.write_text("0.00 0.00\n")

        def seconds():
            return int(uptime.read_text().split(".")[0])

        script(
            "advance",
            'read up idle <proc/uptime; echo "$((${up%.*} + $1)).00 0.00" >proc/uptime',
        )

        # Rewrite device paths only in this stand-in. Never signal a real PID.
        script(
            "ssh",
            r"""
case "$*" in *StrictHostKeyChecking=yes*BatchMode=yes*Port=2222*"-- root@reader "*) ;; *) exit 255;; esac
[ ! -f offline ] || exit 255
for cmd do :; done
set +e
printf '%s\n' "$cmd" | sed -e 's|/proc/|proc/|g' -e 's|/sys/class/graphics/fb0|fb|g' \
    -e 's|/dev/fb0|pixels|g' -e 's|/mnt/us/documents/OfflineDesk.sh|start|g' \
    -e 's|/var/local/pixel-companion/peer.pem|paired|g' -e 's|kill -TERM|fake-term -TERM|g' \
    -e 's|/mnt/us/pixel-offline/desk/display.pending|pending|g' | /bin/sh
result=$?
echo "$result" >remote
exit "$result"
""",
        )
        script("lipc-get-prop", 'cat "$2"')
        script("wget", """echo '{"build":"1.2.3"}'""")
        script("sleep", "echo wait >>log; rm -rf proc/33")
        script(
            "start",
            """
mkdir -p proc/31 proc/32 proc/33
[ ! -f proc/31/status ] || echo duplicate >>log
echo 'Name: reader' >proc/31/status
ln -s /mnt/us/pixel-offline/reader proc/31/exe
printf 'Name: pilot\\nPPid: 31\\n' >proc/32/status
printf 'Name: pilot\\nPPid: 32\\n' >proc/33/status
echo 1 >preventScreenSaver
echo started >>log
""",
        )
        script(
            "fake-term",
            """
[ "$*" = "-TERM 31" ]
echo stopped >>log
rm -rf proc/31 proc/32
echo 0 >preventScreenSaver
""",
        )

        def run(*args, code=0, remote=None):
            done = subprocess.run(
                [tool, "kindle", *args, "--json"],
                check=False,
                cwd=root,
                env=env,
                capture_output=True,
                timeout=10,
            )
            assert done.returncode == code, (args, done)
            if remote is not None:
                assert int((root / "remote").read_text()) == remote, (args, done)
            return json.loads(done.stdout)

        run("connect", "root@reader", "-o", "Port=2222")
        support = root / "Library/Application Support/Pixel Companion Pilot"
        config = support / "kindle.json"
        assert config.stat().st_mode & 0o777 == 0o600
        assert json.loads(config.read_bytes()) == {
            "host": "root@reader",
            "options": ["Port=2222"],
        }
        (root / "offline").touch()
        assert run("status", code=3)["reachable"] is False
        (root / "offline").unlink()
        (root / "state").write_text("Screen Saver")
        (root / "activeApp").write_text("book")
        (root / "battLevel").write_text("80")
        (root / "preventScreenSaver").write_text("0")
        assert not run("status")["awake"]
        run("open", code=4)
        (root / "state").write_text("active")
        run("open", code=4)
        decoy = root / "proc/22"
        decoy.mkdir(parents=True)
        (decoy / "status").write_text("Name: reader\n")
        (decoy / "exe").symlink_to("/other/reader")
        assert not run("status")["deskOpen"]
        run("screenshot", code=4)
        run("close")
        assert decoy.exists() and not (root / "log").exists()
        (root / "activeApp").write_text("com.lab126.KPPMainApp")
        run("open", code=4, remote=15)
        run("open", "--home", code=4, remote=15)
        # An exiting process has no program left and is not in the way.
        (decoy / "exe").unlink()
        assert not run("status")["deskOpen"]
        (decoy / "exe").symlink_to("/other/reader")
        run("open", code=4)
        (decoy / "exe").unlink()
        run("open")
        # Opening a working desk again changes nothing and succeeds.
        script("wget", """echo '{"build":"1.2.3","ready":true}'""")
        run("open")
        run("open", "--home")
        (root / "paired").touch()
        status = run("status")
        assert status["deskOpen"] and status["version"] == "1.2.3" and status["paired"]
        fb = root / "fb"
        fb.mkdir()
        (fb / "virtual_size").write_text("600,800")
        (fb / "bits_per_pixel").write_text("8")
        (fb / "mode").write_text("")
        (fb / "modes").write_text("U:600x800p-0")
        (fb / "pan").write_text("0,0")
        (fb / "stride").write_text("609")
        run("screenshot", code=4)
        (fb / "stride").write_text("608")
        (root / "pixels").write_bytes(b"short")
        run("screenshot", code=6)
        (root / "pixels").write_bytes((bytes(600) + b"padding!") * 800)
        (fb / "virtual_size").write_text("608,10752")
        (fb / "mode").write_text("")
        (fb / "modes").write_text("U:600x800p-0\nU:800x600p-0\n")
        (fb / "pan").write_text("0,0")
        picture = root / "screen.png"
        assert run("screenshot", picture)["path"] == str(picture)
        assert picture.read_bytes().startswith(b"\x89PNG\r\n\x1a\n")
        # A desk left running behind a book must not expose that page.
        (root / "activeApp").write_text("com.lab126.booklet.reader")
        run("screenshot", root / "private.png", code=4)
        assert not (root / "private.png").exists()
        (root / "activeApp").write_text("com.lab126.KPPMainApp")
        run("sleep", code=4)
        # A surviving watchdog must keep close waiting after its parent exits.
        (root / "proc/33").mkdir(exist_ok=True)
        (root / "proc/33/status").write_text("Name: pilot\nPPid: 32\n")
        run("close")
        assert (root / "log").read_text().splitlines() == [
            "started",
            "wait",
            "stopped",
            "wait",
        ]
        assert not run("status")["deskOpen"]
        (root / "state").write_text("")
        run("sleep", code=4)
        (root / "state").write_text("active")
        # Another program already holds the Kindle awake: no marker is ours.
        (root / "preventScreenSaver").write_text("1")
        run("close")
        (root / "pending").touch()
        run("close", code=4)
        # An unreadable sleep setting is no proof that it was given back.
        (root / "pending").unlink()
        (root / "preventScreenSaver").write_text("")
        run("close", code=4)
        # A desk that only offers recovery is not open.
        (root / "preventScreenSaver").write_text("1")
        script("wget", """echo '{"build":"1.2.3","ready":false}'""")
        run("open", code=4)
        script("wget", """echo '{"build":"1.2.3","ready":true}'""")
        for n in (31, 32, 33):
            shutil.rmtree(root / f"proc/{n}", ignore_errors=True)
        run("open")
        # The helper died, so the desk is on its way out. Wait, then start anew.
        script("wget", "[ -d proc/32 ] || exit 1; echo '{\"ready\":true}'")
        shutil.rmtree(root / "proc/32")
        script(
            "sleep",
            "[ -d proc/32 ] || { rm -rf proc/31 proc/33; echo 0 >preventScreenSaver; }",
        )
        before = (root / "log").read_text().count("started")
        run("open")
        assert (root / "log").read_text().count("started") == before + 1
        # One that never leaves is refused, not started twice.
        shutil.rmtree(root / "proc/32")
        script("sleep", "true")
        start = seconds()
        run("open", code=4, remote=15)
        assert seconds() - start == 26
        assert (root / "log").read_text().count("started") == before + 1
        (root / "proc/32").mkdir()
        (root / "proc/32/status").write_text("Name: pilot\nPPid: 31\n")
        script("sleep", "echo wait >>log; rm -rf proc/33")
        run("close")
        script(
            "lipc-set-prop",
            """
case "$1 $2" in
  "com.lab126.appmgrd start") [ "$3" = app://com.lab126.KPPMainApp ]; echo com.lab126.KPPMainApp >activeApp ;;
  "com.lab126.powerd flIntensity") echo "$3" >flIntensity ;;
  *) exit 1 ;;
esac
""",
        )
        for level in (0, 24):
            assert run("light", str(level))["light"] == level
            assert run("light", "show")["light"] == level
        (root / "activeApp").write_text("a.book")
        (root / "battLevel").write_text("10")
        script(
            "start",
            (root / "start")
            .read_text()
            .replace("echo 1 >preventScreenSaver", "echo 0 >preventScreenSaver"),
        )
        assert "--home" in run("open", code=4)["error"]["hint"]
        run("open", "--home")
        assert (
            run("status")["deskOpen"]
            and (root / "preventScreenSaver").read_text().strip() == "0"
        )

        # An existing helper gets the same window as a fresh launch.
        before = (root / "log").read_text()
        script("sleep", "true")
        uptime.write_text("0.00 0.00\n")
        probe = """advance 2
read up idle <proc/uptime
[ "${up%.*}" -ge "$READY" ] && echo '{"ready":true}' || exit 1"""
        script("wget", probe)
        env["READY"] = "28"
        run("open", remote=0)
        assert 28 <= seconds() <= 30
        env["READY"] = str(seconds() + 31)
        run("open", code=4, remote=13)
        script("wget", "advance 2; exit 1")
        start = seconds()
        run("open", code=4, remote=13)
        assert 30 <= seconds() - start <= 32
        assert (root / "log").read_text() == before

        # A book or sleep during shutdown cancels even an authorized Home request.
        # Also change state during the last property read before launch.
        for field, value, remote in (("activeApp", "book", 11), ("state", "sleep", 10)):
            original = (root / field).read_text()
            change = f"echo {value} >{field}"
            for args in (("open",), ("open", "--home")):
                shutil.rmtree(root / "proc/32")
                script("sleep", f"rm -rf proc/31 proc/33; {change}")
                run(*args, code=4, remote=remote)
                assert (root / field).read_text().strip() == value
                (root / field).write_text(original)
                script(
                    "lipc-get-prop",
                    f'if [ "$2" = preventScreenSaver ]; then {change}; fi\ncat "$2"',
                )
                run(*args, code=4, remote=remote)
                assert (root / "log").read_text() == before
                (root / field).write_text(original)
                script("lipc-get-prop", 'cat "$2"')
                subprocess.run([root / "start"], cwd=root, check=True)
                before = (root / "log").read_text()

        # Home takes six seconds. The helper dies late in startup and its
        # notice and window take twelve more seconds to leave. Retry only once.
        (root / "activeApp").write_text("book")
        uptime.write_text("0.00 0.00\n")
        script("lipc-set-prop", "touch requested")
        script(
            "sleep",
            """
read up idle <proc/uptime
case "${up%.*}" in
    6) [ -f requested ] && echo com.lab126.KPPMainApp >activeApp ;;
    33) rm -rf proc/32 ;;
    45) rm -rf proc/31 proc/33 ;;
esac
""",
        )
        run("open", "--home", code=4, remote=13)
        assert 75 <= seconds() <= 77
        assert (root / "log").read_text() == before + "started\n"


if __name__ == "__main__":
    test_kindle_cli()
    print("PASS trusted SSH, foreground checks, framebuffer and reader shutdown")
