"""No-ground-truth background metrics for real stacks (lower = better for all).

flatness  : robust spread (P95-P5) of 64-px tile medians of the luminance over the fully covered
            area, in units of the tile-median noise (sigma_pix / 64 * 1.25). Measures any large-scale
            structure left (gradient remnants, but also real nebulosity -> compare methods on the same image).
edge      : the low-coverage border band (where local noise > 1.25 x core noise) vs the adjacent core band:
            |median(band) - median(core ring)| per channel, in units of sigma_pix/sqrt(n_eff) -> mean over
            channels of the max over the four sides (a step/banding detector).
colour    : spread (P95-P5) of tile (R-G) and (B-G) medians in tile-noise units (colour blotches).
The coverage band comes from the ORIGINAL image (pass orig=...), so all methods are scored on the same pixels.
"""
import numpy as np
import os, sys
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R)
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import block_noise


def tile_medians(a, v, b):
    H, W = a.shape[-2:]
    h, w = H // b, W // b
    t = a[..., :h * b, :w * b].reshape(*a.shape[:-2], h, b, w, b)
    vt = v[:h * b, :w * b].reshape(h, b, w, b)
    full = vt.all(axis=(1, 3))
    med = np.median(np.moveaxis(t, -3, -2).reshape(*a.shape[:-2], h, w, b * b), -1)
    return med, full


def coverage_band(orig, b=16, thr=1.25):
    v = valid_mask_np(orig)
    s = block_noise(orig, v, b)
    core = np.nanmedian(s[s.shape[0] // 4:3 * s.shape[0] // 4, s.shape[1] // 4:3 * s.shape[1] // 4])
    band = np.isfinite(s) & (s > thr * core)
    return band, np.isfinite(s) & ~band, core, v


def metrics(img, orig, b_tile=64):
    """img, orig: (3,H,W). Returns dict."""
    v = valid_mask_np(orig)
    sb = block_noise(orig, v, 16)
    sig = float(np.nanmedian(sb))
    lum = img.mean(0)
    med, full = tile_medians(lum, v, b_tile)
    vals = med[full]
    tn = 1.25 * sig / b_tile
    flat = (np.percentile(vals, 95) - np.percentile(vals, 5)) / tn if vals.size > 10 else np.nan
    cm, _ = tile_medians(img, v, b_tile)
    rg = (cm[0] - cm[1])[full]; bg_ = (cm[2] - cm[1])[full]
    col = 0.5 * ((np.percentile(rg, 95) - np.percentile(rg, 5)) + (np.percentile(bg_, 95) - np.percentile(bg_, 5))) / tn
    # edge band contrast (16 px blocks)
    band, core, cn, _ = coverage_band(orig)
    b = 16
    h, w = band.shape
    m16, f16 = tile_medians(img, v, b)          # (3,h,w)
    # core ring: core blocks within 6 blocks of a band block
    from scipy.ndimage import binary_dilation
    ring = binary_dilation(band, iterations=6) & core & f16
    bandv = band & f16
    if bandv.sum() < 5 or ring.sum() < 5:
        edge = np.nan
    else:
        nb = 1.25 * cn / b
        e = []
        for c in range(3):
            e.append(abs(np.median(m16[c][bandv]) - np.median(m16[c][ring])) / nb)
        edge = float(np.mean(e))
    return dict(flat=float(flat), edge=edge, colour=float(col), band_frac=float(band.mean()))
