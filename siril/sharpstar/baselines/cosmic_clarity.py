#!/usr/bin/env python3
"""Run the installed Seti Astro Cosmic Clarity *Sharpen* (V6.5 AI3.5s) on a numpy image.

This drives the real PyInstaller binary (/opt/CosmicClarity/SetiAstroCosmicClarity)
the same way Siril's CosmicClarity_Sharpen.py (v2.1.3,
~/.local/share/siril-scripts/processing/) does:

    SetiAstroCosmicClarity --sharpening_mode=<mode> --stellar_amount=<a>
        --nonstellar_strength=<s> --nonstellar_amount=<a2>
        [--disable_gpu] [--auto_detect_psf] [--sharpen_channels_separately]

The binary always processes *every* file in ``<exe_dir>/input`` and writes
``<exe_dir>/output/<name>_sharpened.<ext>`` (exe_dir = dirname(sys.executable)).
To never touch /opt/CosmicClarity, each call builds a throw-away "shadow" install
in a temp dir: a copy of the 45 MB launcher plus symlinks to ``_internal`` and the
model files, with private input/ output/ dirs. The PyInstaller bootloader resolves
``_internal`` and the models next to the copied launcher, so it behaves exactly
like the installed program.

Differences from the Siril script (all numerically irrelevant):
* the input is written as 32-bit float FITS instead of 32-bit float TIFF; in
  CC's ``sharpen_image()`` both paths yield the identical float32 (H,W,3) array
  (no rescaling for float data, mono is replicated to 3 channels);
* auto_detect_psf defaults to False here (CC's own CLI default) whereas the Siril
  GUI/CLI script defaults it to True. It only affects non-stellar sharpening.

What CC does internally (SetiAstroCosmicClarity.py, github.com/setiastro/cosmicclarity):
* pads 16 px of the global median around the image;
* "linear" detection: if median(img - min(img)) < 0.08 it applies an unlinked
  midtones stretch to median 0.25 (``stretch_image``), and inverts it afterwards
  (``unstretch_image``, using the medians of the *sharpened* image);
* converts RGB to YCbCr and sharpens only Y (unless sharpen_channels_separately);
* 256x256 chunks, 64 px overlap, 16 px chunk border discarded, averaged overlaps;
* result = (1-amount)*input + amount*model(input) per chunk;
* non-stellar: interpolates between the radius-1/2/4/8 models according to
  nonstellar_strength (or a per-chunk SEP FWHM estimate with auto_detect_psf).

GPU: the Linux build bundles CUDA-only torch (+ CUDA onnxruntime); DirectML is
Windows-only. On an AMD GPU it prints "No GPU acceleration available. Using CPU."
and runs on CPU threads. ``last_run_info()`` reports what the binary said.
"""

from __future__ import annotations

import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time

import numpy as np

CC_DIR = os.environ.get("COSMIC_CLARITY_DIR", "/opt/CosmicClarity")
CC_EXE = "SetiAstroCosmicClarity"
MODES = ("Stellar Only", "Non-Stellar Only", "Both")

_last_info: dict = {}


def last_run_info() -> dict:
    """{'device': 'CPU'|'GPU'|..., 'seconds': float, 'log': str} of the last run."""
    return dict(_last_info)


def cc_treats_as_linear(img: np.ndarray) -> bool:
    """CC's rule (sharpen_image): pad 16 px of the median, then median(x - min) < 0.08."""
    a = np.asarray(img, dtype=np.float32)
    if a.ndim == 3:
        a = np.moveaxis(a, 0, -1)
    pad = [(16, 16), (16, 16)] + ([(0, 0)] if a.ndim == 3 else [])
    border = np.pad(a, pad, constant_values=np.median(a))
    return bool(np.median(border - border.min()) < 0.08)


def _make_shadow_install(root: str, cc_dir: str) -> str:
    shadow = os.path.join(root, "cc")
    os.makedirs(os.path.join(shadow, "input"))
    os.makedirs(os.path.join(shadow, "output"))
    for name in os.listdir(cc_dir):
        if name in ("input", "output", CC_EXE):
            continue
        os.symlink(os.path.join(cc_dir, name), os.path.join(shadow, name))
    # a real copy (not a symlink) so sys.executable -> shadow dir
    shutil.copy2(os.path.join(cc_dir, CC_EXE), os.path.join(shadow, CC_EXE))
    return shadow


def cosmic_clarity_sharpen(img: np.ndarray, mode: str = "Stellar Only", stellar_amount: float = 0.5,
                           nonstellar_strength: float = 3, nonstellar_amount: float = 0.5,
                           linear: bool | None = None, use_gpu: bool = True,
                           auto_detect_psf: bool = False, sharpen_channels_separately: bool = False,
                           cc_dir: str = CC_DIR, tmp_root: str | None = None,
                           verbose: bool = False) -> np.ndarray:
    """Sharpen with the installed Cosmic Clarity binary.

    Args:
        img: float32 (C,H,W) with C in {1,3}, or (H,W). Any range is passed through
            unchanged (CC does not rescale float input).
        mode: 'Stellar Only' | 'Non-Stellar Only' | 'Both'.
        stellar_amount: 0..1 blend of the stellar model output (Siril default 0.5;
            the bare binary's argparse default is 0.9).
        nonstellar_strength: 1..8 PSF radius for non-stellar sharpening.
        nonstellar_amount: 0..1 blend of the non-stellar model output.
        linear: CC has no such switch; it auto-detects (median(img-min) < 0.08 ->
            internal stretch/unstretch). None = let CC decide (faithful). If a bool is
            given it is only *checked* against CC's rule and a warning is printed on
            mismatch; the data are never altered.
        use_gpu: omit/pass --disable_gpu (no effect on AMD: binary is CUDA-only).
        auto_detect_psf, sharpen_channels_separately: binary flags.
        cc_dir: Cosmic Clarity install dir (read-only use).
        tmp_root: where to create the temporary shadow install (default: system tmp).

    Returns:
        float32 array in the same layout as the input.
    """
    from astropy.io import fits

    if mode not in MODES:
        raise ValueError(f"mode must be one of {MODES}")
    a = np.asarray(img)
    if a.dtype == np.uint16:
        a = a.astype(np.float32) / 65535.0  # as the Siril script does
    a = a.astype(np.float32)
    orig_ndim, orig_c = a.ndim, (a.shape[0] if a.ndim == 3 else None)
    if a.ndim == 3 and a.shape[0] == 1:
        a = a[0]  # CC rejects (1,H,W) FITS; mono must be 2-D
    elif not (a.ndim == 2 or (a.ndim == 3 and a.shape[0] == 3)):
        raise ValueError(f"expected (H,W), (1,H,W) or (3,H,W), got {a.shape}")

    if linear is not None:
        cc_linear = cc_treats_as_linear(a)
        if cc_linear != linear:
            print(f"[cosmic_clarity] warning: linear={linear} but CC will treat the image as "
                  f"{'linear (internal stretch)' if cc_linear else 'non-linear (no stretch)'}",
                  file=sys.stderr)

    cmd_args = [
        f"--sharpening_mode={mode}",
        f"--stellar_amount={stellar_amount}",
        f"--nonstellar_strength={nonstellar_strength}",
        f"--nonstellar_amount={nonstellar_amount}",
    ]
    if not use_gpu:
        cmd_args.append("--disable_gpu")
    if auto_detect_psf:
        cmd_args.append("--auto_detect_psf")
    if sharpen_channels_separately:
        cmd_args.append("--sharpen_channels_separately")

    with tempfile.TemporaryDirectory(prefix="cc_sharpen_", dir=tmp_root) as root:
        shadow = _make_shadow_install(root, cc_dir)
        in_path = os.path.join(shadow, "input", "image.fit")
        out_path = os.path.join(shadow, "output", "image_sharpened.fit")
        fits.writeto(in_path, a, overwrite=True)
        t0 = time.perf_counter()
        proc = subprocess.run([os.path.join(shadow, CC_EXE)] + cmd_args, cwd=shadow,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        dt = time.perf_counter() - t0
        log = proc.stdout.replace("\r", "\n")
        if verbose:
            print("\n".join(l for l in log.splitlines() if l.strip() and not l.startswith("Progress")),
                  file=sys.stderr)
        if proc.returncode != 0 or not os.path.isfile(out_path):
            raise RuntimeError(f"Cosmic Clarity failed (rc={proc.returncode}):\n{log[-3000:]}")
        out = np.asarray(fits.getdata(out_path), dtype=np.float32)

    m = re.search(r"Using (CUDA|DirectML|CPU|MPS)[^\n]*", log)
    _last_info.clear()
    _last_info.update(device=("GPU (" + m.group(1) + ")" if m and m.group(1) != "CPU" else "CPU"),
                      seconds=dt, log=log)

    if orig_ndim == 2:
        return out
    if orig_c == 1:
        return out[None]
    return out


def _main(argv=None):
    from astropy.io import fits

    p = argparse.ArgumentParser(description="Cosmic Clarity Sharpen baseline (runs the installed binary).")
    p.add_argument("input", help="input FITS (C,H,W) or (H,W)")
    p.add_argument("output", help="output FITS (float32)")
    p.add_argument("--mode", choices=MODES, default="Stellar Only")
    p.add_argument("--stellar-amount", type=float, default=0.5)
    p.add_argument("--nonstellar-strength", type=float, default=3)
    p.add_argument("--nonstellar-amount", type=float, default=0.5)
    p.add_argument("--auto-psf", action="store_true", help="--auto_detect_psf (Siril script default: on)")
    p.add_argument("--separate-channels", action="store_true")
    p.add_argument("--cpu", action="store_true", help="pass --disable_gpu")
    args = p.parse_args(argv)

    with fits.open(args.input) as hdul:
        data = np.asarray(hdul[0].data)
        header = hdul[0].header.copy()
    out = cosmic_clarity_sharpen(data, mode=args.mode, stellar_amount=args.stellar_amount,
                                 nonstellar_strength=args.nonstellar_strength,
                                 nonstellar_amount=args.nonstellar_amount, use_gpu=not args.cpu,
                                 auto_detect_psf=args.auto_psf,
                                 sharpen_channels_separately=args.separate_channels, verbose=True)
    info = last_run_info()
    print(f"[cosmic_clarity] mode={args.mode} device={info['device']} binary_time={info['seconds']:.2f}s",
          file=sys.stderr)
    for k in ("BZERO", "BSCALE", "BITPIX"):
        header.remove(k, ignore_missing=True)
    fits.writeto(args.output, out, header=header, overwrite=True)


if __name__ == "__main__":
    _main()
