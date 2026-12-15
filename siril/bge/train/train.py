"""Train the stage-A background network on simulator shards.
    ./py train/train.py --data data_cache/stageA_v1 --val data_cache/stageA_val --out runs/a1 --steps 40000
"""
import argparse, glob, os, random, sys, threading, time, math
import numpy as np
import torch
import torch.nn.functional as F
R = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, R); sys.path.insert(0, os.path.join(R, 'train'))
from model import BGNet, pad_to


dev = 'cuda'
torch.backends.cudnn.benchmark = False


def load_shard(fn):
    d = np.load(fn)
    d = {k: d[k] for k in d.files}
    real = 'feat0' in d
    ok = np.ones(len(d['vb']), bool)
    for key in (('cond0_0', 'cond0_1', 'S0', 'S1') if real else ('cond0', 'S')):
        ok &= np.isfinite(d[key])
    for key in (('feat0', 'feat1', 'g') if real else ('feat', 'bg', 'amb')):
        ok &= np.isfinite(d[key].astype(np.float32)).reshape(len(ok), -1).all(1)
    return {k: (v[ok] if k != 'k' else v) for k, v in d.items()}


class Pool:
    """Keeps `n` shards in RAM; a thread keeps swapping in random new shards."""
    def __init__(self, dirs, n):
        self.dirs, self.n = dirs, n
        self.items = []
        self.lock = threading.Lock()
        while len(self.items) < min(n, 2):
            self._add()
        threading.Thread(target=self._loop, daemon=True).start()

    def files(self):
        fs = []
        for d in self.dirs:
            fs += glob.glob(os.path.join(d, 'shard_*.npz'))
        return [f for f in fs if not f.endswith('.tmp.npz')]

    def _add(self):
        fs = self.files()
        while not fs:
            time.sleep(10); fs = self.files()
        try:
            s = load_shard(random.choice(fs))
        except Exception as e:   # partially written / corrupt
            print('load fail', e); return
        with self.lock:
            if len(self.items) >= self.n:
                self.items.pop(random.randrange(len(self.items)))
            self.items.append(s)

    def _loop(self):
        while True:
            self._add()
            time.sleep(1.0)

    def batch(self, bs):
        with self.lock:
            s = random.choice(self.items)
        idx = np.random.randint(0, s['vb'].shape[0], bs)
        return {k: (s[k][idx] if k != 'k' else s[k]) for k in s}


def to_dev(b):
    feat = torch.tensor(b['feat'], device=dev).float()
    bg = torch.tensor(b['bg'], device=dev).float()
    amb = torch.tensor(b['amb'], device=dev).float()
    vb = torch.tensor(b['vb'], device=dev)[:, None].float()
    cond0 = torch.tensor(b['cond0'], device=dev).float()
    return feat, bg, amb, vb, cond0


def augment(*xs):
    if random.random() < 0.5:
        xs = [x.flip(-1) for x in xs]
    if random.random() < 0.5:
        xs = [x.flip(-2) for x in xs]
    if random.random() < 0.5:
        xs = [x.transpose(-1, -2) for x in xs]
    return xs


def loss_fn(pred, tgt, vb, cond0, gw, cw=0.0, scales=((1, 1.0), (4, 1.0), (16, 1.0))):
    e = pred - tgt
    n = vb.sum(dim=(2, 3), keepdim=True).clamp(min=1)
    mu = (e * vb).sum(dim=(2, 3), keepdim=True) / n
    e = (e - mu) * vb
    w = (10 ** (-cond0)).clamp(1, 900) ** 0.5            # S / sig_bin -> emphasise precise samples
    w = w / w.mean()
    l1 = (e.abs().sum(dim=(1, 2, 3)) / (3 * n[:, 0, 0, 0]))
    lg = 0
    for s, sw in scales:
        if min(e.shape[-2:]) < 2 * s:                    # window too small for this scale
            continue
        es = F.avg_pool2d(e, s) if s > 1 else e
        vs = (F.avg_pool2d(vb, s) > 0.99).float() if s > 1 else vb
        gx = (es[..., :, 1:] - es[..., :, :-1]).abs() * vs[..., :, 1:] * vs[..., :, :-1]
        gy = (es[..., 1:, :] - es[..., :-1, :]).abs() * vs[..., 1:, :] * vs[..., :-1, :]
        lg = lg + (gx.sum(dim=(1, 2, 3)) + gy.sum(dim=(1, 2, 3))) / (3 * n[:, 0, 0, 0] / s ** 2) * (s ** 0.5) * sw
        if cw > 0 and s > 1:
            # chroma error structure (colour blotches): error minus its channel mean
            ec = es - es.mean(1, keepdim=True)
            cx = (ec[..., :, 1:] - ec[..., :, :-1]).abs() * vs[..., :, 1:] * vs[..., :, :-1]
            cy = (ec[..., 1:, :] - ec[..., :-1, :]).abs() * vs[..., 1:, :] * vs[..., :-1, :]
            lg = lg + cw * (cx.sum(dim=(1, 2, 3)) + cy.sum(dim=(1, 2, 3))) / (3 * n[:, 0, 0, 0] / s ** 2) * (s ** 0.5) * sw
    return ((l1 + gw * lg) * w).mean(), l1.mean().item()


def real_step(net, b, a):
    """Invariance on real pairs: B(I+G) - B(I) = G (offset-invariant), in units of S0."""
    T = lambda k_: torch.tensor(b[k_], device=dev).float()
    f0, f1, g, vb = T('feat0'), T('feat1'), T('g'), T('vb')[:, None]
    c00, c01, m0, m1, S0, S1 = T('cond0_0'), T('cond0_1'), T('m0'), T('m1'), T('S0'), T('S1')
    f0, f1, g, vb = augment(f0, f1, g, vb)
    n = f0.shape[0]
    p = torch.rand(n, device=dev)
    p = torch.where(torch.rand(n, device=dev) < 0.2, torch.zeros_like(p), p)
    xi, hw = pad_to(torch.cat([f0, f1]), net.mult)
    cond = torch.cat([torch.stack([c00, p], 1), torch.stack([c01, p], 1)])
    with torch.autocast('cuda' if dev != 'cpu' else 'cpu', dtype=torch.bfloat16, enabled=bool(a.amp)):
        pr = net(xi, cond)[..., :hw[0], :hw[1]]
    pr = pr.float()
    p0, p1 = pr[:n], pr[n:]
    D = ((m1 - m0) / S0[:, None])[:, :, None, None] + (S1 / S0).view(-1, 1, 1, 1) * p1 - p0
    return loss_fn(D, g, vb, c00, a.gw, a.cw, a.scales)


def evaluate_real(net, shards, p=0.5):
    """Median over real pairs of the invariance error |B(I+G)-B(I)-G| (offset removed), binned-noise units."""
    net.eval(); r = []
    with torch.no_grad():
        for s in shards:
            for i in range(0, len(s['vb']), 4):
                T = lambda k_: torch.tensor(s[k_][i:i + 4], device=dev).float()
                f0, f1, g, vb = T('feat0'), T('feat1'), T('g'), T('vb')[:, None]
                c00, c01, m0, m1, S0, S1 = T('cond0_0'), T('cond0_1'), T('m0'), T('m1'), T('S0'), T('S1')
                n = f0.shape[0]; pp = torch.full((n,), p, device=dev)
                xi, hw = pad_to(torch.cat([f0, f1]), net.mult)
                pr = net(xi, torch.cat([torch.stack([c00, pp], 1), torch.stack([c01, pp], 1)]))[..., :hw[0], :hw[1]].float()
                D = ((m1 - m0) / S0[:, None])[:, :, None, None] + (S1 / S0).view(-1, 1, 1, 1) * pr[n:] - pr[:n]
                e = D - g
                nn_ = vb.sum(dim=(2, 3), keepdim=True).clamp(min=1)
                e = (e - (e * vb).sum(dim=(2, 3), keepdim=True) / nn_) * vb
                r += (e.abs().sum(dim=(1, 2, 3)) / (3 * nn_[:, 0, 0, 0]) * (10 ** (-c00))).tolist()
    net.train()
    return float(np.median(r)) if r else float('nan')


def evaluate(net, val_shards):
    net.eval(); tot = {0.0: [], 0.5: [], 1.0: []}
    with torch.no_grad():
        for s in val_shards:
            for i in range(0, s['feat'].shape[0], 8):
                b = {k: (s[k][i:i + 8] if k != 'k' else s[k]) for k in s}
                feat, bg, amb, vb, cond0 = to_dev(b)
                for p in tot:
                    cond = torch.stack([cond0, torch.full_like(cond0, p)], 1)
                    xi, hw = pad_to(feat, net.mult)
                    pred = net(xi, cond)[..., :hw[0], :hw[1]]
                    e = pred - (bg + (1 - p) * amb)
                    n = vb.sum(dim=(2, 3), keepdim=True).clamp(min=1)
                    e = (e - (e * vb).sum(dim=(2, 3), keepdim=True) / n) * vb
                    # error in units of binned noise (what you would see), median over samples
                    en = e.abs().sum(dim=(1, 2, 3)) / (3 * n[:, 0, 0, 0]) * (10 ** (-cond0))
                    tot[p] += en.tolist()
    net.train()
    return {p: float(np.median(v)) for p, v in tot.items()}




def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--data', nargs='+', required=True)
    ap.add_argument('--val', default=None)
    ap.add_argument('--out', required=True)
    ap.add_argument('--steps', type=int, default=40000)
    ap.add_argument('--bs', type=int, default=8)
    ap.add_argument('--lr', type=float, default=3e-4)
    ap.add_argument('--init', default=None)
    ap.add_argument('--real', nargs='*', default=[]); ap.add_argument('--real_frac', type=float, default=0.3)
    ap.add_argument('--cw', type=float, default=1.0); ap.add_argument('--real_val', default=None)
    ap.add_argument('--cache', type=int, default=20)
    ap.add_argument('--gw', type=float, default=2.0, help='weight of error-gradient terms')
    ap.add_argument('--ch', default='32,64,96,128,192,256')
    ap.add_argument('--amp', type=int, default=1)
    ap.add_argument('--device', default='cuda')
    ap.add_argument('--threads', type=int, default=0)
    ap.add_argument('--scales', default='1,4,16', help='pooling scales of the error-gradient loss terms, each optionally '
                    'with a weight (scale:weight). 64:0.25 adds frame-sized errors at about the size of the 16 px term')
    ap.add_argument('--ck_every', type=int, default=2000)
    a = ap.parse_args()
    a.scales = tuple((int(x.split(':')[0]), float(x.split(':')[1]) if ':' in x else 1.0) for x in a.scales.split(','))
    global dev
    dev = a.device
    if a.threads:
        torch.set_num_threads(a.threads)
    if dev == 'cpu':
        a.amp = 0
    else:
        # leave VRAM for the desktop (same GPU drives the display)
        torch.cuda.set_per_process_memory_fraction(0.75)
    os.makedirs(a.out, exist_ok=True)
    ch = tuple(int(c) for c in a.ch.split(','))
    net = BGNet(ch=ch).to(dev)
    step0 = 0
    if a.init:
        ck = torch.load(a.init, map_location=dev)
        net.load_state_dict(ck['model']); print('init from', a.init)
    opt = torch.optim.AdamW(net.parameters(), lr=a.lr, weight_decay=1e-4)
    sched = lambda s: min(1, s / 1000) * 0.5 * (1 + math.cos(math.pi * min(s, a.steps) / a.steps))
    pool = Pool(a.data, a.cache)
    rpool = Pool(a.real, max(4, a.cache // 2)) if a.real else None
    val = [load_shard(f) for f in sorted(glob.glob(os.path.join(a.val, 'shard_*.npz')))] if a.val else []
    rval = [load_shard(f) for f in sorted(glob.glob(os.path.join(a.real_val, 'shard_*.npz')))] if a.real_val else []
    print('params %.2fM' % (sum(p.numel() for p in net.parameters()) / 1e6), 'val shards', len(val), 'real val', len(rval), flush=True)
    best = 1e9
    t0 = time.time(); run = []; run_r = []
    for step in range(step0, a.steps + 1):
        for g in opt.param_groups:
            g['lr'] = a.lr * sched(step)
        if rpool is not None and random.random() < a.real_frac:
            loss, l1 = real_step(net, rpool.batch(max(1, a.bs // 2)), a)
            opt.zero_grad(set_to_none=True)
            loss.backward()
            gn = torch.nn.utils.clip_grad_norm_(net.parameters(), 1.0)
            opt.step()
            run_r.append(l1)
        else:
            b = pool.batch(a.bs)
            feat, bg, amb, vb, cond0 = to_dev(b)
            feat, bg, amb, vb = augment(feat, bg, amb, vb)
            p = torch.rand(a.bs, device=dev)
            p = torch.where(torch.rand(a.bs, device=dev) < 0.15, torch.zeros_like(p), p)
            p = torch.where(torch.rand(a.bs, device=dev) < 0.15, torch.ones_like(p), p)
            cond = torch.stack([cond0, p], 1)
            tgt = bg + (1 - p).view(-1, 1, 1, 1) * amb
            xi, hw = pad_to(feat, net.mult)
            with torch.autocast('cuda' if dev != 'cpu' else 'cpu', dtype=torch.bfloat16, enabled=bool(a.amp)):
                pred = net(xi, cond)[..., :hw[0], :hw[1]]
            loss, l1 = loss_fn(pred.float(), tgt, vb, cond0, a.gw, a.cw, a.scales)
            opt.zero_grad(set_to_none=True)
            loss.backward()
            gn = torch.nn.utils.clip_grad_norm_(net.parameters(), 1.0)
            opt.step()
            run.append((loss.item(), l1))
        if step % 200 == 0:
            lm = np.mean(run, 0) if run else (np.nan, np.nan); run = []
            rl = f' real {np.mean(run_r):.4f}' if run_r else ''; run_r = []
            print(f'step {step} loss {lm[0]:.4f} l1 {lm[1]:.4f}{rl} gn {gn:.2f} lr {a.lr * sched(step):.2e} {time.time() - t0:.0f}s', flush=True)
        if step % a.ck_every == 0 and step > 0:
            ck = {'model': net.state_dict(), 'ch': ch, 'step': step}
            torch.save(ck, os.path.join(a.out, 'last.pt'))
            torch.save(ck, os.path.join(a.out, f'ck_{step:05d}.pt'))
            if val:
                ev = evaluate(net, val)
                er = evaluate_real(net, rval) if rval else 0.0
                print('  val (median |err| in binned-noise units) p0 %.3f p0.5 %.3f p1 %.3f | real invariance %.3f'
                      % (ev[0.0], ev[0.5], ev[1.0], er), flush=True)
                score = ev[0.5] + er
                if score < best:
                    best = score; torch.save(ck, os.path.join(a.out, 'best.pt'))


if __name__ == '__main__':
    main()
