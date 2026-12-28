import sys, os, torch
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__))); sys.path.insert(0, os.path.join(R, 'train'))
import train as T
from model import BGNet, pad_to
pool = T.Pool(['data_cache/stageA_v1'], 3)
net = BGNet().cuda()
for t in range(4):
    b = pool.batch(4)
    feat, bg, amb, vb, cond0 = T.to_dev(b)
    print('finite', [bool(torch.isfinite(x).all()) for x in (feat, bg, amb, vb, cond0)], tuple(feat.shape), cond0.tolist())
    p = torch.rand(4, device='cuda'); cond = torch.stack([cond0, p], 1)
    xi, hw = pad_to(feat, net.mult)
    with torch.autocast('cuda', dtype=torch.bfloat16):
        pred = net(xi, cond)[..., :hw[0], :hw[1]]
    print(' pred finite', bool(torch.isfinite(pred).all()))
    loss, l1 = T.loss_fn(pred.float(), bg + (1 - p).view(-1, 1, 1, 1) * amb, vb, cond0, 2.0)
    print(' loss', loss.item(), l1)
print('--- with augment')
torch.set_grad_enabled(False)
for t in range(6):
    b = pool.batch(4)
    feat, bg, amb, vb, cond0 = T.to_dev(b)
    feat, bg, amb, vb = T.augment(feat, bg, amb, vb)
    p = torch.rand(4, device='cuda'); cond = torch.stack([cond0, p], 1)
    xi, hw = pad_to(feat, net.mult)
    with torch.autocast('cuda', dtype=torch.bfloat16):
        pred = net(xi, cond)[..., :hw[0], :hw[1]]
    print(tuple(xi.shape), xi.is_contiguous(), 'pred finite', bool(torch.isfinite(pred).all()))
