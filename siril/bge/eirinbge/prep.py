"""Shared preprocessing: full-resolution linear image -> binned network features, and the
binned background -> full-resolution upsampling.  numpy (inference) and torch (training)
implementations are kept bit-compatible in spirit; tests/test_prep.py checks they agree.

Conventions: images are (C,H,W) float32, C in {1,3}; mono is replicated to 3 channels.
A pixel is valid when it is finite and not exactly 0 in every channel (Siril writes 0 where
no frame covers the stack).
"""
from __future__ import annotations

import math
import numpy as np

TARGET_LONG = 512          # long side of the binned grid seen by the global network
MIN_FRAC = 0.5             # a block is valid when at least this fraction of its pixels is
HP_NORM = 1.118033988749895  # std of (x - mean of 4 neighbours) for unit white noise
N_FEAT = 6
N_COND = 2


def bin_factor(H, W, target=TARGET_LONG):
    return max(1, int(math.ceil(max(H, W) / target)))


# ----------------------------------------------------------------------------- numpy
def _blocks_np(a, k, h, w):
    """(...,H,W) -> (...,h,w,k*k) (a already padded to h*k, w*k)."""
    lead = a.shape[:-2]
    a = a.reshape(*lead, h, k, w, k)
    a = np.moveaxis(a, -3, -2)  # (...,h,w,k,k)
    return a.reshape(*lead, h, w, k * k)


def _masked_median_np(xb, vb):
    """xb (...,n) values, vb (...,n) bool. Median over valid entries (inf where none)."""
    xs = np.where(vb, xb, np.inf)
    xs = np.sort(xs, axis=-1)
    n = vb.sum(-1)
    lo = np.clip((n - 1) // 2, 0, xs.shape[-1] - 1)
    hi = np.clip(n // 2, 0, xs.shape[-1] - 1)
    a = np.take_along_axis(xs, lo[..., None], -1)[..., 0]
    b = np.take_along_axis(xs, hi[..., None], -1)[..., 0]
    out = 0.5 * (a + b)
    return np.where(n > 0, out, 0.0).astype(np.float32)


def valid_mask_np(x):
    fin = np.all(np.isfinite(x), axis=0)
    nz = np.any(x != 0, axis=0)
    return fin & nz


def features_np(x, k=None, p=0.5):
    """x: (C,H,W) float32 linear image.  Returns dict with
    feat (N_FEAT,h,w), cond (N_COND,), and the normalisation (m (3,), S, k, sig_pix, valid_b (h,w))."""
    x = np.asarray(x, np.float32)
    if x.shape[0] == 1:
        x = np.repeat(x, 3, 0)
    C, H, W = x.shape
    if k is None:
        k = bin_factor(H, W)
    v = valid_mask_np(x)
    x = np.where(np.isfinite(x), x, 0).astype(np.float32)
    h, w = -(-H // k), -(-W // k)
    ph, pw = h * k - H, w * k - W
    xp = np.pad(x, ((0, 0), (0, ph), (0, pw)), mode='edge')
    vp = np.pad(v, ((0, ph), (0, pw)), constant_values=False)
    # high-pass of luminance for the noise estimate
    lum = xp.mean(0)
    hp = np.zeros_like(lum)
    hp[1:-1, 1:-1] = lum[1:-1, 1:-1] - 0.25 * (lum[:-2, 1:-1] + lum[2:, 1:-1] + lum[1:-1, :-2] + lum[1:-1, 2:])
    vh = np.zeros_like(vp)
    vh[1:-1, 1:-1] = vp[1:-1, 1:-1] & vp[:-2, 1:-1] & vp[2:, 1:-1] & vp[1:-1, :-2] & vp[1:-1, 2:]
    xb = _blocks_np(xp, k, h, w)
    vb = _blocks_np(vp, k, h, w)
    med = _masked_median_np(xb, vb[None])                     # (3,h,w)
    n = vb.sum(-1)
    frac = n / float(k * k)
    mean = np.where(n > 0, (xb * vb[None]).sum(-1) / np.maximum(n, 1), 0).astype(np.float32)
    hb = _blocks_np(np.abs(hp), k, h, w)
    vhb = _blocks_np(vh, k, h, w)
    sblk = _masked_median_np(hb, vhb) * (1.4826 / HP_NORM)     # (h,w) per-pixel noise (luminance)
    return _finish(med, mean, sblk, frac, k, p, np)


def _finish(med, mean, sblk, frac, k, p, xp):
    """Common normalisation (works for numpy arrays; the torch path calls the torch twin)."""
    valid_b = frac >= MIN_FRAC
    nv = valid_b.sum()
    if nv < 4:
        raise ValueError('image has (almost) no valid pixels')
    medv = med[:, valid_b]
    m = np.median(medv, axis=1).astype(np.float32)             # (3,)
    lum = medv.mean(0)
    sv = sblk[valid_b]
    sig_pix = float(np.median(sv[sv > 0])) if (sv > 0).any() else 1e-6
    sig_bin = 1.25 * sig_pix / k
    p5, p95 = np.percentile(lum, [5, 95])
    S = float(max(0.5 * (p95 - p5), 3 * sig_bin, 1e-7))
    f = np.zeros((N_FEAT,) + med.shape[1:], np.float32)
    f[0:3] = np.arcsinh(2 * (med - m[:, None, None]) / S) / 2
    f[3] = np.clip(np.log(np.maximum(sblk, 1e-12) / sig_pix), -3, 5)
    f[4] = frac
    f[5] = np.arcsinh(2 * (mean.mean(0) - med.mean(0)) / S) / 2
    f[:4, ~valid_b] = 0
    f[5, ~valid_b] = 0
    cond = np.array([math.log10(sig_bin / S), p], np.float32)
    return dict(feat=f, cond=cond, m=m, S=S, k=k, sig_pix=sig_pix, valid_b=valid_b)


def cubic_matrix(n_out, n_in, k):
    """(n_out, n_in) matrix that upsamples block centres (block size k) to pixels with a Keys
    cubic (a=-0.5), clamped at the edges. Pixel i sits at block coordinate (i + 0.5)/k - 0.5."""
    t = (np.arange(n_out) + 0.5) / k - 0.5
    i0 = np.floor(t).astype(int)
    fr = t - i0
    A = np.zeros((n_out, n_in), np.float32)
    a = -0.5

    def ker(s):
        s = np.abs(s)
        return np.where(s <= 1, (a + 2) * s ** 3 - (a + 3) * s ** 2 + 1,
                        np.where(s < 2, a * s ** 3 - 5 * a * s ** 2 + 8 * a * s - 4 * a, 0))
    for o in (-1, 0, 1, 2):
        idx = np.clip(i0 + o, 0, n_in - 1)
        np.add.at(A, (np.arange(n_out), idx), ker(fr - o))
    return A


def upsample_np(b, H, W, k):
    """b (C,h,w) -> (C,H,W)."""
    Ah = cubic_matrix(H, b.shape[1], k)
    Aw = cubic_matrix(W, b.shape[2], k)
    return np.stack([Ah @ b[c] @ Aw.T for c in range(b.shape[0])]).astype(np.float32)


# ----------------------------------------------------------------------------- torch (training)
def features_torch(x, k, p, return_sig=False):
    """x: (B,3,H,W) torch tensor (H,W multiples of k, invalid pixels exactly 0).
    p: (B,) slider values. Returns feat (B,N_FEAT,h,w), cond (B,N_COND), m (B,3), S (B,), valid_b (B,h,w),
    plus the block means of anything else needed by the caller via block_mean_torch."""
    import torch
    B, C, H, W = x.shape
    h, w = H // k, W // k
    v = (x != 0).any(1)                                   # (B,H,W)
    lum = x.mean(1)
    hp = torch.zeros_like(lum)
    hp[:, 1:-1, 1:-1] = lum[:, 1:-1, 1:-1] - 0.25 * (lum[:, :-2, 1:-1] + lum[:, 2:, 1:-1] + lum[:, 1:-1, :-2] + lum[:, 1:-1, 2:])
    vh = torch.zeros_like(v)
    vh[:, 1:-1, 1:-1] = v[:, 1:-1, 1:-1] & v[:, :-2, 1:-1] & v[:, 2:, 1:-1] & v[:, 1:-1, :-2] & v[:, 1:-1, 2:]

    def blocks(a):
        lead = a.shape[:-2]
        a = a.reshape(*lead, h, k, w, k).movedim(-3, -2)
        return a.reshape(*lead, h, w, k * k)

    def mmed(xb, vb):
        xs = torch.where(vb, xb, torch.full_like(xb, float('inf')))
        xs = torch.sort(xs, dim=-1).values
        n = vb.sum(-1)
        lo = ((n - 1) // 2).clamp(0, xs.shape[-1] - 1)
        hi = (n // 2).clamp(0, xs.shape[-1] - 1)
        a = torch.gather(xs, -1, lo[..., None])[..., 0]
        b = torch.gather(xs, -1, hi[..., None])[..., 0]
        return torch.where(n > 0, 0.5 * (a + b), torch.zeros_like(a))

    xb = blocks(x); vb = blocks(v)
    med = mmed(xb, vb[:, None].expand_as(xb))
    n = vb.sum(-1)
    frac = n.float() / (k * k)
    mean = torch.where(n[:, None] > 0, (xb * vb[:, None]).sum(-1) / n[:, None].clamp(min=1), torch.zeros_like(med))
    sblk = mmed(blocks(hp.abs()), blocks(vh)) * (1.4826 / HP_NORM)
    feats, conds, ms, Ss, vbs, sigs = [], [], [], [], [], []
    medc, meanc, sblkc, fracc = med.cpu().numpy(), mean.cpu().numpy(), sblk.cpu().numpy(), frac.cpu().numpy()
    for i in range(B):
        d = _finish(medc[i], meanc[i], sblkc[i], fracc[i], k, float(p[i]), np)
        feats.append(d['feat']); conds.append(d['cond']); ms.append(d['m']); Ss.append(d['S']); vbs.append(d['valid_b'])
        sigs.append(d['sig_pix'])
    dev = x.device
    if return_sig:
        return torch.tensor(sigs, device=dev, dtype=torch.float32)
    return (torch.tensor(np.stack(feats), device=dev), torch.tensor(np.stack(conds), device=dev),
            torch.tensor(np.stack(ms), device=dev), torch.tensor(Ss, device=dev, dtype=torch.float32),
            torch.tensor(np.stack(vbs), device=dev))


def block_mean_torch(a, v, k):
    """Mean over valid pixels of (B,C,H,W) a in kxk blocks; v (B,1,H,W) bool/float."""
    import torch.nn.functional as F
    vf = v.float()
    num = F.avg_pool2d(a * vf, k)
    den = F.avg_pool2d(vf, k)
    return num / den.clamp(min=1e-6)


def cubic_matrix_torch(n_out, n_in, k, dev):
    import torch
    return torch.tensor(cubic_matrix(n_out, n_in, k), device=dev)


def upsample_torch(b, H, W, k):
    """b (B,C,h,w) -> (B,C,H,W) with the same cubic as upsample_np."""
    Ah = cubic_matrix_torch(H, b.shape[-2], k, b.device)
    Aw = cubic_matrix_torch(W, b.shape[-1], k, b.device)
    return Ah @ b @ Aw.T


def fill_invalid_np(b, valid_b, max_iter=4096):
    """Replace values of invalid blocks by iterative 3x3 averaging of filled neighbours (inpainting),
    so upsampling near zero-coverage borders only sees valid-data values. b (C,h,w), valid_b (h,w)."""
    b = b.copy()
    known = valid_b.copy()
    if known.all() or not known.any():
        return b
    for _ in range(max_iter):
        if known.all():
            break
        kp = np.pad(known.astype(np.float32), 1)
        bp = np.pad(b * known, ((0, 0), (1, 1), (1, 1)))
        cnt = sum(kp[i:i + known.shape[0], j:j + known.shape[1]] for i in range(3) for j in range(3))
        acc = sum(bp[:, i:i + known.shape[0], j:j + known.shape[1]] for i in range(3) for j in range(3))
        new = (~known) & (cnt > 0)
        b[:, new] = acc[:, new] / cnt[new]
        known = known | new
    return b


def fill_invalid_torch(b, valid_b, max_iter=4096):
    """Torch twin of fill_invalid_np. b (B,C,h,w), valid_b (B,h,w) bool."""
    import torch
    import torch.nn.functional as F
    known = valid_b[:, None].float()
    b = b * known
    ones = torch.ones(1, 1, 3, 3, device=b.device)
    C = b.shape[1]
    for _ in range(max_iter):
        if bool((known > 0).all()):
            break
        cnt = F.conv2d(F.pad(known, (1, 1, 1, 1)), ones)
        acc = F.conv2d(F.pad(b * known, (1, 1, 1, 1)), ones.expand(C, 1, 3, 3), groups=C)
        new = (known == 0) & (cnt > 0)
        b = torch.where(new, acc / cnt.clamp(min=1), b)
        known = torch.where(new, torch.ones_like(known), known)
    return b
