"""Train the EirinSharpStar star-sharpening network on synthetic data.

    ./py train/train.py --out runs/v1 --steps 40000
"""
import argparse, json, math, os, sys, time
import numpy as np
import torch
import torch.nn.functional as F

sys.path.insert(0, os.path.dirname(__file__))
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..'))
from synth import StarFieldSynth  # noqa
from model import SharpUNet  # noqa


def ring_term(out, inp, tgt, sn):
    """Per-sample mean undershoot (noise units, beyond 1 sigma) in a 3..8 px annulus around bright
    sources: penalises dark halos / rings the target does not have."""
    snv = sn.view(-1, 1, 1, 1)
    med = inp.flatten(1).median(1).values.view(-1, 1, 1, 1)
    bright = ((tgt - med) > 30 * snv).float()
    ann = F.max_pool2d(bright, 17, 1, 8) * (1 - F.max_pool2d(bright, 7, 1, 3))
    under = (F.relu(tgt - out - snv) / snv).clamp(max=10)
    return (under * ann).flatten(1).sum(1) / ann.flatten(1).sum(1).clamp(min=1)


def loss_fn(out, inp, tgt, m=None, ring=0.0, linw=0.25):
    d = (tgt - inp).abs()
    w = 1.0 + 15.0 * (d > 0.004).float() + 30.0 * d          # emphasise where stars change
    l = (w * (out - tgt).abs()).mean() / w.mean()
    # background must stay untouched at the level of the noise: error relative to each sample's noise
    dx = (inp[:, :, :, 1:] - inp[:, :, :, :-1]).flatten(1).float()
    sn = (1.4826 * (dx - dx.median(1, keepdim=True).values).abs().median(1).values / 1.414).clamp(min=1e-3)
    bgm = (d < 0.002).float()
    lbg = ((out - tgt).abs() * bgm).flatten(1).sum(1) / bgm.flatten(1).sum(1).clamp(min=1) / sn
    l = l + 0.0005 * lbg.clamp(max=5).mean()
    if ring > 0:
        l = l + ring * ring_term(out, inp, tgt, sn).mean()
    if m is not None:  # also in the de-normalised (user / linear) domain: protects star-core flux
        mi = (1 - m).view(-1, 1, 1, 1)
        den = lambda v: (mi - 1) * v / ((2 * mi - 1) * v - mi)
        o2, t2 = den(out.clamp(0, 1)), den(tgt)
        sc = t2.flatten(1).float().quantile(0.99, dim=1).clamp(min=0.02).view(-1, 1, 1, 1)
        per = (w * (o2 - t2).abs() / sc).flatten(1).mean(1) / w.flatten(1).mean(1)
        l = l + linw * per.clamp(max=0.5).mean()
    return l


def cond_vec(s, info):
    """(stars, nebula, linear flag, normalisation midtone feature)."""
    return torch.stack([s, info['n'], info['lin_flag'], info['mfeat']], 1)


def make_val(synth, n=256, seed=1234):
    g = torch.Generator(device='cuda'); g.manual_seed(seed)
    xs, ys, ss = [], [], []
    for _ in range(n // 32):
        x, y, s, info = synth.sample(32, gen=g)
        xs.append(x); ys.append(y); ss.append(cond_vec(s, info))
    return torch.cat(xs), torch.cat(ys), torch.cat(ss)


@torch.no_grad()
def evaluate(model, val):
    model.eval()
    x, y, s = val
    tot, idl, rg = 0.0, 0.0, 0.0
    for i in range(0, len(x), 32):
        xi, yi = x[i:i + 32], y[i:i + 32]
        with torch.autocast('cuda', dtype=torch.bfloat16):
            o = model(xi, s[i:i + 32]).float()
        tot += loss_fn(o, xi, yi).item()
        idl += loss_fn(xi, xi, yi).item()
        dx = (xi[:, :, :, 1:] - xi[:, :, :, :-1]).flatten(1).float()
        sn = (1.4826 * (dx - dx.median(1, keepdim=True).values).abs().median(1).values / 1.414).clamp(min=1e-3)
        rg += ring_term(o, xi, yi, sn).mean().item()
    model.train()
    n = math.ceil(len(x) / 32)
    evaluate.ring = rg / n
    return tot / n, idl / n


@torch.no_grad()
def real_preview(model, out_png, step):
    """Run on a couple of real bench crops and save a side-by-side panel."""
    sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..', 'bench'))
    from viz import panel
    from eirinsharpstar.core import sharpen
    model.eval()

    def run(b, s):
        t = torch.from_numpy(b).cuda()
        with torch.autocast('cuda', dtype=torch.bfloat16):
            sv = torch.tensor(s if isinstance(s, (tuple, list)) else [s], device='cuda').float()
            sv = sv[None].expand(t.shape[0], -1)[:, :model.cond_in] if sv.numel() >= model.cond_in else \
                torch.cat([sv, torch.zeros(model.cond_in - sv.numel(), device='cuda')])[None].expand(t.shape[0], -1)
            o = model(t, sv).float()
        return o.clamp(0, 1).cpu().numpy()
    tiles = []
    for name in ('m16_lin', 'm15_str'):
        p = os.path.join(os.path.dirname(__file__), '..', 'data_cache', 'bench', name + '.npy')
        if not os.path.exists(p):
            continue
        x = np.load(p)[:, 300:556, 300:556]
        o5 = sharpen(x, run, 0.5, tile=256, overlap=32)
        o1 = sharpen(x, run, 1.0, tile=256, overlap=32)
        ref = x if 'lin' in name else None
        tiles.append(panel([x, o5, o1], [f'{name} orig', 's=0.5', 's=1'], crop=(64, 64, 128), zoom=3, stretch_ref=ref))
    if tiles:
        from PIL import Image
        W = max(t.width for t in tiles); H = sum(t.height for t in tiles)
        c = Image.new('RGB', (W, H)); y = 0
        for t in tiles:
            c.paste(t, (0, y)); y += t.height
        c.save(out_png)
    model.train()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--out', default='runs/v1')
    ap.add_argument('--steps', type=int, default=40000)
    ap.add_argument('--batch', type=int, default=24)
    ap.add_argument('--patch', type=int, default=192)
    ap.add_argument('--lr', type=float, default=1.2e-4)
    ap.add_argument('--ch', default='48,96,160,256')
    ap.add_argument('--resume', default='')
    ap.add_argument('--psf_bank', type=int, default=1)
    ap.add_argument('--nebula', type=int, default=1)
    ap.add_argument('--big', type=float, default=0.0, help='probability of a bright extended object per sample')
    ap.add_argument('--ring', type=float, default=0.0, help='weight of the dark-ring penalty')
    ap.add_argument('--linw', type=float, default=0.25, help='weight of the de-normalised (linear) domain loss')
    ap.add_argument('--init', default='', help='start from these model weights (fresh optimiser/schedule)')
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    torch.manual_seed(0)
    bank = os.path.join(os.path.dirname(__file__), '..', 'data_cache', 'psfs.npz') if a.psf_bank else None
    synth = StarFieldSynth(patch=a.patch, psf_bank=bank, nebula_mode=bool(a.nebula), big_p=a.big)
    val = make_val(StarFieldSynth(patch=128, psf_bank=bank, nebula_mode=bool(a.nebula), big_p=a.big))
    ch = tuple(int(c) for c in a.ch.split(','))
    cond_in = 4
    model = SharpUNet(ch=ch, cond_in=cond_in).cuda()
    print('params', sum(p.numel() for p in model.parameters()) / 1e6, 'M', flush=True)
    opt = torch.optim.AdamW(model.parameters(), lr=a.lr, weight_decay=1e-4, betas=(0.9, 0.99))
    sched = torch.optim.lr_scheduler.OneCycleLR(opt, max_lr=a.lr, total_steps=a.steps, pct_start=0.03)
    start = 0
    if a.init:
        model.load_state_dict(torch.load(a.init, map_location='cuda')['model'])
    if a.resume:
        ck = torch.load(a.resume, map_location='cuda')
        model.load_state_dict(ck['model']); opt.load_state_dict(ck['opt']); sched.load_state_dict(ck['sched'])
        start = ck['step']
        torch.manual_seed(start)   # fresh batches, not a replay of steps 0..
    json.dump(vars(a), open(os.path.join(a.out, 'args.json'), 'w'))
    log = open(os.path.join(a.out, 'log.txt'), 'a')
    t0 = time.time(); run_loss = 0.0
    ema = None; skipped = 0; consec = 0; best_val = 1e9; lr_mult = 1.0
    bp = os.path.join(a.out, 'best.pt')
    if a.resume and os.path.exists(bp):   # keep the existing best unless we beat it
        cur = {k: v.clone() for k, v in model.state_dict().items()}
        model.load_state_dict(torch.load(bp, map_location='cuda')['model'])
        best_val, _ = evaluate(model, val)
        model.load_state_dict(cur); model.train()
        print(f'resume: existing best val {best_val:.5f}', flush=True)
    for step in range(start, a.steps):
        x, y, s, info = synth.sample(a.batch)
        s = cond_vec(s, info)
        with torch.autocast('cuda', dtype=torch.bfloat16):
            o = model(x, s).float()
        loss = loss_fn(o, x, y, info['m'], ring=a.ring, linw=a.linw)
        lv = loss.item()
        if not np.isfinite(lv) or (ema is not None and step > 200 and lv > 3 * ema):
            skipped += 1; consec += 1   # spike guard: never let a blow-up batch into Adam's statistics
            sched.step()
            if consec >= 25 and os.path.exists(os.path.join(a.out, 'best.pt')):
                bk = torch.load(os.path.join(a.out, 'best.pt'), map_location='cuda')
                model.load_state_dict(bk['model']); opt.load_state_dict(bk['opt'])
                lr_mult *= 0.5; consec = 0; ema = None
                print(f'ROLLBACK (stuck) at step {step}, lr multiplier {lr_mult}', flush=True)
            if (step + 1) % 500 != 0:
                continue
        else:
            consec = 0
            ema = lv if ema is None else 0.98 * ema + 0.02 * lv
        if consec == 0:
            opt.zero_grad(set_to_none=True)
            loss.backward()
            gn = torch.nn.utils.clip_grad_norm_(model.parameters(), 0.5)
            if torch.isfinite(gn):
                if lr_mult != 1.0:
                    for gpar in opt.param_groups:
                        gpar['lr'] *= lr_mult
                opt.step()
            else:
                opt.zero_grad(set_to_none=True)
            sched.step()
        run_loss += lv if step % 10 == 0 else 0.0
        if (step + 1) % 500 == 0:
            vl, idl = evaluate(model, val)
            msg = (f'step {step+1} train {run_loss/50:.5f} val {vl:.5f} (identity {idl:.5f}) '
                   f'ring {evaluate.ring:.4f} lr {sched.get_last_lr()[0]*lr_mult:.2e} skipped {skipped} {time.time()-t0:.0f}s')
            print(msg, flush=True); log.write(msg + '\n'); log.flush(); run_loss = 0.0
            ck = dict(model=model.state_dict(), opt=opt.state_dict(), sched=sched.state_dict(), step=step + 1, ch=ch, cond_in=cond_in)
            if vl < best_val:
                best_val = vl
                torch.save(ck, os.path.join(a.out, 'best.pt'))
            elif vl > 1.3 * best_val and os.path.exists(os.path.join(a.out, 'best.pt')):
                # rollback: reload best state and halve the learning rate
                bk = torch.load(os.path.join(a.out, 'best.pt'), map_location='cuda')
                model.load_state_dict(bk['model']); opt.load_state_dict(bk['opt'])
                lr_mult *= 0.5
                print(f'ROLLBACK to best (val {best_val:.5f}), lr multiplier {lr_mult}', flush=True)
            torch.save(ck, os.path.join(a.out, 'last.pt'))
        if (step + 1) % 2500 == 0:
            torch.save(dict(model=model.state_dict(), ch=ch, cond_in=cond_in, step=step + 1), os.path.join(a.out, f'model_{step+1}.pt'))
            try:
                real_preview(model, os.path.join(a.out, f'preview_{step+1}.png'), step + 1)
            except Exception as e:  # never kill training for a preview
                print('preview failed', e, flush=True)


if __name__ == '__main__':
    main()
