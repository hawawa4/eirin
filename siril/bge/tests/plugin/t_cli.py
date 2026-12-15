"""run_cli on colour and mono uint16 for every -option=, and an unknown option refused."""
import numpy as np
from astropy.io import fits
from harness import M42, load_script

EB = load_script()
import sirilpy  # noqa: E402  (the stand-in, on the path once harness is imported)

SI = sirilpy.SirilInterface
SI.CLI = True
x = fits.getdata(M42)
runs = [(x, [f'-option={k}']) for k in EB.OPT] + [(x[1], ['-option=nebula', '-strength=20']), (x[1], ['-option=graxpert'])]
for img, args in runs:
    SI.IMG, SI.OUT, SI.CMDS = img, None, []
    EB.run_cli(SI(), args)
    o = SI.OUT
    assert o is not None, f'{args}: nothing written'
    crop = [c for c in SI.CMDS if c[0] == 'crop']
    want = (int(crop[0][4]), int(crop[0][3])) if crop else img.shape[-2:]
    assert o.shape == img.shape[:-2] + want and o.dtype == np.uint16, (args, o.shape, o.dtype)
    assert 0 < np.median(o) < 65535 and o.std() > 0, (args, np.median(o))
    print('  ->', o.shape, int(o.min()), int(np.median(o)), int(o.max()))
SI.IMG, SI.OUT = x, None
EB.run_cli(SI(), ['-option=bogus'])
assert SI.OUT is None and 'unknown option' in SI.LOGS[-1]
print('OK')
