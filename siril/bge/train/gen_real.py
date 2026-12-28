"""Generate stage-A 'real pair' shards: REAL stack windows (cropped so every corner has data) with and
without an injected simulated background G (session gradients, coverage steps, vignetting...).
There is no ground truth for the real sky, so training uses invariance:
    B(I + G) - B(I) = G   (offset-invariant)
which teaches the model to separate gradients from real star fields / nebula / dust texture.

    ./py train/gen_real.py OUTDIR N_SHARDS [--per 12] [--seed 0] [--start 0] [--threads 4]
Shard: k, feat0/feat1 (n,6,h,w) fp16, cond0_0/cond0_1 (n,), m0/m1 (n,3), S0/S1 (n,),
       g (n,3,h,w) fp16 = G_bin / S0, vb (n,h,w)
Benchmark stacks (bench/real_eval.py BENCH) are excluded (held out).
"""
import argparse, glob, os, sys, time
import numpy as np
import torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'train')); sys.path.insert(0, os.path.join(R, 'bench'))
from sim import StackSim, lowres_fractal, HA, OIII, REFL
from eirinbge.io import load
from eirinbge.prep import features_torch, block_mean_torch, valid_mask_np
from eirinbge.pipeline import needs_crop, coverage_crop
from real_eval import BENCH

SHAPES = [(448, 256), (512, 288), (480, 320), (384, 384), (512, 352), (416, 288), (352, 256)]


def object_name(path):
    """'PROCESSED_M_86_____918x20sec_...' -> 'M_86' (tokens before the exposure token)."""
    import re
    b = os.path.basename(path).upper()
    for pre in ('PROCESSED_', 'CROPPED_', 'CROPPED', 'CROP_', 'STACKED_'):
        b = b.replace(pre, '')
    t = b.split('_')
    out = []
    for tok in t:
        if re.match(r'^\d+X', tok, re.I) or tok.startswith('STACK'):
            break
        if tok:
            out.append(tok.upper())
    return '_'.join(out)


def stack_list(split='train'):
    """Stacks of objects not in the benchmark (held out by OBJECT); every 12th object is 'val'."""
    held = {object_name(p) for p in BENCH.values()}
    fs = sorted(glob.glob(os.path.join(R, 'data_cache', 'stacks', '**', '*.fit*'), recursive=True))
    fs = [f for f in fs if object_name(f) not in held]
    objs = sorted({object_name(f) for f in fs})
    val_objs = {o for i, o in enumerate(objs) if i % 12 == 5}
    return [f for f in fs if (object_name(f) in val_objs) == (split == 'val')]


def prepare(path):
    """Load, require linear, crop so every corner has data. Returns (3,H,W) float32 or None."""
    try:
        x, _ = load(path)
    except Exception as e:
        print('load fail', path, e); return None
    if x.shape[0] == 1:
        x = np.repeat(x, 3, 0)
    x = np.where(np.isfinite(x), x, 0).astype(np.float32)
    v = valid_mask_np(x)
    if v.mean() < 0.2:
        return None
    if float(np.median(x[:, v])) > 0.25:          # stretched / non-linear: skip
        return None
    if needs_crop(v):
        y0, x0, h, w = coverage_crop(x, v, max_noise=1e9)
        x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
    return x


def inject_object(rng, gen, C, H, W, sig, dev='cpu', kind=None, big=False):
    """A synthetic extended object S (3,H,W) that must be KEPT: a spiral/elliptical galaxy (bulge + disk with
    arms, clumps, dust lane) or a structured emission/reflection nebula. Amplitudes in units of the
    per-pixel noise sig, faint outskirts reach well below it (visible only after binning).
    big: large, faint objects (galaxy disks / nebulae filling much of the frame, like M31, M33 or a nebula field),
    the case where the model is most tempted to call real signal "background"."""
    u = lambda a=0.0, b=1.0: float(rng.uniform(a, b))
    lu = lambda a, b: float(np.exp(rng.uniform(np.log(a), np.log(b))))
    L = max(H, W)
    yy = torch.arange(H, dtype=torch.float32)[:, None]; xx = torch.arange(W, dtype=torch.float32)[None, :]
    frac = lambda slope, mx=384: lowres_fractal(1, H, W, torch.tensor([slope]), dev, gen, maxn=mx)[0, 0]
    if (rng.random() < 0.65) if kind is None else kind == 'gal':   # galaxy
        cy, cx = u(0.2, 0.8) * H, u(0.2, 0.8) * W
        th = u(0, np.pi); q = u(0.2, 1.0)
        dy, dx = yy - cy, xx - cx
        a_ = dx * np.cos(th) + dy * np.sin(th); b_ = (-dx * np.sin(th) + dy * np.cos(th)) / q
        r = torch.sqrt(a_ ** 2 + b_ ** 2) + 0.5
        hd = (lu(0.08, 0.25) if big else lu(0.025, 0.12)) * L                              # disk scale length: visible disk up to ~0.8 L across
        disk = torch.exp(-r / hd)
        if rng.random() < 0.75:                               # spiral arms (log spiral) + star-forming clumps
            phi = torch.atan2(b_, a_)
            m = 2 if rng.random() < 0.7 else int(rng.integers(1, 5))
            pitch = u(0.15, 0.5)
            arm = torch.cos(m * (phi - torch.log(r / hd + 0.3) / np.tan(pitch)) + u(0, 6.3))
            amp_arm = u(0.2, 0.7)
            disk = disk * (1 + amp_arm * arm) * torch.exp(u(0.1, 0.6) * frac(u(1.6, 2.4), 768))
        reb = hd * u(0.08, 0.5); n = u(1.5, 4.0); bn = 2 * n - 1 / 3
        bulge = torch.exp(-bn * ((r / reb) ** (1 / n) - 1)).clamp(max=1e3)
        bulge = bulge / bulge.max() * u(0.2, 6.0)
        S = disk[None] * torch.tensor([0.85, 0.9, 1.0]).view(3, 1, 1) * float(np.exp(rng.normal(0, 0.1))) \
            + bulge[None] * torch.tensor([1.0, 0.85, 0.65]).view(3, 1, 1)
        if q < 0.5 and rng.random() < 0.6:                    # dust lane along the major axis
            lane = 1 - u(0.3, 0.9) * torch.exp(-((b_ * q - u(-0.3, 0.3) * hd * q) / (u(0.05, 0.2) * hd)) ** 2) \
                * torch.exp(-r / (4 * hd))
            S = S * lane[None]
        I0 = (lu(0.3, 20.0) if big else lu(0.3, 60.0)) * sig                              # disk central brightness
        return S * I0
    # nebula: lognormal fractal clouds or filaments under a soft envelope
    size = (lu(0.25, 0.7) if big else lu(0.08, 0.45)) * L
    cy, cx = u(0.1, 0.9) * H, u(0.1, 0.9) * W
    env = torch.exp(-0.5 * (((yy - cy) / size) ** 2 + ((xx - cx) / (size * u(0.5, 2))) ** 2))
    f = frac(u(2.2, 3.0), 1024)
    if rng.random() < 0.7:
        neb = torch.exp(u(0.6, 1.8) * f) * env
    else:
        f = f / (f.std() + 1e-8)
        neb = (torch.exp(-(f / u(0.08, 0.3)) ** 2) * 1.5 + torch.exp(0.8 * f) * 0.2) * env
    neb = neb / (neb.max() + 1e-9)
    ck = rng.random()
    col = HA if ck < 0.5 else OIII if ck < 0.65 else REFL if ck < 0.9 else (1.0, 0.6, 0.55)
    col = torch.tensor(col) * torch.from_numpy(np.exp(rng.normal(0, 0.15, 3))).float()
    return neb[None] * col.view(3, 1, 1) * (lu(1.0, 15.0) if big else lu(0.5, 40.0)) * sig


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('out'); ap.add_argument('n', type=int)
    ap.add_argument('--per', type=int, default=12); ap.add_argument('--seed', type=int, default=0)
    ap.add_argument('--start', type=int, default=0); ap.add_argument('--threads', type=int, default=4)
    ap.add_argument('--split', default='train')
    ap.add_argument('--gentle', action='store_true',
                    help='inject only large-scale gradients + steps (no haze / dust rings): blob-like injections '
                         'teach the model that real faint nebulosity is background')
    ap.add_argument('--objects', type=float, default=0.0,
                    help='probability per window of adding a synthetic galaxy/nebula S to the gradient image: '
                         'B(I+G+S) - B(I) = G teaches the model to KEEP extended objects')
    ap.add_argument('--big', type=float, default=0.0,
                    help='share of injected objects that are large and faint (frame-filling galaxies / nebulae)')
    ap.add_argument('--neb', type=float, default=None,
                    help='share of injected objects that are nebulae (default: 0.35, decided inside inject_object)')
    ap.add_argument('--rf_slope', default=None, help='lo,hi slope of the smooth random background field '
                    '(sim default 3.8,5.0; steeper = smoother, as gen_data.py --rf_slope)')
    ap.add_argument('--edge_bands', type=float, default=0.0, help='probability per window of gradient bands at the '
                    'borders (sim.edge_band_field), for the large-nebula model')
    ap.add_argument('--graxpert', action='store_true', help='second-stage pairs: both images go through GraXpert '
                    '(smoothing 0.5) first; target = GX(I+G+S) - GX(I) - S (what GraXpert left of G, objects kept)')
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    if a.graxpert:
        sys.path.insert(0, os.path.join(R, 'baselines'))
        from graxpert_bge import graxpert_bge

        def gx(t, v):                              # (1,3,H,W) tensor, valid (H,W) -> GraXpert result, invalid = 0
            x_ = t[0].numpy(); med = np.median(x_[:, v], axis=1)[:, None, None]
            g_ = graxpert_bge(np.where(v[None], x_, med).astype(np.float32), smoothing=0.5)[0]
            return torch.from_numpy(np.where(v[None], g_, 0).astype(np.float32))[None]
    torch.set_num_threads(a.threads)
    rng = np.random.default_rng(a.seed)
    sim = StackSim('cpu', seed=a.seed + 77)
    sim.edge_bands = a.edge_bands
    rf = tuple(float(t) for t in a.rf_slope.split(',')) if a.rf_slope else None
    if a.gentle or rf:
        orig = sim.session_gradient_params

        def gentle():
            P = orig()
            if a.gentle:
                P['haze_amp'] = 0.0
                P['rings'] = []
            if rf:
                P['rf_slope'] = sim.u(*rf)
            return P
        sim.session_gradient_params = gentle
    files = stack_list(a.split)
    print(len(files), a.split, 'stacks (benchmark held out)', flush=True)
    for si in range(a.start, a.start + a.n):
        fn = os.path.join(a.out, f'shard_{si:05d}.npz')
        if os.path.exists(fn):
            continue
        t0 = time.time()
        x = None
        while x is None:
            path = files[rng.integers(len(files))]
            x = prepare(path)
            if x is not None and min(x.shape[1:]) < 600:
                x = None
        C, Hc, Wc = x.shape
        h, w = SHAPES[rng.integers(len(SHAPES))]
        if (Hc > Wc) != (h > w):
            h, w = w, h
        kmax = min(Hc // h, Wc // w)
        if kmax < 1:
            continue
        out = {key: [] for key in ('feat0', 'feat1', 'cond0_0', 'cond0_1', 'm0', 'm1', 'S0', 'S1', 'g', 'vb')}
        k = int(rng.integers(max(1, (kmax + 1) // 2), kmax + 1))
        for j in range(a.per):
            y0 = int(rng.integers(0, Hc - h * k + 1)); x0 = int(rng.integers(0, Wc - w * k + 1))
            I = x[:, y0:y0 + h * k, x0:x0 + w * k]
            v = valid_mask_np(I)
            sky = float(np.median(I[:, v])) if v.any() else 0.0
            if sky <= 0:
                continue
            with torch.no_grad():
                d = sim.sample(1, h * k, w * k)
                bg = d['bg'][0]; sv = d['valid'][0, 0] > 0
                rel = bg / bg[:, sv].median(dim=1).values.view(3, 1, 1)
                level = sky * float(np.exp(rng.uniform(np.log(0.05), np.log(1.5))))
                G = ((rel - 1) * level * sv).float()
                It = torch.from_numpy(I)[None]
                Ig = It + G[None]
                Ssum = torch.zeros_like(It)
                if a.objects > 0 and rng.random() < a.objects:
                    dd = np.diff(I[:, ::4, :], axis=2)
                    sig = float(np.median(np.abs(dd - np.median(dd))) * 1.4826 / np.sqrt(2))
                    for _ in range(1 if rng.random() < 0.7 else 2):
                        big = rng.random() < a.big
                        kind = None if a.neb is None else ('neb' if rng.random() < a.neb else 'gal')
                        So = inject_object(rng, sim.gen, C, h * k, w * k, sig, kind=kind, big=big)[None]
                        Ig = Ig + So; Ssum = Ssum + So
                Ig = Ig * torch.from_numpy(v)[None, None]
                if a.graxpert:
                    vv = v & (sv.numpy() if hasattr(sv, 'numpy') else sv)
                    It, Ig = gx(It, v), gx(Ig, vv)
                    G = ((Ig - It - Ssum)[0] * torch.from_numpy(vv)[None]).float()
                f0, c0, m0, S0, vb0 = features_torch(It, k, torch.zeros(1))
                f1, c1, m1, S1, vb1 = features_torch(Ig, k, torch.zeros(1))
                vt = torch.from_numpy(v)[None, None] & sv[None, None]
                gb = block_mean_torch(G[None], vt, k) / S0.view(-1, 1, 1, 1)
            out['feat0'].append(f0[0].half().numpy()); out['feat1'].append(f1[0].half().numpy())
            out['cond0_0'].append(float(c0[0, 0])); out['cond0_1'].append(float(c1[0, 0]))
            out['m0'].append(m0[0].numpy()); out['m1'].append(m1[0].numpy())
            out['S0'].append(float(S0[0])); out['S1'].append(float(S1[0]))
            out['g'].append(gb[0].clamp(-6e4, 6e4).half().numpy())
            out['vb'].append((vb0[0] & vb1[0]).numpy())
        if not out['g']:
            continue
        np.savez_compressed(fn + '.tmp.npz', k=k, **{key: np.stack(v_) for key, v_ in out.items()})
        os.replace(fn + '.tmp.npz', fn)
        print(f'shard {si} {os.path.basename(path)} {h}x{w} k={k} {time.time() - t0:.1f}s', flush=True)


if __name__ == '__main__':
    main()
