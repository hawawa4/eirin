# Baseline: GraXpert AI background extraction (`graxpert_bge.py`)

Measured on 2026-12-11 with GraXpert 3.1.0rc2 "Umbriel" (`/opt/GraXpert`, frozen Python 3.11) and BGE model
**1.0.1**, the only model installed in `~/.local/share/GraXpert/bge-ai-models/` (1.0.0 also exists remotely).
Test image: `example/NGC_6755_348x20s_2026-10-08_S50Pro_IRCUT_stack_spcc.fit` (3x4151x2575, linear, SPCC).

```
./py baselines/graxpert_bge.py in.fit out.fit [--smoothing 0.0] [--correction subtraction|division] \
     [--cpu] [--save-bg bg.fit] [--graxpert-binary]
```

- Default: the algorithm of **Siril's `GraXpert-AI.py` v2.0.4** (`BGEProcessing.extract_background_ai` +
  `apply_correction`), which is how the user runs GraXpert BGE. It matches that code bit for bit.
- `--graxpert-binary` (= `--kernel graxpert --rescale`) reproduces the **GraXpert binary**
  (`GraXpert -cli -cmd background-extraction`) to within float rounding.
- `--cpu` matches what both tools actually run: Siril forces CPU for BGE, and GraXpert's build has no ROCm.
  Without it the script tries ROCm first. Background differences are about 1e-8; the first ROCm session takes about 6 s to set up.
- Python API: `graxpert_bge(img, smoothing, correction, use_gpu, kernel, rescale_input) -> (corrected, background)`
  and `predict_background(hwc, model, ..., return_lowres=True)` to get the raw 240x240 model output for analysis.

## Sources

- **Siril** `~/.local/share/siril-scripts/processing/GraXpert-AI.py`:
  - `extract_background_ai` l.2677-2828, `gaussian_kernel` l.2624, `apply_correction` l.2631, `process_image` l.2830.
  - CLI defaults l.3436-3437; model choice l.3445-3484.
- **GraXpert** `graxpert/background_extraction.py` at git `c3bc2211`, the Umbriel release. This file is identical on
  `main`; its last change was ce16269 on 2024-05-02.
  - `extract_background()` l.27-106 is the AI branch; l.160-176 do the correction and the [0,1] clip.
  - `gaussian_kernel()` l.22-24.
  - The installed `/opt/GraXpert/lib/graxpert/background_extraction.pyc` contains the same `truncate`/`ksizes` code.
- **GraXpert** `astroimage.py` (loader and save) and `cmdline_tools.py` (`BGECmdlineTool`).
  Defaults from `preferences.py`: `smoothing_option=0.0`, `corr_type="Subtraction"`.

## Algorithm (identical in GraXpert and Siril's port except where noted)

1. **Input.** The image is (H,W,C) float32 and should be in [0,1]; uint16 is divided by 65535.
   - The GraXpert binary loader min/max-rescales the whole image to [0,1] if any pixel is <0 or >1.
     Our full stack has a max of 1.0000151, so the binary rescales it.
   - Siril's script passes Siril's pixel buffer through unchanged.
2. **Downsample.** `cv2.resize(img, (240,240), INTER_LINEAR)`.
   - The aspect ratio is ignored, so a 2575x4151 image is squeezed into a square.
     One low-res pixel covers 10.7 x 17.3 original pixels, so resolution is anisotropic.
   - INTER_LINEAR is a 2x2-tap bilinear sample, not an area average. Each low-res pixel reads about 4 of the
     roughly 185 pixels it represents, so stars and noise alias in. The model has to cope with that.
3. **Pad.** `np.pad(..., 8, mode="edge")` to 256x256.
4. **Normalise per channel:** `x = clip((x - median)/MAD * 0.04, -1, 1)`.
   - Median and MAD are taken over the padded 256² image (MAD is not scaled by 1.4826).
   - So ±1 corresponds to ±25 MAD. Anything brighter, such as stars or bright nebula cores, is clipped before the model sees it.
   - Mono images are replicated to 3 channels.
5. **Model.** ONNX input `gen_input_image` (N,256,256,3), NHWC float32; output `sequential_15` (N,256,256,3).
   - The output is a background in the same normalised units. There is no residual or skip connection, and no mask input.
   - De-normalisation: `bg = out/0.04*MAD + median`. Each channel is predicted jointly from RGB, but has its own scale.
   - The model file is 217 MB; one inference takes about 40 ms on CPU, and loading the session about 0.3 s.
6. **Optional smoothing:** `GaussianBlur(sigma = 20*smoothing)` at **256 px resolution, padding included**.
   - smoothing=1 means sigma=20 low-res px, i.e. 1/12 of the image size.
7. **Crop and blur.** Crop the padding to 240x240, then apply `GaussianBlur(sigma=3)`, always.
   - The kernel size differs (the only algorithmic difference between the two implementations):
     - GraXpert: ksize = round(4σ), made odd (11x11 for σ=3), i.e. truncated at ±1.67σ.
     - Siril's port: ksize = int(8σ+1) (25x25).
   - The same difference applies to the smoothing blur: σ=10 gives 39 vs 81 taps.
   - OpenCV's default border is BORDER_REFLECT_101.
8. **Upsample:** `cv2.resize(bg, (W,H), INTER_LINEAR)`, plain bilinear from 240x240.
   - The effective background resolution is about σ = 3·W/240 = **W/80 horizontally and H/80 vertically**:
     32 x 52 px on the full stack, 13 px on a 1024² crop.
   - Results therefore depend on crop size; the method is not crop-equivariant.
9. **Correction**, then the result is clipped to [0,1]:
   - Subtraction: `out = img - bg + mean(bg)`, where the mean is over **all channels**. This also neutralises the
     background colour to grey (a free "background neutralisation").
   - Division: per channel, `out = img/bg * mean(img_c)`.
   - The final clip to [0,1] destroys anything pushed negative, e.g. no-data borders.
10. **Edges and zeros.** There is no special handling at all.
    - No-data pixels (black or constant borders from registration) are treated as sky. They are downsampled together
      with real sky, and edge padding extends them.
    - There is no mask, no coverage input and no rejection of stars or nebulae, beyond the ±25 MAD clip and whatever the model learned.
    - Per the GraXpert authors, the model was trained on images whose targets were GraXpert's own RBF-interpolated
      backgrounds (see docs/research.md). It therefore learned "smooth RBF-like surface" as its prior.

### Parameters and differences between Siril's script and the GraXpert binary

| | GraXpert 3.1.0rc2 CLI | Siril GraXpert-AI.py 2.0.4 | `graxpert_bge.py` |
|---|---|---|---|
| smoothing default | 0.0 | **0.5** (GUI and CLI) | 0.0 (pass `--smoothing 0.5` to mimic Siril's default) |
| correction default | Subtraction | subtraction | subtraction |
| model | latest local (or `-ai_version`) | highest version string in the models dir (1.0.1) | same |
| σ=3 blur kernel | 11x11 (truncated) | 25x25 | `--kernel siril` (default) or `graxpert` |
| [0,1] rescale on load | yes, if outside [0,1] | no | `--rescale` |
| execution provider | CPU on AMD (no ROCm in the build) | always CPU | ROCm unless `--cpu` |
| mono + division | works | **crashes**: `apply_correction` loops over 3 channels on a (1,H,W) array, giving "index 1 is out of bounds" and no output | works (GraXpert behaviour) |
| output | `<name>.fits` float32 (C,H,W); `-bg` writes `<name>_background.fits` | replaces the loaded image; `-keep_bg` writes `<name>_bg.fit` | `out.fit`, `--save-bg` |

Row order: GraXpert, Siril's pixel buffer and astropy all use FITS row order (row 0 first). The model is not
flip-equivariant, so this matters; all three agree.

## Runtime

Ryzen CPU + RX 9070 XT:

- Port: **0.44 s** for the full 3x4151x2575 stack (0.71 s wall time including Python start and FITS I/O),
  and about 0.06 s for a 1024² crop.
- GraXpert CLI: 2.2-2.8 s per call, mostly startup.
- The inference itself takes milliseconds. The time goes into the full-resolution resize and the correction.

## Verification

Test inputs:

- `A`: 1024² RGB centre crop.
- `B`: full stack 2x INTER_AREA downsampled, clipped to [0,1]; contains stacking edges and no-data borders.
- `C`: 1024² bottom-left corner crop.
- `M`: mono crop (green channel of A).
- `full`: the full stack, which also exercises the binary's rescale path.

GraXpert was run as `GraXpert -cli -cmd background-extraction -gpu false -bg -output ...` on copies in the scratch dir.

**Against the GraXpert binary** (`--graxpert-binary`). Values are max |difference| / RMS difference.

| case | output, CPU | background, CPU | output, ROCm |
|---|---|---|---|
| A, smoothing 0, subtraction | 1.5e-8 / 7.5e-9 | **0 (bit-exact)** | 6.0e-8 / 7.7e-9 |
| A, smoothing 0.5, subtraction | 6.0e-8 / 3.7e-9 | 0 | 6.0e-8 / 3.8e-9 |
| A, division | 1.2e-7 / 4.9e-9 | 0 | 1.2e-7 / 5.2e-9 |
| B, half-res full frame | 6.0e-8 / 2.2e-8 | 1.9e-9 | 7.8e-8 / 2.2e-8 |
| C, corner | 1.5e-8 / 3.8e-9 | 0 | 6.0e-8 / 4.5e-9 |
| M, mono | 1.5e-8 / 3.7e-9 | 0 | 3.0e-8 / 3.9e-9 |
| full (rescale path) | 6.0e-8 / 2.6e-8 | 3.7e-9 | 7.5e-8 / 3.0e-8 |

**Against Siril's code.** The real `BGEProcessing` methods were extracted from `GraXpert-AI.py` with `ast` and run
with sirilpy stubbed out; Siril itself was not run, because its script writes into `~/.config/siril`.
The default mode is **bit-exact (max |difference| = 0)** for A, B, C, M and full, at smoothing 0 and 0.5, for both
subtraction and division (except mono division, where Siril's code fails as noted above).

**Siril port vs GraXpert binary** (kernel and rescale difference), on the background:

| image | max abs | RMS | background std |
|---|---|---|---|
| benign crop | 1.6e-5 | 1.8e-6 | 1.6e-3 |
| images with strong edges or no-data borders | 1.4e-3 | 2.0e-4 | 6.1e-3 |

The two implementations are therefore not interchangeable on Seestar stacks with borders.

## Why GraXpert AI cannot remove sharp stacking-edge steps (our main differentiator)

All measurements are on the full stack, using Siril's algorithm with smoothing 0.

**Injection test.** A known step A = 2e-3 (about 5% of the sky level, 6σ of the per-pixel noise) was added, and the
`out(injected) - out(clean)` difference was profiled.

1. **Interior vertical step at x = W/2.**
   - The background follows the step, but only as a ramp. It goes from 9% of the step at -60 px, through 45% at
     the edge, to 96% at +100 px: a 10-90% width of about 100 px.
   - The output keeps a **±0.5·A dipole seam**: -0.45·A just left of the edge and +0.54·A just right, decaying over about 100 px each side.
   - A horizontal step (vertical direction, 17.3 px per cell) gives a ramp about 1.6x wider: 0.09 at -100 px, 0.87 at +100 px, 1.0 at +200 px.
2. **Low-coverage border band, 200 px wide.**
   - Inside the band, 12-22% of the step remains.
   - At the band's inner edge there is a +0.62·A / -0.37·A seam.
3. **Narrow band, 60 px wide (typical for field rotation).**
   - The background only reaches 32-64% of the step, so 39-70% of the step remains inside the band.
   - There is a -0.29·A undershoot just outside.

The cause is structural:

- The model sees the image at 240x240, so one cell spans 10-17 px here and more on larger stacks.
- Its output is then blurred by σ=3 cells and bilinearly upsampled. That alone limits any edge in the background to
  ±2σ ≈ ±65 x ±105 px, whatever the network predicts.
- The training targets were smooth RBF surfaces, so the network has no notion of a discontinuity.
- It has no coverage or mask input, so it cannot know where the steps are.

The smoothing option makes all of this worse.

**No-data borders are worse still.** The registered Seestar stack has rotated no-data wedges, about 2% of the pixels
and up to 14 px wide on the left. They hold a constant value per channel: (3.4e-3, 4.2e-3, 1.5e-5) after SPCC,
against a sky of about 4e-2.

- GraXpert treats the wedges as dark sky, so its background dips near every border.
- After subtraction this leaves **bright bands along all borders**: median +9.6e-3 (about 25% of the sky level) within
  30 px of the no-data region, +2.8e-3 at 30-80 px, and a slight undershoot (-0.5e-3) at 80-150 px. They have
  strong colour casts: the B-G residual reaches +6e-3.
- The wedges themselves become negative and are clipped to 0.
- Simply filling the no-data pixels with the nearest valid pixel before running GraXpert cuts the border bands to
  +1.1e-3 / +1.0e-3 / +0.4e-3. Our tool must at minimum mask or inpaint no-data and low-coverage regions before modelling.

The real coverage steps in this stack are about 0.4-0.8e-3 (1-2% of the sky, 1-2σ per pixel, but highly
significant over area), and the band edges sit less than 100 px apart. Because they are narrower than GraXpert's
resolution, they pass through almost untouched apart from added dipole seams.

**Other limitations:**

- Background resolution scales with image size (W/80), and anisotropically for non-square images.
- 2x2-tap aliased downsampling means stars and hot pixels add noise to the model input, and the result is not crop- or flip-equivariant.
- The ±25 MAD input clip means very bright extended objects are seen as saturated.
- The subtraction mode neutralises the background colour to the mean over all channels.
- There is no uncertainty output, and no protection for faint extended signal beyond the model's learned prior.

Scratch artefacts (reference GraXpert outputs, test scripts `verify.py`, `verify_siril.py`, `steptest*.py`):
`/tmp/claude-1000/-home-hawa-codeprojects-hawabge/0654afe7-af14-4e23-9f5b-8aad2dd8409b/scratchpad/gxbge/`.
