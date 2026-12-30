#!/usr/bin/env python3
"""Exercise two RTSP/TCP viewers and HTTP audio on a Dropcam Pro v3."""
import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from fractions import Fraction
import http.client
import json
import re
from pathlib import Path
import subprocess
import tempfile
import time

SECONDS = 120
MIN_FPS = 13


def camera_identity(usb):
    # The kernel process start time distinguishes PID reuse from uninterrupted service.
    command = """set -e
test "$(cat /mnt/dropcam/hwver)" = 3
pid=$(pidof droprcam)
cat /proc/sys/kernel/random/boot_id
awk '{print $1, $22}' "/proc/$pid/stat"
"""
    return subprocess.check_output(
        ["ssh", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
         "-o", "ConnectTimeout=5", f"root@{usb}", command], timeout=10)


def exercise_audio(usb):
    conn = http.client.HTTPConnection(usb, 8080, timeout=8)
    try:
        conn.request("GET", "/mic")
        response = conn.getresponse()
        if response.status != 200 or len(response.read(3200)) != 3200:
            raise RuntimeError("microphone did not return 100 ms of 16 kHz mono PCM")
    finally:
        conn.close()
    conn = http.client.HTTPConnection(usb, 8080, timeout=8)
    try:
        conn.request("POST", "/intercom", bytes(3200), {"Content-Type": "application/octet-stream"})
        response = conn.getresponse()
        if response.status != 200 or json.load(response).get("status") != "ok":
            raise RuntimeError("intercom did not accept 100 ms of silence")
    finally:
        conn.close()


def check_frames(path, log, elapsed):
    lines = log.read_text().splitlines()
    problems = [line for line in lines if re.search(r"\[(warning|error|fatal|panic)\]", line)]
    if problems:
        raise ValueError(f"{path.stem}: " + "\n".join(problems))
    if not any("Video: wrapped_avframe" in line and re.search(r"\b1920x1080\b", line)
               for line in lines):
        raise ValueError(f"{path.stem}: expected 1920x1080 decoded frames")
    # -stats_enc_pre records one decoded frame per row with -fps_mode passthrough.
    pts = [int(line) for line in path.read_text().splitlines()]
    tick = Fraction(1, 90000)
    # FFmpeg can assign zero to both the probing frame and the first timed
    # picture on RTSP startup. Exclude that single sample from the FPS count.
    if pts[:2] == [0, 0]:
        pts = pts[1:]
    if len(pts) < 2:
        raise ValueError(f"{path.name}: insufficient frames")
    for index, (previous, current) in enumerate(zip(pts, pts[1:]), 2):
        if not 0 < (current - previous) * tick <= 1:
            raise ValueError(f"{path.name}: frame {index} PTS {previous} -> {current}, time base {tick}")
    duration = float((pts[-1] - pts[0]) * tick)
    fps = len(pts) / elapsed
    if duration < SECONDS or fps < MIN_FPS:
        raise ValueError(f"{path.name}: {duration:.3f}s decoded, {fps:.2f} frames/wall second")
    return f"{len(pts)} frames, {duration:.3f}s of video, {fps:.2f} frames/wall second"


def has_frames(progress):
    if not progress.exists():
        return False
    return any(int(n) > 0 for n in re.findall(r"^frame=\s*(\d+)$", progress.read_text(), re.M))


def decoder_finished(proc, start):
    if proc.wait(timeout=160) != 0:
        raise RuntimeError("FFmpeg decoder exited unsuccessfully")
    return time.monotonic() - start


def run(wifi, usb, ffmpeg):
    before = camera_identity(usb)
    with tempfile.TemporaryDirectory() as work, ThreadPoolExecutor(2) as pool, ExitStack() as cleanup:
        viewers = []
        for name, addr in [("wifi", wifi), ("usb", usb)]:
            frames = Path(work) / f"{name}.pts"
            warnings = Path(work) / f"{name}.log"
            start = time.monotonic()
            with warnings.open("w") as log:
                proc = subprocess.Popen(
                    [ffmpeg, "-nostdin", "-hide_banner", "-nostats", "-loglevel", "level+info", "-xerror",
                     "-rtsp_transport", "tcp", "-i", f"rtsp://{addr}/stream1",
                     "-map", "0:v:0", "-an", "-fps_mode", "passthrough", "-enc_time_base", "1:90000",
                     "-t", str(SECONDS + 2), "-c:v", "wrapped_avframe",
                     "-stats_enc_pre", str(frames), "-stats_enc_pre_fmt", "{pts}",
                     "-stats_period", "1", "-progress", str(frames.with_suffix(".progress")),
                     "-f", "null", "-"], stderr=log)
            cleanup.callback(proc.wait)
            cleanup.callback(proc.kill)
            viewers.append((frames, warnings, pool.submit(decoder_finished, proc, start)))
        # Require actual frames on both sockets before touching the shared audio/video clock.
        deadline = time.monotonic() + 20
        while not all(has_frames(p.with_suffix(".progress")) for p, _, _ in viewers):
            if time.monotonic() > deadline or any(f.done() for _, _, f in viewers):
                raise RuntimeError("viewers did not start: " + " ".join(w.read_text() for _, w, _ in viewers))
            time.sleep(0.2)
        exercise_audio(usb)
        for frames, warnings, finished in viewers:
            try:
                elapsed = finished.result()
            except (RuntimeError, subprocess.TimeoutExpired) as exc:
                raise RuntimeError(f"{frames.stem}: {warnings.read_text()}") from exc
            print(f"{frames.stem}: {check_frames(frames, warnings, elapsed)}", flush=True)
    if camera_identity(usb) != before:
        raise RuntimeError("camera or Droprcam restarted during the test")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--wifi", default="192.168.1.58")
    parser.add_argument("--usb", default="192.168.75.2")
    parser.add_argument("--ffmpeg", default="ffmpeg")
    args = parser.parse_args()
    run(args.wifi, args.usb, args.ffmpeg)
