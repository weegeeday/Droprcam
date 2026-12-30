# Droprcam

[![CI](https://github.com/weegeeday/Droprcam/actions/workflows/tests.yml/badge.svg?branch=main)](https://github.com/weegeeday/Droprcam/actions/workflows/tests.yml)
[![Latest release](https://img.shields.io/github/v/release/weegeeday/Droprcam)](https://github.com/weegeeday/Droprcam/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Go 1.20.14](https://img.shields.io/badge/Go-1.20.14-00ADD8?logo=go&logoColor=white)](setup.sh)
[![Changelog](https://img.shields.io/badge/changelog-Keep%20a%20Changelog-orange)](CHANGELOG.md)

Droprcam turns a rooted legacy Dropcam into a local IP camera. It serves H.264 video at `rtsp://<camera-ip>/stream1` and provides microphone audio, speaker playback, night vision, and LED controls over HTTP on port 8080. The boot hook starts Droprcam in place of the Nest cloud client.

| Camera profile | Sensor and codec | Video |
|---|---|---|
| Dropcam Pro, hardware version 3 | AR0330 and WM8974 | 1920×1080 at about 14.5 fps, 1 Mbit/s constant bitrate. Droprcam shares the firmware encoder output across RTSP viewers. |
| Dropcam HD, hardware versions 1 and 2 | OV9710 and AK4642 | 1280×720 using the stock RTSP server. |

Check `cat /mnt/dropcam/hwver` on the camera to identify the board. The Pro v3 profile has been tested with simultaneous USB and Wi-Fi viewers. Use RTSP over TCP for Wi-Fi playback.

## Build and install

Use a Linux amd64 or arm64 host and a camera rooted with [Dropcam-Rooter](https://github.com/weegeeday/Dropcam-Rooter) with working Telnet access. The installer uses `ip`, `telnet`, `curl`, Python 3 and standard GNU utilities. Use a trusted network for installation.

### Dropcam HD

From the repository root, run

```sh
./setup.sh --hd
./install_to_camera.sh
```

The HD build skips the SSH toolchain, server prompts and host network setup. The HD installer keeps the existing boot hook, adds the daemon loop once, and uses plain `reboot`. The firmware continues to serve RTSP. HD keeps its existing remote access settings, which can include a passwordless Telnet shell.

### Dropcam Pro v3

Clone [Dropcam-Rooter](https://github.com/weegeeday/Dropcam-Rooter) alongside this repository so that [`../Dropcam-Rooter/ie_auto.sh`](https://github.com/weegeeday/Dropcam-Rooter/blob/main/ie_auto.sh) is present. Install the ARM soft-float cross compiler and build tools (on Debian, `sudo apt install build-essential gcc-arm-linux-gnueabi curl bzip2 openssh-client`). Have an SSH public key and its matching private key or agent available. From the repository root, run

```sh
./setup.sh
./install_to_camera.sh
```

Setup downloads Go 1.20.14 if needed and cross-compiles for the Ambarella A5s running Linux 2.6.38 with `GOARCH=arm GOARM=5`. It prompts for the NTP server and UDP syslog receiver and remembers your choices. The built-in defaults are `192.168.1.22` (NTP) and `192.168.75.1:1514` (USB syslog); adjust them for your network. Setup also fetches and verifies pinned Dropbear 2026.94 and musl 1.2.6 sources and builds a static SSH server for the original kernel. For compilation alone, run `./setup.sh --build-only`.

The installer reads `/mnt/dropcam/hwver` over Telnet. Only version 3 selects the Pro installer. An empty or unrecognized version selects the HD path. A failed read stops installation before any files are transferred. The daemon also stops before initializing GPIOs if the hardware version cannot be read. After reboot, both installers require a new boot ID from the Droprcam health endpoint.

The installer uses USB Telnet at `192.168.75.2` by default, deploys the daemon and boot configuration, and reboots the camera. Use USB for repeat installations. An older boot hook that still exposes Telnet on Wi-Fi can use the LAN for the initial upgrade. The direct USB link uses `192.168.75.1/24` on the host and `192.168.75.2/24` on the camera. Setup reuses a verified USB gadget route, including on renamed adapters. NetworkManager profile changes require explicit host interface selection through `DROPCAM_USB_IFACE`. Without it setup leaves host networking untouched. The installer rechecks the USB route after reboot. Log in with `ssh root@192.168.75.2` over USB or use the camera’s Wi-Fi address. Port 22 uses a per-camera Ed25519 host key and public-key login. The installer prints the fingerprint. See the [installation and verification guide](wiki/HOWTO.md).

## Root access

### Set the root password over USB Telnet

This section describes a camera installed with the Pro v3 installer.

Connect the camera by USB and run `telnet 192.168.75.2` on the host. The camera accepts port 23 only on its `usb0` interface. Wi-Fi clients use `ssh root@<camera-wifi-ip>` on port 22. At the USB Telnet shell, run

```sh
passwd root
```

Enter the new password twice when prompted. USB Telnet carries cleartext and opens a root shell directly, including after you set a password. Keep the USB link private. Wi-Fi SSH requires an authorized key.

### Authorize an SSH key for root

The installer creates `/root/.ssh` and touches `/root/.ssh/authorized_keys`, sets root ownership and modes `0700` and `0600` respectively, and preserves existing keys. It adds the host's `~/.ssh/id_ed25519.pub` by default, falling back to `~/.ssh/id_rsa.pub`. To select a different key during installation, run `DROPRCAM_SSH_PUBKEY=/path/to/operator.pub ./install_to_camera.sh`.

To add another operator manually, run `cat ~/.ssh/id_ed25519.pub` on **that operator's host** and copy the entire public-key line. In the **camera's USB Telnet shell**, run

```sh
umask 077
mkdir -p /root/.ssh
touch /root/.ssh/authorized_keys
chown 0:0 /root/.ssh /root/.ssh/authorized_keys
chmod 700 /root/.ssh
chmod 600 /root/.ssh/authorized_keys
cat >> /root/.ssh/authorized_keys
```

Press Enter to start a fresh line, paste the public key on one line, press Enter, then press Ctrl-D to finish. Keep the Telnet shell open and test from the operator's host in a second terminal. On first login, compare the camera's host fingerprint with the one printed by the installer.

```sh
ssh -o IdentitiesOnly=yes -i ~/.ssh/id_ed25519 root@192.168.75.2 'id -u'
```

A successful root login prints `0`. The new key takes effect immediately.

## Use the camera

For playback over the direct USB link, run:

```sh
ffplay -rtsp_transport tcp rtsp://192.168.75.2/stream1
```

For LAN playback, substitute the camera's Wi-Fi address. Microphone and intercom audio use separate HTTP endpoints. On Pro v3, the hardware stays at 48 kHz while ALSA converts the HTTP audio to 16 kHz mono. See the [HTTP API](wiki/api.md), [audio guide](wiki/audio.md), and [GPIO reference](wiki/gpios.md).

For Home Assistant, see the [Droprcam integration](https://github.com/weegeeday/Droprcam-HACS). For build settings, logging, and stream regression checks, see the [project notes](AGENTS.md).

## Credits

*   **[lispmeister](https://github.com/lispmeister)** — Contributed Dropcam Pro v3 hardware support, multi-client RTSP streaming, SSH, USB networking, logging, and deployment tooling.
