"""Extract empirical (per-channel) PSFs from linear stacks. READ-ONLY on the sources.
Output: data_cache/psfs.npz with psf (N,31,31) normalised & centred, pixel-box removed; fwhm (N,).

    ./py tools/extract_psfs.py ASTRO_DIR      (uses ASTRO_DIR/*/*_spcc.fit, skipping the bench targets)

Training uses this PSF bank for 35 % of its stars (train.py --psf_bank 0 trains without it)."""
import glob, os, sys
import numpy as np
from astropy.io import fits
from scipy import ndimage as ndi
sys.path.insert(0, os.path.join(os.path.dirname(__file__), '..'))
from eirinsharpstar.starmeasure import background_map, detect_stars, fit_moffat

EXCL = ('NGC_6755', 'M_27_', 'M_16_', 'C_63_', 'M_15_', 'M_33_')
if len(sys.argv) < 2:
    sys.exit(__doc__)
files = [f for f in glob.glob(os.path.join(sys.argv[1], '*', '*_spcc.fit'))
         if not os.path.basename(f).startswith(('PROCESSED', 'DENOISED', 'CROPPED', 'STRETCHED', 'cropped'))
         and not any(e in f for e in EXCL)]
S = 31; R = S // 2
def fshift(a, dy, dx):
    F = np.fft.fft2(a)
    fy = np.fft.fftfreq(a.shape[0])[:, None]; fx = np.fft.fftfreq(a.shape[1])[None]
    return np.real(np.fft.ifft2(F * np.exp(-2j * np.pi * (fy * dy + fx * dx))))
psfs, fw, src = [], [], []
for f in sorted(files):
    try:
        x = fits.getdata(f).astype(np.float32)
    except Exception as e:
        print('skip', f, e); continue
    if x.ndim == 2: x = x[None]
    C, H, W = x.shape
    lum = x.mean(0)
    bg, sig = background_map(lum)
    pos = detect_stars(lum, bg, sig, k=60, sat=0.6, isolation=14, edge=40, max_stars=4000)
    # group by region (3x3 grid) for field-dependent PSFs
    n_img = 0
    for gy in range(3):
        for gx in range(3):
            sel = [(y, xx) for y, xx in pos if gy * H // 3 <= y < (gy + 1) * H // 3 and gx * W // 3 <= xx < (gx + 1) * W // 3]
            for c in range(C):
                stack, ws = np.zeros((S, S)), 0
                for (y, xx) in sel[:60]:
                    cut = x[c, y - R:y + R + 1, xx - R:xx + R + 1].astype(np.float64)
                    if cut.shape != (S, S): continue
                    cut = cut - np.median(np.concatenate([cut[:3].ravel(), cut[-3:].ravel(), cut[:, :3].ravel(), cut[:, -3:].ravel()]))
                    # reject if a neighbour star is in the stamp (secondary peak)
                    sm = ndi.gaussian_filter(cut, 1)
                    mx = ndi.maximum_filter(sm, 5)
                    pk = np.argwhere((sm == mx) & (sm > 0.03 * sm.max()))
                    if len(pk) > 1: continue
                    ft = fit_moffat(cut[R - 8:R + 9, R - 8:R + 9])
                    if ft is None or ft['rel_resid'] > 0.05: continue
                    cut = fshift(cut, 8 - ft['y'], 8 - ft['x'])
                    tot = cut.sum()
                    if tot <= 0: continue
                    stack += cut / tot; ws += 1
                if ws < 6: continue
                p = stack / ws
                # remove pixel box integration (divide by sinc in Fourier), mild taper
                Fp = np.fft.fft2(np.fft.ifftshift(p))
                fy = np.fft.fftfreq(S)[:, None]; fx = np.fft.fftfreq(S)[None]
                Fp = Fp / (np.sinc(fy) * np.sinc(fx))
                p = np.fft.fftshift(np.real(np.fft.ifft2(Fp)))
                yy, xx2 = np.indices((S, S)); r = np.hypot(yy - R, xx2 - R)
                p = p * np.clip((R + 0.5 - r) / 3, 0, 1)
                p = np.clip(p, 0, None); p /= p.sum()
                ft = fit_moffat(p[R - 8:R + 9, R - 8:R + 9])
                psfs.append(p.astype(np.float32)); fw.append(ft['fwhm'] if ft else np.nan); src.append(os.path.basename(f)); n_img += 1
    print(os.path.basename(f), x.shape, 'stars', len(pos), 'psfs', n_img, flush=True)
np.savez('data_cache/psfs.npz', psf=np.array(psfs), fwhm=np.array(fw), src=np.array(src))
print('total', len(psfs), 'fwhm pctl', np.nanpercentile(fw, [5, 50, 95]))
