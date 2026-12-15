import sys, os, time, numpy as np
S = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.environ.get('EIRINBGE_SCRIPT', 'dist_rc/EirinBGE.py')   # the built script to test
OUT = os.environ.get('EIRINBGE_TEST_OUT', '/tmp')
sys.path.insert(0, S + '/stub')
os.environ['QT_QPA_PLATFORM'] = 'offscreen'
from astropy.io import fits
f = sys.argv[1]; MODE = sys.argv[2] if len(sys.argv) > 2 else ''
x = fits.getdata(f)
import importlib.util
spec = importlib.util.spec_from_file_location('EB', SCRIPT); EB = importlib.util.module_from_spec(spec)
sys.argv = ['EirinBGE.py']; spec.loader.exec_module(EB)
import sirilpy
sirilpy.SirilInterface.IMG = x
Orig = EB.Engine
EB.Engine = lambda use_gpu=True: Orig(False)
from PyQt6.QtWidgets import QApplication
from PyQt6.QtCore import QTimer
app = QApplication(sys.argv)
steps = []
def win():
    return [w for w in app.topLevelWidgets() if hasattr(w, 'grid')][0]
def ready(w):
    return w.worker is None and all(k in w.res and not w.res[k]['stale'] for k in w.keys)
state = dict(i=0, t0=time.time(), t=time.time())
def snap(name):
    win().grab().save(f'{OUT}/gui_{MODE}{name}.png'); print('saved', name, '|', win().info.text())
def act():
    w = win()
    if not ready(w):
        if time.time() - state['t'] > 300: print('TIMEOUT'); app.quit()
        return
    i = state['i']; state['i'] += 1; state['t'] = time.time()
    if i == 0 and MODE == 'crop' and not w.ck_crop.isChecked():
        state['i'] = 0; w.ck_crop.setChecked(True); return
    if i == 0:
        print('first full set in %.1fs' % (time.time() - state['t0'])); snap('compare')
        w._clicked(2, 0.5, 0.5); w._dclicked(2, 0.62, 0.3); snap('compare_zoom')
        print('selected', w.sel, '|', w.lbl_sel.text(), w.b_apply.isEnabled())
        w._dclicked(2, 0.5, 0.5)
        w.view_grp.button(1).setChecked(True); w.show_grp.button(2).setChecked(True); snap('single_bg')
        w.show_grp.button(0).setChecked(True); snap('single_res')
        w.view_grp.button(0).setChecked(True)
        w.sl.setValue(30)
    elif i == 1:
        snap('compare_s30')
        w.opt_btn['graxpert_plus'].setChecked(True); w.ck_bg.setChecked(True)
        w._apply()
        out = sirilpy.SirilInterface.OUT
        print('applied: out', None if out is None else (out.shape, out.dtype), 'logs:', sirilpy.SirilInterface.LOGS[-2:])
        QTimer.singleShot(200, app.quit)
t = QTimer(); t.timeout.connect(act); t.start(300)
os.chdir(OUT)
EB.run_gui(sirilpy.SirilInterface())
