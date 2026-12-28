"""Gradient-invariance benchmark on REAL content.

For each bench image: take its well-covered core (auto-crop), downscale nothing, and add a
simulated unwanted background G (session gradients + coverage steps + vignetting, from the
stack simulator, scaled to the image's own sky level). A perfect BGE returns the same image with
and without G:  score = robust RMS over 32-px tile medians of  f(I+G) - f(I) - const,  in units of
the tile noise, plus the same restricted to pixels near steps of G.

    ./py bench/inject.py METHOD [--ckpt A.pt] [--n 3] [--device cpu]
METHOD: gx | ours
"""
import argparse, json, os, sys, time
import numpy as np
import torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'train')); sys.path.insert(0, os.path.join(R, 'bench'))
sys.path.insert(0, os.path.join(R, 'baselines'))
from eirinbge.io import load
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import coverage_crop, block_noise
from real_eval import BENCH
from sim import StackSim

NAMES = ['ngc6755', 'm46', 'm86ring', 'm16', 'm42', 'c63', 'ngc247', 'ic1284', 'm33', 'm27']


def make_injection(H, W, seed, level):
    sim = StackSim('cpu', seed=seed)
    d = sim.sample(1, H, W)
    bg = d['bg'][0].numpy(); v = d['valid'][0, 0].numpy() > 0
    bg = bg / np.median(bg[:, v], axis=1)[:, None, None]       # relative to the sim's sky
    g = (bg - 1) * level                                         # in image units
    g[:, ~v] = 0
    return g.astype(np.float32), v


def score(a, b, v, sig, gmask=None, t=32):
    dlt = (a - b).mean(0)
    H, W = dlt.shape
    h, w = H // t, W // t
    tm = np.median(dlt[:h * t, :w * t].reshape(h, t, w, t).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
    vv = v[:h * t, :w * t].reshape(h, t, w, t).all(axis=(1, 3))
    x = tm[vv]; x = x - np.median(x)
    tn = 1.25 * sig / t
    out = dict(rms=float(np.sqrt(np.mean(x ** 2)) / tn), p95=float(np.percentile(np.abs(x), 95) / tn))
    if gmask is not None:
        gm = gmask[:h * t, :w * t].reshape(h, t, w, t).any(axis=(1, 3)) & vv
        if gm.sum() > 3:
            out['steps_rms'] = float(np.sqrt(np.mean((tm[gm] - np.median(tm[vv])) ** 2)) / tn)
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('method'); ap.add_argument('--ckpt')
    ap.add_argument('--n', type=int, default=3); ap.add_argument('--device', default='cpu')
    ap.add_argument('--p', type=float, default=0.5); ap.add_argument('--names', nargs='*', default=NAMES)
    ap.add_argument('--out', default=None)
    ap.add_argument('--strength', type=float, default=None, help='plugin Strength (0..1), overrides --p')
    a = ap.parse_args()
    if a.method == 'gx':
        from graxpert_bge import graxpert_bge
        f = lambda x: graxpert_bge(x, smoothing=0.5)[0]
    else:
        from eirinbge.core import TorchRunner
        from eirinbge.pipeline import run_bge
        rA = TorchRunner(a.ckpt, a.device)
        f = lambda x: run_bge(x, rA, preserve=a.p, edges=True, crop=False, strength=a.strength)[0]
    res = {}
    for name in a.names:
        path = BENCH[name]; path = path if os.path.isabs(path) else os.path.join(R, path)
        x, _ = load(path)
        if x.shape[0] == 1: x = np.repeat(x, 3, 0)
        v = valid_mask_np(x)
        y0, x0, hh, ww = coverage_crop(x, v)
        x = np.ascontiguousarray(x[:, y0:y0 + hh, x0:x0 + ww])
        v = valid_mask_np(x)
        sig = float(np.nanmedian(block_noise(x, v, 16)))
        sky = float(np.median(x[:, v]))
        f0 = f(x)
        rs = []
        for i in range(a.n):
            g, gv = make_injection(hh, ww, 1000 + i, sky * 0.6)
            gy = np.abs(np.diff(g.mean(0), axis=0, prepend=g[:, :1].mean(0)))
            gx_ = np.abs(np.diff(g.mean(0), axis=1, prepend=g[:, :, :1].mean(0)))
            stepmask = np.maximum(gy, gx_) > 3 * sig
            xi = np.where(gv[None], x + g, 0).astype(np.float32)
            vi = v & gv
            fi = f(xi)
            rs.append(score(fi, f0, vi, sig, stepmask))
        res[name] = {k: float(np.nanmean([r.get(k, np.nan) for r in rs])) for k in ('rms', 'p95', 'steps_rms')}
        print(name, json.dumps(res[name]), flush=True)
    keys = ('rms', 'p95', 'steps_rms')
    print('MEAN', json.dumps({k: float(np.nanmean([r[k] for r in res.values()])) for k in keys}))
    if a.out:
        json.dump(res, open(a.out, 'w'), indent=1)


if __name__ == '__main__':
    main()
