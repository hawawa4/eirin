"""Raw-network damage to extended structure (structure guard OFF): how much does the network itself
change pixels that are NOT compact sources (nebula, galaxy bodies, M27)? The guard hides this in the
plugin, but a network that leaves extended structure alone needs less hiding (and has better
previews / fewer edge effects).

    ./py bench/extended.py runs/v3/best.pt [strength]          (default 1.0)

Per image: RMS and p99.9 of |change| over extended pixels (guard mask < 0.1 and brighter than the
sky by > 5 sigma), in the normalised display domain."""
import glob, os, sys
import numpy as np
sys.path.insert(0, os.path.dirname(__file__))
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..'))
from consistency import load
from eirinsharpstar.core import sharpen, norm_params, guard_params, guard_mask, looks_linear, mtf, _norm_lum

run = load(sys.argv[1])
s = float(sys.argv[2]) if len(sys.argv) > 2 else 1.0
res = []
for f in sorted(glob.glob('data_cache/bench/*.npy')):
    name = os.path.basename(f)[:-4]
    x = np.load(f)
    norm = norm_params(x); gp = guard_params(x, norm); lin = looks_linear(x)
    gm = guard_mask(x, norm, gp)
    L = _norm_lum(x, norm)
    ext = (gm < 0.1) & (L > gp[0] + 5 * gp[1])
    y = sharpen(x, run, (s, 0.0), norm=norm, linear=lin, guard=False, dering=False)
    d = np.abs(_norm_lum(y, norm) - L)[ext]
    if d.size == 0:
        continue
    res.append((name, float(np.sqrt(np.mean(d ** 2))), float(np.percentile(d, 99.9)), float(ext.mean())))
    print(f'{name:14s} extended {100 * ext.mean():5.1f}%  rms {res[-1][1]:.4f}  p99.9 {res[-1][2]:.4f}', flush=True)
print(f'MEAN rms {np.mean([r[1] for r in res]):.4f}  p99.9 {np.mean([r[2] for r in res]):.4f}')
