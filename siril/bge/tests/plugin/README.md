# Plugin tests (outside Siril)

`stub/sirilpy` is a minimal stand-in for Siril's `sirilpy`, so the built `EirinBGE.py` can be imported and driven
without Siril. Run from the repo root with the project venv; `EIRINBGE_SCRIPT` = the built script (default
`dist_rc/EirinBGE.py`), `EIRINBGE_TEST_OUT` = where screenshots / the saved background go (default `/tmp`).
GUI tests need `QT_QPA_PLATFORM=offscreen` (set by the scripts). All run on the CPU.

| test | what it checks |
|---|---|
| `t_plus.py` | the GraXpert options against the bench pipeline (`run_bge`, `baselines/graxpert_bge.py`) on M42: max diff ~5e-6 |
| `t_cli.py` | `run_cli` on colour and mono uint16 for several `-option=` values, unknown options rejected |
| `t_gui.py IMAGE.fit [MODE]` | window: all options computed, select, synced zoom, single view, background view, strength slider, Apply (+ background FITS); screenshots `gui_*.png` |
| `t_gui2.py IMAGE.fit` | "Large nebula in the frame": switches the option set, maps the selection, frees the other set's results and pass caches, also when switched mid-computation |

Test images: `data_cache/realneb/` (local only; the deep Witch Head stack `Stacked_1356_NGC1909deep_20.0s.fit` has
empty borders, so it also exercises crop + trim).
