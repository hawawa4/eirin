"""Generate stage-A training shards (binned features + targets) from the stack simulator.
    ./py train/gen_data.py OUTDIR N_SHARDS [--per 24] [--seed 0]
Each shard: one binned shape and bin factor k, `per` samples, stored fp16:
  feat (n,6,h,w), cond0 (n,), m (n,3), S (n,), bg (n,3,h,w) = (bg_bin - m)/S, amb (n,3,h,w) = amb_bin/S,
  vb (n,h,w) valid blocks, sig_rel (n,) = sig_bin/S
"""
import argparse, os, sys, time
import numpy as np
import torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'train'))
from sim import StackSim
from eirinbge.prep import features_torch, block_mean_torch

SHAPES = [(448, 256), (512, 288), (480, 320), (384, 384), (512, 352), (416, 288), (352, 256)]
KS = [2, 3, 3, 4, 4, 5, 6]

ap = argparse.ArgumentParser()
ap.add_argument('out'); ap.add_argument('n', type=int)
ap.add_argument('--per', type=int, default=24); ap.add_argument('--seed', type=int, default=0)
ap.add_argument('--start', type=int, default=0)
ap.add_argument('--device', default='cuda')
ap.add_argument('--threads', type=int, default=0)
ap.add_argument('--no_haze', action='store_true', help='no mid-frequency fractal haze in the gradients: it has the '
                'texture of a faint nebula and teaches the model to remove real ones (Witch Head test)')
ap.add_argument('--rf_slope', default=None, help='lo,hi spectral slope of the smooth random background field '
                '(sim default 3.8,5.0; steeper = smoother backgrounds, keeps more medium-scale nebulosity)')
ap.add_argument('--edge_bands', type=float, default=0.0, help='probability per sample of gradient bands at the '
                'image borders (sim.edge_band_field), for the large-nebula model')
ap.add_argument('--graxpert', action='store_true', help='second-stage data: the input is GraXpert\'s result '
                '(smoothing 0.5) on the simulated stack, the target background is what GraXpert left in (bg - removed)')
a = ap.parse_args()
os.makedirs(a.out, exist_ok=True)
if a.threads:
    torch.set_num_threads(a.threads)
sim = StackSim(a.device, seed=a.seed)
sim.edge_bands = a.edge_bands
if a.no_haze or a.rf_slope:
    _orig = sim.session_gradient_params
    _rf = tuple(float(v) for v in a.rf_slope.split(',')) if a.rf_slope else None
    def _patched():
        P = _orig()
        if a.no_haze:
            P['haze_amp'] = 0.0
        if _rf:
            P['rf_slope'] = sim.u(*_rf)
        return P
    sim.session_gradient_params = _patched
rng = np.random.default_rng(a.seed)
if a.graxpert:
    sys.path.insert(0, os.path.join(R, 'baselines'))
    from graxpert_bge import graxpert_bge


def gx_stage(img, bg, valid):
    """(1,3,H,W) stack -> GraXpert result, and the background still in it (bg - what GraXpert removed)."""
    x = img[0].cpu().numpy(); v = valid[0, 0].cpu().numpy() > 0
    med = np.median(x[:, v], axis=1)[:, None, None]
    g = graxpert_bge(np.where(v[None], x, med).astype(np.float32), smoothing=0.5)[0]
    g = torch.from_numpy(np.where(v[None], g, 0).astype(np.float32))[None].to(img.device)
    return g, bg - (img - g)


for si in range(a.start, a.start + a.n):
    fn = os.path.join(a.out, f'shard_{si:05d}.npz')
    if os.path.exists(fn):
        continue
    h, w = SHAPES[rng.integers(len(SHAPES))]
    k = int(KS[rng.integers(len(KS))])
    t0 = time.time()
    out = {key: [] for key in ('feat', 'cond0', 'm', 'S', 'bg', 'amb', 'vb')}
    for j in range(a.per):
        with torch.no_grad():
            d = sim.sample(1, h * k, w * k)
            if a.graxpert:
                d['img'], d['bg'] = gx_stage(d['img'], d['bg'], d['valid'])
            feat, cond, m, S, vb = features_torch(d['img'], k, torch.zeros(1))
            v = d['valid'] > 0
            bgb = block_mean_torch(d['bg'], v, k)
            ambb = block_mean_torch(d['amb'], v, k)
            bg = (bgb - m[:, :, None, None]) / S.view(-1, 1, 1, 1)
            amb = ambb / S.view(-1, 1, 1, 1)
        out['feat'].append(feat[0].half().cpu().numpy()); out['cond0'].append(float(cond[0, 0]))
        out['m'].append(m[0].cpu().numpy()); out['S'].append(float(S[0]))
        out['bg'].append(bg[0].clamp(-6e4, 6e4).half().cpu().numpy()); out['amb'].append(amb[0].clamp(-6e4, 6e4).half().cpu().numpy())
        out['vb'].append(vb[0].cpu().numpy())
    np.savez_compressed(fn + '.tmp.npz', k=k, **{key: np.stack(v_) for key, v_ in out.items()})
    os.replace(fn + '.tmp.npz', fn)
    print(f'shard {si} shape {h}x{w} k={k} {time.time() - t0:.1f}s', flush=True)
