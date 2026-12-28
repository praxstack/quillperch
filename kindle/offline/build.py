"""Build a standalone pilot from an explicit, local set of source files."""

import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
TARGETS = ("linux/amd64", "linux/arm64", "windows/amd64")


def build(output, arm, desktop=False, target=None):
    with tempfile.TemporaryDirectory() as temp:
        module = Path(temp)
        shutil.copytree(HERE.parent / "internal/panel", module / "internal/panel")
        web = module / "offline/web"
        web.mkdir(parents=True)
        (module / "go.mod").write_text(
            "module kindle-desk/panel\n\ngo 1.23\n", "utf-8", newline="\n"
        )
        (module / "internal/store").mkdir(parents=True)
        for name in ("store.go", "lock_unix.go", "lock_windows.go"):
            shutil.copyfile(
                HERE.parent / "internal/store" / name, module / "internal/store" / name
            )
        shutil.copytree(
            HERE.parent / "internal/managed",
            module / "internal/managed",
            ignore=shutil.ignore_patterns("*_test.go"),
        )
        for name in (
            "main.go",
            "managed.go",
            "usb.go",
            "zone.go",
            "link_cli.go",
            "light.go",
            "finger.go",
            "delivery.go",
            "backup_receipt.go",
            "bonjour.go",
            "bonjour_darwin.go",
            "bonjour_stub.go",
            "peer.go",
            "spake2.go",
            "pair_code.go",
            "pair_mac.go",
            "pair_reader.go",
            "receiver.go",
            "linked_feeds.go",
            "native_feeds.go",
            "commands.go",
            "draft.go",
            "captures.go",
            "now.go",
            "edits.go",
            "note_state.go",
            "note_files.go",
            "note_replace_darwin.go",
            "note_replace_other.go",
            "daily.go",
            "notes.go",
            "own_notes.go",
            "weekly.go",
            "highlights.go",
            "pins.go",
            "dataless_darwin.go",
            "dataless_other.go",
            "follow.go",
            "validate.go",
            "transfer.go",
            "lease.go",
            "uptime_linux.go",
            "uptime_darwin.go",
            "uptime_stub.go",
            "watch.go",
            "recovery.go",
            "looks.go",
            "apply.go",
            "archive.go",
            "adopt.go",
            "assets.go",
            "merge.go",
            "sync.go",
            "screen.go",
            "sync_link.go",
            "sync_archive.go",
            "sync_find.go",
            "sync_kept.go",
            "control.go",
            "control_peer_darwin.go",
            "control_peer_linux.go",
            "headless.go",
            "system_unix.go",
            "system_windows.go",
            "control_page.go",
            "connect.go",
            "connect_key_darwin.go",
            "connect_key_other.go",
            "connect_local.go",
            "connect_tasks.go",
            "connect_ics.go",
            "connect_repeats.go",
            "agenda.go",
        ):
            shutil.copyfile(HERE / name, module / "offline" / name)
        for name in (
            "screens.js",
            "desk.css",
            "desk.js",
            "pets.js",
            "views.css",
            "quotes.js",
            "faces.js",
            "wallpapers.js",
            "views.js",
            "now.js",
            "sync.js",
            "display.js",
        ):
            shutil.copyfile(ROOT / name, web / name)
        with (web / "views.css").open("ab") as css:
            css.write((ROOT / "screens.css").read_bytes())
        if desktop:
            if arm:
                raise ValueError("Desktop layout requires a Mac build")
            with (web / "desk.js").open("ab") as script:
                script.write(b"\n" + (ROOT / "mac/desktop.js").read_bytes())
        (web / "offline.js").write_bytes(
            (HERE / "web/compat.js").read_bytes()
            + b"\n"
            + (HERE / "web/solar.js").read_bytes()
            + b"\n"
            + (HERE / "web/delivery.js").read_bytes()
            + b"\n"
            + (HERE / "web/agenda.js").read_bytes()
            + b"\n"
            + (HERE / "web/pair.js").read_bytes()
            + b"\n"
            + (HERE / "web/peer.js").read_bytes()
            + b"\n"
            + (HERE / "web/connectors.js").read_bytes()
            + b"\n"
            + (HERE / "web/notes.js").read_bytes()
            + b"\n"
            + (HERE / "web/commands.js").read_bytes()
            + b"\n"
            + (HERE / "web/guard.js").read_bytes()
            + b"\n"
            + (HERE / "web/power.js").read_bytes()
            + b"\n"
            + (HERE / "web/pull.js").read_bytes()
            + b"\n"
            + (HERE / "web/offline.js").read_bytes()
        )
        with (web / "desk.css").open("ab") as css:
            css.write((HERE / "web/connectors.css").read_bytes())
            css.write((HERE / "web/guard.css").read_bytes())
            css.write((HERE / "web/recovery.css").read_bytes())
            css.write((HERE / "web/compat.css").read_bytes())
        # The Kindle app runner predates trailing commas in function calls.
        for script in web.glob("*.js"):
            text = script.read_text("utf-8")
            script.write_text(re.sub(r",(\s*\))", r"\1", text), "utf-8", newline="\n")
        html = (ROOT / "index.html").read_text("utf-8")
        if desktop:
            # Both layouts ship in one page. desktop.js turns one sheet on.
            wide = "".join(
                path.read_text("utf-8")
                for path in (
                    ROOT / "mac/desktop.css",
                    HERE / "web/guard.css",
                    HERE / "web/connectors.css",
                    HERE / "web/recovery.css",
                )
            )
            if "</style" in wide:
                raise ValueError("Wide layout styles cannot close their own tag")
            html = html.replace("<body ", "<body data-native-mac ", 1).replace(
                "</head>",
                f'<style id="wideSheet" media="not all">{wide}</style></head>',
                1,
            )
        done = """        <button class="right selected" onclick="page('home')">Done</button>"""
        changes = {
            '<section id="watches">': (
                '<section id="connectorPanel"></section><section id="watches">'
                '<button id="openConnectors">Connectors</button>'
            ),
            'id="minutes">My week</button>': (
                'id="minutes">My week</button><button id="capture">Capture</button>'
            ),
            '      <section id="plan">': (
                (HERE / "web/notes.html").read_text("utf-8")
                + '      <section id="plan">'
            ),
            done: (HERE / "web/solar.html").read_text("utf-8") + done,
            '    <script src="/recover.js"></script>\n': "",
            '<script src="/desk.js"></script>': '<script src="/offline.js"></script>',
            '<div id="frame">': '<div id="frame" hidden>',
            "Changes are saved in this browser.": "Changes are saved on this device.",
        }
        for old, new in changes.items():
            if html.count(old) != 1:
                raise ValueError(old)
            html = html.replace(old, new)
        (web / "index.html").write_text(html, "utf-8", newline="\n")
        env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off", GOWORK="off")
        if sys.platform == "darwin" and not arm:
            env.update(CGO_ENABLED="1")
        if arm:
            env.update(GOOS="linux", GOARCH="arm", GOARM="7,softfloat")
        elif target:
            goos, goarch = target.split("/")
            env.update(GOOS=goos, GOARCH=goarch, CGO_ENABLED="0")
        subprocess.run(
            ["go", "build", "-trimpath", "-ldflags=-s -w", "-o", "pilot", "./offline"],
            cwd=module,
            env=env,
            check=True,
        )
        with output.open("xb") as dest:
            dest.write((module / "pilot").read_bytes())
        output.chmod(0o700)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    parser.add_argument("--arm", action="store_true")
    parser.add_argument("--desktop", action="store_true")
    parser.add_argument("--target", choices=TARGETS, help="build for another computer")
    args = parser.parse_args()
    if args.target and (args.arm or args.desktop):
        parser.error("--target builds the plain helper")
    build(args.output, args.arm, args.desktop, args.target)
