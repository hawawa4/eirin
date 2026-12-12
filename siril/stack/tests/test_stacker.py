import os
import stat
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path

from eirinstack import stacker
from eirinstack.options import Options

HERE = Path(__file__).resolve().parent


def fake_exe(folder: Path) -> Path:
    """A shell wrapper running fakestack.py, so it is started like the real program."""
    p = folder / stacker.EXE_NAME
    p.write_text(f'#!/bin/sh\nexec "{sys.executable}" "{HERE / "fakestack.py"}" "$@"\n')
    p.chmod(p.stat().st_mode | stat.S_IXUSR)
    return p


class SpecTest(unittest.TestCase):
    def test_spec_matches_contract(self):
        out = stacker.Outputs(Path("/w/s.fit"), Path("/w/b.fit"), Path("/w/c.fit"))
        o = Options(sensor="ZWO Seestar S50", filter="UV/IR Block")
        spec = stacker.build_spec(o, [Path("/l/a.fit"), Path("/l/b.fit")], Path("/w/process/eirin-stack"), out,
                                  dark=Path("/m/d.fit"), flat=Path("/m/f.fit"), spcc=True)
        # Exactly the fields job.rs reads (it refuses unknown ones).
        self.assertEqual(set(spec), {"version", "subs", "work_dir", "calibration", "stack", "bge", "color",
                                     "outputs", "copy_keys", "keywords"})
        self.assertEqual(set(spec["stack"]), {"framing", "mosaic_crop", "keep", "weighting", "drizzle", "pixfrac", "cpu"})
        self.assertEqual(set(spec["color"]), {"enabled", "sensor", "filter", "whiteref"})
        self.assertEqual(spec["version"], 1)
        self.assertEqual(spec["calibration"], {"dark": "/m/d.fit", "flat": "/m/f.fit"})
        self.assertEqual(spec["stack"]["keep"], {"fwhm": 97, "round": 97, "bkg": 97, "stars": 100})
        self.assertEqual(spec["outputs"], {"stack": "/w/s.fit", "bge": "/w/b.fit", "color": "/w/c.fit"})
        self.assertTrue(spec["bge"]["enabled"] and spec["color"]["enabled"])
        self.assertEqual(spec["copy_keys"], ["TELESCOP", "CREATOR", "INSTRUME"])

    def test_spec_without_extras(self):
        o = Options(bge=False, filter_frames=False, weighting="none")
        spec = stacker.build_spec(o, [Path("a"), Path("b")], Path("w"), stacker.Outputs(Path("s.fit")))
        self.assertNotIn("calibration", spec)
        self.assertEqual(spec["outputs"], {"stack": "s.fit"})
        self.assertFalse(spec["bge"]["enabled"] or spec["color"]["enabled"])
        self.assertEqual(spec["stack"]["keep"], {"fwhm": 100, "round": 100, "bkg": 100, "stars": 100})
        self.assertEqual(spec["stack"]["weighting"], "none")

    def test_unique_outputs(self):
        d = Path(tempfile.mkdtemp())
        o = stacker.unique_outputs(d, bge=True, color=False)
        self.assertEqual((o.stack.name, o.bge.name, o.color), ("eirin_stack.fit", "eirin_stack_bge.fit", None))
        (d / "eirin_stack_bge.fit").write_text("x")
        self.assertEqual(stacker.unique_outputs(d, bge=False, color=False).stack.name, "eirin_stack.fit")
        o = stacker.unique_outputs(d, bge=True, color=True)
        self.assertEqual((o.stack.name, o.bge.name, o.color.name),
                         ("eirin_stack_2.fit", "eirin_stack_2_bge.fit", "eirin_stack_2_spcc.fit"))


class EventsTest(unittest.TestCase):
    def test_parse_line(self):
        self.assertEqual(stacker.parse_line('{"event":"log","msg":"x"}\n'), {"event": "log", "msg": "x"})
        self.assertIsNone(stacker.parse_line("WARNING: radv is not conformant"))
        self.assertIsNone(stacker.parse_line("{broken"))
        self.assertIsNone(stacker.parse_line('{"no":"event"}'))

    def test_frames_summary(self):
        frames = [{"kept": True}, {"kept": False, "reasons": ["fwhm", "background"]},
                  {"kept": False, "reasons": ["fwhm"]}, {"kept": False, "reasons": ["odd"]}]
        self.assertEqual(stacker.frames_summary(frames, "Vulkan"),
                         "Kept 1 of 4 subs; left out: 2 blurry (FWHM), 1 bright background, 1 odd (Vulkan).")
        self.assertEqual(stacker.frames_summary([{"kept": True}]), "Kept 1 of 1 subs.")


@unittest.skipIf(sys.platform == "win32", "the fake stacker is a shell script")
class JobTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.exe = fake_exe(self.tmp)
        os.environ.pop("FAKE_STACK_MODE", None)

    def spec(self):
        out = stacker.Outputs(self.tmp / "s.fit", self.tmp / "b.fit")
        return stacker.build_spec(Options(), [self.tmp / "a.fit", self.tmp / "b.fit"], self.tmp / "w", out)

    def test_find_order(self):
        script_dir = self.tmp / "script"
        (script_dir / "bin" / stacker.platform_tag()).mkdir(parents=True)
        bundled = fake_exe(script_dir / "bin" / stacker.platform_tag())
        self.assertEqual(stacker.find("", script_dir), bundled)
        self.assertEqual(stacker.find(str(self.exe), script_dir), self.exe)
        self.assertEqual(stacker.find(str(self.tmp / "nope"), script_dir), bundled)
        bundled.chmod(0o644)  # as some unzip tools leave it
        self.assertEqual(stacker.find("", script_dir), bundled)
        self.assertTrue(os.access(bundled, os.X_OK))

    def test_version_and_doctor(self):
        self.assertEqual(stacker.version(self.exe), "eirin-stack 0.0.0-fake")
        self.assertEqual(stacker.doctor(self.exe)["gpu"], "Fake GPU")
        self.assertEqual(stacker.version(self.tmp / "missing"), "")

    def test_run_ok(self):
        events = []
        res = stacker.Job(self.exe, self.spec(), self.tmp / "w" / "job.json").run(events.append)
        self.assertTrue(res.ok, res.error)
        self.assertEqual(res.outputs, {"stack": str(self.tmp / "s.fit"), "bge": str(self.tmp / "b.fit")})
        self.assertEqual(res.stackcnt, 1)
        self.assertEqual(res.backend, "Fake GPU")
        self.assertEqual(res.seconds, 3.5)
        self.assertEqual(events[0]["event"], "start")
        self.assertTrue((self.tmp / "w" / "job.json").is_file())

    def test_run_failure_reports_error(self):
        os.environ["FAKE_STACK_MODE"] = "fail"
        try:
            res = stacker.Job(self.exe, self.spec(), self.tmp / "w" / "job.json").run(lambda e: None)
        finally:
            os.environ.pop("FAKE_STACK_MODE")
        self.assertFalse(res.ok)
        self.assertEqual(res.exit_code, 1)
        self.assertEqual(res.error, "out of GPU memory")

    def test_cancel_kills_the_process(self):
        job = stacker.Job(self.exe, self.spec(), self.tmp / "w" / "job.json",
                          env=dict(os.environ, FAKE_STACK_MODE="slow"))
        started = threading.Event()
        threading.Thread(target=lambda: (started.wait(10), time.sleep(0.2), job.cancel()), daemon=True).start()
        t0 = time.time()
        res = job.run(lambda e: started.set())
        self.assertLess(time.time() - t0, 15)
        self.assertFalse(res.ok)
        self.assertEqual(res.error, "cancelled")


if __name__ == "__main__":
    unittest.main()
