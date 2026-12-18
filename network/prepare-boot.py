"""Prepare the SSH and USB recovery listeners in the rooted camera's boot hook."""
import pathlib
import re
import sys

text = pathlib.Path(sys.argv[1]).read_text()
start = "/usr/local/bin/dropbearmulti dropbear -s -j -k -p 22 -r /mnt/dropcam/dropbear_ed25519_host_key"
legacy = """if [ ! -f /mnt/dropcam/dropbear_host_key ]; then
  /bin/dropbearkey -t rsa -f /mnt/dropcam/dropbear_host_key
fi
/sbin/dropbear -B -r /mnt/dropcam/dropbear_host_key"""

if legacy in text:
    text = text.replace(legacy, start, 1)
    text = text.replace("# Generate SSH host key if it doesn't exist, then start dropbear\n", "")
elif start not in text:
    first, newline, rest = text.partition("\n")
    if not first.startswith("#!"):
        sys.exit("Expected a camera boot script with a shebang")
    text = first + newline + start + "\n" + rest

commands = [line.strip() for line in text.splitlines()
            if "dropbear" in line and not line.lstrip().startswith("#")]
if commands != [start]:
    sys.exit("Unrecognized Dropbear startup in boot hook; inspect the SSH block before installation")
usb_start = "/usr/local/bin/usb-telnet </dev/null >/dev/null 2>&1 &"
old_telnet = "/usr/sbin/telnetd -l /bin/sh &"
commands = [line.strip() for line in text.splitlines()
            if not line.lstrip().startswith("#") and ("telnetd" in line or "usb-telnet" in line)]
if commands == [old_telnet]:
    text = text.replace("# Start telnetd on standard port with shell login\n", "")
    text = text.replace(old_telnet, usb_start)
elif not commands:
    first, newline, rest = text.partition("\n")
    text = first + newline + usb_start + "\n" + rest
elif commands != [usb_start]:
    sys.exit("Unrecognized Telnet startup in boot hook; inspect it before installation")
# Only accept the known supervisor as a complete trailing block. Moving
# commands out of an unknown shell conditional could change model gating.
supervisor = """if [ "$HWVER" = "3" ] && [ -x /root/droprcam ]; then
  (
    while true; do
      /root/droprcam
      sleep 5
    done
  ) &
fi
"""
legacy_loop = supervisor.replace('[ "$HWVER" = "3" ] && ', "")
if not re.search(r"^HWVER=.+", text, re.MULTILINE):
    sys.exit("Missing hardware version detection in boot hook")
body = text.rstrip()
for block in (supervisor, legacy_loop):
    if body.endswith("\n" + block.rstrip()):
        body = body[:-len(block.rstrip())].rstrip()
        break
if any(re.search(r"\bdroprcam\b", line.split("#", 1)[0]) for line in body.splitlines()):
    sys.exit("Unrecognized or duplicate Droprcam startup in boot hook")
sys.stdout.write(body + "\n\n" + supervisor)
