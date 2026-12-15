# Changelog

## 0.5.0 (2026-12-15)

First public release, part of the Eirin astrophotography tools. MIT license.

- **Side-by-side options.** The window computes every option and shows them next to the original:
  *General*, *GraXpert*, and *GraXpert + EirinBGE*. Click one to select it, double-click to zoom all of
  them to 1:1, then *Apply*.
- **Large nebula in the frame.** One tick switches to versions that keep more of large, faint nebulae:
  *Large nebulae*, and *GraXpert + EirinBGE, large nebulae*.
- **GraXpert options** run GraXpert's AI model if it is already installed (Siril's *GraXpert-AI* script
  downloads it). EirinBGE includes neither the model nor any GraXpert code.
- **New model (a9)**, which keeps more of galaxies and nebulae: in the benchmark, 85% of a galaxy and
  54% of a nebula, against 65% and 48% for the previous model, with gradients removed as well as before.
- Crops to the data area and trims noisy, low-coverage edges by default.
- Installs ONNX Runtime into Siril's Python on the first run when neither PyTorch nor ONNX Runtime is
  available, so the script works right after unzipping.
