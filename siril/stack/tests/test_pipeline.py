import json
import os
import sys
import tempfile
import unittest
from pathlib import Path

from eirinstack.options import Options
from eirinstack.pipeline import Hooks, Run
from fitsutil import SEESTAR, write_fits
from test_masters import FakeSiril
from test_stacker import fake_exe


@unittest.skipIf(sys.platform == "win32", "the fake stacker is a shell script")
class PipelineTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.exe = fake_exe(Path(tempfile.mkdtemp()))
        self.spec_copy = self.root.parent / (self.root.name + "_spec.json")
        os.environ["FAKE_STACK_SPEC_COPY"] = str(self.spec_copy)
        self.logs, self.warnings, self.progress = [], [], []
        self.hooks = Hooks(self.logs.append, self.warnings.append, lambda l, f: self.progress.append(f))

    def tearDown(self):
        os.environ.pop("FAKE_STACK_SPEC_COPY", None)

    def lights(self, n=3, **cards):
        for i in range(n):
            write_fits(self.root / "lights" / f"Light_{i}.fit", 8, 6, dict(SEESTAR, **cards))

    def run_(self, opts=None, siril=None):
        siril = siril or FakeSiril(self.root)
        res = Run(self.root, opts or Options(), self.exe, siril, self.hooks).run()
        spec = json.loads(self.spec_copy.read_text()) if self.spec_copy.exists() else None
        return res, spec, siril

    def test_seestar_with_darks(self):
        self.lights()
        for i in range(2):
            write_fits(self.root / "darks" / f"d{i}.fit", 8, 6)
        res, spec, _ = self.run_()
        self.assertTrue(res.ok, res.message)
        # A Seestar: SPCC on by itself, with its names.
        self.assertEqual((spec["color"]["sensor"], spec["color"]["filter"]), ("ZWO Seestar S50 Pro", "ZWO Seestar LP"))
        self.assertTrue(spec["color"]["enabled"] and spec["bge"]["enabled"])
        self.assertEqual(spec["calibration"], {"dark": str(self.root / "masters" / "dark_stacked.fit")})
        self.assertEqual(len(spec["subs"]), 3)
        self.assertEqual(spec["work_dir"], str(self.root / "process" / "eirin-stack"))
        self.assertEqual(res.final, self.root / "eirin_stack_spcc.fit")
        self.assertEqual(set(res.outputs), {"stack", "bge", "color"})
        self.assertIn("Done in 4 s", res.message)
        self.assertIn("(2 subs)", res.message)
        self.assertTrue(any(l.startswith("Kept 2 of 3 subs; left out: 1 blurry") for l in self.logs))
        self.assertIn("only 12 Gaia stars", self.warnings)
        self.assertTrue(all(-1 <= f <= 1 for f in self.progress))
        known = [f for f in self.progress if f >= 0]
        self.assertEqual(known, sorted(known))  # never goes backwards
        self.assertEqual(known[-1], 0.6)  # the start of "stack" (the fake sends no bge/color steps)

    def test_bias_goes_to_the_stacker_only_without_dark(self):
        self.lights()
        write_fits(self.root / "biases" / "master.fit", 8, 6)
        _, spec, _ = self.run_(Options(bge=False))
        self.assertEqual(spec["calibration"], {"bias": str(self.root / "biases" / "master.fit")})
        self.assertNotIn("bge", spec["outputs"])

    def test_unknown_camera_without_names_skips_spcc(self):
        self.lights(CREATOR="SharpCap", TELESCOP="", INSTRUME="ZWO ASI533MC Pro")
        res, spec, _ = self.run_(Options(spcc=True))
        self.assertTrue(res.ok)
        self.assertFalse(spec["color"]["enabled"])
        self.assertTrue(any("choose the SPCC sensor" in w for w in self.warnings))
        res, spec, _ = self.run_(Options(spcc=True, sensor="ZWO ASI533MC", filter="No filter"))
        self.assertTrue(spec["color"]["enabled"])
        self.assertEqual(res.final, self.root / "eirin_stack_2_spcc.fit")

    def test_spcc_off_by_choice(self):
        self.lights()
        _, spec, _ = self.run_(Options(spcc=False))
        self.assertFalse(spec["color"]["enabled"])

    def test_options_are_not_changed(self):
        self.lights()
        o = Options()
        self.run_(o)
        self.assertEqual(o.sensor, "")

    def test_bad_folder(self):
        res, spec, _ = self.run_()
        self.assertFalse(res.ok)
        self.assertIn("no lights folder", res.message)
        self.assertIsNone(spec)

    def test_stacker_failure(self):
        self.lights()
        os.environ["FAKE_STACK_MODE"] = "fail"
        try:
            res, _, _ = self.run_()
        finally:
            os.environ.pop("FAKE_STACK_MODE")
        self.assertFalse(res.ok)
        self.assertEqual(res.message, "Stacking failed: out of GPU memory")


if __name__ == "__main__":
    unittest.main()
