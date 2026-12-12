"""Evaluate all cached method outputs against originals; print table, save panels.
    ./py bench/evaluate.py [method_substring_filter...]"""
import glob, os, sys, json
import numpy as np
sys.path.insert(0, os.path.dirname(__file__))
from metrics import Reference, evaluate
from viz import panel

filters = sys.argv[1:]
VIEW = os.environ.get('VIEW', 'data_cache/panels')
os.makedirs(VIEW, exist_ok=True)
rows = []
for f in sorted(glob.glob('data_cache/bench/*.npy')):
    name = os.path.basename(f)[:-4]
    x = np.load(f)
    ref = Reference(x)
    lin = name.endswith('_lin')
    outs = sorted(glob.glob(f'data_cache/bench_out/{name}__*.npy'))
    outs = [o for o in outs if not filters or any(k in o for k in filters)]
    imgs, labels = [x], ['original']
    for o in outs:
        meth = o.split('__')[1][:-4]
        y = np.load(o)
        r = evaluate(ref, y, lin)
        r.update(image=name, method=meth)
        rows.append(r)
        imgs.append(y); labels.append(meth)
    # panel: a crop centred on a moderately bright star region
    cy, cx = 512, 512
    if len(ref.pos):
        i = len(ref.pos) // 3
        cy, cx = int(np.clip(ref.pos[i][0], 64, 960)), int(np.clip(ref.pos[i][1], 64, 960))
    panel(imgs, labels, crop=(cy - 64, cx - 64, 128), zoom=3, stretch_ref=x if lin else None).save(f'{VIEW}/{name}.png')

keys = ['fwhm_after', 'fwhm_ratio', 'fwhm_r_faint', 'fwhm_r_bright', 'flux_ratio', 'flux_iqr', 'ring_med', 'ring_bad_frac', 'color_shift', 'noise_ratio', 'bg_change', 'new_sources_per_mpx']
print(f"{'image':12s} {'method':22s} " + ' '.join(f'{k[:11]:>11s}' for k in keys))
for r in rows:
    print(f"{r['image']:12s} {r['method']:22s} " + ' '.join(f'{r[k]:11.3f}' for k in keys))
# summary per method (mean over images, split lin/str)
print('\nSUMMARY (mean over images)')
meths = sorted(set(r['method'] for r in rows))
for kind in ('lin', 'str'):
    for m in meths:
        rs = [r for r in rows if r['method'] == m and r['image'].endswith(kind)]
        if not rs: continue
        print(f"{kind:4s} {m:22s} " + ' '.join(f'{np.nanmean([r[k] for r in rs]):11.3f}' for k in keys))
json.dump(rows, open('data_cache/eval_rows.json', 'w'), indent=1)
