"""The window, offscreen: every option computed, select, synced zoom, single view, background view, Strength,
Apply (+ background FITS). Screenshots go to the test output folder.
    ./py tests/plugin/t_gui.py IMAGE.fit [PREFIX]
"""
import os
import sys
import time

os.environ['QT_QPA_PLATFORM'] = 'offscreen'
from astropy.io import fits
from harness import OUT, load_script

IMAGE = os.path.abspath(sys.argv[1])
PREFIX = sys.argv[2] if len(sys.argv) > 2 else ''
EB = load_script()
import sirilpy  # noqa: E402
from PyQt6.QtCore import QTimer  # noqa: E402
from PyQt6.QtWidgets import QApplication  # noqa: E402

SI = sirilpy.SirilInterface
SI.IMG = fits.getdata(IMAGE)
app = QApplication(sys.argv)
state = dict(i=0, start=time.time(), t=time.time(), error=None, done=False)


def win():
    return [w for w in app.topLevelWidgets() if hasattr(w, 'grid')][0]


def ready(w):
    return w.worker is None and all(k in w.res and not w.res[k]['stale'] for k in w.keys)


def snap(name):
    path = f'{OUT}/gui_{PREFIX}{name}.png'
    assert win().grab().save(path), path
    print('saved', path)


def step(w, i):
    if i == 0:
        print(f"first full set in {time.time() - state['start']:.1f}s |", w.info.text())
        assert w.keys == ['general', 'graxpert', 'graxpert_plus'], w.keys
        snap('compare')
        w._clicked(2, 0.5, 0.5)
        assert w.sel == 'graxpert' and w.b_apply.isEnabled()
        w._dclicked(2, 0.62, 0.3)
        assert w.zoom is not None
        snap('compare_zoom')
        w._dclicked(2, 0.5, 0.5)
        assert w.zoom is None
        w.view_grp.button(1).setChecked(True)
        w.show_grp.button(2).setChecked(True)
        snap('single_bg')
        w.show_grp.button(0).setChecked(True)
        snap('single_res')
        w.view_grp.button(0).setChecked(True)
        w.sl.setValue(30)
        w._apply()
        assert SI.OUT is None                         # nothing is applied until it is recomputed
    else:
        snap('compare_s30')
        w.opt_btn['graxpert_plus'].setChecked(True)
        w.ck_bg.setChecked(True)
        shape = (w.H, w.W)
        w._apply()
        assert SI.OUT is not None and SI.OUT.shape[-2:] == shape, (SI.OUT, shape)
        assert any('applied: GraXpert + EirinBGE, strength 30' in m for m in SI.LOGS), SI.LOGS
        assert os.path.exists(os.path.join(OUT, 'test_eirinbge_background.fit'))
        state['done'] = True
        QTimer.singleShot(200, app.quit)


def act():
    if state['done'] or state['error']:
        return
    try:
        w = win()
        if not ready(w):
            assert time.time() - state['t'] < 300, 'timed out'
            return
        i = state['i']
        state.update(i=i + 1, t=time.time())
        step(w, i)
    except BaseException as e:                        # an exception in a Qt slot would abort without a summary
        state['error'] = e
        app.quit()


timer = QTimer()
timer.timeout.connect(act)
timer.start(300)
os.chdir(OUT)                                         # the background FITS goes to the working directory
if os.path.exists('test_eirinbge_background.fit'):
    os.remove('test_eirinbge_background.fit')
EB.run_gui(SI())
if state['error']:
    raise state['error']
assert state['done'], 'the window closed early'
print('OK')
