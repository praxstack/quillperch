"""Create a local, ad-hoc signed pilot. No installer or network access."""

import argparse
import os
import platform
import plistlib
import re
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
MIN_OS = "13.0"
CALENDAR_USE = (
    "Show the calendars you tick on this desk and your paired Kindle. Their event "
    "titles and times are copied to the Kindle. If you share busy times with another "
    "Mac, it receives times only. Notes and guests are never copied."
)


def check_binary(path):
    version = subprocess.check_output(["otool", "-l", path], text=True)
    arch = subprocess.check_output(["lipo", "-archs", path], text=True).strip()
    if (
        re.findall(r"^\s*minos (\S+)", version, re.MULTILINE) != [MIN_OS]
        or arch != platform.machine()
    ):
        raise ValueError(f"Unexpected architecture or deployment target in {path.name}")
    print(f"{path.name}: {arch}, deployment target {MIN_OS}", flush=True)


def run(*args):
    subprocess.run(args, check=True)


def build(destination, dmg):
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    test_quit = destination / "test-quit"
    run("swiftc", HERE / "Quit.swift", HERE / "TestQuit.swift", "-o", test_quit)
    run(test_quit)
    test_login = destination / "test-login"
    run("swiftc", HERE / "Login.swift", HERE / "TestLogin.swift", "-o", test_login)
    run(test_login)
    test_agenda = destination / "test-agenda"
    run("swiftc", HERE / "Agenda.swift", HERE / "TestAgenda.swift", "-o", test_agenda)
    run(test_agenda)
    test_calendars = destination / "test-calendars"
    run(
        "swiftc",
        HERE / "Agenda.swift",
        HERE / "Calendars.swift",
        HERE / "Reminders.swift",
        HERE / "TestCalendars.swift",
        "-o",
        test_calendars,
    )
    run(test_calendars, destination / "test-choices")
    test_pair = destination / "test-pair"
    run(
        "swiftc",
        HERE / "Agenda.swift",
        HERE / "PairKindle.swift",
        HERE / "TestPairKindle.swift",
        "-o",
        test_pair,
    )
    run(test_pair)
    volume = destination / "volume"
    app = volume / "Quillperch.app"
    contents = app / "Contents"
    executables = contents / "MacOS"
    executables.mkdir(parents=True)
    info = {
        "CFBundleName": "Quillperch",
        "CFBundleDisplayName": "Quillperch",
        "CFBundleExecutable": "PixelCompanion",
        # The identifier and data folder keep their first names, so updates
        # keep calendar permission, login settings and the saved desk.
        "CFBundleIdentifier": "org.pixelcompanion.offline-pilot",
        "CFBundleVersion": "36",
        "CFBundleIconFile": "Quillperch.icns",
        "CFBundleShortVersionString": "0.28.2",
        "CFBundlePackageType": "APPL",
        "NSHighResolutionCapable": True,
        "LSMinimumSystemVersion": MIN_OS,
        # macOS 14 reads the first text, macOS 13 the second.
        "NSCalendarsFullAccessUsageDescription": CALENDAR_USE,
        "NSCalendarsUsageDescription": CALENDAR_USE,
        "NSRemindersFullAccessUsageDescription": "Choose reminders as priorities and complete the ones you tick.",
        "NSRemindersUsageDescription": "Choose reminders as priorities and complete the ones you tick.",
        "NSBonjourServices": ["_pixeldesk._tcp"],
        "NSLocalNetworkUsageDescription": "Share your desk with your paired Kindle or Mac on this network.",
        "NSAppTransportSecurity": {"NSAllowsLocalNetworking": True},
    }
    (contents / "Info.plist").write_bytes(plistlib.dumps(info))
    icons = destination / "Quillperch.iconset"
    icons.mkdir()
    resources = contents / "Resources"
    resources.mkdir()
    for points in (16, 32, 128, 256, 512):
        for scale in (1, 2):
            side = points * scale
            # Small sizes use a closer drawing so the bird stays readable.
            art = HERE.parent / f"art/icon{'-small' if side <= 32 else ''}.png"
            name = f"icon_{points}x{points}{'@2x' if scale == 2 else ''}.png"
            run("sips", "-z", str(side), str(side), art, "--out", icons / name)
    run("iconutil", "-c", "icns", icons, "-o", resources / "Quillperch.icns")
    pixel = executables / "pixel"
    run(sys.executable, HERE.parent / "kindle/pixel/build.py", pixel)
    helper = executables / "desk-server"
    subprocess.run(
        [sys.executable, HERE.parent / "kindle/offline/build.py", helper, "--desktop"],
        check=True,
        env=dict(
            os.environ,
            MACOSX_DEPLOYMENT_TARGET=MIN_OS,
            CGO_CFLAGS=f"-O2 -mmacosx-version-min={MIN_OS}",
            CGO_LDFLAGS=f"-mmacosx-version-min={MIN_OS}",
        ),
    )
    run(
        "swiftc",
        "-O",
        "-emit-executable",
        "-target",
        f"{platform.machine()}-apple-macosx{MIN_OS}",
        HERE / "Pilot.swift",
        HERE / "Reminders.swift",
        HERE / "Quit.swift",
        HERE / "Login.swift",
        HERE / "Recovery.swift",
        HERE / "Connections.swift",
        HERE / "Sources.swift",
        HERE / "Agenda.swift",
        HERE / "Calendars.swift",
        HERE / "PairKindle.swift",
        HERE / "Layout.swift",
        "-o",
        executables / "PixelCompanion",
    )
    check_binary(helper)
    check_binary(executables / "PixelCompanion")
    run("codesign", "--force", "--sign", "-", pixel)
    run("codesign", "--force", "--sign", "-", helper)
    run("codesign", "--force", "--sign", "-", app)
    run("codesign", "--verify", "--deep", "--strict", app)
    run(executables / "PixelCompanion", "--smoke-test")
    run(executables / "PixelCompanion", "--smoke-recovery")
    if dmg:
        goroot = Path(
            subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
        )
        (volume / "CLDR-LICENSE.txt").write_bytes(
            (HERE.parent / "third_party/CLDR-LICENSE").read_bytes()
        )
        (volume / "Go-LICENSE.txt").write_bytes((goroot / "LICENSE").read_bytes())
        (volume / "LICENSE.txt").write_bytes((HERE.parent / "LICENSE").read_bytes())
        (volume / "README.txt").write_bytes((HERE / "README.md").read_bytes())
        (volume / "Applications").symlink_to("/Applications", target_is_directory=True)
        image = destination / "Quillperch.dmg"
        run(
            "hdiutil",
            "create",
            "-volname",
            "Quillperch",
            "-srcfolder",
            volume,
            "-format",
            "UDZO",
            image,
        )
        run("hdiutil", "verify", image)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("destination", type=Path)
    parser.add_argument("--dmg", action="store_true")
    args = parser.parse_args()
    build(args.destination, args.dmg)
