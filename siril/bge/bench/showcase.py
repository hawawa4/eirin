"""Comparison images and numbers for docs/WHY.md: Original | GraXpert | EirinBGE on the same cropped stack.
    ./py bench/showcase.py OUTDIR CKPT [--strength 0.67] [--images ngc6755 ngc247 ...] [--device cpu]
Every benchmark stack is processed (flatness numbers for all, printed and saved to OUTDIR/flatness.json);
images (JPEG, top row: Siril's default unlinked autostretch, bottom row: hard stretch) only for --images.
GraXpert = Siril's GraXpert-AI script defaults (AI model 1.0.1, subtraction, smoothing 0.5), see baselines/.
"""
import argparse, json, os, sys
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path[:0] = [R, os.path.join(R, 'bench'), os.path.join(R, 'baselines')]
from PIL import Image, ImageDraw, ImageFont
from eirinbge.pipeline import run_bge
from eirinbge.core import TorchRunner
from crop_eval import disp, flat_metric, hard_stretch
from eirinbge.io import autostretch
from pick import cropped
from graxpert_bge import graxpert_bge

ALL = ['ngc6755', 'm46', 'm86ring', 'm74', 'm16', 'c63', 'm45', 'ngc247', 'ic1284', 'm33', 'm66', 'm27']
FONT = '/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf'


def panel(cols, width):
    tw = (width - 2 * 6) // len(cols)
    rows = []
    def show(img, hard):
        y = hard_stretch(img) if hard else autostretch(img, linked=False)
        return Image.fromarray(np.clip(np.transpose(y[:, ::-1, :], (1, 2, 0)) * 255, 0, 255).astype(np.uint8))
    for hard in (False, True):
        rows.append([show(im, hard) for _, im in cols])
    th = int(rows[0][0].size[1] * tw / rows[0][0].size[0])
    lab = 34
    H = lab + 2 * th + 6
    can = Image.new('RGB', (width, H), (24, 24, 24))
    dr = ImageDraw.Draw(can)
    try:
        font = ImageFont.truetype(FONT, 22)
    except OSError:
        font = ImageFont.load_default()
    for j, (name, _) in enumerate(cols):
        x0 = j * (tw + 6)
        dr.text((x0 + 8, 6), name, fill=(235, 235, 235), font=font)
        for i in range(2):
            can.paste(rows[i][j].resize((tw, th), Image.LANCZOS), (x0, lab + i * (th + 6)))
    return can


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('out'); ap.add_argument('ckpt')
    ap.add_argument('--strength', type=float, default=0.67)
    ap.add_argument('--images', nargs='*', default=['ngc6755', 'ngc247', 'c63', 'm16', 'm33'])
    ap.add_argument('--names', nargs='*', default=ALL)
    ap.add_argument('--no_json', action='store_true')
    ap.add_argument('--device', default='cpu'); ap.add_argument('--width', type=int, default=1500)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    r = TorchRunner(a.ckpt, device=a.device)
    res = {}
    for n in a.names:
        x = cropped(n)
        gx = graxpert_bge(x, smoothing=0.5)[0].astype(np.float32)
        ours = run_bge(x, r, edges=True, crop=False, strength=a.strength)[0]
        res[n] = {k: flat_metric(v) for k, v in (('original', x), ('graxpert', gx), ('eirinbge', ours))}
        print(n, json.dumps({k: round(v) for k, v in res[n].items()}), flush=True)
        if n in a.images:
            im = panel([('Original (cropped)', x), ('GraXpert', gx), ('EirinBGE', ours)], a.width)
            im.save(os.path.join(a.out, f'{n}.jpg'), quality=86, optimize=True)
    if not a.no_json:
        json.dump(res, open(os.path.join(a.out, 'flatness.json'), 'w'), indent=1)


if __name__ == '__main__':
    main()
