"""Local operator pairing for a single Kindle Desk reader on a trusted LAN."""

import argparse
import fcntl
import hashlib
import json
import os
import re
import secrets
import stat
import sys
import tempfile
import threading
import time
from contextlib import contextmanager
from pathlib import Path

ROOT = Path.home() / "Library/Application Support/KindleDesk/pairing"
_lock = threading.Lock()
TTL = 300
ATTEMPTS = 5


def _digest(value):
    return hashlib.sha256(value.encode("ascii")).hexdigest()


def _check(info, kind, mode):
    if (
        info.st_uid != os.getuid()
        or not kind(info.st_mode)
        or stat.S_IMODE(info.st_mode) != mode
    ):
        raise PermissionError("Unsafe pairing storage")


@contextmanager
def _locked():
    # Use a stable lock file because the state inode changes with every save.
    with _lock:
        ROOT.mkdir(mode=0o700, parents=True, exist_ok=True)
        _check(ROOT.lstat(), stat.S_ISDIR, 0o700)
        fd = os.open(ROOT / "lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
        try:
            _check(os.fstat(fd), stat.S_ISREG, 0o600)
            fcntl.flock(fd, fcntl.LOCK_EX)
            yield
        finally:
            os.close(fd)


def _read():
    path = ROOT / "state.json"
    try:
        info = path.lstat()
    except FileNotFoundError:
        return {}
    _check(info, stat.S_ISREG, 0o600)
    if info.st_size > 1024:
        raise ValueError
    state = json.loads(path.read_bytes())
    if not isinstance(state, dict):
        raise TypeError
    pending = {"code", "issued", "left"}
    if state.keys() - {"token"} not in (set(), pending):
        raise ValueError
    for key in ("token", "code"):
        if key in state and not re.fullmatch("[a-f0-9]{64}", state[key]):
            raise ValueError
    if "code" in state and (
        type(state["issued"]) is not int
        or type(state["left"]) is not int
        or not 1 <= state["left"] <= ATTEMPTS
    ):
        raise ValueError
    return state


def _save(state):
    with tempfile.NamedTemporaryFile(dir=ROOT, mode="w", delete=False) as tmp:
        try:
            json.dump(state, tmp)
            tmp.flush()
            os.fsync(tmp.fileno())
            os.replace(tmp.name, ROOT / "state.json")
        except BaseException:
            Path(tmp.name).unlink(missing_ok=True)
            raise


def issue():
    with _locked():
        state = _read()
        code = f"{secrets.randbelow(100_000_000):08d}"
        state.update(code=_digest(code), issued=time.time_ns(), left=ATTEMPTS)
        _save(state)
        return code


def revoke():
    with _locked():
        _save({})


def exchange(code: str):
    if not isinstance(code, str) or not re.fullmatch("[0-9]{8}", code):
        return None
    try:
        with _locked():
            state = _read()
            if "code" not in state:
                return None
            if not 0 <= time.time_ns() - state["issued"] < TTL * 10**9:
                state["left"] = 0
            elif secrets.compare_digest(_digest(code), state["code"]):
                token = secrets.token_urlsafe(32)
                _save({"token": _digest(token)})
                return token
            else:
                state["left"] -= 1
            if not state["left"]:
                state = {"token": state["token"]} if "token" in state else {}
            _save(state)
    except (OSError, ValueError, TypeError, RecursionError):
        pass
    return None


def valid(token: str) -> bool:
    if not isinstance(token, str) or not re.fullmatch("[A-Za-z0-9_-]{43}", token):
        return False
    try:
        with _locked():
            return secrets.compare_digest(_digest(token), _read().get("token", ""))
    except (OSError, ValueError, TypeError, RecursionError):
        return False


def disconnect(token):
    """Forget only the submitting reader, preserving any newer pairing."""
    if not isinstance(token, str) or not re.fullmatch("[A-Za-z0-9_-]{43}", token):
        return
    with _locked():
        state = _read()
        if secrets.compare_digest(_digest(token), state.get("token", "")):
            del state["token"]
            _save(state)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--revoke", action="store_true", help="Forget reader and pending code"
    )
    args = parser.parse_args()
    try:
        if args.revoke:
            revoke()
            print("Reader and pending code revoked.")
        elif sys.stdout.isatty():
            print(f"Pairing code {issue()} (expires in five minutes, five attempts)")
        else:
            parser.error("Run in a terminal to display a pairing code.")
    except (OSError, ValueError, TypeError, RecursionError):
        parser.error(
            "Cannot use pairing storage. Check permissions or reset with --revoke."
        )


if __name__ == "__main__":
    main()
