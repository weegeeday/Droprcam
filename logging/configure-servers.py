#!/usr/bin/env python3
"""Collect deployment settings, or emit validated settings for the camera."""

import argparse
import ipaddress
import json
import re
import sys
import tempfile
from pathlib import Path


SETTINGS = Path(__file__).resolve().parents[1] / ".droprcam-servers.json"


def host(value):
    if re.fullmatch(r"[0-9.]+", value):
        return str(ipaddress.IPv4Address(value))
    labels = (value[:-1] if value.endswith(".") else value).split(".")
    if len(value.rstrip(".")) > 253 or not all(
        re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?", label)
        for label in labels
    ):
        raise ValueError("enter an IPv4 address or DNS hostname")
    return value


def log_endpoint(value):
    name, separator, port = value.partition(":")
    name = host(name)
    if not separator:
        return name
    if not re.fullmatch(r"[0-9]{1,5}", port) or not 1 <= int(port) <= 65535:
        raise ValueError("use a UDP port from 1 to 65535")
    return f"{name}:{int(port)}"


def prompt(label, default, validate):
    while True:
        print(f"{label} [{default}]: ", file=sys.stderr, end="", flush=True)
        try:
            return validate(input().strip() or default)
        except ValueError as exc:
            print(exc, file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--use-saved", action="store_true",
                        help="reuse previous answers and print camera configuration")
    args = parser.parse_args()
    peer, receiver = "192.168.1.22", "192.168.75.1:1514"
    if SETTINGS.exists():
        try:
            saved = json.loads(SETTINGS.read_text())
            peer, receiver = host(saved["ntp_server"]), log_endpoint(saved["syslog_server"])
        except (ValueError, KeyError, TypeError, AttributeError) as exc:
            if args.use_saved:
                sys.exit(f"Invalid {SETTINGS.name}: {exc}. Run ./setup.sh to reconfigure.")
            print(f"Invalid saved settings; using rig defaults ({exc}).", file=sys.stderr)
    if not args.use_saved or not SETTINGS.exists():
        try:
            peer = prompt("Time server (NTP, IP or hostname)", peer, host)
            receiver = prompt("Log server (UDP syslog, host or host:port)", receiver, log_endpoint)
        except EOFError:
            sys.exit("Setup needs both server answers. Use --build-only for compilation alone.")
        with tempfile.NamedTemporaryFile(mode="w", dir=SETTINGS.parent, delete=False) as out:
            json.dump({"ntp_server": peer, "syslog_server": receiver}, out, indent=2)
            out.write("\n")
        Path(out.name).replace(SETTINGS)
    if args.use_saved:
        print(f"NTP_SERVER={peer}\nSYSLOG_SERVER={receiver}")


if __name__ == "__main__":
    main()
