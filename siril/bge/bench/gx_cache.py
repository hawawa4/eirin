"""Precompute GraXpert (Siril-default) results for the bench set and score original + GraXpert."""
import os, sys, time, json
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'baselines')); sys.path.insert(0, os.path.join(R, 'bench'))
from eirinbge.io import load
from real_eval import BENCH
from metrics import metrics
from graxpert_bge import graxpert_bge
gxdir = os.path.join(R, 'data_cache', 'gx_cache'); os.makedirs(gxdir, exist_ok=True)
res = {}
for name, path in BENCH.items():
    path = path if os.path.isabs(path) else os.path.join(R, path)
    x, _ = load(path)
    if x.shape[0] == 1: x = np.repeat(x, 3, 0)
    f = os.path.join(gxdir, name + '.npy')
    if os.path.exists(f):
        gx = np.load(f)
    else:
        t = time.time(); gx, _ = graxpert_bge(x, smoothing=0.5); np.save(f, gx); print(name, 'gx %.1fs' % (time.time() - t), flush=True)
    res[name] = dict(orig=metrics(x, x), gx=metrics(gx, x))
    print(name, json.dumps(res[name]), flush=True)
json.dump(res, open(os.path.join(gxdir, 'metrics.json'), 'w'), indent=1)
