"""Reject hidden inputs and mutations without accessing a live desk."""

import ast
import re
import shutil
import socket
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from zipfile import ZipFile

import candidate
from candidate import FILES, check_zip, manifest, package
from review import BROWSER, check_port


class CandidateTests(unittest.TestCase):
    def test_paths(self):
        text = Path(__file__).with_name("source.txt").read_text()
        self.assertTrue(set(FILES).issubset(manifest(text)))
        for extra in (
            "/etc/file",
            "../data",
            ".git/config",
            "mac/.env",
            "a//b",
            "license",
            "mac/../desk",
            "file\\path",
            "SHA256SUMS",
        ):
            with self.subTest(extra=extra), self.assertRaises(ValueError):
                manifest(text + f"{extra}\n")

    def test_source_includes_helper_and_page_tests(self):
        root = Path(__file__).resolve().parents[1]
        files = manifest((root / "distribution/source.txt").read_text())
        for pattern in (
            "kindle/offline/*.go",
            "kindle/offline/web/*",
            "kindle/pixel/*.go",
            "test_*.py",
            "test_*.js",
        ):
            for path in root.glob(pattern):
                if path.is_file():
                    self.assertIn(path.relative_to(root).as_posix(), files)

    def test_busy_and_recently_closed_port(self):
        with socket.create_server(("127.0.0.1", 0)) as listener:
            address = listener.getsockname()
            with self.assertRaises(SystemExit):
                check_port(address[1])
            with socket.create_connection(address, timeout=3) as client:
                connection, _ = listener.accept()
                connection.close()
                self.assertEqual(client.recv(1), b"")
        check_port(address[1])

    def test_standalone_scripts(self):
        root = Path(__file__).resolve().parents[1]
        standalone = set()
        for file in root.glob("test_*.py"):
            tree = ast.parse(file.read_text())
            if any(
                isinstance(node, ast.FunctionDef) and node.name.startswith("test_")
                for node in tree.body
            ):
                standalone.add(file.stem.removeprefix("test_"))
        self.assertCountEqual(standalone, BROWSER)

    def test_archives(self):
        with tempfile.TemporaryDirectory() as tmp:
            a, b = (Path(tmp) / name for name in ("a.zip", "b.zip"))
            data = {"start.sh": (0o100755, b"test"), "read me": (0o100644, b"notes")}
            package(a, data)
            package(b, dict(reversed(data.items())))
            self.assertEqual(a.read_bytes(), b.read_bytes())
            with self.assertRaises(FileExistsError):
                package(a, data)
            for changed in ((0o100644, b"test"), (0o100755, b"other")):
                with self.assertRaises(ValueError):
                    check_zip(a, dict(data, **{"start.sh": changed}), "Quillperch")
            with ZipFile(a, "a") as archive:
                archive.writestr("Quillperch/private.json", b"{}")
            with self.assertRaises(ValueError):
                check_zip(a, data, "Quillperch")

    def test_no_folder_in_the_usb_zip_exists_on_a_kindle(self):
        # Finder offers only Stop or Replace for a folder that is already
        # there. Replacing documents deletes every book.
        entries = {name: (0o100644, name.encode()) for name in candidate.READER}
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            package(tmp / "k.zip", entries, "Pixel-Reader", candidate.usb_name)
            with ZipFile(tmp / "k.zip") as archive:
                archive.extractall(tmp)
            top = tmp / "Pixel-Reader"
            drive = tmp / "drive"
            (drive / "documents").mkdir(parents=True)
            (drive / "documents/book").write_text("a book")
            (drive / "pixel-offline/desk").mkdir(parents=True)
            (drive / "pixel-offline/desk/saved").write_text("writing")
            # Drag everything over and choose Replace each time.
            for item in top.iterdir():
                there = drive / item.name
                if there.is_dir():
                    shutil.rmtree(there)
                shutil.copytree(item, there) if item.is_dir() else shutil.copy(
                    item, there
                )
            self.assertEqual((drive / "documents/book").read_text(), "a book")
            self.assertEqual(
                (drive / "pixel-offline/desk/saved").read_text(), "writing"
            )
            # Following START-HERE puts every file where the tile checks it.
            for folder in top.iterdir():
                if folder.is_dir():
                    self.assertTrue(folder.name.startswith("Copy into "), folder.name)
                    place = drive / folder.name.removeprefix("Copy into ")
                    shutil.copytree(folder, place, dirs_exist_ok=True)
            for line in (drive / "SHA256SUMS").read_text().splitlines():
                want, name = line.split("  ", 1)
                self.assertEqual(candidate.digest((drive / name).read_bytes()), want)
            words = (
                Path(__file__).parents[1] / "kindle/reader/START-HERE.txt"
            ).read_text()
            for folder in ("documents", "pixel-offline"):
                self.assertIn("Copy into " + folder, words)
                self.assertTrue((top / ("Copy into " + folder)).is_dir())

    def test_source_with_the_builders_details_stops(self):
        for name, text in (
            ("jdoe7", b"x = 'JDoe7'"),
            ("Jane Q. Doe", b"by jane q. doe"),
            ("Jane\u2019s MacBook", "at Jane\u2019s MacBook".encode()),
            ("Jane\u2019s MacBook", b"at jane's macbook"),
            ("10.1.2.3", b"ssh root@10.1.2.3"),
        ):
            with self.subTest(name=name):
                with self.assertRaisesRegex(ValueError, "notes.md") as caught:
                    candidate.check_names({"notes.md": (0o100644, text)}, [name])
                self.assertNotIn(name, str(caught.exception))
        for name, text in (("jdoe7", b"jdoe77 xjdoe7"), ("10.1.2.3", b"110.1.2.34")):
            candidate.check_names({"notes.md": (0o100644, text)}, [name])

    def test_a_name_that_is_a_common_word_can_be_allowed(self):
        entries = {"notes.md": (0o100644, b"mark the page, jane doe")}
        with self.assertRaisesRegex(ValueError, "QUILLPERCH_COMMON_NAME"):
            candidate.check_names(entries, ["Mark"])
        with patch.dict(candidate.os.environ, QUILLPERCH_COMMON_NAME="1"):
            candidate.check_names(entries, ["Mark"])
            with self.assertRaises(ValueError):
                candidate.check_names(entries, ["Jane Doe"])

    def test_every_link_in_the_guides_leads_to_a_file(self):
        root = Path(__file__).resolve().parents[1]
        missing = []
        for name in manifest(Path(__file__).with_name("source.txt").read_text()):
            if not name.endswith(".md"):
                continue
            words = (root / name).read_text()
            for link in re.findall(r"\]\(([^)\s#]+)", words):
                if "://" in link or link.startswith("mailto:"):
                    continue
                target = (root / name).parent.joinpath(link).resolve()
                if not target.exists():
                    missing.append(f"{name}: {link}")
        self.assertEqual(missing, [])

    def test_the_source_check_runs_before_anything_is_built(self):
        source = {name: (0o100644, b"by jdoe7") for name in FILES}
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch.object(
                candidate,
                "git",
                lambda *a: b"" if a[0] == "status" else "\n".join(FILES).encode(),
            ),
            patch.object(candidate, "blobs", lambda *a: source),
            patch.object(candidate, "builder_names", lambda: ["jdoe7"]),
        ):
            with self.assertRaisesRegex(ValueError, "personal"):
                candidate.candidate(Path(tmp) / "out")
            self.assertFalse((Path(tmp) / "out").exists())


if __name__ == "__main__":
    unittest.main()
