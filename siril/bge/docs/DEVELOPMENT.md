# EirinBGE: development handbook

What is needed to work on the model or the script again without redoing the investigation: the
environment, where the data is, how the model was trained and scored, what was tried and failed, and
how to release. The comparison with GraXpert is in [WHY.md](WHY.md), the initial reading in
[research.md](research.md), and how GraXpert's extraction behaves in
[../baselines/NOTES.md](../baselines/NOTES.md).

The project started as a separate repository, **hawabge**, which the author keeps locally as the
archive. This folder was imported from its commit `735fcc3` (plus the plugin tests in `03fc303`),
without its history. The benchmark panels (`bench/out_*`), full result tables
(`docs/STATUS.md`, `docs/OVERNIGHT_*.md`), old checkpoints, training data and overnight queue scripts
(`tools/overnight*.sh`, `queue_*.sh`, `overnight_select.py`, `memguard.sh`) are only there.

## Contents

- [Environment](#environment)
- [Local data](#local-data-not-in-git)
- [Everyday commands](#everyday-commands)
- [How the script is put together](#how-the-script-is-put-together)
- [Model lineage](#model-lineage)
- [Training data](#training-data)
- [Lessons learned](#lessons-learned)
- [Known issues and next ideas](#known-issues-and-next-ideas)
- [Releasing](#releasing)

## Environment

All commands run from `siril/bge/` through `./py`, which uses the shared venv `siril/.venv` (see
[siril/README.md](../../README.md)). It sees Siril's own Python packages read-only, so development runs
the same versions as the script inside Siril. Everything except training runs on the CPU.

Training needs a GPU (it was done on an RX 9070 XT with ROCm, bf16, about 2 h 15 min for 20 000
steps). Give each GPU job its own MIOpen caches (`MIOPEN_USER_DB_PATH`, `MIOPEN_CUSTOM_CACHE_DIR`, a
fresh folder per run): jobs sharing a kernel cache corrupt it. hawabge's `gpu` wrapper does that.

## Local data (not in git)

| Path | What |
|---|---|
| `runs/a9/ck_16000.pt` | **the shipped model** (md5 `7ba34589769a5bdda24774aaadaca8af`, 44.5 MB); builds start from it |
| `data_cache/realneb/` | test stacks for `just bge-test`: M 42 (single night) and the deep Witch Head |
| `data_cache/test_out/` | screenshots and files written by the tests |
| `dist/` | built script and release zips |

Training and the benchmarks need more than that, and it all lives in hawabge's `data_cache/`
(about 100 GB): the author's real stacks (`stacks/`), training shards, `realneb/` with eight nebula fields, and
cached GraXpert results. To run them from here, link what a script needs into `siril/bge/data_cache/`
(for example `ln -s ../../../../hawabge/data_cache/stacks data_cache/stacks`). `bench/real_eval.py` lists the
benchmark stacks in `BENCH`; some are in hawabge's `example/` and `m42/`.

## Everyday commands

```
just bge-test                                                  # from the repository root: build + all tests
./py tools/build_plugin.py runs/a9/ck_16000.pt                 # build dist/EirinBGE/
./py tests/test_graxpert_model.py                              # GraXpert runner: model lookup, image handling
./py tests/test_level.py                                       # levelling of stacking steps
./py bench/inject.py ours --ckpt CK --device cpu               # known gradients on real stacks (gx = GraXpert)
./py bench/retain.py CK gx --seeds 3 [--big]                   # injected galaxies / nebulae kept
./py bench/flat.py CK                                          # flatness on the 12 real stacks
./py bench/nebmode.py ...                                      # large-nebula variants on real nebula fields
./py train/gen_data.py OUT N                                   # simulated training shards
./py train/gen_real.py OUT N --gentle --objects 0.85 ...       # real pairs
```

The plugin tests are described in [../tests/plugin/README.md](../tests/plugin/README.md).
`tests/test_prep.py` and `tests/dbg_*.py` are for training work (they need a GPU or training shards).

## How the script is put together

`tools/build_plugin.py` inlines `eirinbge/prep.py`, `eirinbge/pipeline.py`,
`eirinbge/graxpert_model.py` and `train/model.py` into `plugin/EirinBGE.tmpl.py`, and exports the
checkpoint as fp16 `.pt` plus `.onnx`. The result is one file, with one namespace: names in those
modules must not collide.

1. `find_crop`: the largest rectangle with data everywhere, then noisy edge strips trimmed off.
2. `pass_backgrounds`: one to three passes. Each bins the image to about 512 px (`features_np`: robust
   block medians plus a noise map), runs the U-Net, and upsamples the background. Passes are cached,
   so moving *Strength* only blends them again.
3. `level_steps`: levels plateaus of equal coverage at the borders, found from the noise level.
4. `smooth_interior` (large-nebula options only): a stiff background in the interior, flexible near
   the borders. The shipped setting is `NEB = (0.08, 0.06, 3, 0.15)`.

**GraXpert options.** `eirinbge/graxpert_model.py` runs GraXpert's ONNX model with numpy and ONNX
Runtime. It was written from a description of the model's inputs and outputs, without GraXpert's code,
so that the script stays MIT. Its results match the GPL port in `baselines/` to 1.5e-7 (0–1 data) on
eight real stacks. **Never import `baselines/graxpert_bge.py` from the script or from `eirinbge/`**: only
benchmarks, data generators and tests may. *GraXpert + EirinBGE, large nebulae* takes the colour from EirinBGE's full
correction of GraXpert's result, and the brightness from the interior-smoothed one.

## Model lineage

U-Net with FiLM conditioning, 11.1 M parameters. Every model was fine-tuned from the one before it
that won.

| Model | Start | What changed | Result |
|---|---|---|---|
| a1 | scratch | simulated stacks only | colour blotches on real stacks (NGC 6755: 13.9) |
| a2 | a1 | 30% real pairs | cleanest colour, but erased faint nebulosity |
| a4 | a1 | 10% real pairs | the compromise: neutral colour, M45's Merope nebula kept |
| a5 | a1 | 30% real pairs, only large-scale gradients injected (`--gentle`), 10k steps | better colour and gradients than a4 |
| a6 | a5 | **object protection**: a synthetic galaxy or nebula is injected with the gradient, and removing it costs; 8k steps | keeps about twice as much of galaxies and nebulae as a5 |
| a7 | a6 | large, faint objects added (`--big`) | better retention |
| a8 | a7, 16k | more large nebulae (`--big 0.7 --neb 0.6`) | better gradients and retention |
| **a9** | a8, 20k | a 64-px loss term, so frame-sized errors count (`--scales 1,4,16,64:0.25`); 20k steps, lr 1e-4, half real pairs | **shipped**, at 16k steps |
| a10, a11 | a9 | simulator without haze; smoother simulated backgrounds | lost: the Witch Head nebula was still weakened |
| n1, n3 | a9 | nebula-field data | lost, all within ±0.01 of a9 |
| g2, g4 | a9 | trained on GraXpert's output | lost, all within ±0.01 of a9 |

None of the data behind a9 went through GraXpert; only g2 and g4 used its output.

| | gradient left, rms / p95 | blotch (NGC 6755) | flatness, 12 stacks | galaxies kept, all / faint | nebulae | large galaxies | large nebulae |
|---|---|---|---|---|---|---|---|
| GraXpert (smoothing 0.5, 1 pass) | 57.1 / 127.1 | 53.9 | 229 | 0.40 / 0.19 | 0.42 / 0.29 | 0.11 / 0.03 | 0.45 / 0.38 |
| a6 | 15.7 / 33.7 | 4.64 | 49.8 | 0.65 / 0.36 | 0.48 / 0.38 | 0.26 / 0.09 | 0.31 / 0.22 |
| **a9, 16k** | 15.1 / 30.2 | 4.64 | 50.9 | 0.85 / 0.71 | 0.54 / 0.48 | 0.45 / 0.36 | 0.41 / 0.29 |

Gradients at one pass, the rest at two for EirinBGE. Lower is better up to flatness, higher after it.
A new model should beat a9 on retention without getting worse on the first three; compare 6 seeds
before believing a small gain.

## Training data

- **Simulated stacks** (`train/sim.py`, `gen_data.py`): stars, nebulae, galaxies and IFN under light domes,
  polynomial and random-field gradients, amp glow and vignetting, stacked per night with drift,
  rotation and coverage steps. Every sample is framed as a user's crop, with data in all corners.
- **Real pairs** (`gen_real.py`): a real stack I with and without a simulated gradient G, trained so
  that B(I+G) − B(I) = G. There is no ground truth for a real sky; this teaches what real star fields
  look like.
- **Object pairs** (`gen_real.py --objects`): the same with a synthetic object S, so that
  B(I+G+S) − B(I) = G.

Benchmark objects are held out of the real pairs by name.

## Lessons learned

- **Crop first.** Training samples, benchmarks and the script all work on frames with data in every
  corner.
- **The nebula score comes from inference, not from the weights.** Interior smoothing alone took a9
  from 0.496 to 0.655 on real nebula fields; four fine-tunes moved it by less than 0.01.
- **Differential benchmarks can't see what is missing in both images.** The pairs and `bench/retain.py`
  compare B(I+G+S) with B(I), so a model that erases a nebula already in I looks perfect. The Witch
  Head showed it; `bench/realneb.py` and `nebmode.py` measure real nebulae against GraXpert.
- **Measure structure, not flux under a mask.** GraXpert's leftover gradients counted as "nebula kept"
  in the first version. The band-pass structure number doesn't have that problem.
- **Flatness alone rewards over-subtraction**, and retention alone rewards leaving gradients in. Use
  both, plus the panels.
- **Colour blotches** were fixed by real pairs, a chroma loss, and mostly single-colour random-field
  gradients in the simulator.
- A learned model for the stacking edges never beat predicting zero; levelling plateaus by noise
  level does the job.
- **One GPU job at a time** on ROCm, with separate kernel caches.
- Siril reads undo labels as printf formats: never put `%` in one (`write_back` strips it).

## Known issues and next ideas

1. **Seams of the large-nebula option.** On deep stacks of large nebulae, *Large nebulae* can leave a darker frame
   about 5% in from the border and darker corners, where the stiff interior meets the flexible border.
   Next: sweep the `smooth_interior` parameters.
2. **Large faint nebulae are still weakened** (Witch Head: 0.38 of GraXpert's structure with *General*,
   0.59 with *Large nebulae*). Next: protect nebulae directly, instead of through the smoothing.
3. The images in [WHY.md](WHY.md) are from 0.4.0 (model a6). Regenerate them with `bench/showcase.py`.
4. Downloading GraXpert's model when it is missing. Its licence is CC BY-NC-SA 4.0, so it would need
   attribution and the licence shown to the user.

## Releasing

Versions are independent of the Eirin app. Tags are `bge-v<version>`; they don't match the app's
release workflow, and the app's tag bump ignores them.

1. Add a `## <version> (date)` section to `CHANGELOG.md`.
2. `just bge-test`.
3. `just bge-release <version>` → `dist/EirinBGE-<version>.zip` + `.sha256`.
4. Test `dist/EirinBGE/` in Siril.
5. Publish with the `gh release create` command in `tools/make_release.py`'s docstring.
   **Always `--latest=false`**: the Eirin app's updater reads `releases/latest`, and a script release
   marked latest would break app updates.

The model weights are never committed; they ship only inside the release zip. Nothing GPL goes into
the zip.
