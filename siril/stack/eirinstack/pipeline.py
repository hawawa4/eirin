"""One stacking run: check the folder, make the masters (Siril), stack (eirin-stack)."""
from __future__ import annotations

import os
import threading
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Callable

from . import masters as masters_mod
from . import spcc as spcc_mod
from . import stacker
from .layout import LayoutError, check_lights, format_duration, scan
from .options import Options

# Overall progress span of each eirin-stack step (its own done/total fills the span).
SPANS = {
    "masters": (0.0, 0.10),
    "analyze": (0.10, 0.45),
    "register": (0.45, 0.60),
    "stack": (0.60, 0.85),
    "crop": (0.85, 0.87),
    "bge": (0.87, 0.92),
    "color": (0.92, 1.0),
}


@dataclass
class Hooks:
    log: Callable[[str], None] = print
    warn: Callable[[str], None] = print
    progress: Callable[[str, float], None] = lambda label, frac: None


@dataclass
class RunResult:
    ok: bool
    message: str  # one line for the user
    final: Path | None = None  # what to load in Siril: SPCC > BGE > the stack
    outputs: dict[str, str] = field(default_factory=dict)
    cancelled: bool = False


class Run:
    def __init__(self, folder: Path, opts: Options, exe: Path, cmd: masters_mod.Cmd, hooks: Hooks,
                 siril_userdata: str | None = None):
        self.folder, self.opts, self.exe, self.cmd, self.h = Path(folder), opts, exe, cmd, hooks
        self.siril_userdata = siril_userdata
        self._cancel = threading.Event()
        self._job: stacker.Job | None = None

    def cancel(self) -> None:
        self._cancel.set()
        if self._job:
            self._job.cancel()

    def run(self) -> RunResult:
        try:
            return self._run()
        except masters_mod.Cancelled:
            return RunResult(False, "Cancelled.", cancelled=True)
        except LayoutError as e:
            return RunResult(False, str(e))

    def _run(self) -> RunResult:
        h, o = self.h, Options(**asdict(self.opts))  # a copy: guessed SPCC names aren't saved
        lay = scan(self.folder)
        h.progress("Checking the lights", -1)
        lights = check_lights(lay)
        exp = f", {lights.exposure:g} s each" if lights.exposure else ""
        total = f", {format_duration(lights.total_exposure)} in all" if lights.total_exposure else ""
        cam = f" ({lights.camera})" if lights.camera else ""
        h.log(f"{lights.count} lights{cam}: {lights.width}×{lights.height} {lights.bayer}{exp}{total}")

        # SPCC: on for cameras whose names we know, unless the user said otherwise.
        sensor, filt = spcc_mod.guess(lights.header)
        if not o.sensor and sensor:
            o.sensor = sensor
        if not o.filter and filt:
            o.filter = filt
        use_spcc = o.spcc if o.spcc is not None else bool(sensor)
        if use_spcc and not (o.sensor and o.filter):
            h.warn("Colour calibration skipped: choose the SPCC sensor and filter of your camera.")
            use_spcc = False

        h.progress("Master frames", SPANS["masters"][0])
        m = masters_mod.prepare(lay, lights, self.cmd, h.log, self._cancel.is_set)
        if self._cancel.is_set():
            raise masters_mod.Cancelled()
        dark = m["darks"].path if "darks" in m else None
        bias = m["biases"].path if "biases" in m and dark is None else None
        flat = m["flats"].path if "flats" in m else None
        if not (dark or flat or bias):
            h.log("No calibration frames: the lights are stacked as they are.")

        outputs = stacker.unique_outputs(self.folder, o.bge, use_spcc)
        work = self.folder / "process" / "eirin-stack"
        spec = stacker.build_spec(o, lay.files["lights"], work, outputs, dark=dark, flat=flat, bias=bias, spcc=use_spcc)
        env = dict(os.environ)
        db = spcc_mod.find_database(self.siril_userdata)
        if db and "EIRIN_STACK_SPCC_DB" not in env:
            env["EIRIN_STACK_SPCC_DB"] = str(db)  # Siril's own copy: no second download

        self._job = stacker.Job(self.exe, spec, work / "job.json", env)
        if self._cancel.is_set():
            raise masters_mod.Cancelled()
        h.log(f"Stacking with {self.exe}")
        res = self._job.run(self._on_event)
        if res.error == "cancelled":
            return RunResult(False, "Cancelled.", cancelled=True)
        if res.frames:
            h.log(stacker.frames_summary(res.frames, res.backend))
        if not res.ok:
            return RunResult(False, f"Stacking failed: {res.error}", outputs=res.outputs)
        final = res.outputs.get("color") or res.outputs.get("bge") or res.outputs.get("stack")
        names = ", ".join(Path(p).name for p in res.outputs.values())
        took = f" in {format_duration(res.seconds)}" if res.seconds else ""
        msg = f"Done{took}: {names}"
        if res.stackcnt:
            msg += f" ({res.stackcnt} subs)"
        return RunResult(True, msg, Path(final) if final else None, res.outputs)

    def _on_event(self, ev: dict) -> None:
        h = self.h
        kind = ev.get("event")
        if kind == "step":
            step = ev.get("step", "")
            label = stacker.STEP_LABELS.get(step, ev.get("label") or step)
            lo, hi = SPANS.get(step, (-1, -1))
            done, total = ev.get("done"), ev.get("total")
            if isinstance(done, int) and isinstance(total, int) and total > 0 and lo >= 0:
                h.progress(f"{label} ({done} of {total})", lo + (hi - lo) * min(1.0, done / total))
            else:
                if done is None:
                    h.log(label + "...")
                h.progress(label, lo)
        elif kind == "framing" and ev.get("detail"):
            h.log(f"Framing: {ev.get('mode')} ({ev.get('detail')})")
        elif kind == "log":
            h.log("  " + str(ev.get("msg", "")))
        elif kind == "warning":
            h.warn(str(ev.get("msg", "")))
        elif kind == "error":
            h.warn(f"{ev.get('step', '')}: {ev.get('msg', '')}")
        elif kind == "output":
            h.log(f"Wrote {ev.get('path')}")
