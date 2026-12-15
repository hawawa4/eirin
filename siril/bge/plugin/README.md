# EirinBGE

AI background and gradient extraction for [Siril](https://siril.org). It removes light-pollution
gradients, colour blotches and banding, and levels the brightness steps at the edges of stacks. It
works on **linear** images, before or after SPCC, mono or colour.

## Install

1. Put this `EirinBGE` folder anywhere you like, for example `~/siril-scripts/EirinBGE/`. Keep the
   files together: `EirinBGE.py` needs the model files next to it.
2. In Siril, open *Preferences → Scripts*, add this folder to *Script storage directories*, and
   click *Apply*. Restart Siril if the menu does not update.
3. Run it from Siril's *Scripts* menu: *EirinBGE → EirinBGE.py*.

Requirements: Siril 1.4 or newer with Python scripting. The script runs on PyTorch if Siril's Python
already has it. Otherwise it uses ONNX Runtime, and installs it into Siril's Python on the first run
if needed (about 20 MB download). The CPU is enough.

The two **GraXpert** options also need GraXpert's AI model, which is not included here. Run Siril's
own *GraXpert-AI* script once and let it download the background extraction model. Without it those
options are greyed out; the others work. The GraXpert program is not needed.

## Use

1. Load a linear stack and run EirinBGE. It computes every option and shows them side by side, next
   to the original:
   - **General**: the flattest background. Best against colour blotches, banding and strong gradients.
   - **GraXpert**: GraXpert's AI extraction alone (smoothing 0.5, like Siril's *GraXpert-AI* script).
   - **GraXpert + EirinBGE**: GraXpert first, then EirinBGE removes what it leaves.

   Tick **Large nebula in the frame** if faint nebulosity fills much of the frame. The options then
   switch to versions that keep more of it: **Large nebulae**, **GraXpert**, and
   **GraXpert + EirinBGE, large nebulae**.
2. Click a preview to select it. Double-click to zoom to 1:1 (all previews follow) and again to go
   back.
3. Click **Apply**. Siril's *Undo* reverts it.

Settings:

- **Strength** (default 67): low keeps the most faint signal, high removes stubborn colour casts and
  strong light pollution but starts to dim faint nebulae. 33 is one pass of the model, 67 two, 100
  three. It doesn't apply to GraXpert alone.
- **Repair stacking edges** (default on): levels border areas covered by fewer subframes. It doesn't
  apply to GraXpert alone.
- **Crop to the data area first** (default on): crops the empty stacking borders. **Also trim noisy
  edges** (default on) cuts off edge strips with far fewer subframes, at most 10 % per side.
- **Save background model**: writes `<image>_eirinbge_background.fit` to the working directory.

## Command line and Siril scripts

```
pyscript EirinBGE.py [-option=general|nebula|graxpert|graxpert_plus|graxpert_plus_nebula] [-strength=67]
                     [-noedges] [-nocrop] [-notrim] [-keepbg] [-cpu]
```

`-option` defaults to `general`. Cropping and trimming are on, as in the window: `-notrim` only
crops, `-nocrop` does neither. With no arguments at all, the window opens (unless Siril runs
without its interface).

## Limitations

- Large, faint nebulae are still partly removed. Compare with GraXpert's result, which keeps more of
  them.
- On deep stacks of large nebulae, the *Large nebulae* option can leave a slightly darker frame about
  5 % in from the border, and darker corners. *GraXpert + EirinBGE, large nebulae* shows it much less.
- Borders with fewer subframes stay grainier. That is noise, not a gradient; only cropping removes it.

## Updates

New versions are published as *EirinBGE* releases in the Eirin repository:
<https://github.com/hawawa4/eirin/releases?q=EirinBGE&expanded=true>. Replace this folder's files
with the new ones.

## Troubleshooting

- **"needs PyTorch or ONNX Runtime"**: the automatic install of ONNX Runtime failed (no internet, or
  a locked-down Python). Install `onnxruntime` into Siril's Python environment by hand.
- **The GraXpert options are greyed out**: the reason is shown under each one.

## License

MIT. Copyright (c) 2026 hawawa4. EirinBGE contains none of GraXpert's code and doesn't include its
AI model. That model has its own licence (CC BY-NC-SA 4.0, non-commercial), from the GraXpert
Development Team.
