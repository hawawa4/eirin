# EirinSharpStar

AI star sharpening for [Siril](https://siril.org). It makes stars smaller, rounder and tighter, and
leaves the background, the noise and the nebula as they were. It works on **linear and stretched**
images, mono or colour.

## Install

1. Put this `EirinSharpStar` folder anywhere you like, for example `~/siril-scripts/EirinSharpStar/`.
   Keep the files together: `EirinSharpStar.py` needs the model files next to it.
2. In Siril, open *Preferences → Scripts*, add this folder to *Script storage directories*, and
   click *Apply*. Restart Siril if the menu does not update.
3. Run it from Siril's *Scripts* menu: *EirinSharpStar → EirinSharpStar.py*.

Requirements: Siril 1.4 or newer with Python scripting. The script runs on PyTorch if Siril's Python
already has it (fastest, uses the GPU). Otherwise it uses ONNX Runtime, and installs it into Siril's
Python on the first run if needed (about 20 MB download, CPU).

## Use

1. Load an image and run EirinSharpStar.
2. Pick the preview area: drag the preview with the mouse, or draw a selection in Siril (this also
   works while the window is open). The preview shows exactly what *Apply* will do there.
3. Move the **Star sharpening** slider. Hold *Compare* to see the original.
4. Click **Apply**. Siril's *Undo* reverts it.

The default strength is **40 % for linear images** and **60 % for stretched ones**. Linear data
needs less: above about 60 %, faint dark halos can appear around the brightest stars. The
*Image is linear* box is ticked automatically. Untick it if your image is already stretched.

The **Nebula & detail** slider (default 0 %) also sharpens non-stellar detail a little.

For linear data, run it after colour calibration and background extraction, before stretching.

## Command line and Siril scripts

```
pyscript EirinSharpStar.py -strength=40 [-nebula=0] [-linear | -stretched] [-cpu]
```

Without `-strength` it uses 40 on linear images and 60 on stretched ones.

## Updates

New versions are published as *EirinSharpStar* releases in the Eirin repository:
<https://github.com/hawawa4/eirin/releases?q=EirinSharpStar&expanded=true>. Replace this folder's
files with the new ones.

## Troubleshooting

- **"needs PyTorch or ONNX Runtime"**: the automatic install of ONNX Runtime failed (no internet,
  or a locked-down Python). Install `onnxruntime` into Siril's Python environment by hand.
- **Slow**: it runs on the CPU. With PyTorch and a supported GPU in Siril's Python it takes a few
  seconds for a 10-megapixel image. Untick *Use GPU* to force the CPU.

## License

MIT. Copyright (c) 2026 hawawa4.
