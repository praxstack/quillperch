"""Pair this Mac with a Kindle desk over an SSH connection you already trust.

Each device makes its own key and keeps it. Only public certificates cross the
connection, and each side checks the fingerprint the other side reports.

    python3 mac/pair_reader.py pair root@KINDLE
    python3 mac/pair_reader.py status root@KINDLE
    python3 mac/pair_reader.py addresses root@KINDLE
    python3 mac/pair_reader.py unpair root@KINDLE

Close both desks first. Open them again afterwards.
"""

import argparse
import re
import shlex
import subprocess
import sys
from pathlib import Path

SUPPORT = Path.home() / "Library/Application Support/Pixel Companion Pilot"
HELPER = "/Applications/Quillperch.app/Contents/MacOS/desk-server"
READER_HELPER = "/mnt/us/pixel-offline/pilot"
READER_HOME = "/var/local/pixel-companion"
FINGERPRINT = re.compile(r"[0-9a-f]{64}")
CARD = re.compile(
    rb"-----BEGIN CERTIFICATE-----\n[A-Za-z0-9+/=\n]+-----END CERTIFICATE-----\n"
)


class Failed(Exception):
    pass


class Device:
    """One end of the pairing. Commands run here or through SSH."""

    def __init__(self, role, helper, home, ssh=None):
        self.role, self.helper, self.home, self.ssh = role, helper, home, ssh
        self.name = "Mac" if role == "mac" else "Kindle"

    def run(self, action, *extra, data=b""):
        command = [str(self.helper), "-link", action, "-role", self.role]
        command += ["-home", str(self.home), *extra]
        if self.ssh:
            remote = shlex.join(command)
            if self.helper == READER_HELPER:
                # A USB volume can have no execute bits. The tile supplies a
                # verified executable in temporary storage in that case.
                tile = shlex.join(
                    ["sh", "/mnt/us/documents/OfflineDesk.sh", *command[1:]]
                )
                remote = (
                    f"if [ -x {READER_HELPER} ]; then {remote}; "
                    "elif grep -qx '# Pixel USB supports doctor and link' "
                    f"/mnt/us/documents/OfflineDesk.sh; then {tile}; else exit 1; fi"
                )
            command = [*self.ssh, remote]
        try:
            done = subprocess.run(
                command, input=data, capture_output=True, timeout=40, check=False
            )
        except (OSError, subprocess.TimeoutExpired) as error:
            raise Failed(f"Could not run the {self.name} helper.") from error
        if done.returncode == 255 and self.ssh:
            raise Failed("Could not reach the Kindle over SSH.")
        if done.returncode:
            raise Failed(f"The {self.name} refused the step: {action}.")
        return done.stdout

    def fingerprint(self, action):
        value = self.run(action).decode("ascii", "replace").strip()
        if not FINGERPRINT.fullmatch(value):
            raise Failed(f"The {self.name} sent an unexpected fingerprint.")
        return value

    def paired(self):
        try:
            self.run("paired")
        except Failed as error:
            if "SSH" in str(error):
                raise
            return False
        return True


def mac_addresses(mac, extra):
    """Where the Kindle can dial: numbers first, then this Mac's local name."""
    found = list(extra) + mac.run("endpoints").decode().split()
    try:
        name = subprocess.run(
            ["scutil", "--get", "LocalHostName"],
            capture_output=True,
            text=True,
            timeout=5,
            check=False,
        ).stdout.strip()
    except (OSError, subprocess.TimeoutExpired):  # not a Mac, or too slow
        name = ""  # the numbers alone are enough
    keep = 7 if re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]{0,62}", name) else 8
    found = list(dict.fromkeys(found))[:keep]
    if keep == 7:
        found.append(f"{name}.local:9444")
    if not found:
        raise Failed("This Mac has no private network address. Join Wi-Fi first.")
    return found


def send_addresses(mac, reader, extra):
    wanted = mac_addresses(mac, extra)
    reader.run("addresses", "-public", "-", data=("\n".join(wanted) + "\n").encode())
    if reader.run("addresses").decode().split() != wanted:
        raise Failed("The Kindle did not keep the Mac's addresses.")
    return wanted


def verify(mac, reader):
    """Each side must hold exactly the certificate the other side shows."""
    pairs = (mac, reader), (reader, mac)
    if any(a.fingerprint("inspect") != b.fingerprint("peer") for a, b in pairs):
        raise Failed("The fingerprints do not match.")


def pair(mac, reader, extra):
    made = []
    try:
        for device in (mac, reader):
            try:
                device.run("create")
            except Failed as error:
                if "refused" not in str(error):
                    raise
                raise Failed(
                    f"The {device.name} may already be paired. "
                    "Run pixel kindle unpair, then pixel kindle pair."
                ) from error
            made.append(device)
        for here, other in ((mac, reader), (reader, mac)):
            card = other.run("public")
            if not CARD.fullmatch(card):
                raise Failed(f"The {other.name} sent something else than a card.")
            here.run(
                "enroll",
                "-public",
                "-",
                "-fingerprint",
                other.fingerprint("inspect"),
                data=card,
            )
        verify(mac, reader)
        wanted = send_addresses(mac, reader, extra)
    except BaseException:
        # Leave no half pairing behind. Only identities made just now go away.
        for device in made:
            try:
                device.run("forget")
            except Failed:
                print(f"Remove {device.home} on the {device.name}.", file=sys.stderr)
        raise
    print("Paired. Fingerprints match on both devices.")
    print("The Kindle will look for this Mac at", ", ".join(wanted))
    print("Open both desks. Changes will show on both.")


def unpair(mac, reader):
    problems = []
    for device in (mac, reader):
        try:
            device.run("forget")
            print(f"{device.name}: no key left.")
        except Failed as error:
            problems.append(f"{error} If {device.home} exists there, remove it.")
    if problems:
        raise Failed("\n".join(problems))
    print("Unpaired. Both desks keep their contents.")


def main(arguments=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("action", choices=("pair", "status", "addresses", "unpair"))
    parser.add_argument("host", help="SSH destination of the Kindle, user@address")
    parser.add_argument("-o", dest="options", action="append", default=[],
                        metavar="OPTION", help="SSH option, repeatable")  # fmt: skip
    parser.add_argument("-p", dest="port", type=int, help="SSH port")
    parser.add_argument("-i", dest="identity", help="SSH key file")
    parser.add_argument("--ssh", default="ssh", help="SSH program")
    parser.add_argument("--address", action="append", default=[],
                        metavar="IP:PORT", help="another address of this Mac")  # fmt: skip
    parser.add_argument("--root", type=Path, default=SUPPORT, help="Mac desk folder")
    parser.add_argument("--helper", default=HELPER)
    parser.add_argument("--reader-helper", default=READER_HELPER)
    parser.add_argument("--reader-home", default=READER_HOME)
    args = parser.parse_args(arguments)
    if args.host.startswith("-"):
        parser.error("the host must be a name or an address")
    ssh = [args.ssh]
    for option in args.options:
        ssh += ["-o", option]
    if args.port:
        ssh += ["-p", str(args.port)]
    if args.identity:
        ssh += ["-i", args.identity]
    ssh += ["--", args.host]
    mac = Device("mac", args.helper, args.root.resolve() / "Sync")
    reader = Device("reader", args.reader_helper, args.reader_home, ssh)
    try:
        if not args.root.is_dir():
            raise Failed("Open Quillperch on this Mac once, then try again.")
        if args.action == "pair":
            pair(mac, reader, args.address)
        elif args.action == "unpair":
            unpair(mac, reader)
        elif args.action == "addresses":
            try:
                verify(mac, reader)
            except Failed as error:
                if "over SSH" in str(error) or "Could not run" in str(error):
                    raise
                raise Failed(
                    "The Kindle and this Mac are not paired with each other. "
                    "Run pixel kindle unpair, then pixel kindle pair."
                ) from error
            print("Saved:", ", ".join(send_addresses(mac, reader, args.address)))
        else:
            state = {d.name: d.paired() for d in (mac, reader)}
            for name, paired in state.items():
                print(f"{name}: {'paired' if paired else 'not paired'}")
            if not all(state.values()):
                return 1
            verify(mac, reader)
            print("Fingerprints match.")
            print("Addresses:", ", ".join(reader.run("addresses").decode().split()))
    except Failed as error:
        print(error, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
