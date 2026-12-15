import sys, os, torch, numpy as np
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__))); sys.path.insert(0, os.path.join(R, 'train'))
import train as T
T.dev = 'cpu'
from model import BGNet, pad_to
torch.manual_seed(0)
fs = sorted(__import__('glob').glob('data_cache/stageA_v1/shard_*.npz'))[:6]
net = BGNet()
for f in fs:
    s = T.load_shard(f)
    b = {k: (s[k][:4] if k != 'k' else s[k]) for k in s}
    feat, bg, amb, vb, cond0 = T.to_dev(b)
    for aug in (False, True):
        if aug: feat, bg, amb, vb = T.augment(feat, bg, amb, vb)
        p = torch.rand(4); cond = torch.stack([cond0, p], 1)
        xi, hw = pad_to(feat, net.mult)
        pred = net(xi, cond)[..., :hw[0], :hw[1]]
        loss, l1 = T.loss_fn(pred.float(), bg + (1 - p).view(-1, 1, 1, 1) * amb, vb, cond0, 2.0)
        print(f[-9:], aug, tuple(xi.shape), 'pred finite', bool(torch.isfinite(pred).all()), 'loss', loss.item())
