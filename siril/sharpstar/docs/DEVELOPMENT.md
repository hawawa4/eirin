# EirinSharpStar: development handbook

Everything needed to work on the model or the script again without redoing the investigation:
where the data and checkpoints are, how each model was trained and how it scored, what was tried
and failed, the known issues, and the plan. The design itself (pipeline, network, synthetic data,
loss) is in [DESIGN.md](DESIGN.md); Siril scripting details are in [sirilpy_notes.md](sirilpy_notes.md).

The project started as a separate repository (Dec 2026, 32 commits). Everything worth keeping from
it is in this folder and this document. The author keeps the old repository as a local archive.

## Contents

- [Environment](#environment)
- [Local data](#local-data-not-in-git)
- [Everyday commands](#everyday-commands)
- [Model lineage](#model-lineage)
- [Inference pipeline constants](#inference-pipeline-constants)
- [Lessons learned](#lessons-learned)
- [Known issues](#known-issues)
- [Plan](#plan)
- [Ideas backlog](#ideas-backlog)
- [What the other tools do](#what-the-other-tools-do)
- [Releasing](#releasing)

## Environment

All commands run from `siril/sharpstar/` through `./py`, which uses the shared venv `siril/.venv`.
That venv has no packages of its own: a `.pth` file makes Siril's own Python packages visible
read-only (PyTorch with ROCm, numpy, scipy, astropy, PyQt6), so development runs the same code
versions as the script inside Siril.

```
cd siril
python3.14 -m venv .venv          # same Python version as Siril's venv
echo ~/.local/share/siril/venv/lib/python3.14/site-packages \
    > .venv/lib/python3.14/site-packages/zz_siril_readonly.pth
# or, without Siril's packages: .venv/bin/pip install -r requirements-dev.txt (PyTorch for your GPU first)
```

Development machine: RX 9070 XT (ROCm), PyTorch 2.13. Training uses bf16 autocast with an fp32
stem and head; a 26 000-step run takes about 1.8 h (about 0.25 s per step at batch 24, patch 192).

## Local data (not in git)

Everything below lives in `siril/sharpstar/` and is ignored by git. Nothing has to be regenerated
as long as these folders are kept; the table says how to rebuild each if they are lost.

| Path | What | Rebuild |
|---|---|---|
| `data_cache/bench/*.npy` | 12 benchmark crops, float32 (3, 1024, 1024): 6 targets × linear (`_lin`, the `*_spcc.fit` stack) and stretched (`_str`, the author's `PROCESSED_*` version). Targets: NGC 6755, M27, M16, C63, M15, M33 (Seestar S50 / S50 Pro) | `./py bench/make_bench_set.py ASTRO_DIR` (ASTRO_DIR = the Eirin library root; file names in `SETS`) |
| `data_cache/bench_out/` | cached outputs, `<crop>__<method>.npy`. Methods: `graxpert_s0.5/1.0`, `cc_a0.5/0.9`, `ss_<tag>_s<strength>[:<nebula>]` for every model tag below | `bench/run_baselines.py`, `bench/run_eirinsharpstar.py` |
| `data_cache/psfs.npz` | empirical PSF bank: 624 per-channel PSFs (31×31, centred, pixel box removed) from 26 linear stacks (all `*_spcc.fit` in the library except the bench targets); FWHM p10/p50/p90 2.2 / 3.1 / 4.8 px | `./py tools/extract_psfs.py ASTRO_DIR` |
| `data_cache/panels/`, `eval_rows.json` | scratch output of `bench/evaluate.py` | re-run it |
| `runs/<run>/` | `args.json`, `log.txt` (train/val per 500 steps), `best.pt`, `last.pt`, `model_<step>.pt`, `preview_<step>.png` | retrain (see lineage) |
| `runs/v4ft/ship.pt` | **the shipped model** (v0.4.0 and later); release zips are built from it | — |
| `runs/v3/final_best.pt` | v3 at step 25 500 ("v3f"), the start of v4ft | — |
| `runs/v3/ship.pt` | v3 at step 12 000 ("v3s"), shipped in v0.3.0 | — |
| `example/` | full-size NGC 6755 stack (linear, SPCC, PROCESSED) for the headless Siril test in `tools/finalize.sh` | copy from the library |

The baseline runners need GraXpert (`/opt/GraXpert`, models in `~/.local/share/GraXpert/`) and
Cosmic Clarity (`/opt/CosmicClarity`) installed; see [../baselines/NOTES.md](../baselines/NOTES.md)
for versions, how the port was verified against the real binary (max diff 2e-6) and fairness notes.

## Everyday commands

```
./py train/train.py --out runs/vN --steps 26000                       # train from scratch
./py train/train.py --out runs/vNft --init runs/v4ft/ship.pt --big 0.25 --ring 0.005 --steps 7000 --lr 4e-5
./py bench/run_eirinsharpstar.py runs/vN/best.pt TAG 0.6 1.0 0.6:0.5  # run on the bench crops
./py bench/evaluate.py ss_TAG_ graxpert_s0.5                          # metrics table (filters by substring)
./py bench/consistency.py CK                                          # preview == full image? (expect 0)
./py bench/extended.py CK                                             # raw-network change on nebulae (guard off)
./py tools/make_report.py ss_TAG_s0.6 ss_TAG_s1.0 graxpert_s0.5 graxpert_s1.0 cc_a0.5 cc_a0.9
                                                                      # → docs/benchmark.md + panels
QT_QPA_PLATFORM=offscreen ./py tools/gui_selftest.py data_cache/bench/m15_lin.npy   # GUI test, fake Siril;
                                                                      # run `tools/build_plugin.py` first
tools/finalize.sh CK TAG VERSION                                      # all of the above + build + full-size Siril run
```

`train.py` flags: `--psf_bank 0|1` (use `psfs.npz` for 35 % of stars), `--nebula 0|1` (2-d
conditioning with the nebula slider), `--big P` (probability of a bright extended object per
sample), `--ring W` (dark-ring penalty weight), `--linw W` (weight of the linear-domain loss,
default 0.25), `--init CK` (weights only, fresh optimiser and schedule), `--resume CK` (continues
the schedule; evaluates the existing `best.pt` first so it is never overwritten by a worse one).
`val` in the log is the loss on a fixed synthetic validation set; `identity` is the same loss
for doing nothing.

## Model lineage

| Run (tag) | Start | Steps, lr | What changed | val (identity) | Result |
|---|---|---|---|---|---|
| v1 | scratch | 7 000 of 30 000, 3e-4 | first synthetic star fields, Moffat PSFs | 0.0228 (0.0529) | faint stars in linear data left unsharpened: the synthetic noise (σ several % of sky) was far above real stacks (0.4–0.9 %); a 2-px grid at ~0.5 σ from the transposed-convolution upsampling |
| v2 | scratch | 6 500 of 30 000, 3e-4 | empirical PSF bank, realistic noise range, fp16 with fp32 stem/head, clamped linear loss, nebula mode | 0.0162 (0.0280) | better, grid still there; unnormalised FiLM blocks diverged on the cleaner data |
| v3 (v3s, v3f) | scratch | 26 000, 1.2e-4 (stopped at 14 500, resumed) | bilinear upsampling + full-res head (no grid), blotchy correlated noise, linear flag + midtone conditioning, noise-relative background loss, GroupNorm pre-norm blocks with zero-init outputs, spike guard + auto-rollback, AdamW β2 0.99, grad clip 0.5 | 0.01083 at 25 500 (0.0329) | v3s (step 12 000) shipped as v0.3.0; v3f (25 500): linear 60 % FWHM ×0.80, ring −0.03 σ; 100 % ring −0.46 σ (v3s −1.48 σ). The raw network smeared M27's bright nebula (RMS 0.15) |
| **v4ft** (v4f) | v3f | 7 000, 4e-5 | `--big 0.25 --ring 0.005`: bright planetary nebulae / galaxy cores identical in input and target, dark-ring penalty | 0.0107 (0.0323) | **shipped (v0.4.0+)**. Raw change on M27 nebula RMS 0.001. Raw linear star flux +7–18 %, fixed at inference by the flux lock. Bench below |
| v5ft (v5) | v4ft | 5 000, 3e-5 | `--ring 0.02 --linw 1.0` | 0.0107 (0.0323) | **rejected**: raw flux unchanged (×1.06–1.17), 100 % ring worse (−0.63 σ vs −0.44 σ) |

Shipped model (v4ft + flux lock) on the bench, mean of 6 images (full table: [benchmark.md](benchmark.md)):

| | FWHM | faint | bright | flux | flux spread | ring σ | colour shift | bg change σ | new src/Mpx |
|---|---|---|---|---|---|---|---|---|---|
| linear 60 % | 0.824 | 0.872 | 0.765 | 0.999 | 0.036 | −0.003 | 0.024 | 0.044 | 0.0 |
| linear 100 % | 0.624 | 0.671 | 0.581 | 1.008 | 0.046 | −0.444 | 0.034 | 0.082 | 0.3 |
| stretched 60 % | 0.882 | 0.885 | 0.874 | – | – | −0.039 | 0.045 | 0.096 | 0.2 |
| stretched 100 % | 0.801 | 0.807 | 0.782 | – | – | −0.108 | 0.084 | 0.134 | 1.0 |

A new model should beat these on FWHM at equal or better ring, colour shift and new sources.

## Inference pipeline constants

In `eirinsharpstar/core.py` (the plugin inlines this file at build time):

| Constant | Value | Meaning |
|---|---|---|
| `NORM_TARGET` | 0.2 | per-channel MTF maps the median here (identity if already brighter) |
| tiles | 512 px, overlap 64, raised-cosine blend | `tiled()` |
| `BLOCK` | 32 | background lock: block-median of the change, low-frequency part removed |
| `GUARD_SIZE` | 31 | structure guard: grey opening; structures wider than this count as extended and are protected |
| `FLUX_SIGMA` | 16 | flux lock (linear only): positive change ≤ light removed nearby; three box passes ≈ Gaussian σ 16 (a real Gaussian cost 2 s more per image) |
| `REGION_MARGIN` | 160 | context around a preview region for guard, locks and dering, so previews stay exact |

Order after the network, on the change (delta) per channel: background lock → structure guard →
flux lock (linear only) → add to the image → anti-ringing floor. Global
parameters (midtones, guard thresholds) are computed on the full image so previews match.

## Lessons learned

Network and training:
- Transposed convolutions and pixel-shuffle upsampling left a 2-px grid at ~0.5 σ that the loss
  never saw. Bilinear upsampling + conv and a full-resolution fp32 head fixed it.
- FiLM residual blocks without normalisation diverged once the data got cleaner. GroupNorm
  pre-norm and zero-initialised block outputs fixed it.
- Loss spikes: lower LR (1.2e-4), β2 0.99, grad clip 0.5, a spike guard that skips bad batches
  (`skipped` in the log; ~40 per 26k steps is normal) and auto-rollback to the last good state.
- Identical noise in input and target is what keeps the network from denoising or inventing.
- Synthetic big objects: Sersic galaxies without a soft core produced star-like cusps that the
  network then sharpened; bipolar lobes `cos(2φ)` had a pinwheel singularity at the centre. Soft
  core `rc = (6 + 10R)/(d/2)` and a lobe fade `r²/(r² + 0.3²)` fixed both.
- The ring penalty (3–8 px annulus around sources > 30 σ, undershoot beyond 1 σ) lowers the
  synthetic ring term a lot (0.24 → 0.09) but the real-image ring barely (−0.46 → −0.44 σ). Raising
  it (v5) made real rings worse. The real bright-star halos differ from the synthetic ones.
- The raw network adds star flux on linear data (+8 % typical). Synthetic targets cannot teach a
  gain (normalised kernels; saturation only removes target flux), and a higher linear-loss weight
  did not change it, so it is a sim-to-real gap.
- Resuming used to overwrite `best.pt` with a worse checkpoint and replay the same batches; fixed
  (evaluate the existing best first, reseed with the step).

Inference:
- The network is not shift-equivariant: the same star in a shifted tile changes by up to 0.13 in
  the core. A preview cropped with "enough context" therefore never matched *Apply*. Region mode
  runs exactly the full image's tiles (`sharpen(..., region=)`); preview == Apply bit for bit.
- Structure guard: without it the network treated bright extended objects (M27's core on stretched
  data) as bloated stars and smeared them with colour blotches. It brought stretched background
  change from 0.27 to 0.09 σ and new sources at 100 % from 5.4 to 2.2 /Mpx.
- Anti-ringing floor (no pixel below min(original, local sky envelope)) removed the black specks
  next to bright stars (bad-ring stars 1.3 % → 0) at no FWHM cost.
- Flux lock fixed the +8 % flux gain and halved colour shift and flux spread.
- Linear/stretched detection must use the central region and ignore empty (zero) borders from
  registration.

Siril:
- `undo_save_state(label)`: Siril passes the label to printf as a format string. "60% nebula"
  contains `% n` (= `%n`) and segfaults Siril. Never put `%` in undo labels.
- Siril discovers scripts non-recursively, and the Scripts submenu is named after the folder.
- `get_siril_selection()` gives y from the top; pixel arrays are bottom-up.
- More in [sirilpy_notes.md](sirilpy_notes.md).

## Known issues

1. Faint dark ring at 100 % next to the brightest linear stars (−0.44 σ median). Hence the 40 %
   linear default.
2. Raw network flux gain on linear data (hidden by the flux lock).
3. The nebula slider's effect is subtle.
4. Saturated stars with a coloured halo turn white (the halo carries the colour and gets
   tightened); a small star next to one picked up a green tint (`c63_str`, 60 %, the bright blue
   star near y≈850, x≈800 of the crop).

## Plan

1. **Halo model** (issues 1 and 2, both look like a sim-to-real PSF gap): measure real bright-star
   radial profiles out to r ≈ 60 px on the bench stacks (`tools/extract_psfs.py` only covers the
   31-px core), compare with the synthetic halo model (`halo_frac ≤ 0.12`, halo FWHM ≤ 40 px in
   `train/synth.py`), widen and brighten the synthetic halos to match. Fine-tune from
   `runs/v4ft/ship.pt` with the v4ft recipe. Check: ring at 1.0, raw flux
   (`sharpen(..., conserve_flux=False)`), FWHM, `bench/extended.py`.
2. **Colour halos** (issue 4): see joint-RGB processing in the backlog.

## Ideas backlog

From the initial research, not done yet, roughly by expected value:

- **Joint RGB processing.** The network sees one channel at a time (like GraXpert); BXT AI4 takes
  all channels at once, which is what makes chromatic PSF and lateral CA correction possible and
  would keep halo colour. Add a per-star colour-ratio loss (R/G, B/G).
- **Saturated stars:** clip at random full-well levels *before* the stacking simulation so
  plateaus land below 1.0 and channels clip differently; or protect plateau cores at inference and
  refit them like Siril's `unclipstars`.
- **OSC realism:** render, sample the Bayer CFA, add noise per CFA pixel, demosaic, optionally 2×
  drizzle. Gives correct chroma-blotchy noise and colour-fringed small stars.
- **Per-channel PSFs:** blue has bigger halos; Seestar LP-filter reflection halos are off-centre
  and move outward with field position (keep them in the target).
- **Real star fields** from Gaia DR3 cone searches at the Seestar FOV (positions, magnitudes,
  BP−RP colours) instead of a power law.
- **FWHM conditioning** (per-pixel local FWHM map, ±20 % jitter, 15 % dropout), covering 1.5–12 px.
- **Self-supervised fine-tuning on real stacks** via reblurring: `out ⊛ k_rel ≈ in`
  (Reblur2Deblur, arXiv 1801.05117).
- **More honest metrics:** new sources checked against Gaia after plate solving; odd/even
  half-stack Fourier ring correlation (noise hallucinations decorrelate); injection–recovery of
  synthetic stars on real starless backgrounds.
- Optional Wiener/RL "physics" input channel (Tikhonet/DWDN lesson: explicit inversion + net
  cleanup generalises better across PSFs).

## What the other tools do

Read from their shipped code (Dec 2026); this is why EirinSharpStar exists and what it does
differently.

**GraXpert AI deconvolution** (stars model 1.0.0): each colour channel runs separately as a mono
image (no cross-channel information → green/purple stars); per-tile log normalisation
(`log(tile − min)`, standardised per tile, so the transfer curve differs between tiles); 512 px
tiles with stride 448, hard-pasted without blending; the PSF condition
`clip((FWHM/2.355 − 1.5)/3, .05, .95)` makes every FWHM below 3.9 px identical, which covers most
undrizzled Seestar data; strength is scaled by 0.95. Users report "hot pixel" faint stars,
colour casts, rings; no training details are published. Models CC BY-NC-SA.

**Cosmic Clarity Sharpen** (Seti Astro): NAFNet (width 32), residual output. Images with
`median(x − min) < 0.08` are treated as linear and get an unlinked MTF stretch to median 0.25,
then are unstretched with the *output's* medians (our dark stretched images were detected as linear
and stretched twice). Luminance only (YCbCr Y), 256 px chunks averaged, output clipped to [0, 1].
"Amount" is a linear blend with the input. Loses 25–40 % of linear star flux in our bench.

**BlurXTerminator** (RC Astro, commercial, not benchmarked): PSF *replacement* (a tighter Moffat),
not inversion to a point. 512 px tiles, each infers its own PSF. AI1–3 stretched internally and
unstretched afterwards, which lost faint-star flux; AI4 and later work on linear data only. Trained
with pure reconstruction losses (no GAN/perceptual), on aberrations, chromatic PSFs and drizzle
artefacts. Known failures: dark rings at high strength, over-sharpened star-poor tiles; ML5 is
accused of inventing stars and spikes.

EirinSharpStar's answers: one normalisation per image (exactly invertible), feathered tiles and
exact previews, linear and stretched training through random stretches applied to input and target
alike, identical noise in input and target, a target PSF with a floor (no single-pixel stars), and
post-network safety nets (background lock, structure guard, anti-ringing floor, flux lock).

## Releasing

Versions are independent of the Eirin app. Tags are `sharpstar-v<version>`; they don't match the
app's release workflow (`[0-9]+.[0-9]+.[0-9]+`) and the app's tag bump ignores them.

1. Add a `## <version>` section to `CHANGELOG.md`.
2. `./py tools/make_release.py runs/v4ft/ship.pt <version>` → `dist/EirinSharpStar-<version>.zip` + `.sha256`.
3. Test: unzip into a scratch folder, add it to Siril's script directories, run on `example/`.
4. Publish with the `gh release create` command printed in `tools/make_release.py`'s docstring.
   **Always `--latest=false`**: the Eirin app's updater reads `releases/latest`, and a script
   release marked latest would break app updates.

The model weights are never committed; they ship only inside the release zip.
