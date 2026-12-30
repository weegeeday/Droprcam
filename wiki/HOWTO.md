# How To Install Droprcam (with dropcam-rooter)

This guide assumes your camera has already been successfully rooted using [Dropcam-Rooter](https://github.com/weegeeday/Dropcam-Rooter), meaning you have telnet access and the `ie_auto.sh` script is running on boot to keep the camera alive on your Wi-Fi network.

By default, `dropcam-rooter` bind-mounts a dummy script over the stock Nest `connect` binary so the Nest client cannot start. The patched `ie_auto.sh` also wraps `wpa_supplicant` and keeps `wlan0` up. Droprcam starts from its own background loop at the end of that file. Leave the Wi-Fi blocks and the dummy `connect` block alone.

## Dropcam HD installation

Run `./setup.sh --hd` and `./install_to_camera.sh` from the Droprcam checkout. The installer reads the camera hardware version before transferring files. For HD it serves only the daemon, preserves the existing boot hook, adds the HD startup loop if needed, and issues a plain reboot. Existing Telnet and SSH settings remain in effect. Keep the camera on a trusted network.

The remaining installation and remote access instructions apply to hardware version 3 only.

## Automated Pro v3 installation

We have provided a fully automated network installer that handles transferring the binary and patching the boot sequence for you.

1. On a Linux amd64 or arm64 host, open the repository root. Clone [Dropcam-Rooter](https://github.com/weegeeday/Dropcam-Rooter) alongside this repository so that [`../Dropcam-Rooter/ie_auto.sh`](https://github.com/weegeeday/Dropcam-Rooter/blob/main/ie_auto.sh) is present.
2. Run `./setup.sh` to choose the camera's time server and log server, prepare USB Ethernet, and build Droprcam and Dropbear. On Debian, install `build-essential gcc-arm-linux-gnueabi curl bzip2 openssh-client` for the SSH build. Enter an IPv4 address or DNS hostname for NTP. For UDP syslog, enter a host with an optional port. A bare host uses port 514. Press Enter to accept the displayed values. The built-in first-run defaults are `192.168.1.22` (NTP) and `192.168.75.1:1514` (USB syslog); adjust them for your network. For compilation alone, use `./setup.sh --build-only`.
3. Have the matching private key available locally or in your SSH agent for the post-reboot login test. The installer takes the first available public key from `~/.ssh/id_ed25519.pub` and `~/.ssh/id_rsa.pub`. To select another, export `DROPRCAM_SSH_PUBKEY=/path/to/operator.pub`. Use Ed25519 or RSA of at least 2048 bits. Run the installation script
   ```bash
   ./install_to_camera.sh
   ```
4. Press Enter for direct USB installation at `192.168.75.2`. Use this path for repeat installations. If an older rooted camera still presents a USB setup disk and its legacy boot hook exposes Wi-Fi Telnet, its LAN address can be used once to install the USB recovery listener.

An existing direct USB route with the exact host address `192.168.75.1/24` is reused. The host interface can be renamed. NetworkManager profile changes require `DROPCAM_USB_IFACE` to identify a connected host gadget. Setup leaves existing profiles assigned to other adapters untouched. A selected gadget uses a persistent `dropcam-<interface>` profile without a default gateway. A temporary host address may disappear when the gadget resets. The post-reboot check waits for a verified direct route to return. With other network managers, configure the address before deploying. The installer refuses a default-route interface or an address conflict.

Setup saves your answers in the checkout's ignored `.droprcam-servers.json`. The installer reuses them, or prompts if you skipped setup. To change destinations, rerun setup and install again. The chosen log server must already accept UDP syslog on the selected port.

The installer performs these steps.

* Spin up a temporary local HTTP server.
* Connect to your camera via Telnet and keep that session open until the transfer finishes.
* Download all payloads to private RAM storage. Check their SHA-256 digests, prepare the SSH key and syslog configuration, then verify every replacement on its destination filesystem before switching files.
* Install the patched `Dropcam-Rooter/ie_auto.sh`. That file still has the `wpa_supplicant` `-W` wrapper, the dummy `connect` bind-mount, and the `wlan0` watchdog. It starts `/root/droprcam` in a separate background loop.
* Install the USB-only Telnet listener and replace the legacy Telnet startup in the boot hook. The USB setup brings up the Ethernet gadget at `192.168.75.2/24` and retries during the first minute while the firmware initializes its USB setup disk.
* Save the previous boot script as `/mnt/dropcam/ie_auto.sh.pre-droprcam` the first time.
* Install the selected endpoints in `/etc/droprcam-servers.conf`. BusyBox NTP synchronizes UTC and updates the hardware clock. The firmware's syslog startup forwards to the selected receiver and keeps only errors and higher priorities in a 4 KiB local RAM log.
* Install the static Dropbear 2026.94 server and key generator, authorize the selected public key, and print the camera’s Ed25519 host fingerprint.
* Reboot, verify a root SSH login on port 22 against that identity, then replace the old server and key generator with links to the new executable.

### SSH login and host identity

Use `ssh root@192.168.75.2` over USB or `ssh root@<wifi-address>` on the LAN. The server requires public-key authentication and disables local and remote TCP forwarding. Telnet is a passwordless root recovery shell available over the direct USB cable at `192.168.75.2:23`. Its listening socket is bound to the Linux interface `usb0` as well as that IPv4 address. Connections that arrive over Wi-Fi are refused, including ones directed to the USB address. The listener waits for USB at startup and rebinds if the firmware recreates the gadget.

The installer generates a fixed-length 256-bit Ed25519 host key on the camera at `/mnt/dropcam/dropbear_ed25519_host_key` and reuses it on reinstall. The camera offers only that identity on port 22. Existing operator keys and their restrictions are preserved in `/root/.ssh/authorized_keys`. The previous 2014 server used an RSA host key and required SHA-1 compatibility options on modern OpenSSH.

On another client, compare the SSH prompt with the fingerprint printed during trusted provisioning. If the client already pins the old identity, get the new **public** key through a trusted camera shell over direct USB:

```sh
/bin/dropbearkey -y -f /mnt/dropcam/dropbear_ed25519_host_key
```

Add the verified public key to the client’s `~/.ssh/known_hosts` as `<camera-ip> ssh-ed25519 <base64-key>` (for example, `<camera-wifi-ip>,192.168.75.2` to cover both Wi-Fi and USB). Remove any obsolete entry for the verified old key. Each camera has its own fingerprint.

## Failed installations

The installer saves the original boot and syslog scripts under the names `/mnt/dropcam/ie_auto.sh.pre-droprcam` and `/usr/bin/bootstrap.sh.pre-droprcam-syslog`. It keeps temporary links to the old files until the replacements have been written and synced. A failed replacement triggers rollback. This cannot guarantee recovery from power loss or a kernel crash.

If confirmation is lost, keep power connected and inspect the files and any rollback messages over USB before rebooting or retrying. Do not copy the raw Rooter hook onto an installed camera. The installer renders the Pro restart loop and access settings into the managed copy.

## Verification

On the host, run `ip -4 route get 192.168.75.2`. Expect `dev <host-interface> src 192.168.75.1`. On the camera, `ip route get 192.168.75.1` should show `dev usb0 src 192.168.75.2`. This link carries direct management, video, and syslog to the host.

Check the recovery shell with `telnet 192.168.75.2` from the USB host. Over Wi-Fi, `telnet <camera-wifi-ip> 23` should fail while `ssh root@<camera-wifi-ip>` succeeds. On the camera, `netstat -lnt` should show a single port 23 listener at `192.168.75.2:23`.

After Wi-Fi obtains a lease, check `pidof ntpd`, `date -u`, and `cat /proc/driver/rtc` in the camera shell. A `dropcam-time` syslog message records when the service saves synchronized time to the RTC.

After reboot, the installer checks for a new boot ID from the Droprcam health endpoint on port 8080 and that `usb-telnet` owns the only port 23 listener, at `192.168.75.2:23`. A wildcard listener or a standalone `telnetd` fails the check. On the host, decode two minutes of H.264 to check playback beyond the stock server's observed 65-second disconnect. For Wi-Fi, substitute the camera's DHCP address.

```sh
timeout 160 ffmpeg -nostdin -hide_banner -stats -rtsp_transport tcp \
  -i rtsp://192.168.75.2/stream1 -map 0:v:0 -an -t 120 -f null -
```

Look for two full minutes of **video time**, an advancing frame count, and no decode errors. An early EOF can also produce a successful exit code. The [audio guide](audio.md) explains how to check the microphone while video is running.

## Receive syslog over USB

If the host is the selected log server, the supplied systemd socket and receiver can accept UDP on `192.168.75.1:1514` from the camera at `192.168.75.2`. To install them on that host, run the following from the repository root:

```sh
sudo install -D -m 0644 logging/dropcam-syslog.py /usr/local/libexec/dropcam-syslog.py
sudo install -m 0644 logging/dropcam-syslog.{socket,service} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now dropcam-syslog.socket
```

Run `logger -t dropcam-check usb-log-test` in the camera shell. On the host, use `journalctl --utc -f -t dropcam` for live messages or `sudo tail -F /var/log/dropcam/camera.log` for the rotating archive. On the camera, `logread -f` shows only errors and higher priorities from the 4 KiB RAM log. If you chose a different receiver during setup, check for the test message there.

## Eight-hour Wi-Fi stability test

Keep your usual viewer connected. On the host, the soak monitor opens one additional RTSP/TCP connection to the camera's Wi-Fi address, decodes video to a null output, and follows the `dropcam` journal received over USB. Results use host UTC. It stores frame counts, media timestamps, FFmpeg warnings, interruption events, and camera logs. It discards the video.

For a run that survives logout, use the host's systemd user manager with lingering enabled. Check with `loginctl show-user "$USER" -p Linger`. From the repository root:

```sh
run=dropcam-soak-$(date -u +%Y%m%dT%H%M%SZ)
out="$HOME/.local/state/droprcam/$run"
systemd-run --user --unit="$run" --property=RuntimeMaxSec=8h5min \
  /usr/bin/python3 "$PWD/tools/stream-soak.py" --camera <camera-wifi-ip> \
  --usb-camera 192.168.75.2 --seconds 28800 --output "$out"
printf 'Results: %s\n' "$out"
```

The monitor prefers `~/.local/opt/droprcam-ffmpeg/bin/ffmpeg` when installed and otherwise looks up `ffmpeg` on PATH. Use `--ffmpeg /usr/bin/ffmpeg` to compare with the distribution build. The start event and summary record the executable and version.

During the run, use `tail -f "$out/events.jsonl"`. Afterward, read `"$out/summary.json"` and compare the UTC times of interruptions against `"$out/camera.log"`. Early EOF or 15 seconds without advancing decoded frames triggers Wi-Fi and USB port-8080 checks, followed by a reconnect attempt. Each interruption stays in the result even if playback recovers.

For the Pro v3 profile, a pass requires a continuous session with no FFmpeg warnings, timestamp jumps, malformed frame counts or observed daemon starts, at least 98% of the requested media time (with a five-second startup allowance for short runs), and at least 13 decoded frames per wall-clock second. Each sample records raw media time. Backward jumps and forward jumps exceeding the elapsed interval by over five seconds get their own `timestamp_jump` event and contribute zero to decoded duration. Gaps over 90 seconds in otherwise clean USB telemetry make the result inconclusive. Each run uses a new directory.

In the December 6 soak, frames continued while FFmpeg's media time jumped by an extra three 30-bit periods, then moved backward by a full 32-bit RTP period. The Pro publisher now extends the low 30 bits of the native 90 kHz timestamp from one access unit to the next. A 30-bit period lasts about 3 h 19 min. A short playback check exercises the decoder, while the eight-hour run covers repeated native clock rollovers.

## Regression tests

From the repository root, run the Go tests with Go 1.20.14 and the Python tests with Python 3.9 or later. These use a simulated firmware encoder, local RTSP clients, and temporary files. The GitHub Actions regression workflow runs them on every pull request, adds the Go race detector on amd64, and cross-builds the soft-float ARM daemon.

```sh
./.go1.20/bin/go test -count=1 ./...
python3 -m unittest discover -s tools -p 'test_*.py' -v
```

On a Debian or Ubuntu Linux host, the installer and network tests also require `bubblewrap`, `dropbear-bin`, `openssh-client`, `iproute2`, `util-linux`, a C compiler, and root access for disposable namespaces. The installer test uses a temporary camera filesystem and native Dropbear tools. The network test runs the production USB listener on virtual USB and Wi-Fi links, substitutes a marker for its Telnet shell, and uses real SSH logins as routing controls.

```sh
sudo tests/test-install.sh
sudo tests/test-usb-network.sh
```

For the **Pro v3 hardware smoke test**, run the following from the USB-connected host with the camera's SSH key already trusted. It opens two RTSP/TCP viewers for just over two minutes. Run it between soaks so that viewer counts stay comparable.

```sh
python3 tools/pro-smoke.py --wifi <camera-wifi-ip> --usb 192.168.75.2
```

Both viewers must decode 1920×1080 with at least 120 seconds between the first and last picture timestamps and at least 13 frames per wall-clock second. The test reads microphone PCM and posts 100 ms of silence to the intercom while both viewers are active. It fails on decoder warnings, early EOF, repeated or backward picture timestamps after startup, forward timestamp gaps over one second, or a changed daemon or boot identity. Use `--ffmpeg /path/to/ffmpeg` to select the decoder. Keep the 8½-hour soak for longer-term stability.
