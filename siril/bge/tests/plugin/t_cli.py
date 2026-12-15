import sys, os, numpy as np
S = os.path.dirname(os.path.abspath(__file__))
SCRIPT = os.environ.get('EIRINBGE_SCRIPT', 'dist_rc/EirinBGE.py')   # the built script to test
OUT = os.environ.get('EIRINBGE_TEST_OUT', '/tmp'); sys.path.insert(0, S + '/stub')
from astropy.io import fits
import importlib.util
spec = importlib.util.spec_from_file_location('EB', SCRIPT); EB = importlib.util.module_from_spec(spec)
sys.argv = ['x']; spec.loader.exec_module(EB)
import sirilpy
SI = sirilpy.SirilInterface; SI.CLI = True
Orig = EB.Engine; EB.Engine = lambda use_gpu=True: Orig(False)
x = fits.getdata('data_cache/realneb/Stacked_148_M 42_30.0s_LP_20261206-045946.fit')   # uint16 colour
for img, args in [(x, ['-option=graxpert']), (x[1], ['-option=nebula', '-strength=20']), (x, ['-option=graxpert_plus_nebula']), (x, ['-option=nebula_max']), (x[1], ['-option=graxpert']),
                  (x, ['-option=graxpert_plus']), (x, ['-option=bogus'])]:
    SI.IMG = img; SI.OUT = None
    EB.run_cli(SI(), args)
    o = SI.OUT
    print('  ->', None if o is None else (o.shape, o.dtype, int(o.min()), int(np.median(o)), int(o.max())))
