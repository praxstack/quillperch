"""Build a reproducible hosted source preview from reviewed Git blobs only."""

import hashlib
import subprocess
import sys
from pathlib import Path
from zipfile import ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parent.parent
FILES = """
LICENSE
SECURITY.md
CONTRIBUTING.md
third_party/XGB-LICENSE
distribution/README.md
docs/KINDLES.md
agenda.py
agenda.swift
build_calendar.sh
Enable Calendar.command
Launch Kindle.command
Pair Kindle.command
desk.css
screens.css
screens.js
desk.js
desk.py
display.js
faces.js
quotes.js
views.css
views.js
now.js
wallpapers.js
home_desk.py
index.html
kitestring.py
pairing.py
pets.js
recover.html
recover.js
sync.js
kindle/PixelCompanion.sh
kindle/README.md
kindle/main.go
kindle/keys.go
kindle/geometry.go
kindle/internal/panel/panel.go
kindle/go.mod
kindle/go.sum
test_agenda.py
test_display.py
test_faces.py
test_home.py
test_kitestring.py
test_launcher.py
test_pairing.py
test_pixel.py
test_recovery.py
test_server.py
test_views.py
verify.py
""".strip().splitlines()


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def blobs(revision, files, hosted=False):
    entries = {}
    for path in files:
        line = git("ls-tree", revision, "--", path)
        mode, kind, digest = line.split(b"\t", 1)[0].split()
        if kind != b"blob" or mode not in (b"100644", b"100755"):
            raise ValueError(path)
        name = path.removeprefix("distribution/") if hosted else path
        if name in entries:
            raise ValueError(name)
        entries[name] = (int(mode, 8), git("cat-file", "blob", digest))
    return entries


def archive_files(target, entries, prefix="Quillperch", place=lambda name: name):
    # The checksums name the files where they are used. place() may put one
    # elsewhere in the zip.
    entries = entries.copy()
    manifest = "".join(
        f"{hashlib.sha256(data).hexdigest()}  {name}\n"
        for name, (_, data) in sorted(entries.items())
    )
    entries["SHA256SUMS"] = (0o100644, manifest.encode())
    with ZipFile(target, "x") as archive:
        for name, (mode, data) in sorted(entries.items()):
            info = ZipInfo(prefix + "/" + place(name))
            info.create_system = 3
            info.external_attr = mode << 16
            archive.writestr(info, data)
    print(hashlib.sha256(target.read_bytes()).hexdigest(), target.name)


def build(target):
    revision = git("rev-parse", "HEAD").decode().strip()
    archive_files(target, blobs(revision, FILES, hosted=True))


if __name__ == "__main__":
    build(Path(sys.argv[1]))
