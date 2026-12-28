"""Inference: linear image -> background model -> corrected image.  numpy + (torch | onnxruntime)."""
from __future__ import annotations

import numpy as np

from .prep import features_np, upsample_np, valid_mask_np, fill_invalid_np


class TorchRunner:
    def __init__(self, ckpt_or_model, device='cpu'):
        import torch
        import sys, os
        self.torch = torch
        if isinstance(ckpt_or_model, str):
            sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), 'train'))
            from model import BGNet
            ck = torch.load(ckpt_or_model, map_location='cpu')
            m = BGNet(ch=tuple(ck['ch']))
            m.load_state_dict({k: v.float() for k, v in ck['model'].items()})
            self.net = m.eval().to(device)
        else:
            self.net = ckpt_or_model
        self.dev = device
        self.mult = self.net.mult

    def __call__(self, feat, cond):
        torch = self.torch
        with torch.no_grad():
            x = torch.tensor(feat, device=self.dev)
            c = torch.tensor(cond, device=self.dev)
            h, w = x.shape[-2:]
            H, W = -(-h // self.mult) * self.mult, -(-w // self.mult) * self.mult
            x = torch.nn.functional.pad(x, (0, W - w, 0, H - h), mode='replicate')
            return self.net(x, c)[..., :h, :w].float().cpu().numpy()


def predict_background(img, runner, p=0.5, k=None):
    """img (C,H,W) linear float32. Returns full-res background (3,H,W) and the feature dict."""
    C, H, W = img.shape
    d = features_np(img, k=k, p=p)
    pred = runner(d['feat'][None], d['cond'][None])[0]
    bgb = fill_invalid_np(d['m'][:, None, None] + d['S'] * pred, d['valid_b'])
    bg = upsample_np(bgb.astype(np.float32), H, W, d['k'])
    return bg, d


def apply_background(img, bg, mode='subtract'):
    """Remove bg from img. Keeps zero (uncovered) pixels at 0 and the per-channel background level."""
    x = np.repeat(img, 3, 0) if img.shape[0] == 1 else img
    v = valid_mask_np(x)
    lvl = np.array([np.median(bg[c][v]) for c in range(3)], np.float32)
    if mode == 'subtract':
        out = x - bg + lvl[:, None, None]
    else:  # division: background treated as multiplicative, normalised to its median level
        out = x / np.maximum(bg / lvl[:, None, None], 1e-3)
    out = np.where(v[None], out, 0).astype(np.float32)
    if img.shape[0] == 1:
        out = out.mean(0, keepdims=True)
    return out


def remove_gradient(img, runner, p=0.5, mode='subtract'):
    bg, d = predict_background(img, runner, p)
    return apply_background(img, bg, mode), bg
