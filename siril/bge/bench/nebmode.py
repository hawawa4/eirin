"""Large-nebula mode prototype: one checkpoint, several interior-smoothing settings (pipeline smooth=(sigma, edge)),
scored on everything that matters for choosing the plugin's options:
  RS     medium-scale structure kept vs GraXpert on the real nebula stacks (data_cache/realneb), as bench/realneb.py
  MEROPE M45 nebula retention vs GraXpert (preserve 0.75), as bench/pick.py
  BLOTCH NGC 6755 chroma blotch (preserve 0.5), as bench/pick.py
  FLAT   flatness on the 12 benchmark stacks (whole frame, and BORDER = blocks within 12% of an edge), as bench/flat.py
  INJ    gradient-injection residual (rms / p95), as bench/inject.py, 1 injection per image
Panels (full frame, so edge bands are visible): OUT/<name>.png = original | GraXpert | each variant.
    ./py bench/nebmode.py OUT CKPT [--variants none 0.15,0.08 ...] [--strength 0.67] [--skip_inject]
"""
import argparse, glob, os, sys, json
import numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path[:0] = [R, os.path.join(R, 'bench'), os.path.join(R, 'baselines'), os.path.join(R, 'train')]
from PIL import Image, ImageDraw
from eirinbge.io import load
from eirinbge.core import TorchRunner
from eirinbge.prep import valid_mask_np
from eirinbge.pipeline import crop_first, run_bge, coverage_crop, block_noise
from crop_eval import disp, flat_metric
from realneb import bandpass, DIR as NEBDIR
from pick import cropped, chroma_blotch
from real_eval import BENCH
from flat import FILES
import inject


def border_flat(x, frac=0.12, b=64):
    """flat_metric restricted to 64-px blocks whose centre lies within frac x the smaller side of an edge."""
    C, H, W = x.shape
    h, w = H // b, W // b
    cy = (np.arange(h) + 0.5) * b; cx = (np.arange(w) + 0.5) * b
    e = np.minimum(np.minimum(cy, H - cy)[:, None], np.minimum(cx, W - cx)[None, :])
    sel = e < frac * min(H, W)
    r = []
    for c in range(C):
        med = np.median(x[c, :h * b, :w * b].reshape(h, b, w, b).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)[sel]
        d = x[c, 1:, :] - x[c, :-1, :]
        sig = np.median(np.abs(d - np.median(d))) * 1.4826 / np.sqrt(2) + 1e-12
        r.append((np.percentile(med, 95) - np.percentile(med, 5)) / sig * b)
    return float(np.mean(r))


def parse_variant(s):
    """none | sigma,edge[,deg[,along]] (our model, interior smoothing) | gx | gx+chroma | gx+none | gx+<smoothing> |
    gx+combo:<smoothing>. gx...: GraXpert first, then our model on its result: full, colour only (GraXpert's
    brightness kept), or combo = colour from our full correction + brightness from the smoothed one."""
    if s.startswith('gx'):
        rest = s[3:]
        if not rest:
            return 'GraXpert-only', ('gx', 'only', None)
        if rest == 'chroma':
            return 'gx+colour', ('gx', 'chroma', None)
        if rest.startswith('combo:'):                    # colour: our full correction; brightness: smoothed only
            lab, sm = parse_variant(rest[6:])
            return 'gx+colour+' + lab, ('gx', 'combo', sm)
        lab, sm = parse_variant(rest)
        return 'gx+' + lab, ('gx', 'full', sm)
    if s == 'none':
        return 'plain', None
    t = [float(v) for v in s.split(',')]
    lab = f's{t[0]:g}e{t[1]:g}' + (f'd{int(t[2])}' if len(t) > 2 and t[2] else '') + (f'b{t[3]:g}' if len(t) > 3 and t[3] else '')
    return lab, tuple(t)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('out'); ap.add_argument('ckpt')
    ap.add_argument('--variants', nargs='+', default=['none', '0.08,0.06', '0.15,0.06', '0.15,0.12', '0.3,0.08'])
    ap.add_argument('--strength', type=float, default=0.67); ap.add_argument('--size', type=int, default=380)
    ap.add_argument('--skip_inject', action='store_true'); ap.add_argument('--skip_flat', action='store_true')
    ap.add_argument('--device', default='cpu')
    ap.add_argument('--neb_names', nargs='*', default=None, help='subset of data_cache/realneb (quick tests)')
    ap.add_argument('--flat_files', nargs='*', default=FILES); ap.add_argument('--inj_names', nargs='*', default=inject.NAMES)
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    from graxpert_bge import graxpert_bge
    r = TorchRunner(a.ckpt, a.device)
    V = [parse_variant(s) for s in a.variants]
    def run(x, sm, **kw):
        if isinstance(sm, tuple) and sm and sm[0] == 'gx':
            _, mode, s2 = sm
            g = graxpert_bge(x, smoothing=0.5)[0]
            if mode == 'only':
                return g
            if mode == 'combo':
                df = g - run_bge(g, r, edges=True, crop=False, **kw)[0]
                ds = g - run_bge(g, r, edges=True, crop=False, smooth=s2, **kw)[0]
                return (g - (df - df.mean(0, keepdims=True)) - ds.mean(0, keepdims=True)).astype(np.float32)
            o = run_bge(g, r, edges=True, crop=False, smooth=s2, **kw)[0]
            if mode == 'chroma':                       # keep GraXpert's brightness, take only our colour correction
                d = g - o
                return (g - (d - d.mean(0, keepdims=True))).astype(np.float32)
            return o
        return run_bge(x, r, edges=True, crop=False, smooth=sm, **kw)[0]
    res = {lab: {} for lab, _ in V}

    # real nebulae: structure kept vs GraXpert + full-frame panels
    for fn in sorted(glob.glob(os.path.join(NEBDIR, '*.fit'))):
        name = os.path.basename(fn).split('_')[2].replace(' ', '')
        if a.neb_names and name not in a.neb_names:
            continue
        x, _ = load(fn)
        if x.shape[0] == 1:
            x = np.repeat(x, 3, 0)
        box = crop_first(x, valid_mask_np(x))
        if box is not None:
            y0, x0, h, w = box
            x = np.ascontiguousarray(x[:, y0:y0 + h, x0:x0 + w])
        gx, _ = graxpert_bge(x, smoothing=0.5)
        g_bp = bandpass(gx)
        hb, wb = g_bp.shape
        inner = (np.minimum(np.minimum(np.arange(hb), np.arange(hb)[::-1])[:, None],
                            np.minimum(np.arange(wb), np.arange(wb)[::-1])[None]) >= 0.15 * min(hb, wb))
        cols = [('original', x), ('GraXpert', gx)]
        for lab, sm in V:
            o = run(x, sm, strength=a.strength)
            st = float((bandpass(o) * g_bp).sum() / max(1e-30, (g_bp * g_bp).sum()))
            sti = float((bandpass(o) * g_bp)[inner].sum() / max(1e-30, (g_bp * g_bp)[inner].sum()))
            res[lab][f'RS_{name}'] = st; res[lab][f'RI_{name}'] = sti
            print(f'RS {lab} {name} {st:.3f} inner {sti:.3f}', flush=True)
            cols.append((lab, o))
        ims = [disp(im, x, a.size, True) for _, im in cols]
        row = Image.new('RGB', (sum(i.size[0] + 6 for i in ims), max(i.size[1] for i in ims) + 16), (40, 40, 40))
        xo = 0; dr = ImageDraw.Draw(row)
        for (lab, _), im in zip(cols, ims):
            row.paste(im, (xo, 16)); dr.text((xo + 4, 2), lab, fill=(255, 255, 0)); xo += im.size[0] + 6
        row.save(os.path.join(a.out, f'{name}.png'))

    # Merope + NGC 6755 blotch
    xa, xb = cropped('ngc6755'), cropped('m45')
    gxb, _ = graxpert_bge(xb, smoothing=0.5)
    lum = gxb.mean(0); H, W = lum.shape; bb = 32; h, w = H // bb, W // bb
    blk = lambda l: np.median(l[:h * bb, :w * bb].reshape(h, bb, w, bb).transpose(0, 2, 1, 3).reshape(h, w, -1), -1)
    med = blk(lum); sky = np.median(med)
    neb = med > sky + 3 * np.median(np.abs(med - sky)) * 1.4826
    for lab, sm in V:
        mb = blk(run(xb, sm, preserve=0.75).mean(0))
        res[lab]['merope'] = float((np.mean(mb[neb]) - np.median(mb)) / max(1e-12, np.mean(med[neb]) - sky))
        res[lab]['blotch'] = chroma_blotch(run(xa, sm, preserve=0.5))
        print(f'MEROPE {lab} {res[lab]["merope"]:.3f}  BLOTCH {res[lab]["blotch"]:.2f}', flush=True)

    # flatness, whole frame and border band
    if not a.skip_flat:
        for lab, _ in V:
            res[lab]['flat'] = []; res[lab]['border'] = []
        for name in a.flat_files:
            x = cropped(name)
            if x.shape[0] == 1:
                x = np.repeat(x, 3, 0)
            for lab, sm in V:
                o = run(x, sm, preserve=0.5, passes=2)
                res[lab]['flat'].append(flat_metric(o)); res[lab]['border'].append(border_flat(o))
                print(f'FLAT {lab} {name} {res[lab]["flat"][-1]:.1f} border {res[lab]["border"][-1]:.1f}', flush=True)
        for lab, _ in V:
            res[lab]['flat'] = float(np.mean(res[lab]['flat'])); res[lab]['border'] = float(np.mean(res[lab]['border']))

    # gradient injection
    if not a.skip_inject:
        acc = {lab: [] for lab, _ in V}
        for name in a.inj_names:
            path = BENCH[name]; path = path if os.path.isabs(path) else os.path.join(R, path)
            x, _ = load(path)
            if x.shape[0] == 1:
                x = np.repeat(x, 3, 0)
            v = valid_mask_np(x)
            y0, x0, hh, ww = coverage_crop(x, v)
            x = np.ascontiguousarray(x[:, y0:y0 + hh, x0:x0 + ww]); v = valid_mask_np(x)
            sig = float(np.nanmedian(block_noise(x, v, 16))); skyv = float(np.median(x[:, v]))
            g, gv = inject.make_injection(hh, ww, 1000, skyv * 0.6)
            xi = np.where(gv[None], x + g, 0).astype(np.float32)
            for lab, sm in V:
                s = inject.score(run(xi, sm, preserve=0.5), run(x, sm, preserve=0.5), v & gv, sig)
                acc[lab].append((s['rms'], s['p95']))
                print(f'INJ {lab} {name} {s["rms"]:.1f} {s["p95"]:.1f}', flush=True)
        for lab, _ in V:
            res[lab]['inj_rms'], res[lab]['inj_p95'] = (float(t) for t in np.mean(acc[lab], 0))

    for lab, _ in V:
        rs = {k[3:]: v for k, v in res[lab].items() if k.startswith('RS_') and k[3:] not in ('witch_deep', 'mean')}
        ri = {k[3:]: v for k, v in res[lab].items() if k.startswith('RI_') and k[3:] not in ('witch_deep', 'mean')}
        res[lab]['RS_witch_deep'] = rs.get('NGC1909deep', np.nan); res[lab]['RI_witch_deep'] = ri.get('NGC1909deep', np.nan)
        res[lab]['RS_mean'] = float(np.mean(list(rs.values()))); res[lab]['RI_mean'] = float(np.mean(list(ri.values())))
        print('SUMMARY', lab, json.dumps({k: (round(v, 3) if isinstance(v, float) else v) for k, v in res[lab].items()}), flush=True)
    json.dump(res, open(os.path.join(a.out, 'summary.json'), 'w'), indent=1)


if __name__ == '__main__':
    main()
