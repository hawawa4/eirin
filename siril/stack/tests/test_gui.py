"""The window, offscreen: it builds, reads the folder, runs a stack (fake stacker) and comes back.

Set EIRINSTACK_SNAPSHOT=path.png to save a picture of the window after the run.
"""
import os
import sys
import tempfile
import time
import unittest
from pathlib import Path

os.environ.setdefault("QT_QPA_PLATFORM", "offscreen")
try:
    from PyQt6.QtWidgets import QApplication
except ImportError:  # pragma: no cover
    QApplication = None

from eirinstack.options import Options
from eirinstack.pipeline import Hooks, Run
from fitsutil import SEESTAR, write_fits
from test_masters import FakeSiril
from test_stacker import fake_exe


@unittest.skipIf(QApplication is None or sys.platform == "win32", "needs PyQt6 and a shell")
class GuiTest(unittest.TestCase):
    def test_window_runs_a_stack(self):
        from eirinstack.gui import Window

        app = QApplication.instance() or QApplication([])
        root = Path(tempfile.mkdtemp())
        for i in range(3):
            write_fits(root / "lights" / f"Light_{i}.fit", 8, 6, SEESTAR)
        exe = fake_exe(Path(tempfile.mkdtemp()))
        saved, results = [], []

        def make_run(folder, o, exe_path, hooks):
            return Run(folder, o, exe_path, FakeSiril(folder), hooks)

        quiet = Hooks(lambda m: None, lambda m: None, lambda l, f: None)
        w = Window(Options(exe=str(exe)), str(root), Path(tempfile.mkdtemp()), None, make_run,
                   lambda res, o: results.append(res), saved.append, quiet, "test")
        w.show()
        self.assertIn("3 lights", w.found.text())
        self.assertIn("ZWO Seestar S50 Pro", w.found.text())
        self.assertTrue(w.spcc.isChecked())  # a Seestar: SPCC on, names filled in
        self.assertEqual(w.sensor.currentText(), "ZWO Seestar S50 Pro")
        self.assertEqual(w.filter.currentText(), "ZWO Seestar LP")
        self.assertTrue(w.go.isEnabled())

        w.framing.setCurrentIndex(w.framing.findData("mosaic"))
        w.go.click()
        deadline = time.time() + 20
        while not results and time.time() < deadline:
            app.processEvents()
            time.sleep(0.02)
        for _ in range(20):
            app.processEvents()
        self.assertTrue(results and results[0].ok, results and results[0].message)
        self.assertEqual(saved[0].framing, "mosaic")
        self.assertTrue(saved[0].spcc)
        self.assertIn("Done", w.status.text())
        self.assertIn("Kept 2 of 3 subs", w.log.toPlainText())
        self.assertTrue(w.go.isVisible() and w.go.isEnabled())
        self.assertFalse(w.cancel.isVisible())
        snap = os.environ.get("EIRINSTACK_SNAPSHOT")
        if snap:
            w.grab().save(snap)
        w.close()

    def test_bad_folder_disables_stack(self):
        from eirinstack.gui import Window

        app = QApplication.instance() or QApplication([])  # noqa: F841 (must stay alive)
        quiet = Hooks(lambda m: None, lambda m: None, lambda l, f: None)
        w = Window(Options(), tempfile.mkdtemp(), Path(tempfile.mkdtemp()), None, None, None, lambda o: None, quiet, "t")
        self.assertIn("no lights folder", w.found.text())
        self.assertFalse(w.go.isEnabled())
        w.close()


if __name__ == "__main__":
    unittest.main()
