"""eirin-stack, Eirin's GPU stacker: finding it, the job spec, and running a job.

The contract is the one Eirin uses (stacker/src/job.rs, internal/nativestack in the Eirin
repository): a JSON job spec (version 1, unknown fields refused), JSON-lines events on stdout.
eirin-stack is GPL-3.0-or-later; this script only runs it as a separate program.
"""
from __future__ import annotations

import json
import os
import platform
import shutil
import subprocess
import sys
import threading
from collections import deque
from dataclasses import dataclass, field
from pathlib import Path
from typing import Callable

from .options import Options

SPEC_VERSION = 1
EXE_NAME = "eirin-stack.exe" if sys.platform == "win32" else "eirin-stack"
# Cards copied from the first sub to the outputs (the stacker keeps only an allowlist).
IDENTITY_KEYS = ["TELESCOP", "CREATOR", "INSTRUME"]


def platform_tag() -> str:
    """linux-x86_64, windows-x86_64, macos-arm64...: the bin/ subfolder of the release zip."""
    system = {"win32": "windows", "darwin": "macos"}.get(sys.platform, sys.platform.rstrip("0123456789"))
    machine = platform.machine().lower()
    machine = {"amd64": "x86_64", "x64": "x86_64", "aarch64": "arm64"}.get(machine, machine)
    return f"{system}-{machine}"


def candidates(saved: str, script_dir: Path) -> list[Path]:
    """Where to look, in order: the saved path, $EIRIN_STACK_EXE, the copy shipped with the
    script, Eirin's (next to eirin or on PATH)."""
    out = []
    for p in (saved, os.environ.get("EIRIN_STACK_EXE", "")):
        if p:
            out.append(Path(os.path.expanduser(p)))
    out += [
        script_dir / "bin" / platform_tag() / EXE_NAME,
        script_dir / "bin" / EXE_NAME,
        script_dir / EXE_NAME,
    ]
    found = shutil.which("eirin-stack")
    if found:
        out.append(Path(found))
    if sys.platform == "win32":
        for base in (os.environ.get("LOCALAPPDATA"), os.environ.get("ProgramFiles")):
            if base:
                out.append(Path(base) / "Eirin" / EXE_NAME)
    elif sys.platform == "darwin":
        out.append(Path("/Applications/Eirin.app/Contents/MacOS") / EXE_NAME)
    return out


def find(saved: str, script_dir: Path) -> Path | None:
    bundled = script_dir / "bin"
    for p in candidates(saved, script_dir):
        if not p.is_file():
            continue
        if not os.access(p, os.X_OK) and sys.platform != "win32" and bundled in p.parents:
            # Some unzip tools drop the executable bit of the copy shipped in the zip.
            try:
                p.chmod(p.stat().st_mode | 0o111)
            except OSError:
                pass
        if os.access(p, os.X_OK):
            return p
    return None


def _no_window() -> dict:
    """Keep a console window from flashing up on Windows."""
    if sys.platform == "win32":
        return {"creationflags": subprocess.CREATE_NO_WINDOW}
    return {}


def version(exe: Path) -> str:
    """'eirin-stack 0.1.0', or '' when it doesn't run."""
    try:
        r = subprocess.run([str(exe), "--version"], capture_output=True, text=True, timeout=20, **_no_window())
    except (OSError, subprocess.SubprocessError):
        return ""
    return r.stdout.strip() if r.returncode == 0 else ""


def doctor(exe: Path, env: dict | None = None) -> dict | None:
    """`eirin-stack doctor --json` (GPU, models, caches); None when it fails."""
    try:
        r = subprocess.run([str(exe), "doctor", "--json"], capture_output=True, text=True, timeout=90,
                           env=env, **_no_window())
    except (OSError, subprocess.SubprocessError):
        return None
    for line in reversed(r.stdout.splitlines()):  # GPU drivers print to stdout too
        line = line.strip()
        if line.startswith("{"):
            try:
                return json.loads(line)
            except ValueError:
                continue
    return None


@dataclass
class Outputs:
    stack: Path
    bge: Path | None = None
    color: Path | None = None


def unique_outputs(folder: Path, bge: bool, color: bool, stem: str = "eirin_stack") -> Outputs:
    """Output paths that don't exist yet (eirin-stack never overwrites): eirin_stack.fit,
    eirin_stack_bge.fit, eirin_stack_spcc.fit, else with _2, _3..."""
    n = 1
    while True:
        base = stem if n == 1 else f"{stem}_{n}"
        o = Outputs(
            folder / f"{base}.fit",
            folder / f"{base}_bge.fit" if bge else None,
            folder / f"{base}_spcc.fit" if color else None,
        )
        if not any(p is not None and p.exists() for p in (o.stack, o.bge, o.color)):
            return o
        n += 1


def build_spec(o: Options, subs: list[Path], work_dir: Path, outputs: Outputs,
               dark: Path | None = None, flat: Path | None = None, bias: Path | None = None,
               spcc: bool = False) -> dict:
    """The job spec (stacker/src/job.rs). Fields match Eirin's NativeSpec."""
    keep = {"fwhm": 100.0, "round": 100.0, "bkg": 100.0, "stars": 100.0}
    if o.filter_frames:
        keep = {"fwhm": o.keep_fwhm, "round": o.keep_round, "bkg": o.keep_bkg, "stars": o.keep_stars}
    calibration = {k: str(v) for k, v in (("dark", dark), ("flat", flat), ("bias", bias)) if v}
    spec = {
        "version": SPEC_VERSION,
        "subs": [str(p) for p in subs],
        "work_dir": str(work_dir),
        "stack": {
            "framing": o.framing,
            "mosaic_crop": "rotate",
            "keep": keep,
            "weighting": o.weighting,
            "drizzle": 1,
            "pixfrac": 0.8,
            "cpu": o.cpu,
        },
        "bge": {"enabled": bool(o.bge and outputs.bge), "smoothing": o.bge_smoothing},
        "color": {
            "enabled": bool(spcc and outputs.color),
            "sensor": o.sensor,
            "filter": o.filter,
            "whiteref": o.whiteref,
        },
        "outputs": {"stack": str(outputs.stack)},
        "copy_keys": IDENTITY_KEYS,
        "keywords": [{"key": "EIRINSTK", "value": "stack", "comment": "Stacked by EirinStack (Siril)"}],
    }
    if calibration:
        spec["calibration"] = calibration
    if spec["bge"]["enabled"]:
        spec["outputs"]["bge"] = str(outputs.bge)
    if spec["color"]["enabled"]:
        spec["outputs"]["color"] = str(outputs.color)
    return spec


@dataclass
class Result:
    ok: bool
    exit_code: int
    outputs: dict[str, str] = field(default_factory=dict)  # kind -> path
    stackcnt: int | None = None
    frames: list[dict] = field(default_factory=list)
    backend: str = ""
    error: str = ""
    warnings: list[str] = field(default_factory=list)
    seconds: float | None = None


def apply_event(res: Result, ev: dict) -> None:
    """Fold one event into the result."""
    kind = ev.get("event")
    if kind == "output" and isinstance(ev.get("path"), str):
        res.outputs[str(ev.get("kind"))] = ev["path"]
        if ev.get("kind") == "stack" and isinstance(ev.get("stackcnt"), int):
            res.stackcnt = ev["stackcnt"]
    elif kind == "frames":
        res.frames = ev.get("frames") or []
        res.backend = ev.get("backend") or ""
    elif kind == "warning":
        res.warnings.append(str(ev.get("msg", "")))
    elif kind == "error":
        res.error = str(ev.get("msg", ""))
    elif kind == "done":
        res.seconds = ev.get("seconds")


def parse_line(line: str) -> dict | None:
    """An event, or None for anything else (GPU drivers print to stdout too)."""
    line = line.strip()
    if not line.startswith("{"):
        return None
    try:
        ev = json.loads(line)
    except ValueError:
        return None
    return ev if isinstance(ev, dict) and "event" in ev else None


class Job:
    """A running eirin-stack job; cancel() stops it from another thread."""

    def __init__(self, exe: Path, spec: dict, spec_path: Path, env: dict | None = None):
        self.exe, self.spec, self.spec_path, self.env = exe, spec, spec_path, env
        self._proc: subprocess.Popen | None = None
        self._cancelled = False
        self._lock = threading.Lock()

    def cancel(self) -> None:
        with self._lock:
            self._cancelled = True
            if self._proc and self._proc.poll() is None:
                self._proc.kill()

    @property
    def cancelled(self) -> bool:
        return self._cancelled

    def run(self, on_event: Callable[[dict], None]) -> Result:
        self.spec_path.parent.mkdir(parents=True, exist_ok=True)
        self.spec_path.write_text(json.dumps(self.spec, indent=2), encoding="utf-8")
        res = Result(ok=False, exit_code=-1)
        stderr_tail: deque[str] = deque(maxlen=20)
        with self._lock:
            if self._cancelled:
                res.error = "cancelled"
                return res
            self._proc = subprocess.Popen(
                [str(self.exe), "job", "--spec", str(self.spec_path)],
                stdout=subprocess.PIPE, stderr=subprocess.PIPE, stdin=subprocess.DEVNULL,
                text=True, encoding="utf-8", errors="replace", bufsize=1, env=self.env, **_no_window(),
            )
        proc = self._proc

        def drain():
            for line in proc.stderr:
                if line.strip():
                    stderr_tail.append(line.rstrip())

        t = threading.Thread(target=drain, daemon=True)
        t.start()
        for line in proc.stdout:
            ev = parse_line(line)
            if ev is None:
                continue
            apply_event(res, ev)
            on_event(ev)
        res.exit_code = proc.wait()
        t.join(timeout=5)
        for stream in (proc.stdout, proc.stderr):
            stream.close()
        res.ok = res.exit_code == 0 and "stack" in res.outputs
        if self._cancelled:
            res.ok, res.error = False, "cancelled"
        elif not res.ok and not res.error:
            tail = " / ".join(list(stderr_tail)[-3:])
            res.error = f"eirin-stack exited with status {res.exit_code}" + (f": {tail}" if tail else "")
        return res


REASONS = {
    "registration": "didn't register",
    "fwhm": "blurry (FWHM)",
    "roundness": "elongated stars",
    "background": "bright background",
    "stars": "few stars",
}

STEP_LABELS = {
    "analyze": "Measuring frames",
    "register": "Registering frames",
    "stack": "Stacking",
    "crop": "Cropping to the data",
    "bge": "Background extraction",
    "color": "Colour calibration (SPCC)",
}


def frames_summary(frames: list[dict], backend: str = "") -> str:
    """'Kept 826 of 981 subs; left out: 120 blurry (FWHM), 35 bright background (Vulkan ...).'"""
    kept = 0
    count: dict[str, int] = {}
    for f in frames:
        if f.get("kept"):
            kept += 1
            continue
        for r in f.get("reasons") or []:
            count[r] = count.get(r, 0) + 1
    msg = f"Kept {kept} of {len(frames)} subs"
    if count:
        order = sorted(count, key=lambda r: (-count[r], r))
        msg += "; left out: " + ", ".join(f"{count[r]} {REASONS.get(r, r)}" for r in order)
    if backend:
        msg += f" ({backend})"
    return msg + "."
