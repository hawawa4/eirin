"""The working folder, laid out the way Siril's preprocessing scripts expect it.

    <folder>/lights/   the subs to stack (required)
    <folder>/darks/    optional; one file = a master dark, several = darks to stack
    <folder>/flats/    optional; idem
    <folder>/biases/   optional; idem (only used to calibrate the flats, or without darks)

Folder names are matched without regard to case, with the singular forms accepted too.
"""
from __future__ import annotations

from dataclasses import dataclass, field
from pathlib import Path

from .fitshead import Header, is_fits_name, read_header

KINDS = ("lights", "darks", "flats", "biases")
ALIASES = {
    "lights": ("lights", "light"),
    "darks": ("darks", "dark"),
    "flats": ("flats", "flat"),
    "biases": ("biases", "bias", "offsets", "offset"),
}
BAYER_PATTERNS = ("RGGB", "GRBG", "GBRG", "BGGR")
# Raw files Siril can convert but eirin-stack can't read: named in the error so the user knows why.
RAW_HINT = (".cr2", ".cr3", ".nef", ".arw", ".raf", ".orf", ".rw2", ".dng", ".pef", ".ser", ".avi", ".fz")


class LayoutError(Exception):
    """The folder can't be stacked as it is; the message says why, in plain words."""


@dataclass
class Layout:
    root: Path
    folders: dict[str, Path | None] = field(default_factory=dict)
    files: dict[str, list[Path]] = field(default_factory=dict)
    # Files in a frame folder that aren't FITS (raw photos, videos, notes...).
    other: dict[str, list[str]] = field(default_factory=dict)

    def count(self, kind: str) -> int:
        return len(self.files.get(kind, []))


def _find_folder(root: Path, kind: str) -> Path | None:
    try:
        entries = {p.name.lower(): p for p in root.iterdir() if p.is_dir()}
    except OSError:
        return None
    for name in ALIASES[kind]:
        if name in entries:
            return entries[name]
    return None


def scan(root: str | Path) -> Layout:
    root = Path(root)
    lay = Layout(root=root)
    for kind in KINDS:
        folder = _find_folder(root, kind)
        lay.folders[kind] = folder
        fits, other = [], []
        if folder is not None:
            for p in sorted(folder.iterdir(), key=lambda p: p.name):
                if not p.is_file() or p.name.startswith("."):
                    continue
                (fits if is_fits_name(p.name) else other).append(p)
        lay.files[kind] = fits
        lay.other[kind] = [p.name for p in other]
    return lay


@dataclass
class LightsInfo:
    count: int
    width: int
    height: int
    bayer: str
    top_down: bool
    exposure: float | None
    total_exposure: float
    filter: str
    camera: str
    header: Header  # the first light's


def camera_name(h: Header) -> str:
    for key in ("INSTRUME", "CREATOR", "TELESCOP"):
        v = h.get_str(key).strip()
        if v:
            return v
    return ""


def exposure_of(h: Header) -> float | None:
    for key in ("EXPTIME", "EXPOSURE"):
        v = h.get_float(key)
        if v is not None and v > 0:
            return v
    return None


def check_lights(lay: Layout, every: bool = True) -> LightsInfo:
    """Check that the lights can go to eirin-stack: colour (CFA) FITS of one size, Bayer pattern
    known, and rows stored the way their Bayer pattern is read. With every=False only the first
    light's header is read (quick, for a summary)."""
    if lay.folders.get("lights") is None:
        raise LayoutError(f"no lights folder in {lay.root} (expected lights/, darks/, flats/, biases/)")
    lights = lay.files["lights"]
    if not lights:
        raws = [n for n in lay.other["lights"] if n.lower().endswith(RAW_HINT)]
        if raws:
            raise LayoutError(
                f"the lights are not FITS files ({raws[0]}, ...). EirinStack reads FITS subs from "
                "colour astro cameras and smart telescopes; use Siril's own preprocessing scripts "
                "for camera raw files."
            )
        raise LayoutError(f"no FITS files in {lay.folders['lights']}")
    if len(lights) < 2:
        raise LayoutError("at least 2 lights are needed")

    first = read_header(lights[0])
    info = _light_info(lights[0], first)
    info.count = len(lights)
    if not every:
        info.total_exposure = (info.exposure or 0) * len(lights)
        return info
    total = 0.0
    for p in lights:
        h = first if p == lights[0] else read_header(p)
        other = _light_info(p, h)
        if (other.width, other.height) != (info.width, info.height):
            raise LayoutError(
                f"{p.name} is {other.width}×{other.height} but {lights[0].name} is "
                f"{info.width}×{info.height}: stack one camera and binning at a time"
            )
        if other.bayer != info.bayer or other.top_down != info.top_down:
            raise LayoutError(f"{p.name} has a different Bayer pattern or row order than {lights[0].name}")
        total += other.exposure or 0
    info.total_exposure = total
    return info


def _light_info(path: Path, h: Header) -> LightsInfo:
    shape = h.shape
    if len(shape) != 2 or min(shape) == 0:
        if len(shape) == 3:
            raise LayoutError(f"{path.name} is already debayered (3 channels); EirinStack needs the raw subs")
        raise LayoutError(f"{path.name} is not a 2-D image")
    bayer = h.get_str("BAYERPAT").strip().upper()
    if bayer not in BAYER_PATTERNS:
        what = f"BAYERPAT = {bayer!r}" if bayer else "no BAYERPAT keyword"
        raise LayoutError(
            f"{path.name} has {what}: EirinStack stacks colour (one-shot colour) subs only. "
            "For a mono camera, use Siril's own preprocessing scripts."
        )
    order = h.get_str("ROWORDER").strip().upper()
    if order == "BOTTOM-UP":
        # Siril (and its raw converter) writes BOTTOM-UP with the Bayer pattern given top-down;
        # eirin-stack reads the pattern in file order, so the colours would come out wrong.
        raise LayoutError(
            f"{path.name} has ROWORDER = 'BOTTOM-UP' (written by Siril or converted from a raw "
            "file). EirinStack needs the subs as the camera wrote them."
        )
    return LightsInfo(
        count=0,
        width=shape[0],
        height=shape[1],
        bayer=bayer,
        top_down=order == "TOP-DOWN",
        exposure=exposure_of(h),
        total_exposure=0.0,
        filter=h.get_str("FILTER").strip(),
        camera=camera_name(h),
        header=h,
    )


def describe(lay: Layout) -> str:
    """One line for the dialog: what was found."""
    parts = []
    for kind in KINDS:
        n = lay.count(kind)
        if lay.folders.get(kind) is None:
            continue
        if kind != "lights" and n == 1:
            parts.append(f"master {kind[:-1] if kind != 'biases' else 'bias'}")
        else:
            parts.append(f"{n} {kind}")
    return ", ".join(parts) if parts else "no lights/, darks/, flats/ or biases/ folder"


def format_duration(seconds: float) -> str:
    seconds = int(round(seconds))
    h, rest = divmod(seconds, 3600)
    m, s = divmod(rest, 60)
    if h:
        return f"{h} h {m:02d} min"
    if m:
        return f"{m} min {s:02d} s" if s else f"{m} min"
    return f"{s} s"
