#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-only
# Port of GPL-3.0 code (GraXpert, Siril GraXpert-AI.py); benchmark baseline only, not part of the plugin.
"""Standalone, faithful re-implementation of GraXpert's AI background extraction (BGE).

Default behaviour == Siril's ``GraXpert-AI.py`` script (v2.0.4,
~/.local/share/siril-scripts/processing/GraXpert-AI.py), which is how the user
runs GraXpert BGE from Siril. Two switches reproduce the GraXpert binary
(3.1.0rc2 "Umbriel", /opt/GraXpert, ``-cli -cmd background-extraction``) instead:
``--kernel graxpert`` and ``--rescale``. See baselines/NOTES.md for verification.

Sources followed
----------------
* Siril GraXpert-AI.py ``BGEProcessing``:
    - ``extract_background_ai()`` l.2677-2828 (the algorithm, ported line by line)
    - ``gaussian_kernel()`` l.2624-2629: ksize = int(8*sigma+1), forced odd
    - ``apply_correction()`` l.2631-2675 (subtraction / division, clip to [0,1])
    - ``process_image()`` l.2830-2905: uint16 -> /65535, ALWAYS CPU provider
      ("Always disable GPU acceleration for now", l.2876); background saved as
      ``<name>_bg.fit`` when -keep_bg.
    - CLI defaults l.3436-3437: correction=subtraction, smoothing=0.5 (!);
      model = lexicographically highest dir in ~/.local/share/GraXpert/bge-ai-models
      (l.3445-3484) -> 1.0.1 here.
    - The pixel data comes from ``siril.get_image_pixeldata()`` unchanged: no
      [0,1] rescale (unlike the GraXpert binary loader).
* GraXpert source, git c3bc2211 (== main for this file; last change ce16269,
  2024-05-02), graxpert/background_extraction.py ``extract_background()``
  l.27-106 (AI branch) + l.160-176 (correction, clip) and ``gaussian_kernel()``
  l.22-24: ksize = round(4*sigma), made odd by subtracting 1 -> sigma=3 gives an
  11x11 kernel (Siril's port uses 25x25: the ONLY algorithmic difference).
  The installed .pyc (/opt/GraXpert/lib/graxpert/background_extraction.pyc)
  contains the ``truncate``/``ksizes`` version, i.e. this code.
* graxpert/astroimage.py ``set_from_file()`` l.31-80: FITS (C,H,W)->(H,W,C),
  img_as_float32, global min/max rescale to [0,1] if any pixel <0 or >1.
  ``save()`` l.148-176: float32 FITS (C,H,W), mono -> (H,W).
* graxpert/preferences.py: smoothing_option=0.0, corr_type="Subtraction".

Algorithm (AI branch)
---------------------
1. cv2.resize(image, 240x240, INTER_LINEAR) -- aspect ratio is NOT preserved
   (note INTER_LINEAR with a big downscale is a 2x2-tap bilinear sample, i.e.
   heavy aliasing: each low-res pixel samples ~4 of the original pixels).
2. edge-pad 8 px -> 256x256.
3. per channel: median, MAD (of the padded 256x256); x = clip((x-median)/MAD*0.04, -1, 1).
   Mono -> replicated to 3 channels.
4. ONNX model (input ``gen_input_image`` (N,256,256,3) NHWC) -> background (N,256,256,3)
   in the same normalised units; de-normalise with *MAD/0.04 + median.
5. optional smoothing: GaussianBlur sigma = 20*smoothing (at 256 px resolution!).
6. crop the padding -> 240x240; GaussianBlur sigma=3; cv2.resize to full size, INTER_LINEAR.
7. subtraction: out = img - bg + mean(bg) (mean over ALL channels -> the
   background colour is neutralised to grey); division: out = img/bg*mean(img_c).
   clip to [0,1].
"""

from __future__ import annotations

import argparse
import os
import sys
import time

import numpy as np

GRAXPERT_DATA = os.path.expanduser("~/.local/share/GraXpert")
BGE_MODELS_DIR = os.path.join(GRAXPERT_DATA, "bge-ai-models")
PADDING = 8
SIZE = 256

_GPU_PROVIDERS = [
    "ROCMExecutionProvider",
    "MIGraphXExecutionProvider",
    "CUDAExecutionProvider",
    "DmlExecutionProvider",
    "CoreMLExecutionProvider",
]
_session_cache: dict = {}
_last_session = None


def latest_model_path(models_dir: str = BGE_MODELS_DIR) -> str:
    """Siril GraXpert-AI.py get_model_path(): highest (string-sorted) dir with a model.onnx."""
    avail = sorted(d for d in os.listdir(models_dir)
                   if os.path.isfile(os.path.join(models_dir, d, "model.onnx")))
    if not avail:
        raise FileNotFoundError(f"no BGE model in {models_dir}")
    return os.path.join(models_dir, avail[-1], "model.onnx")


def _get_session(model_path: str, use_gpu: bool):
    import onnxruntime as ort

    key = (model_path, use_gpu)
    if key not in _session_cache:
        avail = ort.get_available_providers()
        providers = [p for p in _GPU_PROVIDERS if use_gpu and p in avail] + ["CPUExecutionProvider"]
        try:
            sess = ort.InferenceSession(model_path, providers=providers)
        except Exception as err:  # same fallback as Siril's script
            print(f"[graxpert_bge] GPU session failed ({err}); falling back to CPU", file=sys.stderr)
            sess = ort.InferenceSession(model_path, providers=["CPUExecutionProvider"])
        _session_cache[key] = sess
    global _last_session
    _last_session = _session_cache[key]
    return _last_session


def last_used_providers() -> list[str]:
    return list(_last_session.get_providers()) if _last_session is not None else []


def _ksize(sigma: float, kernel: str) -> tuple[int, int]:
    if kernel == "siril":  # GraXpert-AI.py l.2624
        size = int(8.0 * sigma + 1.0)
        if size % 2 == 0:
            size += 1
    elif kernel == "graxpert":  # background_extraction.py l.22: 'truncate=4' used as a DIAMETER -> ~2 sigma radius
        r = round(sigma * 4.0)
        size = r - 1 if r % 2 == 0 else r
    else:
        raise ValueError("kernel must be 'siril' or 'graxpert'")
    return (size, size)


def _to_hwc(img: np.ndarray) -> tuple[np.ndarray, str]:
    a = np.asarray(img)
    if a.ndim == 2:
        return a[:, :, None], "hw"
    if a.ndim == 3 and a.shape[0] in (1, 3) and a.shape[0] < a.shape[1] and a.shape[0] < a.shape[2]:
        return np.moveaxis(a, 0, -1), "chw"
    if a.ndim == 3 and a.shape[-1] in (1, 3):
        return a, "hwc"
    raise ValueError(f"unsupported image shape {a.shape}")


def _from_hwc(a: np.ndarray, layout: str) -> np.ndarray:
    if layout == "hw":
        return a[:, :, 0]
    if layout == "chw":
        return np.ascontiguousarray(np.moveaxis(a, -1, 0))
    return a


def predict_background(image_hwc: np.ndarray, model_path: str, smoothing: float = 0.0,
                       kernel: str = "siril", use_gpu: bool = False, return_lowres: bool = False):
    """GraXpert AI background model for an (H,W,C) float32 image (C = 1 or 3).

    Returns the full-resolution background (H,W,C) float32 and, if return_lowres,
    also the raw 240x240 model output (after de-normalisation and optional smoothing,
    before the sigma=3 blur) for diagnostics.
    """
    import cv2

    img = np.ascontiguousarray(image_hwc, dtype=np.float32)
    H, W, nc = img.shape
    # 1-2. shrink to 240x240 (aspect ratio ignored), edge-pad to 256
    small = cv2.resize(img, dsize=(SIZE - 2 * PADDING, SIZE - 2 * PADDING), interpolation=cv2.INTER_LINEAR)
    if small.ndim == 2:
        small = small[:, :, None]
    small = np.pad(small, ((PADDING, PADDING), (PADDING, PADDING), (0, 0)), mode="edge")
    # 3. robust per-channel normalisation (statistics include the padding)
    median = [np.median(small[:, :, c]) for c in range(nc)]
    mad = [np.median(np.abs(small[:, :, c] - median[c])) for c in range(nc)]
    x = (small - median) / mad * 0.04  # list of float32 scalars -> stays float32, as in the original
    x = np.clip(x, -1.0, 1.0)
    if nc == 1:
        x = np.repeat(x, 3, axis=-1)
    # 4. model; feed as float32 (onnxruntime would refuse float64)
    sess = _get_session(model_path, use_gpu)
    bg = sess.run(None, {"gen_input_image": x[None].astype(np.float32)})[0][0]
    bg = bg / 0.04 * mad + median  # broadcasts over 3 output channels; mono uses ch 0 below
    if nc == 1:
        bg = bg[:, :, :1]
    # 5. optional smoothing at model resolution
    if smoothing != 0:
        sigma = smoothing * 20
        bg = cv2.GaussianBlur(bg, ksize=_ksize(sigma, kernel), sigmaX=sigma, sigmaY=sigma)
        if bg.ndim == 2:
            bg = bg[:, :, None]
    # 6. unpad, blur sigma=3, bilinear upsample to full size
    bg = bg[PADDING:-PADDING, PADDING:-PADDING, :]
    lowres = bg.copy()
    bg = cv2.GaussianBlur(bg, ksize=_ksize(3.0, kernel), sigmaX=3.0, sigmaY=3.0)
    bg = cv2.resize(bg, dsize=(W, H), interpolation=cv2.INTER_LINEAR)
    if bg.ndim == 2:
        bg = bg[:, :, None]
    bg = bg.astype(np.float32)
    return (bg, lowres) if return_lowres else bg


def apply_correction(image_hwc: np.ndarray, bg_hwc: np.ndarray, correction: str) -> np.ndarray:
    """GraXpert-AI.py apply_correction() / background_extraction.py l.160-176."""
    if correction == "subtraction":
        out = image_hwc - bg_hwc + np.mean(bg_hwc)
    elif correction == "division":
        out = np.empty_like(image_hwc)
        for c in range(image_hwc.shape[-1]):
            out[:, :, c] = image_hwc[:, :, c] / bg_hwc[:, :, c] * np.mean(image_hwc[:, :, c])
    else:
        raise ValueError("correction must be 'subtraction' or 'division'")
    return np.clip(out, 0.0, 1.0).astype(np.float32)


def graxpert_bge(img: np.ndarray, smoothing: float = 0.0, correction: str = "subtraction",
                 use_gpu: bool = False, model_path: str | None = None, kernel: str = "siril",
                 rescale_input: bool = False) -> tuple[np.ndarray, np.ndarray]:
    """GraXpert AI BGE. Returns (corrected, background) in the input layout ((C,H,W)/(H,W)/(H,W,C)).

    Defaults reproduce Siril's GraXpert-AI.py script (note: Siril's own default
    smoothing is 0.5; GraXpert's is 0.0). kernel='graxpert' + rescale_input=True
    reproduce the GraXpert 3.1.0rc2 binary. use_gpu=False matches both (Siril forces
    CPU for BGE; GraXpert's build has no ROCm provider).
    """
    a, layout = _to_hwc(img)
    if a.dtype == np.uint16:  # Siril process_image / skimage img_as_float32
        a = a.astype(np.float32) / 65535.0
    elif a.dtype == np.uint8:
        a = a.astype(np.float32) / 255.0
    a = np.ascontiguousarray(a, dtype=np.float32)
    if rescale_input and (np.min(a) < 0 or np.max(a) > 1):  # astroimage.py l.70-71
        lo, hi = float(a.min()), float(a.max())
        a = ((a - lo) / (hi - lo)).astype(np.float32)
    bg = predict_background(a, model_path or latest_model_path(), smoothing=smoothing,
                            kernel=kernel, use_gpu=use_gpu)
    out = apply_correction(a, bg, correction)
    return _from_hwc(out, layout), _from_hwc(bg, layout)


def _main(argv=None):
    from astropy.io import fits

    p = argparse.ArgumentParser(description="GraXpert AI background extraction baseline (standalone).")
    p.add_argument("input", help="input FITS (C,H,W) or (H,W), linear")
    p.add_argument("output", help="output FITS (float32)")
    p.add_argument("--smoothing", type=float, default=0.0,
                   help="0..1 (GraXpert default 0.0; Siril's GraXpert-AI.py default is 0.5)")
    p.add_argument("--correction", choices=["subtraction", "division"], default="subtraction")
    p.add_argument("--cpu", action="store_true",
                   help="CPU only (what Siril and GraXpert actually use); default tries ROCm first")
    p.add_argument("--save-bg", metavar="BG.fit", help="also write the background model")
    p.add_argument("--model", help="ONNX model path (default: latest in ~/.local/share/GraXpert/bge-ai-models)")
    p.add_argument("--kernel", choices=["siril", "graxpert"], default="siril",
                   help="Gaussian kernel size rule: 'siril' (8*sigma+1, Siril script) or "
                        "'graxpert' (~4*sigma, GraXpert binary)")
    p.add_argument("--rescale", action="store_true",
                   help="GraXpert-binary loader: min/max-rescale to [0,1] if data is outside [0,1]")
    p.add_argument("--graxpert-binary", action="store_true", help="shorthand for --kernel graxpert --rescale")
    args = p.parse_args(argv)
    if args.graxpert_binary:
        args.kernel, args.rescale = "graxpert", True

    with fits.open(args.input) as hdul:
        data = np.asarray(hdul[0].data)
        header = hdul[0].header.copy()
    if data.dtype.kind == "f":
        data = data.astype(np.float32)
    model = args.model or latest_model_path()
    t0 = time.perf_counter()
    out, bg = graxpert_bge(data, smoothing=args.smoothing, correction=args.correction,
                           use_gpu=not args.cpu, model_path=model, kernel=args.kernel,
                           rescale_input=args.rescale)
    dt = time.perf_counter() - t0
    print(f"[graxpert_bge] model={model} smoothing={args.smoothing} correction={args.correction} "
          f"kernel={args.kernel} rescale={args.rescale} providers={last_used_providers()} time={dt:.2f}s",
          file=sys.stderr)
    for k in ("BZERO", "BSCALE", "BITPIX"):
        header.remove(k, ignore_missing=True)
    header["HISTORY"] = f"graxpert_bge.py smoothing={args.smoothing} {args.correction} kernel={args.kernel}"
    fits.writeto(args.output, out, header=header, overwrite=True)
    if args.save_bg:
        fits.writeto(args.save_bg, bg, header=header, overwrite=True)


if __name__ == "__main__":
    _main()
