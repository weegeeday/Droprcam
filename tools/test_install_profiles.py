"""Run the installer against stub host commands and a disposable HD boot hook."""

import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


REPO = Path(__file__).resolve().parents[1]
LOOP = "(while true; do /root/droprcam; sleep 5; done) &"
GATED = """#!/bin/sh
if [ "$HWVER" = "3" ] && [ -x /root/droprcam ]; then
  (
    while true; do
      /root/droprcam
      sleep 5
    done
  ) &
fi
"""


class InstallProfilesTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name) / "Droprcam"
        self.work.mkdir()
        self.hook = self.work / "ie_auto.sh"
        self.hook.write_text(GATED)
        shutil.copy(REPO / "install_to_camera.sh", self.work)
        (self.work / "droprcam").write_text("daemon")
        self.stub("ip", 'echo "192.0.2.2 dev eth0 src 192.0.2.1"')
        self.stub("sleep", "exec /bin/sleep 0.05")
        self.stub("python3", 'echo "$*" > server; exec /bin/sleep 10')
        self.stub("curl", """
            case "$*" in
                */health)
                    case "$FAIL" in
                        no_health) echo '404'; exit 22 ;;
                        stale) echo 'droprcam 12345678-1234-1234-1234-123456789abc' ;;
                        *) echo 'droprcam 12345678-1234-1234-1234-123456789abd' ;;
                    esac ;;
            esac
        """)
        # Record commands without executing any of them against the host.
        self.stub("telnet", r"""
            echo $$ > telnet_pid
            : > commands
            if [ "$FAIL" = stalled ]; then exec /bin/sleep 100; fi
            printf 'Camera firmware build #42\r\n'
            if [ "$FAIL" != no_prompt ]; then
                printf '/ # '
            fi
            while IFS= read -r line; do
                printf '\r\n'
                printf '%s\n' "$line" >> commands
                case "$line" in
                    *HWVER_OK)
                        if [ "$VERSION" != silent ]; then
                            printf 'HWVER=[%s]\r\n' "$VERSION"
                        fi
                        echo BOOT_ID=12345678-1234-1234-1234-123456789abc
                        echo HWVER_OK ;;
                    *SSH_STAGE_OK) echo SSH_STAGE_OK ;;
                    *FILE_*_OK)
                        case "$line" in
                            *"/install-pro.sh"*) exit 1 ;;
                        esac
                        echo "${line##* }" ;;
                    *HD_DOWNLOAD_OK)
                        if [ "$FAIL" = download ]; then exit 1; fi
                        echo HD_DOWNLOAD_OK ;;
                    *HD_INSTALL_OK) echo HD_INSTALL_OK ;;
                    reboot) exit 0 ;;
                esac
            done
        """)

    def stub(self, name, body):
        path = self.work / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o755)

    def install(self, version, failure=""):
        env = dict(os.environ, PATH=f"{self.work}:{os.environ['PATH']}",
                   VERSION=version, FAIL=failure)
        result = subprocess.run(
            ["./install_to_camera.sh"], input="192.0.2.2\n", cwd=self.work,
            env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=10,
        )
        return result, (self.work / "commands").read_text()

    def test_hd_and_unknown_profiles(self):
        for version in ("1", "2", "", "4"):
            with self.subTest(version=version):
                result, commands = self.install(version)
                self.assertEqual(result.returncode, 0, result.stdout)
                self.assertIn("HD_INSTALL_OK", commands)
                self.assertEqual(commands.splitlines()[-1], "reboot")
                self.assertNotIn("SSH_STAGE", commands)
                self.assertIn("--bind 192.0.2.1 --directory ", (self.work / "server").read_text())

    def test_hd_appends_once_even_with_pro_hook(self):
        result, commands = self.install("2")
        self.assertEqual(result.returncode, 0, result.stdout)
        check = commands[commands.index('        test -s "$hook"'):commands.index('        cp /tmp/droprcam')]
        append = commands[commands.index('        if [ "$append"'):commands.index('        sync')]
        env = {"hook": str(self.hook), "loop": LOOP}
        for original in ("#!/bin/sh\n", GATED, GATED + LOOP + "\n", "# /root/droprcam\n"):
            self.hook.write_text(original)
            subprocess.run(["sh", "-ec", (check + append) * 2], check=True, env=env)
            self.assertEqual(self.hook.read_text().splitlines().count(LOOP), 1)
        legacy = GATED.replace('[ "$HWVER" = "3" ] && ', '')
        self.hook.write_text(legacy)
        subprocess.run(["sh", "-ec", check + append], check=True, env=env)
        self.assertEqual(self.hook.read_text(), legacy)
        for ambiguous in (
            "if [ -x /root/droprcam ]; then\n echo installed\nfi\n",
            'if [ "$HWVER" = "3" ]; then\n' + LOOP + "\nfi\n",
            'if [ "$HWVER" = "3" ]; then\n' + legacy + "fi\n",
            GATED + LOOP + "\n" + LOOP + "\n", "/root/droprcam\n",
        ):
            self.hook.write_text(ambiguous)
            result = subprocess.run(["sh", "-ec", check + append], env=env, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(b"Ambiguous HD startup", result.stderr)
            self.assertEqual(self.hook.read_text(), ambiguous)

    def test_pro_requires_pro_payloads(self):
        result, commands = self.install("3")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Missing Droprcam", result.stdout)
        self.assertNotIn("HD_DOWNLOAD", commands)
        self.assertFalse((self.work / "server").exists())

    def test_banner_hash_does_not_trigger_probe(self):
        result, commands = self.install("2", failure="no_prompt")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Telnet prompt unavailable", result.stdout)
        self.assertEqual(commands, "")
        self.assertFalse((self.work / "server").exists())

    def test_missing_probe_response_aborts(self):
        result, commands = self.install("silent")
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("wget", commands)

    def test_failed_download_does_not_change_boot_or_reboot(self):
        result, commands = self.install("1", failure="download")
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("ie_auto.sh", commands)
        self.assertNotIn("reboot", commands)

    def test_real_probe_checks_read_status(self):
        _, commands = self.install("3")
        probe = commands.splitlines()[0].replace("/mnt/dropcam/hwver", "./hwver")
        for value in (None, "directory", "", "2", "3"):
            with self.subTest(value=value), tempfile.TemporaryDirectory() as work:
                hwver = Path(work) / "hwver"
                if value == "directory":
                    hwver.mkdir()
                elif value is not None:
                    hwver.write_text(value)
                result = subprocess.run(["sh", "-c", probe], cwd=work, text=True,
                                        capture_output=True)
                if value in (None, "directory"):
                    self.assertNotEqual(result.returncode, 0)
                    self.assertNotIn("HWVER_OK", result.stdout)
                else:
                    self.assertIn(f"HWVER=[{value}]\n", result.stdout)
                    self.assertIn("HWVER_OK", result.stdout)

    def test_stalled_telnet_is_reaped(self):
        result, commands = self.install("2", "stalled")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(commands, "")
        with self.assertRaises(ProcessLookupError):
            os.kill(int((self.work / "telnet_pid").read_text()), 0)

    def test_requires_new_boot_and_health(self):
        for fault in ("no_health", "stale"):
            result, commands = self.install("2", fault)
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn("Cannot confirm", result.stdout)
            self.assertIn("reboot", commands)

    def test_pro_last_download_failure_precedes_ssh_and_install(self):
        for name in ("network", "logging"):
            shutil.copytree(REPO / name, self.work / name)
        (self.work / "ssh").mkdir()
        (self.work / "ssh/install-server.sh").write_text("# simulated server")
        self.stub("ssh/operator-key.sh", "echo placeholder")
        (self.work / "build/ssh").mkdir(parents=True)
        for path in ("build/ssh/dropbearmulti", "build/usb-telnet"):
            self.stub(path, "exit 1")
        (self.work / ".droprcam-servers.json").write_text(
            '{"ntp_server":"192.0.2.1","syslog_server":"192.0.2.1"}'
        )
        self.stub("python3", f"""
            if [ "$1" = -m ]; then exec /bin/sleep 10; fi
            exec "{sys.executable}" "$@"
        """)
        sibling = self.work.parent / "Dropcam-Rooter"
        sibling.mkdir()
        (sibling / "ie_auto.sh").write_text(
            "#!/bin/sh\nHWVER=3\n# wpa_supplicant_wrapper set power_save off\n"
            "# wpa_cli -i wlan0 sleep 3600\n"
        )
        result, commands = self.install("3")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("/install-pro.sh", commands, result.stdout)
        self.assertEqual(commands.count("sha256sum -c -"), 10)
        self.assertNotIn("sh install-pro.sh", commands)
        self.assertNotIn("sh install-server.sh", commands)
        self.assertNotIn("reboot", commands)

    def test_usb_route_with_renamed_gadget_and_other_adapters(self):
        network = self.work / "network"
        shutil.copytree(REPO / "network", network)
        for file in ("host-usb.sh", "setup-host-usb0.sh"):
            script = network / file
            script.write_text(script.read_text().replace("/sys/class/net", str(self.work / "net")))
        for iface, bus in (("enp3s0", "pci"), ("usb0", "usb"), ("enx001122334455", "usb")):
            dev = self.work / "net" / iface / "device"
            dev.mkdir(parents=True)
            (dev / "subsystem").symlink_to(bus)
            (dev / "driver").symlink_to("cdc_ether")
        self.stub("nmcli", "touch nmcli-used; exit 1")
        self.stub("sudo", "touch sudo-used; exit 1")
        self.stub("ip", """
            case "$*" in
                *"route get"*)
                    if [ -f commands ] && grep -qx reboot commands && [ ! -f reconnected ]; then
                        touch reconnected
                        echo "192.168.75.2 dev enp3s0 src 192.168.75.1"
                    else
                        echo "192.168.75.2 dev $IFACE src 192.168.75.1"
                    fi ;;
                *"addr show"*) echo "3: $IFACE inet $ADDRESS scope global $IFACE" ;;
                *"route show default"*) exit 0 ;;
                *) exit 1 ;;
            esac
        """)
        env = dict(os.environ, PATH=f"{self.work}:{os.environ['PATH']}", VERSION="2",
                   FAIL="", DROPCAM_USB_IFACE="")
        for iface, addr, override, valid in (
            ("enp3s0", "192.168.75.1/24", "", False),
            ("usb0", "192.168.75.10/24", "", False),
            ("usb0", "192.168.75.1/16", "", False),
            ("enx001122334455", "192.168.75.1/24", "usb0", False),
            ("enx001122334455", "192.168.75.1/24", "", True),
        ):
            result = subprocess.run(
                ["./install_to_camera.sh"], input="\n", cwd=self.work,
                env=dict(env, IFACE=iface, ADDRESS=addr, DROPCAM_USB_IFACE=override),
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(result.returncode == 0, valid, result.stderr + result.stdout)
            self.assertEqual((self.work / "commands").exists(), valid)
            self.assertFalse((self.work / "sudo-used").exists())
            if valid:
                self.assertIn("HWVER_OK", (self.work / "commands").read_text())
                self.assertTrue((self.work / "reconnected").exists())
                self.assertIn("--bind 192.168.75.1 ", (self.work / "server").read_text())

    def test_networkmanager_requires_explicit_selection_and_profile_ownership(self):
        network = self.work / "network"
        shutil.copytree(REPO / "network", network)
        check = network / "host-usb.sh"
        check.write_text(check.read_text().replace("/sys/class/net", str(self.work / "net")))
        dev = self.work / "net" / "enxOther" / "device"
        dev.mkdir(parents=True)
        (dev / "subsystem").symlink_to("usb")
        (dev / "driver").symlink_to("cdc_ncm")
        self.stub("ip", 'case "$*" in *"route get"*) exit 1;; esac')
        self.stub("sudo", 'exec "$@"')
        self.stub("nmcli", """
            case "$*" in
                *RUNNING*) echo running ;;
                *NAME,UUID*) if [ "$OWNER" != new ]; then echo dropcam-enxOther:abc; fi ;;
                *connection.type*) echo 802-3-ethernet ;;
                *connection.interface-name*show*) echo "$OWNER" ;;
                *connection.uuid*) echo abc ;;
                *CARRIER*) echo off ;;
                "connection "*) echo "$*" >> mutations ;;
            esac
        """)
        mutations = self.work / "mutations"
        for iface, owner, expected in (("", "new", 0), ("enxOther", "eth0", 1),
                                       ("enxOther", "", 1), ("enxOther", "new", 0)):
            env = dict(os.environ, PATH=f"{self.work}:{os.environ['PATH']}",
                       DROPCAM_USB_IFACE=iface, OWNER=owner)
            result = subprocess.run([network / "setup-host-usb0.sh", "--auto"], cwd=self.work,
                                    env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, expected, result.stderr)
            if iface and owner == "new":
                self.assertIn("connection add type ethernet ifname enxOther", mutations.read_text())
            else:
                self.assertFalse(mutations.exists())
