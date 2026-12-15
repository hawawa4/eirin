"""The script's GraXpert options against the benchmark pipeline (run_bge + the GPL-3.0 port of GraXpert in
baselines/, which only tests and benchmarks may import). Same image, same settings: at most 1e-4 apart."""
import os
import sys

import numpy as np
from astropy.io import fits
from harness import M42, ROOT, load_script

EB = load_script()
import sirilpy  # noqa: E402
sys.path.insert(0, os.path.join(ROOT, 'baselines'))
from eirinbge.pipeline import run_bge  # noqa: E402
from graxpert_bge import graxpert_bge  # noqa: E402

LIMIT = 1e-4
gx, why = EB.available(sirilpy.SirilInterface())
assert gx, why
eng = EB.Engine()
colour = fits.getdata(M42).astype(np.float32) / 65535
for name, x in (('colour', colour), ('mono', colour[1:2])):
    P = EB.Processor(x, eng, gx)
    x3 = P.x
    g = graxpert_bge(x3, smoothing=0.5)[0]
    for k in ['graxpert', 'graxpert_plus', 'graxpert_plus_nebula']:
        out = P.result(P.correction(k, 0.67, True))
        if k == 'graxpert':
            ref = g
        elif k == 'graxpert_plus':
            ref = run_bge(g, eng.runA, edges=True, crop=False, strength=0.67)[0]
        else:
            df = g - run_bge(g, eng.runA, edges=True, crop=False, strength=0.67)[0]
            ds = g - run_bge(g, eng.runA, edges=True, crop=False, strength=0.67, smooth=EB.NEB)[0]
            ref = g - (df - df.mean(0, keepdims=True)) - ds.mean(0, keepdims=True)
        if P.mono:
            ref = ref.mean(0, keepdims=True)
        d = float(np.abs(out - ref).max())
        print(f'{name} {k}: max|out-ref| {d:.2e}')
        assert d <= LIMIT, (name, k, d)
    need = EB.Processor.uses(['graxpert', 'graxpert_plus', 'graxpert_plus_nebula'])
    assert {(c[0], c[3]) for c in P.cache} == need, P.cache.keys()
print('OK')
