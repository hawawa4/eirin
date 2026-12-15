import sys, os, numpy as np
S = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.environ.get('EIRINBGE_SCRIPT', 'dist_rc/EirinBGE.py')   # the built script to test
OUT = os.environ.get('EIRINBGE_TEST_OUT', '/tmp')
sys.path.insert(0, S + '/stub'); sys.path.insert(0, 'baselines'); sys.path.insert(0, '.')
from astropy.io import fits
import importlib.util
spec = importlib.util.spec_from_file_location('EB', SCRIPT); EB = importlib.util.module_from_spec(spec)
sys.argv = ['x']; spec.loader.exec_module(EB)
import sirilpy
from eirinbge.pipeline import run_bge
from graxpert_bge import graxpert_bge
gx, _ = EB.load_gx(sirilpy.SirilInterface()); eng = EB.Engine(use_gpu=False)
x = fits.getdata('data_cache/realneb/Stacked_148_M 42_30.0s_LP_20261206-045946.fit').astype(np.float32) / 65535
P = EB.Processor(x, eng, gx)
for k in ['graxpert_plus', 'graxpert_plus_nebula', 'graxpert']:
    out = P.result(P.correction(k, 0.67, True))
    g = graxpert_bge(x, smoothing=0.5)[0]
    if k == 'graxpert_plus':
        ref = run_bge(g, eng.runA, edges=True, crop=False, strength=0.67)[0]
    elif k == 'graxpert':
        ref = g
    else:
        df = g - run_bge(g, eng.runA, edges=True, crop=False, strength=0.67)[0]
        ds = g - run_bge(g, eng.runA, edges=True, crop=False, strength=0.67, smooth=EB.NEB)[0]
        ref = g - (df - df.mean(0, keepdims=True)) - ds.mean(0, keepdims=True)
    print(k, 'max|out-ref| %.2e' % float(np.abs(out - ref).max()))
print('cache', sorted({(c[0], c[3]) for c in P.cache}, key=str), 'uses(normal)', EB.Processor.uses(['general', 'graxpert', 'graxpert_plus']))
