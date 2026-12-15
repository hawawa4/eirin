"""Prototype: "trim noisy edges" crop (not in the plugin yet). Peels block strips off each side of the data-area
crop while they are noisier than t x the data just inside them (max 10% per side). Draws white = data-area crop,
red/yellow/blue = t 1.3/1.5/2.0 to bench/out_trim/peel_sheet.png.
Result 2026-12-12: t=2.0 trims only visibly noisy side strips, keeps 83-99% on all 12 stacks. The older
core-relative threshold (coverage_crop max_noise, core_threshold_sheet.png) over-crops multi-session stacks
(M46/M45 keep 9-26%) and cuts through bright nebulae (M27).
    ./py bench/trim_eval.py bench/out_trim/peel_sheet.png
"""
import os, sys, warnings
import numpy as np
from PIL import Image, ImageDraw
R=os.path.dirname(os.path.dirname(os.path.abspath(__file__))); sys.path[:0]=[R, R+'/bench']
from real_eval import BENCH
from eirinbge.io import load, autostretch
from eirinbge.pipeline import valid_mask_np, coverage_crop, block_noise
warnings.simplefilter('ignore')

def peel(x, v, box, t=1.5, cap=0.10, b=16):
    """Trim noisy strips at the edges of box: per side, drop outer block rows/cols noisier than t x the data just inside."""
    y0, x0, h, w = box
    xs = x[:, y0:y0+h, x0:x0+w]; vs = v[y0:y0+h, x0:x0+w]
    s = block_noise(xs, vs, b)
    hb, wb = s.shape
    trim = {}
    for side in ('bottom', 'top', 'left', 'right'):
        a = {'bottom': s, 'top': s[::-1], 'left': s.T, 'right': s.T[::-1]}[side]
        p = np.nanmedian(a, axis=1)                    # noise per strip, outermost first
        n = a.shape[0]; kmax = max(1, int(cap * n))
        ref = np.nanmedian(p[kmax:2 * kmax + 1])
        bad = np.where(p[:kmax] > t * ref)[0]
        trim[side] = int(bad.max() + 1) if bad.size else 0
    ny0 = y0 + trim['bottom'] * b; nh = h - (trim['bottom'] + trim['top']) * b
    nx0 = x0 + trim['left'] * b; nw = w - (trim['left'] + trim['right']) * b
    return (ny0, nx0, nh, nw), trim

names = sys.argv[2:] or ['ngc6755','m46','m86ring','m74','m16','c63','m45','ngc247','ic1284','m33','m66','m27']
tiles = []
for n in names:
    p = BENCH[n]; p = p if p.startswith('/') else R+'/'+p
    x,_ = load(p); x = np.where(np.isfinite(x), x, 0).astype(np.float32); v = valid_mask_np(x)
    base = coverage_crop(x, v, max_noise=1e9); A = base[2]*base[3]
    out = []
    for t in (1.3, 1.5, 2.0):
        bx, tr = peel(x, v, base, t=t); out.append((t, bx, tr))
    print(f"{n:8} " + '  '.join(f"t{t}: kept {bx[2]*bx[3]/A:5.1%} {tr}" for t, bx, tr in out))
    y = np.flip(autostretch(x, linked=False), 1)
    im = Image.fromarray((np.transpose(y,(1,2,0))*255+.5).astype(np.uint8)); H = x.shape[1]; d = ImageDraw.Draw(im)
    for bx, c in [(base,(255,255,255))] + [(o[1], col) for o, col in zip(out, [(255,60,60),(255,200,0),(80,160,255)])]:
        y0,x0,h,w = bx; d.rectangle([x0, H-y0-h, x0+w-1, H-y0-1], outline=c, width=10)
    s = 400/max(im.size); im = im.resize((int(im.size[0]*s), int(im.size[1]*s)), Image.LANCZOS)
    ImageDraw.Draw(im).text((4,4), n, fill=(255,255,255)); tiles.append(im)
Hh = 2*max(t.size[1] for t in tiles)+10; P = Image.new('RGB', (6*410, Hh), (20,20,20))
for i,t in enumerate(tiles): P.paste(t, ((i%6)*410, (i//6)*(Hh//2)))
P.save(sys.argv[1])
