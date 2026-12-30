# Dropcam audio

| Board | ALSA codec | Configuration used by Droprcam |
|---|---|---|
| HD, hardware versions 1 and 2 | AK4642 | Selects both microphone inputs and enables the speaker and automatic level control. |
| Pro, hardware version 3 | WM8974 | Routes MicP and MicN through the capture PGA and routes PCM to the mono speaker output. The hardware PCM runs at 48 kHz. |

Droprcam configures the mixer at startup. Check `cat /mnt/dropcam/hwver` before using board-specific commands. Run `amixer scontrols` to list the controls available on the camera. The exact mixer settings for each board are in [hardware.go](../hardware.go).

## Microphone and intercom

Use `GET /mic` to listen and `POST /intercom` to send audio to the speaker. Both use port 8080, independently of RTSP video. The Pro v3 HTTP format is raw signed 16-bit little-endian PCM, 16 kHz, mono. Example client commands are in the [HTTP API reference](api.md).

## Local diagnostics on Pro v3

The audio and video hardware interact on this board. Opening the WM8974 directly at 16 kHz switched its clock to 4.096 MHz and slowed native video capture. At 48 kHz the codec clock runs at 12.288 MHz. The daemon creates the ALSA device `droprcam` in `/tmp/droprcam-pcm.conf` so clients can use 16 kHz while the hardware stays at 48 kHz.

To record two seconds and play the sample back, run these commands in the Pro v3 camera shell after the daemon starts. Playback sends the recorded sound to the camera speaker.

```sh
export ALSA_CONFIG_PATH=/tmp/droprcam-pcm.conf
arecord -D droprcam -t raw -f S16_LE -r 16000 -c 1 -d 2 /tmp/dropcam-mic.raw
aplay -D droprcam -t raw -f S16_LE -r 16000 -c 1 /tmp/dropcam-mic.raw
```

Use a regular file in `/tmp` as the recording destination. The firmware's `arecord` can replace an existing output pathname, including a device node. To check for an audio-related video regression, open `/mic` during the two-minute decode in the [installation guide](HOWTO.md) and watch the video frame count.
