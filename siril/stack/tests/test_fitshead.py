import tempfile
import unittest
from pathlib import Path

from eirinstack.fitshead import is_fits_name, read_header, write_flipped
from fitsutil import read_rows, write_fits


class FitsHeadTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())

    def test_reads_values(self):
        p = write_fits(self.tmp / "a.fit", 6, 4, {"BAYERPAT": "GRBG", "EXPTIME": 30.0, "OBJECT": "O'Neil", "STACKCNT": 12})
        h = read_header(p)
        self.assertEqual(h.shape, (6, 4))
        self.assertEqual(h.get_str("BAYERPAT"), "GRBG")
        self.assertEqual(h.get_str("OBJECT"), "O'Neil")
        self.assertEqual(h.get_float("EXPTIME"), 30.0)
        self.assertEqual(h.get_int("STACKCNT"), 12)
        self.assertIsNone(h.get_float("OBJECT"))
        self.assertEqual(h.get_str("MISSING", "x"), "x")
        self.assertFalse(h.top_down)
        self.assertEqual(h.size, 2880)

    def test_long_header_spans_blocks(self):
        cards = {f"KEY{i:05d}": i for i in range(60)}
        cards["ROWORDER"] = "TOP-DOWN"
        h = read_header(write_fits(self.tmp / "b.fit", 4, 4, cards))
        self.assertEqual(h.size, 2 * 2880)
        self.assertTrue(h.top_down)
        self.assertEqual(h.get_int("KEY00059"), 59)

    def test_not_fits(self):
        p = self.tmp / "c.fit"
        p.write_bytes(b"hello" * 1000)
        with self.assertRaises(ValueError):
            read_header(p)
        p.write_bytes(b"SIMPLE  =" + b" " * 100)
        with self.assertRaises(ValueError):
            read_header(p)

    def test_flip_reverses_rows_and_roworder(self):
        src = write_fits(self.tmp / "m.fit", 5, 3, {"ROWORDER": "TOP-DOWN", "STACKCNT": 9})
        dst = self.tmp / "m_flipped.fit"
        write_flipped(src, dst)
        h = read_header(dst)
        self.assertFalse(h.top_down)
        self.assertEqual(h.get_str("ROWORDER"), "BOTTOM-UP")
        self.assertEqual(h.get_int("STACKCNT"), 9)
        self.assertEqual(h.get_int("BZERO"), 32768)
        self.assertEqual(dst.stat().st_size % 2880, 0)
        rows = read_rows(dst, 5, 3, h.size)
        self.assertEqual([r[0] for r in rows], [2000, 1000, 0])
        self.assertEqual(rows[0], [2000, 2001, 2002, 2003, 2004])
        # Flipping back gives the original pixels.
        back = self.tmp / "back.fit"
        write_flipped(dst, back)
        self.assertTrue(read_header(back).top_down)
        self.assertEqual(read_rows(back, 5, 3, read_header(back).size), read_rows(src, 5, 3, read_header(src).size))

    def test_flip_float_without_roworder(self):
        src = write_fits(self.tmp / "f.fit", 4, 2, bitpix=-32)
        dst = self.tmp / "f2.fit"
        write_flipped(src, dst)
        self.assertTrue(read_header(dst).top_down)  # no card = bottom-up, so the copy is top-down
        data = dst.read_bytes()[2880 : 2880 + 32]
        import struct
        self.assertEqual(struct.unpack(">8f", data), (1000, 1001, 1002, 1003, 0, 1, 2, 3))

    def test_flip_refuses_cubes(self):
        src = write_fits(self.tmp / "rgb.fit", 4, 2, naxis3=3)
        with self.assertRaises(ValueError):
            write_flipped(src, self.tmp / "x.fit")

    def test_names(self):
        self.assertTrue(is_fits_name("Light_1.FIT"))
        self.assertTrue(is_fits_name("a.fits"))
        self.assertTrue(is_fits_name("a.fts"))
        self.assertFalse(is_fits_name("a.cr2"))
        self.assertFalse(is_fits_name("a.fit.fz"))


if __name__ == "__main__":
    unittest.main()
