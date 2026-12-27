"""Pairing tests use isolated storage and never display a code."""

import os
import subprocess
import sys
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest.mock import patch

import pairing


class PairingTests(unittest.TestCase):
    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.home = home.name
        self.root = Path(self.home) / "Library/Application Support/KindleDesk/pairing"
        root = patch.object(pairing, "ROOT", self.root)
        root.start()
        self.addCleanup(root.stop)
        self.state = self.root / "state.json"

    def test_disconnect_race(self):
        a = pairing.exchange(pairing.issue())
        b = pairing.exchange(pairing.issue())
        pairing.disconnect(a)
        self.assertTrue(pairing.valid(b))
        pairing.disconnect(b)
        self.assertFalse(pairing.valid(b))

    def test_exchange_rotation_and_storage(self):
        with patch.object(pairing.secrets, "randbelow", return_value=12):
            code = pairing.issue()
        self.assertEqual(code, "00000012")
        self.assertNotIn(code, self.state.read_text())
        token = pairing.exchange(code)
        self.assertTrue(pairing.valid(token))
        self.assertNotIn(token, self.state.read_text())
        self.assertIsNone(pairing.exchange(code))
        self.assertEqual(self.root.stat().st_mode & 0o777, 0o700)
        for path in self.root.iterdir():
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        new = pairing.issue()
        self.assertTrue(pairing.valid(token))
        replacement = pairing.exchange(new)
        self.assertTrue(pairing.valid(replacement))
        self.assertFalse(pairing.valid(token))

    def test_revoke_cli_and_no_redirect(self):
        token = pairing.exchange(pairing.issue())
        code = pairing.issue()

        def cli(*args):
            return subprocess.run(
                [sys.executable, pairing.__file__, *args],
                env=dict(os.environ, HOME=self.home),
                capture_output=True,
                check=False,
            )

        redirected = cli()
        self.assertNotEqual(redirected.returncode, 0)
        self.assertFalse(redirected.stdout)
        self.assertTrue(pairing.valid(token))
        self.assertEqual(cli("--revoke").returncode, 0)
        self.assertFalse(pairing.valid(token))
        self.assertIsNone(pairing.exchange(code))

    def test_expiry_and_attempts(self):
        token = pairing.exchange(pairing.issue())
        with patch.object(pairing.time, "time_ns", return_value=1):
            code = pairing.issue()
        with patch.object(pairing.time, "time_ns", return_value=300_000_000_001):
            self.assertIsNone(pairing.exchange(code))
        code = pairing.issue()
        wrong = str((int(code) + 1) % 100_000_000).zfill(8)
        for _ in range(5):
            self.assertIsNone(pairing.exchange(wrong))
        self.assertIsNone(pairing.exchange(code))
        self.assertTrue(pairing.valid(token))

    def test_concurrent_exchange(self):
        code = pairing.issue()
        with ThreadPoolExecutor(8) as pool:
            tokens = list(filter(None, pool.map(pairing.exchange, [code] * 16)))
        self.assertEqual(len(tokens), 1)
        self.assertTrue(pairing.valid(tokens[0]))

    def test_malformed_or_unsafe_storage(self):
        for bad in (None, [], "", "１" * 8, "0" * 1000):
            self.assertFalse(pairing.valid(bad))
            self.assertIsNone(pairing.exchange(bad))
        token = pairing.exchange(pairing.issue())
        code = pairing.issue()
        with patch.object(pairing.os, "replace", side_effect=OSError):
            self.assertIsNone(pairing.exchange(code))
        self.state.chmod(0o644)
        self.assertFalse(pairing.valid(token))
        self.assertIsNone(pairing.exchange(code))
        self.state.chmod(0o600)
        for bad in (b"[]", b"{", b'{"token":null}', b"\xff"):
            self.state.write_bytes(bad)
            self.assertFalse(pairing.valid(token))
            self.assertIsNone(pairing.exchange(code))
        pairing.revoke()
        self.assertFalse(pairing.valid(token))


if __name__ == "__main__":
    unittest.main()
