"""Prepare a private review folder from a clean commit. Never publish or install."""

import argparse
import hashlib
import json
import os
import platform
import plistlib
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from zipfile import ZipFile

from build import FILES, archive_files, blobs, git

READER = {
    "START-HERE.txt",
    "documents/OfflineDesk.sh",
    "pixel-offline/LICENSE",
    "pixel-offline/Go-LICENSE",
    "pixel-offline/XGB-LICENSE",
    "pixel-offline/app/config.xml",
    "pixel-offline/app/index.html",
    "pixel-offline/CLDR-LICENSE",
    "pixel-offline/pilot",
    "pixel-offline/panel",
    "pixel-offline/reader",
}

# Scan bytes too. Go embeds the page and may otherwise record build paths.
PRIVATE = re.compile(
    rb"/(?:Users|home|Volumes|private/var/folders)/|[a-z]:\\Users\\|"
    rb"[a-z0-9._%+-]{1,64}@[a-z0-9.-]+\.[a-z]{2,}|\b(?!mac's)[a-z0-9]{1,40}'s (?:mac|kindle)|"
    rb"(?<!func)(?<![\d.])(?!(?:127\.0\.0\.1|224\.0\.0\.251)(?!\d))(?:\d{1,3}\.){3}\d{1,3}(?![\d.])|"
    rb"\b[0-9a-f]{2,4}:[0-9a-f]{1,4}::[0-9a-f]+|\b[a-z0-9-]{1,63}\.local:\d+|"
    rb"(?:owner|full[_ ]?name|username)\s*[:=]\s*[\"']?[a-z]+ [a-z]+|"
    rb"-----BEGIN (?:[A-Z0-9 ]*PRIVATE KEY|CERTIFICATE)-----\s+[a-z0-9+/]{4}|"
    rb"-----BEGIN (?:[A-Z0-9 ]*PRIVATE KEY)-----|ssh-(?:rsa|ed25519) AAA|"
    rb"(?:token|password|api[_-]?key|secret)\s*[:=]\s*['\"]?[a-z0-9_./+-]{16,}",
    re.IGNORECASE,
)


def check_private(data):
    identities = [
        os.environ.get(key, "").strip().lower()
        for key in ("USER", "LOGNAME", "GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME")
    ]
    lower = data.lower()
    if PRIVATE.search(data) or any(
        len(name) >= 4
        and name not in {"root", "user", "runner", "admin", "build"}
        and name.encode() in lower
        for name in identities
    ):
        raise ValueError("Possible personal information in the reader package")


def usb_name(name):
    """Where a Kindle file sits in the USB zip.

    No folder may share its name with one on the Kindle. Finder offers only
    Stop or Replace for those, and replacing documents deletes every book.
    """
    return f"Copy into {name}" if "/" in name else name


def builder_names():
    """Names and addresses of the person building, for a search of the source."""
    import pwd  # only on the Mac that publishes. Windows has no such module

    home = pwd.getpwuid(os.getuid()).pw_dir
    names = [pwd.getpwuid(os.getuid()).pw_name, Path(home).name]
    names += [
        os.environ.get(key, "")
        for key in ("USER", "LOGNAME", "GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME",
                    "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL")
    ]  # fmt: skip
    for command in (
        ["git", "config", "user.name"],
        ["git", "config", "user.email"],
        ["scutil", "--get", "ComputerName"],
        ["scutil", "--get", "LocalHostName"],
    ):
        try:
            names.append(
                subprocess.run(
                    command, env=dict(os.environ, HOME=home), text=True, timeout=10,
                    stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False,
                ).stdout
            )  # fmt: skip
        except (OSError, subprocess.TimeoutExpired):
            continue
    saved = Path(home, "Library/Application Support/Pixel Companion Pilot/reader-ip")
    try:
        names.append(saved.read_text())
    except (OSError, UnicodeDecodeError):
        pass
    plain = {"root", "user", "runner", "admin", "build", "macbook", "macbook pro",
             "macbook air", "mac mini", "mac studio", "imac", "quillperch"}  # fmt: skip
    names = {name.strip() for name in names}
    return sorted(n for n in names if len(n) >= 4 and n.lower() not in plain)


def check_names(entries, names):
    """Stop at a file that holds one of the names. Never print the name."""
    # A name such as Mark or Page is also a word. The builder can say so. Then
    # no name of letters only is searched for, not even an unusual login.
    if os.environ.get("QUILLPERCH_COMMON_NAME") == "1":
        names = [n for n in names if not n.isalpha()]
    words = [n.lower().replace("\u2019", "'").encode() for n in names]
    if not words:
        return
    found = re.compile(
        rb"(?<![a-z0-9])(?:" + b"|".join(map(re.escape, words)) + rb")(?![a-z0-9])"
    )
    for key, (_, data) in sorted(entries.items()):
        if found.search(data.lower().replace("\u2019".encode(), b"'")):
            raise ValueError(
                f"Check {key} for personal information. If your own name is an "
                "ordinary word there, set QUILLPERCH_COMMON_NAME=1. That skips "
                "every one-word name, so look for your login yourself"
            )


def digest(data):
    return hashlib.sha256(data).hexdigest()


def manifest(text):
    paths = text.splitlines()
    seen = set()
    for name in paths:
        if (
            not re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_. /-]*", name)
            or any(
                part.startswith(".") or not part or part != part.strip()
                for part in name.split("/")
            )
            or name.casefold() in seen
            or name == "SHA256SUMS"
        ):
            raise ValueError("Unsafe or duplicate source path")
        seen.add(name.casefold())
    if not set(FILES).issubset(paths):
        raise ValueError("Missing hosted inputs")
    return paths


def check_zip(path, entries, prefix, place=lambda name: name):
    with ZipFile(path) as archive:
        expected = {f"{prefix}/{place(key)}" for key in entries} | {
            f"{prefix}/SHA256SUMS"
        }
        if set(archive.namelist()) != expected or len(archive.infolist()) != len(
            expected
        ):
            raise ValueError("Unexpected archive members")
        checks = []
        for key, (mode, data) in sorted(entries.items()):
            item = archive.getinfo(f"{prefix}/{place(key)}")
            if item.external_attr >> 16 != mode or archive.read(item) != data:
                raise ValueError("Contents or permissions changed")
            checks.append(f"{digest(data)}  {key}\n")
        if archive.read(f"{prefix}/SHA256SUMS") != "".join(checks).encode():
            raise ValueError("Checksums disagree")


def package(path, entries, prefix="Quillperch", place=lambda name: name):
    archive_files(path, entries, prefix, place)
    check_zip(path, entries, prefix, place)


def inventory(binary, sums):
    lines = subprocess.check_output(
        ["go", "version", "-m", binary], text=True
    ).splitlines()
    modules = []
    for line in lines[1:]:
        parts = line.split()
        if parts and parts[0] == "dep":
            if (
                len(parts) != 4
                or parts[1] != "github.com/jezek/xgb"
                or " ".join(parts[1:]) not in sums.splitlines()
            ):
                raise ValueError("Review new bundled dependency and its license")
            modules.append(
                {
                    "module": parts[1],
                    "version": parts[2],
                    "checksum": parts[3],
                    "license": "XGB-LICENSE",
                }
            )
        if parts and parts[0] == "=>":
            raise ValueError("Unexpected module replacement")
    return {
        "sha256": digest(binary.read_bytes()),
        "runtime": lines[0].rsplit(" ", 1)[1],
        "dependencies": modules,
    }


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + "\n")


def reader_contents(reader):
    files = {
        p.relative_to(reader).as_posix() for p in reader.rglob("*") if not p.is_dir()
    }
    if files != READER | {"SHA256SUMS"} or any(
        p.is_symlink() for p in reader.rglob("*")
    ):
        raise ValueError("Unexpected reader staging files")
    contents = {
        key: (
            0o100700
            if key.split("/")[-1] in ("pilot", "panel", "reader", "OfflineDesk.sh")
            else 0o100644,
            (reader / key).read_bytes(),
        )
        for key in READER
    }
    expected = "".join(
        f"{digest(data)}  {key}\n" for key, (_, data) in sorted(contents.items())
    )
    if (reader / "SHA256SUMS").read_text() != expected:
        raise ValueError("Reader staging checksums disagree")
    for key, (_, data) in contents.items():
        try:
            check_private(data)
        except ValueError as exc:
            raise ValueError(f"Check {key} for personal information") from exc
    return contents


def candidate(destination):
    if git("status", "--porcelain", "--untracked-files=no"):
        raise ValueError("Commit reviewed changes before packaging")
    revision = git("rev-parse", "HEAD").decode().strip()
    paths = manifest(git("show", revision + ":distribution/source.txt").decode())
    source = blobs(revision, paths)
    names = builder_names()
    check_names(source, names)
    hosted = {key.removeprefix("distribution/"): source[key] for key in FILES}
    if len(hosted) != len(FILES):
        raise ValueError("Ambiguous hosted paths")
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    with tempfile.TemporaryDirectory(dir=destination) as scratch:
        work = Path(scratch)
        root = work / "source"
        out = work / "packages"
        out.mkdir()
        for name, (mode, data) in source.items():
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            path.chmod(mode & 0o777)
        # Retain only the configured cache locations when ignoring user Go flags.
        cache = json.loads(
            subprocess.check_output(
                ["go", "env", "-json", "GOMODCACHE", "GOCACHE"],
                cwd=root,
                env=dict(os.environ, GOTOOLCHAIN="local", GOWORK="off"),
            )
        )
        env = dict(
            os.environ,
            **cache,
            GOWORK="off",
            GOPROXY="off",
            GOTOOLCHAIN="local",
            GOFLAGS="",
            GOENV="off",
            PYTHONDONTWRITEBYTECODE="1",
        )
        for name in (
            "GOOS",
            "GOARCH",
            "GOARM",
            "GOAMD64",
            "GOEXPERIMENT",
            "PYTHONPATH",
        ):
            env.pop(name, None)

        def run(*args):
            subprocess.run(args, check=True, cwd=root, env=env)

        run("gitleaks", "dir", ".", "--no-banner", "--redact")
        run("go", "-C", "kindle", "mod", "verify")
        reader = work / "reader"
        desktop = work / "desktop"
        run(sys.executable, "-I", "kindle/reader/build.py", reader)
        run(sys.executable, "-I", "mac/build.py", desktop, "--dmg")
        app = desktop / "volume/Quillperch.app/Contents"
        info = plistlib.loads((app / "Info.plist").read_bytes())
        version = info["CFBundleShortVersionString"]
        if (
            not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version)
            or f'const buildVersion = "{version}"'.encode()
            not in source["kindle/offline/main.go"][1]
        ):
            raise ValueError("Build versions disagree")
        name = "Quillperch-" + version
        package(out / f"{name}-source.zip", source)
        package(out / f"{name}-browser.zip", hosted)
        contents = reader_contents(reader)
        check_names(contents, names)
        programs = {p.name: (0, p.read_bytes()) for p in (app / "MacOS").iterdir()}
        check_names(programs, names)
        package(out / f"{name}-Kindle.zip", contents, "Pixel-Reader", usb_name)
        shutil.copyfile(
            desktop / "Quillperch.dmg",
            out / f"{name}-Mac-pilot-{platform.machine()}.dmg",
        )
        toolchain = {
            "python": platform.python_version(),
            "go": subprocess.check_output(
                ["go", "version"], env=env, text=True
            ).strip(),
            "swift": subprocess.check_output(
                ["swiftc", "--version"], text=True
            ).splitlines()[0],
        }
        binaries = [
            app / "MacOS/desk-server",
            *(reader / "pixel-offline" / n for n in ("pilot", "panel", "reader")),
        ]
        components = {
            p.name: inventory(p, source["kindle/go.sum"][1].decode()) for p in binaries
        }
        if not components["panel"]["dependencies"]:
            raise ValueError("Missing XGB dependency metadata")
        write_json(
            out / "components.json",
            {
                "application": name,
                "license": "Apache-2.0",
                "goBinaries": components,
                "nativeApp": {
                    "sha256": digest((app / "MacOS/PixelCompanion").read_bytes()),
                    "architecture": platform.machine(),
                    "minimumOS": info["LSMinimumSystemVersion"],
                    "signing": "ad hoc",
                },
                "notices": [
                    "CLDR-LICENSE in native packages",
                    "Go runtime license in native packages",
                    "XGB-LICENSE in reader package",
                    "Original artwork in art and pets.js. System fonts are not bundled.",
                ],
            },
        )
        write_json(
            out / "build.json",
            {
                "sourceCommit": revision,
                "tools": toolchain,
                "version": version,
                "status": "Private candidate. Hardware acceptance, notarization and publication pending.",
                "sourceDigest": digest((out / f"{name}-source.zip").read_bytes()),
            },
        )
        shutil.copyfile(root / "distribution/CANDIDATE.md", out / "README.md")
        checks = "".join(
            f"{digest(p.read_bytes())}  {p.name}\n" for p in sorted(out.iterdir())
        )
        (out / "SHA256SUMS").write_text(checks)
        if git("rev-parse", "HEAD").decode().strip() != revision:
            raise ValueError("Source changed during build")
        out.rename(destination / "review")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    candidate(args.destination.resolve())
