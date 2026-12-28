"""Large nebulae in REAL, held-out stacks: how much nebulosity survives, relative to GraXpert, plus panels.
No ground truth exists for real data, so GraXpert (smoothing 0.5) is the reference: the nebula mask is the
32-px blocks of GraXpert's output brighter than its sky + 3 sigma, and retention = mean excess of a model's output
in that mask / GraXpert's. 1.0 = keeps as much as GraXpert; 'faint' = the fainter half of the mask (by GraXpert
excess). Caveat: where GraXpert leaves a gradient in, the mask can include it. Check the panels.
RS lines: medium-scale STRUCTURE kept vs GraXpert (band-pass regression slope, 1.0 = same), insensitive to
GraXpert's leftover large-scale gradients; this is the number the Witch Head rule uses.
The stacks are single-night Seestar stacks of objects never used in training (NGC 1909: the object was, this file not).
    ./py bench/realneb.py OUTDIR CKPT [CKPT ...] [--strength 0.67] [--device cpu] [--names ...]
"""
import argparse, glob, os, sys
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'bench')); sys.path.insert(0, os.path.join(R, 'baselines'))
from PIL import Image, ImageDraw
from eirinbge.io import load
from eirinbge.core import TorchRunner
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import crop_first, run_bge
from crop_eval import disp

DIR = os.path.join(R, 'data_cache', 'realneb')


def blocks(o, bb=32):
    lum = o.mean(0); H, W = lum.shape; h, w = H // bb, W // bb
    return np.median(lum[:h * bb, :w * bb].reshape(h, bb, w, bb).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)


def bandpass(img, b=8):
    """Medium-scale structure: 8-px block means (3x3 median against stars) minus a Gaussian blur of 1/5 of the frame."""
    from scipy.ndimage import gaussian_filter, median_filter
    lum = img.mean(0); H, W = lum.shape; h, w = H // b, W // b
    m = median_filter(lum[:h * b, :w * b].reshape(h, b, w, b).mean((1, 3)), 3)
    return m - gaussian_filter(m, max(h, w) / 5 / 2.355 * 2)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('out'); ap.add_argument('ckpts', nargs='+')
    ap.add_argument('--strength', type=float, default=0.67); ap.add_argument('--device', default='cpu')
    ap.add_argument('--names', nargs='*', default=None); ap.add_argument('--size', type=int, default=460)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    from graxpert_bge import graxpert_bge
    runners = [TorchRunner(c, a.device) for c in a.ckpts]
    files = sorted(glob.glob(os.path.join(DIR, '*.fit')))
    if a.names:
        files = [f for f in files if any(n.lower() in os.path.basename(f).lower() for n in a.names)]
    res = {c: [] for c in a.ckpts}
    for fn in files:
        name = os.path.basename(fn).split('_')[2].replace(' ', '')
        x, _ = load(fn)
        if x.shape[0] == 1:
            x = np.repeat(x, 3, 0)
        box = crop_first(x, valid_mask_np(x))
        if box is not None:
            y0, x0, h, w = box
            x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
        gx, _ = graxpert_bge(x, smoothing=0.5)
        mg = blocks(gx); sky = np.median(mg); sg = np.median(np.abs(mg - sky)) * 1.4826
        mask = mg > sky + 3 * sg
        exc = mg - sky
        faint = mask & (exc < np.median(exc[mask])) if mask.any() else mask
        g_bp = bandpass(gx)
        cols = [('original', x), ('GraXpert', gx)]
        line = f'{name:10s} nebula {mask.mean() * 100:4.1f}% of frame |'
        for c, r in zip(a.ckpts, runners):
            o = run_bge(x, r, strength=a.strength, edges=True, crop=False)[0]
            mo = blocks(o); so = np.median(mo)
            ra = float(np.mean(mo[mask] - so) / max(1e-12, np.mean(exc[mask]))) if mask.any() else np.nan
            rf = float(np.mean(mo[faint] - so) / max(1e-12, np.mean(exc[faint]))) if faint.sum() > 5 else np.nan
            res[c].append((ra, rf))
            print(f'RN {c} {name} {ra:.3f} {rf:.3f}', flush=True)
            st = float((bandpass(o) * g_bp).sum() / max(1e-30, (g_bp * g_bp).sum()))
            print(f'RS {c} {name} {st:.3f}', flush=True)
            line += f' {os.path.basename(os.path.dirname(c)) or c}/{os.path.basename(c)[:-3]} {ra:.2f}/{rf:.2f}'
            cols.append((f'{os.path.basename(os.path.dirname(c))}/{os.path.basename(c)[:-3]}', o))
        print(line, flush=True)
        rows = []
        for hard in (False, True):
            ims = [disp(im, x, a.size, hard) for _, im in cols]
            row = Image.new('RGB', (sum(i.size[0] + 6 for i in ims), max(i.size[1] for i in ims) + 16), (40, 40, 40))
            xo = 0; dr = ImageDraw.Draw(row)
            for (lab, _), im in zip(cols, ims):
                row.paste(im, (xo, 16)); dr.text((xo + 4, 2), lab + (' [hard]' if hard else ''), fill=(255, 255, 0)); xo += im.size[0] + 6
            rows.append(row)
        P = Image.new('RGB', (rows[0].size[0], rows[0].size[1] * 2)); P.paste(rows[0], (0, 0)); P.paste(rows[1], (0, rows[0].size[1]))
        P.save(os.path.join(a.out, f'{name}.png'))
    for c in a.ckpts:
        v = np.array(res[c])
        print(f'REALNEB {c} all {np.nanmean(v[:, 0]):.3f} faint {np.nanmean(v[:, 1]):.3f}  (n={len(v)}, strength {a.strength})', flush=True)


if __name__ == '__main__':
    main()
