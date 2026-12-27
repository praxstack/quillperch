"""Reader menu through Go, native bridge, helper, browser and watchdog on desktop."""

import os
import select
import shutil
import subprocess
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from test_offline import running
from test_watchdog import build_fixture


def test_reader_launch():
    lua = shutil.which("lua")
    if not lua:
        raise RuntimeError("The isolated launcher test needs a local Lua interpreter")
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        root = Path(tmp).resolve()
        helper = build_fixture(root)
        desk = root / "desk"
        with running(helper, desk, True) as (proc, _):
            proc.terminate()
            proc.wait(timeout=5)
        source = root / "src/kindle/reader"
        shutil.copytree("kindle/reader", source)
        main = source / "main.go"
        code = main.read_text()
        for old, new in (
            (
                'runtime.GOOS != "linux" || runtime.GOARCH != "arm"',
                'runtime.GOOS == ""',
            ),
            ('"/usr/bin/lua"', '"' + lua + '"'),
            ('"/usr/bin/mesquite"', '"' + str(root / "mesquite") + '"'),
            ('"/tmp/pixel-desk.lock"', '"' + str(root / "lock") + '"'),
        ):
            assert code.count(old) == 1
            code = code.replace(old, new)
        main.write_text(code)
        binary = root / "reader"
        subprocess.run(["go", "build", "-o", binary, "main.go"], cwd=source, check=True)
        env = {"PATH": str(root), "LUA_PATH": str(root / "?.lua")}
        (root / "flag").write_text("0\n")
        # Stand in for the system app runner and its lifecycle properties.
        runner = root / "mesquite"
        runner.write_text(
            "#!/bin/sh\n"
            '[ "$1" = -l ] && [ "$2" = org.pixelcompanion.desk ] || exit 1\n'
            '[ "$DISPLAY" = :0 ] || exit 1\n'
            f'[ "$3 $4" = "-c file://{root}/app/" ] || exit 1\n'
            "echo open >>windows\n"
            "trap 'echo closed >>windows; exit 0' TERM\n"
            "while :; do /bin/sleep 0.1; done\n"
        )
        runner.chmod(0o700)
        setter = root / "lipc-set-prop"
        setter.write_text(
            setter.read_text().replace(
                "set -eu\n",
                "set -eu\n"
                'if [ "$1" = org.pixelcompanion.desk ]; then\n'
                '  [ "$2 $3" = "load 1:app://org.pixelcompanion.desk" ] || exit 1\n'
                "  [ -f late ] && exit 0\n"
                "  : >late\n"
                "  exit 1\n"
                "fi\n",
                1,
            )
        )
        fifo = root / "native"
        os.mkfifo(fifo, 0o600)
        (root / "liblipclua.lua").write_text("""
return {init=function(sender)
  assert(sender=='org.pixelcompanion.launcher')
  return {
    close=function() end,
    set_string_property=function(_,service,property,value)
      assert(service=='org.pixelcompanion.desk' and property=='go')
      assert(value:match('^2:app://org%.pixelcompanion%.desk%?launch=%x+$'))
      local out=assert(io.open('native','w'))
      out:write(value..'\\n')
      out:close()
      return true
    end
  }
end}
""")
        shells = sorted(
            (Path.home() / "Library/Caches/ms-playwright").glob(
                "chromium_headless_shell-*/*/chrome-headless-shell"
            )
        )
        browser = pw.chromium.launch(
            executable_path=str(shells[-1]) if shells else None
        )
        for mode in ("active", "recovery"):
            if mode == "recovery":
                (desk / "display.pending").write_text("preserve")
            pipe = os.open(fifo, os.O_RDWR | os.O_NONBLOCK)
            proc = subprocess.Popen(
                [binary],
                cwd=root,
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            page = browser.new_page(has_touch=True)
            try:
                assert select.select([pipe], [], [], 10)[0]
                sent = os.read(pipe, 128).decode().strip()
                # The app runner loads the real first page and hands it the
                # address without its sequence number. That page opens the desk.
                page.add_init_script("window.kindle = {appmgr: {}}")
                page.goto((source / "app/index.html").as_uri())
                expect(page.locator("p")).to_have_text("Opening your desk…")
                page.evaluate("s => kindle.appmgr.ongo(s)", sent.removeprefix("2:"))
                page.wait_for_url("http://127.0.0.1:8788/")
                duplicate = subprocess.run(
                    [binary],
                    cwd=root,
                    env=env,
                    capture_output=True,
                    timeout=3,
                    check=False,
                )
                assert (
                    duplicate.returncode != 0
                    and b"another display session" in duplicate.stderr
                )
                if mode == "active":
                    expect(page.locator("#connect")).to_have_text("Saved here")
                    from test_watchdog import wait_for

                    wait_for(root / "actions", ["enter", "1"])
                    page.tap("#display")
                else:
                    expect(page.locator("#recovery h1")).to_have_text(
                        "Check sleep settings"
                    )
                    page.tap("#recoveryExit")
                assert proc.wait(timeout=8) == 0
                assert proc.stdout.read() == b"" and proc.stderr.read() == b""
                assert (root / "actions").read_text().splitlines() == [
                    "enter",
                    "1",
                    "0",
                    "leave",
                ]
            finally:
                os.close(pipe)
                if proc.poll() is None:
                    proc.terminate()
                    proc.wait(timeout=10)
                proc.stdout.close()
                proc.stderr.close()
                page.close()
        assert (root / "windows").read_text().split() == ["open", "closed"] * 2
        browser.close()
        assert (desk / "display.pending").read_text() == "preserve"
        # The window takes the address and never shows the page.
        (desk / "display.pending").unlink()
        bridge = (root / "liblipclua.lua").read_text()
        (root / "liblipclua.lua").write_text(
            bridge.replace(
                "local out=assert(io.open('native','w'))",
                "if true then return true end\n      local out",
            )
        )
        silent = subprocess.run(
            [binary], cwd=root, env=env, capture_output=True, timeout=60, check=False
        )
        assert (
            silent.returncode != 0 and b"The desk page could not load." in silent.stderr
        ), silent
        assert (root / "windows").read_text().split() == ["open", "closed"] * 3
        (root / "actions").write_text("enter\n1\n0\nleave\n")
        (root / "liblipclua.lua").write_text("error('bridge unavailable')")
        failed = subprocess.run(
            [binary], cwd=root, env=env, capture_output=True, timeout=8, check=False
        )
        assert (
            failed.returncode != 0 and not failed.stdout and b"/#" not in failed.stderr
        )
        assert (root / "windows").read_text().split() == ["open", "closed"] * 4
        assert (root / "actions").read_text().splitlines() == [
            "enter",
            "1",
            "0",
            "leave",
        ]


if __name__ == "__main__":
    test_reader_launch()
    print(
        "Reader launcher, duplicate lock, private Lua handoff, recovery, Exit and failed bridge passed"
    )
