"""Generate docs/benchmark.md + docs/img/*.png from cached bench outputs.
    ./py tools/make_report.py ss_v4f_s0.6 ss_v4f_s1.0 graxpert_s0.5 graxpert_s1.0 cc_a0.5 cc_a0.9

Metrics use all bench images; comparison panels are written only for PANELS (env, comma-separated
<image>_<a|b>, default m27_str_a,m15_lin_a). PANELS=all writes every image's a and b panels."""
import glob, os, sys
import numpy as np
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..', 'bench'))
from metrics import Reference, evaluate
from viz import panel

methods = sys.argv[1:]
PANELS = os.environ.get('PANELS', 'm27_str_a,m15_lin_a').split(',')
LABEL = {'graxpert': 'GraXpert', 'cc': 'CosmicClarity', 'ss': 'EirinSharpStar'}
def label(m):
    p = m.split('_')
    if p[0] == 'ss':
        return f"EirinSharpStar {p[-1].replace('s', '').replace(':', ' neb ')}"
    return f"{LABEL.get(p[0], p[0])} {p[-1]}"

os.makedirs('docs/img', exist_ok=True)
rows = []
for f in sorted(glob.glob('data_cache/bench/*.npy')):
    name = os.path.basename(f)[:-4]
    lin = name.endswith('_lin')
    x = np.load(f); ref = Reference(x)
    imgs, labels = [x], ['original']
    for m in methods:
        p = f'data_cache/bench_out/{name}__{m}.npy'
        if not os.path.exists(p):
            continue
        y = np.load(p)
        r = evaluate(ref, y, lin); r.update(image=name, method=m); rows.append(r)
        imgs.append(y); labels.append(label(m))
    # two crops: a bright star region and a crowded/faint region
    for tag, i in (('a', len(ref.pos) // 10), ('b', len(ref.pos) // 2)):
        if len(ref.pos) == 0 or (PANELS != ['all'] and f'{name}_{tag}' not in PANELS):
            continue
        cy, cx = (int(np.clip(v, 48, 1024 - 48)) for v in ref.pos[i])
        panel(imgs, labels, crop=(cy - 48, cx - 48, 96), zoom=3, stretch_ref=x if lin else None).save(f'docs/img/{name}_{tag}.png')

keys = [('fwhm_ratio', 'FWHM ratio', '↓'), ('fwhm_r_faint', 'faint', '↓'), ('fwhm_r_bright', 'bright', '↓'),
        ('flux_ratio', 'flux ratio', '≈1'), ('flux_iqr', 'flux spread', '↓'), ('ring_med', 'dark ring σ', '≈0'),
        ('color_shift', 'colour shift', '↓'), ('noise_ratio', 'noise ratio', '≈1'), ('bg_change', 'bg change σ', '↓'),
        ('new_sources_per_mpx', 'new sources/Mpx', '↓')]
out = ['# EirinSharpStar benchmark', '',
       'Six real Seestar S50/S50 Pro stacks, 1024×1024 centre crops, linear (after SPCC) and the user\'s',
       'final stretched (PROCESSED) versions. All metrics are measured on the same stars detected in the',
       'original. FWHM ratio < 1 = tighter stars. Flux ratio only for linear data. "dark ring σ" = change',
       'of the deepest point of the radial profile around stars (negative = dark rings introduced),',
       '"bg change σ" = RMS change of star-free background in noise units, "new sources" = strong compact',
       'sources in the output where the original had no signal (hallucinations).', '']
for kind, title in (('lin', 'Linear images'), ('str', 'Stretched images')):
    out += [f'## {title} (mean over 6 images)', '',
            '| method | ' + ' | '.join(f'{k[1]} {k[2]}' for k in keys) + ' |',
            '|---|' + '---|' * len(keys)]
    for m in methods:
        rs = [r for r in rows if r['method'] == m and r['image'].endswith(kind)]
        if not rs:
            continue
        vals = [np.nanmean([r[k[0]] for r in rs]) for k in keys]
        out.append(f'| {label(m)} | ' + ' | '.join('–' if np.isnan(v) else f'{v:.3f}' for v in vals) + ' |')
    out.append('')
out += ['## Visual comparisons', '', 'Crops at 3× zoom (linear images auto-stretched identically for display).', '']
for f in sorted(glob.glob('docs/img/*_[ab].png')):
    n = os.path.basename(f)[:-4]
    out += [f'### {n[:-2]}', '', f'![{n}](img/{n}.png)', '']
open('docs/benchmark.md', 'w').write('\n'.join(out))
print('\n'.join(out[:40]))
