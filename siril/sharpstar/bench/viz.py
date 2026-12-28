"""Visualization helpers: autostretch + side-by-side zoomed crops."""
import numpy as np
from PIL import Image, ImageDraw

def mtf(m, x):
    return (m - 1) * x / ((2 * m - 1) * x - m)

def autostretch_params(d, target=0.25, clip=-2.8):
    """Per-channel (shadow, midtone) from a reference image (linked would be (1,))."""
    ps = []
    for c in d:
        med = np.median(c); mad = np.median(np.abs(c - med)) * 1.4826
        sh = max(med + clip * mad, 0.0)
        m = mtf(target, (med - sh) / (1 - sh))
        ps.append((sh, m))
    return ps

def apply_stretch(d, ps):
    out = []
    for c, (sh, m) in zip(d, ps):
        x = np.clip((c - sh) / (1 - sh), 0, 1)
        out.append(mtf(m, x))
    return np.stack(out)

def to_u8(d):
    if d.ndim == 2: d = d[None]
    if d.shape[0] == 1: d = np.repeat(d, 3, 0)
    return (np.clip(d.transpose(1, 2, 0), 0, 1) * 255 + 0.5).astype(np.uint8)

def panel(imgs, labels, crop=None, zoom=3, stretch_ref=None):
    """imgs: list of (C,H,W). If stretch_ref given, all are stretched with its params."""
    tiles = []
    ps = autostretch_params(stretch_ref) if stretch_ref is not None else None
    for im in imgs:
        if crop is not None:
            y, x, s = crop
            im = im[:, y:y + s, x:x + s]
        if ps is not None:
            im = apply_stretch(im, ps)
        u = Image.fromarray(to_u8(im))
        u = u.resize((u.width * zoom, u.height * zoom), Image.NEAREST)
        tiles.append(u)
    W = sum(t.width for t in tiles) + 4 * (len(tiles) - 1)
    H = tiles[0].height + 18
    canvas = Image.new('RGB', (W, H), (40, 40, 40))
    x = 0
    dr = ImageDraw.Draw(canvas)
    for t, l in zip(tiles, labels):
        canvas.paste(t, (x, 18)); dr.text((x + 4, 2), l, fill=(255, 255, 0)); x += t.width + 4
    return canvas
