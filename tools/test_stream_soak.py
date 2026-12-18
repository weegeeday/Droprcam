"""Regression tests for the timestamp and progress failures in the Dec 6 soak."""

from contextlib import ExitStack, redirect_stdout
from datetime import datetime, timezone
import io
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import Mock, patch


script = Path(__file__).with_name("stream-soak.py")
spec = importlib.util.spec_from_file_location("stream_soak", script)
soak = importlib.util.module_from_spec(spec)
spec.loader.exec_module(soak)


class MonitorTest(unittest.TestCase):
    def test_interleaved_warning_incomplete_progress_and_clock_jumps(self):
        with tempfile.TemporaryDirectory() as work:
            ffmpeg = Path(work) / "ffmpeg"
            ffmpeg.write_text("""#!/bin/sh
printf '[null @ test] ' >&2
printf 'frame=29\\nout_time_us=2000000\\nprogress=continue\\n'
printf 'non monotonically increasing dts\\n' >&2
printf 'out_time_us=3000000\\nprogress=continue\\n'
printf 'frame=34\\nout_time_us=N/A\\nprogress=continue\\n'
printf 'frame=58\\nout_time_us=35795394500\\nprogress=continue\\n'
printf 'frame=87\\nout_time_us=-59000000\\nprogress=continue\\n'
printf 'frame=116\\nout_time_us=-57000000\\nprogress=end\\n'
""")
            ffmpeg.chmod(0o700)
            stats = dict(sessions=1, ffmpeg_warnings=0, frames=0, media_us=0,
                         timestamp_jumps=0, invalid_progress=0)
            events = []
            reason = soak.decode(str(ffmpeg), "localhost", time.monotonic() + 10, stats,
                                 lambda kind, **fields: events.append((kind, fields)))
            self.assertIn("early EOF", reason)
            self.assertEqual(stats["frames"], 116)
            self.assertEqual(stats["media_us"], 4_000_000)
            self.assertEqual(stats["invalid_progress"], 2)
            self.assertEqual(stats["timestamp_jumps"], 2)
            self.assertEqual([e["message"] for k, e in events if k == "ffmpeg_warning"],
                             ["[null @ test] non monotonically increasing dts"])

    def test_completed_run_verdicts(self):
        # Exercise the same journal parsing and verdict used for summary.json.
        with tempfile.TemporaryDirectory() as work:
            path = Path(work) / "camera.log"
            cases = [
                ("steady playback", [0, 60, 120], "", 0, "passed"),
                ("early EOF then reconnect", [0, 60, 120], "", 1, "failed"),
                ("missing USB records", [0, 91, 120], "", 0, "inconclusive: USB journal coverage"),
                ("daemon restarted", [0, 60, 120], "droprcam: [+] Initializing Pro", 0, "failed"),
            ]
            for name, times, message, interruptions, expected in cases:
                with self.subTest(case=name):
                    path.write_text("".join(
                        f"{datetime.fromtimestamp(t, timezone.utc).isoformat()} {message or 'kernel: ok'}\n"
                        for t in times))
                    stats = dict(requested_seconds=120, sessions=1+interruptions,
                                 interruptions=interruptions, ffmpeg_warnings=0,
                                 invalid_progress=0, timestamp_jumps=0, decoded_fps=14.5)
                    stats.update(soak.camera_evidence(path, 0, 120))
                    self.assertEqual(soak.verdict(stats, 120, True, False), expected)

    def test_reconnect_cannot_turn_an_interrupted_run_into_a_pass(self):
        with tempfile.TemporaryDirectory() as work, ExitStack() as mocks:
            out = Path(work) / "run"
            elapsed = 0

            def advance(seconds):
                nonlocal elapsed
                elapsed += seconds

            def sample(ffmpeg, camera, deadline, stats, event):
                # The second session recovers and total decoded media meets the pass threshold.
                if stats["sessions"] == 1:
                    advance(5)
                    stats["frames"] += 75
                    stats["media_us"] += 5_000_000
                    return "early EOF (ffmpeg exit 0)"
                self.assertEqual(stats["sessions"], 2)
                advance(20)
                stats["frames"] += 320
                stats["media_us"] += 20_000_000
                return None

            def start_journal(command, stdout):
                stdout.write("1970-01-01T00:00:15+00:00 camera kernel: ok\n")
                return Mock(poll=Mock(return_value=None))

            mocks.enter_context(patch.object(sys, "argv", [str(script), "--seconds", "30",
                                                           "--output", str(out)]))
            mocks.enter_context(patch.object(soak.time, "monotonic", lambda: elapsed))
            mocks.enter_context(patch.object(soak.time, "time", lambda: elapsed))
            mocks.enter_context(patch.object(soak.time, "sleep", advance))
            mocks.enter_context(patch.object(soak.signal, "signal"))
            mocks.enter_context(patch.object(soak.subprocess, "check_output", return_value="ffmpeg fixture"))
            mocks.enter_context(patch.object(soak.subprocess, "Popen", start_journal))
            mocks.enter_context(patch.object(soak, "decode", sample))
            probe = mocks.enter_context(patch.object(soak, "reachable", return_value=True))
            with redirect_stdout(io.StringIO()):
                self.assertEqual(soak.main(), 1)
            summary = json.loads((out / "summary.json").read_text())
            self.assertEqual(summary["sessions"], 2)
            self.assertEqual(summary["interruptions"], 1)
            self.assertEqual(summary["result"], "failed")
            self.assertEqual(summary["decoded_seconds"], 25)
            events = [json.loads(line) for line in (out / "events.jsonl").read_text().splitlines()]
            failure, = [e for e in events if e["event"] == "interruption"]
            self.assertIn("early EOF", failure["reason"])
            self.assertEqual(probe.call_count, 2)

    def test_launch_failure_still_writes_summary(self):
        with tempfile.TemporaryDirectory() as work:
            output = Path(work) / "run"
            proc = subprocess.run([sys.executable, str(script), "--ffmpeg",
                                   str(output / "absent"), "--output", str(output)],
                                  capture_output=True)
            self.assertEqual(proc.returncode, 1)
            summary = json.loads((output / "summary.json").read_text())
            self.assertEqual(summary["result"], "monitor error")
            self.assertIn("FileNotFoundError", summary["monitor_error"])


if __name__ == "__main__":
    unittest.main()
