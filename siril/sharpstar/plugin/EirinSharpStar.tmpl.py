"""
EirinSharpStar — simple AI star sharpening for Siril
=====================================================
Makes stars smaller, rounder and tighter without dark rings, colour shifts or
touching the background/nebula. Works on linear AND stretched images.

Usage (GUI):  Scripts menu -> EirinSharpStar
Usage (CLI):  pyscript EirinSharpStar.py -strength=60 [-nebula=0] [-cpu]

Files: keep EirinSharpStar_model.pt (PyTorch) and/or EirinSharpStar_model.onnx next to this script.
Part of the Eirin astrophotography tools.
Copyright (c) 2026 hawawa4. License: MIT
"""
# SPDX-License-Identifier: MIT
# Version: @@VERSION@@
import os
import sys
import time
from pathlib import Path

import sirilpy as s
from sirilpy import LogColor

VERSION = "@@VERSION@@"
SCRIPT_DIR = Path(__file__).resolve().parent
MODEL_PT = SCRIPT_DIR / "EirinSharpStar_model.pt"
MODEL_ONNX = SCRIPT_DIR / "EirinSharpStar_model.onnx"

s.ensure_installed("numpy", "scipy")
import numpy as np  # noqa: E402

# AI runtimes must be imported before PyQt6.
HAVE_TORCH = False
HAVE_ORT = False


def _have(mod):
    import importlib.util
    return importlib.util.find_spec(mod) is not None


# Neither runtime in Siril's Python: install ONNX Runtime (CPU, ~20 MB) so the script works out of
# the box. PyTorch is used instead when it is already there (faster on a GPU).
if MODEL_ONNX.exists() and not (MODEL_PT.exists() and _have("torch")) and not _have("onnxruntime"):
    try:
        s.ensure_installed("onnxruntime")
    except Exception as e:  # reported later as "needs PyTorch or ONNX Runtime"
        print(f"EirinSharpStar: could not install onnxruntime: {e}", file=sys.stderr)
if MODEL_PT.exists():
    try:
        import torch  # noqa: F401
        import torch.nn as nn  # noqa: F401
        import torch.nn.functional as F  # noqa: F401
        HAVE_TORCH = True
    except Exception:
        HAVE_TORCH = False
if MODEL_ONNX.exists():
    try:
        import onnxruntime as ort
        HAVE_ORT = True
    except Exception:
        HAVE_ORT = False

# ----------------------------------------------------------------------------- processing core
@@INLINE eirinsharpstar/core.py@@

# ----------------------------------------------------------------------------- network
if HAVE_TORCH:
@@INLINE_INDENT train/model.py@@


class Engine:
    """Runs the network. Preference: PyTorch on GPU > ONNX Runtime (GPU or CPU) > PyTorch on CPU."""

    def __init__(self, use_gpu=True):
        self.backend = None
        if HAVE_TORCH and use_gpu:
            dev = None
            if torch.cuda.is_available():
                dev = torch.device("cuda")
            elif getattr(torch.backends, "mps", None) and torch.backends.mps.is_available():
                dev = torch.device("mps")
            if dev is not None:
                self._init_torch(dev)
        if self.backend is None and HAVE_ORT:
            self._init_ort(use_gpu)
        if self.backend is None and HAVE_TORCH:
            self._init_torch(torch.device("cpu"))
        if self.backend is None:
            raise RuntimeError("EirinSharpStar needs PyTorch (with EirinSharpStar_model.pt) or ONNX Runtime "
                               "(with EirinSharpStar_model.onnx) next to the script.")

    def _init_torch(self, dev):
        ck = torch.load(str(MODEL_PT), map_location="cpu", weights_only=True)
        self.model = SharpUNet(ch=tuple(ck["ch"]), cond_in=int(ck.get("cond_in", 1)))
        self.model.load_state_dict({k: v.float() for k, v in ck["model"].items()})
        self.model.eval().to(dev)
        self.dev = dev
        self.amp = (torch.bfloat16 if torch.cuda.is_bf16_supported() else None) if dev.type == "cuda" else None
        if dev.type == "cuda":
            self.desc = "GPU (" + torch.cuda.get_device_name(0) + ")"
        elif dev.type == "mps":
            self.desc = "GPU (Apple)"
        else:
            torch.set_num_threads(max(1, os.cpu_count() or 1))
            self.desc = "CPU"
        self.tile = 512 if dev.type != "cpu" else 256
        self.backend = "torch"
        self.cond_in = self.model.cond_in

    def _init_ort(self, use_gpu):
        avail = ort.get_available_providers()
        pref = ["CUDAExecutionProvider", "ROCMExecutionProvider", "DmlExecutionProvider",
                "CoreMLExecutionProvider"] if use_gpu else []
        provs = [p for p in pref if p in avail] + ["CPUExecutionProvider"]
        try:
            self.sess = ort.InferenceSession(str(MODEL_ONNX), providers=provs)
        except Exception:
            self.sess = ort.InferenceSession(str(MODEL_ONNX), providers=["CPUExecutionProvider"])
        p0 = self.sess.get_providers()[0]
        gpu = p0 != "CPUExecutionProvider"
        self.desc = "GPU (" + p0.replace("ExecutionProvider", "") + ")" if gpu else "CPU"
        self.tile = 512 if gpu else 256
        self.backend = "ort"
        shp = self.sess.get_inputs()[1].shape
        self.cond_in = int(shp[1]) if len(shp) > 1 and isinstance(shp[1], int) else 1

    def cond(self, strength, n):
        """strength: float (stars) or (stars, nebula). Returns (n, cond_in) float32."""
        v = list(strength) if isinstance(strength, (tuple, list)) else [float(strength)]
        k = self.cond_in
        v = (v + [0.0] * k)[:k]
        return np.tile(np.asarray(v, np.float32)[None], (n, 1))

    def __call__(self, batch, strength):
        if self.backend == "torch":
            with torch.inference_mode():
                t = torch.from_numpy(np.ascontiguousarray(batch, dtype=np.float32)).to(self.dev)
                sv = torch.from_numpy(self.cond(strength, t.shape[0])).to(self.dev)
                if self.amp is not None:
                    with torch.autocast("cuda", dtype=self.amp):
                        o = self.model(t, sv)
                else:
                    o = self.model(t, sv)
                return o.float().clamp(0, 1).cpu().numpy()
        out = self.sess.run(None, {"image": np.ascontiguousarray(batch, dtype=np.float32),
                                   "strength": self.cond(strength, batch.shape[0])})[0]
        return np.clip(out, 0, 1)

    def process(self, img, strength, progress=None, norm=None, linear=None, guard=True, region=None):
        try:
            return sharpen(img, self, strength, tile=self.tile, overlap=64 if self.tile >= 512 else 48,
                           progress=progress, norm=norm, linear=linear, guard=guard, region=region)
        except RuntimeError as e:  # GPU out of memory -> smaller tiles
            if "memory" not in str(e).lower() or self.tile <= 128:
                raise
            if self.backend == "torch" and self.dev.type == "cuda":
                torch.cuda.empty_cache()
            self.tile //= 2
            return self.process(img, strength, progress, norm, linear, guard, region)


# ----------------------------------------------------------------------------- siril helpers
def to_working(arr):
    was_u16 = arr.dtype == np.uint16
    x = arr.astype(np.float32)
    if was_u16:
        x /= 65535.0
    if x.ndim == 2:
        x = x[np.newaxis]
    return x, was_u16


def from_working(x, was_u16, force16, mono):
    if mono:
        x = x[0]
    if was_u16 or force16:
        return np.rint(np.clip(x, 0, 1) * 65535.0).astype(np.uint16)
    return np.ascontiguousarray(x, dtype=np.float32)


DEFAULT_LINEAR, DEFAULT_STRETCHED = 40, 60   # linear data shows dark halos sooner


def strength_from_slider(v):
    return float(v) / 100.0


def write_back(siril, out, was_u16, mono, strength):
    st = strength if isinstance(strength, (tuple, list)) else (strength, 0.0)
    force16 = False
    try:
        force16 = bool(siril.get_siril_config("core", "force_16bit"))
    except Exception:
        pass
    data = from_working(out, was_u16, force16, mono)
    with siril.image_lock():
        if not siril.is_cli():
            # no '%' here: Siril passes the label to printf as a FORMAT string ("% n" = %n -> segfault)
            lbl = f"EirinSharpStar stars {int(round(st[0] * 100))}"
            if len(st) > 1 and st[1] > 0:
                lbl += f" nebula {int(round(st[1] * 100))}"
            siril.undo_save_state(lbl.replace("%", ""))
        siril.set_image_pixeldata(data)


# ----------------------------------------------------------------------------- CLI
def run_cli(siril, args):
    strength, nebula, use_gpu, linear = None, 0.0, True, None

    def pct(v):
        v = float(v)
        return min(max(v / 100.0 if v > 1.0 else v, 0.0), 1.0)   # accept 60 or 0.6
    for a in args:
        if a.startswith("-strength="):
            strength = pct(a.split("=", 1)[1])
        elif a.startswith("-nebula="):
            nebula = pct(a.split("=", 1)[1])
        elif a == "-cpu":
            use_gpu = False
        elif a == "-linear":
            linear = True
        elif a == "-stretched":
            linear = False
    with siril.image_lock():
        raw = siril.get_image_pixeldata()
    img, was_u16 = to_working(raw)
    eng = Engine(use_gpu)
    t = time.time()
    if linear is None:
        linear = looks_linear(img)
    if strength is None:
        strength = (DEFAULT_LINEAR if linear else DEFAULT_STRETCHED) / 100.0
    st = (strength, nebula)
    siril.log(f"EirinSharpStar {VERSION}: stars {strength:.2f}, nebula {nebula:.2f} on {eng.desc}")
    siril.log("EirinSharpStar: treating image as " + ("linear" if linear else "stretched"))
    out = eng.process(img, st, progress=lambda f: siril.update_progress("EirinSharpStar", f), linear=linear)
    write_back(siril, out, was_u16, raw.ndim == 2, st)
    siril.reset_progress()
    siril.log(f"EirinSharpStar done in {time.time() - t:.1f}s", LogColor.GREEN)


# ----------------------------------------------------------------------------- GUI
def run_gui(siril):
    from PyQt6.QtCore import Qt, QThread, QTimer, pyqtSignal
    from PyQt6.QtGui import QGuiApplication, QImage, QPixmap
    from PyQt6.QtWidgets import (QApplication, QCheckBox, QHBoxLayout, QLabel, QMessageBox,
                                 QProgressBar, QPushButton, QSlider, QVBoxLayout, QWidget)

    STYLE = """
    QWidget { background:#262626; color:#e0e0e0; font-size:10pt; }
    QPushButton { background:#3a3a3a; border:1px solid #555; padding:6px 14px; border-radius:4px; }
    QPushButton:hover { background:#474747; }
    QPushButton#apply { background:#2f5d9e; border-color:#3f7fd6; font-weight:bold; }
    QPushButton#apply:hover { background:#3a6fba; }
    QPushButton:disabled { color:#777; }
    QSlider::groove:horizontal { height:6px; background:#444; border-radius:3px; }
    QSlider::sub-page:horizontal { background:#3f7fd6; border-radius:3px; }
    QSlider::handle:horizontal { background:#dcdcdc; width:16px; margin:-6px 0; border-radius:8px; }
    QProgressBar { border:1px solid #555; border-radius:3px; text-align:center; height:14px; }
    QProgressBar::chunk { background:#3f7fd6; }
    QLabel#hint { color:#9a9a9a; font-size:9pt; }
    QLabel#title { font-size:13pt; font-weight:bold; }
    """
    class PanView(QLabel):
        """Preview that can be dragged with the mouse to pan around the image."""
        dragged = pyqtSignal(int, int)      # display-pixel delta (dx, dy)
        released = pyqtSignal()

        def __init__(self):
            super().__init__()
            self._last = None
            self.setCursor(Qt.CursorShape.OpenHandCursor)

        def mousePressEvent(self, e):
            if e.button() == Qt.MouseButton.LeftButton:
                self._last = e.position().toPoint()
                self.setCursor(Qt.CursorShape.ClosedHandCursor)

        def mouseMoveEvent(self, e):
            if self._last is not None:
                p = e.position().toPoint()
                d = p - self._last
                self._last = p
                self.dragged.emit(d.x(), d.y())

        def mouseReleaseEvent(self, e):
            if self._last is not None:
                self._last = None
                self.setCursor(Qt.CursorShape.OpenHandCursor)
                self.released.emit()

    class Worker(QThread):
        done = pyqtSignal(object, int)
        failed = pyqtSignal(str)
        prog = pyqtSignal(float)

        def __init__(self, fn, job):
            super().__init__()
            self.fn, self.job = fn, job

        def run(self):
            try:
                self.done.emit(self.fn(self.prog.emit), self.job)
            except Exception as e:  # report, never crash the GUI
                import traceback
                traceback.print_exc()
                self.failed.emit(str(e))

    class Window(QWidget):
        def __init__(self):
            super().__init__()
            self.setWindowTitle(f"EirinSharpStar {VERSION}")
            self.setStyleSheet(STYLE)
            with siril.image_lock():
                raw = siril.get_image_pixeldata()
            self.mono = raw.ndim == 2
            self.img, self.was_u16 = to_working(raw)
            self.linear = looks_linear(self.img)
            self.norm = norm_params(self.img)
            self.gparams = guard_params(self.img, self.norm)
            self.disp = self._display_params()
            # preview size from the screen height, so the whole window (progress bar included) fits
            scr = QGuiApplication.primaryScreen()
            avail = scr.availableGeometry().height() if scr is not None else 1000
            self.vs = int(np.clip(avail - 420, 320, 640)) // 16 * 16   # displayed size (px), 2x zoom
            self.prev = self.vs // 2                                     # image pixels shown
            self._pan = (0.0, 0.0)
            self.applying = False
            from_sel = self._pick_region()
            self.engine = Engine(True)
            self.engine_gpu = True
            self.job = 0
            self.workers = []
            self.preview_out = None
            self.comparing = False

            title = QLabel("EirinSharpStar"); title.setObjectName("title")
            sub = QLabel("Tighter, rounder stars. Background and noise are left untouched.")
            sub.setObjectName("hint")
            self.view = PanView(); self.view.setFixedSize(self.vs, self.vs)
            self.view.setToolTip("Drag to move around the image.")
            self.view.dragged.connect(self._on_drag)
            self.view.released.connect(self._schedule)
            self.view.setAlignment(Qt.AlignmentFlag.AlignCenter)
            self.view.setStyleSheet("background:#111; border:1px solid #444;")

            self.slider = QSlider(Qt.Orientation.Horizontal)
            d0 = DEFAULT_LINEAR if self.linear else DEFAULT_STRETCHED
            self.slider.setRange(0, 100); self.slider.setValue(d0)
            self.slider_touched = False
            self.slider.setToolTip(f"Default {DEFAULT_LINEAR}% for linear images (dark halos appear sooner), "
                                   f"{DEFAULT_STRETCHED}% for stretched ones.")
            self.val = QLabel(f"{d0}%"); self.val.setFixedWidth(42)
            row = QHBoxLayout()
            lbl = QLabel("Star sharpening"); lbl.setFixedWidth(120)
            row.addWidget(lbl); row.addWidget(self.slider, 1); row.addWidget(self.val)
            self.nslider = QSlider(Qt.Orientation.Horizontal)
            self.nslider.setRange(0, 100); self.nslider.setValue(0)
            self.nval = QLabel("0%"); self.nval.setFixedWidth(42)
            nrow = QHBoxLayout()
            nlbl = QLabel("Nebula & detail"); nlbl.setFixedWidth(120)
            nlbl.setToolTip("Also sharpen non-stellar detail (nebula, galaxies). 0% = stars only.")
            nrow.addWidget(nlbl); nrow.addWidget(self.nslider, 1); nrow.addWidget(self.nval)
            self.has_nebula = self.engine.cond_in >= 2
            ends = QHBoxLayout()
            a = QLabel("gentle"); a.setObjectName("hint"); b = QLabel("strong"); b.setObjectName("hint")
            ends.addSpacing(124); ends.addWidget(a); ends.addStretch(1); ends.addWidget(b); ends.addSpacing(46)

            self.compare = QPushButton("Hold to compare with original")
            self.compare.pressed.connect(lambda: self._set_compare(True))
            self.compare.released.connect(lambda: self._set_compare(False))
            self.lin_cb = QCheckBox("Image is linear (not stretched yet)")
            self.lin_cb.setChecked(self.linear)
            self.lin_cb.setToolTip("Detected automatically. Untick if your image is already stretched.")
            self.lin_cb.toggled.connect(self._lin_toggled)
            self.gpu = QCheckBox("Use GPU")
            self.gpu.setChecked(True)
            self.gpu.toggled.connect(lambda _: self._schedule())
            self.status = QLabel(""); self.status.setObjectName("hint")
            self.bar = QProgressBar(); self.bar.setRange(0, 1000); self.bar.setValue(0)
            sp = self.bar.sizePolicy(); sp.setRetainSizeWhenHidden(True); self.bar.setSizePolicy(sp)
            self.bar.setVisible(False)
            self.apply = QPushButton("Apply"); self.apply.setObjectName("apply")
            self.close_b = QPushButton("Close")
            self.apply.clicked.connect(self._apply)
            self.close_b.clicked.connect(self.close)

            self.info = info = QLabel(""); self._set_info(from_sel)
            info.setObjectName("hint"); info.setWordWrap(True)

            lay = QVBoxLayout(self)
            lay.addWidget(title); lay.addWidget(sub); lay.addWidget(self.view, 0, Qt.AlignmentFlag.AlignHCenter)
            lay.addWidget(info)
            lay.addLayout(row); lay.addLayout(ends)
            if self.has_nebula:
                lay.addLayout(nrow)
            r2 = QHBoxLayout(); r2.addWidget(self.compare); r2.addStretch(1); r2.addWidget(self.lin_cb)
            r2.addWidget(self.gpu)
            lay.addLayout(r2)
            lay.addWidget(self.bar); lay.addWidget(self.status)
            r3 = QHBoxLayout(); r3.addStretch(1); r3.addWidget(self.close_b); r3.addWidget(self.apply)
            lay.addLayout(r3)

            self.timer = QTimer(self); self.timer.setSingleShot(True); self.timer.setInterval(250)
            self.timer.timeout.connect(self._run_preview)
            self.slider.valueChanged.connect(self._slider)
            self.nslider.valueChanged.connect(self._nslider)
            self.sel_timer = QTimer(self); self.sel_timer.setInterval(600)
            self.sel_timer.timeout.connect(self._poll_selection); self.sel_timer.start()
            self._show(self.crop)
            self._schedule()

        # -- helpers
        def _set_info(self, from_sel):
            t = "Linear images are auto-stretched for display only.  " if self.linear else ""
            t += ("Previewing your Siril selection. " if from_sel else "") + \
                "Drag the preview to move around, or draw a selection in Siril to jump there."
            self.info.setText(t)

        def _set_box(self, y0, x0):
            """Top-left (array rows are bottom-up, as Siril stores them) of the preview area."""
            C, H, W = self.img.shape
            y0 = int(np.clip(y0, 0, max(0, H - self.prev)))
            x0 = int(np.clip(x0, 0, max(0, W - self.prev)))
            self.crop_box = (y0, x0)
            self.crop = self.img[:, y0:y0 + self.prev, x0:x0 + self.prev]

        def _selection(self):
            try:
                sel = siril.get_siril_selection()
            except Exception:
                return None
            if sel and sel[2] >= 16 and sel[3] >= 16:
                return tuple(int(v) for v in sel)
            return None

        def _center_on(self, sel):
            H = self.img.shape[1]
            x, y, w, h = sel                     # Siril selection: y from the TOP
            r0 = H - y - h
            self._set_box(r0 + h // 2 - self.prev // 2, x + w // 2 - self.prev // 2)

        def _moved(self):
            self.job += 1                        # drop any preview still running for the old area
            self.preview_out = None
            self._show(self.crop)

        def _on_drag(self, dx, dy):
            if self.applying:
                return
            # the content follows the mouse; display is 2x and vertically flipped w.r.t. the array
            py, px = self._pan[0] + dy / 2.0, self._pan[1] - dx / 2.0
            iy, ix = int(py), int(px)
            self._pan = (py - iy, px - ix)
            if iy or ix:
                self._set_box(self.crop_box[0] + iy, self.crop_box[1] + ix)
                self._moved()

        def _poll_selection(self):
            """Follow the selection drawn in Siril while the dialog is open."""
            if self.applying:
                return                           # never talk to Siril while Apply is using the connection
            sel = self._selection()
            if sel == self.last_sel:
                return
            self.last_sel = sel
            if sel:
                self._center_on(sel)
                self._moved()
                self._schedule()
            self._set_info(sel is not None)
        def _display_params(self):
            """Display stretch (only for linear images), from the full image."""
            if not self.linear:
                return None
            ps = []
            for ch in self.img:
                c = ch[::4, ::4]
                med = float(np.median(c)); mad = float(np.median(np.abs(c - med))) * 1.4826
                sh = max(med - 2.8 * mad, 0.0)
                ps.append((sh, mtf_for(0.25, max(med - sh, 1e-6) / (1 - sh))))
            return ps

        def _pick_region(self):
            """Siril's selection if there is one, else the densest star field near the centre."""
            C, H, W = self.img.shape
            sel = self._selection()
            self.last_sel = sel
            if sel:
                self._center_on(sel)
                return True
            lum = self.img.mean(0)
            f = 4
            b = lum[: H // f * f, : W // f * f].reshape(H // f, f, W // f, f).mean((1, 3))
            hp = b - np.median(b)
            sc = np.clip(hp / (np.std(hp) + 1e-9), 0, 20)
            k = self.prev // f
            best, cy, cx = -1, H // 2, W // 2
            for yy in range(max(0, b.shape[0] // 2 - 2 * k), min(b.shape[0] - k, b.shape[0] // 2 + k), max(1, k // 2)):
                for xx in range(max(0, b.shape[1] // 2 - 2 * k), min(b.shape[1] - k, b.shape[1] // 2 + k), max(1, k // 2)):
                    v = float(sc[yy:yy + k, xx:xx + k].sum())
                    if v > best:
                        best, cy, cx = v, (yy + k // 2) * f, (xx + k // 2) * f
            self._set_box(cy - self.prev // 2, cx - self.prev // 2)
            return False

        def _to_qimage(self, x):
            if self.disp is not None:
                x = np.stack([mtf(m, np.clip((c - sh) / (1 - sh), 0, 1)) for c, (sh, m) in zip(x, self.disp)])
            if x.shape[0] == 1:
                x = np.repeat(x, 3, 0)
            u8 = (np.clip(x, 0, 1) * 255 + 0.5).astype(np.uint8)
            u8 = np.ascontiguousarray(np.flipud(u8.transpose(1, 2, 0)))  # Siril rows are bottom-up
            h, w = u8.shape[:2]
            self._buf = u8
            return QImage(u8.data, w, h, 3 * w, QImage.Format.Format_RGB888)

        def _show(self, x):
            pm = QPixmap.fromImage(self._to_qimage(x))
            self.view.setPixmap(pm.scaled(self.vs, self.vs, Qt.AspectRatioMode.KeepAspectRatio,
                                          Qt.TransformationMode.FastTransformation))

        def _get_engine(self):
            g = self.gpu.isChecked()
            if self.engine is None or self.engine_gpu != g:
                self.engine = Engine(g); self.engine_gpu = g
            return self.engine

        # -- events
        def _lin_toggled(self, on):
            self.linear = on
            if not self.slider_touched:          # follow the linear/stretched default until the user picks
                self.slider.blockSignals(True)
                v = DEFAULT_LINEAR if on else DEFAULT_STRETCHED
                self.slider.setValue(v); self.val.setText(f"{v}%")
                self.slider.blockSignals(False)
            self._set_info(self.last_sel is not None)
            self.disp = self._display_params()
            self._show(self.crop if self.preview_out is None else self.preview_out)
            self._schedule()

        def _strengths(self):
            n = self.nslider.value() / 100.0 if self.has_nebula else 0.0
            return (strength_from_slider(self.slider.value()), n)

        def _nslider(self, v):
            self.nval.setText(f"{v}%")
            self._schedule()

        def _slider(self, v):
            self.slider_touched = True
            self.val.setText(f"{v}%")
            self._schedule()

        def _schedule(self):
            self.timer.start()

        def _set_compare(self, on):
            self.comparing = on
            self._show(self.crop if on or self.preview_out is None else self.preview_out)

        def _run_preview(self):
            self.job += 1
            job, st = self.job, self._strengths()
            self.status.setText("Updating preview…")
            (y0, x0), img = self.crop_box, self.img
            h, w = self.crop.shape[1:]

            def fn(_p):
                eng = self._get_engine()
                # region mode runs exactly the tiles the full image uses there: preview == final result
                out = eng.process(img, st, norm=self.norm, linear=self.linear, guard=self.gparams,
                                  region=(y0, y0 + h, x0, x0 + w))
                return out, eng.desc
            self._start(fn, job, self._preview_done)

        def _start(self, fn, job, slot):
            w = Worker(fn, job)
            w.done.connect(slot)
            w.failed.connect(self._failed)
            w.prog.connect(lambda f: self.bar.setValue(int(f * 1000)))
            w.finished.connect(lambda: self.workers.remove(w) if w in self.workers else None)
            self.workers.append(w)
            w.start()

        def _preview_done(self, res, job):
            if job != self.job:
                return
            self.preview_out, desc = res
            if not self.comparing:
                self._show(self.preview_out)
            self.status.setText(f"Preview ready · running on {desc}")

        def _failed(self, msg):
            self.applying = False
            self.status.setText("Error: " + msg)
            self.bar.setVisible(False)
            self.apply.setEnabled(True)

        def _apply(self):
            self.apply.setEnabled(False)
            self.applying = True
            self.job += 1
            st = self._strengths()
            self.status.setText("Sharpening the whole image…")
            self.bar.setValue(0); self.bar.setVisible(True)
            img = self.img

            def fn(p):
                eng = self._get_engine()
                t = time.time()
                out = eng.process(img, st, progress=lambda f: (p(f), siril.update_progress("EirinSharpStar", f)),
                                  norm=self.norm, linear=self.linear, guard=self.gparams)
                write_back(siril, out, self.was_u16, self.mono, st)
                siril.reset_progress()
                return time.time() - t
            self._start(fn, self.job, self._apply_done)

        def _apply_done(self, dt, job):
            siril.log(f"EirinSharpStar {VERSION}: applied stars {self.slider.value()}%, nebula {self.nslider.value()}% "
                      f"in {dt:.1f}s", LogColor.GREEN)
            self.status.setText(f"Applied in {dt:.1f}s. Use Siril's Undo to revert.")
            self.bar.setVisible(False)
            self.applying = False
            # continue from the new image so repeated applications are previewed correctly
            with siril.image_lock():
                raw = siril.get_image_pixeldata()
            self.img, _ = to_working(raw)
            self.norm = norm_params(self.img)
            self.gparams = guard_params(self.img, self.norm)
            self._set_box(*self.crop_box)        # keep the area the user was looking at
            self.preview_out = None
            self._show(self.crop)
            self.apply.setEnabled(True)
            self._schedule()

    app = QApplication.instance() or QApplication(sys.argv)
    app.setStyle("Fusion")
    try:
        w = Window()
    except Exception as e:
        siril.error_messagebox(f"EirinSharpStar could not start: {e}")
        return
    w.show()
    app.exec()


def main():
    try:
        siril = s.SirilInterface()
        siril.connect()
    except s.SirilConnectionError:
        print("EirinSharpStar must be started from Siril.", file=sys.stderr)
        sys.exit(1)
    try:
        siril.cmd("requires", "1.4.0")
    except s.CommandError:
        sys.exit(1)
    if not siril.is_image_loaded():
        siril.error_messagebox("EirinSharpStar: please load an image first.")
        sys.exit(1)
    try:
        kw = siril.get_image_keywords()
        if getattr(kw, "bayer_pattern", "") and siril.get_image_shape()[0] == 1:
            siril.error_messagebox("EirinSharpStar: this image is not debayered yet.")
            sys.exit(1)
    except Exception:
        pass
    args = sys.argv[1:]
    try:
        if any(a.startswith("-") for a in args) or siril.is_cli():
            run_cli(siril, args)
        else:
            run_gui(siril)
    except s.ProcessingThreadBusyError:
        siril.error_messagebox("Siril is busy — please wait for the current operation to finish.")
    except s.ImageDialogOpenError:
        siril.error_messagebox("Please close Siril's open processing dialog first.")
    finally:
        try:
            siril.reset_progress()
        except Exception:
            pass


if __name__ == "__main__":
    main()
