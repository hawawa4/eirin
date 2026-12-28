"""Flatness on the real benchmark stacks, several checkpoints at once (no panels): the same metric and setup as
bench/crop_eval.py (data-area crop, preserve 0.5, edge levelling), at 2 passes by default. Lower = flatter.
Used as a guard rail by tools/overnight_select.py: the retention benchmarks inject objects from the same generator
as the training data, so a model could score well there by leaving real gradients in; real-stack flatness catches it.
    ./py bench/flat.py CKPT [CKPT ...] [--device cuda] [--passes 2] [--files ...]
Prints 'FLAT <ckpt> <stack> <value>' per stack and 'FLATMEAN <ckpt> <mean>'.
"""
import argparse, os, sys
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'bench'))
from eirinbge.io import load
from eirinbge.core import TorchRunner
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import crop_first, run_bge
from real_eval import BENCH
from crop_eval import flat_metric

FILES = ['ngc6755', 'm74', 'm16', 'c63', 'm33', 'm27', 'm46', 'm86ring', 'ic1284', 'ngc247', 'm45', 'm66']


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('ckpts', nargs='+'); ap.add_argument('--device', default='cpu')
    ap.add_argument('--passes', type=int, default=2); ap.add_argument('--p', type=float, default=0.5)
    ap.add_argument('--files', nargs='*', default=FILES)
    a = ap.parse_args()
    runners = [TorchRunner(c, a.device) for c in a.ckpts]
    res = {c: [] for c in a.ckpts}
    for name in a.files:
        x, _ = load(BENCH[name] if os.path.isabs(BENCH[name]) else os.path.join(R, BENCH[name]))
        if x.shape[0] == 1:
            x = np.repeat(x, 3, 0)
        box = crop_first(x, valid_mask_np(x))
        if box is not None:
            y0, x0, h, w = box
            x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
        for c, r in zip(a.ckpts, runners):
            v = flat_metric(run_bge(x, r, preserve=a.p, edges=True, crop=False, passes=a.passes)[0])
            res[c].append(v)
            print(f'FLAT {c} {name} {v:.2f}', flush=True)
    for c in a.ckpts:
        print(f'FLATMEAN {c} {np.mean(res[c]):.2f}', flush=True)


if __name__ == '__main__':
    main()
