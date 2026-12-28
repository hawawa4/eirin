"""Object retention: inject synthetic galaxies / nebulae (train/gen_real.inject_object) into the held-out
benchmark stacks and measure how much of the object survives background extraction.
    ./py bench/retain.py CKPT|gx [CKPT ...] [--passes 2] [--device cpu] [--seeds 2] [--big]
retention = sum over the object of (out(I+S) - out(I) - offset) / sum of S  (1 = fully kept, 0 = removed);
'faint' restricts to the outskirts where S is 0.05..0.5 of the per-pixel noise (the part that gets eaten).
"""
import argparse, os, sys, zlib
import numpy as np, torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path[:0] = [R, os.path.join(R, 'bench'), os.path.join(R, 'baselines'), os.path.join(R, 'train')]
from eirinbge.pipeline import run_bge
from eirinbge.core import TorchRunner
from pick import cropped
from gen_real import inject_object
from real_eval import BENCH

NAMES = ['ngc6755', 'm46', 'm86ring', 'm74', 'm16', 'c63', 'm45', 'ngc247', 'ic1284', 'm33', 'm66', 'm27']


def bge(x, r, passes, p):
    """passes > 1: re-applied to its own result (for GraXpert: the user running it again)."""
    outs = []
    for _ in range(passes):
        if isinstance(r, tuple):                       # ('gx', graxpert_bge): Siril's default smoothing 0.5
            x = r[1](x, smoothing=0.5)[0].astype(np.float32)
        else:
            x = run_bge(x, r, preserve=p, edges=True, crop=False)[0]
        outs.append(x)
    return outs


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('ckpts', nargs='+'); ap.add_argument('--passes', type=int, default=2)
    ap.add_argument('--device', default='cpu'); ap.add_argument('--seeds', type=int, default=2)
    ap.add_argument('--preserve', type=float, default=0.5)
    ap.add_argument('--big', action='store_true', help='large, faint objects (frame-filling galaxies / nebulae)')
    ap.add_argument('--names', nargs='*', default=NAMES)
    a = ap.parse_args()
    def gx_runner():
        from graxpert_bge import graxpert_bge
        return 'gx', graxpert_bge
    runners = [gx_runner() if c == 'gx' else TorchRunner(c, device=a.device) for c in a.ckpts]
    res = {}   # (ckpt, kind, pass) -> list of (all, faint)
    for n in a.names:
        x = cropped(n); C, H, W = x.shape
        dd = np.diff(x[:, ::4, :], axis=2); sig = float(np.median(np.abs(dd - np.median(dd))) * 1.4826 / np.sqrt(2))
        base = [bge(x, r, a.passes, a.preserve) for r in runners]
        for kind in ('gal', 'neb'):
            for sd in range(a.seeds):
                rng = np.random.default_rng(1000 * sd + zlib.crc32(n.encode()) % 997); gen = torch.Generator(); gen.manual_seed(sd)
                S = inject_object(rng, gen, C, H, W, sig, kind=kind, big=a.big).numpy()
                Sm = S.mean(0); obj = Sm > 0.05 * sig; faint = obj & (Sm < 0.5 * sig); out_ = Sm < 0.01 * sig
                for ci, r in enumerate(runners):
                    outs = bge(x + S, r, a.passes, a.preserve)
                    for pi in range(a.passes):
                        d = (outs[pi] - base[ci][pi]).mean(0)
                        d = d - np.median(d[out_])
                        ra = d[obj].sum() / Sm[obj].sum()
                        rf = d[faint].sum() / Sm[faint].sum() if faint.sum() > 100 else np.nan
                        res.setdefault((ci, kind, pi), []).append((ra, rf))
        print('done', n, flush=True)
    for ci, c in enumerate(a.ckpts):
        for kind in ('gal', 'neb'):
            for pi in range(a.passes):
                v = np.array(res[(ci, kind, pi)])
                print(f'{c:40s} {kind} pass{pi + 1}: retention all {np.nanmedian(v[:, 0]):.2f}  faint {np.nanmedian(v[:, 1]):.2f}'
                      f'  (n={len(v)})', flush=True)


if __name__ == '__main__':
    main()
