"""FITS I/O + display helpers (dev only)."""
import numpy as np
from astropy.io import fits


def load(path):
    """-> (C,H,W) float32, nominal [0,1], rows bottom-up like Siril/FITS."""
    with fits.open(path, memmap=False) as h:
        d = h[0].data
        hdr = h[0].header
    x = d.astype(np.float32)
    if d.dtype.kind in 'ui' or (d.dtype.kind == 'i'):
        x /= 65535.0
    elif x.max() > 2:
        x /= 65535.0
    if x.ndim == 2:
        x = x[None]
    return x, hdr


def save(path, x, hdr=None):
    fits.PrimaryHDU(np.asarray(x, np.float32), header=hdr).writeto(path, overwrite=True)


def mtf(m, x):
    return np.where(x <= 0, 0, np.where(x >= 1, 1, (m - 1) * x / ((2 * m - 1) * x - m)))


def autostretch(x, linked=True, target=0.25, shadows=-2.8, ref=None):
    """Siril-like STF autostretch. ref: image to take stats from (to compare before/after identically)."""
    r = x if ref is None else ref
    out = np.empty_like(x)
    if linked:
        med = np.median(r); mad = np.median(np.abs(r - med)) * 1.4826
        params = [(med, mad)] * x.shape[0]
    else:
        params = []
        for c in range(x.shape[0]):
            med = np.median(r[c]); mad = np.median(np.abs(r[c] - med)) * 1.4826
            params.append((med, mad))
    for c in range(x.shape[0]):
        med, mad = params[c]
        c0 = max(0.0, med + shadows * mad)
        y = np.clip((x[c] - c0) / (1 - c0), 0, 1)
        mm = (med - c0) / (1 - c0)
        m = mtf(target, mm) if mm > 0 else 0.5
        out[c] = mtf(m, y)
    return out


def to_png(path, x, maxdim=1200, stretch=True, ref=None, linked=False):
    from PIL import Image
    y = autostretch(x, linked=linked, ref=ref) if stretch else np.clip(x, 0, 1)
    y = np.flip(y, axis=1)  # FITS bottom-up -> display
    if y.shape[0] == 1:
        y = np.repeat(y, 3, 0)
    img = Image.fromarray((np.transpose(y, (1, 2, 0)) * 255 + 0.5).astype(np.uint8))
    s = maxdim / max(img.size)
    if s < 1:
        img = img.resize((int(img.size[0] * s), int(img.size[1] * s)), Image.LANCZOS)
    img.save(path)
