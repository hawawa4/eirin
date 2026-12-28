"""level_steps: levels a coverage step at the frame edge, leaves a bright (shot-noisy) nebula core alone.
    ./py tests/test_level.py
"""
import os, sys
import numpy as np
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from eirinbge.pipeline import level_steps

rng = np.random.default_rng(0)
H = W = 1024; sky, sig = 0.1, 0.002
yy, xx = np.mgrid[:H, :W]
v = np.ones((H, W), bool)

# 1) low-coverage strip on the left (noise x1.8) with a +1 sigma offset: must be levelled
noise = np.full((H, W), sig, np.float32); noise[:, :160] *= 1.8
img = sky + rng.standard_normal((3, H, W)).astype(np.float32) * noise
img[:, :, :160] += sig
out, cf = level_steps(img, v)
before = img[:, 200:800, 16:144].mean() - img[:, 200:800, 300:700].mean()
after = out[:, 200:800, 16:144].mean() - out[:, 200:800, 300:700].mean()
print(f'coverage step: offset {before / sig:+.2f} sigma -> {after / sig:+.2f} sigma')
assert abs(after) < 0.3 * abs(before), 'coverage step not levelled'

# 2) bright nebula core in the middle (+150 sigma, noise from its own shot noise): must be left alone
r2 = (yy - 512) ** 2 + (xx - 512) ** 2
blob = (150 * sig * np.exp(-r2 / (2 * 140.0 ** 2))).astype(np.float32)
noise = sig * np.sqrt(1 + blob / (sig * 10))           # sky-limited: variance grows with the signal
img = sky + blob + rng.standard_normal((3, H, W)).astype(np.float32) * noise
out, cf = level_steps(img, v)
print(f'nebula core: max |correction| {np.abs(cf).max() / sig:.3f} sigma')
assert np.abs(cf).max() < 0.5 * sig, 'bright nebula core was levelled'
print('OK')
