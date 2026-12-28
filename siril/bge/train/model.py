"""Stage-A network: binned features (whole image) -> smooth background (3 ch), FiLM-conditioned.

U-Net with GroupNorm residual blocks, bilinear upsampling (no transposed convs), a global
context path (multi-head self-attention over the bottleneck tokens + global pooling) so the
prediction of every block sees the whole frame.
"""
import math
import torch
import torch.nn as nn
import torch.nn.functional as F


class CondEmbed(nn.Module):
    def __init__(self, n_in, d=128):
        super().__init__()
        self.net = nn.Sequential(nn.Linear(n_in, d), nn.SiLU(), nn.Linear(d, d), nn.SiLU())

    def forward(self, c):
        return self.net(c)


class ResBlock(nn.Module):
    def __init__(self, cin, cout, d):
        super().__init__()
        self.n1 = nn.GroupNorm(min(8, cin), cin)
        self.c1 = nn.Conv2d(cin, cout, 3, padding=1, padding_mode='replicate')
        self.n2 = nn.GroupNorm(min(8, cout), cout)
        self.c2 = nn.Conv2d(cout, cout, 3, padding=1, padding_mode='replicate')
        self.film = nn.Linear(d, 2 * cout)
        self.skip = nn.Conv2d(cin, cout, 1) if cin != cout else nn.Identity()
        nn.init.zeros_(self.c2.weight); nn.init.zeros_(self.c2.bias)
        nn.init.zeros_(self.film.weight); nn.init.zeros_(self.film.bias)

    def forward(self, x, e):
        h = self.c1(F.silu(self.n1(x)))
        g, b = self.film(e).chunk(2, dim=1)
        h = self.n2(h) * (1 + g[:, :, None, None]) + b[:, :, None, None]
        h = self.c2(F.silu(h))
        return self.skip(x) + h


class Attn(nn.Module):
    def __init__(self, c, heads=4):
        super().__init__()
        self.n = nn.GroupNorm(8, c)
        self.qkv = nn.Conv2d(c, 3 * c, 1)
        self.o = nn.Conv2d(c, c, 1)
        self.h = heads
        nn.init.zeros_(self.o.weight); nn.init.zeros_(self.o.bias)

    def forward(self, x):
        B, C, H, W = x.shape
        q, k, v = self.qkv(self.n(x)).reshape(B, 3, self.h, C // self.h, H * W).unbind(1)
        a = torch.softmax(torch.einsum('bhci,bhcj->bhij', q, k) / math.sqrt(C // self.h), -1)
        y = torch.einsum('bhij,bhcj->bhci', a, v).reshape(B, C, H, W)
        return x + self.o(y)


class BGNet(nn.Module):
    def __init__(self, n_in=6, n_cond=2, ch=(32, 64, 96, 128, 192, 256), n_out=3, d=128):
        super().__init__()
        self.ch = ch
        self.emb = CondEmbed(n_cond, d)
        self.stem = nn.Conv2d(n_in, ch[0], 3, padding=1, padding_mode='replicate')
        self.enc = nn.ModuleList()
        self.down = nn.ModuleList()
        for i, c in enumerate(ch):
            cin = ch[i - 1] if i > 0 else ch[0]
            self.enc.append(nn.ModuleList([ResBlock(cin, c, d), ResBlock(c, c, d)]))
            if i < len(ch) - 1:
                self.down.append(nn.Conv2d(c, c, 3, stride=2, padding=1, padding_mode='replicate'))
        cb = ch[-1]
        self.attn1 = Attn(cb)
        self.mid = ResBlock(cb, cb, d)
        self.attn2 = Attn(cb)
        self.gpool = nn.Linear(cb, d)
        self.dec = nn.ModuleList()
        for i in range(len(ch) - 2, -1, -1):
            self.dec.append(nn.ModuleList([ResBlock(ch[i + 1] + ch[i], ch[i], d), ResBlock(ch[i], ch[i], d)]))
        self.head = nn.Sequential(nn.GroupNorm(8, ch[0]), nn.SiLU(), nn.Conv2d(ch[0], n_out, 3, padding=1, padding_mode='replicate'))

    @property
    def mult(self):
        return 2 ** (len(self.ch) - 1)

    def forward(self, x, c):
        e = self.emb(c)
        h = self.stem(x)
        skips = []
        for i, (b1, b2) in enumerate(self.enc):
            h = b2(b1(h, e), e)
            if i < len(self.enc) - 1:
                skips.append(h)
                h = self.down[i](h)
        h = self.attn1(h)
        e2 = e + self.gpool(h.mean(dim=(2, 3)))       # global context into every later FiLM
        h = self.mid(h, e2)
        h = self.attn2(h)
        for (b1, b2) in self.dec:
            s = skips.pop()
            h = F.interpolate(h, size=s.shape[-2:], mode='bilinear', align_corners=False)
            h = b2(b1(torch.cat([h, s], 1), e2), e2)
        return self.head(h)


def pad_to(x, m):
    """Replicate-pad (B,C,h,w) to multiples of m. Returns padded, (h, w)."""
    h, w = x.shape[-2:]
    H, W = -(-h // m) * m, -(-w // m) * m
    if (H, W) == (h, w):
        return x, (h, w)
    return F.pad(x, (0, W - w, 0, H - h), mode='replicate'), (h, w)


if __name__ == '__main__':
    m = BGNet()
    print(sum(p.numel() for p in m.parameters()) / 1e6, 'M params')
    x = torch.randn(2, 6, 512, 352); c = torch.randn(2, 2)
    print(m(x, c).shape)

