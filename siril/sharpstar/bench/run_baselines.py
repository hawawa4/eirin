"""Compute baseline outputs for all bench crops (cached in data_cache/bench_out)."""
import glob, os, sys, time
import numpy as np
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..', 'baselines'))
from graxpert_deconv import graxpert_deconv
from cosmic_clarity import cosmic_clarity_sharpen

OUT = 'data_cache/bench_out'
for f in sorted(glob.glob('data_cache/bench/*.npy')):
    name = os.path.basename(f)[:-4]
    x = np.load(f)
    jobs = {
        'graxpert_s0.5': lambda: graxpert_deconv(x, mode='stars', strength=0.5, use_gpu=False, restore_input_range=True),
        'graxpert_s1.0': lambda: graxpert_deconv(x, mode='stars', strength=1.0, use_gpu=False, restore_input_range=True),
        'cc_a0.5': lambda: cosmic_clarity_sharpen(x, mode='Stellar Only', stellar_amount=0.5, use_gpu=False),
        'cc_a0.9': lambda: cosmic_clarity_sharpen(x, mode='Stellar Only', stellar_amount=0.9, use_gpu=False),
    }
    for meth, fn in jobs.items():
        p = f'{OUT}/{name}__{meth}.npy'
        if os.path.exists(p):
            continue
        t = time.time()
        y = fn().astype(np.float32)
        np.save(p, y)
        print(name, meth, f'{time.time()-t:.1f}s', flush=True)
