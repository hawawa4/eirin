# eirin-stack

Eirin's own stacker. It stacks Seestar subs on the GPU, and can then remove the background and colour-calibrate the result:

measure → register → stack → crop → background extraction → SPCC

Eirin runs it as a separate program, like Siril: it writes a JSON job and reads JSON events back (see "The job contract" below).

## Origin and licence

eirin-stack started in December 2026 as a copy of [darkroom](https://github.com/tks98/darkroom) by tks98. It is maintained here and doesn't follow darkroom any more. From darkroom it keeps calibration, RCD debayering, star registration, the `wgpu` stacking shader, mosaics, background extraction (GraXpert's model), the Gaia plate solve and SPCC. Denoise, deconvolution, stretching, star removal, the config files and the CLI were removed.

Added here:

- the `job`, `measure` and `doctor --json` commands Eirin uses (`src/job.rs`, `src/measure.rs`, `src/doctor.rs`), and FITS header writing (`src/fitscards.rs`);
- frame weighting as in Siril: by noise (1/σ², with σ measured like CFITSIO's FnNoise1 on the raw CFA, `src/noise.rs`, once the frame is scaled so its stars are as bright as the reference's: a frame dimmed by cloud weighs less), weighted FWHM or star count, per colour channel;
- RGB equalization as in Siril's `-rgb_equal`: every colour is normalized to the reference frame's green background, so the sky is neutral;
- a report of which subs were left out and why, adjustable feathering, and `min`/`max`/`mosaic`/`auto` framing (`min`: the largest rectangle that 90% of the frames cover, so a few stray frames don't shrink it).

Like darkroom, eirin-stack is under the GNU GPL, version 3 or later (see [LICENSE](LICENSE)). The rest of Eirin is MIT; the two only talk through files and a process boundary.

On first use it downloads GraXpert's background-extraction model, Siril's SPCC database (GPL-3.0; Siril's own copy is used when Siril has one) and Gaia DR3 XP spectra as needed.

## Building

```sh
just build-stacker          # → stacker/target/release/eirin-stack
just test-stacker           # unit tests (the GPU tests skip without a GPU)
```

Needs Rust 1.86 (pinned in `rust-toolchain.toml`). The result is one file; nothing else needs installing. Stacking runs on the GPU through `wgpu` (Vulkan, Metal or DX12), or on the CPU if there's no GPU.

Background extraction always runs on the CPU, with ONNX Runtime linked into the binary. The model runs once, on a 256×256 image, in about 0.1 s, so a GPU doesn't help: with ROCm it took 1.2 s against 0.5 s on the CPU, for the same result. darkroom's GPU options for it (CoreML, DirectML, CUDA, and the ROCm build added here) were removed, since they also needed a separate ONNX Runtime install.

Eirin uses the path set in Settings, else the `eirin-stack` next to its own executable, else the one on `PATH`. `just dev` and `just build` put it in `bin/` next to `eirin`.

## Commands

```
eirin-stack job --spec job.json   # run a job; JSON events on stdout, one per line
eirin-stack measure --spec m.json # measure subs without stacking (see src/measure.rs)
eirin-stack doctor [--json]       # what it found: GPU, models, caches
eirin-stack fetch                 # download the background model and the SPCC database now
```

Exit codes for `job`: 0 done, 1 failed, 2 bad spec.

## The job contract

Eirin's side is `internal/nativestack` and `internal/stacking/native.go`; the EirinStack Siril script (`siril/stack/eirinstack/stacker.py`) writes the same spec. Change all sides together. The spec has a version (`1`), and unknown fields are refused.

```jsonc
{
  "version": 1,
  "subs": ["/project/lights/a.fit", "..."],
  "work_dir": "/project/.eirin/native",
  "calibration": { "dark": null, "flat": null, "bias": null },  // optional
  "stack": {
    "framing": "auto",              // min | max | mosaic | auto (mosaic if the pointings spread over more than ¼ of the field)
    "mosaic_crop": "rotate",        // rotate | rect | none
    "keep": { "fwhm": 99, "round": 98, "bkg": 99, "stars": 99 },  // keep the best N% by each
    "weighting": "noise",           // noise | wfwhm | nbstars | none
    "feather": null,                // px; null = none (64 for mosaics)
    "drizzle": 1, "pixfrac": 0.8, "cpu": false
  },
  "bge":   { "enabled": true, "smoothing": 0.1 },
  "color": { "enabled": true, "sensor": "ZWO Seestar S50 Pro", "filter": "ZWO Seestar LP",
             "whiteref": "Average Spiral Galaxy", "focal_mm": null, "pixel_um": null },
  "outputs": { "stack": "/out/s.fit", "bge": "/out/b.fit", "color": "/out/c.fit" },  // never overwritten
  "copy_keys": ["TELESCOP", "CREATOR", "INSTRUME"],    // copied from the first sub
  "keywords": [{ "key": "EIRINSTK", "value": "stack", "comment": "Stacked by Eirin" }]
}
```

Events: `start`, `framing {mode, detail}`, `step {step, label, done?, total?}`, `log {msg}`, `warning {step, msg}`, `frames {total, registered, kept, backend, frames[]}`, `output {kind, path, width, height, stackcnt}`, `error {step, msg}`, `done {ok, seconds}`. Every output has `STACKCNT`, `LIVETIME` (total exposure of the subs kept) and the keywords; the colour-calibrated one also has a WCS. If background extraction or SPCC fails, that's a warning and the job still succeeds.

## Environment

| Variable | |
|---|---|
| `EIRIN_STACK_CACHE` | models, SPCC database and Gaia cache (default `~/.cache/eirin-stack`) |
| `EIRIN_STACK_BGE_MODEL`, `EIRIN_STACK_SPCC_DB` | use these files instead |
| `EIRIN_STACK_RAM_GB` | memory budget for caching subs (default half the RAM, 4–64 GB) |
