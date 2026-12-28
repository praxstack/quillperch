"""Simulate the tile on a plain volume. No real reader commands."""

import base64
import fcntl
import hashlib
import json
import os
import re
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

import candidate

REAL_SLEEP = shutil.which("sleep")

ROOT = Path(__file__).resolve().parents[1]
TILE = "documents/OfflineDesk.sh"
BAD = "The copy did not finish. Copy the folder again."


class USB(unittest.TestCase):
    def test_release_versions(self):
        for source, line in (
            ("kindle/offline/main.go", 'const buildVersion = "0.29.0"'),
            ("kindle/pixel/main.go", 'const version = "0.29.0"'),
            ("mac/build.py", '"CFBundleVersion": "38"'),
            ("mac/build.py", '"CFBundleShortVersionString": "0.29.0"'),
        ):
            with self.subTest(source=source):
                self.assertTrue(line in (ROOT / source).read_text(), line)

    def test_tile_cover(self):
        # The Kindle library reads the name and a PNG cover from the comments.
        with tempfile.TemporaryDirectory() as tmp:
            from usb import stage

            text = stage(Path(tmp) / "reader")[TILE][1].decode()
        lines = text.splitlines()
        self.assertEqual(lines[1:3], ["# Name: Quillperch", "# Author: Quillperch"])
        cover = re.fullmatch(
            r"# Icon: data:image/png;base64,([A-Za-z0-9+/=]+)", lines[3]
        )
        self.assertIsNotNone(cover)
        data = base64.b64decode(cover[1], validate=True)
        self.assertEqual(data[:8], b"\x89PNG\r\n\x1a\n")
        self.assertEqual(struct.unpack(">II", data[16:24]), (477, 729))
        source = (ROOT / "kindle/reader/OfflineDesk.sh").read_text().splitlines()
        self.assertEqual(lines[:3] + lines[4:], source)

    def test_members_and_privacy(self):
        self.assertEqual(
            candidate.READER,
            {
                TILE,
                "START-HERE.txt",
                "pixel-offline/LICENSE",
                "pixel-offline/CLDR-LICENSE",
                "pixel-offline/Go-LICENSE",
                "pixel-offline/XGB-LICENSE",
                "pixel-offline/app/index.html",
                "pixel-offline/app/config.xml",
                "pixel-offline/reader",
                "pixel-offline/pilot",
                "pixel-offline/panel",
            },
        )
        for sample in (
            b"/Users/person/private",
            b"/home/me",
            b"192.168.2.3",
            b"203.0.113.4",
            b"2001:db8::ff",
            b"Owner: Jane Smith",
            b"desk.local:9444",
            b"person@example.com",
            b"-----BEGIN PRIVATE KEY-----",
            b"ssh-ed25519 AAAA",
            b"root@kindle.local",
            b"token=abcdefghijklmnopqrstuv",
            b"Jane's MacBook",
        ):
            with self.subTest(sample=sample), self.assertRaises(ValueError):
                candidate.check_private(sample)

    def test_build_identity(self):
        with patch.dict(
            os.environ, USER="personal-login", GIT_AUTHOR_NAME="Example Builder"
        ):
            for sample in (b"personal-login", b"Example Builder"):
                with self.subTest(sample=sample), self.assertRaises(ValueError):
                    candidate.check_private(sample)

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.us = self.root / "us"
        self.fb = self.root / "fb"
        self.fb.mkdir()
        (self.fb / "virtual_size").write_text("600,800")
        (self.fb / "bits_per_pixel").write_text("8")
        (self.fb / "stride").write_text("608")
        (self.fb / "pan").write_text("0,0")
        (self.fb / "mode").touch()
        (self.fb / "modes").write_text("U:600x800p-0")
        for name, body in {
            "uname": "echo armv7l",
            "mesquite": ":",
            "lua": "exit 0",
            "lipc-set-prop": ":",
            "lipc-get-prop": 'case "$2" in activeApp) echo "${FRONT-com.lab126.KPPMainApp}";; state) echo active;; *) echo 0;; esac',
            "eips": 'echo "$*" >>"$HOME/messages"',
            "setsid": 'exec "$@"',
        }.items():
            file = self.root / name
            file.write_text("#!/bin/sh\n" + body + "\n")
            file.chmod(0o755)
        if not shutil.which("sha256sum"):
            file = self.root / "sha256sum"
            file.write_text('#!/bin/sh\nexec shasum -a 256 "$@"\n')
            file.chmod(0o755)
        for name in candidate.READER | {TILE}:
            path = self.us / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("one")
        tile = (ROOT / "kindle/reader/OfflineDesk.sh").read_text()
        for old, new in (
            ("/mnt/us", self.us),
            ("/sys/class/graphics/fb0", self.fb),
            ("/usr/bin/mesquite", self.root / "mesquite"),
            ("/usr/bin/lua", self.root / "lua"),
            ("/tmp/pixel-", self.root / "pixel-"),
            ("/proc/", str(self.root / "proc") + "/"),
        ):
            tile = tile.replace(old, str(new))
        (self.us / TILE).write_text(tile)
        (self.us / "pixel-offline/reader").write_text(
            '#!/bin/sh\ncat "$(dirname "$0")/pilot" >>"$HOME/opened"\n'
            'echo "$PIXEL_PREVIOUS" >>"$HOME/previous"\n'
        )
        self.sign()
        self.env = dict(
            os.environ,
            HOME=str(self.root),
            PATH=str(self.root) + ":" + os.environ["PATH"],
        )
        if not shutil.which("flock"):
            lock = self.root / "flock"
            lock.write_text(
                f"#!{sys.executable}\nimport sys,fcntl\nfcntl.flock(int(sys.argv[-1]),fcntl.LOCK_EX|fcntl.LOCK_NB)\n"
            )
            lock.chmod(0o755)

    def sign(self):
        (self.us / "SHA256SUMS").write_text(
            "".join(
                f"{hashlib.sha256((self.us / n).read_bytes()).hexdigest()}  {n}\n"
                for n in sorted(candidate.READER)
            )
        )

    def tile(self, success=True):
        result = subprocess.run(
            ["sh", self.us / TILE, "--run"],
            check=False,
            cwd=self.root,
            capture_output=True,
            timeout=10,
            env=dict(
                os.environ,
                HOME=str(self.root),
                PATH=str(self.root) + ":" + os.environ["PATH"],
            ),
        )
        self.assertEqual(result.returncode == 0, success)

    def test_tile_without_arguments(self):
        env = dict(
            os.environ,
            HOME=str(self.root),
            PATH=str(self.root) + ":" + os.environ["PATH"],
        )
        subprocess.run(["sh", self.us / TILE], env=env, check=True, timeout=10)
        for _ in range(100):
            if (self.root / "opened").exists() and not list(
                self.root.glob("pixel-run.*")
            ):
                break
            time.sleep(0.05)
        self.assertEqual((self.root / "opened").read_text(), "one")
        self.assertFalse(list(self.root.glob("pixel-run.*")))

    def test_broken(self):
        for path in (
            self.us / "pixel-offline/app/config.xml",
            self.us / "pixel-offline/pilot",
            self.us / "SHA256SUMS",
        ):
            before = path.read_bytes()
            path.write_bytes(before[:-2])  # more than the last line break
            self.tile(False)
            path.unlink()
            self.tile(False)
            path.write_bytes(before)
        self.assertFalse((self.root / "opened").exists())
        self.assertEqual((self.root / "messages").read_text().count(BAD), 6)

    def test_leaflets_are_not_needed_to_open(self):
        """The instructions say what they are for. People delete such files."""
        self.tile()
        for name in ("START-HERE.txt", "pixel-offline/Go-LICENSE"):
            path = self.us / name
            before = path.read_bytes()
            path.write_bytes(before + b"\r\n")
            self.tile()
            path.unlink()
            self.tile()
            path.write_bytes(before)
        self.assertEqual((self.root / "opened").read_text(), "one" * 5)
        # The version is known, so an older setup can tell that it is older.
        pilot = self.us / "pixel-offline/pilot"
        before = pilot.read_bytes()
        pilot.write_text('#!/bin/sh\necho \'{"version":"9.9.9"}\'\n')
        self.sign()
        (self.us / "pixel-offline/Go-LICENSE").unlink()
        done = subprocess.run(
            ["sh", self.us / TILE, "--doctor"],
            check=False,
            env=self.env,
            capture_output=True,
            timeout=5,
        )
        self.assertEqual(json.loads(done.stdout), {"version": "9.9.9"})
        pilot.write_bytes(before)
        (self.us / "pixel-offline/Go-LICENSE").write_text("one")
        self.sign()
        self.assertNotIn(BAD, (self.root / "messages").read_text())
        self.assertNotIn("unfinished", (self.root / "messages").read_text())
        # Also on a first launch, before any copy was kept.
        shutil.rmtree(self.us / "pixel-versions")
        (self.us / "START-HERE.txt").unlink()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one" * 6)

    def test_stopped_update_opens_the_last_version(self):
        self.tile()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.tile()
        (self.us / "SHA256SUMS").unlink()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one" * 3)
        messages = (self.root / "messages").read_text()
        self.assertEqual(
            messages.count("Update unfinished. Using the last version."), 2
        )
        self.assertNotIn(BAD, messages)
        # Tools still hear that the copy is not whole.
        done = subprocess.run(
            ["sh", self.us / TILE, "--doctor"],
            check=False,
            env=self.env,
            capture_output=True,
            timeout=5,
        )
        self.assertEqual(json.loads(done.stdout), {"error": "copy"})
        self.assertNotEqual(
            subprocess.run(
                ["sh", self.us / TILE, "--verify"], check=False, env=self.env, timeout=5
            ).returncode,
            0,
        )
        # The rest of the update arrives, and it is used and kept.
        self.sign()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one" * 3 + "two")
        # Go back still holds when a leaflet goes or an update stops.
        versions = self.us / "pixel-versions"
        (versions / "back").write_bytes((versions / "previous").read_bytes())
        self.tile()
        (self.us / "START-HERE.txt").unlink()
        self.tile()
        (self.us / "pixel-offline/pilot").write_text("half")
        self.tile()
        self.assertEqual(
            (self.root / "opened").read_text(), "one" * 3 + "two" + "one" * 3
        )
        (versions / "back").unlink()
        (self.root / "opened").write_text("one" * 3 + "two")
        # A damaged saved copy is never used.
        (self.us / "pixel-offline/pilot").write_text("three")
        versions = self.us / "pixel-versions"
        (
            versions / (versions / "current").read_text() / "pixel-offline/pilot"
        ).write_text("broken")
        self.tile(False)
        self.assertEqual((self.root / "opened").read_text(), "one" * 3 + "two")

    def tap(self, then=None):
        """A finger on the tile. Measured on a real Kindle: the script launcher is
        in front for as long as the tapped script runs and for a moment after,
        then Home returns unless something else (then) took its place."""
        front = self.root / "front"
        (self.root / "lipc-get-prop").write_text(
            '#!/bin/sh\ncase "$2" in state) echo active;; activeApp) '
            'cat "$HOME/front" 2>/dev/null || echo com.lab126.KPPMainApp;; *) echo 0;; esac\n'
        )
        (self.root / "sleep").write_text(f"#!/bin/sh\nexec {REAL_SLEEP} 0.05\n")
        (self.root / "sleep").chmod(0o755)
        front.write_text("tech.hackerdude.shell_integration.launcher\n")
        # The launcher reads everything the script says, to print it. A copy
        # that kept this pipe open would keep the launcher in front.
        subprocess.run(
            ["sh", "-c", 'sh "$1" 2>&1 | cat', "launcher", self.us / TILE],
            env=self.env,
            check=False,
            timeout=10,
        )
        time.sleep(0.3)
        if then is True:
            return
        if then:
            front.write_text(then + "\n")
        else:
            front.unlink()

    def settled(self, path, wanted=True):
        for _ in range(100 if wanted else 40):
            # The shell makes the file a moment before it holds a word.
            if wanted and path.exists() and path.stat().st_size:
                return True
            time.sleep(0.05)
        return path.exists()

    def test_tap_under_the_script_launcher(self):
        self.tap()
        self.assertTrue(self.settled(self.root / "opened"))
        self.assertEqual((self.root / "opened").read_text(), "one")
        # A book opened straight after, or a launcher that never leaves, is left alone.
        (self.root / "opened").unlink()
        (self.root / "messages").unlink(missing_ok=True)
        for then in ("com.lab126.booklet.reader", True):
            self.tap(then)
            self.assertFalse(self.settled(self.root / "opened", False))
        self.assertFalse((self.root / "messages").exists())
        # A damaged copy with no saved version to use says so once Home is
        # back, where it can be read.
        shutil.rmtree(self.us / "pixel-versions")
        (self.us / "pixel-offline/pilot").write_text("two")
        self.tap()
        for _ in range(100):
            if (
                self.settled(self.root / "messages")
                and BAD in (self.root / "messages").read_text()
            ):
                break
            time.sleep(0.05)
        self.assertIn(BAD, (self.root / "messages").read_text())
        self.assertFalse((self.root / "opened").exists())

    def test_book_or_sleep_during_copy(self):
        for changed in ("state", "activeApp"):
            (self.root / "lipc-get-prop").write_text(
                '#!/bin/sh\nif [ -e "$HOME/copied" ] && [ "$2" = '
                + changed
                + " ]; then echo away; exit; fi\n"
                'case "$2" in activeApp) echo com.lab126.KPPMainApp;; state) echo active;; esac\n'
            )
            (self.root / "lua").write_text('#!/bin/sh\ntouch "$HOME/copied"\n')
            self.tile(False)
            self.assertFalse((self.root / "opened").exists())
            (self.root / "copied").unlink()
        self.assertEqual(
            (self.root / "messages").read_text().splitlines(), ["1 8 Opening"] * 2
        )

    def test_device(self):
        for path in (
            self.root / "mesquite",
            self.root / "lua",
            self.root / "uname",
        ):
            old = path.read_bytes()
            path.write_text("#!/bin/sh\nexit 1")
            if path.name == "mesquite":
                path.chmod(0o600)
            self.tile(False)
            path.write_bytes(old)
            path.chmod(0o755)
        (self.fb / "virtual_size").write_text("800,600")
        (self.fb / "modes").write_text("U:800x600p-0")
        self.tile(False)
        self.assertFalse((self.root / "opened").exists())
        self.assertEqual((self.root / "messages").read_text().count("This Kindle"), 4)

    # Every screen that 0.28.2 opened on must still open, or an update could
    # lock someone out of the desk with no way back to the version before.
    def test_proven_screen_is_never_refused(self):
        odd = {
            "stride": "600 bytes",
            "modes": "U:600x800p-0\nunknown",
            "mode": "D:600x800p-60.1",
            "virtual_size": "4096,800",
        }
        for name, words in odd.items():
            old = (self.fb / name).read_text()
            (self.fb / name).write_text(words)
            with self.subTest(name=name):
                self.tile()
                self.assertTrue((self.root / "opened").exists())
                (self.root / "opened").unlink()
            (self.fb / name).write_text(old)
        (self.fb / "pan").unlink()
        (self.fb / "stride").unlink()
        self.tile()
        self.assertTrue((self.root / "opened").exists())

    def test_copy_while_running(self):
        reader = self.us / "pixel-offline/reader"
        reader.write_text(
            '#!/bin/sh\ntouch "$HOME/ready"\nwhile [ ! -f "$HOME/copied" ]; do sleep 0.1; done\ncat pilot >"$HOME/seen"\n'
        )
        self.sign()
        env = dict(
            os.environ,
            HOME=str(self.root),
            PATH=str(self.root) + ":" + os.environ["PATH"],
        )
        with subprocess.Popen(["sh", self.us / TILE, "--run"], env=env) as proc:
            try:
                for _ in range(100):
                    if (self.root / "ready").exists():
                        break
                    time.sleep(0.05)
                self.assertTrue((self.root / "ready").exists())
                (self.us / "pixel-offline/pilot").write_text("two")
                self.sign()
            finally:
                (self.root / "copied").touch()
                proc.wait(timeout=5)
        self.assertEqual((self.root / "seen").read_text(), "one")
        self.tile()
        self.assertEqual((self.root / "seen").read_text(), "two")

    def test_link_on_fat(self):
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text('#!/bin/sh\n[ "$1 $2" = "-link inspect" ] || exit 1\ncat\n')
        pilot.chmod(0o600)
        self.sign()
        env = dict(
            os.environ,
            HOME=str(self.root),
            PATH=str(self.root) + ":" + os.environ["PATH"],
        )
        done = subprocess.run(
            ["sh", self.us / TILE, "-link", "inspect"],
            env=env,
            input=b"card",
            capture_output=True,
            check=True,
            timeout=5,
        )
        self.assertEqual(done.stdout, b"card")

    def test_panel_and_stale_runs(self):
        (self.fb / "virtual_size").write_text("608,10752")
        (self.fb / "mode").touch()
        (self.fb / "modes").write_text("U:600x800p-0\nU:800x600p-0\n")
        (self.fb / "pan").write_text("0,0")
        stale = self.root / "pixel-run.stale1"
        live = self.root / "pixel-run.alive1"
        for folder in (stale, live):
            folder.mkdir()
        proc = self.root / "proc/123"
        proc.mkdir(parents=True)
        (proc / "exe").symlink_to(live / "pixel-offline/pilot")
        (self.root / "pixel-tile.lock").touch()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one")
        self.assertTrue(live.exists())
        self.assertFalse(stale.exists())
        (self.fb / "pan").write_text("0,800")
        self.tile(False)

    def test_open_and_tap_share_one_launch(self):
        tool = self.root / "pixel"
        subprocess.run(
            ["go", "build", "-o", tool, "./pixel"], cwd=ROOT / "kindle", check=True
        )
        proc = self.root / "proc"
        proc.mkdir()
        (proc / "uptime").write_text("0.00 0.00\n")
        for name, body in {
            "sleep": 'if [ "$1" = 1 ]; then read up idle <"$HOME/proc/uptime"; echo "$((${up%.*}+1)) 0" >"$HOME/proc/uptime"; fi; exec /bin/sleep 0.05',
            "ssh": r"""
for cmd do :; done
cmd=$(printf '%s' "$cmd" | sed "s|/proc/|$HOME/proc/|g;s|/mnt/us|$HOME/us|g")
exec sh -c "$cmd"
""",
            "wget": """[ -f "$HOME/proc/32/status" ] && echo '{"ready":false,"first":true}'""",
            "lua": 'touch "$HOME/checking"; while [ ! -f "$HOME/resume" ]; do sleep 0.05; done',
        }.items():
            path = self.root / name
            path.write_text("#!/bin/sh\n" + body)
            path.chmod(0o700)
        (self.us / "pixel-offline/reader").write_text(
            """#!/bin/sh
echo launched >>"$HOME/launches"
mkdir -p "$HOME/proc/31" "$HOME/proc/32"
ln -s /var/tmp/pixel-run.123456/pixel-offline/reader "$HOME/proc/31/exe"
echo "Name: reader" >"$HOME/proc/31/status"
printf 'Name: pilot\\nPPid: 31\\n' >"$HOME/proc/32/status"
while [ ! -f "$HOME/stop" ]; do sleep 0.05; done
"""
        )
        self.sign()
        cli = [tool, "--socket", self.root / "control.sock", "kindle"]
        subprocess.run([*cli, "connect", "root@reader"], env=self.env, check=True)
        for count, first in enumerate((True, False), 1):
            cmds = [[*cli, "open"], ["sh", self.us / TILE]]
            if not first:
                cmds.reverse()
            with (
                self.subTest(cli_first=first),
                subprocess.Popen(cmds[0], env=self.env) as leader,
            ):
                try:
                    for _ in range(100):
                        if (self.root / "checking").exists():
                            break
                        time.sleep(0.05)
                    self.assertTrue((self.root / "checking").exists())
                    with subprocess.Popen(cmds[1], env=self.env) as other:
                        time.sleep(0.2)
                        (self.root / "resume").touch()
                        self.assertEqual(other.wait(timeout=6), 0)
                        self.assertEqual(leader.wait(timeout=6), 0)
                    self.assertEqual(
                        (self.root / "launches").read_text(), "launched\n" * count
                    )
                    self.assertEqual(
                        (self.root / "messages").read_text().count("Opening"), count
                    )
                finally:
                    (self.root / "resume").touch()
                    (self.root / "stop").touch()
                    for _ in range(100):
                        if not list(self.root.glob("pixel-run.*")):
                            break
                        time.sleep(0.05)
            for name in ("checking", "stop", "resume"):
                (self.root / name).unlink(missing_ok=True)
            for pid in ("31", "32"):
                shutil.rmtree(proc / pid, ignore_errors=True)

    def test_lock_precedes_verification(self):
        lua = self.root / "lua"
        lua.write_text(
            '#!/bin/sh\necho checking >>"$HOME/checking"\n'
            'while [ ! -f "$HOME/resume" ]; do sleep 0.1; done\n'
        )
        with subprocess.Popen(["sh", self.us / TILE, "--run"], env=self.env) as proc:
            try:
                for _ in range(100):
                    if (self.root / "checking").exists():
                        break
                    time.sleep(0.05)
                self.assertIn("Opening", (self.root / "messages").read_text())
                subprocess.run(
                    ["sh", self.us / TILE], env=self.env, check=True, timeout=3
                )
                # The tap ends at once. Give its copy time to reach the lock.
                time.sleep(1)
                self.assertEqual((self.root / "checking").read_text(), "checking\n")
                self.assertFalse((self.us / "pixel-versions").exists())
            finally:
                (self.root / "resume").touch()
                self.assertEqual(proc.wait(timeout=5), 0)

    def test_second_tap_and_term(self):
        (self.us / "pixel-offline/reader").write_text(
            '#!/bin/sh\necho open >>"$HOME/ready"\ntrap "exit 0" TERM\n'
            'while [ ! -e "$HOME/stop" ]; do sleep 0.1; done\n'
        )
        self.sign()
        with subprocess.Popen(["sh", self.us / TILE, "--run"], env=self.env) as proc:
            try:
                for _ in range(100):
                    if (self.root / "ready").exists():
                        break
                    time.sleep(0.05)
                self.assertTrue((self.root / "ready").exists())
                self.assertEqual(
                    (self.root / "messages").read_text().count("Opening"), 1
                )
                self.tile()
                self.assertEqual(
                    (self.root / "messages").read_text().count("Opening"), 1
                )
                self.assertEqual((self.root / "ready").read_text(), "open\n")
                proc.terminate()
                proc.wait(timeout=4)
                self.assertFalse(list(self.root.glob("pixel-run.*")))
            finally:
                (self.root / "stop").touch()
                proc.wait(timeout=5)
        self.tile()
        self.assertEqual((self.root / "ready").read_text(), "open\nopen\n")
        self.assertFalse(list(self.us.glob("pixel-versions/**/new.*")))

    def test_killed_reader_reopens(self):
        # Run the Go launcher against a private process table and fake window.
        src = ROOT / "kindle/reader"
        code = (src / "main.go").read_text()
        for old, new in (
            (
                'runtime.GOOS != "linux" || runtime.GOARCH != "arm"',
                'runtime.GOOS == ""',
            ),
            ("/usr/bin/mesquite", str(self.root / "mesquite")),
            ("/usr/bin/lua", str(self.root / "lua")),
            ("/tmp/pixel-desk.lock", str(self.root / "display.lock")),
            ("/proc/", str(self.root / "proc") + "/"),
            ("/var/local/pixel-companion", str(self.root / "pair")),
        ):
            code = code.replace(old, new)
        (self.root / "main.go").write_text(code)
        shutil.copy(src / "open.lua", self.root)
        programs = self.us / "pixel-offline"
        (programs / "reader").unlink()
        subprocess.run(
            ["go", "build", "-o", programs / "reader", "main.go"],
            cwd=self.root,
            check=True,
        )
        marker = self.us / "pixel-data/desk/display.pending"
        marker.parent.mkdir(parents=True)
        (programs / "pilot").write_text(
            '#!/bin/sh\necho "$PPID" >"$HOME/reader.pid"\n'
            'marker="$PIXEL_USB/pixel-data/desk/display.pending"\n'
            'test ! -e "$marker" || exit 1\n'
            'echo "568f6226-7ff0-44d6-834b-a293611ea87a" >"$marker"\n'
            'echo "Check browser geometry and sleep state. Initial override 0" >>"$marker"\n'
            'echo "http://127.0.0.1:8788/#' + "a" * 48 + '"\nread -r line\n'
            'sleep 0.2\n./panel leave && rm "$marker"\n'
        )
        (programs / "panel").write_text(
            '#!/bin/sh\ncase "$1" in check|leave) exit 0;; esac\nexec sleep 15\n'
        )
        (self.root / "mesquite").write_text(
            '#!/bin/sh\nmkdir -p "$HOME/proc/$$"\n'
            'printf "%s\\000" "$0" "$@" >"$HOME/proc/$$/cmdline"\n'
            'echo $$ >>"$HOME/windows"\nexec sleep 15\n'
        )
        (self.root / "lua").write_text(
            '#!/bin/sh\ncase "$2" in assert*) exit 0;; esac\nread -r url && echo "$url" >>"$HOME/opened"\n'
        )
        self.sign()
        windows = self.root / "windows"

        def tap(count):
            proc = subprocess.Popen(["sh", self.us / TILE, "--run"], env=self.env)
            self.addCleanup(proc.wait, timeout=5)
            self.addCleanup(proc.terminate)
            for _ in range(100):
                if proc.poll() is not None:
                    self.fail("tap did not open the desk")
                if all(
                    path.exists() and len(path.read_text().split()) == count
                    for path in (windows, self.root / "opened")
                ):
                    return proc
                time.sleep(0.05)
            self.fail("window did not open")

        first = tap(1)
        abandoned = int(windows.read_text())
        # Even a stalled supervisor must not retain the reader's lock.
        first.send_signal(signal.SIGSTOP)
        try:
            os.kill(int((self.root / "reader.pid").read_text()), signal.SIGKILL)
            with (self.root / "pixel-tile.lock").open("r+") as lock:
                for _ in range(100):
                    try:
                        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                        break
                    except BlockingIOError:
                        time.sleep(0.02)
                else:
                    self.fail("the tile stayed locked after the reader died")
        finally:
            first.send_signal(signal.SIGCONT)
            first.wait(timeout=5)
        os.kill(abandoned, 0)
        self.assertFalse(marker.exists())
        second = tap(2)
        with self.assertRaises(ProcessLookupError):
            os.kill(abandoned, 0)
        second.terminate()
        second.wait(timeout=5)
        self.assertFalse(marker.exists())

    def test_killed_reader_keeps_cleanup_files(self):
        (self.us / "pixel-offline/reader").write_text(
            '#!/bin/sh\n(sleep 0.3; cat panel >"$HOME/cleanup") &\nkill -KILL $$\n'
        )
        self.sign()
        self.tile(False)
        self.assertEqual((self.root / "cleanup").read_text(), "one")

    def test_reboot_during_update_and_rollback(self):
        # Simulate both legacy marker policies with a private, native pilot.
        src = self.root / "src"
        shutil.copytree(ROOT / "kindle/offline", src / "offline")
        shutil.copytree(ROOT / "kindle/internal", src / "internal")
        shutil.copy(ROOT / "kindle/go.mod", src)
        boot = self.root / "boot_id"
        for name in ("main.go", "watch.go"):
            path = src / "offline" / name
            path.write_text(
                path.read_text()
                .replace(
                    'runtime.GOOS == "linux" && runtime.GOARCH == "arm"',
                    'runtime.GOOS != ""',
                )
                .replace("/proc/sys/kernel/random/boot_id", str(boot))
                .replace("/mnt/us", str(self.us))
            )
        current = self.root / "current"
        subprocess.run(["go", "build", "-o", current, "./offline"], cwd=src, check=True)
        prior = "568f6226-7ff0-44d6-834b-a293611ea87a"
        marker = self.us / "pixel-offline/desk/display.pending"
        marker.parent.mkdir()
        state = marker.with_name("state.A")
        state.write_text("saved words")
        pilot = self.us / "pixel-offline/pilot"
        reader = self.us / "pixel-offline/reader"
        reader.write_text(
            '#!/bin/sh\nif cmp -s pilot "$HOME/current"; then echo current; else cat pilot; fi >>"$HOME/runs"\n'
        )
        for legacy in ("6b4d9c7", "0.24.0"):
            with self.subTest(legacy=legacy):
                pilot.write_text(legacy + "\n")
                self.sign()
                self.tile()
                boot.write_text(prior)
                note = (
                    prior
                    + "\nCheck browser geometry and sleep state. Initial override 0\n"
                )
                marker.write_text(note)
                shutil.copyfile(current, pilot)
                self.tile(False)
                self.assertEqual(marker.read_text(), note)
                self.sign()
                self.tile()
                versions = self.us / "pixel-versions"
                back = versions / "back"
                back.write_bytes((versions / "previous").read_bytes())
                self.tile()
                self.assertEqual(
                    (self.root / "runs").read_text().splitlines()[-1], "current"
                )
                self.assertEqual(marker.read_text(), note)
                boot.write_text("458a1c74-d542-46f8-a13b-ee1e4973fa15")
                messages = (self.root / "messages").read_bytes()
                result = subprocess.run(
                    ["sh", self.us / TILE, "--doctor"],
                    env=self.env,
                    check=True,
                    capture_output=True,
                )
                self.assertEqual(json.loads(result.stdout)["version"], "0.29.0")
                self.assertEqual((self.root / "messages").read_bytes(), messages)
                self.assertEqual(marker.read_text(), note)
                self.tile()
                self.assertFalse(marker.exists())
                self.assertEqual(
                    (self.root / "runs").read_text().splitlines()[-1], legacy
                )
                self.assertEqual(state.read_text(), "saved words")
        # A stopped update opens the last version over a marker only once a
        # restart has settled it.
        back.unlink()
        pilot.write_text("half")
        marker.write_text(note)
        boot.write_text(prior)
        ran = (self.root / "runs").read_text()
        self.tile(False)
        self.assertEqual(marker.read_text(), note)
        self.assertEqual((self.root / "runs").read_text(), ran)
        boot.write_text("458a1c74-d542-46f8-a13b-ee1e4973fa15")
        self.tile()
        self.assertFalse(marker.exists())
        self.assertEqual((self.root / "runs").read_text(), ran + "current\n")
        self.assertEqual(state.read_text(), "saved words")

    def test_go_back_without_room_for_the_new_version(self):
        self.tile()
        versions = self.us / "pixel-versions"
        old = (versions / "current").read_text()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        new = hashlib.sha256((self.us / "SHA256SUMS").read_bytes()).hexdigest()
        sync = self.root / "sync"
        sync.write_text("#!/bin/sh\nexit 1\n")
        sync.chmod(0o755)
        back = versions / "back"
        offered = self.root / "previous"
        for choose, program, other in (
            (False, "two", old),
            (False, "two", old),
            (True, "one", new),
            (False, "one", new),
            (True, "two", old),
        ):
            if choose:
                back.write_text(offered.read_text().splitlines()[-1])
            self.tile()
            self.assertEqual((self.root / "opened").read_text()[-3:], program)
            self.assertEqual(offered.read_text().splitlines()[-1], other)
            self.assertEqual((versions / "current").read_text(), old)
            self.assertFalse((versions / new).exists())
        self.assertFalse(back.exists())
        # If room returns on the next tap, keep the choice through the save.
        back.write_text(old)
        sync.unlink()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwotwooneonetwoone")
        self.assertEqual((versions / "current").read_text(), new)
        self.assertEqual(offered.read_text().splitlines()[-1], new)

    def test_full_version_storage(self):
        self.tile()
        versions = self.us / "pixel-versions"
        oldest = versions / (versions / "current").read_text()
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text("two")
        self.sign()
        self.tile()
        pilot.write_text("three")
        self.sign()
        for name in ("previous.new", "current.new"):
            with self.subTest(name=name):
                blocked = versions / name
                blocked.mkdir()
                self.tile()
                blocked.rmdir()
                self.assertTrue((oldest / "SHA256SUMS").is_file())
                self.assertEqual(
                    (self.root / "previous").read_text().splitlines()[-1],
                    (versions / "current").read_text(),
                )
        self.assertEqual((self.root / "opened").read_text(), "onetwothreethree")
        self.assertNotIn(BAD, (self.root / "messages").read_text())

    def test_version_write_does_not_follow_a_link_to_saved_text(self):
        note = self.us / "pixel-data/desk/note"
        note.parent.mkdir(parents=True)
        note.write_text("keep")
        versions = self.us / "pixel-versions"
        versions.mkdir()
        (versions / "previous.new").symlink_to(note)
        self.tile()
        self.assertEqual(note.read_text(), "keep")
        self.assertEqual((self.root / "opened").read_text(), "one")

    def test_unavailable_version_directory(self):
        (self.us / "pixel-versions").write_text("keep")
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one")
        self.assertNotIn(BAD, (self.root / "messages").read_text())

    def snapshot(self, text):
        (self.us / "pixel-offline/pilot").write_text(text)
        self.sign()
        name = hashlib.sha256((self.us / "SHA256SUMS").read_bytes()).hexdigest()
        return shutil.copytree(
            self.us,
            self.us / "pixel-versions" / name,
            ignore=shutil.ignore_patterns("pixel-versions"),
        )

    def test_a_tap_reads_each_program_once_before_opening(self):
        """Reading them all takes a Kindle 0.8 seconds. The copy that is kept
        is read once the desk is open."""
        self.tile()
        damaged = self.snapshot("old")
        (damaged / "pixel-offline/pilot").write_text("odd")
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        self.tile()
        real = shutil.which("sha256sum", path=self.env["PATH"])
        kept = self.root / "real-sha256sum"
        if Path(real).parent == self.root:
            Path(real).rename(kept)
        else:
            kept.write_text(f'#!/bin/sh\nexec {real} "$@"\n')
            kept.chmod(0o755)
        count = self.root / "sha256sum"
        count.write_text(
            '#!/bin/sh\nfor name; do case "$name" in *pixel-offline/pilot) echo "$PWD" >>"$HOME/read";; esac; done\n'
            'exec "$HOME/real-sha256sum" "$@"\n'
        )
        count.chmod(0o755)
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one" + "two" * 2)
        self.assertEqual((damaged / "pixel-offline/pilot").read_text(), "odd")
        self.assertEqual(len((self.root / "read").read_text().splitlines()), 1)
        versions = self.us / "pixel-versions"
        previous = (versions / "previous").read_text()
        self.assertEqual(
            (self.root / "previous").read_text().splitlines()[-1], previous
        )

    def test_going_back_to_a_damaged_version_opens_this_one(self):
        self.tile()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        self.tile()
        versions = self.us / "pixel-versions"
        previous = (versions / "previous").read_text()
        (versions / "back").write_text(previous)
        (versions / previous / "pixel-offline/pilot").write_text("bad")
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "one" + "two" * 2)
        # It says so once, and the choice does not linger.
        self.assertFalse((versions / "back").exists())
        self.tile()
        self.assertEqual(
            (self.root / "messages").read_text().count("The older version is damaged."),
            1,
        )
        # A stopped update matters more, and both messages use one line.
        (versions / "back").write_text(previous)
        whole = (self.us / "SHA256SUMS").read_bytes()
        (self.us / "SHA256SUMS").unlink()
        self.tile()
        self.assertIn(
            "Update unfinished", (self.root / "messages").read_text().splitlines()[-1]
        )
        self.assertFalse((versions / "back").exists())
        (self.us / "SHA256SUMS").write_bytes(whole)
        # A version with a file missing is not offered at all.
        (versions / previous / "pixel-offline/pilot").unlink()
        self.tile()
        self.assertEqual((self.root / "previous").read_text().splitlines()[-1], "")

    def test_a_bad_read_while_copying_is_copied_again(self):
        """The check reads the copy that runs. One bad read is no reason to stay shut."""
        self.tile()
        real = shutil.which("cp", path=os.environ["PATH"])
        cp = self.root / "cp"
        cp.write_text(
            f'#!/bin/sh\n{real} "$@" || exit 1\n'
            'case "$2" in "$HOME"/pixel-run.*/pixel-offline/pilot) [ -e "$HOME/hurt" ] || { touch "$HOME/hurt"; echo bad >"$2"; };; esac\n'
        )
        cp.chmod(0o755)
        self.tile()
        self.assertTrue((self.root / "hurt").exists())
        self.assertEqual((self.root / "opened").read_text(), "one" * 2)
        # When every copy goes bad, nothing opens. That holds without the
        # leaflets and for a saved version too.
        cp.write_text(cp.read_text().replace('[ -e "$HOME/hurt" ] ||', "false ||"))
        self.tile(False)
        (self.us / "START-HERE.txt").unlink()
        self.tile(False)
        (self.us / "SHA256SUMS").unlink()
        self.tile(False)
        self.assertEqual((self.root / "opened").read_text(), "one" * 2)

    def test_interrupted_version_cleanup(self):
        self.tile()
        versions = self.us / "pixel-versions"
        oldest = versions / (versions / "current").read_text()
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text("two")
        self.sign()
        self.tile()
        second = (versions / "current").read_text()
        pilot.write_text("three")
        self.sign()
        # Stopped after saving previous, before saving current.
        (versions / "previous").write_text(second)
        self.tile()
        self.assertFalse(oldest.exists())
        self.assertEqual((versions / "previous").read_text(), second)
        self.assertEqual((versions / second / "pixel-offline/pilot").read_text(), "two")
        self.assertEqual((self.root / "opened").read_text(), "onetwothree")

    def test_stop_during_version_removal(self):
        self.tile()
        versions = self.us / "pixel-versions"
        oldest = (versions / "current").read_text()
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text("two")
        self.sign()
        self.tile()
        # Stop after removing just the first member of the oldest copy.
        real = shutil.which("rm")
        rm = self.root / "rm"
        rm.write_text(
            '#!/bin/sh\ncase "$2" in\n'
            "  START-HERE.txt) file=$2;;\n"
            f'  */new.??????) file="$2/{oldest}/START-HERE.txt";;\n'
            f'  *) exec {real} "$@";;\nesac\n'
            f'{real} "$file" && touch "$HOME/stopped"\nexit 1\n'
        )
        rm.chmod(0o755)
        pilot.write_text("three")
        self.sign()
        self.tile()
        self.assertTrue((self.root / "stopped").exists())
        rm.unlink()
        self.tile()
        self.assertEqual(
            {p.name for p in versions.iterdir() if p.is_dir()},
            {(versions / name).read_text() for name in ("current", "previous")},
        )

    def allow_tidy(self):
        reader = self.us / "pixel-offline/reader"
        reader.write_text(
            reader.read_text() + f'\n[ ! -f "$HOME/wait" ] || {REAL_SLEEP} 2\n'
        )
        self.sign()
        quick = self.root / "sleep"
        quick.write_text(f'#!/bin/sh\n[ "$1" = 30 ] || exec {REAL_SLEEP} "$@"\n')
        quick.chmod(0o755)

    def test_cleanup_waits_for_a_kept_previous_version(self):
        self.allow_tidy()
        self.tile()
        versions = self.us / "pixel-versions"
        oldest = versions / (versions / "current").read_text()
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text("two")
        self.sign()
        self.tile()
        second = (versions / "current").read_text()
        wait = self.root / "wait"
        wait.touch()
        for missing in ("", "0" * 64):
            with self.subTest(previous=missing):
                (versions / "previous").write_text(missing)
                self.tile()
                self.assertTrue((oldest / "SHA256SUMS").is_file())
        # A successful update supplies a known previous version again.
        wait.unlink()
        pilot.write_text("three")
        self.sign()
        self.tile()
        self.assertEqual((versions / "previous").read_text(), second)
        self.assertFalse(oldest.exists())

    def test_cleanup_needs_another_sound_version(self):
        for fault in ("same", "damaged", "current", "previous"):
            with self.subTest(fault=fault):
                self.tearDown()
                self.setUp()
                self.allow_tidy()
                self.tile()
                versions = self.us / "pixel-versions"
                pilot = self.us / "pixel-offline/pilot"
                pilot.write_text("two")
                self.sign()
                self.tile()
                current = (versions / "current").read_text()
                previous = versions / (versions / "previous").read_text()
                good = self.snapshot("good")
                pilot.write_text("two")
                self.sign()
                if fault == "same":
                    # An update stopped between its two saves, then this
                    # version was copied back.
                    (versions / "previous").write_text(current)
                elif fault == "damaged":
                    (previous / "pixel-offline/pilot").write_text("bad")
                else:
                    # Another launch updates the desk while this one reads the
                    # unused version in full.
                    real = shutil.which("sha256sum", path=self.env["PATH"])
                    hasher = self.root / "sha256sum"
                    if Path(real) == hasher:
                        real = self.root / "real-sum"
                        hasher.rename(real)
                    hasher.write_text(
                        f'#!/bin/sh\ncase "$PWD $*" in *{good.name}*pilot*)\n'
                        f'  printf %s {good.name} >"{versions}/{fault}";; esac\n'
                        f'exec "{real}" "$@"\n'
                    )
                    hasher.chmod(0o755)
                (self.root / "wait").touch()
                self.tile()
                self.assertTrue((good / "SHA256SUMS").is_file())
                if fault == "same":
                    self.assertNotIn(
                        current, (self.root / "previous").read_text().splitlines()[-1:]
                    )

    def test_go_back_without_room_or_leaflets(self):
        self.tile()
        versions = self.us / "pixel-versions"
        old = (versions / "current").read_text()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        sync = self.root / "sync"
        sync.write_text("#!/bin/sh\nexit 1\n")
        sync.chmod(0o755)
        self.tile()
        leaflet = self.us / "START-HERE.txt"
        words = leaflet.read_text()
        offered = self.root / "previous"
        leaflet.unlink()
        (versions / "back").write_text(old)
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwoone")
        new = hashlib.sha256((self.us / "SHA256SUMS").read_bytes()).hexdigest()
        self.assertEqual(offered.read_text().splitlines()[-1], new)
        # Putting the leaflet back is not an update.
        leaflet.write_text(words)
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwooneone")
        # A new copy is one, even without its leaflet.
        (self.us / "pixel-offline/pilot").write_text("three")
        self.sign()
        leaflet.unlink()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwooneonethree")
        self.assertEqual(offered.read_text().splitlines()[-1], old)
        # So is one whose first launch had no leaflet.
        (versions / "back").write_text(old)
        leaflet.write_text(words)
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwooneonethreeone")
        # Nor does an old choice hold if it cannot be cleared.
        rm = self.root / "rm"
        rm.write_text(
            '#!/bin/sh\ncase "$*" in */back) exit 1;; esac\n'
            f'exec {shutil.which("rm")} "$@"\n'
        )
        rm.chmod(0o755)
        (self.us / "pixel-offline/pilot").write_text("four")
        self.sign()
        leaflet.unlink()
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwooneonethreeonefour")

    def test_only_intact_unused_programs_are_removed(self):
        versions = self.us / "pixel-versions"
        self.allow_tidy()
        self.tile()
        previous = versions / (versions / "current").read_text()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        self.tile()
        current = versions / (versions / "current").read_text()
        # Both pointers were saved, but cleanup never ran.
        obsolete = self.snapshot("obsolete")
        damaged = self.snapshot("damaged")
        (damaged / "pixel-offline/pilot").write_text("changed")
        personal = self.snapshot("personal")
        note = personal / "pixel-offline/app/.note"
        note.write_text("my words")
        linked = self.snapshot("linked")
        app = linked / "pixel-offline/app"
        app.rename(self.root / "app")
        app.symlink_to(self.root / "app")
        alias = self.snapshot("alias")
        alias.rename(self.root / "saved")
        alias.symlink_to(self.root / "saved")
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        (self.root / "wait").touch()
        self.tile()
        for folder in (current, previous, damaged, personal, linked, alias):
            with self.subTest(folder=folder):
                self.assertTrue((folder / "SHA256SUMS").is_file())
                self.assertTrue((folder / "pixel-offline/app/index.html").is_file())
        self.assertEqual(note.read_text(), "my words")
        self.assertTrue(alias.is_symlink())
        self.assertTrue(app.is_symlink())
        self.assertFalse(obsolete.exists())

    def test_snapshot_repair(self):
        self.tile()
        versions = self.us / "pixel-versions"
        snapshot = versions / (versions / "current").read_text()
        pilot = snapshot / "pixel-offline/pilot"
        pilot.write_text("")
        keep = snapshot / "keep.txt"
        keep.write_text("my words")
        stale = versions / "new.abc123"
        stale.mkdir()
        for path in (versions / "new.abc12", self.us / "new.abc123"):
            path.mkdir()
        (versions / "new.123456").write_text("keep")
        (versions / "new.abcdef").symlink_to(stale)
        self.tile()
        self.assertFalse(stale.exists())
        self.assertTrue((versions / "new.abc12").is_dir())
        self.assertTrue((self.us / "new.abc123").is_dir())
        self.assertTrue((versions / "new.abcdef").is_symlink())
        self.assertEqual((versions / "new.123456").read_text(), "keep")
        self.assertEqual(keep.read_text(), "my words")
        self.assertEqual(pilot.read_text(), "one")

    def test_a_kept_copy_that_went_bad_is_repaired_behind_the_open_desk(self):
        self.tile()
        versions = self.us / "pixel-versions"
        pilot = versions / (versions / "current").read_text() / "pixel-offline/pilot"
        # The length is right, so only a full read can tell.
        pilot.write_text("bad")
        quick = self.root / "sleep"
        quick.write_text(
            f'#!/bin/sh\n[ "$1" != 30 ] || exec {REAL_SLEEP} 0.3\nexec {REAL_SLEEP} "$@"\n'
        )
        quick.chmod(0o755)
        reader = (self.us / "pixel-offline/reader").read_text()
        # A desk that closed before its turn leaves the copy for next time.
        self.tile()
        time.sleep(0.6)
        self.assertEqual(pilot.read_text(), "bad")
        (self.us / "pixel-offline/reader").write_text(reader + f"\n{REAL_SLEEP} 2\n")
        self.sign()
        self.tile()
        pilot = versions / (versions / "current").read_text() / "pixel-offline/pilot"
        pilot.write_text("bad")
        self.tile()
        self.assertEqual(pilot.read_text(), "one")
        self.assertEqual(
            [p.name for p in versions.iterdir() if p.name.startswith("new.")], []
        )
        self.assertEqual(list(self.root.glob("pixel-run.*")), [])

    def test_the_older_version_never_lands_in_the_newer_ones_folder(self):
        # Both stay open long enough for the check that starts later.
        reader = self.us / "pixel-offline/reader"
        reader.write_text(reader.read_text() + f"\n{REAL_SLEEP} 1.5\n")
        self.sign()
        self.tile()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        self.tile()
        versions = self.us / "pixel-versions"
        current = versions / (versions / "current").read_text()
        quick = self.root / "sleep"
        quick.write_text(
            f'#!/bin/sh\n[ "$1" != 30 ] || {{ echo >>"$HOME/waits"; exec {REAL_SLEEP} 0.3; }}\nexec {REAL_SLEEP} "$@"\n'
        )
        quick.chmod(0o755)
        (versions / "back").write_text((versions / "previous").read_text())
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwoone")
        self.assertFalse((self.root / "waits").exists())
        self.assertEqual((current / "pixel-offline/pilot").read_text(), "two")

    def test_snapshot_sync_failure(self):
        sync = self.root / "sync"
        sync.write_text("#!/bin/sh\nexit 1\n")
        sync.chmod(0o755)
        self.tile()
        versions = self.us / "pixel-versions"
        self.assertEqual((self.root / "opened").read_text(), "one")
        self.assertFalse([p for p in versions.iterdir() if p.is_dir()])

    def test_doctor_incomplete(self):
        (self.us / "pixel-offline/pilot").unlink()
        done = subprocess.run(
            ["sh", self.us / TILE, "--doctor"],
            check=False,
            env=self.env,
            capture_output=True,
            timeout=5,
        )
        self.assertFalse((self.root / "messages").exists())
        self.assertEqual(done.returncode, 0)
        self.assertEqual(json.loads(done.stdout), {"error": "copy"})
        self.assertFalse((self.root / "opened").exists())

    def test_pair_never_launches_legacy_tile(self):
        import runpy

        pairing = runpy.run_path(str(ROOT / "mac/pair_reader.py"))
        ssh = self.root / "ssh"
        ssh.write_text(
            '#!/bin/sh\ncmd=$(printf "%s" "$1" | sed "s|/mnt/us|$HOME/us|g")\nexec sh -c "$cmd"\n'
        )
        ssh.chmod(0o755)
        device = pairing["Device"](
            "reader", pairing["READER_HELPER"], "home", [str(ssh)]
        )
        (self.us / "pixel-offline/pilot").write_text(
            '#!/bin/sh\n[ "$1 $2" = "-link inspect" ] || exit 1\ncat\n'
        )
        self.sign()
        with patch.dict(os.environ, self.env):
            self.assertEqual(device.run("inspect", data=b"card"), b"card")
        (self.us / TILE).write_text('echo opened > "$HOME/opened"\n')
        with patch.dict(os.environ, self.env), self.assertRaises(pairing["Failed"]):
            device.run("inspect")
        self.assertFalse((self.root / "opened").exists())

    def test_return_to_current_version(self):
        self.tile()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        self.tile()
        versions = self.us / "pixel-versions"
        back = versions / "back"
        for choice in ("previous", "current"):
            back.write_bytes((versions / choice).read_bytes())
            self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwoonetwo")
        self.assertFalse(back.exists())

    def test_recopy_same_zip(self):
        self.tile()
        (self.us / "pixel-offline/pilot").write_text("two")
        self.sign()
        original = self.root / "original"
        shutil.copy2(self.us / "SHA256SUMS", original)
        self.tile()
        back = self.us / "pixel-versions/back"
        back.write_bytes((self.us / "pixel-versions/previous").read_bytes())
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwoone")
        shutil.copy2(original, self.us / "SHA256SUMS")
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwoonetwo")
        self.assertFalse(back.exists())

    def test_older_version_with_fewer_files(self):
        self.tile()
        versions = self.us / "pixel-versions"
        first = versions / (versions / "current").read_text()
        added = "pixel-offline/CLDR-LICENSE"
        (first / added).unlink()
        kept = [
            line
            for line in (first / "SHA256SUMS").read_text().splitlines(True)
            if added not in line
        ]
        (first / "SHA256SUMS").write_text("".join(kept))
        old = hashlib.sha256("".join(kept).encode()).hexdigest()
        first.rename(versions / old)
        (versions / "current").write_text(old)
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text("two")
        self.sign()
        self.tile()
        self.assertEqual((self.root / "previous").read_text().splitlines()[-1], old)
        (versions / "back").write_text(old)
        self.tile()
        self.assertEqual((self.root / "opened").read_text(), "onetwoone")
        for text in ("three", "four"):
            pilot.write_text(text)
            self.sign()
            self.tile()
        self.assertFalse((versions / old).exists())

    def test_update(self):
        (self.us / "pixel-offline/._pilot").touch()
        desk = self.us / "pixel-offline/desk"
        desk.mkdir()
        (desk / "state.A").write_text("keep me")
        self.tile()
        pilot = self.us / "pixel-offline/pilot"
        pilot.write_text("two")
        self.tile()
        self.sign()
        self.tile()
        self.tile()
        previous = (self.root / "previous").read_text().splitlines()
        self.assertTrue(previous[2] and previous[2] == previous[3])
        (self.us / "pixel-versions/back").write_text(previous[2])
        self.tile()
        # The half copied update opened the version before it.
        self.assertEqual((self.root / "opened").read_text(), "oneonetwotwoone")
        self.assertEqual((desk / "state.A").read_text(), "keep me")
        pilot.write_text("three")
        self.sign()
        self.tile()
        self.assertEqual(
            len([p for p in (self.us / "pixel-versions").iterdir() if p.is_dir()]), 2
        )


if __name__ == "__main__":
    unittest.main()
