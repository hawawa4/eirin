import json
import tempfile
import unittest
from pathlib import Path

from eirinstack.options import Options, UsageError, load, parse_args, save


class OptionsTest(unittest.TestCase):
    def test_defaults_match_eirin(self):
        o = Options()
        self.assertEqual((o.framing, o.weighting), ("auto", "noise"))
        self.assertEqual((o.keep_fwhm, o.keep_round, o.keep_bkg, o.keep_stars), (97, 97, 97, 100))
        self.assertTrue(o.bge)
        self.assertEqual(o.bge_smoothing, 0.1)
        self.assertIsNone(o.spcc)

    def test_save_load(self):
        p = Path(tempfile.mkdtemp()) / "sub" / "eirinstack.json"
        save(p, Options(framing="mosaic", spcc=True, sensor="Sony IMX585", keep_fwhm=90))
        o = load(p)
        self.assertEqual((o.framing, o.spcc, o.sensor, o.keep_fwhm), ("mosaic", True, "Sony IMX585", 90))

    def test_load_ignores_junk(self):
        p = Path(tempfile.mkdtemp()) / "x.json"
        p.write_text(json.dumps({"framing": "spiral", "keep_fwhm": "lots", "nope": 1, "bge_smoothing": 7, "cpu": [1]}))
        o = load(p)
        self.assertEqual(o.framing, "auto")
        self.assertEqual(o.keep_fwhm, 100)
        self.assertEqual(o.bge_smoothing, 1.0)
        self.assertFalse(o.cpu)
        p.write_text("[")
        self.assertEqual(load(p), Options())
        self.assertEqual(load(p.with_name("missing.json")), Options())

    def test_cli(self):
        o, folder = parse_args(['-framing=mosaic', '-keep=90', '-bge=0.3', '-spcc', '-sensor="ZWO Seestar S50"',
                                '-filter=UV/IR Block', '-cpu', '-noload', '-dir=/data/m31'], Options())
        self.assertEqual(o.framing, "mosaic")
        self.assertEqual((o.keep_fwhm, o.keep_round, o.keep_bkg, o.keep_stars), (90, 90, 90, 100))
        self.assertEqual(o.bge_smoothing, 0.3)
        self.assertTrue(o.spcc and o.cpu and not o.load_result)
        self.assertEqual((o.sensor, o.filter), ("ZWO Seestar S50", "UV/IR Block"))
        self.assertEqual(folder, "/data/m31")
        o, _ = parse_args(["-nofilter", "-nobge", "-nospcc", "-weighting=wfwhm"], Options())
        self.assertFalse(o.filter_frames or o.bge or o.spcc)
        self.assertEqual(o.weighting, "wfwhm")

    def test_cli_errors(self):
        for bad in (["-framing=spiral"], ["-keep=0"], ["-keep=x"], ["-bge=2"], ["-what"], ["file.fit"], ["-cpu=1"]):
            with self.assertRaises(UsageError, msg=bad):
                parse_args(bad, Options())


if __name__ == "__main__":
    unittest.main()
