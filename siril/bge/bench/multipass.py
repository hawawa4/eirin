"""Does applying the model 2-3 times (like re-running GraXpert) help?
    ./gpu bench/multipass.py OUTDIR CKPT [--names m33 ngc247 ...] [--preserve 0.5] [--passes 3]
Per image: hard-stretch panel original | 1 pass | 2 passes | 3 passes, and per pass the flatness metric
(lower = flatter, but also lowered by removing real objects) and how much the extra pass changed the
image (spread of block medians of the difference, pixel-noise units).
"""
import argparse, os, sys
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path[:0] = [R, os.path.join(R, 'bench'), os.path.join(R, 'baselines')]
from PIL import Image, ImageDraw
from eirinbge.pipeline import run_bge
from eirinbge.core import TorchRunner
from crop_eval import disp, flat_metric
from pick import cropped


def change(a, b, bsz=64):
    d = (a - b).mean(0); C = a.shape[0]
    H, W = d.shape; h, w = H // bsz, W // bsz
    m = np.median(d[:h * bsz, :w * bsz].reshape(h, bsz, w, bsz).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
    x = a.mean(0); dd = x[1:] - x[:-1]
    sig = np.median(np.abs(dd - np.median(dd))) * 1.4826 / np.sqrt(2) / bsz
    return float((np.percentile(m, 95) - np.percentile(m, 5)) / sig)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('out'); ap.add_argument('ckpt')
    ap.add_argument('--names', nargs='+', default=['m33', 'ngc247', 'm45', 'ngc6755', 'c63', 'm16'])
    ap.add_argument('--preserve', type=float, default=0.5); ap.add_argument('--passes', type=int, default=3)
    ap.add_argument('--device', default='cuda'); ap.add_argument('--size', type=int, default=520)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    r = TorchRunner(a.ckpt, device=a.device)
    for n in a.names:
        x = cropped(n)
        outs = [x]
        for i in range(a.passes):
            outs.append(run_bge(outs[-1], r, preserve=a.preserve, edges=True, crop=False)[0])
        line = [f'{n:8s} flat ' + ' '.join(f'{flat_metric(o):7.1f}' for o in outs)]
        line.append('| change by pass ' + ' '.join(f'{change(outs[i], outs[i + 1]):6.1f}' for i in range(1, a.passes)))
        print(*line, flush=True)
        ims = [disp(o, None, a.size, hard=True) for o in outs]
        W = sum(i.size[0] for i in ims) + 6 * len(ims); H = max(i.size[1] for i in ims) + 16
        can = Image.new('RGB', (W, H), (30, 30, 30)); dr = ImageDraw.Draw(can); xo = 0
        for j, im in enumerate(ims):
            can.paste(im, (xo, 16)); dr.text((xo + 3, 2), 'original' if j == 0 else f'{j} pass{"es" if j > 1 else ""}', fill=(255, 255, 0))
            xo += im.size[0] + 6
        can.save(os.path.join(a.out, f'{n}_passes.png'))


if __name__ == '__main__':
    main()
