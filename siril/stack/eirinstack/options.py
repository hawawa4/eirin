"""The stacking options: defaults (Eirin's), saved between runs, and the pyscript command line."""
from __future__ import annotations

import json
from dataclasses import asdict, dataclass, fields
from pathlib import Path

FRAMINGS = ("auto", "min", "max", "mosaic")
WEIGHTINGS = ("noise", "wfwhm", "nbstars", "none")


@dataclass
class Options:
    framing: str = "auto"
    weighting: str = "noise"
    filter_frames: bool = True
    keep_fwhm: float = 97.0
    keep_round: float = 97.0
    keep_bkg: float = 97.0
    keep_stars: float = 100.0
    bge: bool = True
    bge_smoothing: float = 0.1
    # None = on when the camera's SPCC names are known (a Seestar), else off.
    spcc: bool | None = None
    sensor: str = ""
    filter: str = ""
    whiteref: str = "Average Spiral Galaxy"
    cpu: bool = False
    load_result: bool = True
    exe: str = ""  # eirin-stack; "" = look for it

    def normalized(self) -> "Options":
        o = Options(**asdict(self))
        if o.framing not in FRAMINGS:
            o.framing = "auto"
        if o.weighting not in WEIGHTINGS:
            o.weighting = "noise"
        for name in ("keep_fwhm", "keep_round", "keep_bkg", "keep_stars"):
            v = getattr(o, name)
            setattr(o, name, 100.0 if not isinstance(v, (int, float)) else min(100.0, max(1.0, float(v))))
        if not isinstance(o.bge_smoothing, (int, float)):
            o.bge_smoothing = 0.1
        o.bge_smoothing = round(min(1.0, max(0.0, float(o.bge_smoothing))), 2)
        return o


def load(path: Path) -> Options:
    """Saved options, or the defaults. Unknown or broken entries are ignored."""
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return Options()
    if not isinstance(data, dict):
        return Options()
    names = {f.name for f in fields(Options)}
    o = Options()
    for k, v in data.items():
        if k in names and (v is None or isinstance(v, (bool, int, float, str))):
            setattr(o, k, v)
    return o.normalized()


def save(path: Path, o: Options) -> None:
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(asdict(o), indent=2) + "\n", encoding="utf-8")
    except OSError:
        pass  # not worth failing a stack for


USAGE = """pyscript EirinStack.py [options]   (from Siril's command line, in the working folder)

  -framing=auto|min|max|mosaic   default auto (mosaic when the pointings spread, else min)
  -weighting=noise|wfwhm|nbstars|none
  -keep=N              keep the best N % by FWHM, roundness and background (default 97)
  -nofilter            keep every frame that registers
  -bge[=S]             background extraction, S = smoothing 0..1 (default 0.1); -nobge to skip
  -spcc                colour calibration; -nospcc to skip (default: on for a Seestar)
  -sensor="NAME"       SPCC sensor, as in Siril's SPCC (needed for cameras other than a Seestar)
  -filter="NAME"       SPCC filter
  -cpu                 stack on the CPU
  -noload              don't load the result in Siril
  -exe=PATH            the eirin-stack program
  -dir=PATH            the folder with lights/ (default: Siril's working directory)
"""


class UsageError(Exception):
    pass


def parse_args(args: list[str], base: Options) -> tuple[Options, str | None]:
    """Apply -key=value / -flag arguments to base. Returns the options and -dir (or None)."""
    o = Options(**asdict(base))
    folder = None
    for a in args:
        if not a.startswith("-"):
            raise UsageError(f"unexpected argument {a!r}")
        key, eq, val = a.lstrip("-").partition("=")
        key = key.lower()
        val = val.strip().strip('"').strip("'")

        def number(lo: float, hi: float) -> float:
            try:
                v = float(val)
            except ValueError:
                raise UsageError(f"-{key} needs a number, got {val!r}") from None
            if not lo <= v <= hi:
                raise UsageError(f"-{key} must be between {lo:g} and {hi:g}")
            return v

        if key == "framing" and val in FRAMINGS:
            o.framing = val
        elif key == "weighting" and val in WEIGHTINGS:
            o.weighting = val
        elif key == "keep" and eq:
            o.filter_frames = True
            o.keep_fwhm = o.keep_round = o.keep_bkg = number(1, 100)
        elif key == "nofilter" and not eq:
            o.filter_frames = False
        elif key == "bge":
            o.bge = True
            if eq:
                o.bge_smoothing = number(0, 1)
        elif key == "nobge" and not eq:
            o.bge = False
        elif key == "spcc" and not eq:
            o.spcc = True
        elif key == "nospcc" and not eq:
            o.spcc = False
        elif key == "sensor" and eq:
            o.sensor = val
        elif key == "filter" and eq:
            o.filter = val
        elif key == "whiteref" and eq:
            o.whiteref = val
        elif key == "cpu" and not eq:
            o.cpu = True
        elif key == "noload" and not eq:
            o.load_result = False
        elif key == "exe" and eq:
            o.exe = val
        elif key == "dir" and eq:
            folder = val
        else:
            raise UsageError(f"unknown option {a!r}")
    return o.normalized(), folder
