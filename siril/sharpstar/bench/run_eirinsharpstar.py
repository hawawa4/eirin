"""Run a EirinSharpStar torch checkpoint on all bench crops.
    ./py bench/run_eirinsharpstar.py runs/v1/model_30000.pt v1 [strengths...]"""
import glob, os, sys, time
import numpy as np, torch
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..'))
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..', 'train'))
from model import SharpUNet
from eirinsharpstar.core import sharpen

ck, tag = sys.argv[1], sys.argv[2]
TTA = int(os.environ.get('TTA', '1'))
strengths = sys.argv[3:] or ['0.5', '1.0']   # 's' or 's:n'
d = torch.load(ck, map_location='cuda')
m = SharpUNet(ch=tuple(d['ch']), cond_in=d.get('cond_in', 1)).cuda().eval(); m.load_state_dict(d['model'])

@torch.no_grad()
def run(b, s):
    t = torch.from_numpy(np.ascontiguousarray(b)).cuda()
    with torch.autocast('cuda', dtype=torch.bfloat16):
        sv = torch.tensor(list(s) + [0.0] * 4, device='cuda')[:m.cond_in]
        o = m(t, sv[None].expand(t.shape[0], -1)).float()
    return o.clamp(0, 1).cpu().numpy()

for f in sorted(glob.glob('data_cache/bench/*.npy')):
    name = os.path.basename(f)[:-4]
    x = np.load(f)
    for s in strengths:
        t = time.time()
        y = sharpen(x, run, tuple(float(v) for v in s.split(':')), tta=TTA)
        np.save(f'data_cache/bench_out/{name}__ss_{tag}_s{s}.npy', y.astype(np.float32))
        print(name, s, f'{time.time()-t:.1f}s', flush=True)
