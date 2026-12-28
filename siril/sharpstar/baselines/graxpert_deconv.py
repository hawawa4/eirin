#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-only
# Port of GraXpert (https://github.com/Steffenhir/GraXpert, GPL-3.0); text in LICENSES/GPL-3.0.txt.
"""Standalone, faithful re-implementation of GraXpert's AI deconvolution.

This reproduces what GraXpert 3.1.0rc2 ("Umbriel", the build installed at
/opt/GraXpert) does for ``-cli -cmd deconv-stellar`` / ``-cmd deconv-obj``,
using the same ONNX models from ~/.local/share/GraXpert/.

Sources followed (GraXpert git commit c3bc2211 "Umbriel", 2025-01-01, which is
the release the installed binary was built from):

* graxpert/deconvolution.py, ``deconvolve()`` lines 12-177 -- the whole
  algorithm below is a line-by-line port:
    - l.19      strength is scaled by 0.95 before being fed to the model
    - l.21-27   PSF size (FWHM in px) -> normalized "sigma" condition:
                stars:      clip((psf/2.355 - 1.5)/3.0, 0.05, 0.95)
                object 1.0.0: clip((psf/2.355 - 1.0)/5.0, 0.05, 0.95)
                object 1.0.1: clip((psf/2.355 - 0.5)/5.5, 0.05, 0.95)
    - l.31-42   batch size sanitising (power of two, /4 for RGB)
    - l.44-64   padding: tile grid of stride 448, window 512; the image is
                extended by *repeating* its last rows/cols (not mirroring),
                then by an `offset`=32 px border on every side
    - l.105-115 per-tile preprocessing: per-channel min subtraction,
                +1e-5, natural log, then (x - mean)/std * 0.1 with mean/std
                over the whole tile (all channels)
    - l.124-135 each colour channel is an independent 1-channel sample; model
                inputs ``gen_input_image`` (N,1,512,512) and ``params``
                (N,2) = [sigma, strength]
    - l.140     the model predicts a residual: out = input - model(input)
    - l.144-147 inverse normalisation: *std/0.1 + mean, exp, + min - 1e-5
    - l.160-161 only the central 448x448 of each 512x512 tile is kept
                (no blending/feathering between tiles)
    - l.171-172 crop to the original size and clip to [0, 1]
* graxpert/astroimage.py, ``set_from_file()`` lines 31-80 -- input handling:
  FITS (C,H,W) -> (H,W,C), mono -> (H,W,1), ``img_as_float32`` and, if
  ``min < 0 or any(x > 1)``, ``exposure.rescale_intensity(out_range=(0,1))``
  i.e. a global min/max rescale (l.70-71). Reproduced in ``_graxpert_load`` and
  ``_rescale_like_graxpert``.
* graxpert/astroimage.py, ``save()`` lines 148-176 -- output is written as
  32-bit float FITS (C,H,W); mono is written as (H,W).
* graxpert/preferences.py lines 46-50 -- defaults: deconvolution_strength=0.5,
  deconvolution_psfsize=5.0, ai_batch_size=4, ai_gpu_acceleration=True.
  (The CLI ``-h`` text claims a psfsize default of "0.3"; that is stale, the
  effective default is 5.0.)
* graxpert/cmdline_tools.py ``DeconvStellarCmdlineTool.execute()`` l.438-518
  and ``DeconvObjCmdlineTool`` l.318-405 -- CLI path: load, deconvolve with the
  preference values, save. No stretching anywhere.
* graxpert/ai_model_handling.py ``get_execution_providers_ordered()``
  l.173-198 -- GraXpert only knows Dml/CoreML/CUDA/CPU providers, so the
  official build runs on CPU on an AMD/Linux box. Here we additionally allow
  ROCm/MIGraphX (as Siril's sirilpy ONNXHelper does), which only changes
  float rounding, not the algorithm.
* Siril's ~/.local/share/siril-scripts/processing/GraXpert-AI.py
  ``deconvolve()`` (l.2144-2335) is an identical port of the same function
  (it only adds (C,H,W) <-> (H,W,C) transposition and a CPU fallback). Note
  that Siril's script does NOT apply GraXpert's [0,1] rescale; it hands the
  raw Siril buffer to the model. Use ``rescale_input=False`` to mimic it.
"""

from __future__ import annotations

import argparse
import copy
import os
import sys
import time

import numpy as np

GRAXPERT_DATA = os.path.expanduser("~/.local/share/GraXpert")
MODEL_PATHS = {
    "stars": os.path.join(GRAXPERT_DATA, "deconvolution-stars-ai-models", "1.0.0", "model.onnx"),
    "object": os.path.join(GRAXPERT_DATA, "deconvolution-object-ai-models", "1.0.1", "model.onnx"),
}
DEFAULT_STRENGTH = 0.5  # preferences.py l.46
DEFAULT_PSFSIZE = 5.0  # preferences.py l.47
DEFAULT_BATCH_SIZE = 4  # preferences.py l.49

_GPU_PROVIDERS = [
    "ROCMExecutionProvider",
    "MIGraphXExecutionProvider",
    "CUDAExecutionProvider",
    "DmlExecutionProvider",
    "CoreMLExecutionProvider",
]

_session_cache: dict = {}


def _get_session(model_path: str, use_gpu: bool):
    import onnxruntime as ort

    key = (model_path, use_gpu)
    if key not in _session_cache:
        avail = ort.get_available_providers()
        providers = [p for p in _GPU_PROVIDERS if use_gpu and p in avail] + ["CPUExecutionProvider"]
        try:
            sess = ort.InferenceSession(model_path, providers=providers)
        except Exception as err:  # same fallback as Siril's GraXpert-AI.py
            print(f"[graxpert_deconv] GPU session failed ({err}); falling back to CPU", file=sys.stderr)
            sess = ort.InferenceSession(model_path, providers=["CPUExecutionProvider"])
        _session_cache[key] = sess
    return _session_cache[key]


def last_used_providers() -> list[str]:
    """Providers of the most recently created ONNX session (for reporting)."""
    if not _session_cache:
        return []
    return list(_session_cache[list(_session_cache)[-1]].get_providers())


def _graxpert_load(img: np.ndarray) -> tuple[np.ndarray, bool]:
    """astroimage.py set_from_file() l.41-71 for an in-memory array.

    Returns (H,W,C) float32 and whether the input was channel-first.
    """
    a = np.asarray(img)
    if a.ndim == 2:
        a = a[:, :, None]
        planar = False
    elif a.ndim == 3 and a.shape[0] in (1, 3):  # (C,H,W), FITS/Siril layout
        a = np.moveaxis(a, 0, -1)
        planar = True
    elif a.ndim == 3 and a.shape[-1] in (1, 3):  # already (H,W,C)
        planar = False
    else:
        raise ValueError(f"unsupported image shape {a.shape}")
    if a.dtype == np.uint16:  # skimage img_as_float32
        a = a.astype(np.float32) / 65535.0
    elif a.dtype == np.uint8:
        a = a.astype(np.float32) / 255.0
    return np.ascontiguousarray(a, dtype=np.float32), planar


def _rescale_like_graxpert(a: np.ndarray) -> tuple[np.ndarray, tuple[float, float] | None]:
    # astroimage.py l.70-71 (note the original's `np.max(img_array > 1)`, i.e.
    # "any pixel > 1") -> skimage exposure.rescale_intensity(out_range=(0,1)),
    # whose in_range='image' is the global min/max over all channels.
    if np.min(a) < 0 or np.max(a > 1):
        lo, hi = float(a.min()), float(a.max())
        return ((a - lo) / (hi - lo)).astype(np.float32), (lo, hi)
    return a, None


def _deconvolve_hwc(image, ai_path, strength, psfsize, batch_size=4, window_size=512, stride=448,
                    use_gpu=True, verbose=False):
    """Port of graxpert/deconvolution.py deconvolve() (l.12-177). image: (H,W,C) float32."""
    if "stars" in ai_path:
        type_ = "Stellar"
    elif "obj" in ai_path:
        type_ = "Obj"
    else:
        raise ValueError("model path must contain 'stars' or 'obj' (GraXpert dispatches on it)")
    strength = 0.95 * strength  # l.19

    if type_ == "Stellar":  # l.21-27
        psfsize = np.clip((psfsize / 2.355 - 1.5) / 3.0, 0.05, 0.95)
    elif "1.0.0" in ai_path:
        psfsize = np.clip((psfsize / 2.355 - 1.0) / 5.0, 0.05, 0.95)
    else:
        psfsize = np.clip((psfsize / 2.355 - 0.5) / 5.5, 0.05, 0.95)

    if batch_size < 1:  # l.31-42
        batch_size = 1
    elif batch_size > 32:
        batch_size = 32
    elif not (batch_size & (batch_size - 1) == 0):
        batch_size = 2 ** (batch_size).bit_length() // 2
    if batch_size >= 4 and image.shape[-1] == 3:
        batch_size = batch_size // 4

    num_colors = image.shape[-1]
    H, W, _ = image.shape
    offset = int((window_size - stride) / 2)

    h, w, _ = image.shape  # l.49-64
    ith = int(h / stride) + 1
    itw = int(w / stride) + 1
    dh = ith * stride - h
    dw = itw * stride - w
    image = np.concatenate((image, image[(h - dh):, :, :]), axis=0)
    image = np.concatenate((image, image[:, (w - dw):, :]), axis=1)
    h, w, _ = image.shape
    image = np.concatenate((image, image[(h - offset):, :, :]), axis=0)
    image = np.concatenate((image[:offset, :, :], image), axis=0)
    image = np.concatenate((image, image[:, (w - offset):, :]), axis=1)
    image = np.concatenate((image[:, :offset, :], image), axis=1)

    output = copy.deepcopy(image)
    session = _get_session(ai_path, use_gpu)
    if verbose:
        print(f"[graxpert_deconv] providers: {session.get_providers()}, sigma={float(psfsize):.4f}, "
              f"strength_p={strength:.4f}, tiles={ith}x{itw}, batch={batch_size}", file=sys.stderr)

    for b in range(0, ith * itw + batch_size, batch_size):  # l.83
        input_tiles, params = [], []
        for t_idx in range(0, batch_size):
            index = b + t_idx
            i = index % ith
            j = index // ith
            if i >= ith or j >= itw:
                break
            x = stride * i
            y = stride * j
            tile = image[x:x + window_size, y:y + window_size, :]
            _min = np.min(tile, axis=(0, 1))  # l.107-115
            tile = tile - _min + 1e-5
            tile = np.log(tile)
            _mean = tile.mean()
            _std = tile.std()
            _mean, _std = _mean.astype(np.float32), _std.astype(np.float32)
            tile = (tile - _mean) / _std * 0.1
            params.append([_mean, _std, _min])
            input_tiles.append(tile)
        if not input_tiles:
            continue

        input_tiles = np.array(input_tiles)  # l.124-135
        input_tiles = np.moveaxis(input_tiles, -1, 1)
        input_tiles = np.reshape(input_tiles, [input_tiles.shape[0] * num_colors, 1, window_size, window_size])
        sigma = np.full(shape=(input_tiles.shape[0], 1), fill_value=psfsize, dtype=np.float32)
        strenght_p = np.full(shape=(input_tiles.shape[0], 1), fill_value=strength, dtype=np.float32)
        conds = np.concatenate([sigma, strenght_p], axis=-1)
        if type_ == "Obj" and "1.0.0" in ai_path:
            feeds = {"gen_input_image": input_tiles, "sigma": sigma, "strenght": strenght_p}
        else:
            feeds = {"gen_input_image": input_tiles, "params": conds}
        session_result = session.run(None, feeds)[0]

        output_tiles = np.array(list(session_result))  # l.136-147
        output_tiles = input_tiles - output_tiles
        output_tiles = np.reshape(output_tiles, [output_tiles.shape[0] // num_colors, num_colors, window_size, window_size])
        output_tiles = np.moveaxis(output_tiles, 1, -1)
        for idx in range(len(params)):
            output_tiles[idx] = output_tiles[idx] * params[idx][1] / 0.1 + params[idx][0]
            output_tiles[idx] = np.exp(output_tiles[idx])
            output_tiles[idx] = output_tiles[idx] + params[idx][2] - 1e-5

        for t_idx, tile in enumerate(output_tiles):  # l.149-161
            index = b + t_idx
            i = index % ith
            j = index // ith
            if i >= ith or j >= itw:
                break
            x = stride * i
            y = stride * j
            tile = tile[offset:offset + stride, offset:offset + stride, :]
            output[x + offset:stride * (i + 1) + offset, y + offset:stride * (j + 1) + offset, :] = tile

    output = output[offset:H + offset, offset:W + offset, :]  # l.171-172
    return np.clip(output, 0.0, 1.0)


def graxpert_deconv(img: np.ndarray, mode: str = "stars", strength: float = DEFAULT_STRENGTH,
                    psfsize: float = DEFAULT_PSFSIZE, use_gpu: bool = True,
                    batch_size: int = DEFAULT_BATCH_SIZE, rescale_input: bool = True,
                    restore_input_range: bool = False, model_path: str | None = None,
                    verbose: bool = False) -> np.ndarray:
    """Run GraXpert AI deconvolution exactly as ``GraXpert -cli -cmd deconv-*`` does.

    Args:
        img: float32 image, (C,H,W) [FITS/Siril layout] or (H,W). Expected in [0,1]
            and LINEAR (GraXpert never stretches; the model sees a per-tile log).
        mode: 'stars' (deconv-stellar, model 1.0.0) or 'object' (deconv-obj, model 1.0.1).
        strength: 0..1, GraXpert default 0.5 (multiplied by 0.95 internally).
        psfsize: seeing FWHM in pixels, GraXpert default 5.0.
        use_gpu: try ROCm/MIGraphX/CUDA/DML/CoreML before CPU.
        batch_size: GraXpert ai_batch_size (affects speed only).
        rescale_input: apply GraXpert's file-loader rule (global min/max rescale to
            [0,1] if any pixel < 0 or > 1). True == GraXpert binary; False == Siril's
            GraXpert-AI.py script (which feeds raw pixel data).
        restore_input_range: NOT GraXpert behaviour, a benchmarking convenience: if the
            rescale was applied, map the output back to the input's original min/max so
            it can be compared pixel-for-pixel with the input/other tools.
        model_path: override the ONNX file (must contain 'stars' or 'obj' in its path).

    Returns:
        Array with the same layout as the input (C,H,W) or (H,W), float32, clipped [0,1].
        NOTE: if the input was rescaled, the output stays in the rescaled range (as in
        the GraXpert binary output file) unless restore_input_range=True.
    """
    if mode not in MODEL_PATHS:
        raise ValueError("mode must be 'stars' or 'object'")
    ai_path = model_path or MODEL_PATHS[mode]
    a, planar = _graxpert_load(img)
    scale = None
    if rescale_input:
        a, scale = _rescale_like_graxpert(a)
        if scale is not None and verbose:
            print(f"[graxpert_deconv] input outside [0,1]: rescaled from [{scale[0]:.4g}, {scale[1]:.4g}] "
                  "like GraXpert's loader", file=sys.stderr)
    out = _deconvolve_hwc(a, ai_path, float(strength), float(psfsize), batch_size=batch_size,
                          use_gpu=use_gpu, verbose=verbose).astype(np.float32)
    if restore_input_range and scale is not None:
        out = (out * (scale[1] - scale[0]) + scale[0]).astype(np.float32)
    if np.asarray(img).ndim == 2:
        return out[:, :, 0]
    return np.ascontiguousarray(np.moveaxis(out, -1, 0)) if planar else out


def _main(argv=None):
    from astropy.io import fits

    p = argparse.ArgumentParser(description="GraXpert AI deconvolution baseline (standalone).")
    p.add_argument("input", help="input FITS (C,H,W) or (H,W)")
    p.add_argument("output", help="output FITS (float32)")
    p.add_argument("--mode", choices=["stars", "object"], default="stars")
    p.add_argument("--strength", type=float, default=DEFAULT_STRENGTH)
    p.add_argument("--psfsize", type=float, default=DEFAULT_PSFSIZE)
    p.add_argument("--batch-size", type=int, default=DEFAULT_BATCH_SIZE)
    p.add_argument("--cpu", action="store_true", help="disable GPU execution providers")
    p.add_argument("--no-rescale", action="store_true",
                   help="skip GraXpert's [0,1] min/max rescale (= Siril GraXpert-AI.py behaviour)")
    p.add_argument("--restore-range", action="store_true",
                   help="map a rescaled result back to the input's min/max (not GraXpert behaviour)")
    args = p.parse_args(argv)

    with fits.open(args.input) as hdul:
        data = np.asarray(hdul[0].data)
        header = hdul[0].header.copy()
    t0 = time.perf_counter()
    out = graxpert_deconv(data, mode=args.mode, strength=args.strength, psfsize=args.psfsize,
                          use_gpu=not args.cpu, batch_size=args.batch_size,
                          rescale_input=not args.no_rescale, restore_input_range=args.restore_range,
                          verbose=True)
    dt = time.perf_counter() - t0
    print(f"[graxpert_deconv] {args.mode} strength={args.strength} psfsize={args.psfsize} "
          f"providers={last_used_providers()} time={dt:.2f}s", file=sys.stderr)
    for k in ("BZERO", "BSCALE", "BITPIX"):
        header.remove(k, ignore_missing=True)
    fits.writeto(args.output, out, header=header, overwrite=True)


if __name__ == "__main__":
    _main()
