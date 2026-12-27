"""Pair, check and unpair through a stand-in for SSH. No device, no network."""

import subprocess
import sys
import tempfile
from pathlib import Path


def test_reader_pairing():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp).resolve()
        helper = root / "a helper"
        subprocess.run([sys.executable, "kindle/offline/build.py", helper], check=True)
        support = root / "Mac Support"
        support.mkdir(mode=0o700)
        home = root / "reader home"
        log = root / "log"
        ssh = root / "ssh"
        # Record everything that would cross the connection, then run it here.
        ssh.write_text(
            "#!/bin/sh\n"
            f'[ -e "{root}/offline" ] && exit 255\n'
            '[ "$1 $2 $3 $4" = "-o BatchMode=yes -- root@reader" ] || exit 9\n'
            f'printf "%s\\n" "$5" >>"{log}"\n'
            f'[ -e "{root}/refuse" ] && case "$5" in *enroll*) exit 1;; esac\n'
            f'tee -a "{log}" | sh -c "$5" >"{root}/reply"\n'
            "code=$?\n"
            f'tee -a "{log}" <"{root}/reply"\n'
            "exit $code\n"
        )
        ssh.chmod(0o700)

        def run(action, *extra):
            return subprocess.run(
                [
                    sys.executable, "mac/pair_reader.py", action, "root@reader",
                    "-o", "BatchMode=yes", "--ssh", ssh, "--root", support,
                    "--helper", helper, "--reader-helper", helper,
                    "--reader-home", home, "--address", "127.0.0.1:9444", *extra,
                ],
                capture_output=True, text=True, timeout=60, check=False,
            )  # fmt: skip

        assert run("status").returncode == 1
        # A pairing that breaks halfway leaves nothing on either side.
        (root / "refuse").touch()
        broken = run("pair")
        assert broken.returncode == 1, broken
        assert not home.exists() and not (support / "Sync").exists()
        (root / "refuse").unlink()

        done = run("pair")
        assert done.returncode == 0, done.stderr
        assert "Fingerprints match" in done.stdout
        assert (home / "addresses").read_text().startswith("127.0.0.1:9444\n")
        for folder in (home, support / "Sync"):
            assert folder.stat().st_mode & 0o777 == 0o700
            assert (folder / "identity.key").stat().st_mode & 0o777 == 0o600
        # Private keys stayed where they were made.
        crossed = log.read_text() + done.stdout + done.stderr
        assert "PRIVATE" not in crossed
        for folder in (home, support / "Sync"):
            secret = (folder / "identity.key").read_text().splitlines()[1]
            assert secret not in crossed
        assert (home / "peer.pem").read_bytes() == (
            support / "Sync/public.pem"
        ).read_bytes()

        status = run("status")
        assert status.returncode == 0 and "Fingerprints match" in status.stdout
        again = run("pair")
        assert again.returncode == 1 and "pixel kindle unpair" in again.stderr
        assert run("status").returncode == 0, "a second attempt broke the pairing"
        assert run("addresses", "--address", "127.0.0.2:9444").returncode == 0
        assert "127.0.0.2:9444" in (home / "addresses").read_text()
        assert run("addresses", "--address", "8.8.8.8:9444").returncode == 1

        (root / "offline").touch()
        away = run("unpair")
        assert away.returncode == 1 and "Could not reach" in away.stderr
        assert not (support / "Sync").exists() and home.exists()
        (root / "offline").unlink()
        # Running it again finishes the job.
        assert run("unpair").returncode == 0
        assert not home.exists()
        # The Mac may be free while the Kindle still holds an old key.
        assert run("pair").returncode == 0
        for path in (support / "Sync").iterdir():
            path.unlink()
        (support / "Sync").rmdir()
        stale = run("pair")
        assert stale.returncode == 1 and "Kindle may already" in stale.stderr
        assert home.exists() and not (support / "Sync").exists()
        # Setup sends addresses when the Kindle says it is paired. With no key
        # on the Mac it used to say only "refused the step: inspect".
        half = run("addresses")
        assert half.returncode == 1 and "pixel kindle unpair" in half.stderr, half
        assert "inspect" not in half.stderr


if __name__ == "__main__":
    test_reader_pairing()
    print("Pairing kept keys apart, rolled back a failure and unpaired both sides")
