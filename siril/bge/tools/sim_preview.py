"""./py tools/sim_preview.py outprefix [n] [H] [W] [seed]"""
import sys, os, time, numpy as np, torch
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), 'train'))
from sim import StackSim
from eirinbge.io import autostretch
from PIL import Image
out = sys.argv[1]; n = int(sys.argv[2]) if len(sys.argv) > 2 else 4
H = int(sys.argv[3]) if len(sys.argv) > 3 else 1600; W = int(sys.argv[4]) if len(sys.argv) > 4 else 1000
seed = int(sys.argv[5]) if len(sys.argv) > 5 else 0
sim = StackSim('cuda', seed=seed)
for i in range(n):
    t = time.time(); d = sim.sample(1, H, W); torch.cuda.synchronize(); dt = time.time() - t
    img = d['img'][0].cpu().numpy(); bg = d['bg'][0].cpu().numpy(); amb = d['amb'][0].cpu().numpy(); val = d['valid'][0, 0].cpu().numpy()
    clean = (img - bg + np.median(bg[:, val > 0], axis=1)[:, None, None]) * val
    a = autostretch(img); b = autostretch(clean, ref=None)
    bgv = bg - bg[:, val > 0].mean(1)[:, None, None]
    s = np.abs(bgv[:, val > 0]).max() + 1e-9
    c = np.clip(bgv / (2 * s) + 0.5, 0, 1) * val
    row = np.concatenate([a, np.ones((3, H, 8)), b, np.ones((3, H, 8)), c], 2)
    im = Image.fromarray((np.transpose(np.flip(row, 1), (1, 2, 0)) * 255).astype(np.uint8))
    im = im.resize((im.size[0] // 2, im.size[1] // 2), Image.LANCZOS)
    im.save(f'{out}_{i}.png')
    print(i, 'time %.2fs' % dt, 'med', np.median(img[:, val > 0], 1), 'bg range', bgv.min(), bgv.max(), 'amb max', amb.max())
