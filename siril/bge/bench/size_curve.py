"""Retention vs nebula size: one synthetic nebula (fractal clouds under a Gaussian envelope, fixed peak brightness)
injected into real stacks at increasing envelope size, run through a model at 2 passes / preserve 0.5 (Strength 67)
and at Strength 0. Shows whether large faint nebulae are lost because of their SIZE. Measures medium-scale STRUCTURE kept\n(band-pass slope), not offsets, which no tool can separate from a gradient.
    ./py bench/size_curve.py CKPT [--names ngc6755 m74 m66] [--peak 3] (peak in pixel-noise units)
"""
import argparse, os, sys, zlib
import numpy as np, torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'bench')); sys.path.insert(0, os.path.join(R, 'train'))
from eirinbge.core import TorchRunner
from eirinbge.pipeline import run_bge
from retain import cropped
from sim import lowres_fractal


def nebula(C, H, W, size, sig, peak, seed):
    gen = torch.Generator(); gen.manual_seed(seed)
    L = max(H, W); yy = torch.arange(H, dtype=torch.float32)[:, None]; xx = torch.arange(W, dtype=torch.float32)[None, :]
    env = torch.exp(-0.5 * (((yy - H / 2) / (size * L)) ** 2 + ((xx - W / 2) / (size * L)) ** 2))
    f = lowres_fractal(1, H, W, torch.tensor([2.6]), 'cpu', gen, maxn=1024)[0, 0]
    neb = torch.exp(1.2 * f) * env; neb = neb / neb.max()
    col = torch.tensor([0.75, 0.9, 1.0]).view(3, 1, 1)        # bluish reflection nebula
    return (neb[None] * col * peak * sig).numpy()


def _blk(a, b=8):
    h, w = a.shape[0] // b, a.shape[1] // b
    return a[:h * b, :w * b].reshape(h, b, w, b).mean((1, 3))


def structure_kept(d, Sm):
    """Medium-scale structure kept: regression slope of the output difference on the injected nebula, both
    band-passed (block-mean 8 px, minus a Gaussian blur of 1/5 of the frame). Offsets and frame-sized ramps,
    which no tool can tell from a gradient, drop out; the wisps that GraXpert keeps in the Witch Head stay."""
    from scipy.ndimage import gaussian_filter
    db, sb = _blk(d), _blk(Sm)
    sg = max(db.shape) / 5 / 2.355 * 2
    dh, sh = db - gaussian_filter(db, sg), sb - gaussian_filter(sb, sg)
    return float((dh * sh).sum() / max(1e-20, (sh * sh).sum()))


def main():
    ap = argparse.ArgumentParser(); ap.add_argument('ckpt')
    ap.add_argument('--names', nargs='*', default=['ngc6755', 'm74', 'm66']); ap.add_argument('--peak', type=float, default=3.0)
    a = ap.parse_args()
    r = TorchRunner(a.ckpt, 'cpu')
    sizes = [0.1, 0.2, 0.35, 0.5, 0.75, 1.0, 1.5]
    res = {(s, st): [] for s in sizes for st in (0.67, 0.0)}
    for n in a.names:
        x = cropped(n); C, H, W = x.shape
        dd = np.diff(x[:, ::4, :], axis=2); sig = float(np.median(np.abs(dd - np.median(dd))) * 1.4826 / np.sqrt(2))
        for st in (0.67, 0.0):
            base = run_bge(x, r, strength=st, crop=False)[0]
            for s in sizes:
                S = nebula(C, H, W, s, sig, a.peak, zlib.crc32(n.encode()) % 997)
                o = run_bge(x + S, r, strength=st, crop=False)[0]
                d = (o - base).mean(0); Sm = S.mean(0)
                res[(s, st)].append(structure_kept(d, Sm))
        print('done', n, flush=True)
    for st in (0.67, 0.0):
        print(f'{a.ckpt} strength {st}: ' + '  '.join(f'size {s:.2f}L {np.median(res[(s, st)]):.2f}' for s in sizes), flush=True)


if __name__ == '__main__':
    main()
