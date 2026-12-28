"""SPCC sensor and filter names: guessed for a Seestar, else listed from Siril's SPCC database.

eirin-stack's colour calibration takes the names Siril's SPCC uses (siril-spcc-database); it
never guesses them, so the script does for the cameras it knows (the same rules as Eirin's
internal/stacking/scope.go) and lets the user pick otherwise.
"""
from __future__ import annotations

import json
import os
import re
import sys
from pathlib import Path

from .fitshead import Header

DEFAULT_WHITEREF = "Average Spiral Galaxy"
UVIR = "UV/IR Block"
SEESTAR_LP = "ZWO Seestar LP"

_MODEL_RE = re.compile(r"(?i)(?:^|[^a-z0-9])(S50|S30)(?:[\s_-]?(Pro))?(?:[^a-z0-9]|$)")
# The S30 Pro has no entry of its own: it uses the Sony IMX585 it is built on.
SEESTAR_SENSORS = {
    "S30": "ZWO Seestar S30",
    "S30 Pro": "Sony IMX585",
    "S50": "ZWO Seestar S50",
    "S50 Pro": "ZWO Seestar S50 Pro",
}


def seestar_model(h: Header) -> str:
    """'S50', 'S50 Pro', 'S30', 'S30 Pro' or '' from TELESCOP / CREATOR / INSTRUME."""
    values = [h.get_str(k) for k in ("TELESCOP", "CREATOR", "INSTRUME")]
    for v in values:
        m = _MODEL_RE.search(v)
        if m:
            return m.group(1).upper() + (" Pro" if m.group(2) else "")
    if any(v.strip().lower() == "imx585" for v in values):
        return "S30 Pro"
    return ""


def guess(h: Header) -> tuple[str, str]:
    """(sensor, filter) for the lights' camera, ('', '') when it isn't one we know."""
    model = seestar_model(h)
    if not model:
        return "", ""
    filt = SEESTAR_LP if h.get_str("FILTER").strip().upper() == "LP" else UVIR
    return SEESTAR_SENSORS[model], filt


def _user_data_dir() -> Path:
    """GLib's user data dir, where Siril keeps the SPCC database it syncs."""
    if sys.platform == "win32":
        return Path(os.environ.get("LOCALAPPDATA") or Path.home() / "AppData" / "Local")
    if sys.platform == "darwin":
        return Path.home() / "Library" / "Application Support"
    xdg = os.environ.get("XDG_DATA_HOME")
    return Path(xdg) if xdg and os.path.isabs(xdg) else Path.home() / ".local" / "share"


def find_database(siril_userdata: str | None = None) -> Path | None:
    """Siril's SPCC database, else eirin-stack's own copy; None when neither is there."""
    candidates = []
    if os.environ.get("EIRIN_STACK_SPCC_DB"):
        candidates.append(Path(os.environ["EIRIN_STACK_SPCC_DB"]))
    if siril_userdata:
        candidates += [Path(siril_userdata).parent / "siril-spcc-database", Path(siril_userdata) / "siril-spcc-database"]
    candidates.append(_user_data_dir() / "siril-spcc-database")
    cache = os.environ.get("EIRIN_STACK_CACHE")
    candidates.append((Path(cache) if cache else Path.home() / ".cache" / "eirin-stack") / "siril-spcc-database")
    for c in candidates:
        if (c / "osc_sensors").is_dir() and (c / "wb_refs").is_dir():
            return c
    return None


def _names(folder: Path, keys: tuple[str, ...]) -> set[str]:
    names: set[str] = set()
    if not folder.is_dir():
        return names
    for p in folder.glob("*.json"):
        if "schema" in p.name.lower():
            continue
        try:
            data = json.loads(p.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            continue
        for o in data if isinstance(data, list) else [data]:
            if not isinstance(o, dict):
                continue
            for k in keys:
                v = o.get(k)
                if isinstance(v, str) and v.strip():
                    names.add(v.strip())
                    break
    return names


def sensors(db: Path | None) -> list[str]:
    """OSC sensor names (eirin-stack matches the 'model' field, as Siril shows it)."""
    names = set(SEESTAR_SENSORS.values())
    if db:
        names |= _names(db / "osc_sensors", ("model", "name"))
    return sorted(names, key=str.lower)


def filters(db: Path | None) -> list[str]:
    names = {UVIR, SEESTAR_LP}
    if db:
        for sub in ("osc_filters", "osc_lpf"):
            names |= _names(db / sub, ("name", "model"))
    return ["No filter"] + sorted(names, key=str.lower)


def white_refs(db: Path | None) -> list[str]:
    names = {DEFAULT_WHITEREF}
    if db:
        names |= _names(db / "wb_refs", ("name", "model"))
    return sorted(names, key=str.lower)
