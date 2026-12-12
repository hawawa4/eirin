"""Objective before/after metrics for star sharpening on real images (no ground truth).

All metrics use stars detected on the ORIGINAL image, so methods are compared on the same stars.
"""
import os, sys
import numpy as np
from scipy import ndimage as ndi

sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..'))
from eirinsharpstar.starmeasure import luminance, background_map, detect_stars, fit_moffat  # noqa


def _radial_profile(c, cy, cx, rmax):
    yy, xx = np.indices(c.shape)
    r = np.hypot(yy - cy, xx - cx)
    rb = np.floor(r * 2).astype(int)  # half-pixel bins
    m = rb < 2 * rmax
    s = np.bincount(rb[m], c[m], minlength=2 * rmax)
    n = np.bincount(rb[m], minlength=2 * rmax)
    return s / np.maximum(n, 1), (np.arange(2 * rmax) + 0.5) / 2


class Reference:
    """Precomputed star list / masks for an original image."""

    def __init__(self, orig, max_stars=300):
        self.orig = orig
        self.lum = luminance(orig)
        self.bg, self.sigma = background_map(self.lum)
        self.pos = detect_stars(self.lum, self.bg, self.sigma, k=12, max_stars=max_stars, isolation=8, edge=24)
        fits = [self._fit(self.lum, y, x) for y, x in self.pos]
        ok = np.array([f is not None and f['rel_resid'] < 0.15 and 0.8 < f['fwhm'] < 15 for f in fits])
        self.pos = self.pos[ok]
        self.fit0 = [f for f, o in zip(fits, ok) if o]
        self.fwhm0 = np.array([f['fwhm'] for f in self.fit0])
        self.fwhm_med = float(np.median(self.fwhm0)) if len(self.fwhm0) else 3.0
        self.rap = int(np.ceil(max(3.0 * self.fwhm_med, 6)))
        # star mask: anything significantly above background, grown
        sm = ndi.gaussian_filter(self.lum - self.bg, 1.0)
        mask = sm > 3 * self.sigma
        self.starmask = ndi.binary_dilation(mask, iterations=int(np.ceil(2 * self.fwhm_med)) + 2)
        # peaks at low threshold for hallucination checks
        sm2 = ndi.gaussian_filter(self.lum - self.bg, 1.0)
        mx = ndi.maximum_filter(sm2, size=5)
        pk = (sm2 == mx) & (sm2 > 2.0 * self.sigma / 2)
        self.low_peaks = np.argwhere(pk)

    @staticmethod
    def _fit(lum, y, x, cut=10):
        y, x = int(y), int(x)
        c = lum[y - cut:y + cut + 1, x - cut:x + cut + 1]
        if c.shape != (2 * cut + 1, 2 * cut + 1):
            return None
        return fit_moffat(c - np.median(c))


def _ap_flux(img2d, y, x, rap):
    y, x = int(round(y)), int(round(x))
    R = rap + 7
    c = img2d[y - R:y + R + 1, x - R:x + R + 1]
    if c.shape != (2 * R + 1, 2 * R + 1):
        return np.nan, np.nan, None
    yy, xx = np.indices(c.shape)
    r = np.hypot(yy - R, xx - R)
    ann = (r > rap + 2) & (r <= rap + 6)
    bgv = np.median(c[ann])
    f = (c[r <= rap] - bgv).sum()
    return f, bgv, c - bgv


def evaluate(ref: Reference, out: np.ndarray, linear: bool):
    lum1 = luminance(out)
    res = {}
    # --- FWHM / HFR on the same stars
    f1 = [ref._fit(lum1, y, x) for y, x in ref.pos]
    ok = np.array([f is not None and np.isfinite(f['fwhm']) and f['fwhm'] < 15 for f in f1])
    fw1 = np.array([f['fwhm'] if o else np.nan for f, o in zip(f1, ok)])
    ratio = fw1 / ref.fwhm0
    res['fwhm_before'] = float(np.median(ref.fwhm0))
    res['fwhm_after'] = float(np.nanmedian(fw1))
    res['fwhm_ratio'] = float(np.nanmedian(ratio))
    amp = np.array([f['A'] for f in ref.fit0])
    t1, t2 = np.percentile(amp, [33, 67]) if len(amp) > 3 else (0, 0)
    res['fwhm_r_faint'] = float(np.nanmedian(ratio[amp <= t1])) if len(amp) > 3 else float('nan')
    res['fwhm_r_bright'] = float(np.nanmedian(ratio[amp >= t2])) if len(amp) > 3 else float('nan')
    # --- photometry, rings, colour
    fl_ratio, rings0, rings1, col = [], [], [], []
    C = out.shape[0] if out.ndim == 3 else 1
    for (y, x) in ref.pos:
        fa, _, c0 = _ap_flux(ref.lum, y, x, ref.rap)
        fb, _, c1 = _ap_flux(lum1, y, x, ref.rap)
        if c0 is None or fa <= 0:
            continue
        fl_ratio.append(fb / fa)
        R = c0.shape[0] // 2
        p0, r = _radial_profile(c0, R, R, ref.rap)
        p1, _ = _radial_profile(c1, R, R, ref.rap)
        sel = (r > 1.0) & (r < ref.rap)
        rings0.append(p0[sel].min() / ref.sigma)
        rings1.append(p1[sel].min() / ref.sigma)
        if C == 3:
            ch0 = [_ap_flux(ref.orig[k], y, x, ref.rap)[0] for k in range(3)]
            ch1 = [_ap_flux(out[k], y, x, ref.rap)[0] for k in range(3)]
            if min(ch0) > 0 and min(ch1) > 0:
                col.append(abs(np.log(ch1[0] / ch1[1]) - np.log(ch0[0] / ch0[1])) +
                           abs(np.log(ch1[2] / ch1[1]) - np.log(ch0[2] / ch0[1])))
    fl_ratio = np.array(fl_ratio); rings1 = np.array(rings1); rings0 = np.array(rings0)
    res['flux_ratio'] = float(np.median(fl_ratio)) if linear else float('nan')
    res['flux_iqr'] = float(np.subtract(*np.percentile(fl_ratio, [75, 25]))) if linear else float('nan')
    res['ring_med'] = float(np.median(rings1 - rings0))              # more negative = darker rings introduced
    res['ring_bad_frac'] = float(np.mean(rings1 < np.minimum(rings0, 0) - 3))   # stars with a new >3 sigma dark ring
    res['color_shift'] = float(np.median(col)) if col else float('nan')
    # --- background noise and non-star changes
    bgmask = ~ref.starmask
    def dsig(a):
        d = (a[1:, 1:] - a[:-1, :-1])[bgmask[1:, 1:] & bgmask[:-1, :-1]]
        return 1.4826 * np.median(np.abs(d - np.median(d))) / np.sqrt(2)
    res['noise_ratio'] = float(dsig(lum1) / dsig(ref.lum))
    diff = (lum1 - ref.lum)[bgmask]
    res['bg_change'] = float(np.sqrt(np.mean(diff ** 2)) / ref.sigma)
    # --- hallucinated sources: strong peaks in output where the original had no peak at all
    bg1, s1 = background_map(lum1)
    sm1 = ndi.gaussian_filter(lum1 - bg1, 1.0)
    mx = ndi.maximum_filter(sm1, size=5)
    # a hallucination = strong compact source in the output where the original shows no signal
    # (original smoothed excess < 2 sigma within 2 px) — splitting real blends does not count.
    if not hasattr(ref, 'sm0max'):
        sm0 = ndi.gaussian_filter(ref.lum - ref.bg, 1.0)
        ref.sm0max = ndi.maximum_filter(sm0, size=5)
    pk = (sm1 == mx) & (sm1 > 6 * ref.sigma / 2) & (ref.sm0max < 2 * ref.sigma / 2)
    new = int(pk.sum())
    res['new_sources_per_mpx'] = new / (lum1.size / 1e6)
    res['n_stars'] = int(len(ref.pos))
    return res
