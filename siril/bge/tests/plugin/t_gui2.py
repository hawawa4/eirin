import sys, os, time, numpy as np
S = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.environ.get('EIRINBGE_SCRIPT', 'dist_rc/EirinBGE.py')   # the built script to test
OUT = os.environ.get('EIRINBGE_TEST_OUT', '/tmp'); sys.path.insert(0, S + '/stub')
os.environ['QT_QPA_PLATFORM'] = 'offscreen'
from astropy.io import fits
x = fits.getdata(sys.argv[1])
import importlib.util
spec = importlib.util.spec_from_file_location('EB', SCRIPT); EB = importlib.util.module_from_spec(spec)
sys.argv = ['EirinBGE.py']; spec.loader.exec_module(EB)
import sirilpy
sirilpy.SirilInterface.IMG = x
Orig = EB.Engine; EB.Engine = lambda use_gpu=True: Orig(False)
from PyQt6.QtWidgets import QApplication
from PyQt6.QtCore import QTimer
app = QApplication(sys.argv)
def win(): return [w for w in app.topLevelWidgets() if hasattr(w, 'grid')][0]
def ready(w): return w.worker is None and all(k in w.res and not w.res[k]['stale'] for k in w.keys)
st = dict(i=0, t=time.time())
def snap(n): win().grab().save(f'{OUT}/gui2_{n}.png')
def info(w, tag): print(tag, 'keys', w.keys, 'res', sorted(w.res), 'cache', sorted({(k[0], k[3]) for k in w.proc.cache}, key=str), '|', w.info.text())
def act():
    w = win()
    if time.time() < st.get('until', 0):
        return
    if st['i'] == 2 and w.worker is not None and not st.get('mid'):
        st['mid'] = 1; w.ck_neb.setChecked(False); info(w, 'switched back mid-run:'); st['until'] = time.time() + 1.5; return
    if not ready(w):
        if time.time() - st['t'] > 300: print('TIMEOUT'); app.quit()
        return
    i = st['i']; st['i'] += 1; st['t'] = time.time(); st['until'] = time.time() + 1.0
    if i == 0:
        info(w, 'normal:'); snap('normal')
        w.opt_btn['graxpert_plus'].setChecked(True); w.ck_neb.setChecked(True)
        print('  sel after switch:', w.sel, '| visible radios:', [k for k, (rb, d) in w.opt_w.items() if not rb.isHidden()])
    elif i == 1:
        info(w, 'nebula set:'); snap('neb')
        w.sl.setValue(50); w.ck_neb.setChecked(False); w.ck_neb.setChecked(True)   # recompute, then switch mid-run below
        w.ck_neb.setChecked(True)
    elif i == 2:
        info(w, 'after mid-run switch (settled):'); print('  sel:', w.sel); app.quit()
t = QTimer(); t.timeout.connect(act); t.start(100)
EB.run_gui(sirilpy.SirilInterface())
