"""Render the plugin GUI offscreen with a fake Siril connection and save a screenshot.
    QT_QPA_PLATFORM=offscreen ./py tools/gui_snapshot.py image.npy out.png [slider]"""
import importlib.util, sys, time
import numpy as np

img = np.load(sys.argv[1]); out_png = sys.argv[2]
slider = int(sys.argv[3]) if len(sys.argv) > 3 else 60

class FakeSiril:
    def __init__(self, x): self.x = x.copy(); self.log_lines = []
    def image_lock(self):
        class L:
            def __enter__(s): return s
            def __exit__(s, *a): return False
        return L()
    def get_image_pixeldata(self, **k): return self.x.copy()
    def set_image_pixeldata(self, a): self.x = a
    def get_siril_selection(self): return None
    def get_siril_config(self, *a): return False
    def is_cli(self): return False
    def undo_save_state(self, m): self.log_lines.append('undo ' + m)
    def update_progress(self, *a): pass
    def reset_progress(self): pass
    def log(self, m, *a): self.log_lines.append(m)

spec = importlib.util.spec_from_file_location('EirinSharpStar', 'dist/EirinSharpStar/EirinSharpStar.py')
mod = importlib.util.module_from_spec(spec); spec.loader.exec_module(mod)
from PyQt6.QtCore import QTimer
from PyQt6.QtWidgets import QApplication
fake = FakeSiril(img)
app = QApplication.instance() or QApplication(sys.argv)
orig_exec = app.exec
def patched_exec():
    w = [x for x in app.topLevelWidgets() if x.isVisible()][0]
    w.slider.setValue(slider)
    def snap():
        if w.preview_out is None:
            QTimer.singleShot(300, snap); return
        w.grab().save(out_png); app.quit()
    QTimer.singleShot(1500, snap)
    return orig_exec()
app.exec = patched_exec
mod.run_gui(fake)
print('saved', out_png)
