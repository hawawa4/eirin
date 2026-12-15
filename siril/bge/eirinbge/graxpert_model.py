"""GraXpert's background extraction, run from the AI model the user already has (numpy + onnxruntime).

Written from a description of the model's inputs and outputs, not from GraXpert's code. EirinBGE ships neither
GraXpert's code nor its model.

    path, why = available(siril)          # path of the model, or None and the reason
    out = graxpert(x, path, smoothing)    # x: (C,H,W) float32, linear, 0-1
"""
from __future__ import annotations

import os
import sys

import numpy as np

GX_SIZE = 240              # the image is reduced to this square, whatever its aspect ratio
GX_PAD = 8                 # edge padding on every side: the model sees 256 x 256
GX_SCALE = 0.04            # (value - median) / MAD, times this, is the model's unit
GX_SMOOTHING = 0.5


def _gx_data_dir():
    """GraXpert's per-user data folder."""
    if sys.platform == "win32":
        base = os.environ.get("LOCALAPPDATA") or os.path.expanduser(os.path.join("~", "AppData", "Local"))
        return os.path.join(base, "GraXpert", "GraXpert")
    if sys.platform == "darwin":
        return os.path.expanduser("~/Library/Application Support/GraXpert")
    return os.path.join(os.environ.get("XDG_DATA_HOME") or os.path.expanduser("~/.local/share"), "GraXpert")


def find_model(siril):
    """Path of GraXpert's background model: the one Siril is set to use, else the newest one installed, else None."""
    try:
        with open(os.path.join(str(siril.get_siril_configdir()), "graxpert_bge_model.conf"), encoding="utf-8") as f:
            path = f.read().strip()
        if path and os.path.isfile(path):
            return path
    except Exception:          # no such file, or Siril couldn't tell its folder: look in GraXpert's
        pass
    root = os.path.join(_gx_data_dir(), "bge-ai-models")
    try:
        versions = sorted(os.listdir(root), reverse=True)
    except OSError:
        return None
    paths = (os.path.join(root, v, "model.onnx") for v in versions)
    return next((p for p in paths if os.path.isfile(p)), None)


def available(siril):
    """(path of the model, None) when the GraXpert options can run, else (None, reason)."""
    path = find_model(siril)
    if path is None:
        return None, "GraXpert's AI model was not found. Run Siril's GraXpert-AI script once to download it."
    try:
        import onnxruntime  # noqa: F401
    except Exception as e:
        return None, f"ONNX Runtime is needed to run GraXpert's AI model ({e})."
    return path, None


def _gx_taps(n_out, n_in):
    """Bilinear sampling positions (half-pixel centres, clamped at the edges): lower index, upper index, weight."""
    pos = np.clip((np.arange(n_out) + 0.5) * (n_in / n_out) - 0.5, 0, n_in - 1)
    lo = np.floor(pos).astype(np.intp)
    return lo, np.minimum(lo + 1, n_in - 1), (pos - lo).astype(np.float32)


def _gx_resize(a, H, W):
    """(C,h,w) -> (C,H,W) by plain bilinear sampling: two taps per axis, also when reducing."""
    y0, y1, wy = _gx_taps(H, a.shape[1])
    x0, x1, wx = _gx_taps(W, a.shape[2])
    out = np.empty((a.shape[0], H, W), np.float32)
    for c, p in enumerate(a):
        if H < p.shape[0]:                       # rows first when reducing: only the sampled ones are read
            r = p[y0] + (p[y1] - p[y0]) * wy[:, None]
            out[c] = r[:, x0] + (r[:, x1] - r[:, x0]) * wx
        else:
            r = p[:, x0] + (p[:, x1] - p[:, x0]) * wx
            out[c] = r[y0] + (r[y1] - r[y0]) * wy[:, None]
    return out


def _gx_blur(a, sigma):
    """Gaussian blur of (C,h,w); the border reflects without repeating the edge pixel."""
    r = int(8 * sigma + 1) // 2
    if r < 1:
        return a
    t = np.arange(-r, r + 1)
    k = np.exp(-0.5 * (t / sigma) ** 2)
    k /= k.sum()
    for axis in (1, 2):
        pad = [(0, 0)] * 3
        pad[axis] = (r, r)
        windows = np.lib.stride_tricks.sliding_window_view(np.pad(a, pad, mode="reflect"), k.size, axis=axis)
        a = windows @ k
    return a


def graxpert_background(x, model_path, smoothing=GX_SMOOTHING):
    """Background of x (C,H,W), float32, as GraXpert's model sees it."""
    import onnxruntime
    C, H, W = x.shape
    small = np.pad(_gx_resize(x, GX_SIZE, GX_SIZE), ((0, 0), (GX_PAD, GX_PAD), (GX_PAD, GX_PAD)), mode="edge")
    med = np.median(small, axis=(1, 2), keepdims=True)
    mad = np.median(np.abs(small - med), axis=(1, 2), keepdims=True)
    unit = np.where(mad > 0, mad, 1) / GX_SCALE   # a channel that is mostly one value has no spread to divide by
    feat = np.clip((small - med) / unit, -1, 1).astype(np.float32)
    if C == 1:
        feat = np.repeat(feat, 3, 0)

    sess = onnxruntime.InferenceSession(str(model_path), providers=["CPUExecutionProvider"])
    pred = sess.run(None, {"gen_input_image": np.ascontiguousarray(feat.transpose(1, 2, 0)[None])})[0]
    bg = pred[0].transpose(2, 0, 1)[:C].astype(np.float64) * unit + med

    bg = _gx_blur(bg, 20 * smoothing)[:, GX_PAD:-GX_PAD, GX_PAD:-GX_PAD]
    return _gx_resize(_gx_blur(bg, 3.0).astype(np.float32), H, W)


def graxpert(x, model_path, smoothing=GX_SMOOTHING):
    """x (C,H,W) minus its background. The background's mean over all channels is added back, so the sky turns
    neutral; the result is clipped to 0-1."""
    bg = graxpert_background(x, model_path, smoothing)
    return np.clip(x - bg + np.float32(bg.mean(dtype=np.float64)), 0, 1).astype(np.float32)
