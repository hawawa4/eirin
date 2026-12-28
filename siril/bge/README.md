# EirinBGE

AI background and gradient extraction for [Siril](https://siril.org), built for **bad data**. It is one
of the [Eirin](https://eirin.hawawa.org) astrophotography tools and lives in the Eirin repository, but it
is a standalone Siril script: it doesn't need the Eirin app.

EirinBGE is made for the stacks where ordinary background extraction struggles:
- heavy, coloured light pollution and moonlight;
- smart-telescope stacks combined from several nights, with brightness steps along the edges.

It removes the gradient and colour casts, and levels the stacking steps. It keeps real faint signal (galaxy
halos, nebulosity) better than a plain smooth-background fit. It works on **linear** images, before or after SPCC.

**If your data is reasonably clean, [GraXpert](https://graxpert.com) is excellent, and you may not need this.**
If GraXpert leaves colour bands, or makes the gradient worse, EirinBGE is made for that case. If you have
GraXpert's AI model, the window also shows GraXpert's own result, and GraXpert followed by EirinBGE, so you can
compare and pick.
→ [Why EirinBGE exists: side-by-side benchmarks against GraXpert](docs/WHY.md)

![NGC 6755: original, GraXpert, EirinBGE](docs/img/ngc6755.jpg)

It is designed for frames with **data in all four corners**, so by default it crops the empty stacking borders
first.

## Install

1. Download `EirinBGE-<version>.zip` from the
   [EirinBGE releases](https://github.com/hawawa4/eirin/releases?q=EirinBGE&expanded=true). The Eirin repository
   also publishes releases of the Eirin app; you want one named *EirinBGE*. Unzip it anywhere, for example to
   `~/siril-scripts/`. You get an `EirinBGE` folder with the script and the model files.
2. In Siril, open *Preferences → Scripts*, add that `EirinBGE` folder to *Script storage directories*, and click
   *Apply*. Restart Siril if the menu does not update.
3. Run it from Siril's *Scripts* menu: *EirinBGE → EirinBGE.py*.

Requirements:
- Siril 1.4 or newer with Python scripting.
- PyTorch or ONNX Runtime. EirinBGE uses PyTorch if Siril's Python already has it. Otherwise it uses ONNX
  Runtime, and installs it into Siril's Python on the first run (about 20 MB). The CPU is enough: about 2 s per
  option for a 10-megapixel stack.
- **For the two GraXpert options only:** GraXpert's AI model, which EirinBGE does not include. Run Siril's own
  *GraXpert-AI* script once and let it download the background extraction model. EirinBGE finds it there, or in
  the GraXpert program's folder. The GraXpert program itself is not needed.

## Use

1. Load a linear stack and run EirinBGE. The window computes every option and shows them side by side, next to
   the original:
   - **General**: the flattest background. Best against colour blotches, banding and strong gradients.
   - **GraXpert**: GraXpert's AI extraction alone (smoothing 0.5, like Siril's *GraXpert-AI* script), for
     comparison. Strength and edge repair don't apply to it.
   - **GraXpert + EirinBGE**: GraXpert's background extraction first, then EirinBGE removes the colour blotches
     and gradients it leaves.

   Tick **Large nebula in the frame** for targets whose faint nebulosity fills much of the frame. The options
   then switch to their large-nebula versions (only these are computed):
   - **Large nebulae** instead of General: the background is kept stiff in the interior and flexible near the
     borders, so the nebulosity stays and gradients at the edges are still removed.
   - **GraXpert** stays as it is.
   - **GraXpert + EirinBGE, large nebulae**: EirinBGE removes GraXpert's colour blotches, but only the gradients
     that span the frame or sit at the edges, so the nebulosity stays.

   The GraXpert options are greyed out when GraXpert's AI model isn't installed (see *Install*).

   Click a preview to select it, double-click to zoom 1:1 (all previews follow the zoom). *Same stretch for all
   options* shows every option with the General (or Large nebulae) result's stretch, so a difference in faint
   nebulosity is not hidden by each preview's own auto-stretch. *Selected only* shows one option large, with its background model.
   On the CPU, a 10-megapixel stack takes about 5 s for the three options.
2. Set the controls. *Strength* and *Repair stacking edges* apply to every option except GraXpert alone:
   - **Strength** (0–100, default 67). One control for how hard the background is removed:
     - **0–33:** one gentle pass; lower keeps more faint, very large glow (Milky Way light, IFN, nebula halos).
     - **33–67:** a second pass fades in. It removes leftover colour casts and costs almost no real signal.
     - **67–100:** a third pass fades in, for strong light pollution. It starts to dim faint nebulae.

     Moving the slider within 33–100 is instant after the first preview.
   - **Repair stacking edges** (default on): levels the brightness steps of low-coverage border areas to
     their better-covered neighbours.
   - **Crop to the data area first** (default on): crops to the largest rectangle with data everywhere before
     removing the background. Untick it to keep the full frame.
     - **Also trim noisy edges** (default on): also cuts off edge strips covered by far fewer subframes (about a
       quarter or less), which stay grainy whatever the background removal does. It trims at most 10% per side;
       on our 12 test stacks it kept 83–99% of the data area.
   - **Save background model**: writes `<image>_eirinbge_background.fit` to the working directory.
3. Click **Apply** to apply the selected option. Siril's *Undo* reverts it.

Low-coverage borders may still look grainier than the centre after EirinBGE. That is noise from fewer
subframes, not a gradient; only cropping removes it (*Also trim noisy edges*).

Command line / scripts:

```
pyscript EirinBGE.py [-option=general|nebula|graxpert|graxpert_plus|graxpert_plus_nebula] [-strength=67] [-noedges] [-nocrop] [-notrim] [-keepbg] [-cpu]
```

`-option` picks one of the options above (default `general`). Cropping and trimming are on by default, as in the
window: `-notrim` only crops, `-nocrop` does neither.

## How it works (short)

1. **Global model.** The image is reduced robustly (block medians) to about 512 px on its long side,
   together with a local-noise map (a proxy for how many subframes cover each area). A U-Net with FiLM
   conditioning predicts the smooth background of the whole frame.
2. **Passes.** Higher strengths run the model again on its own result and add what it still finds, like
   re-applying GraXpert. The passes are combined into one background model, blended continuously with the
   slider.
3. **Edge levelling.** Areas with the same noise level (same subframe coverage) form plateaus. Plateaus that
   touch the border, or are large, are offset per channel to match their better-covered neighbours.
4. **Training data.**
   - **Simulated stacks with exact ground truth.** Stars with Milky-Way density, dark and bright nebulae,
     galaxies and IFN. Per-night framing, drift and rotation. Time-evolving light domes, polynomial and
     random-field gradients, amp glow, vignetting. Siril-like normalisation and coverage-weighted stacking
     with matching noise.
   - **Real stacks with an injected gradient G**, trained so that B(I+G) − B(I) = G. This teaches the model
     what real star fields and colour look like.
   - **Real stacks with an injected gradient G and a synthetic galaxy or nebula S**, trained so that
     B(I+G+S) − B(I) = G. This teaches the model to keep extended objects.

5. **GraXpert options.** EirinBGE runs GraXpert's model on the image itself, then works on the result.

## How well it works

Against GraXpert (AI model 1.0.1, smoothing 0.5) on real Seestar stacks that were not used for training. Lower is
better everywhere:

| | Known gradient left, average / worst 5% | Colour blotches (NGC 6755) | Sky unevenness, 12 stacks |
|---|---|---|---|
| GraXpert | 57.1 / 127.1 | 53.9 | 229 |
| EirinBGE, General | **15.1 / 30.2** | **4.64** | **50.9** |

GraXpert still keeps more of large, faint nebulae. That is why the large-nebula options exist, and why GraXpert's
own result is shown next to them. Images, all the numbers and how they were measured: [docs/WHY.md](docs/WHY.md).

## Limitations

- **Large, faint nebulae** are still partly removed, much less so by the large-nebula options.
- **Large nebulae option, deep stacks:** it can leave a slightly darker frame about 5% in from the border, and
  darker corners, where the stiff interior meets the flexible border. *GraXpert + EirinBGE, large nebulae* shows
  it much less.
- **Low-coverage borders** stay grainier than the centre (see above).
- It was trained and tested mainly on Seestar stacks. Other setups should work but haven't been benchmarked.

## Development

Start with [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md): environment, local data, how the model was trained, lessons
learned, known issues and release steps.

```
just bge-test                                              # from the repository root: build, then every test
./py tools/build_plugin.py runs/a9/ck_16000.pt             # build dist/EirinBGE/
./py tools/make_release.py runs/a9/ck_16000.pt 0.5.0       # ... and the release zip
```

| Path | What it holds |
|---|---|
| `plugin/` | Siril script template and the user README shipped in the zip |
| `eirinbge/` | processing pipeline and the GraXpert model runner, inlined into the script at build |
| `train/` | stack simulator, training data generators, network, training loop |
| `bench/` | benchmarks: injected gradients, flatness, object and nebula retention |
| `baselines/` | port of GraXpert's extraction used by the benchmarks (GPL-3.0) |
| `tests/` | unit tests, and the built script driven with a stand-in for Siril |
| `tools/` | plugin build, release zip, small helpers |
| `docs/` | development handbook, comparison with GraXpert, background research |

## License

MIT, see [LICENSE](LICENSE). The GraXpert options use GraXpert's AI model as the user installed it; EirinBGE ships
none of GraXpert's code or model. That model has its own licence, CC BY-NC-SA 4.0 (non-commercial), from the
GraXpert Development Team.

`baselines/graxpert_bge.py` is a port of GraXpert's code and stays under GPL-3.0
([LICENSES/GPL-3.0.txt](LICENSES/GPL-3.0.txt)). It is only used for benchmarks and tests, and is not part of the
Siril script.
