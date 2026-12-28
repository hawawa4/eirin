"""GPU simulator of linear OSC stacks with realistic backgrounds and stacking-edge artefacts.

A sample is generated the way a real stack comes to be:

  sky content T(x)  (stars, Milky-Way glow + star density, dark nebulae, emission/reflection
                     nebulae, galaxies, IFN), linear, 3 channels, in stack (sky) coordinates.
  sessions s = 1..S, each with a sky level, a time-evolving gradient (LP domes, polynomial,
                     low-frequency random field, amp glow, vignetting residual, dust donuts,
                     haze) expressed in CAMERA (frame) coordinates.
  frame groups g    (consecutive frames of one session): a footprint (rotated rectangle with
                     drift/dither ramps), a weight n_g, a gradient G_g = session gradient at
                     time t_g, an additive normalisation offset (Siril "additive" normalisation).
  stack            = sum_g n_g M_g (V_g (T + sky_g) + G_g + o_g) / sum_g n_g M_g   (0 where no coverage)
  noise            = Poisson-Gaussian per frame, combined with the coverage, spatially correlated.

Returned (all (B,C,H,W) float32 on the device, "data units" i.e. like a [0,1] FITS):
  img   : the noisy stack
  bg    : the true unwanted background (stack of V*sky + G + o, no noise), defined where cov > 0
  amb   : large-scale part of the faint, ambiguous real signal (MW glow, IFN, faint big nebulae);
          the "preserve" slider p trains the target  bg + (1-p) * amb
  valid : (B,1,H,W) 1 where coverage > 0
  cov   : (B,1,H,W) coverage (sum of frame weights)
"""
from __future__ import annotations

import math
import numpy as np
import torch
import torch.nn.functional as F


# ----------------------------------------------------------------------------- helpers
def nice(n):
    """Smallest 2^a 3^b >= n (fast FFT sizes)."""
    best = 1 << (n - 1).bit_length()
    p3 = 1
    while p3 < best:
        p2 = p3
        while p2 < n:
            p2 *= 2
        best = min(best, p2)
        p3 *= 3
    return best


def fractal(B, H, W, slope, dev, gen=None, C=1):
    """Gaussian 1/f^slope noise, zero mean unit std per (B,C). slope: (B,) tensor. -> (B,C,H,W)."""
    H0, W0 = H, W
    H, W = nice(H), nice(W)
    fy = torch.fft.fftfreq(H, device=dev)[:, None]
    fx = torch.fft.rfftfreq(W, device=dev)[None, :]
    f = torch.sqrt(fy ** 2 + fx ** 2)
    f[0, 0] = 1.0
    amp = f[None] ** (-slope.view(-1, 1, 1) / 2)          # (B,H,Wr)
    amp[:, 0, 0] = 0
    z = torch.randn(B, C, H, W // 2 + 1, 2, device=dev, generator=gen)
    spec = torch.complex(z[..., 0], z[..., 1]) * amp[:, None]
    x = torch.fft.irfft2(spec, s=(H, W))[:, :, :H0, :W0]
    x = x - x.mean(dim=(2, 3), keepdim=True)
    return x / (x.std(dim=(2, 3), keepdim=True) + 1e-8)


def lowres_fractal(B, H, W, slope, dev, gen=None, C=1, maxn=512):
    """Same statistics for very smooth fields, generated at <= maxn and upsampled (cheap)."""
    s = min(1.0, maxn / max(H, W))
    h, w = max(8, int(H * s)), max(8, int(W * s))
    x = fractal(B, h, w, slope, dev, gen, C)
    if (h, w) != (H, W):
        x = F.interpolate(x, size=(H, W), mode='bicubic', align_corners=False)
    return x


def gauss_blur(x, sigma):
    """Gaussian blur (B,C,H,W), sigma float (pixels), via FFT on a reflect-padded copy
    (no MIOpen convolutions: they were implicated in GPU faults with concurrent processes)."""
    if sigma <= 0.3:
        return x
    r = int(math.ceil(3 * sigma))
    B, C, H, W = x.shape
    mode = 'reflect' if (r < H and r < W) else 'replicate'
    xp = F.pad(x, (r, r, r, r), mode=mode)
    Hp, Wp = nice(H + 2 * r), nice(W + 2 * r)
    xp = F.pad(xp, (0, Wp - (W + 2 * r), 0, Hp - (H + 2 * r)))
    fy = torch.fft.fftfreq(Hp, device=x.device)[:, None]
    fx = torch.fft.rfftfreq(Wp, device=x.device)[None, :]
    g = torch.exp(-2 * (math.pi * sigma) ** 2 * (fy ** 2 + fx ** 2))
    y = torch.fft.irfft2(torch.fft.rfft2(xp) * g, s=(Hp, Wp))
    return y[:, :, r:r + H, r:r + W]


def big_blur(x, sigma):
    """Gaussian blur for large sigma via down/up sampling."""
    if sigma < 8:
        return gauss_blur(x, sigma)
    f = int(sigma // 4)
    H, W = x.shape[-2:]
    y = F.avg_pool2d(x, f, ceil_mode=True)
    y = gauss_blur(y, math.sqrt(max(sigma ** 2 - (f * 0.5) ** 2, 1)) / f)
    return F.interpolate(y, size=(H, W), mode='bilinear', align_corners=False)


def fft_conv_same(img, ker):
    """img (B,C,H,W) circular-conv with centred kernel (B,h,w) (one kernel per sample)."""
    B, C, H0, W0 = img.shape
    h, w = ker.shape[-2:]
    H, W = nice(H0 + h // 2), nice(W0 + w // 2)
    img = F.pad(img, (0, W - W0, 0, H - H0))
    kp = torch.zeros(B, H, W, device=img.device)
    kp[:, :h, :w] = ker
    kp = torch.roll(kp, shifts=(-(h // 2), -(w // 2)), dims=(1, 2))
    return torch.fft.irfft2(torch.fft.rfft2(img) * torch.fft.rfft2(kp)[:, None], s=(H, W))[:, :, :H0, :W0]


def moffat(n, fwhm, beta, ell, theta, dev, halo_frac=None, halo_fwhm=None):
    """(B,n,n) normalised elliptical Moffat (+ optional round wide halo)."""
    c = (n - 1) / 2
    yy, xx = torch.meshgrid(torch.arange(n, device=dev) - c, torch.arange(n, device=dev) - c, indexing='ij')
    yy = yy[None].float(); xx = xx[None].float()
    ct, st = torch.cos(theta).view(-1, 1, 1), torch.sin(theta).view(-1, 1, 1)
    u = xx * ct + yy * st; v = -xx * st + yy * ct
    q = (1 - ell).view(-1, 1, 1)
    alpha = (fwhm / (2 * torch.sqrt(2 ** (1 / beta) - 1))).view(-1, 1, 1)
    k = (1 + (u ** 2 * q + v ** 2 / q) / alpha ** 2) ** (-beta.view(-1, 1, 1))
    k = k / k.sum(dim=(1, 2), keepdim=True)
    if halo_frac is not None:
        a2 = (halo_fwhm / (2 * math.sqrt(2 ** (1 / 1.5) - 1))).view(-1, 1, 1)
        hk = (1 + (xx ** 2 + yy ** 2) / a2 ** 2) ** (-1.5)
        hk = hk / hk.sum(dim=(1, 2), keepdim=True)
        k = (1 - halo_frac.view(-1, 1, 1)) * k + halo_frac.view(-1, 1, 1) * hk
    rr = torch.sqrt(xx ** 2 + yy ** 2) / c
    k = k * torch.where(rr < 0.7, torch.ones_like(rr), torch.cos((rr - 0.7) / 0.3 * math.pi / 2).clamp(min=0) ** 2)
    return k / k.sum(dim=(1, 2), keepdim=True)


def ramp(d, w):
    """Soft step: 0 for d<-w/2, 1 for d>w/2, linear in between (w>=~1px gives anti-aliasing)."""
    return ((d / w) + 0.5).clamp(0, 1)


# colours (linear, roughly after a typical OSC white balance; normalised so G ~ 1)
HA = (1.0, 0.10, 0.12)
OIII = (0.05, 0.85, 0.75)
REFL = (0.45, 0.65, 1.0)
SODIUM = (1.0, 0.72, 0.32)
LED = (0.85, 0.9, 1.0)
AIRGLOW = (0.75, 1.0, 0.6)
AMP = (1.0, 0.45, 0.8)
MOON = (0.8, 0.9, 1.0)


class StackSim:
    def __init__(self, device='cuda', seed=None):
        self.dev = device
        self.gen = torch.Generator(device=device)
        if seed is not None:
            self.gen.manual_seed(seed)
        # probability per sample of border bands (edge_band_field); 0 = off, and then no extra random draws,
        # so the default data stream is unchanged
        self.edge_bands = 0.0

    # random helpers --------------------------------------------------------------
    def U(self, *shape, lo=0.0, hi=1.0):
        return lo + (hi - lo) * torch.rand(*shape, device=self.dev, generator=self.gen)

    def N(self, *shape):
        return torch.randn(*shape, device=self.dev, generator=self.gen)

    def u(self, lo=0.0, hi=1.0):
        return float(self.U(1, lo=lo, hi=hi))

    def logu(self, lo, hi):
        return math.exp(self.u(math.log(lo), math.log(hi)))

    def coin(self, p):
        return self.u() < p

    def colour(self, base, jitter=0.15):
        c = torch.tensor(base, device=self.dev) * torch.exp(jitter * self.N(3))
        return c / c[1].clamp(min=0.05) if c[1] > 0.05 else c

    def grid(self, H, W):
        yy, xx = torch.meshgrid(torch.arange(H, device=self.dev, dtype=torch.float32),
                                torch.arange(W, device=self.dev, dtype=torch.float32), indexing='ij')
        return yy, xx

    # ------------------------------------------------------------------ sky content
    def content(self, H, W, scale_px):
        """One sample of sky content: returns (T (3,H,W) signal in sky units, amb (3,H,W), meta).
        scale_px: pixels per 'frame half-height' (sets the size of things)."""
        dev = self.dev
        yy, xx = self.grid(H, W)
        T = torch.zeros(3, H, W, device=dev)
        amb = torch.zeros(3, H, W, device=dev)
        L = max(H, W)
        noise_rel = self.cur_noise       # per-pixel stack noise relative to sky (for amplitude choices)

        # --- Milky Way density / glow
        mw = self.u()
        dens = torch.ones(1, 1, H, W, device=dev)
        if mw > 0.35:
            # an oriented band + lumpy fractal modulation
            ang = self.u(0, math.pi); off = self.u(-0.6, 0.6) * L; width = self.u(0.3, 2.0) * L
            d = (xx - W / 2) * math.cos(ang) + (yy - H / 2) * math.sin(ang) - off
            band = torch.exp(-(d / width) ** 2)
            lump = lowres_fractal(1, H, W, torch.tensor([self.u(2.5, 3.5)], device=dev), dev, self.gen)[0, 0]
            dens = (band * torch.exp(self.u(0.2, 0.9) * lump))[None, None]
            dens = (dens + 1e-3) / (dens.mean() + 1e-3)
        # dark nebulae (transmission) -- applied to everything behind them
        trans = torch.ones(1, 1, H, W, device=dev)
        if self.coin(0.35 if mw > 0.35 else 0.1):
            f = lowres_fractal(1, H, W, torch.tensor([self.u(2.6, 3.4)], device=dev), dev, self.gen, maxn=1024)[0]
            thr = self.u(0.3, 1.6)
            opacity = self.u(0.4, 3.0)
            sharp = self.u(1.5, 6)
            tau = opacity * torch.sigmoid(sharp * (f - thr))
            trans = torch.exp(-tau)[None]

        # --- stars
        area_mpx = H * W / 1e6
        # density per Mpx at the (scale_px) sampling: rarer for small scale_px; MW fields are dense
        n_stars = int(area_mpx * self.logu(300, 3000) * (1 + 4 * max(0, mw - 0.35)) * (scale_px / 1000) ** -0.5)
        n_stars = min(n_stars, 120000)
        stars = torch.zeros(3, H, W, device=dev)
        if n_stars > 0:
            # positions ~ density (sample on a coarse grid)
            cg = F.avg_pool2d((dens * trans), 8, ceil_mode=True)[0, 0]
            cg = torch.nan_to_num(cg, nan=1.0).clamp(min=1e-6)
            p = cg.flatten() / cg.sum()
            idx = torch.multinomial(p, n_stars, replacement=True, generator=self.gen)
            gh, gw = cg.shape
            py = (idx // gw).float() * 8 + self.U(n_stars) * 8
            px = (idx % gw).float() * 8 + self.U(n_stars) * 8
            py = py.clamp(0, H - 1); px = px.clamp(0, W - 1)
            # fluxes: power law, faintest ~ noise level, brightest saturate
            alpha = self.u(0.55, 0.95)
            fmin = noise_rel * self.u(1, 4) * 10    # total flux of faintest (sky units * px)
            uu = self.U(n_stars)
            flux = fmin * uu ** (-1 / alpha)
            flux = flux.clamp(max=fmin * 3e5)
            # colours
            bv = (0.15 + 0.35 * self.N(n_stars)).clamp(-0.4, 1.5)
            col = torch.stack([1 + 0.9 * bv, torch.ones_like(bv), (1 - 0.8 * bv).clamp(min=0.15)], 0)
            iy = torch.nan_to_num(py).long().clamp(0, H - 1); ix = torch.nan_to_num(px).long().clamp(0, W - 1)
            flux = torch.nan_to_num(flux, nan=0.0, posinf=0.0)
            flat = iy * W + ix
            for c in range(3):
                stars[c].view(-1).index_add_(0, flat, flux * col[c])
            # PSF (Moffat + halo), FWHM in pixels
            fwhm = torch.tensor([self.u(1.8, 5.5)], device=dev)
            n = 65
            k = moffat(n, fwhm, torch.tensor([self.u(1.8, 4.5)], device=dev),
                       torch.tensor([self.u(0, 0.2)], device=dev), torch.tensor([self.u(0, math.pi)], device=dev),
                       dev, halo_frac=torch.tensor([self.u(0.0, 0.08)], device=dev),
                       halo_fwhm=torch.tensor([self.u(8, 25)], device=dev))
            stars = fft_conv_same(stars[None], k)[0].clamp(min=0)
            # big soft glows around a few of the brightest stars (internal reflections/halos: real signal)
            if self.coin(0.4):
                nb = int(self.u(1, 6))
                top = torch.topk(flux, min(nb, n_stars)).indices
                for j in top.tolist():
                    r = self.u(15, 120) * (scale_px / 1000) ** 0.5
                    a = float(flux[j]) / (2 * math.pi * r * r) * self.u(0.01, 0.06)
                    g = a * torch.exp(-0.5 * ((yy - py[j]) ** 2 + (xx - px[j]) ** 2) / r ** 2)
                    stars += g[None] * col[:, j].view(3, 1, 1)
        T += stars * trans[0]

        # --- unresolved MW glow (ambiguous large-scale signal)
        if mw > 0.35:
            g_amp = self.logu(0.003, 0.4)
            glow = big_blur(dens, 0.03 * L)[0] * g_amp
            gcol = self.colour((1.0, 0.95, 0.8), 0.1).view(3, 1, 1)
            gl = glow * gcol * trans[0]
            T += gl; amb += gl

        # --- IFN / faint large dust (ambiguous)
        if self.coin(0.25):
            f = lowres_fractal(1, H, W, torch.tensor([self.u(2.8, 3.6)], device=dev), dev, self.gen, maxn=768)[0]
            ifn = (torch.exp(self.u(0.5, 1.5) * f) - 1).clamp(min=0) * self.logu(0.002, 0.03)
            ifn = ifn * self.colour((1.0, 0.85, 0.65), 0.15).view(3, 1, 1)
            T += ifn * trans[0]; amb += ifn * trans[0]

        # --- emission / reflection nebulae
        n_neb = 0 if self.coin(0.5) else int(self.u(1, 3.5))
        for _ in range(n_neb):
            big = self.coin(0.22)
            size = self.u(0.4, 1.5) * L if big else self.logu(0.03, 0.4) * L
            cy, cx = self.u(-0.2, 1.2) * H, self.u(-0.2, 1.2) * W
            env = torch.exp(-0.5 * (((yy - cy) / size) ** 2 + ((xx - cx) / (size * self.u(0.5, 2))) ** 2))
            f = fractal(1, H, W, torch.tensor([self.u(2.2, 3.2)], device=dev), dev, self.gen)[0, 0] if max(H, W) <= 2048 else \
                lowres_fractal(1, H, W, torch.tensor([self.u(2.2, 3.2)], device=dev), dev, self.gen, maxn=2048)[0, 0]
            kind = self.u()
            if kind < 0.8:
                neb = torch.exp(self.u(0.6, 1.8) * f) * env          # lognormal clouds
            else:
                fs = big_blur(f[None, None], self.u(1.5, 6.0) * max(1.0, scale_px / 800))[0, 0]
                fs = fs / (fs.std() + 1e-8)
                ridge = torch.exp(-(fs / self.u(0.08, 0.3)) ** 2)          # thin sheets along zero crossings
                ridge = ridge * (0.5 + 0.5 * torch.tanh(big_blur(f[None, None], 20.0)[0, 0] * 2))
                neb = (ridge * 1.5 + torch.exp(0.8 * f) * 0.2) * env
            neb = neb / (neb.max() + 1e-9)
            amp = self.logu(noise_rel * 0.5, 60.0) if not big else self.logu(noise_rel * 0.5, 5.0)
            ck = self.u()
            col = self.colour(HA if ck < 0.5 else OIII if ck < 0.65 else REFL if ck < 0.85 else (1.0, 0.6, 0.55), 0.2)
            nn = neb[None] * amp * col.view(3, 1, 1)
            # foreground dark nebula only partially in front
            if self.coin(0.5):
                nn = nn * trans[0]
            T += nn
            if big and amp < 30 * noise_rel:
                amb += nn

        # --- galaxies (Sersic)
        n_gal = 0 if self.coin(0.4) else int(self.logu(1, 30))
        for gi in range(n_gal):
            re_ = self.logu(2, 40) * (scale_px / 1000) if gi > 0 else self.logu(5, 0.25 * L)
            ns = self.u(0.5, 4)
            bn = 2 * ns - 1 / 3
            q = self.u(0.25, 1); th = self.u(0, math.pi)
            cy, cx = self.u(0, H), self.u(0, W)
            dy, dx = yy - cy, xx - cx
            u_ = dx * math.cos(th) + dy * math.sin(th); v_ = (-dx * math.sin(th) + dy * math.cos(th)) / q
            r = torch.sqrt(u_ ** 2 + v_ ** 2) + 0.5
            prof = torch.exp(-bn * ((r / re_) ** (1 / ns) - 1))
            amp = self.logu(noise_rel * 0.5, noise_rel * 300)
            col = self.colour((1.0, 0.9, 0.75), 0.15)
            T += (amp * prof.clamp(max=1e4))[None] * col.view(3, 1, 1)

        # ambiguous signal keeps only its large scales
        amb = big_blur(amb[None], 0.06 * L)[0]
        return T, amb

    def edge_band_field(self, H, W):
        """Gradients concentrated at the borders of the FINAL image (canvas), as in real stacks whose edges saw
        fewer or different sessions (e.g. bands at the top/bottom of a Witch Head stack): on 1-4 sides, an
        exponential falloff of 2-30% of the short side (log-uniform), modulated along the border, either sign, tinted.
        Returns (3,H,W) relative to sky."""
        yy, xx = self.grid(H, W)
        mn = float(min(H, W))
        E = torch.zeros(3, H, W, device=self.dev)
        sides = [s_ for s_ in range(4) if self.coin(0.5)] or [min(3, int(self.u(0, 4)))]
        for s_ in sides:
            d = (yy, H - 1 - yy, xx, W - 1 - xx)[s_] / mn
            along = xx / W if s_ < 2 else yy / H
            prof = torch.exp(-d / self.logu(0.02, 0.3))
            mod = 1 + self.u(0, 0.6) * torch.cos(2 * math.pi * self.u(0.3, 2.0) * along + self.u(0, 6.3))
            amp = self.logu(0.003, 0.08) * (1.0 if self.coin(0.75) else -1.0)
            col = self.colour((1.0, 0.8, 0.7) if self.coin(0.5) else (1.0, 1.0, 1.0), 0.3)
            E += (amp * prof * mod)[None] * col.view(3, 1, 1)
        return E

    # ------------------------------------------------------------------ gradients (camera frame)
    def session_gradient_params(self):
        """Random parameters of one session's background (start and end states)."""
        P = {}
        # polynomial up to degree 3 (coeffs relative to sky)
        lin = self.logu(0.005, 0.5)
        P['poly'] = [(lin * self.N(2), 0.4 * lin * self.N(3), 0.15 * lin * self.N(4) if self.coin(0.5) else torch.zeros(4, device=self.dev))
                     for _ in range(2)]
        P['poly_col'] = self.colour(SODIUM if self.coin(0.5) else AIRGLOW, 0.3)
        # LP domes
        P['domes'] = []
        for _ in range(int(self.u(0, 2.6))):
            ang = self.u(0, 2 * math.pi); dist = self.u(1.1, 4.0)
            P['domes'].append(dict(ang=ang, dang=self.N(1).item() * 0.3, dist=dist, L=self.u(0.4, 4.0),
                                   gam=self.u(0.6, 2.0), amp=self.logu(0.01, 1.5), damp=self.u(0.5, 1.5),
                                   col=self.colour(SODIUM if self.coin(0.5) else LED if self.coin(0.5) else MOON, 0.25)))
        # smooth random field (very low frequency) and haze (mid frequency, rarer)
        P['rf_amp'] = self.logu(0.002, 0.15) if self.coin(0.7) else 0.0
        P['rf_slope'] = self.u(3.8, 5.0)
        P['haze_amp'] = self.logu(0.005, 0.15) if self.coin(0.12) else 0.0
        # amp glow
        P['amp'] = None
        if self.coin(0.2):
            P['amp'] = dict(corner=int(self.u(0, 4)), L=self.u(0.05, 0.5), a=self.logu(0.005, 0.3), col=self.colour(AMP, 0.3))
        # vignetting residual (multiplicative), chromatic
        if self.coin(0.45):     # uncorrected (flat-less) vignetting: edges darker
            P['vig'] = (-self.u(0.05, 0.45), self.N(1).item() * 0.05, self.N(2) * 0.15, 1 + 0.15 * self.N(3))
        elif self.coin(0.6):    # flat-corrected residual (either sign)
            P['vig'] = (self.N(1).item() * 0.08, self.N(1).item() * 0.04, self.N(2) * 0.15, 1 + 0.15 * self.N(3))
        else:
            P['vig'] = None
        # dust donuts / reflection rings (multiplicative)
        P['rings'] = []
        for _ in range(int(self.u(0, 3)) if self.coin(0.35) else 0):
            P['rings'].append(dict(c=(self.u(-1, 1), self.u(-1, 1)), r=self.logu(0.03, 0.7), w=self.u(0.1, 0.4),
                                   a=self.N(1).item() * 0.02))
        return P

    def eval_gradient(self, P, t, u, v, aspect, rf, haze, sky_col):
        """Additive background (3,H,W) relative to sky, and multiplicative V (3,H,W), at session time t.
        u, v: camera coordinates (v in [-1,1] over the frame height, u in [-aspect, aspect])."""
        dev = self.dev
        G = torch.zeros(3, *u.shape, device=dev)
        (l0, q0, c0), (l1, q1, c1) = P['poly']
        l = (1 - t) * l0 + t * l1; q = (1 - t) * q0 + t * q1; c = (1 - t) * c0 + t * c1
        un, vn = u / max(aspect, 1), v / max(aspect, 1)
        poly = l[0] * un + l[1] * vn + q[0] * un * un + q[1] * un * vn + q[2] * vn * vn \
            + c[0] * un ** 3 + c[1] * un * un * vn + c[2] * un * vn * vn + c[3] * vn ** 3
        G += poly[None] * P['poly_col'].view(3, 1, 1)
        for d in P['domes']:
            ang = d['ang'] + t * d['dang']
            px, py = d['dist'] * math.cos(ang) * max(aspect, 1), d['dist'] * math.sin(ang) * max(aspect, 1)
            r = torch.sqrt((u - px) ** 2 + (v - py) ** 2)
            a = d['amp'] * (1 + (d['damp'] - 1) * t)
            prof = (1 + (r / d['L']) ** 2) ** (-d['gam'])
            r0 = d['dist'] * max(aspect, 1)
            prof = prof / (1 + (r0 / d['L']) ** 2) ** (-d['gam'])   # ~1 at frame centre
            G += (a * prof)[None] * d['col'].view(3, 1, 1)
        if P['rf_amp'] > 0:
            G += P['rf_amp'] * rf
        if P['haze_amp'] > 0:
            G += P['haze_amp'] * haze
        if P['amp'] is not None:
            a = P['amp']
            cx = aspect if a['corner'] % 2 else -aspect
            cy = 1.0 if a['corner'] // 2 else -1.0
            dist = torch.sqrt((u - cx) ** 2 + (v - cy) ** 2)
            G += (a['a'] * torch.exp(-dist / a['L']))[None] * a['col'].view(3, 1, 1)
        V = torch.ones(3, *u.shape, device=dev)
        if P['vig'] is not None:
            a2, a4, cen, chrom = P['vig']
            r2 = ((u - cen[0] * 0.3) ** 2 + (v - cen[1] * 0.3) ** 2) / (1 + aspect ** 2)
            V = V + (a2 * r2 + a4 * r2 * r2)[None] * chrom.view(3, 1, 1)
        for rg in P['rings']:
            r = torch.sqrt((u - rg['c'][0] * aspect) ** 2 + (v - rg['c'][1]) ** 2)
            prof = torch.exp(-0.5 * ((r - rg['r']) / (rg['w'] * rg['r'])) ** 2)
            V = V + rg['a'] * prof[None]
        return G, V

    # ------------------------------------------------------------------ one stack
    def user_crop(self, groups, aspect, x0, y0, bw, bh, H, W, G=128):
        """Pick a canvas window (canvas aspect W/H) fully inside the stack's covered area.
        Coverage needs >= q of the max frame count (q random: from pure union to a tighter crop).
        Returns (px per frame unit, centre x, centre y) in frame units."""
        step = max(bw, bh) / G
        gx = x0 + (np.arange(int(np.ceil(bw / step)) + 1) + 0.5) * step
        gy = y0 + (np.arange(int(np.ceil(bh / step)) + 1) + 0.5) * step
        X, Y = np.meshgrid(gx, gy)
        cov = np.zeros_like(X)
        for g in groups:
            c, s_ = math.cos(g['th']), math.sin(g['th'])
            u = c * (X - g['dx']) + s_ * (Y - g['dy']); v = -s_ * (X - g['dx']) + c * (Y - g['dy'])
            cov += g['n'] * ((np.abs(u) < aspect) & (np.abs(v) < 1))
        q = 0.0 if self.coin(0.5) else self.u(0.0, 0.5)
        m = cov > max(q * cov.max(), 1e-9)
        m = m & np.roll(m, 1, 0) & np.roll(m, -1, 0) & np.roll(m, 1, 1) & np.roll(m, -1, 1)   # 1-cell erosion
        m[0, :] = m[-1, :] = False; m[:, 0] = m[:, -1] = False
        I = np.pad(m.astype(np.int64).cumsum(0).cumsum(1), ((1, 0), (1, 0)))
        ny, nx = m.shape
        for hc in range(ny, 1, -1):
            wc = max(1, int(round(hc * W / H)))
            if wc > nx:
                continue
            S = I[hc:, wc:] - I[:-hc, wc:] - I[hc:, :-wc] + I[:-hc, :-wc]
            ok = np.argwhere(S == hc * wc)
            if len(ok):
                break
        else:
            return max(W / bw, H / bh), x0 + bw / 2, y0 + bh / 2
        # biggest-window sizes, then a random one of them, slightly zoomed in (users crop a bit more)
        r, c0 = ok[int(self.u(0, 1) * len(ok)) % len(ok)]
        z = self.u(1.0, 1.15)
        hf = hc * step / z
        cy = y0 + (r + hc / 2) * step + (self.u() - 0.5) * (hc * step - hf)
        cx = x0 + (c0 + wc / 2) * step + (self.u() - 0.5) * (wc * step - hf * W / H)
        return H / hf, cx, cy

    def sample_one(self, H, W):
        dev = self.dev
        # frame geometry in frame units: frame = [-aspect, aspect] x [-1, 1]
        portrait = self.coin(0.75)
        aspect = self.u(0.5, 0.75) if portrait else self.u(1.0, 1.8)
        r_ = self.u()
        n_sess = 1 if r_ < 0.3 else 2 if r_ < 0.65 else 3 if r_ < 0.85 else 4
        rot_mode = self.u()
        sessions = []
        for s in range(n_sess):
            base = (0.0, 0.0, 0.0) if s == 0 else (self.N(1).item() * self.logu(0.01, 0.25) * aspect,
                                                   self.N(1).item() * self.logu(0.01, 0.25),
                                                   0.0 if rot_mode < 0.7 else self.N(1).item() * (math.radians(3) if rot_mode < 0.9 else math.radians(35)))
            drift = (self.N(1).item() * self.logu(0.002, 0.08), self.N(1).item() * self.logu(0.002, 0.08),
                     0.0 if rot_mode < 0.75 else self.N(1).item() * math.radians(self.logu(0.2, 6)))
            n_grp = 1 + int(self.u(0, 1) ** 1.3 * 10)
            sky = self.logu(0.4, 2.5)
            frames = self.logu(10, 600)
            sessions.append(dict(base=base, drift=drift, n_grp=n_grp, sky=sky, frames=frames,
                                 P=self.session_gradient_params(),
                                 sky_col=self.colour((1.0, 1.0, 0.85) if self.coin(0.5) else (1.0, 0.85, 0.6), 0.2),
                                 dither=self.logu(0.0005, 0.02)))
        groups = []
        for si, S_ in enumerate(sessions):
            for gi in range(S_['n_grp']):
                t = (gi + 0.5) / S_['n_grp']
                dx = S_['base'][0] + S_['drift'][0] * (t - 0.5) + self.N(1).item() * S_['dither']
                dy = S_['base'][1] + S_['drift'][1] * (t - 0.5) + self.N(1).item() * S_['dither']
                th = S_['base'][2] + S_['drift'][2] * (t - 0.5)
                groups.append(dict(s=si, t=t, dx=dx, dy=dy, th=th, n=S_['frames'] / S_['n_grp'] * self.u(0.5, 1.5),
                                   ramp=self.logu(0.0003, 0.03 / max(1, S_['n_grp']) ** 0.5)))
        # bounding box of all footprints (frame units)
        cs = []
        for g in groups:
            for (a, b) in ((-aspect, -1), (aspect, -1), (aspect, 1), (-aspect, 1)):
                cs.append((g['dx'] + a * math.cos(g['th']) - b * math.sin(g['th']),
                           g['dy'] + a * math.sin(g['th']) + b * math.cos(g['th'])))
        xs = [c[0] for c in cs]; ys = [c[1] for c in cs]
        bw, bh = max(xs) - min(xs), max(ys) - min(ys)
        # user crop: users only run BGE on frames where every corner has data, so the canvas is a
        # random rectangle (canvas aspect) inside the covered area. Steps between sessions stay inside.
        scale, cx0, cy0 = self.user_crop(groups, aspect, min(xs), min(ys), bw, bh, H, W)
        yy, xx = self.grid(H, W)
        X = (xx - W / 2 + 0.5) / scale + cx0     # frame-unit coordinates of each canvas pixel
        Y = (yy - H / 2 + 0.5) / scale + cy0
        scale_px = scale                         # px per frame half-height

        self.cur_noise = self.logu(0.002, 0.03)  # stack noise relative to sky (sets amplitude choices)
        T, amb = self.content(H, W, scale_px)

        # shared random fields for the session gradients (in camera coords ~ we generate on canvas grid
        # and the low frequency makes the camera/sky distinction irrelevant for rf; haze moves with t)
        rf = lowres_fractal(1, H, W, torch.tensor([sessions[0]['P']['rf_slope']], device=dev), dev, self.gen, C=3, maxn=256)[0]
        # mostly one luminance pattern with one colour (real LP colour varies slowly); small chroma wobble
        rf = rf[1:2] * self.colour((1.0, 0.95, 0.85), 0.2).view(3, 1, 1) + 0.12 * (rf - rf.mean(0, keepdim=True))
        haze_cache = {}

        num = torch.zeros(3, H, W, device=dev)
        bgn = torch.zeros(3, H, W, device=dev)
        den = torch.zeros(1, H, W, device=dev)
        var = torch.zeros(3, H, W, device=dev)
        Vn = torch.zeros(3, H, W, device=dev)
        edge_defect = self.coin(0.3)
        ed_w = self.u(1, 5) / scale_px
        ed_a = self.N(1).item() * 0.03
        read_var = self.logu(0.05, 0.6)   # relative to sky per frame
        for g in groups:
            S_ = sessions[g['s']]
            c, s = math.cos(-g['th']), math.sin(-g['th'])
            u = (X - g['dx']) * c - (Y - g['dy']) * s       # camera coords of each canvas pixel
            v = (X - g['dx']) * s + (Y - g['dy']) * c
            w = g['ramp']
            M = ramp(aspect - u.abs(), 2 * w + 1.0 / scale_px) * ramp(1 - v.abs(), 2 * w + 1.0 / scale_px)
            if not (M > 0).any():
                continue
            if g['s'] not in haze_cache and S_['P']['haze_amp'] > 0:
                haze_cache[g['s']] = lowres_fractal(1, H, W, torch.tensor([self.u(2.8, 3.4)], device=dev), dev, self.gen, C=1, maxn=384)[0]
            haze = haze_cache.get(g['s'], None)
            G, V = self.eval_gradient(S_['P'], g['t'], u, v, aspect, rf, haze, S_['sky_col'])
            sky = S_['sky'] * S_['sky_col'].view(3, 1, 1)
            Bg = V * sky + G * S_['sky']
            if edge_defect:
                bd = torch.minimum(aspect - u.abs(), 1 - v.abs())
                Bg = Bg + (ed_a * S_['sky'] * (bd < ed_w).float())[None]
            # additive normalisation: match the frame's mean background to session 0's sky
            m = (Bg * M).sum(dim=(1, 2)) / M.sum().clamp(min=1)
            o = sessions[0]['sky'] * sessions[0]['sky_col'] - m + 0.01 * self.N(3) * S_['sky']
            Bg = Bg + o.view(3, 1, 1)
            n = g['n'] * M
            num += n * (V * T + Bg)
            bgn += n * Bg
            Vn += n * V
            den += n
            pv = (read_var + V * sky + V * T.clamp(min=0)) * S_['sky']   # per-frame variance (sky units^2 * sky)
            var += n * pv
        valid = (den > 1e-3).float()
        dd = den.clamp(min=1e-3)
        # outliers that rejection cannot remove where few frames overlap (trails, hot pixels)
        if self.coin(0.35):
            out_ = torch.zeros(1, H, W, device=dev)
            for _ in range(int(self.u(1, 6))):
                ang = self.u(0, math.pi); c0y, c0x = self.u(0, H), self.u(0, W)
                dist = ((xx - c0x) * math.sin(ang) - (yy - c0y) * math.cos(ang)).abs()
                out_ += self.logu(0.05, 3.0) * torch.exp(-0.5 * (dist / self.u(0.6, 1.5)) ** 2)[None]
            hp_ = (torch.rand(1, H, W, device=dev, generator=self.gen) < self.logu(1e-5, 3e-4)).float() * self.logu(0.5, 20)
            out_ = out_ + hp_
            lowcov = (den < self.u(3, 25)).float()       # rejection works where many frames overlap
            num = num + lowcov * out_ * 1.0               # one frame's worth of outlier
        self._last_outliers = None
        stack = num / dd * valid
        bg = bgn / dd * valid
        if self.edge_bands > 0 and self.coin(self.edge_bands):
            eb = self.edge_band_field(H, W) * sessions[0]['sky'] * valid
            stack = stack + eb; bg = bg + eb
        Vbar = Vn / dd
        # noise: per-frame relative noise so that a single session-0 frame has sigma_1, stack sigma = sigma_1 / sqrt(N)
        sig1 = self.cur_noise * math.sqrt(sum(g['n'] for g in groups))  # per-frame sigma rel. to sky so stack core ~ cur_noise
        std = sig1 * torch.sqrt(var / sessions[0]['sky']) / dd * valid
        eps = torch.randn(1, 3, H, W, device=dev, generator=self.gen)
        cs_ = self.u(0.4, 1.0)                    # correlation (debayer/registration interpolation)
        eps = gauss_blur(eps, cs_)
        eps = eps / eps.std()
        # OSC: partially correlated noise between channels (debayering)
        mix = self.u(0.0, 0.4)
        eps = (1 - mix) * eps + mix * eps.mean(1, keepdim=True)
        eps = eps / eps.std()
        stack = stack + eps[0] * std
        # what we call "signal" is V*T; amb is the ambiguous part of it
        amb = amb * Vbar * valid
        return stack, bg, amb, valid, den

    def sample(self, B, H, W):
        """Batch of B stacks of HxW, converted to 'data units' (median sky ~ 0.01..0.15, clip at 1)."""
        imgs, bgs, ambs, vals, covs = [], [], [], [], []
        for _ in range(B):
            for _try in range(10):
                st, bg, amb, val, den = self.sample_one(H, W)
                if torch.isfinite(st).all() and torch.isfinite(bg).all() and torch.isfinite(amb).all() and val.mean() > 0.3:
                    break
            # data units: per-channel scale (white balance / SPCC) and pedestal
            lvl = self.logu(0.01, 0.15)
            wb = torch.exp(0.25 * self.N(3)).view(3, 1, 1) if self.coin(0.7) else torch.ones(3, 1, 1, device=self.dev)
            ped = self.logu(1e-4, 0.03) * torch.exp(0.2 * self.N(3)).view(3, 1, 1) if self.coin(0.6) else 0.0
            k = lvl * wb
            st = st * k + ped * val; bg = bg * k + ped * val; amb = amb * k
            st = st.clamp(max=1.0) * val
            if self.coin(0.15):   # mono
                st = st.mean(0, keepdim=True).expand(3, -1, -1).clone()
                bg = bg.mean(0, keepdim=True).expand(3, -1, -1).clone()
                amb = amb.mean(0, keepdim=True).expand(3, -1, -1).clone()
            imgs.append(st); bgs.append(bg); ambs.append(amb); vals.append(val); covs.append(den)
        return dict(img=torch.stack(imgs), bg=torch.stack(bgs), amb=torch.stack(ambs),
                    valid=torch.stack(vals), cov=torch.stack(covs))
