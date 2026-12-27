"""Run on known home links only. Never bind a wildcard or rewrite reader data."""

import ipaddress
import re
import subprocess
import threading
import time
from contextlib import AbstractContextManager

import desk

ROUTER = desk.DATA / "home-router"


def read(*args, commands=None):
    try:
        return subprocess.check_output(
            args, input=commands, text=True, timeout=2, stderr=subprocess.DEVNULL
        ).strip()
    except (OSError, subprocess.SubprocessError):
        return ""


def links():
    # macOS retains the DHCP network signature even when the ARP cache ages out.
    keys = read("/usr/sbin/scutil", commands="list State:/Network/Service/.*/IPv4\n")
    queries = "".join(
        "show " + key + "\n"
        for key in re.findall(r"State:/Network/Service/[\w-]+/IPv4\b", keys)
    )
    if not queries:
        return {}
    return parse_links(read("/usr/sbin/scutil", commands=queries))


def parse_links(output):
    found = {}
    for service in output.split("\n}\n"):
        device = re.search(r"\n  InterfaceName : (en0|en4)\n", service)
        address = re.search(r"\n  Addresses : <array> \{\n    0 : ([0-9.]+)\n", service)
        signature = re.search(
            r"\n  NetworkSignature : (IPv4\.Router=[0-9.]+;IPv4\.RouterHardwareAddress=(?:[a-fA-F0-9]{2}:){5}[a-fA-F0-9]{2})\n",
            service,
        )
        if not (device and address and signature):
            continue
        try:
            ip = ipaddress.IPv4Address(address[1])
        except ValueError:
            continue
        if ip.is_private and not (
            ip.is_loopback or ip.is_link_local or ip.is_unspecified or ip.is_reserved
        ):
            found[device[1]] = (str(ip), signature[1])
    return found


def addresses(trusted):
    return {ip for ip, signature in links().values() if signature == trusted}


class Listeners(AbstractContextManager):
    def __init__(self, port=8787):
        self.active = {}
        self.port = port

    def sync(self, desired, name):
        for addr in self.active.keys() - desired:
            server = self.active.pop(addr)
            server.shutdown()
            server.server_close()
        for addr in desired:
            if addr in self.active:
                self.active[addr].local_name = name
                continue
            try:
                server = desk.ThreadingHTTPServer((addr, self.port), desk.Desk)
            except OSError:
                continue  # DHCP may have changed during the check. Retry next pass.
            server.local_name = name
            self.active[addr] = server
            threading.Thread(
                target=server.serve_forever, args=(0.1,), daemon=True
            ).start()

    def __exit__(self, *args):
        self.sync(set(), "")


def main():
    trusted = ROUTER.read_text().strip()
    with Listeners() as servers:
        while True:
            label = read("/usr/sbin/scutil", "--get", "LocalHostName").lower()
            name = label + ".local" if re.fullmatch("[a-z0-9-]{1,63}", label) else ""
            servers.sync(addresses(trusted), name)
            time.sleep(10)


if __name__ == "__main__":
    main()
