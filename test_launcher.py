"""Exercise the real launcher loop with isolated fake device commands."""

import os
import subprocess
import tempfile
import unittest
from pathlib import Path

MOCK = """#!/bin/sh
case "${0##*/}" in
flock) exit 0 ;;
sleep) exit 0 ;;
panel)
    if [ "$1" = check ]; then [ "$scenario" != unsupported ]; exit $?; fi
    touch entered
    echo "$1" >>events
    [ "$1:$scenario" != enter:partial ] ;;
curl)
    case "$*" in
        */clock) [ "$scenario" != preflight ]; exit $? ;;
    esac
    if [ ! -f entered ]; then echo 1
    elif [ "$scenario" = offline ]; then echo missed >>events; exit 1
    else echo 0; fi ;;
lipc-get-prop)
    case "$2" in
        activeApp)
            if [ -f entered ] && [ "$scenario" = switch ]; then echo switched >>events; echo home
            else echo com.lab126.browser; fi ;;
        battLevel)
            if [ -f entered ] && [ "$scenario" = low ]; then echo low >>events; echo 15
            else echo 80; fi ;;
        preventScreenSaver) cat flag ;;
    esac ;;
lipc-set-prop)
    if [ "$1" = com.lab126.appmgrd ]; then
        [ "$#" -eq 3 ] && [ "$2" = start ] || exit 2
        echo "$3" >>opened
        [ "$scenario" != rejected ]
        exit $?
    fi
    [ "$2" = preventScreenSaver ] || exit 0
    echo "power $3" >>events
    if [ "$3" = 0 ]; then
        if [ "$scenario" = retry ] && [ ! -f warned ]; then
            touch warned
            kill -TERM "$PPID"
            exit 1
        fi
        [ "$scenario" != failed ] || exit 1
    fi
    echo "$3" >flag ;;
esac
"""


class LauncherTest(unittest.TestCase):
    def launch(self, scenario, expected, code=0):
        source = Path(__file__).with_name("kindle") / "PixelCompanion.sh"
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for name in [
                "panel",
                "flock",
                "sleep",
                "curl",
                "lipc-get-prop",
                "lipc-set-prop",
            ]:
                stub = root / name
                stub.write_text(MOCK)
                stub.chmod(0o700)
            (root / "server").write_text("http://desk.invalid")
            (root / "uuid").write_text("a" * 32)
            (root / "events").touch()
            prior = scenario == "prior"
            (root / "flag").write_text("1" if prior else "0")
            script = (
                source.read_text()
                .replace("/mnt/us/pixel-desk", ".")
                .replace("/tmp/pixel-desk.lock", "lock")
                .replace("/proc/sys/kernel/random/uuid", "uuid")
            )
            run = subprocess.run(
                ["sh", "-c", script, "launcher", "--run"],
                check=False,
                cwd=root,
                env={"PATH": temp + os.pathsep + "/usr/bin:/bin", "scenario": scenario},
                timeout=5,
                capture_output=True,
                text=True,
            )
            self.assertEqual(run.returncode, code, run.stderr)
            opened = root / "opened"
            if scenario in ("preflight", "unsupported"):
                self.assertFalse(opened.exists())
            else:
                self.assertEqual(
                    opened.read_text().splitlines(),
                    [
                        "app://com.lab126.browser?url=http://desk.invalid/?panel="
                        + "a" * 32
                    ],
                )
            self.assertEqual((root / "events").read_text().splitlines(), expected)
            self.assertEqual(
                (root / "flag").read_text().strip(),
                "1" if prior or scenario == "failed" else "0",
            )
            if scenario == "failed":
                self.assertIn("Could not confirm sleep restoration", run.stderr)

    def test_session_cleanup(self):
        for scenario in ["normal", "low", "switch", "offline", "retry", "failed"]:
            with self.subTest(scenario=scenario):
                cause = {
                    "offline": ["missed"] * 3,
                    "switch": ["switched"],
                    "low": ["low"],
                }.get(scenario, [])
                attempts = {"retry": 2, "failed": 3}.get(scenario, 1)
                self.launch(
                    scenario,
                    ["enter", "power 1", *cause, *(["power 0"] * attempts), "leave"],
                )

    def test_preflight_failure(self):
        self.launch("preflight", [], code=1)
        self.launch("unsupported", [], code=1)

    def test_rejected_browser_launch_leaves_display_alone(self):
        self.launch("rejected", [], code=1)

    def test_partial_enter_and_existing_override(self):
        for scenario in ["partial", "prior"]:
            with self.subTest(scenario=scenario):
                self.launch(scenario, ["enter", "leave"])


if __name__ == "__main__":
    unittest.main()
