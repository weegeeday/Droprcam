"""Check installation over firmware and previously managed syslog commands."""
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "logging/configure-camera-syslog.sh"
RECEIVER = '''"$(sed -n 's/^SYSLOG_SERVER=//p' /etc/droprcam-servers.conf)"'''


class CameraSyslogTest(unittest.TestCase):
    def test_upgrade_and_reinstall(self):
        for old_options in ("-C128 -S", "-S -R 127.0.0.1 -L -C128",
                            f"-C128 -S -L -R {RECEIVER}", f"-C16 -l 6 -S -L -R {RECEIVER}"):
            with self.subTest(old_options=old_options), tempfile.TemporaryDirectory() as work:
                boot = Path(work) / "bootstrap.sh"
                original = f"#!/bin/sh\n  /sbin/syslogd {old_options} # firmware\nklogd\n"
                boot.write_text(original)
                expected = f"#!/bin/sh\n  /sbin/syslogd -S -C4 -l 4 -L -R {RECEIVER} # firmware\nklogd\n"
                for _ in range(2):
                    subprocess.run(["sh", SCRIPT, boot], check=True)
                    self.assertEqual(boot.read_text(), expected)
                    self.assertEqual(Path(str(boot) + ".pre-droprcam-syslog").read_text(), original)

    def test_unrecognized_shell_command_is_preserved(self):
        with tempfile.TemporaryDirectory() as work:
            boot = Path(work) / "bootstrap.sh"
            original = f"syslogd -L -R {RECEIVER} && other_command\n"
            boot.write_text(original)
            proc = subprocess.run(["sh", SCRIPT, boot], capture_output=True)
            self.assertNotEqual(proc.returncode, 0)
            self.assertEqual(boot.read_text(), original)
