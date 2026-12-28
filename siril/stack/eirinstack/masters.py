"""Master calibration frames, made by Siril the way its own preprocessing scripts make them.

eirin-stack calibrates the lights itself but takes masters, not folders of frames, so Siril
stacks the frames first:

    biases -> stack -nonorm                       masters/bias_stacked
    darks  -> stack -nonorm                       masters/dark_stacked
    flats  -> calibrate -bias, stack -norm=mul    masters/pp_flat_stacked (flat_stacked without biases)

A folder that holds a single FITS file is taken as a ready-made master. A master from an earlier
run is reused when it is newer than every frame it was made from and its STACKCNT matches their
number. eirin-stack reads masters and lights in file order, so a master whose rows are stored in
the other order (ROWORDER) gets a flipped copy.
"""
from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path
from typing import Callable

from .fitshead import FITS_EXTENSIONS, read_header, write_flipped
from .layout import Layout, LayoutError, LightsInfo

Cmd = Callable[..., None]  # siril.cmd
Log = Callable[[str], None]

SEQ = {"biases": "eirin_bias", "darks": "eirin_dark", "flats": "eirin_flat"}
STEM = {"biases": "bias_stacked", "darks": "dark_stacked"}
FLAT_STEM = {True: "pp_flat_stacked", False: "flat_stacked"}  # with / without biases
LABEL = {"biases": "bias", "darks": "dark", "flats": "flat"}


class Cancelled(Exception):
    pass


@dataclass
class Master:
    kind: str  # biases | darks | flats
    path: Path
    how: str  # given (a single file in the folder) | reused | built
    count: int  # frames it was made from (1 for a given master)


def quote(s: str | os.PathLike) -> str:
    """A Siril command argument: quoted, so paths may hold spaces."""
    return '"' + str(s).replace('"', '\\"') + '"'


def find_fits(folder: Path, stem: str) -> Path | None:
    """folder/stem with whichever FITS extension Siril used (the newest if several)."""
    found = [folder / (stem + ext) for ext in FITS_EXTENSIONS if (folder / (stem + ext)).is_file()]
    return max(found, key=lambda p: p.stat().st_mtime) if found else None


def reusable(master: Path | None, frames: list[Path], deps: list[Path] = ()) -> bool:
    if master is None or not master.is_file():
        return False
    t = master.stat().st_mtime
    if any(p.stat().st_mtime > t for p in [*frames, *deps]):
        return False
    try:
        n = read_header(master).get_int("STACKCNT")
    except (OSError, ValueError):
        return False
    return n is None or n == len(frames)


def clean_sequence(process: Path, seq: str) -> None:
    """Remove what an earlier run left of this sequence, so old frames don't join the new stack."""
    if not process.is_dir():
        return
    for p in process.iterdir():
        if p.name.startswith((seq + "_", "pp_" + seq + "_")) and (p.is_file() or p.is_symlink()):
            p.unlink()


def plan(lay: Layout) -> dict[str, str]:
    """What happens to each kind of calibration frame: '' (none), 'given', 'frames' or 'unused'."""
    out = {}
    for kind in ("darks", "flats", "biases"):
        n = lay.count(kind)
        out[kind] = "" if n == 0 else ("given" if n == 1 else "frames")
    # Biases only serve to calibrate flats made from frames, or the lights when there's no dark
    # (a dark contains the bias).
    if out["biases"] and out["darks"] and out["flats"] != "frames":
        out["biases"] = "unused"
    return out


def prepare(lay: Layout, lights: LightsInfo, cmd: Cmd, log: Log, cancelled: Callable[[], bool] = lambda: False) -> dict[str, Master]:
    """Make or find the masters; returns them by kind (only the ones eirin-stack should use,
    plus the bias when it was needed for the flats)."""
    todo = plan(lay)
    masters_dir = lay.root / "masters"
    process = lay.root / "process"
    out: dict[str, Master] = {}
    if todo["biases"] == "unused":
        log("Biases: not used (the darks contain the bias, and the flats are a master already).")

    def check():
        if cancelled():
            raise Cancelled()

    def get(kind: str, stem: str, deps: list[Path], calibrate_with: Path | None = None) -> Master:
        frames = lay.files[kind]
        if todo[kind] == "given":
            log(f"Master {LABEL[kind]}: {frames[0].name}")
            return Master(kind, frames[0], "given", 1)
        existing = find_fits(masters_dir, stem)
        if reusable(existing, frames, deps):
            log(f"Master {LABEL[kind]}: reusing {existing.relative_to(lay.root)} "
                f"({len(frames)} frames; delete it to make it again)")
            return Master(kind, existing, "reused", len(frames))
        check()
        log(f"Master {LABEL[kind]}: Siril is stacking {len(frames)} frames...")
        masters_dir.mkdir(exist_ok=True)
        process.mkdir(exist_ok=True)
        seq = SEQ[kind]
        clean_sequence(process, seq)
        cmd("cd", quote(lay.folders[kind]))
        cmd("link", seq, quote(f"-out={process}"))
        cmd("cd", quote(process))
        if calibrate_with is not None:
            cmd("calibrate", seq, quote(f"-bias={calibrate_with}"))
            seq = "pp_" + seq
        norm = "-norm=mul" if kind == "flats" else "-nonorm"
        cmd("stack", seq, "rej", "3", "3", norm, quote(f"-out={masters_dir / stem}"))
        made = find_fits(masters_dir, stem)
        if made is None:
            raise LayoutError(f"Siril did not write the master {LABEL[kind]} ({masters_dir / stem})")
        return Master(kind, made, "built", len(frames))

    try:
        if todo["biases"] in ("given", "frames"):
            out["biases"] = get("biases", STEM["biases"], [])
        check()
        if todo["darks"]:
            out["darks"] = get("darks", STEM["darks"], [])
        check()
        if todo["flats"]:
            bias = out.get("biases")
            if todo["flats"] == "frames" and bias is None:
                log("Flats: no biases, so the flats are stacked without removing the bias "
                    "(the flat correction will be a little too weak).")
            deps = [bias.path] if bias else []
            out["flats"] = get("flats", FLAT_STEM[bias is not None], deps,
                               bias.path if bias and todo["flats"] == "frames" else None)
    finally:
        try:
            cmd("cd", quote(lay.root))
        except Exception:
            pass

    for m in out.values():
        m.path = match_rows(m, lights, masters_dir, log)
    return out


def match_rows(m: Master, lights: LightsInfo, masters_dir: Path, log: Log) -> Path:
    """The master, with its rows in the lights' order: as is, or a flipped copy."""
    h = read_header(m.path)
    shape = h.shape
    if len(shape) != 2:
        raise LayoutError(
            f"the master {LABEL[m.kind]} {m.path.name} has {len(shape)} axes: it must be an "
            "undebayered (CFA) frame"
        )
    if shape != (lights.width, lights.height):
        raise LayoutError(
            f"the master {LABEL[m.kind]} {m.path.name} is {shape[0]}×{shape[1]} but the lights are "
            f"{lights.width}×{lights.height}"
        )
    if h.top_down == lights.top_down:
        return m.path
    masters_dir.mkdir(exist_ok=True)
    flipped = masters_dir / f"{m.path.stem}_rows{'TD' if lights.top_down else 'BU'}.fit"
    if not (flipped.is_file() and flipped.stat().st_mtime >= m.path.stat().st_mtime):
        write_flipped(m.path, flipped)
    log(f"Master {LABEL[m.kind]}: rows stored in the other order than the lights', using a flipped copy")
    return flipped
