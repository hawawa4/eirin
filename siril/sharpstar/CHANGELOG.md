# Changelog

## 0.5.0 (2026-12-12)

First public release.

- Renamed to **EirinSharpStar**, part of the Eirin astrophotography tools. MIT license.
- Installs ONNX Runtime into Siril's Python on the first run when neither PyTorch nor ONNX
  Runtime is available, so the script works right after unzipping.
- Release zip with a ready-to-add `EirinSharpStar/` folder, published as an *EirinSharpStar*
  release in the [Eirin repository](https://github.com/hawawa4/eirin), where the source now lives
  (`siril/sharpstar/`).

## 0.4.1 (2026-12-11)

- Fixed a Siril crash on *Apply* when the nebula slider was above 0: Siril reads the undo label as
  a printf format string, and "60% nebula" contains `% n`.
- Default strength 40 % for linear images and 60 % for stretched ones (GUI and command line).
- The preview can be dragged to move around the image, and follows the selection drawn in Siril
  while the window is open. It keeps its area after *Apply*.
- The window fits the screen, so the progress bar is always visible.

## 0.4.0 (2026-12-11)

- New model: longer training, then fine-tuned with large bright objects (planetary nebulae,
  galaxy cores) and a dark-ring penalty. On linear data at 100 %, dark rings are about 3× weaker,
  and the network no longer smears large bright nebulae such as M27.
- Flux lock for linear data: star light is only moved, never created (star flux 1.00, half the
  colour shift).
- The preview is computed from exactly the tiles the full image uses, so it matches *Apply* pixel
  for pixel.

## 0.3.0 (2026-12-10)

- First usable version: linear and stretched images, star and nebula sliders, GPU or CPU, PyTorch
  or ONNX Runtime, background lock, structure guard, anti-ringing floor, command-line mode.
