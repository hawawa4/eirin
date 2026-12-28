"""Crop-first comparison: crop to the data rectangle (as a user would), then run GraXpert and EirinBGE
on the SAME cropped image. Judged on the main part of the image, not the stacking borders.
    ./py bench/crop_eval.py CKPT OUTDIR [--files name ...] [--p 0.5] [--device cpu]
Writes NAME_crop.png (rows: normal autostretch, hard stretch; cols: original | GraXpert | ours) and
prints no-ground-truth flatness metrics.
"""
import argparse, os, sys, time
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'baselines')); sys.path.insert(0, os.path.join(R, 'bench'))
from PIL import Image, ImageDraw
from eirinbge.io import load, autostretch
from eirinbge.core import TorchRunner, predict_background, apply_background
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import crop_first
from real_eval import BENCH


def disp(img, ref, size, hard=False):
    """Linked-per-image autostretch (Siril-like per channel). hard: much stronger stretch."""
    y = autostretch(img) if not hard else hard_stretch(img)
    y = np.clip(np.transpose(y[:, ::-1, :], (1, 2, 0)) * 255, 0, 255).astype(np.uint8)
    im = Image.fromarray(y)
    s = size / max(im.size)
    return im.resize((int(im.size[0] * s), int(im.size[1] * s)), Image.LANCZOS)


def hard_stretch(x):
    out = np.empty_like(x)
    for c in range(x.shape[0]):
        v = x[c][::4, ::4]
        med = np.median(v); mad = np.median(np.abs(v - med)) * 1.4826 + 1e-9
        out[c] = np.clip((x[c] - (med - 3 * mad)) / (14 * mad), 0, 1)
    return out


def flat_metric(x, b=64):
    """Spread of block medians (p95-p5 over channels' mean) in units of pixel noise: lower = flatter."""
    C, H, W = x.shape
    h, w = H // b, W // b
    r = []
    for c in range(C):
        a = x[c, :h * b, :w * b].reshape(h, b, w, b).transpose(0, 2, 1, 3).reshape(h, w, -1)
        med = np.median(a, -1)
        d = x[c, 1:, :] - x[c, :-1, :]
        sig = np.median(np.abs(d - np.median(d))) * 1.4826 / np.sqrt(2) + 1e-12
        r.append((np.percentile(med, 95) - np.percentile(med, 5)) / sig * np.sqrt(b * b))
    return float(np.mean(r))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('ckpt'); ap.add_argument('out')
    ap.add_argument('--files', nargs='*', default=['ngc6755', 'm74', 'm16', 'c63', 'm33', 'm27'])
    ap.add_argument('--p', type=float, default=0.5); ap.add_argument('--device', default='cpu')
    ap.add_argument('--ref', default=None, help='second stage-A ckpt to compare')
    ap.add_argument('--passes', type=int, default=1); ap.add_argument('--ref_passes', type=int, default=1)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    runner = TorchRunner(a.ckpt, a.device)
    ref = TorchRunner(a.ref, a.device) if a.ref else None
    from eirinbge.pipeline import run_bge
    from graxpert_bge import graxpert_bge
    for name in a.files:
        x, _ = load(BENCH[name] if os.path.isabs(BENCH[name]) else os.path.join(R, BENCH[name]))
        if x.shape[0] == 1:
            x = np.repeat(x, 3, 0)
        box = crop_first(x, valid_mask_np(x))
        if box is not None:
            y0, x0, h, w = box
            x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
        t = time.time()
        gx, _ = graxpert_bge(x, smoothing=0.5)
        tg = time.time() - t; t = time.time()
        ours = run_bge(x, runner, preserve=a.p, edges=True, crop=False, passes=a.passes)[0]
        to = time.time() - t
        cols = [('original (cropped)', x), ('GraXpert', gx)]
        if ref is not None:
            cols.append(('EirinBGE (ref ckpt)', run_bge(x, ref, preserve=a.p, edges=True, crop=False, passes=a.ref_passes)[0]))
        cols.append((f'EirinBGE p={a.p} x{a.passes}', ours))
        rows = []
        for hard in (False, True):
            ims = [disp(c[1], x, 640, hard) for c in cols]
            row = Image.new('RGB', (sum(i.size[0] + 8 for i in ims), max(i.size[1] for i in ims) + 18), (40, 40, 40))
            xo = 0; dr = ImageDraw.Draw(row)
            for (lab, _), im in zip(cols, ims):
                row.paste(im, (xo, 18)); dr.text((xo + 4, 3), lab + (' [hard stretch]' if hard else ''), fill=(255, 255, 0))
                xo += im.size[0] + 8
            rows.append(row)
        P = Image.new('RGB', (rows[0].size[0], rows[0].size[1] * 2))
        P.paste(rows[0], (0, 0)); P.paste(rows[1], (0, rows[0].size[1]))
        P.save(os.path.join(a.out, f'{name}_crop.png'))
        print(f'{name} box={box} flat: ' + ' '.join(f'{lab.split()[0] if lab != "EirinBGE (ref ckpt)" else "ref"} {flat_metric(im):.0f}' for lab, im in cols)
              + f'  (gx {tg:.1f}s, ours {to:.1f}s)', flush=True)


if __name__ == '__main__':
    main()
