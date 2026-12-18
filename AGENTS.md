# Working on Droprcam

## Project goals

Keep legacy Dropcams usable as local IP cameras without the Nest cloud. The immediate goal is reliable H.264 video at `rtsp://<camera-ip>/stream1` on the **Dropcam Pro hardware version 3**. Preserve the HTTP audio and hardware controls on port 8080 and the separate Dropcam HD profiles. Check `/mnt/dropcam/hwver` before changing sensor or GPIO settings. The Pro v3 uses the AR0330 sensor and WM8974 audio codec.

The deployed Pro v3 daemon serves `/stream1` from a single connection to the firmware's `tcp_stream_server` on loopback port 2000. It uses the encoder's 90 kHz timestamps. The sensor runs at 29.97 fps and the H.264 stream is 1920×1080 at about 14.5 fps with a 1 Mbit/s constant bitrate. At 1.5 Mbit/s and 29.97 fps, simultaneous USB and Wi-Fi clients could fill the RTSP write queue and lose frames. The Dropcam HD still uses the stock RTSP server.

On the Pro v3, keep the WM8974 hardware PCM at 48 kHz for both `/mic` and `/intercom`. ALSA converts to and from the HTTP format of 16 kHz mono S16_LE. Opening the hardware at 16 kHz switched its clock to 4.096 MHz and slowed native video capture to about 11 fps. Opening it at 48 kHz restored the 12.288 MHz clock and about 30 fps. Include an audio request during video checks to exercise this interaction.

## Build and deployment

Run `./setup.sh` from the repository root on Linux amd64 or arm64. It downloads **Go 1.20.14** into `.go1.20/` if needed, uses the committed module graph, and writes `./droprcam`. The Ambarella A5s runs Linux 2.6.38. Keep the camera target at `GOOS=linux GOARCH=arm GOARM=5` for software floating point, even when the build host is arm64.

To rebuild with the pinned toolchain already installed:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=5 ./.go1.20/bin/go build -ldflags="-s -w" -o droprcam .
```

For HD, `./setup.sh --hd` builds the daemon alone. The HD installer preserves the current boot hook, adds the daemon loop if needed and uses plain reboot.

On Pro v3, `./install_to_camera.sh` installs the binary at `/root/droprcam`, a rendered copy of the [Dropcam-Rooter hook at 7814ca4](https://github.com/lispmeister/Dropcam-Rooter/blob/7814ca4d1ea9ea0a68e8f2a9ca71e29d9101cc81/ie_auto.sh) from `../Dropcam-Rooter/ie_auto.sh` at `/mnt/dropcam/ie_auto.sh`, and the NTP service at `/etc/init.d/S99dropcam-time`. It checks the time script's SHA-256 before replacing it and reboots the camera. Preserve the boot hook's Wi-Fi recovery, watchdog, and daemon restart loop. The post-reboot check requires a new boot ID from `/health` on port 8080. The optional USB syslog receiver is installed separately on the host as described in the installation guide. Verify video and NTP separately. See [the installation guide](wiki/HOWTO.md) and [the HTTP API](wiki/api.md).

### SSH server

The default and `--build-only` modes run `ssh/build-dropbear.sh` with the ARM soft-float GCC cross toolchain. It verifies the pinned sources for Dropbear 2026.94 and musl 1.2.6 and writes `build/ssh/dropbearmulti`. Keep the static ARMv5TE build and the `openpty` configure check for interactive shells on Linux 2.6.38.

The installer authorizes the operator’s Ed25519 or RSA public key (`DROPRCAM_SSH_PUBKEY` overrides the default) and preserves previously authorized keys. The boot hook starts `/usr/local/bin/dropbearmulti` on port 22 with the camera’s persistent Ed25519 key. Verify the fingerprint for each camera over USB when rotating identities. The installer tests public-key login after reboot before replacing the old `/sbin/dropbear` and `/bin/dropbearkey` with symlinks. When switching SSH during a stream soak, keep a separate USB management session open, test the new identity first, and restart only the SSH listener.

## Network on this rig

| Connection | Server | Camera | Use |
|---|---|---|---|
| Wi-Fi (`wlan0`) | `192.168.1.78` at last check | `192.168.1.58` at last check | Normal LAN playback. Addresses are DHCP-assigned. |
| USB Ethernet (`usb0`) | `192.168.75.1/24` | `192.168.75.2/24` | Direct management, isolated video checks, and syslog forwarding. |

`./setup.sh` and `./install_to_camera.sh` reuse a verified USB route or provision a persistent NetworkManager profile `dropcam-<interface>` with no default gateway when an attached USB gadget is explicitly selected with `DROPCAM_USB_IFACE`. The host interface can be renamed. Use `./setup.sh --build-only` for cross-compilation alone. The installer preserves a sibling boot hook that already handles USB gadget recovery and adds [the camera USB setup](network/camera-usb0.sh) for older hooks. Before attributing a dropout to the camera, run `ip route get 192.168.75.2` on the server. Expect `dev usb0 src 192.168.75.1`. A `169.254.x.x` address alone leaves the camera subnet unreachable over USB. Open the camera shell with `ssh root@192.168.75.2`. For USB recovery, use `telnet 192.168.75.2`. The built `build/usb-telnet` helper binds TCP/23 to the Linux device `usb0` and that IPv4 address before passing connections to BusyBox. Preserve both bindings when changing the boot hook. Verify a USB shell, refusal on Wi-Fi port 23, and working Wi-Fi SSH after networking changes.

The stock server has closed TCP streams at about 65 seconds while the camera remained reachable over USB. When validating a fix, decode beyond that interval, check that the frame count advances, and look for decoder errors or early EOF. Compare TCP and UDP over USB first, then repeat on Wi-Fi. Record any concurrent viewers. For example, run this on the server:

```sh
timeout 160 ffmpeg -nostdin -hide_banner -stats -rtsp_transport tcp \
  -i rtsp://192.168.75.2/stream1 -map 0:v:0 -an -t 120 -f null -
```

Check that FFmpeg reaches two minutes of **video time**. It can exit successfully after an early EOF. On this rig, TCP over Wi-Fi and USB decoded for two minutes with a second viewer connected. USB UDP also passed. Wi-Fi UDP showed packet loss during a two-viewer run, so use TCP for routine Wi-Fi playback.

## Logs

`./setup.sh` prompts for the NTP peer and UDP syslog receiver. The installer deploys these as `NTP_SERVER` and `SYSLOG_SERVER` in `/etc/droprcam-servers.conf`. The rig uses `192.168.1.22` for NTP and `192.168.75.1:1514` for syslog. On the camera, `/usr/bin/bootstrap.sh` starts BusyBox `syslogd` with full remote forwarding and a 4 KiB local RAM buffer for errors and higher priorities (`logread -f`), and starts `klogd`. `camera_log.go` routes daemon and native media output through `logger`. Look for `kernel`, `droprcam`, and `dropcam-media` inside the received messages.

The camera keeps UTC. On this rig, [/etc/init.d/S99dropcam-time](logging/S99dropcam-time) starts BusyBox `ntpd` against the local stratum-1 source `192.168.1.22` once the LAN route is available. The NTP callback saves synchronized time to `/dev/rtc0` for the next boot. Check `date -u`, `cat /proc/driver/rtc`, and `pidof ntpd` on the camera. The server journal displays the host's local time by default. To compare it directly with camera UTC, run `journalctl --utc -t dropcam`.

On the server, `dropcam-syslog.socket` listens on UDP `192.168.75.1:1514` and activates `dropcam-syslog.service`. The [receiver and systemd units](logging/) accept records from `192.168.75.2`. Use either view:

```sh
journalctl -f -t dropcam               # Live server journal
sudo tail -F /var/log/dropcam/camera.log  # Persistent archive, follows rotation
```

The server journal is volatile. The archive retains one active file and four backups of about 8 MiB each. Use the archive's leading UTC receive timestamp for historical records from before time sync, when the camera reported 2004. To check forwarding end to end, run `logger -t dropcam-check usb-log-test` in the camera shell and look for the marker in both server views.
