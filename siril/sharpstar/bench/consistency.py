"""Preview consistency: does the plugin's preview (crop + 64 px context, full-image norm/guard
parameters) equal the same region of the full-image result?

    ./py bench/consistency.py runs/v3/best.pt [strength ...]       (default 0.6 1.0)
    MODE=crop ./py bench/consistency.py ...    measures the old crop + context preview instead

Differences are measured in the normalised display domain (median -> 0.2, identity for stretched
data), where 0.01 is about 2.5 grey levels of 255. Per image: the worst of several preview positions
(centre, brightest region, and three fixed off-grid positions). Target: max < 0.02."""
import os, sys
import numpy as np, torch
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..'))
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..', 'train'))
from model import SharpUNet
from eirinsharpstar.core import sharpen, norm_params, guard_params, looks_linear, mtf

PREV, MARGIN = 320, 64
TTA = int(os.environ.get('TTA', '1'))
MODE = os.environ.get('MODE', 'region')


def load(ck):
    d = torch.load(ck, map_location='cuda')
    m = SharpUNet(ch=tuple(d['ch']), cond_in=d.get('cond_in', 1)).cuda().eval()
    m.load_state_dict(d['model'])

    @torch.no_grad()
    def run(b, s):
        t = torch.from_numpy(np.ascontiguousarray(b)).cuda()
        with torch.autocast('cuda', dtype=torch.bfloat16):
            sv = torch.tensor(list(s) + [0.0] * 4, device='cuda')[:m.cond_in]
            o = m(t, sv[None].expand(t.shape[0], -1)).float()
        return o.clamp(0, 1).cpu().numpy()
    return run


def positions(x):
    H, W = x.shape[1:]
    L = x.mean(0)
    k = 64
    b = L[:H // k * k, :W // k * k].reshape(H // k, k, W // k, k).mean((1, 3))
    by, bx = np.unravel_index(b.argmax(), b.shape)
    cand = [(H // 2, W // 2), (by * k + k // 2, bx * k + k // 2), (237, 301), (611, 173), (430, 777)]
    out = []
    for cy, cx in cand:
        y0 = int(np.clip(cy - PREV // 2, 0, H - PREV)); x0 = int(np.clip(cx - PREV // 2, 0, W - PREV))
        out.append((y0, x0))
    return out


def measure(run, x, st, mode='region'):
    norm = norm_params(x); gp = guard_params(x, norm); lin = looks_linear(x)
    full = sharpen(x, run, st, norm=norm, linear=lin, tta=TTA)
    disp = lambda v: np.stack([mtf(m, np.clip(c, 0, 1)) for m, c in zip(norm, v)])
    fd = disp(full)
    worst = (0.0, 0.0)
    for y0, x0 in positions(x):
        if mode == 'region':    # v0.3.1+ plugin: same tiles as the full image
            pv = sharpen(x, run, st, norm=norm, linear=lin, guard=gp, tta=TTA, region=(y0, y0 + PREV, x0, x0 + PREV))
        else:                   # v0.3.0 plugin: crop + 64 px context
            cy, cx = max(0, y0 - MARGIN), max(0, x0 - MARGIN)
            ctx = x[:, cy:y0 + PREV + MARGIN, cx:x0 + PREV + MARGIN]
            pv = sharpen(ctx, run, st, norm=norm, linear=lin, guard=gp, tta=TTA)
            pv = pv[:, y0 - cy:y0 - cy + PREV, x0 - cx:x0 - cx + PREV]
        d = np.abs(disp(pv) - fd[:, y0:y0 + PREV, x0:x0 + PREV])
        worst = max(worst[0], float(d.max())), max(worst[1], float(np.percentile(d, 99.9)))
    return worst


if __name__ == '__main__':
    import glob
    run = load(sys.argv[1])
    strengths = [tuple(float(v) for v in s.split(':')) for s in (sys.argv[2:] or ['0.6', '1.0'])]
    rows = []
    for f in sorted(glob.glob('data_cache/bench/*.npy')):
        name = os.path.basename(f)[:-4]
        x = np.load(f)
        for st in strengths:
            mx, p = measure(run, x, st, MODE)
            rows.append((name, st, mx, p))
            print(f'{name:14s} s={st[0]:.1f} max {mx:.4f}  p99.9 {p:.4f}', flush=True)
    for st in strengths:
        r = [v for v in rows if v[1] == st]
        print(f'SUMMARY s={st[0]:.1f}: worst max {max(v[2] for v in r):.4f}  mean max {np.mean([v[2] for v in r]):.4f}'
              f'  worst p99.9 {max(v[3] for v in r):.4f}')
