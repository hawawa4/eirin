# sirilpy reference notes for EirinSharpStar (Siril 1.4.4, sirilpy 1.0.25)

Every claim here was checked against real source. Abbreviations used below:

- `conn.py` = `~/.local/share/siril/venv/lib/python3.14/site-packages/sirilpy/connection.py`
- `models.py`, `utility.py`, `gpuhelper.py`, `tksiril.py` = the same package directory
- `scripts/` = `~/.local/share/siril-scripts/` (a git clone of gitlab.com/free-astro/siril-scripts)
- Siril C sources are from the `1.4.4` tag on gitlab.com/free-astro/siril (`src/io/siril_pythonmodule.c`,
  `src/io/siril_pythoncommands.c`, `src/gui/script_menu.c`, `src/core/undo.c`). `command.c`, `histogram.c` and
  `asinh.c` are from the `1.4.0` tag.
- Venv: Python 3.14.8, PyQt6 6.11, torch 2.13.0+rocm7.1 (HIP 7.1, `torch.cuda.is_available()` is True on the
  RX 9070 XT), onnxruntime-rocm 1.22.2 (providers `ROCMExecutionProvider` and `CPUExecutionProvider`). This was
  checked read-only with `python -B`.

---------------------------------------------------------------------------------------------------

## 1. Minimal skeleton

How Siril launches a script: it runs `<venv>/bin/python -u /abs/path/EirinSharpStar.py [args]`.

- The environment gets `MY_SOCKET`, plus `SIRIL_PYTHON_CLI=1` when started from `pyscript`/CLI, plus
  `PYTHONUNBUFFERED`.
- The working directory is inherited from Siril (`siril_pythonmodule.c:3096-3145`, `working_dir = NULL`).
- Siril clears any ROI before spawning (`on_clear_roi()`, `:3134`). It does not clear the rectangular selection.
- **stdout goes to the Siril log, and stderr goes to the log in red** (`monitor_stream_stderr`, `:1403`).

```python
# SPDX-License-Identifier: GPL-3.0-or-later
import sys
from pathlib import Path
import sirilpy as s
from sirilpy import LogColor

if not s.check_module_version(">=1.0.17"):        # 1.0.17: TorchHelper.get_torch_device
    print("EirinSharpStar needs a newer sirilpy", file=sys.stderr); sys.exit(1)
s.ensure_installed("numpy", "PyQt6")              # pip *distribution* names (see section 5)
import numpy as np
# import torch / onnxruntime HERE, before PyQt6 (section 5)
from PyQt6.QtWidgets import QApplication

SCRIPT_DIR = Path(__file__).resolve().parent       # cwd is Siril's working dir, NOT this folder

def to_working(arr):
    """Siril array -> (C,H,W) float32 in [0,1] (nominal), plus a flag."""
    was_u16 = arr.dtype == np.uint16               # only uint16 or float32 ever arrive
    x = arr.astype(np.float32)
    if was_u16:
        x /= 65535.0
    if x.ndim == 2:                                # MONO ARRIVES AS (H,W), not (1,H,W)
        x = x[np.newaxis]
    return x, was_u16

def from_working(x, was_u16, force16):
    if was_u16 or force16:
        return np.rint(np.clip(x, 0, 1) * 65535.0).astype(np.uint16)
    return np.ascontiguousarray(x, dtype=np.float32)   # (1,H,W) is accepted for mono

siril = s.SirilInterface()
try:
    siril.connect()                                # raises SirilConnectionError
except s.SirilConnectionError:
    print("Not started from Siril", file=sys.stderr); sys.exit(1)
try:
    siril.cmd("requires", "1.4.0")                 # Siril version gate (raises CommandError)
except s.CommandError:
    sys.exit(1)
if not siril.is_image_loaded():                    # single image (sequence: is_sequence_loaded())
    siril.error_messagebox("EirinSharpStar: load an image first"); sys.exit(1)

C, H, W = siril.get_image_shape()                  # always (channels, height, width)
kw = siril.get_image_keywords()                    # FKeywords: bayer_pattern, filter, ...
force16 = bool(siril.get_siril_config("core", "force_16bit"))

with siril.image_lock():                           # claim Siril's processing thread
    raw = siril.get_image_pixeldata()              # full image, np.copy of shared memory
img, was_u16 = to_working(raw)

# optional: the rectangular selection (None if there is none)
sel = siril.get_siril_selection()                  # (x, y, w, h), y measured from the TOP
if sel:
    x, y, w, h = sel
    r0, r1 = H - y - h, H - y                      # numpy rows are bottom-up (section 7)
    roi = img[:, r0:r1, x:x + w]                   # == get_image_pixeldata(shape=[x, y, w, h])

siril.update_progress("EirinSharpStar: sharpening", 0.0)   # 0..1, -1 = pulsate, -2 = text only
out = img                                           # ... process, update_progress(..., frac) ...

try:
    with siril.image_lock():
        if not siril.is_cli():                     # undo is refused in headless mode
            siril.undo_save_state("EirinSharpStar amt=0.60 r=1.5")  # undo-list label, <=70 bytes
        siril.set_image_pixeldata(from_working(out, was_u16, force16))
    siril.log("EirinSharpStar done", LogColor.GREEN)   # <=1022 bytes; RED, SALMON, GREEN, BLUE, DEFAULT
except s.ProcessingThreadBusyError:
    siril.error_messagebox("Siril is busy, try again")
except s.ImageDialogOpenError:
    siril.error_messagebox("Close the open Siril processing dialog first")
finally:
    siril.reset_progress()
```

API references:

| Call | Location | Notes |
|---|---|---|
| `connect` | `conn.py:87` | Only one connected `SirilInterface` per process (`:102`). Auto-disconnects through `atexit`. |
| `image_lock` | `conn.py:751` | Context manager. Raises `ProcessingThreadBusyError` or `ImageDialogOpenError`. |
| `undo_save_state(msg)` | `conn.py:971` | Timeout 60 s (`:993`). **Never put `%` in msg**: Siril uses it as a printf format string ("60% nebula" → `% n` = `%n` → Siril segfaults in `undo_save_state`; seen 2026-12-11, Siril 1.4 AppImage). |
| `update_progress(msg, p)` | `conn.py:998` | Raises `ValueError` outside [0,1] unless p is -1 or -2. |
| `reset_progress` | `conn.py:1036` | |
| `cmd(*args)` | `conn.py:1049` | No timeout. Raises `CommandError`. |
| `get_siril_selection` | `conn.py:1146` | |
| `get_image_shape` | `conn.py:1204` | |
| `get_image_pixeldata(shape=None, preview=False, linked=False)` | `conn.py:1495` | |
| `set_image_pixeldata(arr)` | `conn.py:1966` | 2D or 3D, `float32`/`uint16` only. |
| `get_image(with_pixels=True)` | `conn.py:3041` | Returns `FFit`, which carries `bitpix`, `orig_bitpix`, `top_down`, `mini`, `maxi`, `neg_ratio`, `stats[3]`, `history`, `keywords`, `header`. |
| `get_siril_config(group, key)` | `conn.py:3674` | |
| `is_cli` | `conn.py:4318` | |

The pattern above matches the installed scripts:

- `CosmicClarity_Sharpen.py:544` converts uint16 to float.
- `:590-594` handles `force_16bit`, then calls `image_lock` with undo and set.
- `VeraLux_Revela.py:524` (`cache_input`) and `:639-645` (`_on_apply_finished`) do the same.
- `StarNet.py:142` (`siril_to_working`) and `:172` (`working_to_siril`) do the same.

Siril-side facts:

- `set_image_pixeldata` is rejected unless the thread is claimed (`siril_pythonmodule.c:549`).
- It replaces the data **and the data type**: `fit->type = info->data_type ? DATA_FLOAT : DATA_USHORT` (`:710`).
  Sending float32 for a 16-bit image therefore silently turns it into a 32-bit image. That is why every script
  converts back when the original was uint16 or when `core.force_16bit` is set.
- There is no "set region" call. To change only a selection, paste the processed ROI into the full array and send
  the whole array.

## 2. Linear vs stretched detection

**sirilpy has no `is_linear` flag, and no FITS keyword marks it.** `FKeywords` (`models.py:88-167`) has nothing
relevant. The installed scripts never auto-detect:

- `StarNet.py:951` asks the user with a "Linear image (apply autostretch)" checkbox.
- `SyQon-Starless.py:874` always applies a reversible IHS pre-stretch.
- `VeraLux_Revela.py` simply documents "designed for NON-LINEAR images".

Signals that are available, from most to least reliable:

1. **Pixel statistics computed yourself in numpy.** Use the median and MAD of luminance on the float [0,1] array.
   Linear stacked data typically has a background median of about 0.0-0.05 with a tiny MAD. Stretched data usually
   has a background median of about 0.1-0.3. This is a heuristic, so expose it as a pre-ticked, user-overridable
   checkbox (StarNet pattern).
   - `siril.get_image_stats(ch)` (`conn.py:2761`) returns `ImageStats` with `median`, `mad`, `bgnoise`, and more.
   - **It returns `None` when Siril has not computed stats yet** (`siril_pythoncommands.c:1440`, "No stats"). The
     C comment suggests `cmd("stat")` first, which must be called outside `image_lock`. Doing your own numpy stats
     is simpler.
2. **Display STF hint.** `siril.get_siril_stf()` (`conn.py:4946`) returns `STFType.AUTOSTRETCH_DISPLAY` (5) when
   the user is viewing with autostretch. That strongly suggests linear data, but it is only a hint.
3. **FITS HISTORY.** `siril.get_image_history()` (`conn.py:2474`) returns a `list[str]` or `None`.
   - Command-line operations append HISTORY, for example `"Autostretch (shadows: ..."` (`command.c:3364`) and
     `"GHS asinh (pivot ..."` (`command.c:2515`).
   - **GUI stretches do not.** The histogram/GHS dialog (`histogram.c:1328-1366`) and asinh (`asinh.c:87`) only
     call `undo_save_state`, which stores an undo-list label (`undo.c:314`, `undo_add_item`) and **never writes
     FITS HISTORY**. The sirilpy docstring at `conn.py:976` is wrong on this point.
   - An empty history therefore proves nothing.

Note: `get_image_pixeldata(preview=True, linked=...)` returns Siril's own MTF autostretch as uint8
(`siril_pythonmodule.c` handle_pixeldata_request). It works well as a "before" preview of linear data.

## 3. Star detections and PSF data

```python
stars = siril.get_image_stars()          # channel=None -> 0 for mono, 1 (green) for RGB
                                         # channel=0/1/2 needs sirilpy >= 1.0.8; returns List[PSFStar] or None
for st in stars or []:
    st.xpos, st.ypos         # position in ARRAY coords (row index == numpy row, bottom-up)
    st.fwhmx, st.fwhmy       # FWHM in pixels (major/minor); fwhmx_arcsec/fwhmy_arcsec if focal+pixel size are known
    st.beta, st.profile      # Moffat beta (0 for Gaussian), StarProfile.GAUSSIAN=0 / MOFFAT=1
    st.A, st.B               # amplitude above background, local background (image units)
    st.sx, st.sy, st.angle   # fitted sizes in PSF coords, rotation (deg)
    st.has_saturated, st.sat # saturation flag / level
    st.R, st.rmse, st.SNR, st.mag, st.layer, st.ra, st.dec, st.x0, st.y0, *_err
```

Sources:

- `get_image_stars`: `conn.py:3546`. It caps at 200000 stars (`:3637`).
- `PSFStar` fields: `models.py:840-894`.
- C side: `siril_pythoncommands.c:1958`, and `psfstar_to_py` at `:301`, which copies fields with no coordinate
  conversion.

Behaviour of `get_image_stars`:

- If `com.stars` already holds stars (from a GUI/`findstar` run or the Dynamic PSF window), **those are returned as
  is, even if they are stale**.
- Otherwise Siril runs `findstar_worker` on the whole image with the user's current star-finder settings
  (`setfindstar`, Gaussian by default) and does not keep the result.
- For a fresh, controlled detection, run these outside `image_lock`:
  - `siril.cmd("clearstar")`
  - `siril.cmd("findstar", "-maxstars=5000")` (options: `-layer=`, `-maxstars=`, `-out=`)
  - `siril.cmd("setfindstar", "-moffat", "-sigma=0.5", ...)` **changes the user's persistent settings**. Avoid it,
    or restore the settings afterwards.
- `beta` is only meaningful when the finder is in Moffat mode.

Coordinate evidence: `Diffraction_Spike_Overlay.py:881` maps star `y` to a flipud'ed display with `h - 1 - y`. The
exact sub-pixel origin (0 or 0.5) was not verified; check it on a test image.

Single star in a box: `get_selection_star(shape=[x, y, w, h], channel=None, assume_centred=False)` (`conn.py:1228`)
returns one `PSFStar` or `None`. The box can be at most 300x300 px, and its coordinates are in selection (top-down)
coordinates.

## 4. GUI conventions

- **PyQt6 is the standard.** The repo README says "tksiril module is now deprecated owing to lack of Wayland support.
  New scripts with GUIs should use PyQt6". 66 scripts import PyQt6 and 4 still use tkinter. SyQon uses PySide6,
  which is an outlier.
- Startup code is `app = QApplication.instance() or QApplication(sys.argv)` (StarNet `:1267`, Revela `main`).
  `app.setStyle("Fusion")` appears in 25 scripts (CosmicClarity `:612`).
- Theme: nobody reads Siril's GTK theme into Qt. The two approaches in use:
  - Hard-code a dark stylesheet (`VeraLux_Revela.py:106`, `DARK_STYLESHEET`, `#2b2b2b` background with `#88aaff`
    accents).
  - Read `siril.get_siril_config("gui", "theme")`, where 0 is dark and 1 is light (mapping in `tksiril.py:120-124`).
    This machine has `theme=0`.
- Threading. Never block the Qt main thread during processing:
  - `QThread` subclass with `pyqtSignal(float)` for progress and `pyqtSignal(object, int)` for results. Examples:
    `CosmicClarity_Sharpen.py:303`, `VeraLux_Revela.py:334`, `StarNet.py:836`.
  - `threading.Thread(daemon=True)`, as in `GraXpert-AI.py:1019`.
  - sirilpy calls from the worker are allowed. Every request is serialized by `self.command_lock`
    (`conn.py:325`). StarNet's worker calls get/undo/set directly.
  - **Touch widgets only in slots on the main thread.**
  - Forward progress to both a QProgressBar and `siril.update_progress`.
- Responsive preview (Revela pattern):
  - Debounce slider changes with a single-shot `QTimer`.
  - Compute on a downscaled proxy (max 2560 px, `make_proxy`) or on the selection.
  - Tag each job with an incrementing `job_id` and drop stale results.
  - Render with `np.flipud`, `np.ascontiguousarray`, then
    `QImage(buf.data, w, h, 3*w, QImage.Format.Format_RGB888)`.
  - Keep `buf` referenced so it is not garbage-collected.
  - "Hold SPACE to compare" with the original.
- CLI mode convention: argparse plus `cli_mode = any(a.startswith('-') for a in sys.argv[1:])`
  (`CosmicClarity_Sharpen.py:647`). In CLI mode, run headless and skip `QApplication`. Users run
  `pyscript EirinSharpStar.py -amount=0.6` from Siril's command line.

## 5. Dependencies and GPU

`s.ensure_installed(*pkgs, version_constraints=None, reinstall=False)` (`utility.py:250`):

- Arguments are **pip distribution names** (`"opencv-python"`, not `"cv2"`).
- Presence is checked with `importlib.metadata.version`, and missing packages are installed with
  `sys.executable -m pip install` into Siril's venv.
- If a package that is already imported needs a version change, it prints a warning and calls `sys.exit(1)`
  (`:326-335`). Call it before importing anything.

Version gates:

- `s.check_module_version(">=x.y.z")` (`utility.py:502`). Siril's "Get Scripts" list hides scripts whose
  `check_module_version` is unsatisfied.
- `needs_module_version()` (`:543`) is for optional code paths.
- `siril.cmd("requires", "1.4.0")` gates on the Siril version.

**Import order:** import onnxruntime and torch **before** PyQt6. `GPU_Manager.py:15-19` states that "importing
onnxruntime can fail if it occurs after importing PyQt6". GraXpert imports onnxruntime (`:85`) before PyQt6
(`:93`). SyQon imports torch before PySide6 (`:88-106`).

### PyTorch

```python
th = s.TorchHelper(); th.ensure_torch()      # no-op if torch is importable (find_spec); else auto-install
import torch
dev = th.get_torch_device(use_gpu)           # sirilpy>=1.0.17; "cuda" on NVIDIA *and* ROCm, then mps/xpu/directml/cpu
```

- If torch is missing, `ensure_torch` calls `get_recommended_backend` (`gpuhelper.py:1494`). For AMD ROCm GPUs it
  installs `torch torchvision` with `--index-url https://download.pytorch.org/whl/rocm7.1`.
  `ensure_installed("torch")` would instead pull the default PyPI wheel, which is a CUDA build on Linux.
- `get_torch_device` is at `gpuhelper.py:1770`. ROCm builds expose the GPU as `torch.device("cuda")`. This was
  verified here: the RX 9070 XT reports `cuda_avail True`.
- `GPU_Manager.py` (core script) runs every install, uninstall and test in a **subprocess**
  (`FrameworkSubprocessWorker`, `:90`). It uses the TorchHelper recommendation or a manual index URL
  (rocm6.2/rocm7.1/cu1xx/xpu, `:806-880`). This keeps torch and onnxruntime out of the GUI process.

### ONNX Runtime

```python
oh = s.ONNXHelper()                          # __init__ runs ensure_installed("platformdirs"), ("onnx") (gpuhelper.py:768-770)
oh.install_onnxruntime()                     # GraXpert-AI.py:82-83; returns early if any onnxruntime imports
import onnxruntime as ort
providers = oh.get_execution_providers_ordered(ai_gpu_acceleration=use_gpu)  # list; ["CPUExecutionProvider"] if False
try:
    sess = ort.InferenceSession(str(model_path), providers=providers)
except Exception:
    sess = ort.InferenceSession(str(model_path), providers=["CPUExecutionProvider"])  # GraXpert :1785-1797
out, sess = oh.run(sess, str(model_path), None, {"input": x}, return_first_output=True)  # re-runs on CPU if the GPU run fails
```

How the helper chooses providers:

- `get_execution_providers_ordered` (`gpuhelper.py:1275`) tests every available EP with a tiny model against a CPU
  reference.
- It caches the working list in `~/.config/siril/siril_onnx.conf`. On this machine that file holds
  `ROCMExecutionProvider`, `CPUExecutionProvider`.

ONNX caveats in sirilpy 1.0.25:

- `get_recommended_backend` maps `amd_rocm` to `'cpu'` on Linux (`gpuhelper.py:805`). A fresh install on an AMD box
  therefore gets plain CPU `onnxruntime`. The ROCm runtime in this venv (`onnxruntime_rocm-1.22.2.post3`) was
  installed by other means, and `install_onnxruntime()` leaves an existing runtime alone.
- Bug: `_load_cached_providers` returns an undefined name, `valid_providers` (`:1348`).
  - The `NameError` is caught by the broad `except Exception` at `:1310`, which deletes the conf file and reruns the EP test.
  - So the cache is never used. Each new process re-tests (a few seconds) and rewrites `siril_onnx.conf`.
- Bug: `ensure_onnxruntime()` checks `if not self.is_onnxruntime_installed()`, which returns a tuple and is always
  truthy (`:1197`). It never installs anything. Use `install_onnxruntime()` as GraXpert does.
- Recent ONNX Runtime releases have dropped or deprecated the ROCm EP in favour of MIGraphX. Pinning or upgrading
  onnxruntime may lose GPU support on AMD.

**Recommendation for EirinSharpStar on this machine:**

- Ship a PyTorch model (or ONNX run through torch), choose the device with `TorchHelper.get_torch_device(use_gpu)`,
  and offer a "Use GPU" checkbox with a CPU fallback. Only the torch ROCm path is verified working here.
- If you ship ONNX, use the `ONNXHelper` providers list plus a CPU retry, and never hard-code CUDA.

## 6. Packaging and installation

Script discovery (`script_menu.c`):

- Siril scans each folder listed in **Preferences > Scripts > Script storage directories**. These are stored as
  `[gui] script_path=` in `~/.config/siril/config.1.4.ini` (line 156), separated by `;`.
- Scanning is **non-recursive**: `g_dir_open` at `:138`. Files ending in `.ssf`, `.py` or `.pyc` are picked up.
- Each `.py` file goes into a Python submenu named after its **parent directory name with a capitalized first
  letter** (`get_py_submenu`, `:295`).
- The menu label is the file name including the extension, for example `EirinSharpStar.py`.
- Default folders on Linux (`:53-71`): `<sysdata>/scripts`, `$XDG_CONFIG_HOME/scripts`, `~/.siril/scripts`,
  `~/siril/scripts`.

Current config on this machine:

- `script_path=/tmp/.mount_Siril.IMoCDk/usr/share/siril/scripts;~/.siril/scripts;~/siril/scripts;`
- The first entry is a stale AppImage mount. The other two folders do not exist.

Repository scripts:

- These are the files in `~/.local/share/siril-scripts`, shown only when ticked in "Get Scripts" (`[gui]
  selected_scripts=`, line 161). `core/` scripts are always added (`script_menu.c:510`).
- **Do not put EirinSharpStar there.** It is a git checkout managed by Siril.

Recommended layout (no metadata header is parsed by Siril):

```
<some folder>/EirinSharpStar/          <- add THIS folder to Script storage directories
    EirinSharpStar.py                  <- menu: Scripts > Python > "EirinSharpStar" > EirinSharpStar.py
    eirinsharpstar_weights.pt|.onnx    <- found via Path(__file__).resolve().parent
```

- Or simply copy `EirinSharpStar.py` into `~/siril/scripts/` (create it). The submenu will then be "Scripts".
- Restart Siril, or re-apply the preferences, to refresh the menu.

Data files:

- Resolve paths from `Path(__file__).resolve().parent`. **Never use relative paths**, because the cwd is Siril's
  working directory.
- SyQon looks for a bundled model at `Path(__file__).resolve().parent.parent / "Axiom2_1.pt"` (`:3038`).
- Larger or downloadable weights go in `Path(siril.get_siril_userdatadir()) / "eirinsharpstar"` (SyQon `:3032`, which
  resolves to `~/.local/share/siril`). Fetch them with `s.download_with_progress(siril, url, path)`
  (`utility.py:136`), which retries, resumes, reports progress in Siril, and writes `<file>.part` first. Verify a
  sha256, as SyQon does at `:2853-2913`.
- Small settings go in `siril.get_siril_configdir()` (`~/.config/siril`), for example `eirinsharpstar.conf`.

Header conventions in the siril-scripts repo (informal): `# SPDX-License-Identifier: GPL-3.0-or-later`, a `(c)` line, a
`VERSION = "x.y.z"` constant with version-history comments, and a module docstring with GUI and `pyscript` usage.

## 7. Gotchas

1. **Shapes:**
   - Mono comes back as `(H, W)` and RGB as `(C, H, W)`, planar (`conn.py:1600-1603`).
   - `set_image_pixeldata` accepts `(H,W)`, `(1,H,W)` or `(3,H,W)`. Use `np.ascontiguousarray` for transposed
     data.
   - Changing the shape is allowed; Siril resizes the image.
2. **dtype and range:**
   - Only `uint16` (0..65535) and `float32` exist (`conn.py:1583`). Sending another dtype raises `ValueError`.
   - float32 data is nominally [0,1] but may contain negatives or values above 1 (`FFit.neg_ratio`, `mini`,
     `maxi`). StarNet rescales by the peak when it exceeds 1 (`StarNet.py:163-166`).
   - Clip only at output, and only as much as needed.
   - Restore uint16 when the input was uint16 or `core.force_16bit` is true (section 1).
3. **Row order:**
   - Arrays are stored bottom-up in FITS order: numpy row 0 is the **bottom** row on Siril's screen. Every preview
     does `np.flipud` before display (Revela `:604`, Statistical_Stretch `:945`).
   - Selection coordinates are display coordinates (y from the top). `get_image_pixeldata(shape=...)` flips y
     internally (`siril_pythonmodule.c:347`), but the returned crop is still bottom-up.
   - Star `xpos`/`ypos` are array coordinates.
   - `FFit.top_down` reports the file's ROWORDER. It does not affect the array orientation that sirilpy hands you.
4. **Selection API quirks:**
   - The `get_siril_selection` docstring says `(x, y, height, width)` but the code returns `(x, y, w, h)`
     (`conn.py:1164-1165`).
   - It returns `None` when there is no selection (`siril_pythoncommands.c:713-715`).
   - `shape=` lists must hold Python ints that are not negative (validated at `conn.py:1525-1531`).
5. **CFA:** a raw, undebayered image arrives as 1 channel with `get_image_keywords().bayer_pattern` set (for example
   `"RGGB"`). Sharpening it would mix Bayer sites, so refuse or warn.
6. **Processing thread:**
   - `set_image_pixeldata` requires `image_lock()`. `siril.cmd(...)` must **not** run inside `image_lock()`, because
     the command needs the thread and will fail (`conn.py:698`, `:764`).
   - Hold the lock only for get or set, not during long computation.
   - Before applying, re-check `get_image_shape()` in case the user changed the image meanwhile.
   - Handle `ProcessingThreadBusyError` and `ImageDialogOpenError`. A Siril processing dialog that is open blocks
     the claim.
7. **Connection and threads:**
   - Only one `SirilInterface` may connect per process (class flag, `conn.py:102`).
   - It is safe to share between threads because every request takes `command_lock`. The flip side is that a slow
     call, such as a 60 s pixel transfer or a modal messagebox, blocks progress updates from other threads.
8. **Timeouts:**
   - Each request has `DEFAULT_TIMEOUT = 60.` s (`conn.py:34`). `undo_save_state` uses 60 s (it writes an undo swap
     file). `cmd()`, `confirm_messagebox` and modal messageboxes wait forever.
   - Setting `SIRIL_PYTHON_DEBUG` disables all timeouts.
   - Python-side compute time is never timed out, so no keep-alive is needed.
   - Command payloads are capped at 65529 bytes (`conn.py:318`). Pixels go through shared memory instead, so image
     size is not limited by that cap.
9. **Shared memory and RAM:**
   - Transfers use POSIX shm (`/dev/shm`). sirilpy copies the data out (`np.copy`) and releases it in `finally`.
     Siril unlinks leftovers when the connection closes.
   - Siril refuses `set_image_pixeldata` if the image exceeds half of available memory
     (`siril_pythonmodule.c:577,606`).
   - A 6000x4000 RGB float32 image is about 288 MB per copy, so budget 4-5 copies (raw, working, output, preview,
     send buffer).
10. **Undo:** the label is truncated to 70 bytes (FLEN_VALUE). It appears only in Siril's undo/history list, not in
    FITS HISTORY. Undo is unsupported headless (`siril_pythoncommands.c:1184-1187`; Siril answers STATUS_NONE, so the call returns `None`), so guard with `is_cli()` as
    GraXpert does (`:1690`).
11. **Stats can be None** (`get_image_stats`), and `get_image_stars` can return `None` or stale stars (section 3).
12. **Installation side effects:** `ensure_installed` and `ONNXHelper()` may run pip at import time, and
    `get_execution_providers_ordered` rewrites `~/.config/siril/siril_onnx.conf`. Keep these calls out of hot
    paths.
13. **Logging:** `print()` goes to the Siril log, so avoid tqdm/carriage-return spam. CosmicClarity parses `%` out
    of the subprocess output and forwards it to `update_progress` instead (`:97-116`).
