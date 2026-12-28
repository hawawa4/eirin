# EirinSharpStar

AI star sharpening for [Siril](https://siril.org). EirinSharpStar makes stars smaller, rounder and
tighter, and leaves the background, the noise and the nebula as they were. It works on **linear
and stretched** images, mono or colour, with one main slider.

It is one of the [Eirin](https://eirin.hawawa.org) astrophotography tools and lives in the Eirin
repository, but it is a standalone Siril script: it doesn't need the Eirin app.

![M15 before and after, 60 %, stretched image, 2× zoom](docs/img/before_after_m15.png)

## Contents

- [Why this exists](#why-this-exists)
- [Install](#install)
- [Use](#use)
- [How well it works](#how-well-it-works)
- [How it works](#how-it-works)
- [Limitations](#limitations)
- [Development](#development)
- [License](#license)

## Why this exists

Siril users without PixInsight's BlurXTerminator have two free AI star sharpeners: GraXpert's AI
deconvolution (which Siril can run directly) and Seti Astro's Cosmic Clarity. On Seestar data both
tighten stars, but both also change things they shouldn't:

- **GraXpert changes star colours.** It sharpens each colour channel separately, as three
  unrelated mono images, so the channels disagree about how much light to move. Small stars come
  out green, cyan or yellow, and star brightness becomes inconsistent (star-to-star flux spread
  0.21 against 0.04 for EirinSharpStar). It is also told the star size through a setting that
  can't express anything below about 3.9 px FWHM, which is where most undrizzled Seestar stars are.
- **Cosmic Clarity loses star light.** On linear data a quarter of the star flux disappears at
  amount 0.5, and 40 % at 0.9. It also visibly changes the background (0.3–1.5 σ, against
  0.04–0.13 σ), and at high settings adds many new compact "sources" to stretched images (15 per
  megapixel).
- **Neither lets you say whether the image is linear.** GraXpert expects linear data; Cosmic
  Clarity guesses from the median, and treated dark stretched images as linear, stretching them a
  second time.

EirinSharpStar sharpens stars only: same colours, same star flux, same background and noise, on
linear or stretched images, with a preview that is exactly what *Apply* will do.

Stretched M27 crop at 3× zoom. From the left: original, EirinSharpStar 60 % and 100 %, GraXpert
0.5 and 1.0, Cosmic Clarity 0.5 and 0.9. GraXpert turns the small stars cyan and green:

![M27, stretched: original, EirinSharpStar, GraXpert, Cosmic Clarity](docs/img/m27_str_a.png)

Linear M15 crop (auto-stretched for display), same order. GraXpert tints the faint stars yellow
and green. At 100 % EirinSharpStar leaves a faint dark crescent next to the brightest star, which
is why the default for linear images is 40 %:

![M15, linear: original, EirinSharpStar, GraXpert, Cosmic Clarity](docs/img/m15_lin_a.png)

## Install

1. Download `EirinSharpStar-<version>.zip` from the
   [EirinSharpStar releases](https://github.com/hawawa4/eirin/releases?q=EirinSharpStar&expanded=true).
   The Eirin repository also publishes releases of the Eirin app; you want one named
   *EirinSharpStar*. Unzip it anywhere, for example to `~/siril-scripts/`. You get an
   `EirinSharpStar` folder with the script and the model files.
2. In Siril, open *Preferences → Scripts*, add that `EirinSharpStar` folder to *Script storage
   directories*, and click *Apply*. Restart Siril if the menu does not update.
3. Run it from Siril's *Scripts* menu: *EirinSharpStar → EirinSharpStar.py*.

Requirements: Siril 1.4 or newer with Python scripting. EirinSharpStar uses PyTorch if Siril's
Python already has it (fastest, on the GPU). Otherwise it uses ONNX Runtime and installs it into
Siril's Python on the first run (about 20 MB, CPU). On the CPU a 10-megapixel image takes about a
minute; on a GPU, a few seconds.

## Use

1. Load an image and run EirinSharpStar.
2. Pick the preview area: drag the preview with the mouse, or draw a selection in Siril (this also
   works while the window is open). The preview shows exactly what *Apply* will do there.
3. Move the **Star sharpening** slider. Hold *Compare* to see the original.
4. Click **Apply**. Siril's *Undo* reverts it.

The default strength is **40 % for linear images** and **60 % for stretched ones**. Linear data
needs less: above about 60 %, faint dark halos can appear around the brightest stars. The
*Image is linear* box is set automatically; untick it if your image is already stretched.
The **Nebula & detail** slider (default 0 %) also sharpens non-stellar detail a little.

For linear data, run it after colour calibration and background extraction, before stretching.

From the command line or a Siril script:

```
pyscript EirinSharpStar.py -strength=40 [-nebula=0] [-linear | -stretched] [-cpu]
```

Without `-strength` it uses 40 on linear images and 60 on stretched ones.

## How well it works

Measured on six real Seestar S50 / S50 Pro stacks (1024 × 1024 crops), linear and stretched, on
the same stars in every output. FWHM ratio below 1 means tighter stars. Star flux should stay at
1. Dark ring is the deepest dip around stars in noise units (0 = none). Colour shift, flux spread
and background change should be as small as possible.

| Linear images | FWHM ratio | star flux | flux spread | dark ring (σ) | colour shift | background change (σ) |
|---|---|---|---|---|---|---|
| EirinSharpStar 60 % | 0.82 | 1.00 | 0.04 | −0.003 | 0.024 | 0.04 |
| EirinSharpStar 100 % | 0.62 | 1.01 | 0.05 | −0.44 | 0.034 | 0.08 |
| GraXpert AI deconvolution, stars, 0.5 | 0.74 | 1.06 | 0.21 | −0.03 | 0.21 | 0.07 |
| GraXpert AI deconvolution, stars, 1.0 | 0.56 | 0.99 | 0.39 | −0.21 | 0.32 | 0.09 |
| Cosmic Clarity Sharpen, stellar 0.5 | 0.66 | 0.75 | 0.08 | −0.05 | 0.13 | 0.34 |
| Cosmic Clarity Sharpen, stellar 0.9 | 0.52 | 0.59 | 0.15 | −0.30 | 0.26 | 0.43 |

| Stretched images | FWHM ratio | dark ring (σ) | colour shift | background change (σ) | new sources / Mpx |
|---|---|---|---|---|---|
| EirinSharpStar 60 % | 0.88 | −0.04 | 0.045 | 0.10 | 0.2 |
| EirinSharpStar 100 % | 0.80 | −0.11 | 0.084 | 0.13 | 1.0 |
| GraXpert, stars, 0.5 | 0.86 | −0.12 | 0.141 | 0.09 | 0.2 |
| GraXpert, stars, 1.0 | 0.75 | −0.39 | 0.187 | 0.12 | 0.3 |
| Cosmic Clarity, stellar 0.5 | 0.87 | −0.10 | 0.102 | 0.91 | 1.4 |
| Cosmic Clarity, stellar 0.9 | 0.78 | −0.56 | 0.234 | 1.50 | 14.9 |

On linear data, GraXpert and Cosmic Clarity tighten stars more at the same setting.
EirinSharpStar is tuned to change nothing else: a colour shift 2–9× lower than GraXpert's, the
star flux kept, and the background within a small fraction of the noise. All metrics are in
[docs/benchmark.md](docs/benchmark.md).

## How it works

A small U-Net (about 10 M parameters) is trained only on **synthetic star fields**, where the
right answer is known exactly. Stars are rendered at 4× sub-pixel resolution through realistic
point spread functions (Moffat profiles with halos, plus about 600 PSFs measured from real Seestar
stacks), with saturation, nebulae, galaxies, large bright objects, and correlated
Poisson-Gaussian noise. The target is the same field with a tighter, rounder star profile and the
**same noise**, so the network learns to move star light and nothing else. Random stretches
(STF, arcsinh, GHS-like, gamma, double stretches) are applied identically to input and target,
which is why one model works before and after stretching.

At run time the image is normalised per channel with an exactly invertible midtone transfer,
processed in overlapping tiles, and transformed back. Four safety nets then limit what the network
may change:

- **Background lock:** no large-scale brightness drift.
- **Structure guard:** changes are confined to compact sources, so large nebulae and galaxy cores
  are never treated as blurred stars.
- **Anti-ringing floor:** no pixel drops below the original and the local sky level.
- **Flux lock** (linear data): light is only moved into the star cores, never created.

The preview runs exactly the tiles the full image uses, so it matches *Apply* pixel for pixel.
Details: [docs/DESIGN.md](docs/DESIGN.md).

## Limitations

- At high strength on linear data, faint dark halos can remain around the brightest stars (hence
  the 40 % default).
- Saturated stars with coloured halos can lose that colour, because the halo is what gets
  tightened.
- The model was trained for, and tested on, Seestar-like data (2–8 px FWHM). Data with very
  different sampling may need a lower strength.

## Development

Start with [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md): environment, local data and checkpoints,
how each model was trained and scored, lessons learned, known issues, plan and release steps.

```
./py train/train.py --out runs/vN --steps 26000           # train (uses data_cache/psfs.npz)
./py tools/make_release.py runs/v4ft/ship.pt 0.5.0        # build dist/EirinSharpStar + the release zip
```

| Path | What it holds |
|---|---|
| `plugin/` | Siril script template and the user README shipped in the zip |
| `eirinsharpstar/` | processing pipeline (normalisation, tiling, safety nets), inlined into the script at build |
| `train/` | synthetic data generator, network, training loop |
| `bench/` | benchmark: metrics, runners, preview-consistency and extended-structure checks |
| `baselines/` | runners for GraXpert and Cosmic Clarity used in the benchmark |
| `tools/` | plugin build, release zip, PSF extraction, report generation, GUI self-test |
| `docs/` | development handbook, design notes, benchmark, sirilpy notes |

The benchmark uses the author's own stacks, which are not included; `bench/make_bench_set.py`
shows the expected layout.

## License

MIT, see [LICENSE](LICENSE). `baselines/graxpert_deconv.py` is a port of GraXpert's code and stays
under GPL-3.0 ([LICENSES/GPL-3.0.txt](LICENSES/GPL-3.0.txt)); it is only used for the benchmark
and is not part of the Siril script.
