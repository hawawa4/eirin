import sys, os, time, numpy as np, torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'train'))
from eirinbge.prep import features_np, features_torch, upsample_np, cubic_matrix
from sim import StackSim
sim = StackSim('cuda', seed=3)
k = 4
d = sim.sample(2, 128 * k, 80 * k)
x = d['img']
t = time.time(); ft, ct, mt, St, vt = features_torch(x, k, torch.tensor([0.3, 0.7])); print('torch %.3fs' % (time.time() - t))
for i in range(2):
    t = time.time(); dn = features_np(x[i].cpu().numpy(), k, p=[0.3, 0.7][i]); dt = time.time() - t
    err = np.abs(dn['feat'] - ft[i].cpu().numpy()).max()
    print(i, 'np %.3fs' % dt, 'max feat diff', err, 'cond', dn['cond'], ct[i].cpu().numpy(), 'S', dn['S'], float(St[i]))
    print("per-feature", np.abs(dn["feat"] - ft[i].cpu().numpy()).reshape(6,-1).max(1)); assert err < 3e-3
# upsampling of a constant and of a linear ramp is exact (away from edges)
b = np.ones((1, 10, 7), np.float32); up = upsample_np(b, 40, 28, 4); assert np.abs(up - 1).max() < 1e-5
r = np.arange(10, dtype=np.float32)[None, :, None] * np.ones((1, 1, 7), np.float32)
up = upsample_np(r, 40, 28, 4); exp = ((np.arange(40) + 0.5) / 4 - 0.5)[:, None]
print('ramp err interior', np.abs(up[0, 8:-8] - exp[8:-8]).max()); assert np.abs(up[0, 8:-8] - exp[8:-8]).max() < 1e-4
# timing on a realistic size
xl = np.random.rand(3, 4151, 2575).astype(np.float32) * 0.01 + 0.04
t = time.time(); dn = features_np(xl); print('features 4151x2575: %.2fs k=%d grid %s' % (time.time() - t, dn['k'], dn['feat'].shape))
t = time.time(); up = upsample_np(np.random.rand(3, *dn['feat'].shape[1:]).astype(np.float32), 4151, 2575, dn['k']); print('upsample %.2fs' % (time.time() - t))
print('OK')
