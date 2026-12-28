"""End-to-end GUI self-test of the built script with a fake Siril (no Siril needed).

    QT_QPA_PLATFORM=offscreen ./py tools/gui_selftest.py data_cache/bench/m15_lin.npy

Checks: default strength (40 linear / 60 stretched), drag-to-pan, following a Siril selection,
Apply with the nebula slider on (undo label without '%', which crashed Siril), and that the
preview equals the applied result. Exits non-zero on failure."""
import os, sys
import numpy as np

sys.argv = sys.argv[:1] + [sys.argv[1], os.devnull, '60']
src = open(os.path.join(os.path.dirname(__file__), 'gui_snapshot.py')).read().split('app.exec = patched_exec')[0]
exec(src)   # defines fake (FakeSiril), mod (the built script), app, orig_exec, img, QTimer

sel = [None]
fake.get_siril_selection = lambda: sel[0]
res = {}


def patched_exec():
    w = [x for x in app.topLevelWidgets() if x.isVisible()][0]
    res['default'] = w.slider.value(); res['linear'] = w.linear; res['vs'] = w.vs
    b0 = w.crop_box
    w._on_drag(40, 60)                       # content follows the mouse: x0 -20, y0 +30 (rows bottom-up)
    res['drag_ok'] = w.crop_box == (min(b0[0] + 30, img.shape[1] - w.prev), max(b0[1] - 20, 0))
    w.view.released.emit()
    sel[0] = (100, 50, 200, 150)             # selection drawn in Siril (x, y from top, w, h)
    w._poll_selection(); res['box_sel'] = w.crop_box
    w.nslider.setValue(20)

    def wait_prev():
        if w.preview_out is None or w.timer.isActive() or w.workers:
            QTimer.singleShot(300, wait_prev); return
        res['prev'] = w.preview_out.copy(); res['box'] = w.crop_box
        w._apply(); QTimer.singleShot(500, wait_apply)

    def wait_apply():
        if w.workers or not w.apply.isEnabled():
            QTimer.singleShot(300, wait_apply); return
        res['box_after'] = w.crop_box
        app.quit()
    QTimer.singleShot(1500, wait_prev)
    return orig_exec()


app.exec = patched_exec
mod.run_gui(fake)
H = img.shape[-2]
y0, x0 = res['box']; p = res['prev']
out, _ = mod.to_working(fake.x)
undo = [l for l in fake.log_lines if l.startswith('undo')]
expect_sel = (H - 50 - 150 + 75 - res['vs'] // 4, 100 + 100 - res['vs'] // 4)
checks = {
    'default strength': res['default'] == (40 if res['linear'] else 60),
    'drag pans': res['drag_ok'],
    'follows selection': res['box_sel'] == expect_sel,
    'keeps area after Apply': res['box_after'] == res['box_sel'],
    'undo label without %': len(undo) == 1 and '%' not in undo[0],
    'preview == Apply': float(np.abs(out[:, y0:y0 + p.shape[1], x0:x0 + p.shape[2]] - p).max()) == 0.0,
}
for k, v in checks.items():
    print(('PASS ' if v else 'FAIL ') + k)
sys.exit(0 if all(checks.values()) else 1)
