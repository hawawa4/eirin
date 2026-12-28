import tempfile
import unittest
from pathlib import Path

from eirinstack.layout import LayoutError, check_lights, describe, format_duration, scan
from fitsutil import SEESTAR, write_fits


class LayoutTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())

    def lights(self, n=3, folder="lights", **cards):
        hdr = dict(SEESTAR, **cards)
        hdr = {k: v for k, v in hdr.items() if v is not None}
        return [write_fits(self.root / folder / f"Light_{i:03d}.fit", 8, 6, hdr) for i in range(n)]

    def test_scan_finds_folders_any_case_and_aliases(self):
        self.lights(folder="Lights")
        write_fits(self.root / "DARK" / "d1.fits", 8, 6)
        write_fits(self.root / "Bias" / "b1.fit", 8, 6)
        write_fits(self.root / "Bias" / "b2.fit", 8, 6)
        (self.root / "Bias" / "notes.txt").write_text("x")
        (self.root / "Bias" / ".hidden.fit").write_text("x")
        lay = scan(self.root)
        self.assertEqual(lay.folders["lights"].name, "Lights")
        self.assertEqual(lay.count("lights"), 3)
        self.assertEqual(lay.count("darks"), 1)
        self.assertEqual(lay.count("biases"), 2)
        self.assertIsNone(lay.folders["flats"])
        self.assertEqual(lay.other["biases"], ["notes.txt"])
        self.assertEqual(describe(lay), "3 lights, master dark, 2 biases")

    def test_good_lights(self):
        self.lights(4)
        info = check_lights(scan(self.root))
        self.assertEqual((info.count, info.width, info.height, info.bayer), (4, 8, 6, "GRBG"))
        self.assertEqual(info.total_exposure, 120)
        self.assertEqual(info.camera, "ZWO Seestar S50 Pro")
        self.assertFalse(info.top_down)

    def test_top_down_lights_are_fine(self):
        self.lights(2, ROWORDER="TOP-DOWN", INSTRUME="ZWO ASI533MC Pro")
        info = check_lights(scan(self.root))
        self.assertTrue(info.top_down)
        self.assertEqual(info.camera, "ZWO ASI533MC Pro")

    def assertRefused(self, fragment):
        with self.assertRaises(LayoutError) as cm:
            check_lights(scan(self.root))
        self.assertIn(fragment, str(cm.exception))

    def test_no_lights_folder(self):
        self.assertRefused("no lights folder")

    def test_raw_files(self):
        (self.root / "lights").mkdir()
        (self.root / "lights" / "IMG_0001.CR2").write_bytes(b"x")
        self.assertRefused("not FITS files")

    def test_one_light(self):
        self.lights(1)
        self.assertRefused("at least 2")

    def test_mono(self):
        self.lights(2, BAYERPAT=None)
        self.assertRefused("colour (one-shot colour) subs only")

    def test_debayered(self):
        for i in range(2):
            write_fits(self.root / "lights" / f"{i}.fit", 8, 6, {"BAYERPAT": "RGGB"}, naxis3=3)
        self.assertRefused("already debayered")

    def test_bottom_up(self):
        self.lights(2, ROWORDER="BOTTOM-UP")
        self.assertRefused("BOTTOM-UP")

    def test_mixed_sizes(self):
        self.lights(2)
        write_fits(self.root / "lights" / "Light_zzz.fit", 10, 6, SEESTAR)
        self.assertRefused("one camera and binning at a time")
        # The quick check only reads the first one.
        self.assertEqual(check_lights(scan(self.root), every=False).count, 3)

    def test_durations(self):
        self.assertEqual(format_duration(42), "42 s")
        self.assertEqual(format_duration(600), "10 min")
        self.assertEqual(format_duration(615), "10 min 15 s")
        self.assertEqual(format_duration(3600 * 2 + 60 * 5), "2 h 05 min")


if __name__ == "__main__":
    unittest.main()
