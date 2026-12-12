"""Extract benchmark crops (linear spcc + stretched PROCESSED) into data_cache/bench/*.npy.

    ./py bench/make_bench_set.py ASTRO_DIR [OUT_DIR]

ASTRO_DIR holds one folder per target with the Seestar stacks listed in SETS (the author's own
data, not distributed: use your own linear *_spcc.fit + PROCESSED_*.fit pairs and edit SETS).

Each crop is float32 (3,H,W). Crop location: the 1024x1024 window with the most
detected-star-ish high-frequency energy near the center region (deterministic).
"""
import sys, glob, os
import numpy as np
from astropy.io import fits

if len(sys.argv) < 2:
    sys.exit(__doc__)
A = sys.argv[1]
SETS = {   # name: (folder under ASTRO_DIR, linear stack); the stretched one is PROCESSED_<stack>
    'ngc6755': ('NGC6755', 'NGC_6755_348x20s_2026-10-08_S50Pro_IRCUT_stack_spcc.fit'),
    'm27': ('M 27 S50 Pro_8dc7900b', 'M_27_610x20sec_2026-10-23_2026-10-26_1847_spcc.fit'),
    'm16': ('M16S50Pro', 'M_16_585x20sec_2026-09-12_2026-10-02_1653_spcc.fit'),
    'c63': ('C 63 S50 Pro_8dc7900b', 'C_63_910x20sec_2026-10-30_2026-11-03_1504_spcc.fit'),
    'm15': ('M15S50Pro', 'M_15_556x20sec_2026-09-10_2026-10-01_1748_spcc.fit'),
    'm33': ('M33S50', 'M_33_197x10sec_2025-12-16_2026-10-11_1129_spcc.fit'),
}
S = 1024
out = sys.argv[2] if len(sys.argv) > 2 else 'data_cache/bench'
os.makedirs(out, exist_ok=True)
for name, (d, f) in SETS.items():
    for kind, fn in (('lin', f), ('str', 'PROCESSED_' + f)):
        p = os.path.join(A, d, fn)
        if not os.path.exists(p):
            print('missing', p); continue
        x = fits.getdata(p).astype(np.float32)
        if x.ndim == 2: x = x[None]
        _, H, W = x.shape
        y0, x0 = (H - S) // 2, (W - S) // 2
        c = np.ascontiguousarray(x[:, y0:y0 + S, x0:x0 + S])
        np.save(f'{out}/{name}_{kind}.npy', c)
        print(name, kind, x.shape, 'med', np.median(c), 'p99.9', np.percentile(c, 99.9))
