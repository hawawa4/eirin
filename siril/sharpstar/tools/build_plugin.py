"""Assemble dist/EirinSharpStar/EirinSharpStar.py (single file) + model weights.
    ./py tools/build_plugin.py runs/v1/model_30000.pt [version]"""
import os, re, shutil, sys
import torch

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ck_path = sys.argv[1]
version = sys.argv[2] if len(sys.argv) > 2 else '0.1.0'
out_dir = os.path.join(ROOT, 'dist', 'EirinSharpStar')
os.makedirs(out_dir, exist_ok=True)


def strip_header(src):
    # drop module docstring + imports that the plugin already provides
    lines = src.splitlines()
    out, in_doc = [], False
    for i, l in enumerate(lines):
        if i == 0 and l.startswith('"""'):
            in_doc = not (l.count('"""') == 2)
            continue
        if in_doc:
            if '"""' in l:
                in_doc = False
            continue
        if re.match(r'^(import|from) (numpy|torch|__future__)', l):
            continue
        out.append(l)
    return '\n'.join(out).strip('\n')


tmpl = open(os.path.join(ROOT, 'plugin', 'EirinSharpStar.tmpl.py')).read()
tmpl = tmpl.replace('@@VERSION@@', version)
for m in re.findall(r'@@INLINE(_INDENT)? ([^@]+)@@', tmpl):
    ind, path = m
    code = strip_header(open(os.path.join(ROOT, path)).read())
    if ind:
        code = '\n'.join(('    ' + l) if l.strip() else '' for l in code.splitlines())
    tmpl = tmpl.replace(f'@@INLINE{ind} {path}@@', code)
open(os.path.join(out_dir, 'EirinSharpStar.py'), 'w').write(tmpl)

# weights: fp16 state dict (small) + ONNX export
ck = torch.load(ck_path, map_location='cpu')
sd = {k: v.half() for k, v in ck['model'].items()}
torch.save({'model': sd, 'ch': list(ck['ch']), 'cond_in': ck.get('cond_in', 1), 'version': version}, os.path.join(out_dir, 'EirinSharpStar_model.pt'))
sys.path.insert(0, os.path.join(ROOT, 'train'))
from model import SharpUNet
ci = ck.get('cond_in', 1)
m = SharpUNet(ch=tuple(ck['ch']), cond_in=ci).eval(); m.load_state_dict(ck['model'])
x = torch.rand(1, 1, 256, 256); s = torch.full((1, ci), 0.5)
torch.onnx.export(m, (x, s), os.path.join(out_dir, 'EirinSharpStar_model.onnx'), input_names=['image', 'strength'],
                  output_names=['out'], dynamic_axes={'image': {0: 'n', 2: 'h', 3: 'w'}, 'strength': {0: 'n'},
                                                      'out': {0: 'n', 2: 'h', 3: 'w'}}, opset_version=17, dynamo=False)
shutil.copy(os.path.join(ROOT, 'plugin', 'README.md'), os.path.join(out_dir, 'README.md'))   # user guide
shutil.copy(os.path.join(ROOT, 'LICENSE'), out_dir)
print('built', out_dir, os.listdir(out_dir))
