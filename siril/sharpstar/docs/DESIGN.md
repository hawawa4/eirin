# EirinSharpStar design notes

## Goals
* Tighter stars than GraXpert, without its artefacts (colour casts, "hot pixel" faint stars,
  inconsistent flux, tile seams).
* Linear **and** stretched input, one model.
* Two friendly sliders, no PSF sizes, iterations or regularisation constants.
* Background, noise and (by default) nebula untouched.

## Pipeline
1. Per channel, an exactly invertible midtone transfer (MTF) maps the image median to 0.2
   (identity if already brighter). Midtones are computed once on the full image.
2. A U-Net (≈10 M parameters) runs on overlapping 512 px tiles with raised-cosine blending.
   Previews run only the tiles of the full image's own tile grid that touch the preview area
   (`sharpen(..., region=)`): the network is not exactly shift-equivariant (up to 0.13 change on
   star cores for a shifted tile), so a crop with "enough context" is not enough; the same tiles are.
   Preview == Apply bit for bit (`bench/consistency.py`).
   Input: one channel. Conditioning (FiLM + input planes): star strength, nebula strength,
   "image is linear" flag, normalisation-midtone feature.
3. Inverse MTF; the change is applied as a delta so out-of-range pixel values survive.

## Network
* Pixel-unshuffle input stem (fp32), 4 levels (48/96/160/256 ch), pre-norm residual blocks with
  GroupNorm and zero-initialised outputs, FiLM conditioning, bilinear upsampling + conv (no
  transposed convolutions → no checkerboard), full-resolution fp32 head that also sees the input.
* Residual output: out = in + r.

## Training data (all synthetic, generated on the GPU on the fly)
* Stars: power-law brightness distribution calibrated against real Seestar star counts, uniform
  or globular-cluster-like positions, rendered at 4× sub-pixel resolution, binned to pixels.
* Input PSF: elliptical Moffat (FWHM 1.6–8 px, β 1.6–7.6) + wide halo, or (35 %) one of ~600
  empirical PSFs measured from 26 real Seestar S30/S50 stacks (pixel response removed,
  randomly rotated/flipped/scaled).
* Target PSF: round Moffat, FWHM_t = FWHM − s·(FWHM − max(0.5·FWHM, 1.4 px)), β → 8, halo
  removed. For empirical PSFs the target blends from the real PSF (s = 0, identity) to the Moffat.
* Background: sky + gradient + lognormal fractal nebula with dark lanes + extended blobs
  (galaxies) that must not be sharpened as stars. Nebula mode: the structure is blurred by the
  input PSF and the target blends toward the tight PSF by the nebula strength n.
* Noise: Poisson-Gaussian, 0.2–20 % of sky, spatially correlated (short + blotchy long-range
  component, matched to real OSC stack autocorrelation). **Identical noise in input and target**
  → the network learns to move star light and nothing else (no denoising, no noise amplification).
* Saturation clipping, random "user stretches" (STF/MTF, asinh, GHS-like, gamma, double MTF + S
  curve) applied identically to input and target, then the inference-time normalisation.

## Loss
Weighted L1 in the network domain (weights emphasise pixels where the target differs), plus L1 in
the de-normalised domain (protects star-core flux on linear data), plus a small background term
relative to each sample's noise.

## Lessons learned
See [DEVELOPMENT.md](DEVELOPMENT.md#lessons-learned): model history, what failed and why.
