"""Checkpoint picking panel: the two failure modes side by side, one row per checkpoint.
  - NGC 6755 at preserve 0.5: colour blotches in a Milky Way field (main-area quality)
  - M45 at preserve 0.75: faint reflection nebulosity (Merope) must survive
    ./py bench/pick.py OUT.png CKPT [CKPT ...]
Also prints a chroma-blotch number for NGC 6755 (std of medium-scale chroma of the output, in noise units;
lower = more neutral) and a Merope retention number (nebula-region excess vs surroundings, relative to GraXpert).
"""
import os, sys
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'bench')); sys.path.insert(0, os.path.join(R, 'baselines'))
from PIL import Image, ImageDraw
from eirinbge.io import load
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import crop_first, run_bge
from eirinbge.core import TorchRunner
from real_eval import BENCH
from crop_eval import disp


def cropped(name):
    x, _ = load(BENCH[name] if os.path.isabs(BENCH[name]) else os.path.join(R, BENCH[name]))
    b = crop_first(x, valid_mask_np(x))
    if b:
        y0, x0, h, w = b
        x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
    return x


def chroma_blotch(o, b=64):
    C, H, W = o.shape
    h, w = H // b, W // b
    m = np.median(o[:, :h * b, :w * b].reshape(C, h, b, w, b).transpose(0, 1, 3, 2, 4).reshape(C, h, w, -1), -1)
    ch = m - m.mean(0, keepdims=True)
    d = o[:, 1:, :] - o[:, :-1, :]
    sig = np.median(np.abs(d - np.median(d))) * 1.4826 / np.sqrt(2) / b
    return float(np.mean([np.std(ch[c][1:-1, 1:-1]) for c in range(C)]) / sig)


def neb_mask(ref, bb=32):
    lum = ref.mean(0); H, W = lum.shape; h, w = H // bb, W // bb
    med = np.median(lum[:h * bb, :w * bb].reshape(h, bb, w, bb).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
    sky = np.median(med)
    return med > sky + 3 * np.median(np.abs(med - sky)) * 1.4826, med, sky


def retention(o, mask, med_ref, sky_ref, bb=32):
    lum = o.mean(0); H, W = lum.shape; h, w = H // bb, W // bb
    mb = np.median(lum[:h * bb, :w * bb].reshape(h, bb, w, bb).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
    return float((np.mean(mb[mask]) - np.median(mb)) / max(1e-12, np.mean(med_ref[mask]) - sky_ref))


def main():
    out = sys.argv[1]; cks = sys.argv[2:]
    from graxpert_bge import graxpert_bge
    xa, xb, xc = cropped('ngc6755'), cropped('m45'), cropped('ngc247')
    gxc, _ = graxpert_bge(xc, smoothing=0.5)
    mc, medc, skyc = neb_mask(gxc)
    gxb, _ = graxpert_bge(xb, smoothing=0.5)
    # Merope region: where GraXpert's output exceeds a heavily smoothed version of itself? Use the
    # GraXpert-kept large-scale excess in the lower-left quadrant around the cluster as the reference mask.
    lum = gxb.mean(0)
    H, W = lum.shape
    bb = 32; h, w = H // bb, W // bb
    med = np.median(lum[:h * bb, :w * bb].reshape(h, bb, w, bb).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
    sky = np.median(med)
    neb = med > sky + 3 * np.median(np.abs(med - sky)) * 1.4826
    rows = []
    for ck in cks:
        r = TorchRunner(ck, 'cpu')
        oa = run_bge(xa, r, preserve=0.5, edges=True, crop=False)[0]
        ob = run_bge(xb, r, preserve=0.75, edges=True, crop=False)[0]
        mb = np.median(ob.mean(0)[:h * bb, :w * bb].reshape(h, bb, w, bb).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
        ret = (np.mean(mb[neb]) - np.median(mb)) / max(1e-12, np.mean(med[neb]) - sky)
        cb = chroma_blotch(oa)
        oc = run_bge(xc, r, preserve=0.5, edges=True, crop=False)[0]
        rc = retention(oc, mc, medc, skyc)
        print(f'{ck}: ngc6755 chroma blotch {cb:.2f}  m45 nebula retention vs GraXpert {ret:.2f}  ngc247 galaxy retention {rc:.2f}', flush=True)
        ims = [disp(oa, None, 420, hard=True), disp(ob, None, 520, hard=True), disp(oc, None, 420, hard=True)]
        row = Image.new('RGB', (sum(i.size[0] + 8 for i in ims), max(i.size[1] for i in ims) + 18), (40, 40, 40))
        xo = 0
        for im in ims:
            row.paste(im, (xo, 18)); xo += im.size[0] + 8
        ImageDraw.Draw(row).text((4, 3), f'{ck}  blotch {cb:.2f}  merope {ret:.2f}  ngc247 {rc:.2f}', fill=(255, 255, 0))
        rows.append(row)
    P = Image.new('RGB', (max(r.size[0] for r in rows), sum(r.size[1] for r in rows)), (40, 40, 40))
    y = 0
    for r_ in rows:
        P.paste(r_, (0, y)); y += r_.size[1]
    P.save(out)


if __name__ == '__main__':
    main()
