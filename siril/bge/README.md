# EirinBGE

AI background and gradient extraction for [Siril](https://siril.org), built for **bad data**. It's part of the
Eirin family of Siril scripts.

EirinBGE is made for the stacks where ordinary background extraction struggles:
- heavy, coloured light pollution and moonlight;
- smart-telescope stacks combined from several nights, with brightness steps along the edges.

It removes the gradient and colour casts, and levels the stacking steps. It keeps real faint signal (galaxy
halos, nebulosity) better than a plain smooth-background fit. It works on **linear** images, before or after SPCC.

**If your data is reasonably clean, [GraXpert](https://graxpert.com) is excellent, and you may not need this.**
If GraXpert leaves colour bands, or makes the gradient worse, EirinBGE is made for that case.
→ [Why EirinBGE exists: side-by-side benchmarks against GraXpert](docs/WHY.md)

![NGC 6755: original, GraXpert, EirinBGE](docs/img/ngc6755.jpg)

It is designed for frames with **data in all four corners**: crop the empty stacking borders first (the plugin
can do that for you).

## Install

1. Copy the contents of `dist/` anywhere, e.g. `~/siril-scripts/EirinBGE/`: `EirinBGE.py` plus the model
   (`EirinBGE_global.pt` for PyTorch, `EirinBGE_global.onnx` for ONNX Runtime). `EirinBGE_graxpert.py` is
   optional: it enables the *GraXpert + EirinBGE* option (see below).
2. In Siril, add that folder under *Preferences → Scripts → Script storage directories*.
3. The script appears under *Scripts → EirinBGE.py*.

Requirements:
- Siril ≥ 1.4 with Python scripting.
- PyTorch **or** ONNX Runtime in Siril's Python environment. The CPU is enough (about 2–3 s for a
  4k × 2.5k stack); a GPU is optional.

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

     Both GraXpert options need `EirinBGE_graxpert.py` next to the script and GraXpert's AI model, which Siril's
     *GraXpert-AI* script downloads. They run that model; they don't need the GraXpert program. They are greyed
     out when either is missing.

   Click a preview to select it, double-click to zoom 1:1 (all previews follow the zoom). *Same stretch for all
   options* shows every option with the General (or Large nebulae) result's stretch, so a difference in faint nebulosity is not
   hidden by each preview's own auto-stretch. *Selected only* shows one option large, with its background model.
   On the CPU, a 10-megapixel stack takes about 6 s for the three options.
2. Set the controls (they apply to every option):
   - **Strength** (0–100, default 67). One control for how hard the background is removed:
     - **0–33:** one gentle pass; lower keeps more faint, very large glow (Milky Way light, IFN, nebula halos).
     - **33–67:** a second pass fades in. It removes leftover colour casts and costs almost no real signal.
     - **67–100:** a third pass fades in, for strong light pollution. It starts to dim faint nebulae.

     Moving the slider within 33–100 is instant after the first preview.
   - **Repair stacking edges** (default on): levels the brightness steps of low-coverage border areas to
     their better-covered neighbours.
   - **Crop to the data area first** (default on): crops to the largest rectangle with data everywhere before removing the
     background. Untick it to keep the full frame.
     - **Also trim noisy edges** (default on): also cuts off edge strips covered by far fewer subframes (about a quarter or
       less), which stay grainy whatever the background removal does. It trims at most 10% per side; on our
       12 test stacks it kept 83–99% of the data area.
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

See `docs/` for status, plans and benchmarks, `bench/` for the evaluation tools and `train/` for the
simulator and training.

## License

MIT (`LICENSE`), except `EirinBGE_graxpert.py`, which is GPL-3.0 because it follows GraXpert's and Siril's
GraXpert-AI extraction code. It is a separate, optional file; EirinBGE works without it.
