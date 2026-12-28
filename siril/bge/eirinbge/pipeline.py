"""Full EirinBGE pipeline (numpy + a runner for each network).

    out, bg, info = run_bge(img, runA, strength=0.67)

runA(feat (1,6,h,w), cond (1,2)) -> (1,3,h,w)        global background, binned
Coverage steps (stacking edges) are levelled by level_steps, no second network.
"""
from __future__ import annotations

import math
import numpy as np

from .prep import features_np, upsample_np, valid_mask_np, fill_invalid_np

def apply_background(x, bg, v, mode='subtract'):
    lvl = np.array([np.median(bg[c][v]) for c in range(3)], np.float32)
    if mode == 'subtract':
        out = x - bg + lvl[:, None, None]
    else:
        out = x / np.maximum(bg / lvl[:, None, None], 1e-3)
    return np.where(v[None], out, 0).astype(np.float32)


def block_noise(x, v, b):
    """Per-block (b x b) robust noise of the luminance high-pass (NaN where < half valid)."""
    from .prep import _blocks_np, _masked_median_np, HP_NORM
    lum = x.mean(0)
    H, W = lum.shape
    hp = np.zeros_like(lum)
    hp[1:-1, 1:-1] = lum[1:-1, 1:-1] - 0.25 * (lum[:-2, 1:-1] + lum[2:, 1:-1] + lum[1:-1, :-2] + lum[1:-1, 2:])
    vh = np.zeros_like(v)
    vh[1:-1, 1:-1] = v[1:-1, 1:-1] & v[:-2, 1:-1] & v[2:, 1:-1] & v[1:-1, :-2] & v[1:-1, 2:]
    h, w = H // b, W // b
    hb = _blocks_np(np.abs(hp[:h * b, :w * b]), b, h, w)
    vb = _blocks_np(vh[:h * b, :w * b], b, h, w)
    s = _masked_median_np(hb, vb) * (1.4826 / HP_NORM)
    s[vb.mean(-1) < 0.5] = np.nan
    return s


def _label4(mask):
    """Connected components (4-neighbour) of a small 2-D bool grid. Returns (labels, n)."""
    h, w = mask.shape
    lab = np.zeros((h, w), np.int32)
    n = 0
    for i0 in range(h):
        for j0 in range(w):
            if mask[i0, j0] and lab[i0, j0] == 0:
                n += 1
                st = [(i0, j0)]; lab[i0, j0] = n
                while st:
                    i, j = st.pop()
                    for a, b in ((i - 1, j), (i + 1, j), (i, j - 1), (i, j + 1)):
                        if 0 <= a < h and 0 <= b < w and mask[a, b] and lab[a, b] == 0:
                            lab[a, b] = n; st.append((a, b))
    return lab, n


def _dilate(m, it=1):
    m = m.copy()
    for _ in range(it):
        d = m.copy()
        d[1:] |= m[:-1]; d[:-1] |= m[1:]; d[:, 1:] |= m[:, :-1]; d[:, :-1] |= m[:, 1:]
        m = d
    return m


def level_steps(out, v, b=16, t=1.3, q=0.35, min_blocks=4, sig_k=2.0, max_step=3.0, progress=None):
    """Remove leftover coverage steps after gradient removal.
    Low-coverage areas are found from the noise level (noise ~ 1/sqrt(frames)). Areas are grouped into
    plateaus of similar noise (connected components per noise level), and each plateau's per-channel
    offset relative to its better-covered neighbours is subtracted, from the best covered plateaus
    outwards. Offsets below sig_k x the plateau's block noise are left alone (no invented steps).
    Plateaus brighter or darker than their surroundings by more than max_step x the pixel noise are left
    alone too: that is an object (a bright nebula core is noisier from its own shot noise), not a coverage
    step. Coverage steps left after gradient removal measured at most ~1.2 sigma on 12 real stacks; the
    M42 core is ~150 sigma.
    Returns (corrected image, correction (C,H,W))."""
    C, H, W = out.shape
    h, w = H // b, W // b
    if h < 4 or w < 4:
        return out, np.zeros_like(out)
    s = block_noise(out, v, b)
    sp = np.pad(s, 1, mode='edge')
    import warnings
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", RuntimeWarning)
        s3 = np.nanmedian(np.stack([sp[i:i + h, j:j + w] for i in range(3) for j in range(3)], -1), -1)
        core = np.nanmedian(s3[h // 4:3 * h // 4, w // 4:3 * w // 4])
    if not np.isfinite(core) or core <= 0:
        return out, np.zeros_like(out)
    nr = np.where(np.isfinite(s3), s3 / core, np.inf)
    from .prep import _blocks_np, _masked_median_np
    vb = _blocks_np(v[:h * b, :w * b], b, h, w)
    med = np.stack([_masked_median_np(_blocks_np(out[c, :h * b, :w * b], b, h, w), vb) for c in range(C)])
    ok = vb.mean(-1) > 0.5
    with np.errstate(invalid='ignore'):           # NaN blocks (no data) get level 0
        nrf = np.nan_to_num(nr, nan=0.0)
        lvl = np.where(nrf > t, np.floor(np.log(np.maximum(nrf, 1e-6) / t) / np.log(1 + q)).astype(np.int32) + 1, 0)
    lvl[~ok] = -1
    corr = np.zeros((C, h, w), np.float32)
    fixed = (lvl == 0)
    for L in range(1, int(lvl.max()) + 1 if (lvl > 0).any() else 1):
        lab, n = _label4(lvl == L)
        for c_id in range(1, n + 1):
            comp = lab == c_id
            if comp.sum() < min_blocks:
                continue
            # coverage steps come from frame edges: the plateau must reach the image border or be
            # large; small isolated 'noisy' patches are bright stars / halos, never level those
            border = comp[0].any() or comp[-1].any() or comp[:, 0].any() or comp[:, -1].any()
            if not border and comp.sum() < 0.01 * h * w:
                continue
            ring = _dilate(comp, 2) & ~comp & fixed
            if ring.sum() < 3:
                ring = _dilate(comp, 2) & ~comp & ok & (lvl < L) & (lvl >= 0)
            if ring.sum() < 3:
                continue
            cur = med - corr
            off = np.median(cur[:, comp], axis=1) - np.median(cur[:, ring], axis=1)
            if abs(float(off.mean())) > max_step * float(np.nanmedian(s[ring])):
                continue
            sig_c = float(np.nanmedian(s[comp])) * 1.25 / b / np.sqrt(max(1, comp.sum()) / 4)
            if np.max(np.abs(off)) < sig_k * sig_c:
                fixed |= comp
                continue
            corr[:, comp] += off[:, None]
            fixed |= comp
        if progress:
            progress(L / max(1, int(lvl.max())))
    # unresolved / invalid blocks: take neighbours' value so the upsampling does not ring
    known = (lvl >= 0)
    corr = fill_invalid_np(corr, known) if (~known).any() else corr
    cf = upsample_np(corr.astype(np.float32), H, W, b) * v
    return out - cf, cf


def needs_crop(v, frac=0.03, min_valid=0.5):
    """True when the stack clearly needs cropping: any corner patch is mostly without data."""
    H, W = v.shape
    ph, pw = max(8, int(H * frac)), max(8, int(W * frac))
    corners = (v[:ph, :pw], v[:ph, -pw:], v[-ph:, :pw], v[-ph:, -pw:])
    return any(float(c.mean()) < min_valid for c in corners)


def crop_first(x, v, max_noise=None):
    """Crop box (y0, x0, h, w) for crop-then-BGE, or None if the frame has data in all corners.
    Default keeps the largest rectangle that has data everywhere (low-coverage steps inside it are
    the edge model's job); pass max_noise (e.g. 1.5) to also drop noisy low-coverage borders."""
    if not needs_crop(v):
        return None
    return coverage_crop(x, v, max_noise=max_noise if max_noise else 1e9)


def coverage_crop(x, v, sig_pix=None, max_noise=1.5, b=16):
    """Largest axis-aligned rectangle that is fully covered and whose local noise is at most
    `max_noise` x the core noise (i.e. drops the noisy low-coverage borders).
    Returns (y0, x0, h, w) in array coordinates (bottom-up rows)."""
    H, W = v.shape
    h, w = H // b, W // b
    s = block_noise(x, v, b)
    # 3x3 median of the block noise (stable against stars / single blocks)
    sp = np.pad(s, 1, mode='edge')
    st = np.stack([sp[i:i + h, j:j + w] for i in range(3) for j in range(3)], -1)
    import warnings
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", RuntimeWarning)
        s3 = np.nanmedian(np.where(np.isfinite(st), st, np.nan), -1)
    core = np.nanmedian(s3[h // 4:3 * h // 4, w // 4:3 * w // 4])
    full = v[:h * b, :w * b].reshape(h, b, w, b).all(axis=(1, 3))
    ok = full & np.isfinite(s3) & (np.nan_to_num(s3, nan=1e9) < max_noise * core)
    best = (0, 0, 0, 0, 0)
    hist = np.zeros(w, int)
    for r in range(h):
        hist = np.where(ok[r], hist + 1, 0)
        stack = []
        for c in range(w + 1):
            hc = hist[c] if c < w else 0
            start = c
            while stack and stack[-1][1] >= hc:
                s0, sh = stack.pop()
                if sh * (c - s0) > best[0]:
                    best = (sh * (c - s0), r - sh + 1, s0, sh, c - s0)
                start = s0
            stack.append((start, hc))
    _, r0, c0, hh, ww = best
    if hh == 0:
        return (0, 0, H, W)
    y0, x0, hh, ww = r0 * b, c0 * b, hh * b, ww * b
    if y0 + hh >= h * b and v[h * b:, x0:x0 + ww].all(): hh = H - y0
    if x0 + ww >= w * b and v[y0:y0 + hh, w * b:].all(): ww = W - x0
    return (int(y0), int(x0), int(hh), int(ww))


def trim_noisy_edges(x, v, box=None, t=2.0, cap=0.10, b=16):
    """Trim noisy low-coverage strips at the edges of box (y0, x0, h, w; None = whole frame).
    Per side, block rows/columns are peeled off while they are noisier than t x the data just inside them
    (t=2 ~ a quarter of the subframes or fewer), at most `cap` of the size per side. Tuned on 12 real stacks:
    keeps 83-99% of the data area and only removes visibly noisy strips (bench/trim_eval.py).
    Returns the new box, or the input box when nothing is trimmed."""
    C, H, W = x.shape
    y0, x0, h, w = box if box is not None else (0, 0, H, W)
    xs = np.where(np.isfinite(x[:, y0:y0 + h, x0:x0 + w]), x[:, y0:y0 + h, x0:x0 + w], 0).astype(np.float32)
    s = block_noise(xs, v[y0:y0 + h, x0:x0 + w], b)
    if min(s.shape) < 8:
        return box
    trim = {}
    import warnings
    with warnings.catch_warnings():
        warnings.simplefilter("ignore", RuntimeWarning)
        for side, a in (('bottom', s), ('top', s[::-1]), ('left', s.T), ('right', s.T[::-1])):
            p = np.nanmedian(a, axis=1)                   # noise per strip, outermost first
            kmax = max(1, int(cap * a.shape[0]))
            ref = np.nanmedian(p[kmax:2 * kmax + 1])
            bad = np.where(np.nan_to_num(p[:kmax], nan=0.0) > t * ref)[0] if np.isfinite(ref) else np.array([], int)
            trim[side] = int(bad.max() + 1) if bad.size else 0
    if not any(trim.values()):
        return box
    return (int(y0 + trim['bottom'] * b), int(x0 + trim['left'] * b),
            int(h - (trim['bottom'] + trim['top']) * b), int(w - (trim['left'] + trim['right']) * b))


def strength_params(strength):
    """One 'Strength' control (0..1) -> (preserve, pass weights). Anchors sit on whole slider steps (33, 67):
    0 .. 0.33   : one pass, preserve 1.0 -> 0.5 (gentlest: keeps the most faint extended signal)
    0.33 .. 0.67: a second pass fades in (removes leftover colour casts)
    0.67 .. 1   : a third pass fades in (strong light pollution; starts to dim faint nebulae)"""
    s = min(max(float(strength), 0.0), 1.0)
    if s <= 0.33:
        return 1.0 - 0.5 * s / 0.33, [1.0]
    if s <= 0.67:
        return 0.5, [1.0, (s - 0.33) / 0.34]
    return 0.5, [1.0, 1.0, (s - 0.67) / 0.33]


def _polyfit2d(z, m, deg):
    """Weighted least-squares 2-D polynomial (total degree deg) of z (h,w) over mask m; returns the fit (h,w)."""
    h, w = z.shape
    yy, xx = np.meshgrid(np.linspace(-1, 1, h), np.linspace(-1, 1, w), indexing='ij')
    terms = [xx ** i * yy ** j for i in range(deg + 1) for j in range(deg + 1 - i)]
    A = np.stack([t[m] for t in terms], 1)
    coef, *_ = np.linalg.lstsq(A, z[m], rcond=None)
    return sum(c * t for c, t in zip(coef, terms))


def _gauss1d(a, sigma, axis):
    """scipy.ndimage.gaussian_filter1d(a, sigma, axis, mode='nearest', truncate=4) in numpy (no scipy needed)."""
    r = int(4.0 * sigma + 0.5)
    if r < 1:
        return a.astype(np.float64)
    t = np.arange(-r, r + 1, dtype=np.float64)
    k = np.exp(-0.5 * (t / sigma) ** 2); k /= k.sum()
    a = np.moveaxis(np.asarray(a, np.float64), axis, -1)
    n = a.shape[-1]
    idx = np.clip(np.arange(-r, n + r), 0, n - 1)              # 'nearest' = repeat the edge value
    ap = a[..., idx]
    if r < 64:
        out = sum(k[j] * ap[..., j:j + n] for j in range(2 * r + 1))
    else:                                                       # long kernels: FFT convolution
        L = 1 << int(np.ceil(np.log2(ap.shape[-1] + 2 * r + 1)))
        out = np.fft.irfft(np.fft.rfft(ap, L) * np.fft.rfft(k, L), L)[..., 2 * r:2 * r + n]
    return np.moveaxis(out, -1, axis)


def _gauss2d(a, sigma):
    return _gauss1d(_gauss1d(a, sigma, 0), sigma, 1)


def smooth_interior(bgb, valid_b, sigma_frac, edge_frac, deg=0, along=0.0):
    """Large-nebula mode: make the (binned) background stiff in the frame interior and keep it flexible near
    the borders, where real edge gradients live. Interior = Gaussian of width sigma_frac x the larger side,
    computed only from pixels at least edge_frac x the smaller side from a border (normalised convolution, so
    the border bands don't leak inwards). Blend: flexible within edge_frac of a border, smooth beyond
    2 x edge_frac, linear in between.
    deg > 0: a 2-D polynomial of that degree is fitted (on the same interior pixels) and only the residual is
    Gaussian-smoothed, so the smoothing doesn't flatten the background's overall curvature (which otherwise
    over- or under-subtracts where the smooth interior meets the flexible border zone).
    along > 0: no blend. The border zone gets the stiff background plus BANDS: per side, what the network found
    beyond the stiff background (D = flexible - stiff), smoothed ALONG that border with a Gaussian of along x the
    border length (so it can't follow a nebula's shape), faded to zero at 2 x edge_frac from the border."""
    C, h, w = bgb.shape
    yy = np.minimum(np.arange(h), np.arange(h)[::-1])[:, None]
    xx = np.minimum(np.arange(w), np.arange(w)[::-1])[None, :]
    e = np.minimum(yy, xx) / float(min(h, w))
    m = (valid_b & (e >= edge_frac)).astype(np.float32)
    if m.sum() < 16:
        return bgb
    sg = sigma_frac * max(h, w)
    den = _gauss2d(m, sg)
    mb = m > 0
    sm = np.empty_like(bgb)
    for c in range(C):
        tr = _polyfit2d(bgb[c], mb, int(deg)) if deg else 0.0
        sm[c] = tr + _gauss2d((bgb[c] - tr) * m, sg) / np.maximum(den, 1e-6)
    if along > 0 and edge_frac > 0:
        D = bgb - sm
        num = np.zeros_like(bgb); wsum = np.zeros((h, w), np.float32)
        mn = float(min(h, w))
        for side in range(4):
            dist = (np.arange(h)[:, None] + 0 * xx, (h - 1 - np.arange(h))[:, None] + 0 * xx,
                    np.arange(w)[None, :] + 0 * yy, (w - 1 - np.arange(w))[None, :] + 0 * yy)[side] / mn
            t = np.clip(2.0 - dist / edge_frac, 0.0, 1.0).astype(np.float32)
            ax = 1 if side < 2 else 0                       # top/bottom bands run along x
            sg_a = along * (w if side < 2 else h)
            Es = np.stack([_gauss1d(D[c], sg_a, ax) for c in range(C)])
            num += t[None] * Es; wsum += t
        return (sm + num / np.maximum(wsum, 1.0)[None]).astype(np.float32)
    wf = np.clip(2.0 - e / max(edge_frac, 1e-6), 0.0, 1.0) if edge_frac > 0 else np.zeros_like(e)
    return (wf[None] * bgb + (1 - wf[None]) * sm).astype(np.float32)


def pass_backgrounds(x, v, runA, preserve, n, edges=True, done=None, progress=None, meta=None, smooth=None):
    """Background parts of n successive passes. parts[0] = first-pass background; parts[i] = what pass i+1 finds
    on the full result of the passes before it (median removed). `done`: parts already computed for the same
    x / preserve / edges, extended and returned (fractional pass weights then cost nothing to change).
    meta: filled with k, sig_pix, S of the first pass."""
    parts = list(done) if done else []
    C, H, W = x.shape
    todo = max(1, n - len(parts))
    for j, i in enumerate(range(len(parts), n)):
        prog = (lambda f, j=j: progress((j + f) / todo)) if progress else None
        xi = x if i == 0 else apply_background(x, sum(parts), v, 'subtract')
        d = features_np(xi, p=preserve)
        pred = runA(d['feat'][None], d['cond'][None])[0]
        if prog: prog(0.15)
        bgb = fill_invalid_np(d['m'][:, None, None] + d['S'] * pred, d['valid_b'])
        if smooth:
            bgb = smooth_interior(bgb, d['valid_b'], *smooth)
        bgi = upsample_np(bgb.astype(np.float32), H, W, d['k'])
        if i == 0 and meta is not None:
            meta.update(k=d['k'], sig_pix=d['sig_pix'], S=d['S'])
        if prog: prog(0.9)
        if edges:
            # leftover coverage steps: level low-coverage plateaus to their better-covered neighbours
            _, cf = level_steps(apply_background(xi, bgi, v, 'subtract'), v)
            bgi = bgi + cf
        if i > 0:
            bgi = bgi - np.array([np.median(bgi[c][v]) for c in range(3)], np.float32)[:, None, None]
        parts.append(bgi.astype(np.float32))
        if prog: prog(1.0)
    return parts


def combine_passes(parts, weights):
    bg = parts[0].copy()
    for p_, w in zip(parts[1:], weights[1:]):
        if w > 0:
            bg += np.float32(w) * p_
    return bg


def n_passes(weights):
    """Passes that must be computed (trailing zero weights skipped)."""
    n = len(weights)
    while n > 1 and weights[n - 1] <= 0:
        n -= 1
    return n


def run_bge(img, runA, preserve=0.5, mode='subtract', edges=True, progress=None, crop='auto', passes=1,
            strength=None, trim=False, smooth=None):
    """img (C,H,W) linear float32 (C=1 or 3). Returns (out, background (3,h,w), info dict).
    crop: 'auto' = crop first when the corners have no data, True = always crop, False = never.
    trim: also trim noisy low-coverage strips at the edges (trim_noisy_edges).
    When cropped, out/background cover only info['crop'] = (y0, x0, h, w) (array coords).
    strength (0..1): the plugin's single control, see strength_params; overrides preserve/passes.
    passes: run the extraction again on its own result (like re-applying GraXpert); all passes are combined
    into one background.
    smooth=(sigma_frac, edge_frac): large-nebula mode, see smooth_interior (None = off)."""
    mono = img.shape[0] == 1
    x = np.repeat(img, 3, 0) if mono else np.asarray(img, np.float32)
    box = None
    if crop or trim:
        v0 = valid_mask_np(x)
        if crop:
            box = coverage_crop(x, v0, max_noise=1e9) if crop is True else crop_first(x, v0)
        if trim:
            box = trim_noisy_edges(x, v0, box)
        if box is not None:
            y0, x0, hh, ww = box
            x = np.ascontiguousarray(x[:, y0:y0 + hh, x0:x0 + ww])
    v = valid_mask_np(x)
    x = np.where(np.isfinite(x), x, 0).astype(np.float32)
    if strength is not None:
        preserve, weights = strength_params(strength)
    else:
        weights = [1.0] * max(1, int(passes))
    meta = {}
    parts = pass_backgrounds(x, v, runA, preserve, n_passes(weights), edges, progress=progress, meta=meta,
                             smooth=smooth)
    bg = combine_passes(parts, weights)
    out = apply_background(x, bg, v, mode)
    if mono:
        out = out.mean(0, keepdims=True)
    if progress: progress(1.0)
    return out, bg, dict(k=meta['k'], sig_pix=meta['sig_pix'], S=meta['S'], valid=v, crop=box)
