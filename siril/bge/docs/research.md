# EirinBGE: background-gradient extraction research notes

Scope: BGE for linear one-shot-colour (OSC) stacks from ZWO Seestar S50/S30-class alt-az smart telescopes, shipping as a Siril 1.4 Python script, aiming to beat GraXpert AI BGE. The main differentiator is repairing stacking-edge steps (sharp-edged bands with low coverage).

Conventions: every claim carries a source link where one was found. "(unverified)" means I could not confirm it from a primary or secondary source during this research. "(inference)" marks my own reasoning. Research date: 2026-12.

---

## 0. TL;DR

- No tool found in this search **repairs** low-coverage stacking-edge bands after stacking by using a coverage or weight map. Every mainstream tool advises cropping. Siril 1.5's new automatic BGE says outright that borders "must be cropped away before" running it ([Siril latest docs](https://siril.readthedocs.io/en/latest/processing/background.html)).
- The tools that mitigate edges do it at stacking time:
  - Siril `stack -feather=` and `-overlap_norm` ([Siril commands](https://siril.readthedocs.io/en/stable/Commands.html)).
  - APP Multi-Band Blending (MBB) and Local Normalization Correction (LNC) ([APP FAQ](https://www.astropixelprocessor.com/community/faq/mbb-multi-band-blending-what-does-it-and-when-do-you-change-the-settings-for-it/)).
  - PixInsight LocalNormalization and NormalizeScaleGradient (NSG) per sub.
  - Mosaic seam tools: GradientMergeMosaic (Poisson), Montage `mBgModel`, `reproject match_background`.
- These seam-levelling methods are a direct template for post-stack edge repair. Treat each coverage region like a mosaic tile and level it.
- GraXpert AI cannot fix steps by construction. It resizes the whole image to 240×240, edge-pads to 256, predicts, crops back to 240², blurs with σ=3 low-res px, then bilinear-upsamples ([GraXpert source](https://github.com/Steffenhir/GraXpert/blob/main/graxpert/background_extraction.py)). It was trained on before/after pairs produced mostly by GraXpert's own RBF ([developer post, AstroBin](https://app2.astrobin.com/forum/topic/101514/steffen-hirtle-graxpert/graxpert-20-and-pixinsight-script)).
- Siril registration stores per-frame homographies (`seq.regparam[..].H`) and inclusion flags, readable from sirilpy (used in local scripts `utility/SuperStack.py` and `RegistrationInspector.py`). Siril ignores exact-zero pixels when stacking ([Siril drizzle docs](https://siril.readthedocs.io/en/latest/preprocessing/drizzle.html)). So an **exact per-pixel coverage map can be rebuilt from the sequence**, even though Siril writes no coverage map (only rejection maps).
- Recommended design is hybrid:
  - (a) Detect coverage regions: exact from registration data, otherwise estimated from the noise map plus straight-edge detection.
  - (b) Explicit piecewise-smooth step levelling with known edge set (Mumford-Shah with a given discontinuity set, solved as linear least squares or Poisson).
  - (c) A learned smooth-gradient model at higher resolution than GraXpert, conditioned on the starless image, coverage, noise and masks.
  - (d) Training data simulated at sub level, with alt-az field rotation and a Siril-like stacker. This yields exact ground-truth backgrounds including the steps.

---

## 1. Existing BGE approaches and their failure modes

### 1.1 PixInsight DBE / ABE (sample-and-fit)
- **DBE (DynamicBackgroundExtraction)**
  - The user places sample boxes (or generates a grid). Samples are rejected or weighted by a tolerance on robust statistics.
  - A smooth surface (2-D surface splines / thin-plate-like) is fitted and subtracted or divided (PI reference docs; the doc URL now 404s, details from long-standing PI documentation, unverified).
  - Failure modes:
    - The model depends strongly on sample placement. Conejero: "if you change the location of a single sample, the entire gradient model changes, maybe dramatically" ([PI 1.8.9-2 release post](https://pixinsight.com/forum/index.php?threads/pixinsight-1-8-9-2-build-1601-released.22860/)).
    - Faint extended nebulosity gets sampled as "background".
    - Peris shows DBE leaving "subtle, doubtful color and brightness variations". "At the level of the galactic cirrus we cannot discern the veracity of the remaining structures" ([PI multiscale gradient correction tutorial](https://pixinsight.com/tutorials/multiscale-gradient-correction/)).
- **ABE (AutomaticBackgroundExtractor)**
  - Automatic box grid with rejection, then a global polynomial (function degree typically ≤4) fit (unverified, PI doc 404).
  - Failure modes:
    - Global polynomials cannot represent local or stepped structure. They ring and overshoot at borders.
    - Ragged stack edges drag the fit (see §2).

### 1.2 PixInsight GradientCorrection (GC, March 2024) and MultiscaleGradientCorrection (MGC) / MARS
- **GC**: released in PI 1.8.9-2 (build 1601).
  - Described as "a new algorithm based on robust statistical and multiscale image analysis".
  - Converges to a stable solution and needs no sample placement ([release post](https://pixinsight.com/forum/index.php?threads/pixinsight-1-8-9-2-build-1601-released.22860/)). The official reference page was written by E. L. Radice (not fetched: 404 for automated fetch).
  - Parameters seen in workflows ([chaoticnebula GC guide](https://chaoticnebula.com/how-to-use-pixinsight-gradient-correction/), [Cloudy Nights thread](https://www.cloudynights.com/forums/topic/912990-new-pixinsight-gradient-tool/)):
    - scale (default 5) and smoothness (0.4);
    - low/high threshold and tolerance;
    - automatic convergence;
    - simplified model (low-degree polynomial first);
    - structure protection (threshold, amount) with a viewable protection mask.
  - Users report better colour results than DBE/GraXpert on OSC data (same CN thread).
  - Failure mode reported: sharp-edged gradients stay unless scale/smoothness are lowered (chaoticnebula). Steps are not modelled.
- **Siril 1.5 "Automatic" BGE** ([latest docs](https://siril.readthedocs.io/en/latest/processing/background.html)) appears closely modelled on GC (inference from the near-identical parameter set: scale 1–10, smoothness, simplified model + degree, protection threshold/amount, downsample).
  - Algorithm per the docs:
    1. Fit a model to all pixels.
    2. Robust residual stats (σ=1.4826·MAD).
    3. **Asymmetric** sigma clipping (bright outliers rejected harder).
    4. Remove protected structures.
    5. Refit until the kept set stabilises.
  - Rejected regions are filled by "harmonic-style inpainting, using repeated low-pass filtering" (box-blur Gaussian).
  - Per channel, on a downsampled copy.
  - Explicitly: stacking borders "**must be cropped away before** running the automatic method".
- **MARS / MGC** ([MARS doc](https://pixinsight.com/doc/docs/MARS/MARS.html), [MARS page](https://pixinsight.com/mars/), [Stirling guide](https://stirlingastrophoto.com/posts/multiscale-gradient-correction/), [Starguide](https://astroguide.starlust.de/html/MARS.html)):
  - Concept from Peris 2020. Over a small field a gradient "behaves as a constant shift in color and brightness". So compare a narrow-field target with a gradient-free wide-field reference at large scales.
  - Recipe: model = MMT large-scale layers of (target − k·reference); then `T1 − model + med(model)` ([tutorial](https://pixinsight.com/tutorials/multiscale-gradient-correction/)).
  - MARS is a survey of "encoded, large-scale surface maps" built from 35 mm and 135 mm full-frame mono data at dark sites in southern Spain, plus user contributions (MARS-u, 3–50° FOV, Bortle 1–4).
  - DR1 ≈ half the northern sky at 22″/px (diyphotography/Starguide via search). The database is a single `.xmars` (~1.35 GB, v1.1.1 as of 2025-08), PI-only (proprietary).
  - MGC needs a plate-solved linear image plus SPFC flux metadata. Parameters: gradient scale (default 1024 px; 256 reaches the corners better), structure separation (default 3; 1–2 for corners), model smoothness.
  - Limitation for us: proprietary and PI-only. Coverage is still incomplete (northern-heavy DR1).
  - At 22″/px a 1.3° Seestar field is only ~210 reference pixels wide. That is fine for gradients but can't help with sharp edge steps (inference).
- **Seti Astro "Survey Reference Gradient Correction" (SRGC)**: a free MARS analogue in SASpro ([survey_gradient.py](https://github.com/setiastro/setiastrosuitepro/blob/main/src/setiastro/saspro/survey_gradient.py)).
  - Fetches a HiPS cutout on the image WCS via CDS hips2fits. Surveys: NSNS narrowband ~10″, DSS2, SDSS9, SHASSA...
  - Robustly fits `B_t ≈ a + b·B_r` at reduced resolution (long side 1024). Gradient = residual.
  - Caveat from the code comments: DSS2 blue is poorly mirrored, and survey outages happen.

### 1.3 Per-sub normalisation before integration (PixInsight)
- **LocalNormalization (LN)**
  - Per sub, models large-scale differences to a reference at a given scale (default 1024 px; 256 removes more artefacts). Writes `.xnml` files used by ImageIntegration/DrizzleIntegration ([chaoticnebula LN](https://chaoticnebula.com/pixinsight-local-normalization/), [Stirling LN reference](https://stirlingastrophoto.com/posts/localnormalization-and-reference-image/)).
  - The reference can be an integrated, DBE'd "ideal" frame.
- **NormalizeScaleGradient (NSG, J. Murphy)**
  - Stellar photometry for a single scale factor per frame. Surface spline for the relative gradient vs the reference ([NSG site](https://astroprocessing.com/nsg.html), [CN discussion](https://www.cloudynights.com/forums/topic/814415-pixinsight-when-to-use-ln-vs-nsg-vs-an/)).
  - All frames end up with the reference's gradient, which still must be removed after stacking.
  - Warning: black registration borders must stay exactly 0. "Tiny offsets from zero can have a significant affect on the gradient model".
- Relevance:
  - These remove the *cause* of edge steps: per-sub gradient differences.
  - AstroBin users recommend LN for varying-SNR edge areas from dither/drift ([AstroBin thread](https://app.astrobin.com/forum/topic/113629/uneven-background)).
  - Siril 1.4 has only global normalisation (additive/multiplicative ± scale, IKSS), plus overlap normalisation for mosaics ([Siril commands](https://siril.readthedocs.io/en/stable/Commands.html)).

### 1.4 Siril background extraction (1.4 stable; 1.5 dev)
([stable docs](https://siril.readthedocs.io/en/stable/processing/background.html), [latest docs](https://siril.readthedocs.io/en/latest/processing/background.html), [gradient tutorial](https://siril.org/tutorials/gradient/))
- **Polynomial**: degree 1–4 (capped: higher orders are unstable).
  - Degree 1 is recommended for individual subs.
  - Polynomial mode handles Bayer CFA data per sub-channel, which is useful before drizzle.
- **RBF**: thin-plate φ(r)=r² log r. Smoothing adds s·I to the system matrix (default 50%; CLI `-smooth=0.5`). Needs fewer samples than the polynomial.
- **Samples**:
  - grid density "samples per line" (default 20);
  - tolerance in MAD units (`median + tol·MAD`, default 1.0);
  - "keep all samples";
  - 1.5 adds random placement (SetiAstro-like), `-gradient` (move each sample to a local-minimum median), and `-border=` exclusion strip;
  - selection-restricted placement "keeps edge samples out of black or unevenly covered borders".
- **Dither** option against banding after subtraction.
- **CLI**: `subsky {-rbf|degree} [-dither] [-samples=] [-tolerance=] [-smooth=] [-existing]`. `-existing` uses samples set from Python via `SirilInterface.set_bgsamples()`. `seqsubsky` applies the same to every frame of a sequence.
- **Failure modes**: same as DBE/ABE (sample dependence, global smoothness). Steps at stack edges become ringing or residual bands.

### 1.5 GraXpert
- **Interpolation methods** ([source](https://github.com/Steffenhir/GraXpert/blob/main/graxpert/background_extraction.py)):
  - Each sample point value = sigma-clipped median of a box (`sigma_clipped_stats`, grow=4).
  - Interpolation runs on a downscaled grid, then a bilinear resize to full size.
  - **RBF**: `RadialBasisInterpolation` with selectable kernel; smooth = smoothing·‖v‖/√n.
  - **Splines**: `scipy.interpolate.bisplrep` with order k and s = smoothing·n.
  - **Kriging**: pykrige `OrdinaryKriging`, spherical variogram.
- **AI** (brief; ported separately):
  - Downscale the full image to 240×240 plus 8 px edge-padding to 256².
  - Per-channel median/MAD normalisation ×0.04, clipped to [−1,1]. So anything brighter than ~median+25·MAD is clipped, which acts as protection.
  - ONNX inference, optional user Gaussian (σ = 20·smoothing), unpad to 240², Gaussian σ=3 low-res px, bilinear upsample (source above). Exact port, verification and measured edge behaviour: `baselines/graxpert_bge.py`, `baselines/NOTES.md`.
  - Model versions are selectable (`-ai_version`, e.g. 1.1) ([README](https://github.com/Steffenhir/GraXpert)).
  - Training: "pairs of images, with and without gradients… in most cases we used the RBF algorithm… the network learned how to create background models like the RBF algorithm does" (Frank Sackenheim, [AstroBin](https://app2.astrobin.com/forum/topic/101514/steffen-hirtle-graxpert/graxpert-20-and-pixinsight-script)).
  - Training code and data are not public ([issue #240](https://github.com/Steffenhir/GraXpert/issues/240)).
  - Consequences (inference):
    - Effective resolution is W/240 × H/240 px per cell (aspect ratio is ignored; 10.7 × 17.3 px on the 2575×4151 NGC 6755 S50 stack) before the σ=3-cell blur. Measured (baselines/NOTES.md): an injected step becomes a ~100 px (horizontal) to ~160 px (vertical) ramp, leaving a ±0.5·step dipole seam, and 39–70% of a 60 px border band survives. No-data wedges are treated as dark sky and produce +25%-of-sky bright bands along borders.
    - Its quality ceiling is roughly "a good RBF fit".
  - Community advice is always to crop stacking edges first: "the dark edges will ruin your background extraction model"; uneven bands are "the usual result when doing a gradient removal with edge stacking artifacts still present" ([SGL](https://stargazerslounge.com/topic/439950-background-extraction-problems-after-stacking-help/)).

### 1.6 Seti Astro (Franklin Marek) tools
- **ADBE/ABE in SASpro** ([abe.py](https://github.com/setiastro/setiastrosuitepro/blob/main/src/setiastro/saspro/abe.py), [docs](https://github.com/setiastro/setiastrosuitepro/blob/main/src/setiastro/saspro/docs/abe.html)):
  - polynomial degree 0–6 plus an optional multiquadric RBF refinement;
  - fit on a 4–32× downsampled copy;
  - auto sampler avoids the brightest ~50% per quartile, with polygon exclusion areas;
  - subtract or divide.
  - `ignore_nodata` auto-detects zero/NaN wedges from registration, dilates them by `nodata_pad_px` (4) and excludes them from sampling. Without this, "the polynomial fit tries to interpolate the frame down to 0.0 along those wedges". This is *exclusion*, not repair.
- **Multiscale multiplicative stage** ([abe_multiscale_gradient.py](https://github.com/setiastro/setiastrosuitepro/blob/main/src/setiastro/saspro/abe_multiscale_gradient.py)):
  - targets "SHARP-EDGED, MULTIPLICATIVE defects" (dust motes, reflections, filter-edge shadows) after normal ABE.
  - Pipeline: DarkStar star removal → MAD protection mask → inpaint on a downsampled copy → log-space à-trous decomposition → sum a scale band → `img·median(grad)/grad`.
  - Closest existing thing to "sharp-edged background" handling, but it is multiplicative and not coverage-aware.
- **Siril port**: local `~/.local/share/siril-scripts/processing/AutoBGE.py` (A. Knagg-Baugh, from SAS AutoDBE: poly degree + RBF smooth + exclusion polygons).
- **Cosmic Clarity**: sharpen, denoise, DarkStar (star removal), super-resolution and satellite engines ([SASpro tree](https://github.com/setiastro/setiastrosuitepro)). There is no BGE model in Cosmic Clarity.
- SASpro also has a `seestar_mosaic.py` and its own stacking suite (not inspected in detail).

### 1.7 Star-removal-first approaches
- StarNet (N. Misiura; Siril has a `starnet` command and `seqstarnet` ([Siril commands](https://siril.readthedocs.io/en/stable/Commands.html))), StarXTerminator (RC-Astro), DarkStar (SAS).
- Typical recipe: remove stars, then model the background on the starless image (median/RBF/GC), subtract from the original.
- Benefits:
  - Removes the main contaminant of sample boxes.
  - Avoids bright-star halo bias. LSST work shows scattered starlight inflates sky estimates and causes over-subtraction ([Watkins+2024](https://arxiv.org/abs/2401.12297), [LSST bright-star pipeline](https://arxiv.org/abs/2408.04387)).
- Risks: starless networks hallucinate in nebulae and leave residual blobs.
- Use the starless image as a *conditioning input*, not as the sole truth (inference).

### 1.8 RC-Astro GradientXTerminator (Photoshop)
- Grid-based extraction with "Detail" (grid fineness: coarse/medium/fine) and "Strength/Aggressiveness" (stiffness of a "rubber sheet" surface). There is a "Balance background color" option.
- The user lassos objects to exclude. Recommended two passes: coarse/low, then fine/high ([manual](https://www.rc-astro.com/resources/GradientXTerminator/manual.html), [tutorial](https://www.rc-astro.com/resources/GradientXTerminator/tutorial.html)).
- No step handling.

### 1.9 Professional sky estimation (survey pipelines)
- **SExtractor** ([Bertin & Arnouts 1996](https://ui.adsabs.harvard.edu/abs/1996A%26AS..117..393B)):
  - mesh (e.g. 64 px) with iterative κσ clipping;
  - mode ≈ 2.5·median − 1.5·mean (median if crowded);
  - median-filter the mesh, then bicubic-spline interpolation.
- **photutils `Background2D`**: same scheme ([docs](https://photutils.readthedocs.io/en/stable/user_guide/background.html)): box_size, filter_size, SigmaClip, `MedianBackground`/`SExtractorBackground`, `coverage_mask`, `BkgZoomInterpolator`.
  - The mesh approach is intrinsically low-resolution, so it cannot keep steps, and it over-subtracts around extended sources.
- **NoiseChisel / Gnuastro** ([Akhlaghi & Ichikawa 2015](https://arxiv.org/abs/1505.01664), [Akhlaghi 2019](https://arxiv.org/abs/1909.11230)):
  - detects signal far below the noise with erosion/dilation on a low threshold;
  - estimates Sky only on tiles with no detections, using mean–median skewness to reject contaminated tiles;
  - interpolates and smooths.
  - Designed explicitly for LSB preservation.
- **MTObjects**: max-tree statistical attribute filtering. Detects faint extended sources better than SExtractor (Teeninga+2016, Math. Morphology Theory & Appl. 1; comparison Haigh+2021, A&A 645, A107 (links not verified)). Background from flat-tile tests (unverified detail).
- **HSC-SSP** ([Aihara+2019 PDR2](https://arxiv.org/abs/1905.12221)):
  - PDR1 used local 128 px meshes per CCD, which over-subtracted bright-galaxy wings.
  - PDR2 uses a joint focal-plane background with 1k×1k superpixels plus a scaled "sky frame" (mean instrument response from many dithered exposures). This preserves wings much better.
  - PDR3 added a 21.5″ local sky that over-subtracts halos again (see [Li+2022](https://arxiv.org/abs/2111.03557)).
- **Dragonfly**: two-stage sky subtraction. Stage 2 exists because SExtractor masks miss LSB light ([thesis arXiv:2109.00686](https://arxiv.org/abs/2109.00686)). It was the most robust of HSC/DECaLS/SDSS/Dragonfly against over-subtraction of galaxy outskirts ([Li+2022, MNRAS 515, 5335](https://arxiv.org/abs/2111.03557)).
- **LSST / LSB**:
  - [Watkins+2024 (MNRAS 528, 4289)](https://arxiv.org/abs/2401.12297) tests (1) mask+parametric model, (2) stack+smooth dithered exposures, (3) subtract a preliminary coadd from exposures to isolate sky.
  - Undetected flux imposes a pedestal. Stellar scattered light contributes ~28–29 mag/arcsec².
  - Recommends masking + *simple* models after star subtraction. Rubin's pipeline had "insufficient masking … and too complex a sky model" ([LSST:UK newsletter](https://lsst-uk.atlassian.net/wiki/spaces/HOME/pages/3385688065)).
- **Deep LSB imaging**: e.g. [Trujillo & Fliri 2016](https://ui.adsabs.harvard.edu/abs/2016ApJ...823..123T), [Borlaff+2019 HUDF missing light](https://arxiv.org/abs/1810.00002). Conservative, non-aggressive sky models with large masks.
- **Lesson for EirinBGE**: model complexity is the enemy of halos. Keep the smooth model low-complexity, make masking aggressive, and put any complexity into an *explicitly constrained* step layer (inference).

### 1.10 ML papers on astronomical background estimation
- **BKGnet** (PAU Survey): CNN predicts background and its uncertainty under scattered light. 37% better than templates+annulus ([arXiv:1910.02075](https://arxiv.org/abs/1910.02075)). Follow-up **Lumos** predicts background-subtracted flux ([arXiv:2104.02778](https://arxiv.org/abs/2104.02778)).
  - Takeaway: predict uncertainty alongside the background.
- **Diffusion-based**:
  - DDPM inpainting of masked background for Cassini ISS ([arXiv:2608.26524](https://arxiv.org/abs/2608.26524));
  - simulation-based EM with diffusion priors for structured DECaPS backgrounds, evaluated by injection-recovery of stars ([arXiv:2612.12707](https://arxiv.org/abs/2612.12707)).
  - Both found via search and not read in full.
- **Neural posterior estimation with spatially varying sky** ([arXiv:2503.00156](https://arxiv.org/abs/2503.00156)).
- **Cirrus segmentation with U-Nets** (Stripe 82, HSC) ([Smirnov+2023](https://arxiv.org/abs/2301.12410), [arXiv:2602.09779](https://arxiv.org/abs/2602.09779)). Relevant as a "real diffuse signal" detector.
- **Terrestrial analogue**: physically-grounded night-cityscape light-pollution removal with flow matching ([arXiv:2604.09145](https://arxiv.org/abs/2604.09145)).
- **Amateur-domain**: no peer-reviewed paper on learned gradient removal for amateur stacks was found. GraXpert is the de facto reference.

### 1.11 Generic computational-photography tools for "smooth illumination + piecewise steps"
- **Piecewise-smooth models**:
  - [Mumford & Shah 1989](https://doi.org/10.1002/cpa.3160420503) (smooth regions plus an edge set), with Ambrosio–Tortorelli or Chan–Vese relaxations.
  - If the edge set is **known** (coverage boundaries), the problem becomes linear least squares: per-region smooth fields with a shared smoothness prior (inference).
  - Fast variants: [L0 gradient minimisation (Xu+2011)](https://doi.org/10.1145/2070781.2024208), real-time piecewise-smooth M-S (Strekalovskiy & Cremers 2014, unverified link).
- **TV / ROF** ([Rudin, Osher, Fatemi 1992](https://doi.org/10.1016/0167-2789(92)90242-F)): keeps steps, but staircases smooth gradients. Combine as TV on the step layer plus H² smoothness on the smooth layer (inference).
- **Edge-aware smoothing**:
  - bilateral (Tomasi & Manduchi 1998);
  - guided filter ([He+2013](https://doi.org/10.1109/TPAMI.2012.213));
  - WLS ([Farbman+2008](https://doi.org/10.1145/1360612.1360666));
  - domain transform ([Gastal & Oliveira 2011](https://doi.org/10.1145/2010324.1964964));
  - joint bilateral upsampling (Kopf+2007, ACM TOG 26(3));
  - trainable deep guided filter ([Wu+CVPR 2018](https://arxiv.org/abs/1803.05619)).
  - Use: upsample a low-res background **guided by the coverage map, not by the image** (stars and nebulae must not guide edges).
- **Retinex / illumination estimation**: [Land & McCann 1971](https://doi.org/10.1364/JOSA.61.000001), MSR ([Jobson+1997](https://doi.org/10.1109/83.597272)), variational Retinex (Kimmel+2003, IJCV 52).
  - Retinex is a multiplicative illumination × reflectance split. Use it for the vignetting/flat-residual part only, since LP is additive.
- **Single-image vignetting**: Zheng, Lin & Kang (CVPR 2006; TPAMI 2009) and radial-gradient-symmetry (Zheng+ CVPR 2008) (DOIs not verified).
  - Radial gradient statistics of a vignetting-free image are symmetric, so asymmetry reveals vignetting. Useful because Seestar stacks are flat-less (see §4.3).
- **Gradient-domain compositing**:
  - Poisson image editing ([Pérez, Gangnet, Blake 2003](https://doi.org/10.1145/882262.882269));
  - seamless stitching in the gradient domain (Levin, Zomet, Peleg & Weiss, ECCV 2004);
  - astro analogue: PI GradientMergeMosaic ([Viehöver 2017 slides](http://www.skypixels.at/downloads/PixInsight/Tagung_VII/VortragPixinsightOesterreich20170408_Georg_Viehoever.pdf), [PI forum](https://pixinsight.com/forum/index.php?threads/gradient-domain-operations-take-5.3172/)). "Seams are always there" without prior per-tile flattening ([Deep Space Place](https://deepspaceplace.com/tutorials/pixinsight-mosaic-workflow)).
- **Exposure/gain compensation**: [Brown & Lowe 2007 IJCV](https://doi.org/10.1007/s11263-006-0002-3) solve per-image gains by least squares on overlap means, then multi-band blending ([Burt & Adelson 1983](https://doi.org/10.1145/245.247)). Siril's `-overlap_norm` derives from Brown 2007 ([Siril stacking docs](https://siril.readthedocs.io/en/stable/preprocessing/stacking.html)).
- **Astronomical mosaics**:
  - **Montage**: `mDiff` → `mFitplane` (plane fit to each overlap difference) → `mBgModel` (iterative global least squares for per-image plane corrections; `-l` = levels only) → `mBackground`. Assumes "backgrounds can be described by simple linear functions" ([Jacob+2010](https://arxiv.org/abs/1005.4454), [man page](https://manpages.ubuntu.com/manpages/jammy/man1/mBgModel.1.html)).
  - **astropy reproject** `reproject_and_coadd(match_background=True)`: median pairwise differences, then SGD for additive offsets with zero-mean constraint. Returns a **footprint = number of contributing images per pixel** ([docs](https://docs.astropy.org/projects/reproject/en/stable/mosaicking.html)).
  - **SWarp**: per-image background subtraction plus weight maps on coadd ([Bertin+2002](https://ui.adsabs.harvard.edu/abs/2002ASPC..281..228B)).

---

## 2. Stacking-edge artifacts

### 2.1 Physics (why low-coverage regions differ)

Let sub *i* have weight w_i, registration transform T_i (sensor→reference sky frame), per-sub additive background G_i(u) in **sensor** coordinates u, vignetting/flat residual V(u), and normalisation offset/scale (o_i, s_i). Siril ignores exact-zero pixels ([drizzle docs](https://siril.readthedocs.io/en/latest/preprocessing/drizzle.html); zeros removed before rejection, [GitLab #219](https://gitlab.com/free-astro/siril/-/work_items/219)). So with C(x) = set of subs covering sky pixel x:

```
I(x) = Σ_{i∈C(x)} w_i · [ s_i·( V(T_i⁻¹x)·(S(x) + G_i(T_i⁻¹x)) ) − o_i + n_i ] / Σ_{i∈C(x)} w_i
```

- C(x) is piecewise constant. Its boundaries are the straight edges of rotated and shifted sub rectangles. Every term that differs between subs therefore turns into a **step** where C(x) changes (inference from the model).
  - Step size at a boundary of sub j ≈ (w_j/W)·(G_j − Ḡ_C).
  - Small where hundreds of subs overlap, large in corners covered by a few.
- **Time-varying gradients**: LP, moon and airglow change in level, direction and colour as the target moves in alt/az and over nights. A region covered only by one session carries that session's mean background.
- **Rotation of a sensor-fixed gradient**: with an alt-az mount, field rotation rate = ω⊕·cos φ·cos A / cos h ([RASC Calgary](https://calgary.rasc.ca/field_rotation.htm), [ExPo paper arXiv:1105.2961](https://arxiv.org/abs/1105.2961)). The LP gradient is roughly fixed in alt-az orientation while the sky rotates. Each sub's gradient appears at a different angle in the stack, so the mean over a subset is not the mean over all.
- **Global normalisation only**: Siril's default `addscale` matches per-sub location and scale over the whole frame ([commands](https://siril.readthedocs.io/en/stable/Commands.html)). That aligns means but not spatial gradients, so per-sub gradient differences survive into the coverage steps.
  - LN/NSG/APP-LNC remove this per sub. Siril has no local normalisation (1.4).
- **Sensor-edge bias** (inference, important):
  - Pixels in a low-coverage band come disproportionately from **sensor edges and corners** of the contributing subs: T_i⁻¹x lies near the sub border.
  - That is where vignetting/flat residuals, amp glow and optical-edge effects (and Lanczos ringing at the warp border) are strongest.
  - The band therefore has a systematic level/colour offset even with a static sky gradient.
  - Seestar subs get automatic darks via the internal dark filter ([ZWO S50 page](https://us.zwoastro.com/collections/seestar/products/seestar-s50), [California Skys](https://www.californiaskys.com/blogs/beginners-guide-to-the-seestar-s50-smart-telescope)). No evidence was found of flat-fielding (unverified), so vignetting residuals are likely present.
- **Noise**: σ(x) ≈ σ_sub/√N(x) for equal weights.
  - Rejection with small N is unreliable (fewer samples for clipping; the Siril docs suggest MAD rejection when many null pixels).
  - Edges therefore also hold residual hot pixels, satellite trails and cosmic rays.
  - The noise map gives a coverage estimate: N̂(x) ∝ (σ_ref/σ̂(x))² (inference).
- **Interpolation fringe**: warped sub borders have half-zero bilinear/Lanczos pixels. SAS ABE dilates no-data by 4 px for this reason ([abe.py](https://github.com/setiastro/setiastrosuitepro/blob/main/src/setiastro/saspro/abe.py)).
- **Seestar specifics**:
  - **Fields**:
    - S50: IMX462 1920×1080, 250 mm f/5, ≈1.29°×0.73°, ~2.4″/px.
    - S30: IMX662 1920×1080, 150 mm, 2.46° diagonal.
    - S30 Pro: IMX585 3840×2160, 160 mm, ≈4°×2.3°.
    - Sources: [ZWO](https://us.zwoastro.com/collections/seestar/products/seestar-s50), [Seestar S30 Pro](https://eu.seestar.com/products/seestar-s30-pro), [Skies & Scopes](https://skiesandscopes.com/zwo-seestar-s30-pro-review/).
  - **Filters**: UV/IR-cut or dual-band (OIII 30 nm / Hα 20 nm) chosen per target ([ZWO](https://us.zwoastro.com/collections/seestar/products/seestar-s50)). Gradient colour therefore depends on the filter mode.
  - **Rotation**: "Frames taken 40 minutes apart can be rotated relative to each other by tens of degrees". Corners are noisier because fewer frames cover them ([akastroid](https://akastroid.com/blog/seestar-fits-guide/)). Siril's tutorial: "a lot of field rotation from one frame to the next… advisable to crop" ([siril.org Seestar](https://siril.org/tutorials/seestar/)).
  - **In-app stack**: the app reportedly always uses the first frame as reference and discards anything outside it (secondary source, unverified).

### 2.2 What PixInsight users do
- **Crop**:
  - WBPP Autocrop since v2.5.4 ([Landmann PDF](https://sh-cosmiccanvas.s3.us-west-2.amazonaws.com/Resources/20231210_PreprocessingOfRawImageDataWithPixInsight.pdf), [PI forum](https://pixinsight.com/forum/index.php?threads/wbpp-auto-crop-option.19176/)) produces `_autocrop` masters ([Deep Space Place](https://deepspaceplace.com/tutorials/pixinsight-mosaic-workflow): "Uncropped versions carry partial-coverage edge pixels that would poison the overlap region").
  - Manual crop uses the **low rejection map** (boosted STF) to see low-coverage edges (Landmann).
  - The exact autocrop criterion was not found (unverified).
- **LocalNormalization / NSG** before integration to remove per-sub gradient differences ([AstroBin](https://app.astrobin.com/forum/topic/113629/uneven-background)).
- **ImageIntegration large-scale pixel rejection** targets trails, not edges ([RBA guide mirror](https://dokumen.pub/rbas-pixinsight-processes-reference-guide-pre-releasenbsped.html), [CN](https://www.cloudynights.com/forums/topic/926655-how-to-remove-satellite-streaks-with-pixinsight/)).
- **DrizzleIntegration**: different coverage geometry (dither-limited). Weight/coverage image output is unverified.
- **Mosaics**: MosaicByCoordinates + PhotometricMosaic, TrimMosaicTile; GradientMergeMosaic is legacy ([Deep Space Place](https://deepspaceplace.com/tutorials/pixinsight-mosaic-workflow)).
- **Manual repair example**: CloneStamp to the edges, plus range-mask-protected BackgroundNeutralization with a target background ([AstroWorldCreations Sh2-240](https://www.astroworldcreations.com/image-details/sh2-240)). The author flags that this "essentially just make[s] up information".

### 2.3 What Siril users do
- **Crop** (official Seestar tutorial). `utility/Autocrop.py` (G. Rotter) contour-fits the largest rectangle after `-framing=max` and has an optional "refine crop" for bad-SNR edges (local script).
- **Framing**: `seqapplyreg -framing={current|min|max|cog}`.
  - `min` = common area (crops each image to the intersection);
  - `max` = bounding box, used with `stack -maximize` ([commands](https://siril.readthedocs.io/en/stable/Commands.html)).
  - Siril 1.4 keeps per-image offsets instead of padding frames ([pixls thread](https://discuss.pixls.us/t/siril-1-4-question-on-framing-max-option/49976)).
- **Stack options** relevant to edges:
  - `-feather=<px>`: feathering mask on each image border, turning steps into ramps. Masks are cached in `./cache`; it is part of "Image stitching", since Siril 1.3 ([stacking docs](https://siril.readthedocs.io/en/stable/preprocessing/stacking.html)).
  - `-overlap_norm`: normalisation coefficients on overlaps (Brown 2007 gain compensation, needs `-maximize`). It warns for long smart-telescope sequences.
  - `-weight={noise|wfwhm|nbstars|nbstack}`, `-rgb_equal`, `-output_norm`, `-rejmap[s]`.
- **Defaults in shipped scripts**:
  - The official `Seestar_Preprocessing.ssf` runs `register -2pass`, `seqapplyreg -filter-round=2.5k` (reference framing) and `stack rej 3 3 -norm=addscale -output_norm -rgb_equal`. So the default Seestar stack has rotated low-coverage corners and only global normalisation (local file).
  - `Naztronomy-Smart_Telescope_PP.py` uses `-framing=max`, `-maximize` and optional `-feather` (default 20 px).
- **Per-sub BGE**: `seqsubsky` with degree 1 on each frame. The docs recommend degree 1 for subs. This attacks the cause of steps, but cannot remove vignetting curvature or sensor-edge bias.
- **Coverage map**: Siril 1.4 outputs only rejection maps (`-rejmap`). No per-pixel coverage/weight map output was found (searched docs and source headers; `stacking.h` has `maximize_framing`, `offset[2]`, `feather_dist`).
  - Registration homographies are accessible via sirilpy (`seq.regparam[layer][i].H.h00…h22`, `seq.imgparam[i].incl`, `get_seq_regdata`) in local scripts `utility/SuperStack.py`, `RegistrationInspector.py`, `Svenesis-BlinkComparator.py`. Coverage can therefore be **reconstructed exactly** (inference; frame sizes come from imgparam/sequence).

### 2.4 Other stackers
- **DeepSkyStacker**: Standard (reference size), Mosaic (bounding box), Intersection ("removing the black borders") and Custom Rectangle ([DSS manual](http://deepskystacker.free.fr/english/userguide.htm), [release notes](http://deepskystacker.free.fr/english/ReleaseNotes.htm)). No repair.
- **Astro Pixel Processor**:
  - MBB "will reduce stack artefacts at the borders of regular integrations and will remove seams in mosaics" (5% typical for single targets, ≈overlap % for mosaics).
  - LNC: per-frame polynomial local normalisation, degree 1–8, iterations ([APP FAQ](https://www.astropixelprocessor.com/community/faq/mbb-multi-band-blending-what-does-it-and-when-do-you-change-the-settings-for-it/), [APP mosaic tutorial](https://www.astropixelprocessor.com/mosaic-tutorial-milky-way-to-rho-ophiuchi-by-mabula/)).
  - **APP is the closest to "repair at integration time".**
- **ASTAP** was rated best at "stacking to the edge" in one comparison ([Deep Sky Workflows](https://deepskyworkflows.com/stacking-program-cage-match/)).

### 2.5 Does any tool repair (not crop) edges post-stack?
- **None found.**
- Closest equivalents:
  - (a) integration-time feathering/blending (Siril `-feather`, APP MBB);
  - (b) per-sub local normalisation (PI LN/NSG, APP LNC);
  - (c) mosaic seam-levelling (Montage `mBgModel`, reproject `match_background`, Siril `-overlap_norm`, PI PhotometricMosaic/GradientMergeMosaic);
  - (d) BGE tools that *exclude* no-data (SAS `ignore_nodata`, Siril sample selection / `-border=`).
- `Svenesis-GradientAnalyzer.py` (local) detects "tapered stacking borders" and mosaic panel boundaries for *diagnosis*.
- This is the gap EirinBGE should fill.

---

## 3. Distinguishing faint real signal from gradient

| Prior / cue | How to use | Source |
|---|---|---|
| **Scale separation** | Gradient = largest scales (≫ objects). MGC "structure separation", GC "scale", MMT layer removal. Fails for IFN/MW glow/large nebulae comparable to FOV. On a 1.3° Seestar field almost every nebula is FOV-scale. | [Peris tutorial](https://pixinsight.com/tutorials/multiscale-gradient-correction/), [Stirling](https://stirlingastrophoto.com/posts/multiscale-gradient-correction/) |
| **Low order / smoothness** | Additive LP over ≤4° is nearly planar plus slight curvature (van Rhijn, Garstang shapes vary on degree scales). Montage assumes planes. Prefer the simplest model (Watkins+2024). | [Jacob+2010](https://arxiv.org/abs/1005.4454), [Watkins+2024](https://arxiv.org/abs/2401.12297) |
| **Colour of LP** | Gradient colour lies on a low-dimensional locus set by lamp spectra × atmosphere × camera QE/filter. HPS (Na 589 nm, little blue) vs white LED (450 nm peak + phosphor). Sky B/G fell 0.65→0.57 after an HPS→LED switch in one study. Lamp colours: HPS B/G 0.05–0.25, G/R 0–0.36. Real nebulae have different colours (Hα red, OIII teal, reflection blue, cirrus "bluer r−i at fixed g−r"). | [JQSRT 2025](https://www.sciencedirect.com/science/article/pii/S0022407325001128), [Sánchez de Miguel](https://gfzpublic.gfz.de/rest/items/item_3916895_3/component/file_3916901/content), [Kolláth+2020](https://gfzpublic.gfz.de/rest/items/item_5005395_1/component/file_5005431/content), [Luginbuhl+2014](https://www.researchgate.net/publication/260948434_The_impact_of_light_source_spectral_power_distribution_on_sky_glow), [Román+2020](https://arxiv.org/abs/1907.00978) |
| **Frame tie (key for alt-az)** | LP/airglow/moon are fixed in **horizon (alt-az)** coordinates. Vignetting/amp glow are fixed in **sensor** coordinates. Sky signal is fixed in **RA/Dec**. Field rotation and the target's alt-az motion decorrelate them across subs, so a joint per-sub fit `sub_i = S∘T_i + G(alt,az; t_i)∘P_i + V(u)` is identifiable. Analogues: HSC "sky frame" from dithered exposures, Watkins method 3 (subtract preliminary coadd from exposures), self-calibration/ubercal. Degeneracy: if each sub may have *any* plane, a sky plane is absorbed. Constrain G to be a smooth function of (alt, az, t), not free per sub. | [Aihara+2019](https://arxiv.org/abs/1905.12221), [Watkins+2024](https://arxiv.org/abs/2401.12297), [Padmanabhan+2008](https://arxiv.org/abs/astro-ph/0703454) |
| **Reference surveys** | MARS (PI only); free HiPS via CDS hips2fits: DSS2 (photographic, plate-level background systematics, so large-scale use is risky, unverified), SDSS9 (36% sky), NSNS narrowband (~10″, north), SHASSA Hα (~6′ south), Finkbeiner Hα all-sky, Planck/IRIS/SFD dust for IFN/dark-cloud priors. Fit `a + b·Ref` at large scale. | [SAS survey_gradient.py](https://github.com/setiastro/setiastrosuitepro/blob/main/src/setiastro/saspro/survey_gradient.py), [Finkbeiner 2003](https://arxiv.org/abs/astro-ph/0301558), [IRIS](https://arxiv.org/abs/astro-ph/0412216), [SFD98](https://arxiv.org/abs/astro-ph/9710327), [Planck 2013 XI](https://arxiv.org/abs/1312.1300) |
| **IFN / cirrus** | Optical cirrus correlates with 100 µm (IRAS/IRIS/Planck) and gets redder with 100 µm intensity. U-Nets segment cirrus. | [Witt+2008](https://ui.adsabs.harvard.edu/abs/2008ApJ...679..497W), [Román+2020](https://arxiv.org/abs/1907.00978), [Smirnov+2023](https://arxiv.org/abs/2301.12410) |
| **Dark nebulae** | Background *deficits* with depleted star counts and reddened stars (Wolf diagrams, star-count extinction maps). A gradient model must not "fill in" dark regions. Use local star density vs Gaia-predicted density as a cue. Use an asymmetric loss (under-estimation of dark regions is the failure). Siril 1.5 uses asymmetric clipping. | Dobashi+2005 star-count extinction atlas, PASJ 57, S1 (link not verified), [Siril latest](https://siril.readthedocs.io/en/latest/processing/background.html) |
| **Dark-sky masks / natural sky models** | Natural sky brightness maps including Gaia/Hipparcos integrated starlight and diffuse Galactic light give expected MW glow structure. | [Masana+2021](https://arxiv.org/abs/2101.01500), [Duriscoe 2013](https://doi.org/10.1086/673888) |
| **Galaxy halos** | Over-subtraction truncates outskirts. Mask generously (NoiseChisel-style dilation), subtract bright-star wings first, keep model simple. | [Li+2022](https://arxiv.org/abs/2111.03557), [Akhlaghi 2019](https://arxiv.org/abs/1909.11230), [LSST bright stars](https://arxiv.org/abs/2408.04387) |
| **User exclusion masks** | All tools support them (DBE, SAS polygons, GXT lasso, Siril selections). Keep them as an input channel. | §1 |
| **Step edges are geometric** | Coverage boundaries are straight segments with known orientation set (sub aspect 16:9, rotation angles), unlike nebula edges. A detector for long straight steps in a smoothed starless image (Hough/LSD) separates them from astrophysical edges. | inference |

---

## 4. Recommendations for EirinBGE

### 4.1 Overall architecture (hybrid, explainable)
1. **Inputs from Siril** (sirilpy):
   - linear RGB stack (float32);
   - WCS (if plate-solved);
   - header (`STACKCNT`, `DATE-OBS`, `EXPTIME`, site lat/long if present);
   - optionally the registered sequence: homographies, image sizes, inclusion flags, per-frame weights and normalisation stats.
2. **Coverage map**, in order of preference:
   - (a) exact: rasterise each included sub's footprint T_i(rect), using `-maximize` offsets if relevant, apply the same zero rule, accumulate N(x) and a **coverage-set label map**: hash of the set C(x), or at least connected regions of constant N;
   - (b) estimated: zero/NaN mask, plus local noise map σ̂(x) on a star-masked high-pass image (N̂ ∝ σ̂⁻²), plus straight-edge detection on the smoothed starless image and on σ̂. Fit rotated-rectangle edges (Hough/LSD), then snap to a polygon partition.
3. **Star handling**: StarNet via Siril (`starnet`) if installed, else a built-in robust star mask. Use as conditioning, never as the only background source.
4. **Step layer (explicit, the differentiator)**:
   - Model B(x) = B_smooth(x) + Σ_r 1_r(x)·(a_r + b_r·x + c_r·y) over coverage regions r, with the largest-coverage region as reference (a=b=c=0).
   - Solve by robust (Huber/Tukey) least squares on masked background pixels, jointly with a low-order B_smooth. This is Mumford–Shah with a known edge set, i.e. Montage/`mBgModel`/Brown-Lowe gain compensation applied to coverage regions.
   - Per channel, or in a decorrelated colour basis.
   - Alternative: gradient-domain repair. Zero the smooth-component gradient across detected boundaries and re-integrate (Poisson, Pérez 2003), applied **only to the low-pass background layer** so stars and noise are untouched.
   - Regularise a_r toward expectations from N(x). Steps in high-N regions should be tiny; large steps are only plausible where N is small.
5. **Smooth layer (learned)**: §4.2.
6. **Noise equalisation (optional)**: denoise strength ∝ σ̂(x), i.e. ∝ 1/√N, so edge bands don't look grainy after levelling. Offer "crop to N ≥ k·N_max" as a fallback.
7. **Outputs**: corrected image, background model (separate image, as GraXpert `-bg` and Siril "View background" do), coverage map, step-layer map, per-pixel uncertainty. Log all fitted region offsets to the Siril console.

### 4.2 Learned smooth model (to beat GraXpert)
- **Resolution**:
  - Global branch at 384–512 px long side. S50 1920 px → /4; S30 Pro 3840 → /8.
  - Refinement branch at ½–full resolution only near coverage boundaries and borders. GraXpert's 240² + σ=3 blur cannot localise edges.
  - Use a deep-guided-filter / joint-bilateral upsampler **guided by coverage/edge maps**, not by image intensities.
- **Output parameterisation** (keeps it from eating signal):
  - (a) smooth field as coefficients on a coarse B-spline/thin-plate control grid (e.g. 8×5 to 16×9), or low-res map plus heavy fixed smoothing;
  - (b) step offsets per coverage region (planes);
  - (c) optional multiplicative radial vignetting term in sensor-centred coordinates (centre ≈ reference frame centre);
  - (d) per-pixel log-variance for uncertainty (BKGnet style).
- **Input channels**:
  - per-channel normalised image. Use median/MAD like GraXpert, but use asinh compression instead of hard clip at ±1 so bright structure stays visible to the protection head;
  - starless image and star mask;
  - log N(x)/N_max;
  - distance-to-boundary and no-data mask;
  - noise map;
  - user exclusion mask;
  - normalised x,y coordinates (CoordConv) so radial vignetting is easy;
  - optional reference-survey large-scale map if WCS is available.
- **Colour**:
  - predict in a decorrelated basis (luminance + 2 chroma) with stronger smoothness on chroma;
  - optional low-rank constraint: gradient ≈ Σ_k c_k(x)·colour_k with k≤2 (LP + moon/airglow);
  - support the dual-band filter mode (separate colour prior).
- **Losses**:
  - L1 on background in noise units;
  - gradient-domain L1 (penalises spurious edges);
  - **asymmetric** penalty on over-subtraction of injected positive signal and on filling in dark nebulae;
  - edge-step loss: robust strip-median difference across every coverage boundary of (I − B̂) → 0.
- **Size and deploy**:
  - small U-Net/ConvNeXt-UNet in ONNX run with onnxruntime. GraXpert-AI.py in local Siril scripts shows the pattern; use `s.ensure_installed`;
  - CPU-friendly at 512 px;
  - deterministic and rotation/crop-equivariant. Test by rotating and cropping inputs, since stability was GC's selling point over DBE.
- **Optional advanced mode (sequence available)**: alt-az/sensor/sky decomposition across subs (§3 "frame tie").
  - Fit G(alt,az,t) as a low-order field per session plus V(u), with sky S common.
  - This fixes the cause, and its stack is step-free by construction. It is effectively LN/NSG with a physical model.

### 4.3 Training-data synthesis (physics-grounded)
- **Clean sky content**:
  - (i) real deep processed images and survey cutouts (SDSS/Legacy/DSS2/NSNS/Hα maps), reprojected to Seestar scales (2.4–4″/px);
  - (ii) synthetic star fields with the Seestar PSF and duo-band halos;
  - (iii) injected faint extended sources: Sérsic halos down to ~1% of sky, fBm/power-law cirrus (IFN-like, P(k) ∝ k^−2.5…−3, unverified exponent), dark clouds (multiplicative extinction of background stars and diffuse light), FOV-filling nebulae.
  - GraXpert used RBF-generated pairs. Avoid that, or the RBF ceiling is learned.
- **Per-sub gradients in horizon coordinates** (compute alt/az track from RA/Dec, site, time):
  - **Airglow**: I(z)=I₀·[1−(R/(R+h))² sin²z]^−½ (van Rhijn, h≈90 km, R=6378 km) × extinction. Add slow decline over the night and weak gravity-wave ripples (amplitude unverified) ([Leinert+1998](https://ui.adsabs.harvard.edu/abs/1998A%26AS..127....1L), [Duriscoe 2013](https://doi.org/10.1086/673888), [Masana+2021](https://arxiv.org/abs/2101.01500)). Colour: OI 557.7 (G), Na 589, OI 630 (R); OH beyond the UV/IR cut.
  - **Light domes**:
    - Walker's law zenith contribution ∝ P·d^−2.5 ([Walker 1977](https://ui.adsabs.harvard.edu/abs/1977PASP...89..405W));
    - directional profile brightening toward each city's azimuth near the horizon, Garstang-type ([Garstang 1986](https://doi.org/10.1086/131768)) or EGM ([Cinzano & Falchi 2012](https://arxiv.org/abs/1209.2031));
    - cheap proxy: Σ_cities A_i·exp(−h/H_i)·(1+κ_i cos(az−az_i))^p (heuristic).
    - Sample city sets from the [World Atlas](https://arxiv.org/abs/1609.01041) brightness statistics.
    - Spectra: HPS, LED 2700–4000 K, mixed, integrated through IMX462/662/585 QE × UV/IR-cut or duo-band filter curves (QE curves unverified, take from ZWO/Sony datasheets).
  - **Moon**: [Krisciunas & Schaefer 1991](https://ui.adsabs.harvard.edu/abs/1991PASP..103.1033K).
    ```
    B_moon = f(ρ)·I*·10^(−0.4 k X(Z_m))·[1 − 10^(−0.4 k X(Z))]
    f(ρ) = 10^5.36·(1.06+cos²ρ) + 10^(6.15−ρ/40)
    I*   = 10^(−0.4(3.84+0.026|α|+4e−9 α⁴))
    X(Z) = (1−0.96 sin²Z)^−½
    ```
    Colour bluer than LP via Rayleigh (λ⁻⁴) plus aerosol (~λ^−1.3) mix (unverified exponent). Better model: [Jones+2013](https://arxiv.org/abs/1310.7030).
  - **Twilight**: [Patat+2006](https://arxiv.org/abs/astro-ph/0604128) (fits for Sun zenith distance 95–106°). Strong, blue, gradient toward the Sun's azimuth.
  - **Dark-sky baseline**: V≈21.6–22 mag/arcsec² ([Patat 2003](https://arxiv.org/abs/astro-ph/0301115)). Scale LP to Bortle 1–9.
  - **Sensor-fixed terms**:
    - vignetting (cos⁴ plus polynomial radial, random centre offset), since Seestar is flat-less (unverified);
    - amp glow (exponential from one edge or corner, mostly removed by darks, so small residual);
    - dew/haze (time-growing broad halo plus star-halo broadening);
    - residual dark/bias pattern, column banding.
  - Note: over 1.3° all horizon-fixed fields are close to planes (inference). Stack complexity comes from time variation × rotation, sensor-fixed terms and coverage. Sample these generously.
- **Simulated acquisition and stacking** (produces exact ground truth with steps):
  1. Sessions: 1–4 nights, each with start time, duration and sub length (10/20/30 s). Moon phase/position, clouds (sub drop-outs), meridian/zenith effects (fast rotation near zenith).
  2. Pointing per sub: re-acquisition offsets between nights, tracking drift and periodic re-centering (unverified Seestar behaviour), optional dither. Field rotation angle = parallactic-angle change from the reference sub.
  3. Render sub = V·(S∘T + G_i) + amp glow + Poisson + read noise. Optionally Bayer-mosaic, debayer and register with bilinear/Lanczos (interpolation-correlated noise and border fringe).
  4. Stack like Siril: zeros ignored, `addscale` IKSS-like normalisation, winsorized 3/3 rejection, optional `-feather`, `-maximize` vs reference framing, `-rgb_equal`, `-output_norm`.
  5. GT background = the same stack pipeline applied to the noise-free gradient-only renders, using the same weights, normalisation coefficients and coverage. Also save N(x) and region labels.
  6. Cheap variant: analytic coverage partition plus per-region mean of per-sub gradient fields (no per-sub full-res rendering) for bulk data; full simulation for a validation set.
- **Domain randomisation**: global offsets, colour-balance (pre/post `-rgb_equal`), pedestal, crops (including already-cropped stacks with no edges), mono/OSC, drizzle ×2 (different coverage texture).

### 4.4 Evaluation without ground truth
- **Residual flatness** on star-masked, signal-masked background:
  - tile robust medians (sigma-clipped) → P95−P5 and robust std in units of the noise σ. This is the metric of `Svenesis-GradientAnalyzer.py` (local);
  - Moran's I spatial autocorrelation of tile residuals (same script);
  - photutils `Background2D` for tiling.
- **Large-scale power**: azimuthal power spectrum P(k) and structure function SF(r)=⟨|R(x+r)−R(x)|²⟩ of residuals for scales > ~50 px. A perfect correction approaches the white-noise floor (∝1/N(x)-weighted).
- **Colour uniformity**: spread of background chromaticity (R/G, B/G) across tiles. Correlation between residual colour and the estimated LP colour vector should be ~0.
- **Step-edge contrast** (headline metric):
  - for each coverage boundary segment (known or detected), robust median difference in parallel strips (e.g. 10–40 px wide, star-masked) on each side;
  - divide by the expected standard error from σ̂ and strip size;
  - report mean |z| and the fraction of segments with |z|>3, before and after, vs GraXpert/Siril RBF/GC/Siril-auto.
- **Injection-recovery on real data**:
  - take a well-corrected or cropped real stack;
  - add synthetic gradients plus synthetic coverage steps (from a simulated registration set with noise added consistently with 1/√N);
  - measure background RMSE in σ units, and **flux-retention fraction** of injected faint sources (Sérsic halos, cirrus fBm, dark-cloud deficits) as a function of scale and surface brightness.
  - Same approach as Watkins+2024 and the diffusion-EM paper.
- **Split-half consistency** (inference): stack two disjoint halves of the subs (different nights or times, hence different gradients) and correct each. The difference of corrected halves should be pure noise at large scales. Any large-scale residual is gradient leakage or signal loss.
- **Reference comparison** (when WCS is available): fit a + b·Ref (DSS2/SDSS/NSNS via hips2fits) at large scales. Report residual RMS and the slope stability of b (a b drift across the field indicates leftover gradient).
- **Equivariance/stability**: rotate 90°, flip, crop 10%. Background models should agree in the overlap (DBE-instability test from Conejero's critique).
- **Benchmark set**: diverse Seestar stacks (S50/S30/S30 Pro; UV/IR-cut vs duo-band; Bortle 3–9; moon; multi-night; with and without `-maximize`/`-feather`), plus FOV-filling targets (M42, Veil, Rosette, Heart, NA nebula, M31, M33, IFN fields like M81/82), plus dark-cloud fields (B33/LDN).

### 4.5 Practical notes for the Siril 1.4 script
- Siril-side primitives available:
  - `subsky -existing` + `SirilInterface.set_bgsamples()`;
  - `seqsubsky` (per-sub degree-1 pre-pass suggestion to users);
  - `starnet`;
  - overlays/polygons for exclusion areas (`overlay_add_polygon`, used by AutoBGE.py).
- Keep a classical fallback (robust low-order poly/RBF on masked pixels + the step layer). Show the coverage/step maps so users can verify nothing astrophysical was levelled.
- Add a **dither** option as Siril does: quantisation banding after subtracting smooth fields in 16-bit.

---

## 5. References (primary where possible)
- **PixInsight**:
  - GC release: https://pixinsight.com/forum/index.php?threads/pixinsight-1-8-9-2-build-1601-released.22860/
  - MARS doc: https://pixinsight.com/doc/docs/MARS/MARS.html
  - MARS page: https://pixinsight.com/mars/
  - Peris multiscale gradient tutorial: https://pixinsight.com/tutorials/multiscale-gradient-correction/
  - MGC guide: https://stirlingastrophoto.com/posts/multiscale-gradient-correction/
  - GC guide: https://chaoticnebula.com/how-to-use-pixinsight-gradient-correction/
  - CN GC thread: https://www.cloudynights.com/forums/topic/912990-new-pixinsight-gradient-tool/
  - WBPP autocrop: https://pixinsight.com/forum/index.php?threads/wbpp-auto-crop-option.19176/
  - Mosaic workflow: https://deepspaceplace.com/tutorials/pixinsight-mosaic-workflow
  - GradientMergeMosaic slides: http://www.skypixels.at/downloads/PixInsight/Tagung_VII/VortragPixinsightOesterreich20170408_Georg_Viehoever.pdf
- **NSG / LN**:
  - NSG: https://astroprocessing.com/nsg.html
  - LN: https://chaoticnebula.com/pixinsight-local-normalization/
- **Siril**:
  - Background (stable): https://siril.readthedocs.io/en/stable/processing/background.html
  - Background (latest): https://siril.readthedocs.io/en/latest/processing/background.html
  - Commands: https://siril.readthedocs.io/en/stable/Commands.html
  - Stacking: https://siril.readthedocs.io/en/stable/preprocessing/stacking.html
  - Drizzle (zero pixels ignored): https://siril.readthedocs.io/en/latest/preprocessing/drizzle.html
  - Rejection zeros: https://gitlab.com/free-astro/siril/-/work_items/219
  - Seestar tutorial: https://siril.org/tutorials/seestar/
  - Local scripts in `~/.local/share/siril-scripts/`: Seestar_Preprocessing.ssf, AutoBGE.py, Autocrop.py, SuperStack.py, RegistrationInspector.py, Svenesis-GradientAnalyzer.py, Naztronomy-Smart_Telescope_PP.py.
- **GraXpert**:
  - Repo: https://github.com/Steffenhir/GraXpert
  - BGE source: https://github.com/Steffenhir/GraXpert/blob/main/graxpert/background_extraction.py
  - Training post: https://app2.astrobin.com/forum/topic/101514/steffen-hirtle-graxpert/graxpert-20-and-pixinsight-script
  - Issue #240: https://github.com/Steffenhir/GraXpert/issues/240
- **Seti Astro**:
  - Repo: https://github.com/setiastro/setiastrosuitepro
  - Sources: abe.py, abe_multiscale_gradient.py, survey_gradient.py, docs/abe.html
- **RC-Astro**: GradientXTerminator manual: https://www.rc-astro.com/resources/GradientXTerminator/manual.html
- **APP**:
  - MBB FAQ: https://www.astropixelprocessor.com/community/faq/mbb-multi-band-blending-what-does-it-and-when-do-you-change-the-settings-for-it/
  - Mosaic tutorial: https://www.astropixelprocessor.com/mosaic-tutorial-milky-way-to-rho-ophiuchi-by-mabula/
- **DSS**: http://deepskystacker.free.fr/english/userguide.htm
- **Seestar**:
  - ZWO S50: https://us.zwoastro.com/collections/seestar/products/seestar-s50
  - FITS guide: https://akastroid.com/blog/seestar-fits-guide/
  - S30 Pro: https://eu.seestar.com/products/seestar-s30-pro
- **Field rotation**: https://calgary.rasc.ca/field_rotation.htm and arXiv:1105.2961
- **Mosaicking**:
  - Montage: Jacob et al. 2010, arXiv:1005.4454
  - mBgModel man page: https://manpages.ubuntu.com/manpages/jammy/man1/mBgModel.1.html
  - reproject: https://docs.astropy.org/projects/reproject/en/stable/mosaicking.html
  - SWarp/TERAPIX: Bertin+2002 ASPC 281, 228
- **Survey sky estimation**:
  - SExtractor: Bertin & Arnouts 1996 A&AS 117, 393
  - photutils: https://photutils.readthedocs.io/en/stable/user_guide/background.html
  - NoiseChisel: arXiv:1505.01664, arXiv:1909.11230
  - MTObjects: Teeninga+2016 (Math. Morphology Theory & Appl.)
  - Haigh+2021 A&A 645 A107
- **LSB / survey sky subtraction**:
  - HSC PDR2: arXiv:1905.12221
  - Li+2022: arXiv:2111.03557
  - Dragonfly thesis: arXiv:2109.00686
  - Watkins+2024: arXiv:2401.12297
  - LSST bright stars: arXiv:2408.04387
  - Trujillo & Fliri 2016 ApJ 823, 123
  - Borlaff+2019: arXiv:1810.00002
  - Ubercal: Padmanabhan+2008, arXiv:astro-ph/0703454
- **ML**:
  - BKGnet: arXiv:1910.02075
  - Lumos: arXiv:2104.02778
  - Cassini DDPM: arXiv:2608.26524
  - Diffusion-EM backgrounds: arXiv:2612.12707
  - NPE with varying sky: arXiv:2503.00156
  - Cirrus U-Net: arXiv:2301.12410, arXiv:2602.09779
  - Night-cityscape LP removal: arXiv:2604.09145
  - Deep guided filter: arXiv:1803.05619
- **Cirrus / dust / Hα / natural sky**:
  - Román+2020: arXiv:1907.00978
  - Witt+2008 ApJ 679, 497
  - IRIS: arXiv:astro-ph/0412216
  - SFD98: arXiv:astro-ph/9710327
  - Planck 2013 XI: arXiv:1312.1300
  - Finkbeiner 2003: arXiv:astro-ph/0301558
  - Dobashi+2005 PASJ 57, S1
  - Masana+2021: arXiv:2101.01500
- **Sky brightness physics**:
  - Krisciunas & Schaefer 1991 PASP 103, 1033
  - Jones+2013: arXiv:1310.7030
  - Patat+2006: arXiv:astro-ph/0604128
  - Patat 2003: arXiv:astro-ph/0301115
  - Leinert+1998 A&AS 127, 1
  - Duriscoe 2013 PASP 125, 1370
  - Garstang 1986 PASP 98, 364
  - Cinzano & Falchi 2012: arXiv:1209.2031
  - Walker 1977 PASP 89, 405
  - Falchi+2016 World Atlas: arXiv:1609.01041
- **Light-pollution colour**:
  - JQSRT 2025 HPS→LED: https://www.sciencedirect.com/science/article/pii/S0022407325001128
  - Kolláth+2020 JQSRT 253, 107162
  - Luginbuhl+2014 JQSRT 139, 21
  - Sánchez de Miguel (colour remote sensing)
- **Computer vision**:
  - Mumford & Shah 1989 CPAM 42, 577
  - Rudin-Osher-Fatemi 1992 Physica D 60, 259
  - Xu+2011 L0 smoothing, ACM TOG 30(6)
  - Tomasi & Manduchi 1998 ICCV
  - He+2013 guided filter, TPAMI 35(6)
  - Farbman+2008 WLS, ACM TOG 27(3)
  - Gastal & Oliveira 2011 domain transform, ACM TOG 30(4)
  - Kopf+2007 joint bilateral upsampling, ACM TOG 26(3)
  - Land & McCann 1971 JOSA 61, 1
  - Jobson+1997 IEEE TIP 6(7)
  - Kimmel+2003 IJCV 52, 7
  - Zheng+2006/2009 single-image vignetting (CVPR/TPAMI)
  - Zheng+2008 radial gradient symmetry (CVPR)
  - Pérez+2003 Poisson editing, ACM TOG 22(3)
  - Levin+2004 gradient-domain stitching (ECCV)
  - Brown & Lowe 2007 IJCV 74, 59
  - Burt & Adelson 1983 ACM TOG 2(4)
