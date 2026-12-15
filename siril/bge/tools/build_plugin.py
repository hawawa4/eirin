"""Assemble dist/EirinBGE.py (single file) + model weights (fp16 .pt and .onnx) + the optional GraXpert helper.
    ./py tools/build_plugin.py CKPT [--version 0.1.0] [--no-onnx] [--out dist]
"""
import argparse, os, re, shutil, sys
import torch

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, 'train'))
from model import BGNet

ap = argparse.ArgumentParser()
ap.add_argument('ckA')
ap.add_argument('--version', default='0.1.0'); ap.add_argument('--no-onnx', action='store_true')
ap.add_argument('--out', default=os.path.join(ROOT, 'dist'))
a = ap.parse_args()
os.makedirs(a.out, exist_ok=True)


def strip_header(src):
    lines = src.splitlines()
    out, in_doc, i = [], False, 0
    if lines and lines[0].startswith('"""'):
        if lines[0].count('"""') == 2:
            i = 1
        else:
            i = 1
            while i < len(lines) and '"""' not in lines[i]:
                i += 1
            i += 1
    for l in lines[i:]:
        if re.match(r'^(import|from) (numpy|torch|__future__)', l):
            continue
        if re.match(r'^\s*from \.\w* ?import', l):          # package-relative imports (inlined already)
            ind = re.match(r'^(\s*)', l).group(1)
            if ind:
                out.append(ind + 'pass')
            continue
        if re.match(r'^import (math|sys|os)$', l):
            continue
        out.append(l)
    return '\n'.join(out).strip('\n')


tmpl = open(os.path.join(ROOT, 'plugin', 'EirinBGE.tmpl.py')).read().replace('@@VERSION@@', a.version)
for ind, path in re.findall(r'@@INLINE(_INDENT)? ([^@]+)@@', tmpl):
    code = strip_header(open(os.path.join(ROOT, path)).read())
    if ind:
        code = '\n'.join(('    ' + l) if l.strip() else '' for l in code.splitlines())
    tmpl = tmpl.replace(f'@@INLINE{ind} {path}@@', code)
open(os.path.join(a.out, 'EirinBGE.py'), 'w').write(tmpl)


def export(ck_path, cls, stem, n_in, n_cond, hw):
    ck = torch.load(ck_path, map_location='cpu')
    sd = {k: v.half() for k, v in ck['model'].items()}
    torch.save({'model': sd, 'ch': list(ck['ch']), 'version': a.version}, os.path.join(a.out, stem + '.pt'))
    if a.no_onnx:
        return
    m = cls(ch=tuple(ck['ch'])).eval(); m.load_state_dict(ck['model'])
    x = torch.rand(1, n_in, *hw); c = torch.rand(1, n_cond)
    torch.onnx.export(m, (x, c), os.path.join(a.out, stem + '.onnx'), input_names=['feat', 'cond'],
                      output_names=['out'], dynamic_axes={'feat': {0: 'n', 2: 'h', 3: 'w'}, 'cond': {0: 'n'},
                                                          'out': {0: 'n', 2: 'h', 3: 'w'}}, opset_version=17, dynamo=False)


export(a.ckA, BGNet, 'EirinBGE_global', 6, 2, (256, 192))
shutil.copy(os.path.join(ROOT, 'plugin', 'EirinBGE_graxpert.py'), a.out)   # optional GPL-3.0 helper
shutil.copy(os.path.join(ROOT, 'LICENSES', 'GPL-3.0.txt'), os.path.join(a.out, 'LICENSE-GPL-3.0.txt'))
for f in ('README.md', 'LICENSE'):
    p = os.path.join(ROOT, f)
    if os.path.exists(p):
        shutil.copy(p, a.out)
print('built', a.out, sorted(os.listdir(a.out)))
