"""Run EirinBGE (a checkpoint) and the GraXpert baseline on real stacks; write comparison panels.
    ./py bench/real_eval.py CKPT OUTDIR [--p 0.5] [--files name ...] [--no-gx]
Panels: original | GraXpert (Siril defaults, smoothing 0.5) | ours, each auto-stretched per channel
like Siril's display; plus hard-stretched corner crops.
"""
import argparse, os, sys, time, glob
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'baselines'))
from eirinbge.io import load, autostretch
from eirinbge.core import TorchRunner, predict_background, apply_background
from eirinbge.prep import valid_mask_np
from PIL import Image, ImageDraw

D = os.path.join(R, 'data_cache', 'stacks')
BENCH = {
    'ngc6755': 'example/NGC_6755_348x20s_2026-10-08_S50Pro_IRCUT_stack.fit',
    'ngc6755spcc': 'example/NGC_6755_348x20s_2026-10-08_S50Pro_IRCUT_stack_spcc.fit',
    'm46': D + '/M46S30/M_46_688x10sec_2026-03-01_2026-06-07_2129_og.fit',
    'm86ring': D + '/M86/M_86_____918x20sec_18360s_2026-04-12_1512_og_IRCUT.fit',
    'm74': D + '/M74S50/M_74_420x10sec_2026-01-05_2026-06-05_2149_og.fit',
    'm16': D + '/M16S50Pro/M_16_585x20sec_2026-09-12_2026-10-02_1653_og.fit',
    'm42': 'm42/Stacked_280_M 42_30.0s_LP_20261209-045818.fit',
    'c63': D + '/C 63 S50 Pro_8dc7900b/C_63_910x20sec_2026-10-30_2026-11-03_1504_og.fit',
    'm45': D + '/M45Old/M_45_1089x10sec_2025-12-30_2026-06-07_1504_og.fit',
    'ngc247': D + '/NGC 247 S50 Pro IRCUT 2026-12/NGC_247_1613x20s_2026-10-08_S50Pro_IRCUT_stack.fit',
    'ic1284': D + '/IC1284S50Pro/IC_1284_080x20sec_2026-09-23_2026-10-02_0906_og.fit',
    'm33': D + '/M33S50/M_33_197x10sec_2025-12-16_2026-10-11_1129_og.fit',
    'm66': D + '/M66Shitty/M_66_116x20sec_2026-05-19_2026-06-09_2126_og.fit',
    'm27': D + '/M 27 S50 Pro_8dc7900b/M_27_610x20sec_2026-10-23_2026-10-26_1847_og.fit',
}


def stretch_disp(x, maxdim):
    y = autostretch(x, linked=False)
    y = np.flip(y, 1)
    im = Image.fromarray((np.transpose(y, (1, 2, 0)) * 255 + 0.5).astype(np.uint8))
    s = maxdim / max(im.size)
    return im.resize((int(im.size[0] * s), int(im.size[1] * s)), Image.LANCZOS)


def hard_crop(x, ref, y0, x0, h, w):
    """display-coord crop with a hard stretch (median +- few MAD of ref core) to show steps."""
    d = np.flip(x, 1)[:, y0:y0 + h, x0:x0 + w]
    out = np.empty_like(d)
    C, H, W = ref.shape
    core = np.flip(ref, 1)[:, H // 4:3 * H // 4, W // 4:3 * W // 4]
    for c in range(3):
        med = np.median(d[c][d[c] != 0]) if (d[c] != 0).any() else 0
        s = np.median(np.abs(core[c] - np.median(core[c]))) * 1.4826
        out[c] = np.clip((d[c] - (med - 5 * s)) / (14 * s), 0, 1)
    return Image.fromarray((np.transpose(out, (1, 2, 0)) * 255).astype(np.uint8))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('ckpt'); ap.add_argument('out')
    ap.add_argument('--p', type=float, default=0.5)
    ap.add_argument('--files', nargs='*', default=None)
    ap.add_argument('--no-gx', action='store_true')
    ap.add_argument('--device', default='cuda')
    ap.add_argument('--save-fits', action='store_true')
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    gxdir = os.path.join(R, 'data_cache', 'gx_cache'); os.makedirs(gxdir, exist_ok=True)
    runner = TorchRunner(a.ckpt, a.device)
    names = a.files or list(BENCH)
    for name in names:
        path = BENCH[name] if name in BENCH else name
        path = path if os.path.isabs(path) else os.path.join(R, path)
        x, hdr = load(path)
        if x.shape[0] == 1:
            x = np.repeat(x, 3, 0)
        t = time.time()
        bg, d = predict_background(x, runner, p=a.p)
        ours = apply_background(x, bg)
        t_ours = time.time() - t
        cols = [('original', x), ]
        if not a.no_gx:
            gxf = os.path.join(gxdir, name + '.npy')
            if os.path.exists(gxf):
                gx = np.load(gxf)
            else:
                from graxpert_bge import graxpert_bge
                gx, _ = graxpert_bge(x, smoothing=0.5)
                np.save(gxf, gx)
            cols.append(('GraXpert', gx))
        cols.append((f'EirinBGE p={a.p}', ours))
        ims = [stretch_disp(c[1], 700) for c in cols]
        W_ = sum(i.size[0] for i in ims) + 10 * len(ims)
        H_ = max(i.size[1] for i in ims) + 20
        panel = Image.new('RGB', (W_, H_), (40, 40, 40))
        dr = ImageDraw.Draw(panel); xo = 0
        for (lab, _), im in zip(cols, ims):
            panel.paste(im, (xo, 20)); dr.text((xo + 4, 4), lab, fill=(255, 255, 0)); xo += im.size[0] + 10
        panel.save(os.path.join(a.out, f'{name}_full.png'))
        # corner crops (display coords), 400x400 each, 4 corners, rows = methods
        C, H, W = x.shape
        cs = 360
        crops = [(0, 0), (0, W - cs), (H - cs, 0), (H - cs, W - cs)]
        rows = []
        for lab, img in cols:
            row = Image.new('RGB', (4 * (cs + 6), cs + 16), (40, 40, 40))
            for j, (yy, xx) in enumerate(crops):
                row.paste(hard_crop(img, img, yy, xx, cs, cs), (j * (cs + 6), 16))
            ImageDraw.Draw(row).text((4, 2), lab, fill=(255, 255, 0))
            rows.append(row)
        cp = Image.new('RGB', (rows[0].size[0], sum(r.size[1] for r in rows)))
        for i, r in enumerate(rows):
            cp.paste(r, (0, i * r.size[1]))
        cp.save(os.path.join(a.out, f'{name}_corners.png'))
        if a.save_fits:
            from eirinbge.io import save
            save(os.path.join(a.out, f'{name}_ours.fit'), ours)
        print(f'{name}: {C}x{H}x{W} k={d["k"]} ours {t_ours:.1f}s', flush=True)


if __name__ == '__main__':
    main()
