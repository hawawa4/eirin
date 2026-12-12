"""Backend-agnostic EirinSharpStar processing pipeline.

    image (C,H,W) float32 [0,1], linear or stretched
      -> per channel invertible MTF normalisation (median -> 0.2 if darker)
      -> network (per channel, tiled with feathered overlap)
      -> inverse MTF
The network is passed in as a callable `run(batch (N,1,h,w) float32, s float) -> (N,1,h,w)`.
"""
from __future__ import annotations

import numpy as np

NORM_TARGET = 0.2
FLUX_SIGMA = 16      # flux lock neighbourhood (px), linear data
GUARD_SIZE = 31      # structures wider than this (px) count as extended (nebula, galaxy bodies)


def mtf(m, x):
    return (m - 1) * x / ((2 * m - 1) * x - m)


def mtf_for(target, value):
    return value * (target - 1) / (2 * value * target - value - target)


def normalise(ch: np.ndarray):
    med = float(np.clip(np.median(ch), 1e-6, 0.999))
    m = mtf_for(NORM_TARGET, med) if med < NORM_TARGET else 0.5
    return mtf(m, np.clip(ch, 0, 1)).astype(np.float32), m


def denormalise(ch: np.ndarray, m: float):
    return mtf(1 - m, np.clip(ch, 0, 1)).astype(np.float32)


def _window(t: int, ov: int):
    w = np.ones(t, np.float32)
    if ov > 0:
        r = 0.5 - 0.5 * np.cos(np.linspace(0, np.pi, ov + 2)[1:-1])
        w[:ov] = r; w[-ov:] = r[::-1]
    return np.outer(w, w)


def tiled(run, ch: np.ndarray, s, tile=512, overlap=64, batch=4, factor=16, progress=None, tta=1,
          region=None, pre=None):
    """Apply run() over a single 2-D channel with overlapping, feathered tiles.
    pre: optional pointwise function applied to each tile before run() (e.g. the normalisation).
    region: optional (y0, y1, x0, x1): run only the tiles of the full-image grid that touch this
    region and return the result for it alone. Identical to tiled(...)[y0:y1, x0:x1], because the
    network sees exactly the same tiles (previews then equal the final result)."""
    H, W = ch.shape
    pad = overlap
    # reflect pad so borders get full context; also round up to a multiple of factor
    Hp = H + 2 * pad; Wp = W + 2 * pad
    t = min(tile, max(Hp, Wp))
    t = int(np.ceil(t / factor) * factor)
    step = t - overlap
    ny = max(1, int(np.ceil((Hp - overlap) / step)))
    nx = max(1, int(np.ceil((Wp - overlap) / step)))
    Ht = (ny - 1) * step + t; Wt = (nx - 1) * step + t
    x = np.pad(ch, ((pad, Ht - H - pad), (pad, Wt - W - pad)), mode='reflect')
    ry0, ry1, rx0, rx1 = region if region is not None else (0, H, 0, W)
    ry0 += pad; ry1 += pad; rx0 += pad; rx1 += pad       # padded coordinates
    coords = [(iy * step, ix * step) for iy in range(ny) for ix in range(nx)
              if iy * step < ry1 and iy * step + t > ry0 and ix * step < rx1 and ix * step + t > rx0]
    oy = min(c[0] for c in coords); ox = min(c[1] for c in coords)
    hh = max(c[0] for c in coords) + t - oy; ww = max(c[1] for c in coords) + t - ox
    acc = np.zeros((hh, ww), np.float32); wsum = np.zeros((hh, ww), np.float32)
    win = _window(t, overlap)
    for i in range(0, len(coords), batch):
        cs = coords[i:i + batch]
        b = np.stack([x[y:y + t, xx:xx + t] for y, xx in cs])[:, None]
        if pre is not None:
            b = pre(b).astype(np.float32)
        if tta <= 1:
            o = run(b, s)[:, 0]
        else:   # average over flips (2: horizontal, 4: + vertical + both)
            flips = [(), (3,), (2,), (2, 3)][:tta]
            o = np.mean([np.flip(run(np.ascontiguousarray(np.flip(b, f)) if f else b, s), f) if f else run(b, s)
                         for f in flips], axis=0)[:, 0]
        for (y, xx), oo in zip(cs, o):
            acc[y - oy:y - oy + t, xx - ox:xx - ox + t] += oo * win
            wsum[y - oy:y - oy + t, xx - ox:xx - ox + t] += win
        if progress:
            progress(min(1.0, (i + len(cs)) / len(coords)))
    out = acc / np.maximum(wsum, 1e-8)
    return out[ry0 - oy:ry1 - oy, rx0 - ox:rx1 - ox]


def lowfreq_offset(delta: np.ndarray, block: int = 32) -> np.ndarray:
    """Smooth map of the median of `delta` in blocks: any large-scale drift of the change.
    Star corrections are local (brighter core / dimmer wings) and barely move block medians."""
    H, W = delta.shape
    by, bx = max(1, H // block), max(1, W // block)
    hc, wc = by * block if H >= block else H, bx * block if W >= block else W
    d = delta[:hc, :wc]
    if H >= block and W >= block:
        med = np.median(d.reshape(by, block, bx, block).transpose(0, 2, 1, 3).reshape(by, bx, -1), axis=2)
    else:
        med = np.full((1, 1), np.median(d))
    # 3x3 median of block medians (robust to a block dominated by one big star), then bilinear upsample
    if med.shape[0] >= 3 and med.shape[1] >= 3:
        p = np.pad(med, 1, mode='edge')
        stack = np.stack([p[i:i + med.shape[0], j:j + med.shape[1]] for i in range(3) for j in range(3)])
        med = np.median(stack, axis=0)
    yc = (np.arange(H) + 0.5) / block - 0.5
    xc = (np.arange(W) + 0.5) / block - 0.5
    yi = np.clip(yc, 0, med.shape[0] - 1); xi = np.clip(xc, 0, med.shape[1] - 1)
    y0 = np.floor(yi).astype(int); x0 = np.floor(xi).astype(int)
    y1 = np.minimum(y0 + 1, med.shape[0] - 1); x1 = np.minimum(x0 + 1, med.shape[1] - 1)
    fy = (yi - y0)[:, None]; fx = (xi - x0)[None, :]
    top = med[y0][:, x0] * (1 - fx) + med[y0][:, x1] * fx
    bot = med[y1][:, x0] * (1 - fx) + med[y1][:, x1] * fx
    return (top * (1 - fy) + bot * fy).astype(np.float32)


def norm_params(img: np.ndarray):
    """Per-channel normalisation midtones computed on the FULL image (use for previews of crops)."""
    x = img[None] if img.ndim == 2 else img
    out = []
    for ch in x:
        # subsample large images for speed; the median is robust to it
        step = max(1, int(np.sqrt(ch.size / 4e6)))
        out.append(normalise(ch[::step, ::step])[1])
    return out


def _norm_lum(x, norm):
    return np.mean([mtf(m, np.clip(c, 0, 1)) for m, c in zip(norm, x)], 0).astype(np.float32)


def guard_params(img: np.ndarray, norm=None):
    """Global parameters of the structure guard, computed on the FULL image (pass to sharpen for previews)."""
    from scipy import ndimage as ndi
    x = img[None] if img.ndim == 2 else img
    norm = norm_params(x) if norm is None else norm
    step = max(1, int(np.sqrt(x[0].size / 4e6)))
    L = _norm_lum(x[:, ::step, ::step], norm)
    op = ndi.grey_opening(L, size=(max(3, GUARD_SIZE // step) | 1,) * 2)
    floor = float(np.percentile(op, 10))
    L = _norm_lum(x[:, :2048, :2048], norm)        # noise from full-resolution pixel differences
    d = (L[1:, 1:] - L[:-1, :-1]).ravel()[::3]
    sig = float(1.4826 * np.median(np.abs(d - np.median(d))) / np.sqrt(2))
    return floor, max(sig, 1e-5)


def guard_mask(x: np.ndarray, norm, params, a=1.0, k=3.0) -> np.ndarray:
    """0..1 map of how much of the local signal is compact (stars) rather than extended structure.
    The network's change is multiplied by it, so large bright objects (planetary nebulae, galaxy
    cores, bright nebula) can never be "deconvolved" as if they were bloated stars."""
    from scipy import ndimage as ndi
    floor, sig = params
    L = _norm_lum(x, norm)
    op = ndi.grey_opening(L, size=(GUARD_SIZE, GUARD_SIZE))
    m = np.clip((L - op) / (a * np.clip(op - floor, 0, None) + k * sig), 0, 1)
    m = ndi.maximum_filter(m, size=5)
    return ndi.gaussian_filter(m, 1.5).astype(np.float32)


def looks_linear(img: np.ndarray) -> bool:
    """Heuristic: in linear stacks almost all pixels sit within a few % of the sky level.
    On 12 Seestar test images: (p99-median)/median <= 0.35 for linear, >= 1.49 for stretched;
    MAD/median <= 0.025 for linear, >= 0.063 for stretched."""
    x = img[None] if img.ndim == 2 else img
    H, W = x.shape[1:]
    lum = x[:, H // 10: H - H // 10: 4, W // 10: W - W // 10: 4].mean(axis=0)   # central 80 %
    lum = lum[lum > 1e-6]                       # ignore empty borders (rotation / mosaic edges)
    if lum.size < 100:
        return False
    med = max(float(np.median(lum)), 1e-6)
    p99 = float(np.percentile(lum, 99))
    mad = 1.4826 * float(np.median(np.abs(lum - med)))
    return bool((p99 - med) / med < 0.8)


def flux_lock(delta: np.ndarray, sigma: float = FLUX_SIGMA) -> np.ndarray:
    """Linear data: light is only moved, never created. Positive changes (brighter star cores) are
    scaled down wherever they exceed the light removed nearby (dimmer wings/halo):
    delta+ * min(1, G*delta- / G*delta+). Bench: star flux ratio 1.08 -> 1.00, colour shift and
    flux spread halve, at a small cost in tightness."""
    from scipy import ndimage as ndi
    w = int(round(np.sqrt(4 * sigma ** 2 + 1))) | 1      # three box passes ~ Gaussian(sigma), O(1) per pixel

    def smooth(a):
        for _ in range(3):
            a = ndi.uniform_filter(a, w, mode='reflect')
        return a
    p = np.maximum(delta, 0); n = np.maximum(-delta, 0)
    k = smooth(n) / np.maximum(smooth(p), 1e-12)
    return (delta - p * (1 - np.clip(k, 0, 1))).astype(np.float32)


def mfeat(m: float) -> float:
    """Normalisation-midtone feature fed to the network (0 = no stretch applied, 1 = extreme)."""
    return float(np.clip(-np.log10(max(m, 1e-6)) / 2.5, 0, 1))


REGION_MARGIN = 160  # context (px) around a preview region for the guard, lock, flux-lock and dering filters
BLOCK = 32           # background-lock block size; region contexts are aligned to it


def sharpen(img: np.ndarray, run, strength, tile=512, overlap=64, progress=None, norm=None, linear=None, tta=1,
            lock_background=True, guard=True, dering=True, region=None, conserve_flux=True):
    """img: (C,H,W) or (H,W) float32 in [0,1]. Returns same shape.
    strength: stars strength, or (stars, nebula).
    norm: optional per-channel midtones from norm_params() of the full image.
    linear: whether the image is linear (None = auto-detect).
    guard: True / False, or guard_params() of the full image (for previews of crops).
    dering: never let a pixel fall below both its original value and the local sky floor (no black
            specks / dark holes next to bright stars).
    conserve_flux: on linear data, never add net light to stars (flux_lock).
    region: optional (y0, y1, x0, x1) of the FULL image: compute only this part (for previews), with
            exactly the result the full image would get there.
    run(batch, cond) receives cond = (stars, nebula, linear_flag, midtone_feature)."""
    squeeze = img.ndim == 2
    x = img[None] if squeeze else img
    C, H, W = x.shape
    if region is None:
        cy0, cy1, cx0, cx1 = 0, H, 0, W
    else:
        y0, y1, x0, x1 = region
        cy0 = max(0, y0 - REGION_MARGIN) // BLOCK * BLOCK; cy1 = min(H, y1 + REGION_MARGIN)
        cx0 = max(0, x0 - REGION_MARGIN) // BLOCK * BLOCK; cx1 = min(W, x1 + REGION_MARGIN)
    ctx = (cy0, cy1, cx0, cx1)
    xc = x[:, cy0:cy1, cx0:cx1]
    out = np.empty_like(xc, dtype=np.float32)
    if norm is None:
        norm = norm_params(x)
    if linear is None:
        linear = looks_linear(x)
    st = tuple(strength) if isinstance(strength, (tuple, list)) else (float(strength), 0.0)
    st = (st + (0.0, 0.0))[:2]
    gm = None
    if guard is not False:
        gp = guard_params(x, norm) if guard is True else guard
        gm = guard_mask(xc, norm, gp) ** (1.0 - 0.5 * float(np.clip(st[1], 0, 1)))
    for c in range(C):
        m = norm[c]
        p = (lambda f, c=c: progress((c + f) / C)) if progress else None
        cond = (st[0], st[1], 1.0 if linear else 0.0, mfeat(m))
        y = tiled(run, x[c], cond, tile, overlap, progress=p, tta=tta, region=ctx,
                  pre=lambda b, m=m: mtf(m, np.clip(b, 0, 1)))
        # apply as a delta so out-of-range values (e.g. <0 or >1) pass through untouched
        delta = denormalise(y, m) - np.clip(xc[c], 0, 1)
        if lock_background:
            delta = delta - lowfreq_offset(delta, BLOCK)  # background lock: no large-scale brightness drift
        if gm is not None:
            delta = delta * gm
        if conserve_flux and linear:
            delta = flux_lock(delta)
        out[c] = xc[c] + delta
        if dering:
            from scipy import ndimage as ndi
            floor = np.minimum(xc[c], ndi.grey_opening(xc[c], size=(GUARD_SIZE, GUARD_SIZE)))
            out[c] = np.maximum(out[c], floor)
    if region is not None:
        out = out[:, y0 - cy0:y1 - cy0, x0 - cx0:x1 - cx0]
    return out[0] if squeeze else out
