# Changelog

## 0.1.0 (2026-12-12)

First version.

- Stacks a Siril working folder (`lights/`, `darks/`, `flats/`, `biases/`) with eirin-stack,
  Eirin's GPU stacker. Siril makes the master frames, as its own preprocessing scripts do, and
  reuses them while no frame has changed. If a folder holds one file, that file is used as a master.
- Frame selection by FWHM, roundness and background. Noise weighting. Min, max, mosaic and auto
  framing.
- Optional background extraction (GraXpert's model) and SPCC colour calibration with Gaia DR3
  spectra. For a Seestar, the SPCC sensor and filter are filled in for you.
- A window with progress, the stacker's log and Cancel. A `pyscript` command line for scripts.
- Includes eirin-stack for Linux x86-64. An eirin-stack on the PATH is found too.
