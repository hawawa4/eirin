# Baseline tools: GraXpert AI deconvolution & Cosmic Clarity Sharpen

Measured on 2026-12-10, Ryzen CPU + RX 9070 XT, using 1024x1024 RGB center crops of
`example/NGC_6755_..._stack_spcc.fit` (linear) and `example/PROCESSED_..._spcc.fit` (stretched).
Run with `~/.local/share/siril/venv/bin/python` (or `.venv/bin/python`), preferably with
`PYTHONDONTWRITEBYTECODE=1`.

```
python baselines/graxpert_deconv.py in.fit out.fit --mode stars --strength 0.5 [--psfsize 5] [--cpu]
python baselines/cosmic_clarity.py  in.fit out.fit --mode "Stellar Only" --stellar-amount 0.5
```

## 1. GraXpert AI deconvolution (`graxpert_deconv.py`)

Installed: GraXpert 3.1.0rc2 "Umbriel" (`/opt/GraXpert`, frozen Python 3.11, onnxruntime 1.20.1 CUDA build).
Models: stars 1.0.0, object 1.0.1 (`~/.local/share/GraXpert/deconvolution-*-ai-models/`).
The port is a line-by-line copy of `graxpert/deconvolution.py::deconvolve()` at the matching
commit (c3bc221); see the module docstring for file/line references.

**Parameters** (CLI `GraXpert -cli -cmd deconv-stellar|deconv-obj file -output name ...`):

| param | default | notes |
|---|---|---|
| `-strength` | 0.5 | 0..1. Multiplied by 0.95 before going to the model (1.0 "brings no results"). |
| `-psfsize` | **5.0** | seeing FWHM in px (the `-h` text says 0.3, which is stale). Mapped to a model condition `sigma`: stars `clip((psf/2.355-1.5)/3, .05, .95)`, object 1.0.1 `clip((psf/2.355-0.5)/5.5, .05, .95)`. |
| `-batch_size` | 4 | speed only. For RGB it becomes 1 tile (= 3 single-channel samples) per run. |
| `-gpu` | true | GraXpert only knows DirectML/CoreML/CUDA -> **CPU on this AMD box**. |
| `-ai_version` | latest local | pass it explicitly, otherwise GraXpert may query its S3 bucket. |

Effective PSF range (because of the clip): **stars model: 3.89-10.24 px FWHM**. Any psfsize
below ~3.9 px gives exactly the same result as 3.9. Object model: 1.83-13.48 px.

**Preprocessing / algorithm**
- Loader (`astroimage.py`): float32; if any pixel < 0 or > 1 the whole image is min/max-rescaled
  to [0,1] (global, all channels). The output stays in that rescaled range.
  Our stretched example has range [-0.033, 1.149], so GraXpert rescales it.
  `restore_input_range=True` / `--restore-range` maps the result back (benchmark-only extra).
  Siril's `GraXpert-AI.py` script skips this rescale (`rescale_input=False` / `--no-rescale`).
- No global stretch. Per 512x512 tile: subtract per-channel tile min, +1e-5, natural **log**,
  then standardise `(x-mean)/std*0.1` (mean/std over the whole tile). The model predicts
  a residual (`out = in - model(in)`), followed by the inverse transform (`*std/0.1+mean`, exp, `+min-1e-5`).
  The log does the "stretching". GraXpert applies it to the (linear) data it was given, so the tool
  is meant for linear data. Stretched data runs fine but is not what the model expects.
- Every colour channel is processed independently as a mono image (no luminance split).
- Tiling: window 512, stride 448. Only the central 448x448 of each tile is kept, with **no blending**
  (hard seams on a 448 px grid). The image is padded by repeating its last rows/cols, not by mirroring.
  1024x1024 -> 3x3 tiles. The final result is clipped to [0,1].

**Verification against the real binary** (same crop, strength 0.5, psfsize 5.0):

| case | max abs diff | rms diff |
|---|---|---|
| stars, linear crop, port on CPU | 7.2e-7 | 3.5e-9 |
| stars, linear crop, port on ROCm | 2.3e-6 | 1.1e-8 |
| object, linear crop, CPU | 2.6e-6 | 4.3e-9 |
| stars, stretched crop (rescale path), CPU | 2.4e-6 | 3.6e-8 |

The differences are only float32 rounding (the RMS change from deconvolution itself is about 2e-3).
With `--no-rescale` on the stretched crop the result differs by 2.2e-2 rms, which confirms that the
rescale matters.

**Runtime, 1024x1024 RGB**

| | time |
|---|---|
| GraXpert binary, CPU (its only option here) | 12.3 s deconv, 15.7 s wall incl. startup (object: 13.3 s wall) |
| port, CPU EP | 11.5-12.4 s |
| port, ROCm EP (onnxruntime-rocm 1.22.2) | 17.2 s warm, 29 s on the first call in a process (MIOpen kernel search) |

On this GPU the ROCm EP is **slower than the CPU** (1.9 s vs 1.05 s per 3x512x512 batch).
For timing comparisons, `use_gpu=False` is both faster and what real GraXpert does on this machine.
The ROCm run also prints harmless `MIOpen ... IsEnoughWorkspace` warnings.

## 2. Cosmic Clarity Sharpen (`cosmic_clarity.py`)

Installed: `/opt/CosmicClarity/SetiAstroCosmicClarity`, banner "Sharpen V6.5 AI3.5s". It is a
PyInstaller build with Python 3.12 and CUDA torch. Its source is `SetiAstroCosmicClarity.py`
from github.com/setiastro/cosmicclarity.

**Invocation.** The binary processes *every* file in `<exe_dir>/input` and writes
`<exe_dir>/output/<name>_sharpened.<ext>`. If any of mode/stellar_amount/nonstellar_strength/
nonstellar_amount is missing it opens a Qt dialog, so the wrapper always passes all four. To keep
/opt untouched, each call builds a temporary shadow install: a copy of the 45 MB launcher plus
symlinks to `_internal/` and the models, with its own input/ and output/ dirs. The wrapper writes
float32 FITS. Siril's script writes float32 TIFF; both give bit-identical output (verified, max diff 0).
Repeated runs are deterministic (max diff 0).

**Parameters**

| param | wrapper / Siril default | bare-binary default | notes |
|---|---|---|---|
| `--sharpening_mode` | Stellar Only | (GUI) | Stellar Only / Non-Stellar Only / Both |
| `--stellar_amount` | 0.5 | 0.9 | blend: `(1-a)*in + a*model(in)` |
| `--nonstellar_strength` | 3 | (GUI) | 1..8. Blends between the radius 1/2/4/8 models. Unused in Stellar Only. |
| `--nonstellar_amount` | 0.5 | 0.9 | blend for non-stellar |
| `--auto_detect_psf` | wrapper off, Siril script **on** | off | per-chunk SEP FWHM picks the non-stellar radius (non-stellar only) |
| `--sharpen_channels_separately` | off | off | otherwise only luminance is sharpened |
| `--disable_gpu` | - | - | ignored here: there is no GPU path on AMD |

**Preprocessing**
- Float input is used as is (no rescale). uint16 is divided by 65535. Mono is replicated to 3 channels.
- Pads 16 px of the global median, which is removed at the end.
- **Linear auto-detection:** if `median(img - min(img)) < 0.08`, it applies an unlinked per-channel
  midtones stretch to median 0.25. After sharpening it inverts that stretch using the medians of the
  *sharpened* image, then adds back the min and clips to [0,1]. So it accepts both linear and
  stretched input, but you cannot choose which. **Our "stretched" example is also detected as
  linear** (median(x-min) is 0.069 on the crop and 0.077 on the full image), so CC stretches it a second time.
  `cc_treats_as_linear(img)` reproduces the rule. The `linear=` argument only warns on mismatch.
- Color: RGB -> YCbCr, only Y is sharpened, then CbCr are merged back.
- 256x256 chunks with 64 px overlap. A 16 px border of every chunk is discarded and overlaps are averaged.
  Stellar and non-stellar are applied in sequence for "Both".
- Output is clipped to [0,1]: Y/Cb/Cr and the merged RGB are clipped in `merge_luminance`, and the
  unstretch clips again. On the stretched crop, the input range [-0.031, 1.132] came back as [0, 0.969].

**GPU: not used.** The binary prints "No GPU acceleration available. Using CPU." It bundles
CUDA-only torch (+ CUDA onnxruntime), and DirectML exists only on Windows. It cannot be pointed
at ROCm torch (the bundle is cp312, the Siril venv is cp314). The `.onnx` models
(`deep_sharp_stellar_cnn_AI3_5s.onnx`, ...) could be run with onnxruntime-rocm through a
re-implementation, but that would no longer be "the installed tool".

**Runtime, 1024x1024 RGB** (including process start and model load; CPU):
Stellar Only 9.4 s (stretched crop 8.9 s), Both 25.3 s, Both + auto PSF 27.7 s.

## Fairness checklist
- GraXpert expects linear [0,1] data and does its own per-tile log "stretch". CC handles both
  linear and stretched data through its 0.08 median rule. When benchmarking on stretched data,
  note that GraXpert rescales out-of-range inputs and CC may treat dark stretched images as linear.
- GraXpert deconvolves each RGB channel independently, which can shift star colour. CC sharpens
  luminance only.
- GraXpert has hard tile seams every 448 px. CC averages overlapping chunks.
- GraXpert's "strength" and CC's "amount" are not comparable. CC's amount is a linear blend with
  the input. GraXpert's strength is a model condition (scaled by 0.95), and the final output is
  not a blend.
- Both tools clip to [0,1]. Out-of-range pixels in the stretched example are rescaled by GraXpert
  and clipped by CC.
- Neither tool uses this GPU in its official build. Compare CPU times, or note the difference.
