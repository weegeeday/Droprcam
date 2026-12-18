# Changelog

## Unreleased

- Finish the active IR pulse and deassert the strobe before supervised or signal-driven shutdown.
- Require explicit host interface selection before writing NetworkManager profiles. Revalidate USB routing after reboot.
- Check complete HD startup blocks before replacing the daemon. Ambiguous custom hooks stop the installation.
- Synchronize RTSP rollover and recovery tests with actual publisher reads.

- Serialize camera controls and return HTTP 500 on write errors. Pro restores night vision and LED settings across daemon restarts within the same boot.
- Accept renamed host USB gadgets after checking the route and address. Leave existing working connections alone.
- Reject ambiguous supervisors and keep rolling back all destinations even when cleanup fails.

- A hardware read failure stops installation and daemon startup. A successful reboot now requires a changed Linux boot ID from `/health`.
- The Pro installer adds the supervisor when rendering the shared hook. It stages and verifies all downloads, publishes backups atomically and rolls back replacements on a handled failure.
- Pro streaming detects stalled picture timestamps and listener failures, refreshes H.264 parameters at keyframes and serializes UDP setup only for viewers sharing an IP address. Fatal Pro errors reach the local error log. The soak test flags invalid media timestamps.
- Pro rejects unsupported LED effects. HD retains white.

- Added `./setup.sh --hd` for a daemon-only build. Both build paths use the committed Go module files.
- The HD installer now checks for an existing HD startup loop instead of searching the boot hook for any mention of `droprcam`. Earlier shared Dropcam-Rooter hooks mention the daemon inside a Pro-only block that never runs on HD. The installer preserves that block, appends the HD loop once and uses plain `reboot`. It also preserves the earlier unconditional startup block on cameras that already have it.
- The installer waits for a Telnet prompt and a confirmed hardware probe before making changes. A missing response stops installation. Only hardware version 3 selects Pro v3. Other reported values, including an empty value, use the HD path.
- The temporary server exposes only staged files on the selected interface. The HD installer checks the downloaded binary size before replacement. Pro v3 verifies the daemon’s SHA-256 and installs key-only SSH, USB-only Telnet, a replacement boot hook, syslog and NTP settings, then uses `reboot -f`.
- On the HD profile, hardware initialization matches upstream again. The separate `load_ucode` call runs, a failing `init.sh` is only a warning, and `image_server` is started. Syslog logging, the Pro RTSP publisher, and exiting when the publisher fails apply only to the Pro v3.
- Pro v3 has been tested on hardware. Dropcam HD behavior was checked by comparing the code with upstream and by host tests, not on an HD camera.

## v0.1.0 (2026-12-07)

First release of the fork, based on `weegeeday/Droprcam` at commit `8554eb5`. [Full comparison with the fork point](https://github.com/lispmeister/Droprcam/compare/8554eb50acf92164862da34c5bcd588ec3961848...v0.1.0)

### Camera and streaming

- Droprcam reads `/mnt/dropcam/hwver` at startup. The Pro v3 profile selects the AR0330 sensor, WM8974 mixer, and board-specific pins for the status LEDs and IR-cut filter. HD v1 and v2 retain their OV9710 sensor, AK4642 mixer, and stock 720p RTSP server. [GPIO reference](wiki/gpios.md)
- Pro v3 serves native 1920×1080 H.264 at `/stream1` over RTSP/TCP or UDP. One connection to the firmware encoder at `127.0.0.1:2000` supplies all viewers. The sensor runs at 29.97 fps and the encoder delivers about 14.5 fps at 1 Mbit/s to support simultaneous USB and Wi-Fi playback.
- The Pro publisher waits for H.264 parameter sets and a keyframe before advertising the stream. If the encoder disconnects or supplies no playable picture for ten seconds, the daemon exits so the boot supervisor can restart it. Startup clears leftover media workers and reuses the initialized sensor and DSP across daemon restarts. Repeated RTSP write errors are counted and logged at most once every five seconds.
- Fixed the large backward playback-time jump seen during long captures. The Pro publisher extends the firmware’s 90 kHz timestamps across each 30-bit boundary (about 3 h 19 min), preserving frame reordering and normal 32-bit RTP wraparound.
- Fixed a Pro v3 slowdown when using the microphone or intercom. The WM8974 now stays at 48 kHz while ALSA converts to the HTTP format of 16 kHz, mono, signed 16-bit PCM. Playback and capture processes follow the lifetime of the HTTP request. [Audio guide](wiki/audio.md)

### Build and installation

- `setup.sh` selects Go 1.20.14 for Linux amd64 or arm64 build hosts and cross-compiles for the camera’s ARM soft-float target (`GOARM=5`) on Linux 2.6.38. It also builds the static SSH server and USB recovery listener from checksum-pinned Dropbear 2026.94 and musl 1.2.6 sources. Use `--build-only` to skip host network setup and server prompts.
- The installer now deploys the patched `ie_auto.sh` from the sibling Dropcam-Rooter checkout alongside the daemon. It checks the hook for Wi-Fi recovery and daemon startup, keeps the provisioning shell open until commands finish, and verifies the boot and service files before installing them.
- Repeat installs default to USB. An older camera with Wi-Fi Telnet can use the LAN for the initial upgrade. The installer uses BusyBox `reboot -f` to work around a crash in plain `reboot`, then verifies HTTP on port 8080, root SSH login, and the sole USB Telnet listener. [Installation guide](wiki/HOWTO.md)

### Networking, time, and logs

- Setup and installation provision the host’s persistent NetworkManager profile `dropcam-usb0` at `192.168.75.1/24`, with no default gateway. The camera boot hook brings up USB Ethernet at `192.168.75.2/24` and recovers it after USB gadget changes. Wi-Fi remains available for LAN playback.
- Setup prompts for the NTP peer and UDP syslog receiver, saves the choices for repeat installs, and deploys them to `/etc/droprcam-servers.conf`. The rig defaults are `192.168.1.22` for time and `192.168.75.1:1514` for logs.
- The camera starts BusyBox `ntpd` during boot and writes synchronized UTC to the hardware clock so the next boot starts with a usable time.
- Kernel, daemon, and native media logs are available in the camera’s RAM log and forwarded to the configured receiver. The optional systemd receiver on the USB host accepts the camera’s datagrams, publishes them under the journal tag `dropcam`, and timestamps the rotating archive at `/var/log/dropcam/camera.log` in UTC. It retains four backups of about 8 MiB each. [USB syslog guide](wiki/HOWTO.md#receive-syslog-over-usb)

### Remote access

- SSH on port 22 uses Dropbear 2026.94 with a persistent Ed25519 host key generated on each camera. Root login requires a public key, and TCP forwarding is disabled. The installer prints the host fingerprint, verifies login against that key after reboot, then replaces the legacy SSH executables.
- The installer accepts Ed25519 operator keys or RSA keys of at least 2048 bits. It preserves existing authorizations and key restrictions on reinstall and enforces root ownership and modes `0700` on `/root/.ssh` and `0600` on `authorized_keys`. [Root access instructions](README.md#root-access)
- Passwordless recovery Telnet binds exclusively to the camera’s `usb0` device at `192.168.75.2:23`. The listener recovers when the gadget is recreated. Wi-Fi management uses SSH.

### Testing and documentation

- Added an FFmpeg soak monitor that records decoded frames, elapsed media time, warnings, timestamp jumps, reconnects, and USB camera logs. On interruption it checks reachability over Wi-Fi and USB. Early exits, stalls, and timestamp jumps count against the verdict even if playback resumes. Missing USB log coverage can make a run inconclusive. [Soak test guide](wiki/HOWTO.md#eight-hour-wi-fi-stability-test)
- Added a Pro v3 hardware smoke test that decodes simultaneous USB and Wi-Fi streams while exercising both microphone and intercom. It checks frame progress and verifies that the camera and daemon stayed up. [Regression and hardware tests](wiki/HOWTO.md#regression-tests)
- Added Go regression tests for encoder framing, timestamp rollover, multiple RTSP viewers, and encoder failure and recovery. Python tests cover boot-hook preparation and monitoring verdicts. Isolated Linux tests exercise SSH provisioning, key preservation, and USB-only Telnet binding and recovery. GitHub Actions runs the host suites, the Go race detector, and an ARM soft-float cross-build on pushes to `main` and on pull requests. [CI workflow](.github/workflows/tests.yml)
- Updated the README and wiki with board profiles, build and installation steps, SSH keys and root passwords, HTTP controls, audio formats, GPIO assignments, and verification procedures. Added project notes for the camera rig and README badges for CI, releases, license, Go, and the changelog. [Project notes](AGENTS.md) · [HTTP API](wiki/api.md)
