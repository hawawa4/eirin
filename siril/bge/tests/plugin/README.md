# Plugin tests (outside Siril)

`stub/sirilpy` is a minimal stand-in for Siril's `sirilpy`, so the built `EirinBGE.py` can be imported and
driven without Siril. `just bge-test` (from the repository root) builds the script and runs everything;
each test also runs on its own, for example `./py tests/plugin/t_cli.py`. All run on the CPU and fail with
an error.

| Test | What it checks |
|---|---|
| `t_install.py` | which AI runtimes a fresh Siril gets, with PyTorch and / or ONNX Runtime hidden |
| `t_cli.py` | `run_cli` on colour and mono uint16 for every `-option=`, unknown options refused |
| `t_plus.py` | the GraXpert options against the benchmark pipeline (`baselines/graxpert_bge.py`) on M42, colour and mono: at most 1e-4 apart (measured: 8e-6) |
| `t_gui.py IMAGE.fit [PREFIX]` | window: all options computed, select, synced zoom, single view, background view, Strength, Apply (+ background FITS); screenshots `gui_*.png` |
| `t_gui2.py IMAGE.fit` | *Large nebula in the frame*: switches the option set, maps the selection, frees the other set's results and pass caches, also when switched while computing |

Settings (environment variables, see `harness.py`): `EIRINBGE_SCRIPT` = the built script,
`EIRINBGE_TEST_OUT` = where screenshots and the saved background go, `EIRINBGE_TEST_DATA` = the test stacks.

The GraXpert tests need GraXpert's AI model installed. The test stacks are local only (`data_cache/realneb/`,
copied from hawabge); the deep Witch Head stack `Stacked_1356_NGC1909deep_20.0s.fit` has empty borders, so it
also exercises crop and trim.
