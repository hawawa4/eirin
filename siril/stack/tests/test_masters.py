import os
import shlex
import tempfile
import time
import unittest
from pathlib import Path

from eirinstack import masters
from eirinstack.fitshead import read_header
from eirinstack.layout import LayoutError, check_lights, scan
from fitsutil import SEESTAR, write_fits


class FakeSiril:
    """Records commands and does what Siril would to the files: `stack` writes the master."""

    def __init__(self, test_root: Path, roworder: str | None = None, width=8, height=6):
        self.calls: list[str] = []
        self.cwd = test_root
        self.roworder, self.width, self.height = roworder, width, height

    def __call__(self, *args):
        line = " ".join(args)
        self.calls.append(line)
        words = shlex.split(line)
        if words[0] == "cd":
            self.cwd = Path(words[1])
        elif words[0] == "stack":
            out = Path(next(w for w in words if w.startswith("-out="))[5:])
            n = len([p for p in self.cwd.iterdir() if p.name.startswith(words[1] + "_")]) or 0
            cards = {"STACKCNT": n}
            if self.roworder:
                cards["ROWORDER"] = self.roworder
            write_fits(out.with_suffix(".fit"), self.width, self.height, cards, bitpix=-32)
        elif words[0] == "link":
            out = Path(next(w for w in words if w.startswith("-out="))[5:])
            out.mkdir(exist_ok=True)
            for i, p in enumerate(sorted(self.cwd.iterdir()), 1):
                (out / f"{words[1]}_{i:05d}.fit").write_bytes(b"")
        elif words[0] == "calibrate":
            for p in list(self.cwd.iterdir()):
                if p.name.startswith(words[1] + "_"):
                    (self.cwd / ("pp_" + p.name)).write_bytes(b"")

    def kinds(self):
        return [c.split()[0] for c in self.calls]


class MastersTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        for i in range(3):
            write_fits(self.root / "lights" / f"L{i}.fit", 8, 6, SEESTAR)

    def frames(self, kind, n, **cards):
        return [write_fits(self.root / kind / f"{kind}_{i}.fit", 8, 6, cards) for i in range(n)]

    def prepare(self, siril=None):
        lay = scan(self.root)
        self.logs = []
        siril = siril or FakeSiril(self.root)
        out = masters.prepare(lay, check_lights(lay), siril, self.logs.append)
        return out, siril

    def test_nothing_to_do(self):
        out, siril = self.prepare()
        self.assertEqual(out, {})
        self.assertEqual(siril.calls, [f'cd "{self.root}"'])  # back to the working folder

    def test_builds_dark_like_siril_scripts(self):
        self.frames("darks", 3)
        out, siril = self.prepare()
        d = out["darks"]
        self.assertEqual((d.how, d.count), ("built", 3))
        self.assertEqual(d.path, self.root / "masters" / "dark_stacked.fit")
        self.assertEqual(siril.calls, [
            f'cd "{self.root / "darks"}"',
            f'link eirin_dark "-out={self.root / "process"}"',
            f'cd "{self.root / "process"}"',
            f'stack eirin_dark rej 3 3 -nonorm "-out={self.root / "masters" / "dark_stacked"}"',
            f'cd "{self.root}"',
        ])

    def test_flats_calibrated_with_bias(self):
        self.frames("flats", 3)
        self.frames("biases", 4)
        self.frames("darks", 2)
        out, siril = self.prepare()
        self.assertEqual(set(out), {"biases", "darks", "flats"})
        self.assertEqual(out["flats"].path.name, "pp_flat_stacked.fit")
        bias = self.root / "masters" / "bias_stacked.fit"
        self.assertIn(f'calibrate eirin_flat "-bias={bias}"', siril.calls)
        self.assertIn(f'stack pp_eirin_flat rej 3 3 -norm=mul "-out={self.root / "masters" / "pp_flat_stacked"}"', siril.calls)

    def test_flats_without_bias(self):
        self.frames("flats", 2)
        out, siril = self.prepare()
        self.assertEqual(out["flats"].path.name, "flat_stacked.fit")
        self.assertNotIn("calibrate", siril.kinds())
        self.assertTrue(any("without removing the bias" in l for l in self.logs))

    def test_bias_unused_with_dark_and_master_flat(self):
        self.frames("darks", 2)
        self.frames("flats", 1)
        self.frames("biases", 5)
        out, siril = self.prepare()
        self.assertEqual(set(out), {"darks", "flats"})
        self.assertEqual(out["flats"].how, "given")
        self.assertNotIn("bias", " ".join(siril.calls))

    def test_single_file_is_a_master(self):
        (d,) = self.frames("darks", 1)
        out, siril = self.prepare()
        self.assertEqual((out["darks"].how, out["darks"].path), ("given", d))
        self.assertNotIn("stack", siril.kinds())

    def test_reuses_master_when_up_to_date(self):
        self.frames("darks", 3)
        self.prepare()
        out, siril = self.prepare()
        self.assertEqual(out["darks"].how, "reused")
        self.assertNotIn("stack", siril.kinds())
        # A newer dark, or a different number of darks, makes it again.
        later = time.time() + 5
        os.utime(self.root / "darks" / "darks_0.fit", (later, later))
        out, _ = self.prepare()
        self.assertEqual(out["darks"].how, "built")
        self.frames("darks", 4)
        out, _ = self.prepare()
        self.assertEqual(out["darks"].how, "built")

    def test_flat_remade_when_bias_is_newer(self):
        self.frames("flats", 2)
        self.frames("biases", 2)
        self.prepare()
        later = time.time() + 5
        os.utime(self.root / "masters" / "bias_stacked.fit", (later, later))
        out, _ = self.prepare()
        self.assertEqual(out["biases"].how, "reused")
        self.assertEqual(out["flats"].how, "built")

    def test_stale_sequence_files_removed(self):
        self.frames("darks", 2)
        proc = self.root / "process"
        proc.mkdir()
        (proc / "eirin_dark_00007.fit").write_bytes(b"")
        (proc / "eirin_dark_.seq").write_bytes(b"")
        (proc / "light_00001.fit").write_bytes(b"")  # someone else's: kept
        self.prepare()
        self.assertFalse((proc / "eirin_dark_00007.fit").exists())
        self.assertFalse((proc / "eirin_dark_.seq").exists())
        self.assertTrue((proc / "light_00001.fit").exists())

    def test_master_in_other_row_order_is_flipped(self):
        self.frames("darks", 2)
        out, _ = self.prepare(FakeSiril(self.root, roworder="TOP-DOWN"))
        p = out["darks"].path
        self.assertEqual(p.name, "dark_stacked_rowsBU.fit")
        self.assertEqual(read_header(p).get_str("ROWORDER"), "BOTTOM-UP")
        self.assertTrue(any("flipped copy" in l for l in self.logs))

    def test_master_size_must_match(self):
        self.frames("darks", 2)
        with self.assertRaises(LayoutError) as cm:
            self.prepare(FakeSiril(self.root, width=10))
        self.assertIn("10×6", str(cm.exception))

    def test_cancel_stops_before_siril(self):
        self.frames("darks", 2)
        lay = scan(self.root)
        siril = FakeSiril(self.root)
        with self.assertRaises(masters.Cancelled):
            masters.prepare(lay, check_lights(lay), siril, lambda m: None, lambda: True)
        self.assertNotIn("stack", siril.kinds())

    def test_quote(self):
        self.assertEqual(masters.quote('/a b/c"d'), '"/a b/c\\"d"')


if __name__ == "__main__":
    unittest.main()
