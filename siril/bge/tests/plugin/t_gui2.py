""""Large nebula in the frame", offscreen: it switches the option set, maps the selection and frees the other set's
results and pass caches, also when switched while computing.
    ./py tests/plugin/t_gui2.py IMAGE.fit
"""
import os
import sys
import time

os.environ['QT_QPA_PLATFORM'] = 'offscreen'
from astropy.io import fits
from harness import OUT, load_script

IMAGE = os.path.abspath(sys.argv[1])
EB = load_script()
import sirilpy  # noqa: E402
from PyQt6.QtCore import QTimer  # noqa: E402
from PyQt6.QtWidgets import QApplication  # noqa: E402

NORMAL = ['general', 'graxpert', 'graxpert_plus']
NEBULA = ['nebula', 'graxpert', 'graxpert_plus_nebula']
sirilpy.SirilInterface.IMG = fits.getdata(IMAGE)
app = QApplication(sys.argv)
state = dict(i=0, t=time.time(), until=0, mid=False, error=None, done=False)


def win():
    return [w for w in app.topLevelWidgets() if hasattr(w, 'grid')][0]


def ready(w):
    return w.worker is None and all(k in w.res and not w.res[k]['stale'] for k in w.keys)


def check_set(w, keys):
    """Only this option set is shown, computed and cached."""
    assert w.keys == keys, w.keys
    assert [k for k, (rb, _) in w.opt_w.items() if not rb.isHidden()] == keys
    assert set(w.res) == set(keys), set(w.res)
    assert {(k[0], k[3]) for k in w.proc.cache} <= EB.Processor.uses(keys), w.proc.cache.keys()
    print('option set', keys, '|', w.info.text())


def step(w, i):
    if i == 0:
        check_set(w, NORMAL)
        w.opt_btn['graxpert_plus'].setChecked(True)
        w.ck_neb.setChecked(True)
        assert w.sel == 'graxpert_plus_nebula', w.sel
    elif i == 1:
        check_set(w, NEBULA)
        assert win().grab().save(f'{OUT}/gui2_neb.png')
        w.sl.setValue(50)                             # recompute; act() switches back while it runs
    else:
        assert state['mid'], 'never switched while computing'
        check_set(w, NORMAL)
        assert w.sel == 'graxpert_plus', w.sel
        state['done'] = True
        app.quit()


def act():
    if state['done'] or state['error'] or time.time() < state['until']:
        return
    try:
        w = win()
        if state['i'] == 2 and w.worker is not None and not state['mid']:
            state.update(mid=True, until=time.time() + 1.5)
            w.ck_neb.setChecked(False)
            return
        if not ready(w):
            assert time.time() - state['t'] < 300, 'timed out'
            return
        i = state['i']
        state.update(i=i + 1, t=time.time(), until=time.time() + (0 if i == 1 else 1))
        step(w, i)
    except BaseException as e:                        # an exception in a Qt slot would abort without a summary
        state['error'] = e
        app.quit()


timer = QTimer()
timer.timeout.connect(act)
timer.start(50)
EB.run_gui(sirilpy.SirilInterface())
if state['error']:
    raise state['error']
assert state['done'], 'the window closed early'
print('OK')
