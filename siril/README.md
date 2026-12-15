# Siril scripts

Python scripts for [Siril](https://siril.org) 1.4 and later, part of the
[Eirin](https://eirin.hawawa.org) astrophotography tools. Each folder is a standalone script with
its own README, changelog and releases; none of them needs the Eirin app.

| Script | What it does |
|---|---|
| [EirinSharpStar](sharpstar/) | AI star sharpening for linear and stretched images |
| [EirinBGE](bge/) | AI background and gradient extraction for linear images, with GraXpert's result side by side |
| [EirinStack](stack/) | Stacks a Siril working folder on the GPU with eirin-stack, Eirin's stacker |

## Installing a script

Download the script's zip from its releases (each README links them), unzip it, and add the folder
inside to *Preferences → Scripts → Script storage directories* in Siril. Siril names the *Scripts*
submenu after that folder.

## Development

The scripts share one development venv in `siril/.venv`. It has no packages of its own: a `.pth`
file makes Siril's own Python packages visible read-only, so development uses the same versions
(PyTorch, numpy, PyQt6) as the scripts running inside Siril.

```
cd siril
python3.14 -m venv .venv          # same Python version as Siril's venv
echo ~/.local/share/siril/venv/lib/python3.14/site-packages \
    > .venv/lib/python3.14/site-packages/zz_siril_readonly.pth
# or, without Siril's packages: .venv/bin/pip install -r requirements-dev.txt
```

Each script folder has a `py` wrapper that runs this venv's Python; run its commands from inside
the folder (for example `cd sharpstar && ./py tools/make_release.py ...`).

Script releases are tagged `<script>-v<version>` (for example `sharpstar-v0.5.0`, `bge-v0.5.0`, `stack-v0.1.0`)
and must be created with `--latest=false`: the Eirin app's updater reads the repository's latest
release. EirinStack's releases are built by CI from the tag (`.github/workflows/siril-stack.yml`),
because its zip includes eirin-stack.
