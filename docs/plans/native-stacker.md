# Plan: a native GPU stacker for Eirin

Status: phases 0–2 built, 2026-12-12 (branch `native-stacker`). The decisions below changed while building; "What was built" says how, and wins where the older sections disagree.

## What was built (2026-12-12)

- **No fork, no upstream.** Darkroom was copied once into `stacker/` in this repo (crate and binary `eirin-stack`), GPL-3.0-or-later, maintained by us and credited to darkroom in `stacker/README.md`. It does not track darkroom. Eirin stays MIT: it only runs the binary (JSON in, JSON lines out) and never contains code from `stacker/`. Unused stages were deleted (denoise, deconv, stretch, starnet, star reduction, finish, plan, inspect, archive, the TOML CLI, presets, the e2e test). The ROCm feature (and every ONNX Runtime GPU provider) was later removed: background extraction is one 256×256 inference, 0.5 s on the CPU against 1.2 s with ROCm for the same result, and the GPU builds needed an installed ONNX Runtime plus a setting pointing at it. ONNX Runtime is now linked into the binary; nothing to install or configure. The older plan text below still mentions ROCm.
- **Weighting** (from GPU-Stacker's Siril-parity ideas, written fresh): `noise` (default; 1/(scale²·σ²) per channel, σ from FnNoise1 on the raw CFA, measured in pass 1 at no extra I/O), `wfwhm`, `nbstars`, `none`; weights are per channel and normalised to mean 1. Frame reports say which subs were left out and why.
- **Framing**: `min` (default look: the common area, no ragged edges), `mosaic` (per-frame plate solve, max canvas, `crop_to_data`, 64 px feather), `max` (per-night stacks), `auto` = mosaic when the 95th percentile of the pointings' distance from their centre is over ¼ of the field's short side. Eirin resolves auto itself from the library's positions (`stacking.DetectMosaic`, shown as a hint in the form) and leaves it to the stacker (same rule, from the headers) when too few lights have one. Feathering is configurable.
- **Job contract** as below, plus `copy_keys` (identity cards from the first sub), `mosaic_crop`, `feather`, `pixfrac`; `framing` is `min|max|mosaic|auto` (no `cog`). Outputs are never overwritten. LIVETIME is the sum of the kept subs' exposures. Outputs keep the subs' row order (darkroom's `ROWORDER` injection on SPCC output was dropped).
- **Eirin**: `internal/nativestack` (exe/spec/events/runner/doctor), `stacking.NativeSpec`/`StackLightsNative`/`FramesSummary`, `internal/app/nativestack.go` (prefs, Settings, framing), `stacking_native_desktop.go` (standard projects; lights-only + Siril merge when `stacks/` has stacks; per-night stacks with `max`), Settings → Native stacker, Stack form engine/framing toggles. Native BGE reuses the "Background extraction" toggle plus `bgeSmoothing`.
- **Validation**: M42, 981 subs: 69 s total, 901 kept; noise ≈ Siril's (within the 933 vs 901 frame count), FWHM 3.53 px vs Siril's 3.72. NGC 1909, 1450 subs over 9 nights, mixed 20/30 s: 160 s, streaming path (over the RAM budget), 1335 kept, 30 s subs weighted ~1.3× the 20 s ones. `just test-stacker-e2e` runs Eirin's Go side against the real binary.
- **Still open**: native merge (phase 3), distribution (phase 4), the GraXpert BGE model's licence (downloaded at run time, not bundled).

## Goal

Eirin stacks a project today by driving Siril step by step (`internal/stacking`). We want the first part of the pipeline to run in our own fast binary instead:

**stack → crop → background extraction → colour calibration (SPCC)**

The binary comes from a fork of [darkroom](https://github.com/tks98/darkroom). Eirin calls it the way it calls Siril and GraXpert today, as an external executable. Processing after the linear stack stays out of scope. Darkroom's own stretch, denoise and finishing stages gave poor results and are not used. The user keeps processing the linear result in Siril or another tool.

Siril stays as the default engine until the new one has been checked against it on real projects. Siril also keeps doing what the new engine doesn't support yet (see "Phases").

## Why darkroom, and why a separate binary

What darkroom does well, measured on this machine (RX 9070 XT, Linux):

- **Stacking speed.** Calibration, debayering (RCD), bicubic warping and Winsorized sigma stacking run as one WGSL compute shader through `wgpu`. That covers Vulkan, Metal and DX12 from one codebase. M42: 981 subs, 826 kept, stacked in 118.6 s, writing no intermediate FITS to disk. Siril's link → calibrate → register → seqapplyreg → stack chain writes every frame to disk several times.
- **Cropping to the data.**
  - `framing = "min"`: the output canvas is the area every kept frame covers. M42 came out 1905×3579 from 2160×3840 subs, with no black wedges from Seestar field rotation.
  - Mosaic mode: `mosaic::crop_to_data` finds the largest rectangle with data everywhere, upright or turned.
  - Siril has `-framing=min` too, but Eirin uses `max`/`current` today.
- **Native AI background extraction.** It runs the GraXpert BGE ONNX model in-process through ONNX Runtime (`ort`) on the stack, once. Eirin's GraXpert method instead runs the GraXpert CLI on every frame, on the CPU, twice.
- **Native SPCC.** Local plate solve against a Gaia DR3 XP HEALPix cache (55 MB), using Siril's SPCC sensor/filter database (11 MB). It needs no Siril and no network after the first download.

Why it stays a separate binary instead of being ported into Go:

1. **There is no viable Go GPU path.** The speed comes from `wgpu` plus a 720-line WGSL shader. Go has no mature WebGPU binding. We'd be writing cgo against `wgpu-native` and re-porting `gpu.rs`/`stack.rs` (~3000 lines) for no gain.
2. **Licence.** Darkroom is GPL-3.0-or-later and Eirin is MIT. Calling a GPL program as a separate executable is fine. Copying or translating its code into Eirin would make Eirin a derivative work that must be GPL. The fork lives in its own GPL repo.
3. **It matches how Eirin already works.** Siril and GraXpert are external executables behind a `Runner`-style interface, with a path pref and a check in Settings. The new binary slots into the same pattern.

Working name for the fork below: **`eirin-stack`** (to be decided, see "Open questions").

## Fork strategy

Fork `tks98/darkroom` into a separate repo (e.g. `hawawa4/eirin-stack`, GPL-3.0).

- **Add, don't delete.** Keep darkroom's modules as they are, so upstream fixes to `stack.rs`, `register.rs`, `gpu.rs`, `color.rs` and `onnx.rs` still merge cleanly. Add one new subcommand, `job` (below), which only uses the stack/bge/color stages. Unused stages (denoise, deconv, stretch, starnet, finish, plan) can stay compiled in at first. Strip them only if upstream goes quiet or the binary size matters.
- **Carry the ROCm patch.** This is the `rocm` Cargo feature written 2026-12-11. It enables `ort/rocm` + `ort/load-dynamic`, and `build_session` tries `ROCMExecutionProvider` with `error_on_failure()`. On the 9070 XT, GraXpert denoise went from 265 s (CPU) to 32 s (ROCm), with identical output (max diff 5.6e-9). BGE gets the same speed-up. The patch is at `~/.local/lib/darkroom-rocm/darkroom-rocm.patch`. Consider offering it upstream as a pull request too.
  - Runtime: the build needs `ORT_DYLIB_PATH` pointing to a ROCm build of `libonnxruntime` 1.22.x. AMD's `onnxruntime_rocm` wheel works. Its `libonnxruntime.so` has an executable-stack flag that newer glibc refuses to load, so copy it and run `patchelf --clear-execstack` on the copy.
- **Seestar presets.** Darkroom ships camera presets for the S30 and S30 Pro only. Add S50 and S50 Pro presets (Bayer pattern, pixel size, focal length, SPCC sensor). Without them, M42 from an S50 Pro with an LP filter was calibrated as `Sony IMX585` + `UV/IR Block`. Eirin should pass sensor and filter explicitly anyway (see the job spec), since it already resolves them (`stacking.SPCCSensor`, `stacking.SPCCFilterName`).

## The machine interface: `eirin-stack job`

Today darkroom is driven by a `darkroom.toml` plus a work folder, and it reports progress as free-text log lines. Eirin needs a contract it can build, check and test. Use JSON in, JSON lines out:

```
eirin-stack job --spec /path/to/job.json      # events on stdout, one JSON object per line
eirin-stack doctor --json                      # backends, models, caches: for Eirin's Settings page
```

### Job spec (written by Eirin)

```jsonc
{
  "version": 1,
  "subs": ["/project/lights/a.fit", "..."],      // explicit list: darkroom's own folder scan only matches *.fit
  "work_dir": "/project/.eirin/native",
  "calibration": { "dark": null, "flat": null, "bias": null },
  "stack": {
    "framing": "min",                            // min | cog | max
    "crop": "none",                              // none | rect | rotate (mosaic crop_to_data)
    "keep": { "fwhm": 97, "round": 97, "bkg": 97, "stars": 100 },
    "weighting": "wfwhm",                        // darkroom only has 1/wFWHM^2 today, see "Mapping"
    "drizzle": 1,
    "cpu": false
  },
  "bge":   { "enabled": true, "smoothing": 0.1, "cpu": false },
  "color": {
    "enabled": true,
    "sensor": "ZWO Seestar S50 Pro",             // resolved by Eirin, never defaulted by the binary
    "filter": "ZWO Seestar LP",
    "whiteref": "Average Spiral Galaxy",
    "focal_mm": null, "pixel_um": null           // null = from FOCALLEN / XPIXSZ in the headers
  },
  "outputs": {                                   // final paths; the binary writes to a temp name and renames
    "stack": "/project/M42_..._stack.fit",
    "bge":   "/project/M42_..._stack_bge.fit",
    "color": "/project/M42_..._stack_spcc.fit"
  },
  "keywords": [ { "key": "EIRINSTK", "value": "stack", "comment": "Stacked by Eirin" } ]
}
```

`keywords` replaces Eirin's Siril-based `SaveStack`, so a run needs no Siril at all. The binary must keep writing `STACKCNT`, `LIVETIME` and the WCS. It does that today: see `spcc.fit` of M42.

### Events (read by Eirin)

```jsonc
{"event":"backend","stack":"wgpu Vulkan (AMD Radeon RX 9070 XT)","onnx":"ROCm"}
{"event":"step","step":"analyze","label":"Measuring frames","done":120,"total":981}
{"event":"log","msg":"stack: 826 frames stacked of 981 ..."}
{"event":"frames","kept":826,"rejected":[{"file":"a.fit","reasons":["fwhm"]}]}
{"event":"output","kind":"stack","path":"...","width":1905,"height":3579,"stackcnt":826}
{"event":"warning","msg":"SPCC: only 4 photometric stars, colour not calibrated"}
{"event":"done","ok":true,"seconds":161.2}
{"event":"error","step":"color","msg":"..."}
```

- **Exit status:** 0 = done, non-zero = failed. Unlike Siril, the exit status is reliable here.
- **Cancellation:** Eirin kills the process (`exec.CommandContext`, as today). Outputs are only renamed into place at the end of each stage, so a cancelled run never leaves a half-written file in the project.
- **Rejected-frame list:** this feeds the project's frame list, to show which subs the stacker dropped and why, next to the frame check's own flags.

## Eirin side

New package **`internal/nativestack`** (pure Go, no Wails), shaped like `internal/graxpert` + `internal/stacking`:

- `Executable(pref)` / `Check(exe)`: same pattern as `internal/graxpert`. Pref: `native_stacker_path`, else PATH.
- `Doctor(exe)`: runs `doctor --json` for Settings. It shows the GPU adapter, the ONNX backend (CPU/ROCm/CUDA/DirectML/CoreML), and whether models and caches are present.
- `BuildSpec(opts stacking.Options, subs []string, ...) Spec`: pure, golden-file tested.
- `ParseEvent(line []byte) (Event, error)`: pure, tested against recorded output.
- `Runner` interface plus a real `ExecRunner`, so tests use a fake, like `stacking.Runner`. It also passes `ORT_DYLIB_PATH` through when set in Settings (the ROCm case).

**`internal/stacking`:**

- `Options.Engine`: `"siril"` (default) or `"native"`. `Normalize` falls back to siril for unknown values.
- New `Options` fields used only by the native engine: `Framing` (`min`/`cog`/`max`; replaces `RestrictFraming` for this engine), `Crop` (`none`/`rect`/`rotate`), `BGESmoothing`.
- `StackLights` stays Siril-only. A sibling `StackLightsNative(ctx, nr nativestack.Runner, h Hooks, subs, workDir, o)` returns the same thing: a stack path, plus BGE/SPCC paths when enabled. It maps events onto the existing `Hooks` (`Step`/`Line`/`Warn`), so `StackingStatus` and the frontend progress UI don't change.

**`internal/app`:**

- `stackProject` chooses the engine. For the native engine:
  - BGE and SPCC happen inside the job, so `ApplySPCC` is not called.
  - Output naming stays the same (`OutputStem`, `UniqueStem`, the `_spcc` suffix). BGE adds a `_bge` output.
  - `requireNativeStacker(opts)` mirrors `requireGraXpert`.
- `stackingExecutable()` only requires Siril when the engine is siril, or when a step still needs Siril (merging in phase 1).
- Settings: a "Native stacker" section with path, doctor output, and an optional ONNX Runtime library path.

**Frontend (stack form):**

- An engine toggle.
- With the native engine, show: framing/crop, frame filters, BGE (on the stack, with smoothing), SPCC.
- Hide what it doesn't support (see "Mapping"), rather than silently ignoring it.

Tests follow the repo conventions: whitebox, one `_test.go` per file, fake runner, `EIRIN_DB_PATH` in `TestMain`.

## Mapping Eirin's options to the native engine

| Eirin option | Native engine | Notes |
|---|---|---|
| Frame filters (round / wFWHM / bkg / stars, keep best N%) | `keep_round` / `keep_fwhm` / `keep_bkg` / `keep_stars` | Same "keep best N%" semantics (`register::filter_frames`). Direct mapping. |
| Weighting: noise / nbstars / wfwhm | wFWHM only (1/wFWHM²) | Either add noise and star-count weights to the fork (small change in `stack.rs`, ~line 1000) or limit the form to wFWHM/none for this engine. |
| Rejection | Winsorized sigma 3/3 | Same as Siril's `rej 3 3` in spirit. Not configurable in the form today either. |
| Normalisation `-norm=addscale` | Per-channel scale + offset vs the reference frame | Equivalent intent. |
| RestrictFraming (current / max) | `framing` min / cog / max | `cog` ≈ Siril `current`. `min` is the new default: crop to the common area. |
| Feather | Not supported | Hide for the native engine. Rarely needed with `min` framing. |
| BGE per frame (siril / graxpert) | BGE once, on the stack (GraXpert AI model 1.0.1, in-process) | Different in kind: per-frame BGE before registration vs one pass after stacking. Post-stack BGE is the standard workflow and much faster. Keep the per-frame methods on the Siril engine only. |
| SPCC + Telescope + SPCCFilter | `color` stage, sensor/filter passed in | Fixes the wrong-sensor/filter default seen on M42. |
| CleanUp | Mostly moot | Darkroom writes no intermediate frames. Clean `work_dir` as today. |
| Drizzle | `drizzle = 2` (CFA Bayer drizzle) | New capability. Expose later. |
| Calibration frames | dark / flat / bias, incl. a temperature-matched dark library | New capability (Eirin's Siril path supports none). Expose later. |

## Nightly projects and merging stacks

Per-night stacks use the native engine with `framing = "max"` and no crop, BGE or SPCC, the same as `Options.ForNight` today. That way each night keeps its full field for the merge. Cropping happens once, on the merged result.

Merging (weighted by `STACKCNT`, normalised on overlaps) has no darkroom equivalent.

- **Phase 1:** keep `MergeStacks` on Siril. It touches a handful of files, so it is cheap. A project with stacks in `stacks/` then needs both engines.
- **Phase 3:** add `eirin-stack merge`. It takes N stacks with WCS, registers them by WCS or star match, and weights each by `STACKCNT`. It writes `STACKCNT` = sum (merges chain, as today), then crops min/rect and runs optional BGE + SPCC. With that done, a standard project needs no Siril.

## Phases

0. **Fork and validate (before any Eirin code).**
   - Create the fork. Apply the ROCm patch. Add the S50/S50 Pro presets.
   - Run it on two projects and compare with Eirin's Siril stack of the same subs:
     - `M_42_S50_Pro_LP_2026-12` (981 subs, LP filter, field rotation)
     - `NGC_1909_S50_Pro_8dc7900b` (1450 subs)
   - Check: frames kept, output size, star FWHM/roundness, background noise, gradients after BGE, SPCC colour, wall time.
   - Also check a multi-night project. Darkroom registers by star triangles, not plate solving, so cross-night registration with different rotation needs confirming.
   - Also check memory use on large projects (1450 × 2160×3840 f16 frames is about 24 GB). Darkroom has a RAM budget and an overflow mode (`Overflow`), so confirm it behaves.
   - Decide the defaults from these results.
1. **Machine interface in the fork.**
   - `job --spec`, JSON events, `doctor --json`, explicit sub list, `keywords`, atomic outputs, explicit sensor/filter.
   - Unit tests on spec parsing and event output (cargo, synthetic data, as darkroom's existing tests).
2. **Eirin integration, standard projects (lights only).**
   - `internal/nativestack`, `Options.Engine` and native fields, `StackLightsNative`, app wiring, Settings section, form toggle.
   - Siril stays the default.
3. **Merging and nightly projects.**
   - `merge` subcommand in the fork. Eirin uses it for `stacks/` merges and per-night stacks, so projects stack without Siril.
4. **Distribution and default.**
   - Fork CI builds release binaries for Linux, Windows and macOS. `wgpu` covers the GPUs. ONNX: CoreML on macOS, DirectML on Windows, CPU on Linux, plus optional ROCm/CUDA builds.
   - Eirin offers to download and update the binary from the fork's GitHub releases, reusing `internal/updater`'s release logic.
   - Make native the default engine once phases 0–3 hold up on the library.

## Open questions

- **Name and home of the fork.** `eirin-stack` in its own GPL repo is the working assumption.
- **Weighting.** Add noise and star-count weighting to the fork, or offer only wFWHM on the native engine?
- **BGE.** Post-stack only for the native engine (proposed), or also per-frame?
- **Siril dependency.** Should Siril remain required at all once merging is native? Eirin also uses it for frame analysis (`analyzeFrame`, background analysis), so it probably stays installed either way. Only the stacking path drops it.
- **Upstream.** Offer the ROCm patch, S50 presets and machine interface to `tks98/darkroom`? If accepted, the fork shrinks to almost nothing.
