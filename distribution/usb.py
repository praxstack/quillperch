"""Build one offline USB zip from this checkout, without installing it."""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

from build import ROOT
from candidate import package, reader_contents, usb_name


def stage(reader):
    env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local")
    # Keep the release builder offline. A standalone build on a clean machine
    # can fill a disposable cache using the project's existing checksums.
    probe = subprocess.run(
        ["go", "list", "-mod=readonly", "-deps", "."],
        cwd=ROOT / "kindle",
        env=dict(env, GOPROXY="off"),
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    if probe.returncode and env.get("GOPROXY") != "off":
        with tempfile.TemporaryDirectory() as tmp:
            for name in ("go.mod", "go.sum"):
                shutil.copyfile(ROOT / "kindle" / name, Path(tmp) / name)
            env["GOMODCACHE"] = str(reader.parent / "modules")
            subprocess.run(
                ["go", "mod", "download", "-modcacherw"], cwd=tmp, env=env, check=True
            )
            if (Path(tmp) / "go.sum").read_bytes() != (
                ROOT / "kindle/go.sum"
            ).read_bytes():
                raise ValueError("Unreviewed Go checksums")
    subprocess.run(
        [sys.executable, "-I", ROOT / "kindle/reader/build.py", reader],
        check=True,
        env=env,
    )
    return reader_contents(reader)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "output", nargs="?", type=Path, default=Path("Pixel-Reader.zip")
    )
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        package(args.output, stage(Path(tmp) / "reader"), "Pixel-Reader", usb_name)
