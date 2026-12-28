# SPDX-License-Identifier: MIT
# (c) 2026 hawawa4 - part of Eirin, https://github.com/hawawa4/eirin
"""EirinStack: stack a Siril working folder on the GPU with eirin-stack, Eirin's stacker.

The folder is laid out as for Siril's preprocessing scripts:

    lights/   colour (one-shot colour) FITS subs: Seestar, astro cameras
    darks/    optional; one file = a master, several = darks to stack
    flats/    optional; idem
    biases/   optional; idem

Siril makes the master frames, eirin-stack calibrates, registers and stacks the lights (then
optionally extracts the background and colour-calibrates), and the result is loaded in Siril.

GUI:      Scripts menu > EirinStack
Command:  pyscript EirinStack.py [-framing=auto] [-bge] [-spcc] ...   (pyscript EirinStack.py -help)

Version history:
    0.1.0  first release
    0.1.1  fixed the colour balance of the stack (RGB equalization)
"""
import sys
from pathlib import Path

VERSION = "0.1.1"
SCRIPT_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPT_DIR))  # the eirinstack/ package next to this file

import sirilpy as s  # noqa: E402
from sirilpy import LogColor  # noqa: E402

from eirinstack import options as options_mod  # noqa: E402
from eirinstack import stacker  # noqa: E402
from eirinstack.masters import quote  # noqa: E402
from eirinstack.pipeline import Hooks, Run, RunResult  # noqa: E402


def main() -> int:
    siril = s.SirilInterface()
    try:
        siril.connect()
    except s.SirilConnectionError:
        print("EirinStack runs inside Siril (Scripts menu, or pyscript EirinStack.py)", file=sys.stderr)
        return 1
    try:
        siril.cmd("requires", "1.4.0")
    except s.CommandError:
        return 1

    conf = Path(siril.get_siril_configdir()) / "eirinstack.json"
    saved = options_mod.load(conf)
    userdata = siril.get_siril_userdatadir()

    def log(msg: str):
        siril.log(msg[:1000])

    def warn(msg: str):
        siril.log(msg[:1000], LogColor.SALMON)

    def progress(label: str, frac: float):
        try:
            siril.update_progress(f"EirinStack: {label}"[:200], frac if 0 <= frac <= 1 else -1)
        except Exception:
            pass

    siril_hooks = Hooks(log, warn, progress)

    def make_run(folder: Path, o: options_mod.Options, exe: Path, hooks: Hooks) -> Run:
        return Run(folder, o, exe, siril.cmd, hooks, siril_userdata=userdata)

    def after(res: RunResult, o: options_mod.Options):
        try:
            siril.reset_progress()
        except Exception:
            pass
        if res.ok:
            siril.log(f"EirinStack: {res.message}", LogColor.GREEN)
            if o.load_result and res.final:
                siril.cmd("load", quote(res.final))
        elif res.cancelled:
            siril.log("EirinStack: cancelled", LogColor.SALMON)
        else:
            siril.log(f"EirinStack: {res.message}"[:1000], LogColor.RED)

    args = sys.argv[1:]
    if args:
        return run_cli(siril, args, saved, make_run, after, siril_hooks)

    s.ensure_installed("PyQt6")
    from PyQt6.QtWidgets import QApplication

    from eirinstack.gui import Window

    app = QApplication.instance() or QApplication(sys.argv)
    app.setStyle("Fusion")
    w = Window(saved, siril.get_siril_wd(), SCRIPT_DIR, userdata, make_run, after,
               lambda o: options_mod.save(conf, o), siril_hooks, VERSION)
    w.show()
    app.exec()
    return 0


def run_cli(siril, args, saved, make_run, after, hooks) -> int:
    if any(a.lstrip("-").lower() in ("h", "help") for a in args):
        print(options_mod.USAGE)
        return 0
    try:
        # Command-line runs start from the defaults, not from the window's last settings.
        o, folder = options_mod.parse_args(args, options_mod.Options(exe=saved.exe))
    except options_mod.UsageError as e:
        siril.log(f"EirinStack: {e}", LogColor.RED)
        print(options_mod.USAGE)
        return 1
    exe = stacker.find(o.exe, SCRIPT_DIR)
    if exe is None:
        siril.log("EirinStack: eirin-stack not found; give it with -exe=PATH", LogColor.RED)
        return 1
    run = make_run(Path(folder or siril.get_siril_wd()), o, exe, hooks)
    res = run.run()
    after(res, o)
    return 0 if res.ok else 1


if __name__ == "__main__":
    sys.exit(main())
