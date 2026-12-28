# EirinStack

A Siril script that stacks your subs on the GPU with **eirin-stack**, the stacker built into
[Eirin](https://eirin.hawawa.org). You keep Siril's usual folder layout, Siril still makes the
master frames, and the result opens in Siril when the stack is done.

```
my-target/
  lights/    your subs (required)
  darks/     optional
  flats/     optional
  biases/    optional
```

Each step:

1. **Master frames, made by Siril.** These are the same commands as Siril's own OSC preprocessing
   scripts. Darks and biases are stacked without normalisation. Flats are calibrated with the bias
   and stacked with multiplicative normalisation. Masters are saved in `masters/` and reused next
   time if no frame has changed. If a folder holds only one file, that file is used as a ready-made
   master.
2. **Stacking, by eirin-stack.** The lights are calibrated, registered, weighted by noise (1/σ², as
   Siril does), sigma-clipped and stacked on the GPU. eirin-stack can leave out the worst frames by
   FWHM, roundness and background. When the pointings spread over the field, it plate-solves the
   frames into a mosaic.
3. **Optional extras.** Background extraction runs GraXpert's AI model once on the stack.
   Colour calibration is SPCC with Gaia DR3 spectra. It uses Siril's own SPCC database when you
   have it.

The results are written in the folder: `eirin_stack.fit`, then `eirin_stack_bge.fit` and
`eirin_stack_spcc.fit` if you turned those on. Existing files are never overwritten: the next run
writes `eirin_stack_2.fit` and so on. Each result has `STACKCNT` and `LIVETIME` in its header.

## What it can stack

- **Colour (one-shot colour) subs in FITS format.** This covers Seestar S30 and S50 (Pro
  included), and ZWO, QHY, Player One and other colour astro cameras through NINA, ASIAIR, KStars
  and similar. The subs must have a `BAYERPAT` keyword.
- **Not mono cameras, and not camera raw files** (CR2, NEF, ARW...). Use Siril's own
  preprocessing scripts for those.
- One camera and binning at a time. The script checks this before starting.

For a Seestar, the SPCC sensor and filter are filled in for you, and colour calibration is on by
default. For any other camera, choose your sensor and filter in the window from Siril's SPCC list.

## Installing

1. You need Siril 1.4 or later.
2. Download `EirinStack-<version>.zip` from the
   [EirinStack releases](https://github.com/hawawa4/eirin/releases?q=EirinStack&expanded=true).
3. Unzip it and add the `EirinStack` folder to *Preferences → Scripts → Script storage
   directories*.

It then appears as *Scripts → EirinStack → EirinStack.py*.

The zip includes eirin-stack for **Linux x86-64**. An eirin-stack on your PATH is found too, for
example the one the Eirin app's .deb installs. On other systems, build eirin-stack from the
[Eirin repository](https://github.com/hawawa4/eirin) (`stacker/`, `cargo build --release`, Rust
1.86) and choose the program in the window. Stacking runs on the GPU through Vulkan, Metal or
DirectX 12, or on the CPU when there is no GPU.

On first use, eirin-stack downloads what it needs: GraXpert's background model (unless GraXpert
already has it), and the Gaia spectra for your field when you colour-calibrate.

## Using it

**Window:** run *Scripts → EirinStack*. The folder is set to Siril's working directory. The window
shows what was found in it (lights, masters, camera, total exposure) and which GPU eirin-stack
will use. Choose your options and press *Stack*. Progress and eirin-stack's log are shown both in
the window and in Siril's console. *Cancel* stops the stack.

**Command line:** run this from Siril's command line, or from a `.ssf` script, in the working
folder:

```
pyscript EirinStack.py
pyscript EirinStack.py -framing=mosaic -keep=90 -bge=0.2 -nospcc
pyscript EirinStack.py -spcc -sensor="ZWO ASI533MC Pro" -filter="Optolong L-Pro"
pyscript EirinStack.py -help
```

A command-line run starts from the default options, not from the window's last settings.

| Option | Default | |
|---|---|---|
| `-framing=` | `auto` | `min` keeps the area every frame covers, with no ragged edges. `max` keeps everything any frame covers. `mosaic` plate-solves the frames onto one canvas and crops it. `auto` makes a mosaic when the pointings spread over more than a quarter of the field, else uses `min`. |
| `-weighting=` | `noise` | `noise` weights by 1/σ², as Siril does. The others are `wfwhm`, `nbstars` and `none`. |
| `-keep=N` | 97 | Keeps the best N % of frames by FWHM, roundness and background, each. `-nofilter` keeps every frame that registers. |
| `-bge[=S]` | on, 0.1 | Background extraction with smoothing S. `-nobge` turns it off. |
| `-spcc` | Seestar: on | Colour calibration, using `-sensor=` and `-filter=` (Siril's SPCC names). `-nospcc` turns it off. |
| `-cpu` | off | Stacks on the CPU. |
| `-noload` | off | Doesn't open the result in Siril. |
| `-exe=PATH` | found automatically | The eirin-stack program to use. |
| `-dir=PATH` | the working directory | The folder that holds `lights/`. |

Working files go in `process/`: Siril's sequences for the masters, and eirin-stack's job and temp
files in `process/eirin-stack/`. You can delete that folder afterwards.

## Licence

EirinStack is under the MIT licence (see [LICENSE](LICENSE)). The eirin-stack program shipped in
`bin/` is under the GNU GPL, version 3 or later (see `bin/eirin-stack-LICENSE.txt`). Its source
code is in `stacker/` of the [Eirin repository](https://github.com/hawawa4/eirin), at the tag of
this release. The script only runs eirin-stack as a separate program.

## Development

The source is `siril/stack/` in the Eirin repository. Add that folder to Siril's script directories
to run your working copy. `eirinstack/` holds the logic in plain Python modules (no Siril needed).
`EirinStack.py` is the Siril entry point. Siril doesn't look into subfolders, so the modules don't
show up in its menu.

```
cd siril/stack
./py -m unittest discover -s tests        # or: just stack-script-test
./py tools/make_release.py 0.1.0          # a zip with this machine's eirin-stack, for testing
```

Releases are built by CI, not locally. A local eirin-stack needs the glibc of the machine that
built it, and won't start on older distributions. To release:

1. Set `VERSION` in `EirinStack.py`.
2. Add a `## <version>` section to `CHANGELOG.md`.
3. Commit and push to `main`.
4. Run `just stack-script-release <version>`. It checks the version and pushes the tag
   `stack-v<version>`.

`.github/workflows/siril-stack.yml` then builds eirin-stack on Ubuntu 22.04, the same as the
app's packages, runs the tests, builds the zip and publishes it. A script release is never marked
as the repository's latest, because the Eirin app's updater reads that one.

The tests use a fake Siril and a fake eirin-stack that speaks the same job protocol. The protocol
is documented in `stacker/README.md` and `stacker/src/job.rs`. If you change the job spec there,
change `eirinstack/stacker.py` too.
