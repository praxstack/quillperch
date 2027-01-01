"""Run the synthetic Mac release suite without opening a real desk."""

import argparse
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
from pathlib import Path

from build import ROOT, git
from candidate import manifest

BROWSER = [
    "display",
    "everyday",
    "pixel",
    "faces",
    "views",
    "screens",
    "clocks",
    "pull",
    "ink",
    "recovery",
    "probe",
    "commands",
    "rollover",
    "transfer",
    "offline",
    "desk_recovery",
    "reader_launch",
    "watchdog",
    "link",
    "desktop",
    "reader_pairing",
    "kindle_cli",
    "sync",
    "pair_code",
    "peer",
    "timer",
    "control",
    "parity",
    "calendar_page",
    "notes",
    "connectors",
    "archive",
    "headless",
]


def check_port(port):
    # Match the helper listener. Closed test connections may stay in TIME_WAIT.
    try:
        with socket.create_server(("127.0.0.1", port), backlog=1):
            pass
    except OSError as exc:
        raise SystemExit(
            f"Port {port} unavailable. Quit the offline pilot and retry."
        ) from exc


def main(work, package):
    if package:
        if package.exists():
            raise SystemExit("Choose a new package directory.")
        if git("status", "--porcelain", "--untracked-files=no"):
            raise SystemExit("Commit reviewed changes before package verification.")
        revision = git("rev-parse", "HEAD").decode().strip()
    check_port(8788)
    suite = work / "source"
    home = work / "home"
    home.mkdir(mode=0o700)
    files = manifest((ROOT / "distribution/source.txt").read_text())
    for name in files:
        src = ROOT / name
        if src.is_symlink() or not src.is_file() or src.resolve() != src:
            raise ValueError(f"Expected regular source file: {name}")
        dst = suite / name
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src, dst)
        dst.chmod(src.stat().st_mode & 0o777)
    # Resolve tool shims and the already downloaded module before isolating HOME.
    go = json.loads(
        subprocess.check_output(
            ["go", "env", "-json", "GOROOT", "GOMODCACHE", "GOCACHE"],
            cwd=ROOT / "kindle",
            env=dict(os.environ, GOWORK="off", GOTOOLCHAIN="local"),
        )
    )
    node = subprocess.check_output(
        ["node", "-p", "process.execPath"], text=True
    ).strip()
    env = {
        "PATH": os.pathsep.join(
            [
                str(Path(go["GOROOT"]) / "bin"),
                str(Path(node).parent),
                os.environ["PATH"],
            ]
        ),
        "HOME": str(home),
        "TMPDIR": str(work),
        "LANG": "en_US.UTF-8",
        "GOCACHE": go["GOCACHE"],
        "GOMODCACHE": go["GOMODCACHE"],
        "GOPROXY": "off",
        "GOENV": "off",
        "GOWORK": "off",
        "GOTOOLCHAIN": "local",
        "PYTHONDONTWRITEBYTECODE": "1",
        "PLAYWRIGHT_BROWSERS_PATH": str(
            Path(
                os.environ.get(
                    "PLAYWRIGHT_BROWSERS_PATH",
                    Path.home() / "Library/Caches/ms-playwright",
                )
            ).resolve()
        ),
    }

    def run(*args, cwd=suite):
        print("+", *args, flush=True)
        subprocess.run(args, cwd=cwd, env=env, check=True)

    run("gitleaks", "dir", ".", "--no-banner", "--redact")
    run("ruff", "check", ".")
    run("ruff", "format", "--check", ".")
    for name in files:
        if name.endswith(".js"):
            run("node", "--check", name)
        if name.endswith((".sh", ".command")):
            run("sh", "-n", name)
    # Every script test. Three files with 91 tests, the power and brightness
    # ones among them, were never run here.
    scripts = sorted(
        name for name in files if name.startswith("test_") and name.endswith(".js")
    )
    run("node", "--test", *scripts)
    run("swiftc", "-typecheck", "agenda.swift")
    for args in [
        ("mod", "verify"),
        ("vet", "./..."),
        ("test", "-count=1", "-race", "-timeout=40m", "./..."),
    ]:
        run("go", *args, cwd=suite / "kindle")
    run(sys.executable, "-m", "unittest", "discover")
    run(sys.executable, "distribution/test_candidate.py")
    run(sys.executable, "distribution/test_usb.py")
    run("node", "--test", "test_page_races.js")
    for name in BROWSER:
        run(sys.executable, f"test_{name}.py")
    if package:
        # This builder independently refuses dirty tracked files and uses Git blobs.
        if git("rev-parse", "HEAD").decode().strip() != revision:
            raise SystemExit(
                "Checkout changed during verification. Retry on a clean commit."
            )
        run(sys.executable, "distribution/candidate.py", str(package), cwd=ROOT)
        build = json.loads((package / "review/build.json").read_text())
        if build["sourceCommit"] != revision:
            raise SystemExit("Candidate revision differs from the checked commit.")
        run("shasum", "-a", "256", "-c", "SHA256SUMS", cwd=package / "review")
    else:
        run(sys.executable, "mac/build.py", str(work / "mac"), "--dmg")
        run(sys.executable, "kindle/reader/build.py", str(work / "reader"))
        run("shasum", "-a", "256", "-c", "SHA256SUMS", cwd=work / "reader")
    print(
        "Synthetic checks passed. Physical reader and release approval remain separate."
    )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--package", type=Path, help="new output directory for a clean Git checkout"
    )
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as temp:
        main(Path(temp).resolve(), args.package.resolve() if args.package else None)
