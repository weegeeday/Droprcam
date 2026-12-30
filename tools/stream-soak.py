#!/usr/bin/env python3
"""Measure decoded RTSP playback and capture the camera's USB journal on the host."""

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import queue
import shutil
import signal
import socket
import subprocess
import threading
import time


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def reachable(host):
    try:
        with socket.create_connection((host, 8080), timeout=1):
            return True
    except OSError:
        return False


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def decode(ffmpeg, camera, deadline, stats, event):
    """Return the reason for an interrupted connection, or None at the wall deadline."""
    cmd = [ffmpeg, "-nostdin", "-hide_banner", "-nostats", "-loglevel", "warning",
           "-rtsp_transport", "tcp", "-i", f"rtsp://{camera}/stream1", "-map", "0:v:0",
           "-an", "-fps_mode", "passthrough", "-enc_time_base", "1:90000",
           "-stats_period", "2", "-progress", "pipe:1", "-f", "null", "-"]
    lines = queue.Queue()
    with subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                          text=True, errors="replace") as proc:
        def read_output(stream, kind):
            for line in stream:
                lines.put((kind, line.rstrip()))
            lines.put((kind, None))

        readers = [threading.Thread(target=read_output, args=(pipe, kind), daemon=True)
                   for pipe, kind in [(proc.stdout, "progress"), (proc.stderr, "warning")]]
        for reader in readers:
            reader.start()
        open_pipes = len(readers)
        last_advance = time.monotonic()
        last_pts_wall = last_advance
        frames = 0
        last_pts = None
        block = {}
        try:
            while time.monotonic() < deadline:
                if time.monotonic() - last_advance >= 15:
                    return "no decoded frame progress for 15 seconds"
                try:
                    kind, line = lines.get(timeout=0.5)
                except queue.Empty:
                    continue
                if line is None:
                    open_pipes -= 1
                    if not open_pipes:
                        return f"early EOF (ffmpeg exit {proc.wait()})"
                    continue
                if kind == "warning":
                    if line:
                        stats["ffmpeg_warnings"] += 1
                        event("ffmpeg_warning", message=line)
                    continue
                key, _, value = line.partition("=")
                block[key] = value
                if key != "progress":
                    continue
                frame_value = block.get("frame", "").strip()
                pts_value = block.get("out_time_us", "").strip()
                block.clear()
                if not frame_value.isdecimal() or int(frame_value) < frames:
                    stats["invalid_progress"] += 1
                    event("invalid_progress", session=stats["sessions"], frame=frame_value)
                    continue
                current = int(frame_value)
                now = time.monotonic()
                if current > frames:
                    last_advance = now
                stats["frames"] += current - frames
                frames = current
                pts = None
                if pts_value.removeprefix("-").isdecimal():
                    pts = int(pts_value)
                    delta = pts - (last_pts if last_pts is not None else 0)
                    # Permit startup probing and bursty delivery. A jump across
                    # hours or a backward PTS must never count as decoded time.
                    if delta < 0 or delta > (now - last_pts_wall + 5) * 1e6:
                        stats["timestamp_jumps"] += 1
                        event("timestamp_jump", session=stats["sessions"], previous_us=last_pts,
                              current_us=pts, delta_us=delta, frames=frames)
                    else:
                        stats["media_us"] += delta
                    last_pts, last_pts_wall = pts, now
                elif last_pts is not None or current > 0:
                    stats["invalid_progress"] += 1
                    event("invalid_progress", session=stats["sessions"], out_time_us=pts_value)
                event("sample", session=stats["sessions"], frames=frames, media_us=pts)
        finally:
            stop(proc)
            for reader in readers:
                reader.join()
            proc.stdout.close()
            proc.stderr.close()


def camera_evidence(path, start, end):
    starts = messages = 0
    last = start
    largest_gap = 0
    with path.open(errors="replace") as log:
        for line in log:
            try:
                when = datetime.fromisoformat(line.split(" ", 1)[0]).timestamp()
            except ValueError:
                continue
            messages += 1
            largest_gap = max(largest_gap, when - last)
            last = when
            if "droprcam: [+] Initializing " in line:
                starts += 1
    return {"camera_messages": messages, "daemon_starts_observed": starts,
            "max_camera_log_gap_seconds": round(max(largest_gap, end - last), 1)}


def verdict(stats, media, journal_alive, interrupted):
    # Allow for initial probing and the final two-second progress interval.
    if "monitor_error" in stats:
        return "monitor error"
    if interrupted:
        return "stopped"
    required_media = stats["requested_seconds"] - max(5, 0.02 * stats["requested_seconds"])
    if (stats["interruptions"] or stats["ffmpeg_warnings"] or stats["daemon_starts_observed"]
          or stats["invalid_progress"] or stats["timestamp_jumps"]
          or media < required_media or stats["decoded_fps"] < 13):
        return "failed"
    if not journal_alive or not stats["camera_messages"] or stats["max_camera_log_gap_seconds"] > 90:
        return "inconclusive: USB journal coverage"
    return "passed"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    local_ffmpeg = Path.home() / ".local/opt/droprcam-ffmpeg/bin/ffmpeg"
    parser.add_argument("--ffmpeg", default=str(local_ffmpeg) if os.access(local_ffmpeg, os.X_OK)
                        else "ffmpeg", help="FFmpeg executable for this run")
    parser.add_argument("--camera", default="192.168.1.58")
    parser.add_argument("--usb-camera", default="192.168.75.2")
    parser.add_argument("--seconds", type=int, default=8 * 3600)
    parser.add_argument("--output", type=Path, required=True, help="new directory for this run")
    args = parser.parse_args()
    if args.seconds < 30:
        parser.error("--seconds must be at least 30")
    args.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    stats = {"started_utc": utc(), "camera": args.camera, "transport": "tcp",
             "requested_seconds": args.seconds, "sessions": 0, "interruptions": 0,
             "ffmpeg_warnings": 0, "invalid_progress": 0, "timestamp_jumps": 0,
             "frames": 0, "media_us": 0}
    started = time.monotonic()
    epoch = time.time()
    deadline = started + args.seconds
    interrupted = False
    journal_path = args.output / "camera.log"
    print(f"Writing results to {args.output}", flush=True)

    def interrupt(signum, frame):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupt)
    with (args.output / "events.jsonl").open("x", buffering=1) as events, journal_path.open("x") as log:
        def event(kind, **fields):
            print(json.dumps({"utc": utc(), "event": kind, **fields}), file=events)

        journal = None
        journal_alive = False
        try:
            stats["ffmpeg"] = shutil.which(args.ffmpeg) or args.ffmpeg
            version = subprocess.check_output([stats["ffmpeg"], "-version"], text=True)
            stats["ffmpeg_version"] = version.splitlines()[0]
            journal = subprocess.Popen(["journalctl", "--utc", "-o", "short-iso-precise", "-q",
                                        "-f", "-n", "0", "-t", "dropcam"], stdout=log)
            event("started", **stats)
            while time.monotonic() < deadline:
                stats["sessions"] += 1
                event("connecting", session=stats["sessions"])
                reason = decode(stats["ffmpeg"], args.camera, deadline, stats, event)
                if reason is None:
                    break
                stats["interruptions"] += 1
                event("interruption", reason=reason, session=stats["sessions"],
                      wifi_http_reachable=reachable(args.camera),
                      usb_http_reachable=reachable(args.usb_camera))
                time.sleep(min(5, max(0, deadline - time.monotonic())))
        except KeyboardInterrupt:
            interrupted = True
        except Exception as exc:
            stats["monitor_error"] = f"{type(exc).__name__}: {exc}"
            event("monitor_error", message=stats["monitor_error"])
        finally:
            if journal is not None:
                journal_alive = journal.poll() is None
                stop(journal)
    stats.update(camera_evidence(journal_path, epoch, time.time()))
    stats["ended_utc"] = utc()
    stats["wall_seconds"] = round(time.monotonic() - started, 1)
    media = stats.pop("media_us") / 1e6
    stats["decoded_seconds"] = round(media, 2)
    stats["decoded_fps"] = round(stats["frames"] / max(time.monotonic() - started, 0.001), 2)
    result = verdict(stats, media, journal_alive, interrupted)
    stats["result"] = result
    summary = json.dumps(stats, indent=2)
    (args.output / "summary.json").write_text(summary + "\n")
    print(summary, flush=True)
    return 0 if result == "passed" else 1


if __name__ == "__main__":
    raise SystemExit(main())
