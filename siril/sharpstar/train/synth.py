"""On-the-fly GPU synthetic training data for star sharpening.

Each sample is ONE channel (the network is applied per channel).
Pipeline (linear domain):
    stars (delta fluxes, 4x supersampled)  --PSF_in-->  blurred stars
                                          --PSF_tgt--> sharp stars (strength-dependent)
    background = sky + nebula (fractal) + extended blobs (galaxies/knots)   [identical in both]
    noise     = Poisson-Gaussian, spatially correlated                       [identical in both]
    saturation clip                                                          [both]
Then a random "user stretch" g and the inference-time normalising MTF are applied
identically to input and target.

Returns (inp, tgt, s) with inp/tgt (B,1,P,P) in [0,1] and s (B,) strength.
"""
from __future__ import annotations

import math
import torch
import torch.nn.functional as F

SS = 4  # supersampling factor


def mtf(m, x):
    return (m - 1) * x / ((2 * m - 1) * x - m)


def mtf_for(target, value):
    """Midtone m such that mtf(m, value) == target."""
    return value * (target - 1) / (2 * value * target - value - target)


# ----------------------------------------------------------------------------- PSFs
def moffat_kernel(n, fwhm, beta, ell, theta, dev):
    """Batch of normalised elliptical Moffat kernels on an n x n grid (pixel units given).
    fwhm, beta, ell, theta: (B,) tensors. Returns (B,n,n)."""
    B = fwhm.shape[0]
    c = (n - 1) / 2
    yy, xx = torch.meshgrid(torch.arange(n, device=dev) - c, torch.arange(n, device=dev) - c, indexing='ij')
    yy = yy[None].float(); xx = xx[None].float()
    ct, st = torch.cos(theta)[:, None, None], torch.sin(theta)[:, None, None]
    u = xx * ct + yy * st
    v = -xx * st + yy * ct
    q = (1 - ell)[:, None, None]  # axis ratio
    alpha = (fwhm / (2 * torch.sqrt(2 ** (1 / beta) - 1)))[:, None, None]
    r2 = (u ** 2 * q + v ** 2 / q) / alpha ** 2
    k = (1 + r2) ** (-beta[:, None, None])
    # radial taper so truncated wings never produce square boxes
    rr = torch.sqrt(xx ** 2 + yy ** 2) / c
    w = torch.where(rr < 0.6, torch.ones_like(rr), torch.cos((rr - 0.6) / 0.4 * math.pi / 2).clamp(min=0) ** 2)
    k = k * w
    return k / k.sum(dim=(1, 2), keepdim=True)


def gauss_kernel2d(n, sigma, dev):
    c = (n - 1) / 2
    x = torch.arange(n, device=dev).float() - c
    g = torch.exp(-0.5 * (x[None] / sigma[:, None]) ** 2)
    g = g / g.sum(1, keepdim=True)
    return g[:, :, None] * g[:, None, :]


def fft_conv(img, ker):
    """Circular convolution of (B,H,W) img with centred (B,h,w) kernels (h,w <= H,W)."""
    B, H, W = img.shape
    h, w = ker.shape[-2:]
    kp = torch.zeros(B, H, W, device=img.device)
    kp[:, :h, :w] = ker
    kp = torch.roll(kp, shifts=(-(h // 2), -(w // 2)), dims=(1, 2))
    return torch.fft.irfft2(torch.fft.rfft2(img) * torch.fft.rfft2(kp), s=(H, W))


def fractal_noise(B, n, slope, dev, gen=None):
    """1/f^slope noise, zero-mean unit-std, (B,n,n)."""
    fy = torch.fft.fftfreq(n, device=dev)[:, None]
    fx = torch.fft.rfftfreq(n, device=dev)[None, :]
    f = torch.sqrt(fy ** 2 + fx ** 2)
    f[0, 0] = 1.0
    amp = f[None] ** (-slope[:, None, None] / 2)
    amp[:, 0, 0] = 0
    z = torch.randn(B, n, n // 2 + 1, 2, device=dev, generator=gen)
    spec = torch.complex(z[..., 0], z[..., 1]) * amp
    x = torch.fft.irfft2(spec, s=(n, n))
    x = x - x.mean(dim=(1, 2), keepdim=True)
    return x / (x.std(dim=(1, 2), keepdim=True) + 1e-8)


# ----------------------------------------------------------------------------- stretches
def random_user_stretch(x, kind, p, bg):
    """Apply a monotone 'user' stretch to linear x (B,1,H,W). kind: (B,) int codes, p: (B,4) U(0,1).
    bg: (B,) approximate linear background level. Returns x in [0,1]."""
    out = torch.empty_like(x)
    for code in range(6):
        sel = kind == code
        if not sel.any():
            continue
        xs, ps, b = x[sel], p[sel], bg[sel].view(-1, 1, 1, 1)
        if code == 0:  # stays linear
            y = xs
        elif code == 1:  # STF-like: shadow clip + MTF
            sh = (b * (0.3 + 0.65 * ps[:, 0].view(-1, 1, 1, 1)))
            y = ((xs - sh) / (1 - sh)).clamp(0, 1)
            t = 0.08 + 0.22 * ps[:, 1].view(-1, 1, 1, 1)
            m = mtf_for(t, (b - sh).clamp(min=1e-5) / (1 - sh))
            y = mtf(m, y)
        elif code == 2:  # arcsinh stretch
            k = 10 ** (1 + 2.5 * ps[:, 0].view(-1, 1, 1, 1))
            y = torch.asinh(k * xs) / torch.asinh(k)
        elif code == 3:  # GHS-like: strong local stretch around bg, highlights protected
            D = 2 + 10 * ps[:, 0].view(-1, 1, 1, 1)
            sp = b * (0.7 + 0.6 * ps[:, 1].view(-1, 1, 1, 1))
            y = torch.asinh(D * 30 * (xs - sp)) - torch.asinh(-D * 30 * sp)
            y = y / (torch.asinh(D * 30 * (1 - sp)) - torch.asinh(-D * 30 * sp))
        elif code == 4:  # gamma
            g = 0.2 + 0.4 * ps[:, 0].view(-1, 1, 1, 1)
            y = xs.clamp(min=0) ** g
        else:  # double MTF (stretched twice, typical iterative workflow) + mild S curve
            m1 = mtf_for(0.15, b.clamp(min=1e-4))
            y = mtf(m1, xs.clamp(0, 1))
            m2 = 0.3 + 0.4 * ps[:, 2].view(-1, 1, 1, 1)
            y = mtf(m2, y)
            a = 0.5 * ps[:, 3].view(-1, 1, 1, 1)
            y = y + a * y * (1 - y) * (2 * y - 1)
        out[sel] = y.clamp(0, 1)
    return out


def normalise_mtf(x, target=0.2):
    """Inference-time invertible normalisation: map median -> target if median is below it.
    x: (B,1,H,W). Returns (y, m) with m=0.5 meaning identity."""
    med = x.flatten(1).median(dim=1).values.clamp(1e-6, 0.999)
    m = torch.where(med < target, mtf_for(torch.full_like(med, target), med), torch.full_like(med, 0.5))
    m4 = m.view(-1, 1, 1, 1)
    return mtf(m4, x.clamp(0, 1)), m


# ----------------------------------------------------------------------------- generator
def load_psf_bank(path, device):
    import numpy as np
    d = np.load(path)
    p = d['psf'].astype(np.float32)
    fw = d['fwhm'].astype(np.float32)
    ok = np.isfinite(fw) & (fw > 1.5) & (fw < 9)
    p, fw = p[ok], fw[ok]
    n = p.shape[-1]; c = n // 2
    yy, xx = np.indices((n, n)); r = np.hypot(yy - c, xx - c)
    rb = np.round(r).astype(int)
    out = []
    for k in p:   # smooth noisy wings: blend into azimuthal mean beyond r~5
        prof = np.bincount(rb.ravel(), k.ravel()) / np.maximum(np.bincount(rb.ravel()), 1)
        w = 1 / (1 + np.exp(-(r - 5.0)))
        q = (1 - w) * k + w * prof[rb]
        q = np.clip(q, 0, None); out.append(q / q.sum())
    return torch.tensor(np.array(out), dtype=torch.float32, device=device), torch.tensor(fw, dtype=torch.float32, device=device)


class StarFieldSynth:
    def __init__(self, patch=128, device='cuda', fwhm_range=(1.6, 8.0), psf_bank=None, p_emp=0.35,
                 nebula_mode=False, big_p=0.0):
        self.nebula_mode = nebula_mode
        self.big_p = big_p   # probability of a bright, large, smooth object (PN / galaxy core); target = unchanged
        self.P = patch
        self.pad = 32
        self.dev = device
        self.fwhm_range = fwhm_range
        self.bank = load_psf_bank(psf_bank, device) if psf_bank else None
        self.p_emp = p_emp

    def empirical_kernels(self, B, kn, gen):
        """Random empirical PSFs resampled to the supersampled grid. Returns (B,kn,kn), fwhm (B,)."""
        P, FW = self.bank
        R = lambda *shape: torch.rand(*shape, device=self.dev, generator=gen)
        idx = torch.randint(0, P.shape[0], (B,), device=self.dev, generator=gen)
        scale = 0.8 + 0.8 * R(B) ** 1.5
        n = P.shape[-1]
        c = (kn - 1) / 2
        u = (torch.arange(kn, device=self.dev).float() - c) / SS          # pixel units
        gy, gx = torch.meshgrid(u, u, indexing='ij')
        gy = gy[None] / scale[:, None, None]; gx = gx[None] / scale[:, None, None]
        # random 90-degree rotation / transpose
        tr = R(B) < 0.5
        gy, gx = torch.where(tr[:, None, None], gx, gy), torch.where(tr[:, None, None], gy, gx)
        gx = torch.where((R(B) < 0.5)[:, None, None], -gx, gx)
        gy = torch.where((R(B) < 0.5)[:, None, None], -gy, gy)
        grid = torch.stack([gx / ((n - 1) / 2), gy / ((n - 1) / 2)], -1)
        k = F.grid_sample(P[idx][:, None], grid, mode='bicubic', padding_mode='zeros', align_corners=True)[:, 0]
        k = k.clamp(min=0)
        k = k / k.sum(dim=(1, 2), keepdim=True)
        return k, FW[idx] * scale

    def big_objects(self, B, N, bg, R, gen):
        """Bright extended objects 40..300 px across (planetary nebulae, galaxy cores/bodies) that a
        sharpener must leave alone. Linear peak 3..100x the sky, so after any stretch they reach
        0.7..1.0. Returns (B,N,N) linear signal above the sky (before the PSF)."""
        dev = self.dev
        g = torch.arange(N, device=dev).float()
        yy, xx = torch.meshgrid(g, g, indexing='ij')
        has = R(B) < self.big_p
        out = torch.zeros(B, N, N, device=dev)
        for j in range(2):
            use = has & ((R(B) < 0.3) if j else torch.ones_like(has))
            V = lambda v: v[:, None, None]
            d = torch.exp(math.log(40) + (math.log(300) - math.log(40)) * R(B))       # diameter (px)
            cy = N / 2 + (R(B) - 0.5) * (0.6 * N + 0.5 * d)
            cx = N / 2 + (R(B) - 0.5) * (0.6 * N + 0.5 * d)
            q = 0.45 + 0.55 * R(B); th = math.pi * R(B)
            dy, dx = yy[None] - V(cy), xx[None] - V(cx)
            u = dx * V(torch.cos(th)) + dy * V(torch.sin(th))
            v = -dx * V(torch.sin(th)) + dy * V(torch.cos(th))
            r = torch.sqrt(u ** 2 * V(q) + v ** 2 / V(q)) / V(d / 2)               # 1 = nominal edge
            phi = torch.atan2(v, u)
            # galaxy: Sersic-like, bright core fading toward the edge
            n = 0.7 + 3.3 * R(B)
            r0 = 0.12 + 0.3 * R(B)
            rc = (6 + 10 * R(B)) / (d / 2)                       # resolved core (no star-like cusp)
            rs = torch.sqrt(r ** 2 + V(rc) ** 2)
            gal = torch.exp(-(rs / V(r0)) ** (1 / V(n)))
            # planetary nebula: soft-edged disc, optional shell (dimmer centre) and bipolar lobes
            w = 0.03 + 0.15 * R(B)
            disc = torch.sigmoid((1 - r) / V(w))
            shell = 1 - V(0.6 * R(B) * (R(B) < 0.5)) * torch.exp(-0.5 * (r / 0.5) ** 2)
            lobes = 1 + V(0.8 * R(B) * (R(B) < 0.5)) * torch.cos(2 * phi) * r ** 2 / (r ** 2 + 0.3 ** 2)
            pn = disc * shell * lobes.clamp(min=0.1)
            prof = torch.where(V(R(B) < 0.5), gal, pn)
            # smooth internal texture
            tex = fractal_noise(B, N, 3.0 + 1.0 * R(B), dev, gen)
            prof = prof * (1 + V(0.35 * R(B)) * tex).clamp(min=0.2)
            prof = prof / prof.flatten(1).amax(1).clamp(min=1e-6)[:, None, None]
            amp = (bg * 10 ** (0.5 + 1.5 * R(B))).clamp(max=1.2)
            out = out + V(amp * use) * prof
        return out

    @torch.no_grad()
    def sample(self, B, s=None, gen=None, force=None):
        dev, P, pad = self.dev, self.P, self.pad
        N = P + 2 * pad              # working size in pixels
        NS = N * SS                  # supersampled
        R = lambda *shape: torch.rand(*shape, device=dev, generator=gen)
        force = force or {}
        Fz = lambda name, v: torch.full_like(v, float(force[name])) if name in force else v
        Rn = lambda *shape: torch.randn(*shape, device=dev, generator=gen)

        # ---- PSF parameters (input)
        lo, hi = self.fwhm_range
        u = R(B)
        fwhm = torch.exp(math.log(lo) + (math.log(hi) - math.log(lo)) * u ** 1.3)  # favour small
        fwhm = Fz('fwhm', fwhm)
        beta = Fz('beta', 1.6 + 6.0 * R(B) ** 1.5)
        ell = 0.25 * R(B) ** 2
        theta = math.pi * R(B)
        halo_frac = 0.12 * R(B) ** 2
        halo_fwhm = torch.clamp(fwhm * (3 + 5 * R(B)), max=40.0)

        # ---- strength and target PSF
        if s is None:
            s = R(B)
            s = torch.where(R(B) < 0.1, torch.zeros_like(s), s)
            s = torch.where(R(B) < 0.25, torch.ones_like(s), s)

        kn = 96 * SS if True else None
        kn = min(kn, NS)
        kin = moffat_kernel(kn, fwhm * SS, beta, ell, theta, dev)
        kin = (1 - halo_frac)[:, None, None] * kin + halo_frac[:, None, None] * \
            moffat_kernel(kn, halo_fwhm * SS, torch.full_like(beta, 2.0), ell * 0, theta, dev)
        if self.bank is not None and 'fwhm' not in force:
            use_e = R(B) < self.p_emp
            ke, fe = self.empirical_kernels(B, kn, gen)
            kin = torch.where(use_e[:, None, None], ke, kin)
            fwhm = torch.where(use_e, fe, fwhm)
            # target for empirical PSFs: round Moffat, no halo
            ell = torch.where(use_e, torch.zeros_like(ell), ell)
            halo_frac = torch.where(use_e, torch.zeros_like(halo_frac), halo_frac)
        fmin = torch.clamp(0.5 * fwhm, min=1.4)
        fmin = torch.minimum(fmin, fwhm)
        t_fwhm = fwhm + s * (fmin - fwhm)
        t_beta = beta + s * (torch.maximum(beta, torch.full_like(beta, 8.0)) - beta)
        t_ell = ell * (1 - s)          # sharpening also rounds stars
        t_halo = halo_frac * (1 - s)
        ktg = moffat_kernel(kn, t_fwhm * SS, t_beta, t_ell, theta, dev)
        ktg = (1 - t_halo)[:, None, None] * ktg + t_halo[:, None, None] * \
            moffat_kernel(kn, halo_fwhm * SS, torch.full_like(beta, 2.0), ell * 0, theta, dev)
        if self.bank is not None and 'fwhm' not in force:
            # empirical PSFs: blend from the real PSF (s=0 -> identity) to the round Moffat
            ktg = torch.where(use_e[:, None, None], (1 - s)[:, None, None] * kin + s[:, None, None] * ktg, ktg)

        # ---- background & noise level (linear)
        bg = 10 ** (-2.3 + 1.5 * R(B))                     # 0.005 .. 0.16
        sigma = bg * 10 ** (-2.7 + 2.0 * R(B))            # relative noise 0.2% .. 20% of bg
        sigma = torch.where(R(B) < 0.12, sigma * 0.2, sigma)    # some nearly clean (denoised) data
        bg = Fz('bg', bg); sigma = Fz('sigma', sigma)

        # ---- stars: positions & fluxes (delta image at SS)
        dens_f = 10 ** (-2.6 + 1.7 * R(B))                # stars per FWHM^2 (0.0025 .. 0.13)
        dens_f = Fz('dens_f', dens_f)
        density = dens_f / fwhm ** 2                      # stars / px^2
        cluster = R(B) < 0.2
        nmax = int(min(4000, 0.05 * N * N))
        nstar = torch.clamp((density * N * N).long(), 1, nmax)
        idx = torch.arange(nmax, device=dev)[None].expand(B, -1)
        valid = idx < nstar[:, None]
        pos = R(B, nmax, 2) * N
        # clustered fields: Plummer-like concentration around a centre
        cen = (0.2 + 0.6 * R(B, 1, 2)) * N
        rc = (0.05 + 0.3 * R(B, 1, 1)) * N
        rr = rc * torch.sqrt(1 / (R(B, nmax, 1).clamp(min=1e-3) ** (-2 / 3) - 1 + 1e-6)).clamp(max=3)
        ang = 2 * math.pi * R(B, nmax, 1)
        cpos = cen + rr * torch.cat([torch.cos(ang), torch.sin(ang)], -1)
        usec = cluster[:, None, None] & (R(B, nmax, 1) < 0.7)
        pos = torch.where(usec, cpos, pos) % N
        # fluxes: power law in peak units of noise; peak of the *input* star = flux * kin_peak
        # draw peak SNR from a power law between 1.5 sigma and ~ saturation x 30
        alpha = 0.6 + 0.35 * R(B, 1)                      # cumulative slope
        umin = R(B, nmax).clamp(min=1e-6)
        snr = 1.5 * umin ** (-1 / alpha)                   # Pareto
        snr = snr.clamp(max=1e6)
        kpeak_in = kin.amax(dim=(1, 2)) * SS * SS          # peak of pixel-binned star of unit flux (approx)
        flux = snr * sigma[:, None] / kpeak_in[:, None]
        # a few explicitly bright / saturated stars in some patches
        nb_bright = (R(B, 1) < 0.35) & (idx < 3) & (R(B, nmax) < 0.6)
        bright = 10 ** (3 + 2 * R(B, nmax)) * sigma[:, None] / kpeak_in[:, None]
        flux = torch.where(nb_bright, bright, flux)
        flux = flux * valid

        delta = torch.zeros(B, NS * NS, device=dev)
        ps = pos * SS
        x0 = ps[..., 0].floor(); y0 = ps[..., 1].floor()
        fx = ps[..., 0] - x0; fy = ps[..., 1] - y0
        x0 = x0.long(); y0 = y0.long()
        for dy, dx, w in ((0, 0, (1 - fx) * (1 - fy)), (0, 1, fx * (1 - fy)), (1, 0, (1 - fx) * fy), (1, 1, fx * fy)):
            ii = ((y0 + dy) % NS) * NS + (x0 + dx) % NS
            delta.scatter_add_(1, ii, flux * w)
        delta = delta.view(B, NS, NS)

        blur = fft_conv(delta, kin)
        shrp = fft_conv(delta, ktg)
        blur = F.avg_pool2d(blur[:, None], SS)[:, 0] * SS * SS
        shrp = F.avg_pool2d(shrp[:, None], SS)[:, 0] * SS * SS

        # ---- background: sky gradient + fractal nebula + extended blobs (identical in both)
        yy, xx = torch.meshgrid(torch.linspace(-1, 1, N, device=dev), torch.linspace(-1, 1, N, device=dev), indexing='ij')
        grad = (Rn(B, 1, 1) * xx + Rn(B, 1, 1) * yy) * 0.1 * bg[:, None, None]
        neb_amp = Fz('neb_amp', torch.where(R(B) < 0.55, bg * 10 ** (-1 + 1.6 * R(B)), torch.zeros_like(bg)))
        fn = fractal_noise(B, N, 2.2 + 1.4 * R(B), dev, gen)
        neb = torch.exp(fn * (0.4 + 0.9 * R(B))[:, None, None])
        neb = neb / neb.mean(dim=(1, 2), keepdim=True)
        # dark lanes / sharp-ish edges: threshold another fractal field
        dl = torch.sigmoid(fractal_noise(B, N, 2.5 + R(B), dev, gen) * (2 + 8 * R(B))[:, None, None])
        neb = neb * torch.where(R(B, 1, 1) < 0.5, dl, torch.ones_like(dl))
        sky = bg[:, None, None] + grad
        backg = neb_amp[:, None, None] * neb   # structure only (sky added below)
        # extended blobs (must be left alone): gaussian/exponential discs bigger than the PSF
        nb = 6
        has_blobs = R(B, 1) < 0.4
        bsz = fwhm[:, None] * (1.8 + 6 * R(B, nb))
        bpos = R(B, nb, 2) * N
        bamp = sigma[:, None] * 10 ** (0.5 + 2.0 * R(B, nb)) * has_blobs
        for j in range(nb):
            r2 = ((xx + 1) * (N - 1) / 2 - bpos[:, j, 0, None, None]) ** 2 + ((yy + 1) * (N - 1) / 2 - bpos[:, j, 1, None, None]) ** 2
            bs = bsz[:, j, None, None] / 2.355
            prof = torch.where(R(B, 1, 1) < 0.5, torch.exp(-0.5 * r2 / bs ** 2), torch.exp(-torch.sqrt(r2) / bs))
            backg = backg + bamp[:, j, None, None] * prof
        backg_tg = backg
        n_str = torch.zeros_like(bg)
        if self.nebula_mode:
            # structure is blurred by the same PSF as the stars; the target blends toward the
            # tightest (s=1) PSF by the nebula strength n. n=0 -> structure untouched.
            n_str = R(B)
            n_str = torch.where(R(B) < 0.3, torch.zeros_like(n_str), n_str)
            if 'n' in force:
                n_str = torch.full_like(n_str, float(force['n']))
            kfull = moffat_kernel(kn, fmin * SS, torch.maximum(beta, torch.full_like(beta, 8.0)), ell * 0, theta, dev)
            kin_px = F.avg_pool2d(kin[:, None], SS)[:, 0] * SS * SS
            kfu_px = F.avg_pool2d(kfull[:, None], SS)[:, 0] * SS * SS
            s_in = fft_conv(backg, kin_px)
            s_fu = fft_conv(backg, kfu_px)
            backg = s_in
            backg_tg = s_in + n_str[:, None, None] * (s_fu - s_in)
        if self.big_p > 0:   # identical in input and target: big smooth objects must stay unchanged
            kin_px = F.avg_pool2d(kin[:, None], SS)[:, 0] * SS * SS
            big = fft_conv(self.big_objects(B, N, bg, R, gen), kin_px)
            backg = backg + big
            backg_tg = backg_tg + big
        backg = sky + backg
        backg_tg = sky + backg_tg

        # ---- noise: Poisson-Gaussian, spatially correlated (debayer/registration-like)
        sig_in = (backg + blur).clamp(min=0)
        var = sigma[:, None, None] ** 2 * (0.5 + 0.5 * sig_in / bg[:, None, None].clamp(min=1e-6))
        wn = Rn(B, N, N)
        corr = 0.3 + 0.8 * R(B)
        kc = gauss_kernel2d(9, corr, dev)
        wn = fft_conv(wn, kc)
        wn = wn / wn.std(dim=(1, 2), keepdim=True)
        # blotchy long-correlation component (debayer + registration interpolation in real stacks)
        wb = fft_conv(Rn(B, N, N), gauss_kernel2d(17, 1.2 + 1.8 * R(B), dev))
        wb = wb / wb.std(dim=(1, 2), keepdim=True)
        fb = (0.6 * R(B)).view(-1, 1, 1)          # variance fraction of blotchy noise
        wn = torch.sqrt(1 - fb) * wn + torch.sqrt(fb) * wb
        noise = wn * torch.sqrt(var)

        sat = torch.where(R(B) < 0.5, torch.ones_like(bg), 0.8 + 0.2 * R(B))
        lin_in = torch.minimum(backg + blur + noise, sat[:, None, None]).clamp(min=0)
        lin_tg = torch.minimum(backg_tg + shrp + noise, sat[:, None, None]).clamp(min=0)

        lin_in = lin_in[:, pad:pad + P, pad:pad + P][:, None]
        lin_tg = lin_tg[:, pad:pad + P, pad:pad + P][:, None]

        # ---- stretches (identical for input and target)
        kind = torch.randint(0, 6, (B,), device=dev, generator=gen)
        kind = torch.where(R(B) < 0.45, torch.zeros_like(kind), kind)   # plenty of linear data
        if 'kind' in force: kind = torch.full_like(kind, int(force['kind']))
        p = R(B, 4)
        bgl = bg  # approx. linear sky level
        both = torch.cat([lin_in, lin_tg], 0)
        both = random_user_stretch(both, torch.cat([kind, kind]), torch.cat([p, p]), torch.cat([bgl, bgl]))
        x_in, x_tg = both[:B], both[B:]
        # inference-time normalisation (computed from the INPUT, applied to both)
        tgt_med = 0.2
        x_in_n, m = normalise_mtf(x_in, tgt_med)
        x_tg_n = mtf(m.view(-1, 1, 1, 1), x_tg.clamp(0, 1))
        # conditioning hints known at inference: was the data linear (flag), and the normalisation midtone
        lin_flag = ((kind == 0) & (R(B) < 0.85)).float()
        mfeat = (-torch.log10(m.clamp(min=1e-6)) / 2.5).clamp(0, 1)
        info = dict(lin_flag=lin_flag, mfeat=mfeat, n=n_str, lin_tg=lin_tg, lin_in=lin_in, fwhm=fwhm, beta=beta, t_fwhm=t_fwhm, kind=kind, sigma=sigma, bg=bg, m=m)
        return x_in_n.float(), x_tg_n.float(), s.float(), info
