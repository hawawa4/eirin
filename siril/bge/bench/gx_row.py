"""GraXpert's numbers for the overnight table: real-stack flatness (same crop and metric as bench/flat.py) and the
NGC 6755 chroma blotch (same as bench/pick.py), at 1 and 2 passes (GraXpert re-run on its own result).
    ./py bench/gx_row.py [--files ...]
Prints 'FLAT gx<passes> <stack> <v>', 'FLATMEAN gx<passes> <mean>' and 'BLOTCH gx<passes> <v>'."""
import argparse, os, sys
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'bench')); sys.path.insert(0, os.path.join(R, 'baselines'))
from eirinbge.io import load
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import crop_first
from real_eval import BENCH
from crop_eval import flat_metric
from pick import chroma_blotch, cropped
from graxpert_bge import graxpert_bge
from flat import FILES


def gx(x, passes):
    outs = []
    for _ in range(passes):
        x, _ = graxpert_bge(x, smoothing=0.5); outs.append(x)
    return outs


def main():
    ap = argparse.ArgumentParser(); ap.add_argument('--files', nargs='*', default=FILES)
    a = ap.parse_args()
    res = {1: [], 2: []}
    for name in a.files:
        x, _ = load(BENCH[name] if os.path.isabs(BENCH[name]) else os.path.join(R, BENCH[name]))
        if x.shape[0] == 1:
            x = np.repeat(x, 3, 0)
        box = crop_first(x, valid_mask_np(x))
        if box is not None:
            y0, x0, h, w = box
            x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
        for p, o in enumerate(gx(x, 2), 1):
            v = flat_metric(o); res[p].append(v); print(f'FLAT gx{p} {name} {v:.2f}', flush=True)
    for p in (1, 2):
        print(f'FLATMEAN gx{p} {np.mean(res[p]):.2f}', flush=True)
    for p, o in enumerate(gx(cropped('ngc6755'), 2), 1):
        print(f'BLOTCH gx{p} {chroma_blotch(o):.2f}', flush=True)


if __name__ == '__main__':
    main()
