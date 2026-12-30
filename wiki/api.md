# Droprcam HTTP API

Use `http://<camera-ip>:8080` over Wi-Fi or direct USB Ethernet. Video has its own endpoint at `rtsp://<camera-ip>/stream1`. The examples below use the USB camera address.

| Method | Path | Action or response |
|---|---|---|
| GET | `/health` | Returns `droprcam <Linux boot UUID>` as plain text. |
| GET | `/night_vision/on` | Moves the IR cut filter out and enables the IR LED ring. |
| GET | `/night_vision/off` | Moves the filter in and disables the ring. |
| GET | `/led/{color}` | Sets the status LED using the selected board's GPIO map. Color names are `blue`, `yellow`, `red`, and (HD only) `white`. Unsupported colors return HTTP 400. Use `off` to clear the channels. |
| GET | `/mic` | Streams microphone audio as `application/octet-stream` until the client disconnects. |
| POST | `/intercom` | Plays audio from the request body and returns JSON when playback completes. Other methods return HTTP 405. |

Control requests run one at a time. HTTP 500 means a control write or state save failed. A partial hardware transition is possible. Pro v3 restores the last saved LED and night settings after a daemon restart. A cold boot still selects day mode and blue. Night vision is manually controlled. The LED's visible color can vary by board. For example, a successful `GET /night_vision/on` returns HTTP 200 and `{"status":"ok","message":"Night vision enabled"}`. See the [GPIO mapping](gpios.md).

## Audio examples

On Pro v3, the HTTP payload for both audio endpoints is raw signed 16-bit little-endian PCM at 16 kHz, mono. To listen on a Linux host with ALSA, run:

```sh
curl -fsS http://192.168.75.2:8080/mic | aplay -t raw -f S16_LE -r 16000 -c 1
```

To play a file already encoded in that format through the camera speaker, run:

```sh
curl --data-binary @audio_file.raw http://192.168.75.2:8080/intercom
```

Successful playback returns `{"status":"ok","message":"Audio played successfully"}`. A playback failure returns HTTP 500. The HD profile uses the firmware defaults for the ALSA device and file type. For local recording and the Pro v3 clock settings, see the [audio guide](audio.md).
