"""Stage the USB reader without installing or initializing it."""

import base64
import hashlib
import os
import shutil
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent


def build(destination):
    destination = destination.resolve()
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    app = destination / "pixel-offline"
    app.mkdir(mode=0o700)
    env = dict(
        os.environ,
        GOOS="linux",
        GOARCH="arm",
        GOARM="7,softfloat",
        CGO_ENABLED="0",
        GOWORK="off",
        GOPROXY="off",
    )
    for name, source in (("reader", "./reader"), ("panel", ".")):
        subprocess.run(
            [
                "go",
                "build",
                "-mod=readonly",
                "-trimpath",
                "-buildvcs=false",
                "-ldflags=-s -w",
                "-o",
                app / name,
                source,
            ],
            cwd=HERE.parent,
            env=env,
            check=True,
        )
    subprocess.run(
        [sys.executable, HERE.parent / "offline/build.py", "--arm", app / "pilot"],
        check=True,
    )
    for name in ("reader", "panel", "pilot"):
        binary = app / name
        with binary.open("rb") as stream:
            header = stream.read(20)
        if header[:6] != b"\x7fELF\x01\x01" or header[18:20] != b"\x28\x00":
            raise ValueError("expected ARM ELF")
        binary.chmod(0o700)
    # The app runner drops root before reading these two files.
    (app / "app").mkdir()
    for name in ("config.xml", "index.html"):
        shutil.copyfile(HERE / "app" / name, app / "app" / name)
    (destination / "documents").mkdir()
    go = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
    for path, name in (
        (HERE / "OfflineDesk.sh", "documents/OfflineDesk.sh"),
        (HERE / "START-HERE.txt", "START-HERE.txt"),
        (ROOT / "LICENSE", "pixel-offline/LICENSE"),
        (ROOT / "third_party/CLDR-LICENSE", "pixel-offline/CLDR-LICENSE"),
        (ROOT / "third_party/XGB-LICENSE", "pixel-offline/XGB-LICENSE"),
        (go / "LICENSE", "pixel-offline/Go-LICENSE"),
    ):
        shutil.copyfile(path, destination / name)
    tile = destination / "documents/OfflineDesk.sh"
    author = "# Author: Quillperch\n"
    text = tile.read_text("utf-8")
    if text.count(author) != 1:
        raise ValueError("The tile needs one author line")
    # The Kindle library reads the cover from this comment.
    icon = base64.b64encode((ROOT / "art/tile.png").read_bytes()).decode()
    tile.write_text(
        text.replace(author, f"{author}# Icon: data:image/png;base64,{icon}\n"),
        "utf-8",
        newline="\n",
    )
    tile.chmod(0o700)
    names = sorted(
        p.relative_to(destination).as_posix()
        for p in destination.rglob("*")
        if p.is_file()
    )
    with (destination / "SHA256SUMS").open("x", newline="\n") as output:
        for name in names:
            digest = hashlib.sha256((destination / name).read_bytes()).hexdigest()
            output.write(f"{digest}  {name}\n")


if __name__ == "__main__":
    build(Path(sys.argv[1]))
