"""Star detection and PSF measurement (numpy/scipy only).

Used by the benchmark harness and by the plugin for automatic star-size estimation.
Images are float32, (C,H,W) or (H,W), values ~[0,1].
"""
from __future__ import annotations

import numpy as np
from scipy import ndimage as ndi
from scipy.optimize import least_squares


def luminance(img: np.ndarray) -> np.ndarray:
    if img.ndim == 3:
        return img.mean(axis=0)
    return img


def background_map(lum: np.ndarray, box: int = 64) -> tuple[np.ndarray, float]:
    """Smooth background (median on a coarse grid) and robust noise sigma."""
    H, W = lum.shape
    f = max(1, box // 8)
    small = lum[: H // f * f, : W // f * f].reshape(H // f, f, W // f, f)
    small = np.median(small, axis=(1, 3))
    small = ndi.median_filter(small, size=max(3, box // f))
    bg = ndi.zoom(small, (H / small.shape[0], W / small.shape[1]), order=1)
    bg = bg[:H, :W]
    if bg.shape != lum.shape:
        bg = np.pad(bg, ((0, H - bg.shape[0]), (0, W - bg.shape[1])), mode='edge')
    resid = lum - bg
    # noise from pixel-to-pixel differences (insensitive to stars/structure)
    d = (resid[1:, 1:] - resid[:-1, :-1]).ravel()
    sigma = 1.4826 * np.median(np.abs(d - np.median(d))) / np.sqrt(2)
    return bg.astype(np.float32), float(sigma)


def detect_stars(lum: np.ndarray, bg: np.ndarray, sigma: float, k: float = 8.0,
                 sat: float = 0.95, isolation: int = 7, edge: int = 12,
                 max_stars: int = 2000) -> np.ndarray:
    """Return (N,2) array of (y,x) peak positions of isolated, unsaturated stars."""
    sm = ndi.gaussian_filter(lum - bg, 1.0)
    mx = ndi.maximum_filter(sm, size=2 * isolation + 1)
    peaks = (sm == mx) & (sm > k * sigma / 2.0)
    ys, xs = np.nonzero(peaks)
    H, W = lum.shape
    ok = (ys > edge) & (xs > edge) & (ys < H - edge) & (xs < W - edge)
    ys, xs = ys[ok], xs[ok]
    raw_peak = lum[ys, xs]
    ok = raw_peak < sat
    ys, xs = ys[ok], xs[ok]
    order = np.argsort(-sm[ys, xs])[:max_stars]
    return np.stack([ys[order], xs[order]], axis=1)


def _moffat(p, yy, xx):
    A, y0, x0, alpha, beta, B = p
    r2 = (yy - y0) ** 2 + (xx - x0) ** 2
    return B + A * (1.0 + r2 / alpha ** 2) ** (-beta)


def fit_moffat(cut: np.ndarray):
    """Fit a circular Moffat to a cutout. Returns dict or None."""
    n = cut.shape[0]
    c = n // 2
    yy, xx = np.mgrid[0:n, 0:n].astype(np.float32)
    B0 = float(np.median(np.concatenate([cut[0], cut[-1], cut[:, 0], cut[:, -1]])))
    A0 = float(cut[c, c] - B0)
    if A0 <= 0:
        return None
    p0 = [A0, c, c, 2.0, 2.5, B0]
    lo = [0, c - 3, c - 3, 0.3, 1.0, -np.inf]
    hi = [np.inf, c + 3, c + 3, 20.0, 15.0, np.inf]
    try:
        r = least_squares(lambda p: (_moffat(p, yy, xx) - cut).ravel(), p0,
                          bounds=(lo, hi), max_nfev=200)
    except Exception:
        return None
    A, y0, x0, alpha, beta, B = r.x
    fwhm = 2 * alpha * np.sqrt(2 ** (1 / beta) - 1)
    resid = np.sqrt(np.mean(r.fun ** 2)) / max(A, 1e-12)
    return dict(A=A, y=y0, x=x0, alpha=alpha, beta=beta, B=B, fwhm=fwhm, rel_resid=resid)


def measure_stars(img: np.ndarray, k: float = 8.0, max_stars: int = 400, cut: int = 10,
                  positions: np.ndarray | None = None):
    """Detect (or use given positions) and fit stars on the luminance.

    Returns dict with per-star arrays (y, x, fwhm, beta, A, hfr, flux) plus 'sigma'.
    """
    lum = luminance(img).astype(np.float32)
    bg, sigma = background_map(lum)
    if positions is None:
        positions = detect_stars(lum, bg, sigma, k=k, max_stars=max_stars)
    res = {k_: [] for k_ in ('y', 'x', 'fwhm', 'beta', 'A', 'hfr', 'flux', 'resid')}
    H, W = lum.shape
    for (y, x) in positions:
        y, x = int(y), int(x)
        if y - cut < 0 or x - cut < 0 or y + cut + 1 > H or x + cut + 1 > W:
            continue
        c = lum[y - cut:y + cut + 1, x - cut:x + cut + 1] - bg[y, x]
        f = fit_moffat(c)
        if f is None or not np.isfinite(f['fwhm']):
            continue
        hfr, flux = half_flux_radius(c, cut)
        res['y'].append(y - cut + f['y']); res['x'].append(x - cut + f['x'])
        res['fwhm'].append(f['fwhm']); res['beta'].append(f['beta']); res['A'].append(f['A'])
        res['hfr'].append(hfr); res['flux'].append(flux); res['resid'].append(f['rel_resid'])
    out = {k_: np.asarray(v, dtype=np.float64) for k_, v in res.items()}
    out['sigma'] = sigma
    return out


def half_flux_radius(c: np.ndarray, cut: int):
    n = c.shape[0]
    yy, xx = np.mgrid[0:n, 0:n]
    r = np.hypot(yy - cut, xx - cut).ravel()
    v = np.clip(c.ravel(), 0, None)
    m = r <= cut
    r, v = r[m], v[m]
    o = np.argsort(r)
    cs = np.cumsum(v[o])
    tot = cs[-1]
    if tot <= 0:
        return np.nan, 0.0
    i = np.searchsorted(cs, tot / 2)
    return float(r[o][min(i, len(o) - 1)]), float(tot)


def estimate_fwhm(img: np.ndarray, max_stars: int = 300) -> float:
    """Robust median FWHM (pixels) of well-fitted isolated stars."""
    m = measure_stars(img, max_stars=max_stars)
    good = (m['resid'] < 0.15) & (m['fwhm'] > 0.8) & (m['fwhm'] < 15)
    if good.sum() < 5:
        return float('nan')
    return float(np.median(m['fwhm'][good]))
