"""Tiny FITS writer for the tests (16-bit unsigned or 32-bit float, any number of axes)."""
from __future__ import annotations

import struct
from pathlib import Path


def card(key: str, value) -> str:
    if isinstance(value, bool):
        v = "T" if value else "F"
    elif isinstance(value, str):
        v = "'" + value.replace("'", "''").ljust(8) + "'"
        return f"{key:<8}= {v:<20}".ljust(80)
    else:
        v = str(value)
    return f"{key:<8}= {v:>20}".ljust(80)


def write_fits(path: Path, width: int, height: int, cards: dict | None = None, *, naxis3: int = 0,
               bitpix: int = 16, pixels: list[int] | None = None) -> Path:
    """Pixels default to row index * 1000 + column, so row order is easy to check."""
    hdr = [card("SIMPLE", True), card("BITPIX", bitpix), card("NAXIS", 3 if naxis3 else 2),
           card("NAXIS1", width), card("NAXIS2", height)]
    if naxis3:
        hdr.append(card("NAXIS3", naxis3))
    if bitpix == 16:
        hdr += [card("BZERO", 32768), card("BSCALE", 1)]
    for k, v in (cards or {}).items():
        hdr.append(card(k, v))
    text = "".join(hdr) + "END".ljust(80)
    text += " " * (-len(text) % 2880)
    n = width * height * max(1, naxis3)
    if pixels is None:
        pixels = [(i // width % height) * 1000 + i % width for i in range(n)]
    if bitpix == 16:
        data = struct.pack(f">{n}H", *pixels)
        data = bytes(b ^ 0x80 if i % 2 == 0 else b for i, b in enumerate(data))  # BZERO 32768
    else:
        data = struct.pack(f">{n}f", *[float(p) for p in pixels])
    data += b"\0" * (-len(data) % 2880)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(text.encode("ascii") + data)
    return path


def read_rows(path: Path, width: int, height: int, header_size: int) -> list[list[int]]:
    """16-bit unsigned pixels as rows, in file order."""
    raw = path.read_bytes()[header_size : header_size + width * height * 2]
    vals = struct.unpack(f">{width * height}h", raw)
    vals = [v + 32768 for v in vals]
    return [vals[y * width : (y + 1) * width] for y in range(height)]


SEESTAR = {"CREATOR": "ZWO Seestar S50 Pro", "TELESCOP": "S50 Pro_8dc7900b", "BAYERPAT": "GRBG",
           "FILTER": "LP", "EXPTIME": 30.0, "FOCALLEN": 260.0, "XPIXSZ": 2.9}
