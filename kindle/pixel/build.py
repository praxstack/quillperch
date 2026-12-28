"""Build the pixel command line tool for this Mac. Uses the same XGB cache as the reader."""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

from library import export

HERE = Path(__file__).resolve().parent
TARGETS = ("linux/amd64", "linux/arm64", "windows/amd64")


def check(raw):
    """Reject a library the tool would refuse, before it is built in."""
    library = json.loads(raw)
    if set(library) != {"quotes", "wallpapers"}:
        raise ValueError("The library needs exactly quotes and wallpapers")
    seen = set()
    for key, pattern, needed, allowed in (
        (
            "quotes",
            r"[a-z]{2,12}-[0-9]{1,3}",
            {"id", "text"},
            {"id", "text", "by", "set"},
        ),
        ("wallpapers", r"builtin:[a-z][a-z0-9-]{0,31}", {"id", "name"}, {"id", "name"}),
    ):
        for row in library[key]:
            if (
                not needed <= set(row) <= allowed
                or not all(isinstance(v, str) for v in row.values())
                or not all(row[k] for k in needed)
                or not re.fullmatch(pattern, row["id"])
                or row["id"] in seen
            ):
                raise ValueError(f"Bad {key} row: {row}")
            seen.add(row["id"])
    return raw


def build(output, library=None, target=None):
    with tempfile.TemporaryDirectory() as temp:
        module = Path(temp)
        shutil.copytree(HERE.parent / "internal/panel", module / "internal/panel")
        shutil.copytree(
            HERE,
            module / "pixel",
            ignore=shutil.ignore_patterns("*_test.go", "*.py", "__pycache__"),
        )
        shutil.copytree(
            HERE.parent / "internal/managed",
            module / "internal/managed",
            ignore=shutil.ignore_patterns("*_test.go"),
        )
        (module / "go.mod").write_text(
            "module kindle-desk/panel\n\ngo 1.23\n", "utf-8", newline="\n"
        )
        shutil.copyfile(
            HERE.parent.parent / "mac/pair_reader.py", module / "pixel/pair_reader.txt"
        )
        sys.path.insert(0, str(HERE.parent.parent / "distribution"))
        from usb import stage

        reader = module / "reader"
        entries = stage(reader)
        with tarfile.open(
            module / "pixel/reader.tar", "w", format=tarfile.USTAR_FORMAT
        ) as archive:
            for name in sorted([*entries, "SHA256SUMS"]):
                info = archive.gettarinfo(str(reader / name), name)
                info.uid = info.gid = info.mtime = 0
                info.uname = info.gname = ""
                # Windows keeps no such mode, and the Kindle needs it to start them.
                info.mode = entries[name][0] & 0o777 if name in entries else 0o644
                with (reader / name).open("rb") as source_file:
                    archive.addfile(info, source_file)
        source = library.read_bytes() if library else export()
        (module / "pixel/library.json").write_bytes(check(source))
        env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off", GOWORK="off")
        if target:
            env["GOOS"], env["GOARCH"] = target.split("/")
        subprocess.run(
            ["go", "build", "-trimpath", "-ldflags=-s -w", "-o", "tool", "./pixel"],
            cwd=module,
            env=env,
            check=True,
        )
        with output.open("xb") as dest:
            dest.write((module / "tool").read_bytes())
        output.chmod(0o755)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    parser.add_argument(
        "--library", type=Path, help="use this list instead of the one in the page"
    )
    parser.add_argument("--target", choices=TARGETS, help="build for another computer")
    args = parser.parse_args()
    build(args.output, args.library, args.target)
