"""
EirinBGE — AI background & gradient extraction for Siril, with stacking-edge repair
==================================================================================
Removes light-pollution gradients, vignetting residue, dust-donut rings and the stepped
"banding" that stacking leaves at the borders (regions covered by fewer subframes,
different nights, field rotation). Works on LINEAR images (before or after SPCC).

Usage (GUI):  Scripts menu -> EirinBGE. Shows every option side by side; pick one and Apply.
Usage (CLI):  pyscript EirinBGE.py [-option=NAME] [-strength=67] [-noedges] [-nocrop] [-notrim] [-keepbg] [-cpu]
              -option: general (default) = flattest background; nebula = keeps large faint nebulosity;
              graxpert = GraXpert alone; graxpert_plus = GraXpert, then EirinBGE removes the colour blotches and
              gradients it leaves; graxpert_plus_nebula = the same for large nebulae (keeps the nebulosity).
              The GraXpert options need GraXpert's AI model (Siril's GraXpert-AI script downloads it).
              -strength 0..100: 0 = gentlest (keeps the most faint signal), 33 = one pass,
              67 = two passes (default), 100 = three passes (strong light pollution).
              By default the image is cropped to the data area and noisy low-coverage edges are trimmed first;
              -notrim: crop only; -nocrop: neither.
Files: keep EirinBGE_global.(pt|onnx) next to this script.
License: MIT
"""
# SPDX-License-Identifier: MIT
# Version: @@VERSION@@
import math
import os
import sys
import time
from pathlib import Path

import sirilpy as s
from sirilpy import LogColor

VERSION = "@@VERSION@@"
SCRIPT_DIR = Path(__file__).resolve().parent
PT_A = SCRIPT_DIR / "EirinBGE_global.pt"
ONNX_A = SCRIPT_DIR / "EirinBGE_global.onnx"

s.ensure_installed("numpy")
import numpy as np  # noqa: E402

# AI runtimes must be imported before PyQt6.
HAVE_TORCH = False
HAVE_ORT = False


def _have(mod):
    import importlib.util
    return importlib.util.find_spec(mod) is not None


# Neither runtime in Siril's Python: install ONNX Runtime (CPU, ~20 MB) so the script works out of
# the box. PyTorch is used instead when it is already there (faster on a GPU).
if ONNX_A.exists() and not (PT_A.exists() and _have("torch")) and not _have("onnxruntime"):
    try:
        s.ensure_installed("onnxruntime")
    except Exception as e:  # reported later as "needs PyTorch or ONNX Runtime"
        print(f"EirinBGE: could not install onnxruntime: {e}", file=sys.stderr)
if PT_A.exists():
    try:
        import torch  # noqa: F401
        import torch.nn as nn  # noqa: F401
        import torch.nn.functional as F  # noqa: F401
        HAVE_TORCH = True
    except Exception:
        HAVE_TORCH = False
if ONNX_A.exists():
    try:
        import onnxruntime as ort
        HAVE_ORT = True
    except Exception:
        HAVE_ORT = False

DEFAULT_STRENGTH = 67

# The options shown side by side. smooth = interior smoothing (large-nebula mode, see smooth_interior);
# gx = GraXpert first, then EirinBGE removes its colour blotches and cleans up the brightness.
NEB = (0.08, 0.06, 3, 0.15)     # large-nebula interior smoothing (see smooth_interior)
OPTIONS = [
    dict(key="general", name="General", smooth=None, gx=False, modes=("normal",),
         desc="Flattest background. Best against colour blotches, banding and strong gradients."),
    dict(key="nebula", name="Large nebulae", smooth=NEB, gx=False, modes=("neb",),
         desc="Keeps large faint nebulosity; still removes gradients at the edges."),
    dict(key="graxpert", name="GraXpert", smooth=None, gx=True, gx_only=True, modes=("normal", "neb"),
         desc="GraXpert's AI extraction alone, as Siril's GraXpert-AI script runs it.",
         tip="Smoothing 0.5. Strength and edge repair don't apply to this option."),
    dict(key="graxpert_plus", name="GraXpert + EirinBGE", smooth=None, gx=True, modes=("normal",),
         desc="GraXpert's extraction, then EirinBGE removes the colour blotches and gradients it leaves."),
    dict(key="graxpert_plus_nebula", name="GraXpert + EirinBGE, large nebulae", smooth=NEB, gx=True, combo=True,
         modes=("neb",),
         desc="GraXpert's extraction; EirinBGE removes its colour blotches, and only the gradients that span the "
              "frame or sit at the edges."),
]
# the same slot in the other mode (selection follows when "Large nebula in the frame" is switched)
PAIR = {"general": "nebula", "nebula": "general", "graxpert": "graxpert",
        "graxpert_plus": "graxpert_plus_nebula", "graxpert_plus_nebula": "graxpert_plus"}
OPT = {o["key"]: o for o in OPTIONS}


# ----------------------------------------------------------------------------- GraXpert's model
@@INLINE eirinbge/graxpert_model.py@@


def prepare_graxpert(siril):
    """GraXpert's model is there but ONNX Runtime isn't (EirinBGE itself runs on PyTorch): install it.
    Call before PyQt6 is imported."""
    if find_model(siril) is None or _have("onnxruntime"):
        return
    try:
        s.ensure_installed("onnxruntime")
        import onnxruntime  # noqa: F401
    except Exception as e:  # available() then says why the GraXpert options are off
        print(f"EirinBGE: could not install onnxruntime: {e}", file=sys.stderr)


# ----------------------------------------------------------------------------- preprocessing
@@INLINE eirinbge/prep.py@@

# ----------------------------------------------------------------------------- pipeline
@@INLINE eirinbge/pipeline.py@@

# ----------------------------------------------------------------------------- networks
if HAVE_TORCH:
@@INLINE_INDENT train/model.py@@


class Engine:
    """Runs the network. Preference: PyTorch GPU > ONNX Runtime (GPU or CPU) > PyTorch CPU."""

    def __init__(self, use_gpu=True):
        self.backend = None
        if HAVE_TORCH and use_gpu:
            dev = None
            if torch.cuda.is_available():
                dev = torch.device("cuda")
            elif getattr(torch.backends, "mps", None) and torch.backends.mps.is_available():
                dev = torch.device("mps")
            if dev is not None:
                try:
                    self._init_torch(dev)
                except Exception as e:
                    print(f"EirinBGE: GPU init failed ({e}), falling back", file=sys.stderr)
                    self.backend = None
        if self.backend is None and HAVE_ORT:
            self._init_ort(use_gpu)
        if self.backend is None and HAVE_TORCH:
            self._init_torch(torch.device("cpu"))
        if self.backend is None:
            raise RuntimeError("EirinBGE needs PyTorch (with EirinBGE_global.pt) or ONNX Runtime "
                               "(with EirinBGE_global.onnx) next to the script.")

    def _init_torch(self, dev):
        def load(path, cls):
            if not path.exists():
                return None
            ck = torch.load(str(path), map_location="cpu", weights_only=True)
            m = cls(ch=tuple(ck["ch"]))
            m.load_state_dict({k: v.float() for k, v in ck["model"].items()})
            return m.eval().to(dev)
        self.mA = load(PT_A, BGNet)
        self.dev = dev
        if dev.type == "cuda":
            self.desc = "GPU (" + torch.cuda.get_device_name(0) + ")"
        elif dev.type == "mps":
            self.desc = "GPU (Apple)"
        else:
            torch.set_num_threads(max(1, os.cpu_count() or 1))
            self.desc = "CPU"
        self.backend = "torch"
        self.multA = self.mA.mult

    def _init_ort(self, use_gpu):
        avail = ort.get_available_providers()
        pref = ["CUDAExecutionProvider", "ROCMExecutionProvider", "DmlExecutionProvider",
                "CoreMLExecutionProvider"] if use_gpu else []
        provs = [p for p in pref if p in avail] + ["CPUExecutionProvider"]

        def sess(path):
            if not path.exists():
                return None
            try:
                return ort.InferenceSession(str(path), providers=provs)
            except Exception:
                return ort.InferenceSession(str(path), providers=["CPUExecutionProvider"])
        self.sA = sess(ONNX_A)
        p0 = self.sA.get_providers()[0]
        self.desc = "GPU (" + p0.replace("ExecutionProvider", "") + ")" if p0 != "CPUExecutionProvider" else "CPU"
        self.backend = "ort"
        self.multA = 32

    def _pad(self, x, m):
        h, w = x.shape[-2:]
        H, W = -(-h // m) * m, -(-w // m) * m
        if (H, W) != (h, w):
            x = np.pad(x, ((0, 0), (0, 0), (0, H - h), (0, W - w)), mode="edge")
        return x, h, w

    def runA(self, feat, cond):
        x, h, w = self._pad(np.ascontiguousarray(feat, np.float32), self.multA)
        if self.backend == "torch":
            with torch.inference_mode():
                o = self.mA(torch.from_numpy(x).to(self.dev), torch.from_numpy(np.ascontiguousarray(cond, np.float32)).to(self.dev))
                o = o.float().cpu().numpy()
        else:
            o = self.sA.run(None, {"feat": x, "cond": np.ascontiguousarray(cond, np.float32)})[0]
        return o[..., :h, :w]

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


def looks_stretched(img):
    v = img[img != 0]
    return v.size > 0 and float(np.median(v)) > 0.25


class Cancelled(Exception):
    pass


class Processor:
    """Holds the image; computes each option's correction (out = x - corr on valid pixels) and caches the
    passes, so moving the Strength slider within the multi-pass range only re-blends cached passes.
    gx: path of GraXpert's model, or None when the GraXpert options are not available."""

    def __init__(self, img, eng, gx=None):
        self.img = img
        self.eng = eng
        self.gx = gx
        self.mono = img.shape[0] == 1
        self.x = np.repeat(img, 3, 0) if self.mono else img
        self.v = valid_mask_np(self.x)
        self.x = np.where(np.isfinite(self.x), self.x, 0).astype(np.float32)
        self.cache = {}
        self.g = None
        # big images: don't keep the passes of every option (each one is a full-size image)
        self.keep = self.x[0].size <= 16_000_000

    def _bg(self, base, strength, edges, smooth, progress):
        x, v = (self.x, self.v) if base == "x" else (self.g, self.vg)
        preserve, w = strength_params(strength)
        key = (base, round(preserve, 4), bool(edges), smooth)
        parts = pass_backgrounds(x, v, self.eng.runA, preserve, n_passes(w), edges,
                                 done=self.cache.get(key), progress=progress, smooth=smooth)
        if self.keep:
            for k_ in [k_ for k_ in self.cache if k_[1:3] != key[1:3]]:
                self.cache.pop(k_)
            self.cache[key] = parts
        return combine_passes(parts, w)

    @staticmethod
    def uses(keys):
        """(base, smoothing) pass caches the given options need."""
        u = set()
        for k in keys:
            o = OPT[k]
            if o.get("gx_only"):
                continue
            if o["gx"]:
                u.add(("g", None))
                if o.get("combo"):
                    u.add(("g", o["smooth"]))
            else:
                u.add(("x", o["smooth"]))
        return u

    def keep_only(self, keys):
        """Forget the cached passes no shown option needs (after a switch of the option set)."""
        u = self.uses(keys)
        for k_ in [k_ for k_ in self.cache if (k_[0], k_[3]) not in u]:
            self.cache.pop(k_)

    def correction(self, key, strength, edges, progress=None):
        o = OPT[key]
        prog = progress or (lambda f: None)
        if not o["gx"]:
            bg = self._bg("x", strength, edges, o["smooth"], prog)
            lvl = np.array([np.median(bg[c][self.v]) for c in range(3)], np.float32)
            return (bg - lvl[:, None, None]).astype(np.float32)
        if self.gx is None:
            raise RuntimeError("the GraXpert option is not available")
        if self.g is None:
            self.g = graxpert(self.x, self.gx)
            # GraXpert invents values where there is no data, and clips to 0 where it over-subtracts: use neither
            self.vg = self.v & valid_mask_np(self.g)
        prog(0.1)
        if o.get("gx_only"):
            return (self.x - self.g).astype(np.float32)
        def lv(bg):
            return bg - np.array([np.median(bg[c][self.vg]) for c in range(3)], np.float32)[:, None, None]
        if not o.get("combo"):
            # EirinBGE's full correction of GraXpert's result
            df = lv(self._bg("g", strength, edges, None, lambda f: prog(0.1 + 0.9 * f)))
            return (self.x - (self.g - df)).astype(np.float32)
        # colour from EirinBGE's full correction of GraXpert's result, brightness from the smoothed one
        df = lv(self._bg("g", strength, edges, None, lambda f: prog(0.1 + 0.45 * f)))
        ds = lv(self._bg("g", strength, edges, o["smooth"], lambda f: prog(0.55 + 0.45 * f)))
        final = self.g - (df - df.mean(0, keepdims=True)) - ds.mean(0, keepdims=True)
        return (self.x - final).astype(np.float32)

    def result(self, corr):
        out = np.where(self.v[None], self.x - corr, 0).astype(np.float32)
        return out.mean(0, keepdims=True) if self.mono else out

    def background(self, corr):
        """Background model for saving/display: what was subtracted, at the image's sky level."""
        out = np.where(self.v[None], self.x - corr, 0)
        lvl = np.array([np.median(out[c][self.v]) for c in range(3)], np.float32)
        return (corr + lvl[:, None, None]).astype(np.float32)


def describe_run(key, strength, edges):
    """Log text for an option and its settings (GraXpert alone ignores strength and edge repair)."""
    if OPT[key].get("gx_only"):
        return f"{OPT[key]['name']} (smoothing 0.5)"
    return (f"{OPT[key]['name']}, strength {int(round(strength * 100))} ({describe_strength(strength)}), "
            f"edges {'on' if edges else 'off'}")


def describe_strength(strength):
    preserve, w = strength_params(strength)
    passes = sum(w)
    if preserve > 0.5:
        return "1 pass, gentlest" if preserve > 0.9 else "1 pass, gentle"
    return f"{passes:.1f} passes" if passes > 1.05 else "1 pass"


def find_crop(img, force=False, trim=False):
    """Crop-first box (y0, x0, h, w), array coords: the largest rectangle with data everywhere, minus noisy
    low-coverage edges when trim. Only when the corners have no data (or force / trim); None = no crop."""
    x3 = np.repeat(img, 3, 0) if img.shape[0] == 1 else img
    x3 = np.where(np.isfinite(x3), x3, 0).astype(np.float32)
    v = valid_mask_np(x3)
    if not (force or trim or needs_crop(v)):
        return None
    box = coverage_crop(x3, v, max_noise=1e9)
    if trim:
        box = trim_noisy_edges(x3, v, box)
    return None if (box[2] == v.shape[0] and box[3] == v.shape[1]) else box


def siril_crop(siril, box, H):
    y0, x0, h, w = box          # array coords (bottom-up); Siril's crop uses top-down y
    siril.cmd("crop", str(int(x0)), str(int(H - y0 - h)), str(int(w)), str(int(h)))


def write_back(siril, out, was_u16, mono, label, crop=None, bg=None, keepbg=False):
    force16 = False
    try:
        force16 = bool(siril.get_siril_config("core", "force_16bit"))
    except Exception:
        pass
    data = from_working(out, was_u16, force16, mono)
    with siril.image_lock():
        if not siril.is_cli():
            siril.undo_save_state(label.replace("%", ""))   # '%' is a printf format in Siril
        siril.set_image_pixeldata(data)
    if crop is not None:
        y0, x0, h, w = crop          # array coords (bottom-up); Siril's crop uses top-down y
        H = out.shape[-2]
        siril.cmd("crop", str(int(x0)), str(int(H - y0 - h)), str(int(w)), str(int(h)))
    if keepbg and bg is not None:
        try:
            name = siril.get_image_filename() or "image"
        except Exception:
            name = "image"
        stem = Path(name).stem or "image"
        path = Path(os.getcwd()) / f"{stem}_eirinbge_background.fit"
        _save_fits(path, bg if not mono else bg.mean(0, keepdims=True))
        siril.log(f"EirinBGE: background model saved to {path}")


def _save_fits(path, arr):
    """Minimal FITS writer (float32, C,H,W) so astropy is not required."""
    a = np.asarray(arr, ">f4")
    if a.shape[0] == 1:
        a = a[0]
    cards = ["SIMPLE  =                    T", "BITPIX  =                  -32", f"NAXIS   = {a.ndim:20d}"]
    for i, n in enumerate(reversed(a.shape)):
        cards.append(f"NAXIS{i + 1:<3d}= {n:20d}")
    cards.append("END")
    hdr = "".join(c.ljust(80) for c in cards)
    hdr = hdr.ljust(-(-len(hdr) // 2880) * 2880)
    raw = a.tobytes()
    with open(path, "wb") as f:
        f.write(hdr.encode("ascii"))
        f.write(raw)
        f.write(b"\0" * ((-len(raw)) % 2880))


# ----------------------------------------------------------------------------- CLI
def run_cli(siril, args):
    strength, edges, crop, trim, keepbg, use_gpu = DEFAULT_STRENGTH / 100, True, True, True, False, True
    option = "general"
    for a in args:
        if a.startswith("-option="):
            option = a.split("=", 1)[1].strip().lower()
            if option not in OPT:
                siril.log(f"EirinBGE: unknown option {option} (use one of: {', '.join(OPT)})", LogColor.RED)
                return
        elif a.startswith("-strength="):
            v = float(a.split("=", 1)[1])
            strength = min(max(v / 100.0 if v > 1.0 else v, 0.0), 1.0)
        elif a == "-noedges":
            edges = False
        elif a == "-crop":
            crop = True
        elif a == "-nocrop":
            crop = trim = False
        elif a == "-trim":
            crop = trim = True
        elif a == "-notrim":
            trim = False
        elif a == "-keepbg":
            keepbg = True
        elif a == "-cpu":
            use_gpu = False
        else:
            siril.log(f"EirinBGE: unknown option {a} (options: -option=NAME -strength=0..100 -noedges -nocrop -notrim -keepbg -cpu)",
                      LogColor.SALMON)
    with siril.image_lock():
        raw = siril.get_image_pixeldata()
    img, was_u16 = to_working(raw)
    if looks_stretched(img):
        siril.log("EirinBGE: this image looks stretched; EirinBGE is designed for LINEAR data", LogColor.SALMON)
    gx = None
    if OPT[option]["gx"]:
        gx, why = available(siril)
        if gx is None:
            siril.log(f"EirinBGE: the GraXpert option is not available: {why}", LogColor.RED)
            return
    eng = Engine(use_gpu)
    t = time.time()
    siril.log(f"EirinBGE {VERSION}: {describe_run(option, strength, edges)} on {eng.desc}")
    box = find_crop(img, force=True, trim=trim) if crop else None
    if box is None and find_crop(img) is not None:
        siril.log("EirinBGE: some corners have no data. Crop the image first (or leave out -nocrop); "
                  "EirinBGE is designed for frames with data everywhere.", LogColor.SALMON)
    if box is not None:
        # crop FIRST (corners without data), then remove the gradient on what is kept
        siril.log(f"EirinBGE: cropping to {box[3]}x{box[2]} first (data area" + (", noisy edges trimmed)" if trim else ")"))
        siril_crop(siril, box, img.shape[-2])
        y0, x0, h, w = box
        img = np.ascontiguousarray(img[:, y0:y0 + h, x0:x0 + w])
    proc = Processor(img, eng, gx)
    corr = proc.correction(option, strength, edges, progress=lambda f: siril.update_progress("EirinBGE", f))
    out = proc.result(corr)
    write_back(siril, out, was_u16, raw.ndim == 2, f"EirinBGE {describe_run(option, strength, edges)}",
               None, proc.background(corr) if keepbg else None, keepbg)
    siril.reset_progress()
    siril.log(f"EirinBGE done in {time.time() - t:.1f}s", LogColor.GREEN)


# ----------------------------------------------------------------------------- GUI
def run_gui(siril):
    from PyQt6.QtCore import Qt, QThread, QTimer, pyqtSignal, QRectF
    from PyQt6.QtGui import QImage, QPainter, QPen, QColor, QFont
    from PyQt6.QtWidgets import (QApplication, QCheckBox, QHBoxLayout, QLabel, QMessageBox, QProgressBar,
                                 QPushButton, QSlider, QVBoxLayout, QWidget, QButtonGroup, QRadioButton, QFrame,
                                 QScrollArea)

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
    QLabel#opthint { color:#9a9a9a; font-size:9pt; margin-left:22px; }
    QLabel#title { font-size:13pt; font-weight:bold; }
    QRadioButton#opt { font-weight:bold; }
    """

    class Worker(QThread):
        one = pyqtSignal(str, object, object, object, float, int)   # key, corr, stretch, sky level, seconds, job
        done = pyqtSignal(int, str)                            # job, engine description
        failed = pyqtSignal(str, int)
        prog = pyqtSignal(float, str)

        def __init__(self, win, proc, keys, st, edges, gpu, job):
            super().__init__()
            self.win, self.proc, self.keys, self.st, self.edges, self.gpu, self.job = win, proc, keys, st, edges, gpu, job
            self.cancel = False

        def run(self):
            try:
                if self.proc.eng is None:
                    self.prog.emit(0.0, "starting the AI engine")
                    self.proc.eng = self.win._engine(self.gpu)
                n = len(self.keys)
                for i, k in enumerate(self.keys):
                    if self.cancel:
                        raise Cancelled()

                    def cb(f, i=i, k=k):
                        if self.cancel:
                            raise Cancelled()
                        self.prog.emit((i + f) / n, k)
                    self.prog.emit(i / n, k)
                    t = time.time()
                    corr = self.proc.correction(k, self.st, self.edges, progress=cb)
                    p = self.proc
                    vs = p.v[::4, ::4]
                    sub = np.where(vs[None], p.x[:, ::4, ::4] - corr[:, ::4, ::4], 0)
                    lvl = np.array([np.median(sub[c][vs]) for c in range(3)], np.float32)
                    if p.mono:
                        sub = sub.mean(0, keepdims=True)
                    self.one.emit(k, corr, stf_params(sub, step=1), lvl, time.time() - t, self.job)
                self.done.emit(self.job, self.proc.eng.desc)
            except Cancelled:
                self.done.emit(self.job, "")
            except Exception as e:
                import traceback
                traceback.print_exc()
                self.failed.emit(str(e), self.job)

    def stf_params(x, step=4):
        out = []
        for c in range(x.shape[0]):
            v = x[c][::step, ::step]
            v = v[v != 0]
            med = float(np.median(v)) if v.size else 0.0
            mad = float(np.median(np.abs(v - med))) * 1.4826 if v.size else 1e-6
            c0 = max(0.0, med - 2.8 * mad)
            mm = (med - c0) / max(1e-9, 1 - c0)
            t = 0.25
            m = (mm * (t - 1)) / (2 * mm * t - mm - t) if mm > 0 else 0.5
            out.append((c0, m))
        return out

    def stretch(x, prm):
        y = np.empty_like(x)
        for c in range(x.shape[0]):
            c0, m = prm[min(c, len(prm) - 1)]
            z = np.clip((x[c] - c0) / max(1e-9, 1 - c0), 0, 1)
            y[c] = ((m - 1) * z) / ((2 * m - 1) * z - m)
        return np.clip(y, 0, 1)

    def to_qimage(y):
        if y.shape[0] == 1:
            y = np.repeat(y, 3, 0)
        buf = np.ascontiguousarray((np.transpose(y, (1, 2, 0)) * 255).astype(np.uint8))
        return QImage(buf.data, buf.shape[1], buf.shape[0], 3 * buf.shape[1], QImage.Format.Format_RGB888).copy()

    class Grid(QWidget):
        """Draws 1..n tiles (image + label); reports clicks as (tile, fx, fy) inside the tile's image."""
        clicked = pyqtSignal(int, float, float)
        dclicked = pyqtSignal(int, float, float)

        def __init__(self):
            super().__init__()
            self.tiles = []          # dicts: label, image (QImage or None), note, selected, dim
            self.aspect = 1.0        # image width / height
            self.setMinimumSize(640, 480)

        def layout_for(self, n):
            W, H = max(1, self.width()), max(1, self.height())
            best = (0, 1, 1)
            for cols in range(1, n + 1):
                rows = -(-n // cols)
                tw, th = W / cols, H / rows
                iw = min(tw - 6, (th - 6) * self.aspect)
                if iw > best[0]:
                    best = (iw, cols, rows)
            return best[1], best[2]

        def tile_rects(self):
            n = len(self.tiles)
            if n == 0:
                return []
            cols, rows = self.layout_for(n)
            tw, th = self.width() / cols, self.height() / rows
            return [QRectF((i % cols) * tw, (i // cols) * th, tw, th) for i in range(n)]

        def tile_size(self):
            r = self.tile_rects()
            return (int(r[0].width()) - 6, int(r[0].height()) - 6) if r else (64, 64)

        def _img_rect(self, r, im):
            if im is None:
                return r.adjusted(3, 3, -3, -3)
            s = min((r.width() - 6) / im.width(), (r.height() - 6) / im.height())
            w, h = im.width() * s, im.height() * s
            return QRectF(r.x() + (r.width() - w) / 2, r.y() + (r.height() - h) / 2, w, h)

        def paintEvent(self, e):
            p = QPainter(self)
            p.setRenderHint(QPainter.RenderHint.SmoothPixmapTransform)
            f = QFont(); f.setPointSize(10); f.setBold(True); p.setFont(f)
            for t, r in zip(self.tiles, self.tile_rects()):
                ir = self._img_rect(r, t["image"])
                if t["image"] is not None:
                    p.drawImage(ir, t["image"])
                    if t.get("dim"):
                        p.fillRect(ir, QColor(0, 0, 0, 110))
                else:
                    p.fillRect(ir, QColor("#1c1c1c"))
                if t.get("selected"):
                    p.setPen(QPen(QColor("#3f7fd6"), 3)); p.drawRect(ir.adjusted(-1, -1, 1, 1))
                txt = t["label"] + (f"  ·  {t['note']}" if t.get("note") else "")
                tw = p.fontMetrics().horizontalAdvance(txt) + 12
                box = QRectF(ir.x() + 4, ir.y() + 4, tw, 22)
                p.fillRect(box, QColor(0, 0, 0, 160))
                p.setPen(QColor("#ffffff") if t.get("selected") else QColor("#d0d0d0"))
                p.drawText(box, Qt.AlignmentFlag.AlignCenter, txt)
            p.end()

        def _hit(self, e):
            pos = e.position()
            for i, (t, r) in enumerate(zip(self.tiles, self.tile_rects())):
                if r.contains(pos):
                    ir = self._img_rect(r, t["image"])
                    return i, (pos.x() - ir.x()) / max(1, ir.width()), (pos.y() - ir.y()) / max(1, ir.height())
            return None

        def mousePressEvent(self, e):
            h = self._hit(e)
            if h and e.button() == Qt.MouseButton.LeftButton:
                self.clicked.emit(*h)

        def mouseDoubleClickEvent(self, e):
            h = self._hit(e)
            if h and e.button() == Qt.MouseButton.LeftButton:
                self.dclicked.emit(*h)

    class Window(QWidget):
        def __init__(self):
            super().__init__()
            self.setWindowTitle(f"EirinBGE {VERSION}")
            self.setStyleSheet(STYLE)
            with siril.image_lock():
                raw = siril.get_image_pixeldata()
            self.mono = raw.ndim == 2
            self.full, self.was_u16 = to_working(raw)
            self.FH = self.full.shape[-2]
            self.auto_box = find_crop(self.full)
            # default: crop to the data area and trim noisy low-coverage edges
            self.trim_box = find_crop(self.full, force=True, trim=True) or (0, 0) + self.full.shape[-2:]
            self.box = self.trim_box if tuple(self.trim_box[2:]) != tuple(self.full.shape[-2:]) else None
            self.gx, self.gx_why = available(siril)
            self.mode = "normal"     # "neb" when 'Large nebula in the frame' is ticked: the nebula option set
            self.prune_later = False
            self.keys = self._keys()
            self.sel = "general"
            self.eng = None
            self.res = {}            # key -> dict(corr, prm, dt, stale)
            self.job = 0
            self.worker = None
            self.pending = False
            self.zoom = None         # (cy, cx) array coords of a 1:1 view, or None for the whole frame
            self._set_image()

            root = QHBoxLayout(self)
            self.grid = Grid()
            self.grid.aspect = self.W / max(1, self.H)
            self.grid.clicked.connect(self._clicked); self.grid.dclicked.connect(self._dclicked)
            root.addWidget(self.grid, 1)
            panel = QWidget(); side = QVBoxLayout(panel)
            scroll = QScrollArea(); scroll.setWidget(panel); scroll.setWidgetResizable(True)
            scroll.setHorizontalScrollBarPolicy(Qt.ScrollBarPolicy.ScrollBarAlwaysOff)
            scroll.setFrameShape(QFrame.Shape.NoFrame)
            right = QWidget(); right.setFixedWidth(350); rcol = QVBoxLayout(right); rcol.setContentsMargins(0, 0, 0, 0)
            rcol.addWidget(scroll, 1)
            root.addWidget(right)
            t = QLabel("EirinBGE"); t.setObjectName("title"); side.addWidget(t)
            h = QLabel("Removes gradients, colour blotches and stacking-edge banding. For LINEAR images "
                       "(before or after SPCC). Compare the options, pick one, Apply.")
            h.setObjectName("hint"); h.setWordWrap(True); side.addWidget(h)

            side.addSpacing(6)
            self.opt_grp = QButtonGroup(self)
            self.opt_btn = {}
            self.opt_w = {}
            self.ck_neb = QCheckBox("Large nebula in the frame")
            self.ck_neb.setToolTip("Switch to the large-nebula versions of the options, for targets whose faint "
                                   "nebulosity fills much of the frame.")
            self.ck_neb.toggled.connect(self._neb_toggled); side.addWidget(self.ck_neb)
            for i, o in enumerate(OPTIONS):
                rb = QRadioButton(o["name"]); rb.setObjectName("opt")
                rb.setChecked(o["key"] == self.sel)
                d = QLabel(o["desc"]); d.setObjectName("opthint"); d.setWordWrap(True)
                if o.get("tip"):
                    rb.setToolTip(o["tip"]); d.setToolTip(o["tip"])
                if o["gx"] and self.gx is None:
                    rb.setEnabled(False)
                    d.setText(o["desc"] + "\nNot available: " + str(self.gx_why))
                rb.setVisible(self.mode in o["modes"]); d.setVisible(self.mode in o["modes"])
                self.opt_w[o["key"]] = (rb, d)
                self.opt_grp.addButton(rb, i); self.opt_btn[o["key"]] = rb
                side.addWidget(rb); side.addWidget(d)
            self.opt_grp.idToggled.connect(self._opt_toggled)

            side.addSpacing(6)
            vrow = QHBoxLayout()
            self.view_grp = QButtonGroup(self)
            for i, n in enumerate(["Compare all", "Selected only"]):
                rb = QRadioButton(n); rb.setChecked(i == 0); self.view_grp.addButton(rb, i); vrow.addWidget(rb)
            self.view_grp.idToggled.connect(lambda *_: (setattr(self, "zoom", None), self._show_mode()))
            side.addLayout(vrow)
            srow = QHBoxLayout()
            self.show_grp = QButtonGroup(self)
            for i, n in enumerate(["Result", "Original", "Background"]):
                rb = QRadioButton(n); rb.setChecked(i == 0); self.show_grp.addButton(rb, i); srow.addWidget(rb)
            self.show_grp.idToggled.connect(lambda *_: self._show())
            side.addLayout(srow)
            self.ck_same = QCheckBox("Same stretch for all options")
            self.ck_same.setToolTip("Show every option with the stretch of the General (or Large nebulae) result, so differences in "
                                    "faint nebulosity are not hidden by each preview's own auto-stretch.")
            self.ck_same.setChecked(True); self.ck_same.toggled.connect(lambda *_: self._show()); side.addWidget(self.ck_same)
            hz = QLabel("Click a preview to select it. Double-click to zoom 1:1 (all previews follow); "
                        "double-click again to fit.")
            hz.setObjectName("hint"); hz.setWordWrap(True); side.addWidget(hz)

            side.addSpacing(6)
            self.lbl_p = QLabel(); side.addWidget(self.lbl_p)
            self.sl = QSlider(Qt.Orientation.Horizontal); self.sl.setRange(0, 100); self.sl.setValue(DEFAULT_STRENGTH)
            self.sl.valueChanged.connect(self._slider); side.addWidget(self.sl)
            hh = QLabel("Low = gentle, keeps the most faint signal. High = removes stubborn colour casts and "
                        "strong light pollution. Applies to every option.")
            hh.setObjectName("hint"); hh.setWordWrap(True); side.addWidget(hh)

            side.addSpacing(6)
            self.ck_edges = QCheckBox("Repair stacking edges"); self.ck_edges.setChecked(True)
            self.ck_edges.toggled.connect(self._invalidate); side.addWidget(self.ck_edges)
            self.ck_crop = QCheckBox("Crop to the data area first"); self.ck_crop.setChecked(True)
            self.ck_crop.toggled.connect(self._crop_toggled); side.addWidget(self.ck_crop)
            self.ck_trim = QCheckBox("Also trim noisy edges")
            self.ck_trim.setToolTip("Also cut off strips at the edges that have far fewer subframes (much noisier).")
            self.ck_trim.setStyleSheet("margin-left: 18px;"); self.ck_trim.setChecked(True)
            self.ck_trim.toggled.connect(lambda _: self._crop_toggled(self.ck_crop.isChecked()))
            side.addWidget(self.ck_trim)
            self.ck_bg = QCheckBox("Save background model (FITS)"); side.addWidget(self.ck_bg)
            self.ck_gpu = QCheckBox("Use GPU"); self.ck_gpu.setChecked(True)
            self.ck_gpu.toggled.connect(self._gpu_toggled); side.addWidget(self.ck_gpu)

            side.addStretch(1)
            # status and buttons stay visible below the (scrollable) controls
            self.info = QLabel(""); self.info.setObjectName("hint"); self.info.setWordWrap(True); rcol.addWidget(self.info)
            self.pb = QProgressBar(); self.pb.setRange(0, 1000); rcol.addWidget(self.pb)
            self.lbl_sel = QLabel(); self.lbl_sel.setWordWrap(True); rcol.addWidget(self.lbl_sel)
            row = QHBoxLayout()
            self.b_apply = QPushButton("Apply"); self.b_apply.setObjectName("apply"); self.b_apply.clicked.connect(self._apply)
            b_close = QPushButton("Close"); b_close.clicked.connect(self.close)
            row.addWidget(b_close); row.addWidget(self.b_apply, 1); rcol.addLayout(row)
            self._slider(self.sl.value(), schedule=False)

            self.timer = QTimer(self); self.timer.setSingleShot(True); self.timer.timeout.connect(self._run)
            if looks_stretched(self.img):
                self.info.setText("Warning: this image looks stretched. EirinBGE expects linear data.")
            self.resize(1500, 900)
            self._show_mode()
            QTimer.singleShot(50, self._run)

        # ------------------------------------------------------------ state
        def _keys(self):
            return [o["key"] for o in OPTIONS if self.mode in o["modes"] and (not o["gx"] or self.gx is not None)]

        def _ref(self):
            """Option whose stretch all previews share: General, or Large nebulae in the nebula set."""
            return "nebula" if self.mode == "neb" else "general"

        def _neb_toggled(self, on):
            self.mode = "neb" if on else "normal"
            for k, (rb, d) in self.opt_w.items():
                rb.setVisible(self.mode in OPT[k]["modes"]); d.setVisible(self.mode in OPT[k]["modes"])
            self.keys = self._keys()
            if self.sel not in self.keys:
                self.opt_btn[PAIR[self.sel] if PAIR[self.sel] in self.keys else self._ref()].setChecked(True)
            for k in [k for k in self.res if k not in self.keys]:
                self.res.pop(k)                  # free the other set's results
            if self.worker is not None:          # the pass cache belongs to the worker while it runs
                if any(k not in self.keys for k in self.worker.keys):
                    self._cancel()
                self.prune_later = True
            else:
                self.proc.keep_only(self.keys)
            self._show(); self._update_apply(); self._schedule(); self._status()

        def _engine(self, gpu):
            if self.eng is None:
                self.eng = Engine(gpu)
            return self.eng

        def _set_image(self):
            if self.box is None:
                self.img = self.full
            else:
                y0, x0, h, w = self.box
                self.img = np.ascontiguousarray(self.full[:, y0:y0 + h, x0:x0 + w])
            self.C, self.H, self.W = self.img.shape
            self.proc = Processor(self.img, self.eng, self.gx)
            self.prm_orig = stf_params(self.img)
            self.res = {}
            self.zoom = None

        def _crop_toggled(self, on):
            self.ck_trim.setEnabled(on)
            trim = on and self.ck_trim.isChecked()
            if not on:
                self.box = None
            elif trim:
                if self.trim_box is None:
                    self.trim_box = find_crop(self.full, force=True, trim=True) or (0, 0) + self.full.shape[-2:]
                self.box = self.trim_box if self.trim_box[2:] != self.full.shape[-2:] else None
            else:
                self.box = self.auto_box or find_crop(self.full, force=True)
            self._cancel()
            self._set_image()
            self.grid.aspect = self.W / max(1, self.H)
            self._show(); self._schedule()

        def _gpu_toggled(self, on):
            self._cancel()
            self.eng = None
            self.proc = Processor(self.img, None, self.gx)
            self._invalidate()

        def _slider(self, v, schedule=True):
            self.lbl_p.setText(f"Strength: {v}  ({describe_strength(v / 100.0)})")
            if schedule:
                self._invalidate()

        def _invalidate(self, *_):
            for r in self.res.values():
                r["stale"] = True
            self._cancel()
            self._show(); self._schedule()

        def _opt_toggled(self, i, on):
            if on:
                self.sel = OPTIONS[i]["key"]
                self._show(); self._update_apply()

        def _schedule(self, *_):
            self.timer.start(300)

        # ------------------------------------------------------------ processing
        def _cancel(self):
            self.job += 1                        # results still arriving from the running job are dropped
            if self.worker is not None:
                self.worker.cancel = True
                self.pending = True

        def _run(self):
            if self.worker is not None:           # wait for the running (cancelled) job to stop
                self.pending = True
                return
            self.pending = False
            self.job += 1
            keys = [self.sel] + [k for k in self.keys if k != self.sel]
            keys = [k for k in keys if k not in self.res or self.res[k]["stale"]]
            if not keys:
                self._status()
                return
            if self.proc.eng is None and self.eng is not None:
                self.proc.eng = self.eng
            w = Worker(self, self.proc, keys, self.sl.value() / 100.0, self.ck_edges.isChecked(),
                       self.ck_gpu.isChecked(), self.job)
            w.prog.connect(self._prog); w.one.connect(self._one)
            w.done.connect(self._done); w.failed.connect(self._failed)
            self.worker = w
            self._update_apply()
            w.start()

        def _prog(self, f, k):
            self.pb.setValue(int(f * 1000))
            if k in OPT:
                self.info.setText(f"computing {OPT[k]['name']}...")
            else:
                self.info.setText(k + "...")

        def _one(self, k, corr, prm, lvl, dt, job):
            if job != self.job:
                return
            self.res[k] = dict(corr=corr, prm=prm, lvl=lvl, dt=dt, stale=False)
            self._show(); self._update_apply()

        def _finish_worker(self):
            w, self.worker = self.worker, None
            if w is not None:
                w.wait()
            if self.prune_later:
                self.proc.keep_only(self.keys)
                self.prune_later = False
            if self.pending:
                self._schedule()

        def _done(self, job, desc):
            self._finish_worker(); self._update_apply()
            self._status()

        def _status(self):
            """Status line once nothing is running: device and time of the options shown."""
            if self.worker is not None or self.pending or self.eng is None:
                return
            rs = [self.res[k] for k in self.keys if k in self.res and not self.res[k]["stale"]]
            if len(rs) == len(self.keys):
                self.pb.setValue(1000)
                self.info.setText(f"{self.eng.desc}, {sum(r['dt'] for r in rs):.1f}s for {len(rs)} options")

        def _failed(self, msg, job):
            self._finish_worker(); self._update_apply()
            if job == self.job:
                QMessageBox.critical(self, "EirinBGE", msg)

        def _update_apply(self):
            r = self.res.get(self.sel)
            ok = r is not None and not r["stale"]
            self.b_apply.setEnabled(ok)
            self.lbl_sel.setText(f"Selected: <b>{OPT[self.sel]['name']}</b>")

        # ------------------------------------------------------------ display
        def _show_mode(self):
            single = self.view_grp.checkedId() == 1
            for b in self.show_grp.buttons():
                b.setEnabled(single)
            self._show()

        def _region(self, tw, th):
            """(slices for array rows/cols, step, whole) for a tile of tw x th screen pixels."""
            if self.zoom is None:
                step = max(1, int(math.ceil(max(self.H / th, self.W / tw))))
                return slice(None), slice(None), step
            cy, cx = self.zoom
            hh, ww = min(self.H, th), min(self.W, tw)
            y0 = min(max(cy - hh // 2, 0), self.H - hh); x0 = min(max(cx - ww // 2, 0), self.W - ww)
            return slice(y0, y0 + hh), slice(x0, x0 + ww), 1

        def _render(self, what, key, tw, th):
            ys, xs, st = self._region(tw, th)
            p = self.proc
            if what == "orig":
                sub, prm = self.img[:, ys, xs][:, ::st, ::st], self.prm_orig
            else:
                r = self.res[key]
                x = p.x[:, ys, xs][:, ::st, ::st]; v = p.v[ys, xs][::st, ::st]
                c = r["corr"][:, ys, xs][:, ::st, ::st]
                if what == "bg":
                    b = np.where(v[None], c + r["lvl"][:, None, None], 0)
                    sub = b.mean(0, keepdims=True) if p.mono else b
                    prm = stf_params(sub, step=1)
                else:
                    g = self.res.get(self._ref())
                    same = self.ck_same.isChecked() and g is not None
                    # same stretch: bring the option's sky level to the reference's first (the options leave the
                    # sky at slightly different levels), then use its stretch, so only real differences show
                    shift = (r["lvl"] - g["lvl"])[:, None, None] if same else 0.0
                    sub = np.where(v[None], x - c - shift, 0)
                    if p.mono:
                        sub = sub.mean(0, keepdims=True)
                    prm = g["prm"] if same else r["prm"]
            return to_qimage(stretch(sub[:, ::-1, :].astype(np.float32), prm))

        def _show(self):
            single = self.view_grp.checkedId() == 1
            tiles = []
            if single:
                k = self.sel
                what = ["res", "orig", "bg"][self.show_grp.checkedId()]
                if what == "orig":
                    tiles.append(dict(label="Original", key=None, what="orig"))
                else:
                    tiles.append(dict(label=OPT[k]["name"] + (" (background)" if what == "bg" else ""), key=k, what=what))
            else:
                tiles.append(dict(label="Original", key=None, what="orig"))
                tiles += [dict(label=OPT[k]["name"], key=k, what="res") for k in self.keys]
            self.grid.tiles = tiles
            tw, th = self.grid.tile_size()
            for t in tiles:
                k = t["key"]
                t["selected"] = (not single) and k == self.sel
                if t["what"] == "orig":
                    t["image"] = self._render("orig", None, tw, th)
                elif k in self.res:
                    t["image"] = self._render(t["what"], k, tw, th)
                    t["dim"] = self.res[k]["stale"]
                    t["note"] = "updating..." if self.res[k]["stale"] else f"{self.res[k]['dt']:.1f}s"
                else:
                    t["image"] = None
                    t["note"] = "computing..."
            self.grid.update()

        def _clicked(self, i, fx, fy):
            t = self.grid.tiles[i] if i < len(self.grid.tiles) else None
            if t is None:
                return
            if self.view_grp.checkedId() == 1:
                self._toggle_zoom(fx, fy)
            elif t["key"] is not None:
                self.opt_btn[t["key"]].setChecked(True)

        def _dclicked(self, i, fx, fy):
            if self.view_grp.checkedId() == 0:
                self._toggle_zoom(fx, fy)

        def _toggle_zoom(self, fx, fy):
            if self.zoom is not None:
                self.zoom = None
            elif 0 <= fx <= 1 and 0 <= fy <= 1:
                self.zoom = (int((1 - fy) * self.H), int(fx * self.W))
            self._show()

        def resizeEvent(self, e):
            super().resizeEvent(e)
            if hasattr(self, "grid"):
                QTimer.singleShot(0, self._show)

        def closeEvent(self, e):
            if self.worker is not None:
                self.worker.cancel = True
                self.worker.wait()
            super().closeEvent(e)

        # ------------------------------------------------------------ apply
        def _apply(self):
            r = self.res.get(self.sel)
            if r is None or r["stale"]:
                return
            name = OPT[self.sel]["name"]
            try:
                if self.worker is not None:
                    self.worker.cancel = True
                    self.worker.wait()
                if self.box is not None:
                    siril_crop(siril, self.box, self.FH)
                out = self.proc.result(r["corr"])
                bg = self.proc.background(r["corr"]) if self.ck_bg.isChecked() else None
                desc = describe_run(self.sel, self.sl.value() / 100.0, self.ck_edges.isChecked())
                write_back(siril, out, self.was_u16, self.mono, f"EirinBGE {desc}", None, bg, self.ck_bg.isChecked())
                siril.log(f"EirinBGE {VERSION} applied: {desc}"
                          + (f", cropped to {self.box[3]}x{self.box[2]}" if self.box is not None else ""), LogColor.GREEN)
                self.close()
            except s.ProcessingThreadBusyError:
                QMessageBox.warning(self, "EirinBGE", "Siril is busy, try again.")
            except s.ImageDialogOpenError:
                QMessageBox.warning(self, "EirinBGE", "Close the open Siril processing dialog first.")

    app = QApplication.instance() or QApplication(sys.argv)
    w = Window(); w.show()
    app.exec()


def main():
    siril = s.SirilInterface()
    try:
        siril.connect()
    except s.SirilConnectionError:
        print("EirinBGE must be started from Siril", file=sys.stderr)
        sys.exit(1)
    try:
        siril.cmd("requires", "1.4.0")
    except s.CommandError:
        sys.exit(1)
    if not siril.is_image_loaded():
        siril.error_messagebox("EirinBGE: load an image first")
        sys.exit(1)
    args = sys.argv[1:]
    prepare_graxpert(siril)
    try:
        if any(a.startswith("-") for a in args) or siril.is_cli():
            run_cli(siril, args)
        else:
            run_gui(siril)
    except Exception as e:
        import traceback
        traceback.print_exc()
        siril.log(f"EirinBGE failed: {e}", LogColor.RED)
    finally:
        try:
            siril.reset_progress()
        except Exception:
            pass


if __name__ == "__main__":
    main()
