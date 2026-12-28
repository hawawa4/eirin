"""Strength-conditioned residual U-Net for star sharpening (single channel)."""
import torch
import torch.nn as nn
import torch.nn.functional as F


class ResBlock(nn.Module):
    def __init__(self, c, cond_dim=16):
        super().__init__()
        self.norm = nn.GroupNorm(8, c)
        self.c1 = nn.Conv2d(c, c, 3, padding=1)
        self.c2 = nn.Conv2d(c, c, 3, padding=1)
        nn.init.zeros_(self.c2.weight); nn.init.zeros_(self.c2.bias)   # block starts as identity
        self.film = nn.Linear(cond_dim, 2 * c)
        nn.init.zeros_(self.film.weight); nn.init.zeros_(self.film.bias)

    def forward(self, x, e):
        h = F.silu(self.c1(F.silu(self.norm(x))))
        g, b = self.film(e).chunk(2, dim=1)
        h = h * (1 + g[:, :, None, None]) + b[:, :, None, None]
        return x + self.c2(F.silu(h))


class Stage(nn.Module):
    def __init__(self, cin, cout, n=2, cond_dim=16):
        super().__init__()
        self.inp = nn.Conv2d(cin, cout, 3, padding=1)
        self.blocks = nn.ModuleList([ResBlock(cout, cond_dim) for _ in range(n)])

    def forward(self, x, e):
        x = self.inp(x)
        for b in self.blocks:
            x = b(x, e)
        return x


class SharpUNet(nn.Module):
    def __init__(self, ch=(48, 96, 160, 256), nblocks=2, cond_dim=16, unshuffle=2, cond_in=1):
        super().__init__()
        self.us = unshuffle
        self.cond_in = cond_in
        self.cond = nn.Sequential(nn.Linear(cond_in, cond_dim), nn.SiLU(), nn.Linear(cond_dim, cond_dim))
        self.enc = nn.ModuleList()
        # stem and head run in fp32 (input precision matters on linear data)
        self.stem = nn.Conv2d(unshuffle ** 2 + cond_in, ch[0], 3, padding=1)
        cin = ch[0]
        for c in ch:
            self.enc.append(Stage(cin, c, nblocks, cond_dim)); cin = c
        self.down = nn.ModuleList([nn.Conv2d(ch[i], ch[i], 2, stride=2) for i in range(len(ch) - 1)])
        self.mid = Stage(ch[-1], ch[-1], nblocks, cond_dim)
        self.up = nn.ModuleList()
        self.dec = nn.ModuleList()
        for i in range(len(ch) - 1, 0, -1):
            # bilinear upsampling + conv (no transposed conv -> no checkerboard artefacts)
            self.up.append(nn.Conv2d(ch[i], ch[i - 1], 3, padding=1))
            self.dec.append(Stage(2 * ch[i - 1], ch[i - 1], nblocks, cond_dim))
        # full-resolution fp32 head: features upsampled bilinearly + the input itself
        self.head0 = nn.Conv2d(ch[0], 16, 1)
        self.head1 = nn.Conv2d(16 + 1, 24, 3, padding=1)
        self.out = nn.Conv2d(24, 1, 3, padding=1)
        nn.init.zeros_(self.out.weight); nn.init.zeros_(self.out.bias)
        self.factor = 2 ** (len(ch) - 1) * unshuffle

    def forward(self, x, s):
        """x: (B,1,H,W) in [0,1] (H,W multiple of self.factor); s: (B,) or (B,cond_in) strengths in [0,1]."""
        s = s.reshape(x.shape[0], self.cond_in).float()
        e = self.cond(s)
        xu = F.pixel_unshuffle(x, self.us) if self.us > 1 else x
        h = torch.cat([xu.float(), s[:, :, None, None].expand(-1, -1, xu.shape[2], xu.shape[3])], 1)
        with torch.autocast(x.device.type, enabled=False):
            h = self.stem(h.float())
        skips = []
        for i, st in enumerate(self.enc):
            h = st(h, e)
            if i < len(self.down):
                skips.append(h)
                h = self.down[i](h)
        h = self.mid(h, e)
        for up, dec in zip(self.up, self.dec):
            h = up(F.interpolate(h, scale_factor=2, mode='bilinear', align_corners=False))
            h = dec(torch.cat([h, skips.pop()], 1), e)
        with torch.autocast(x.device.type, enabled=False):
            h = self.head0(h.float())
            if self.us > 1:
                h = F.interpolate(h, scale_factor=self.us, mode='bilinear', align_corners=False)
            h = F.silu(self.head1(torch.cat([h, x.float()], 1)))
            r = self.out(h)
        return x + r
