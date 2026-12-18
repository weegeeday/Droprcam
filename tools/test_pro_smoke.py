"""Verify the hardware smoke test cannot accept a short or discontinuous decode."""
import importlib.util
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("pro_smoke", Path(__file__).with_name("pro-smoke.py"))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


class SmokeCriteriaTest(unittest.TestCase):
    def test_decoded_frames_and_wall_time(self):
        ticks = list(range(0, 120 * 90000 + 1, 6000))
        description = "[info] Stream #0:0: Video: wrapped_avframe, yuv420p, 1920x1080"
        cases = [
            ("clean", ticks, description, 121, None),
            ("duplicate zero at startup", [0] + ticks, description, 121, None),
            ("repeated PTS mid-stream", ticks[:50] + ticks[49:], description, 121, "PTS"),
            ("successful early EOF", ticks[:1000], description, 66, "decoded"),
            ("slow capture", ticks, description, 150, "frames/wall second"),
            ("backwards", ticks[:50] + ticks[48:], description, 121, "PTS"),
            ("jump", ticks[:50] + ticks[80:], description, 121, "PTS"),
            ("wrong size", ticks, description.replace("1920", "1280"), 121, "1920x1080"),
            ("decoder warning", ticks, description + "\n[h264] [warning] corrupt picture", 121, "corrupt"),
        ]
        with tempfile.TemporaryDirectory() as work:
            frames, log = Path(work) / "wifi.pts", Path(work) / "wifi.log"
            for name, pts, message, elapsed, failure in cases:
                with self.subTest(case=name):
                    frames.write_text("".join(f"{n}\n" for n in pts))
                    log.write_text(message)
                    if failure:
                        with self.assertRaisesRegex(ValueError, failure):
                            smoke.check_frames(frames, log, elapsed)
                    else:
                        self.assertIn("120.000s", smoke.check_frames(frames, log, elapsed))
