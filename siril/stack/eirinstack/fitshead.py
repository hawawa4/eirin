"""Just enough FITS: read a primary header, and flip a 2-D image's rows without decoding it.

No numpy or astropy: the script must work in a fresh Siril, and both jobs only need the header
cards and the raw data bytes.
"""
from __future__ import annotations

import os
from pathlib import Path

BLOCK = 2880
CARD = 80
FITS_EXTENSIONS = (".fit", ".fits", ".fts")


def is_fits_name(name: str) -> bool:
    return name.lower().endswith(FITS_EXTENSIONS)


class Header:
    """The primary header's cards, in order, and the size of the header in bytes."""

    def __init__(self, cards: list[str], size: int):
        self.cards = cards
        self.size = size
        self._values: dict[str, str] = {}
        for c in cards:
            key = c[:8].strip()
            if c[8:10] == "= " and key and key not in self._values:
                self._values[key] = _value_text(c[10:])

    def __contains__(self, key: str) -> bool:
        return key in self._values

    def get_str(self, key: str, default: str = "") -> str:
        v = self._values.get(key)
        if v is None:
            return default
        if v.startswith("'"):
            return v[1:-1].replace("''", "'").rstrip() if v.endswith("'") else v[1:].rstrip()
        return v

    def get_float(self, key: str) -> float | None:
        v = self._values.get(key)
        if v is None or v.startswith("'"):
            return None
        try:
            return float(v.replace("D", "E"))
        except ValueError:
            return None

    def get_int(self, key: str) -> int | None:
        f = self.get_float(key)
        return None if f is None else int(f)

    @property
    def shape(self) -> tuple[int, ...]:
        """(NAXIS1, NAXIS2, ...), () when there is no image."""
        n = self.get_int("NAXIS") or 0
        return tuple(self.get_int(f"NAXIS{i}") or 0 for i in range(1, n + 1))

    @property
    def top_down(self) -> bool:
        """ROWORDER = 'TOP-DOWN'. Without the card, FITS rows go bottom-up."""
        return self.get_str("ROWORDER").strip().upper() == "TOP-DOWN"


def _value_text(s: str) -> str:
    """The value part of a card: a quoted string (quotes kept) or the text before the comment."""
    s = s.strip()
    if s.startswith("'"):
        i = 1
        while i < len(s):
            if s[i] == "'":
                if i + 1 < len(s) and s[i + 1] == "'":
                    i += 2
                    continue
                return s[: i + 1]
            i += 1
        return s
    return s.split("/", 1)[0].strip()


def read_header(path: str | os.PathLike) -> Header:
    """The primary header of a FITS file. Raises ValueError when it is not one."""
    cards: list[str] = []
    with open(path, "rb") as f:
        while True:
            block = f.read(BLOCK)
            if len(block) < BLOCK:
                raise ValueError(f"{path}: not a FITS file (no END card)")
            text = block.decode("ascii", errors="replace")
            if not cards and not text.startswith("SIMPLE"):
                raise ValueError(f"{path}: not a FITS file")
            for i in range(0, BLOCK, CARD):
                card = text[i : i + CARD]
                if card[:8].rstrip() == "END":
                    return Header(cards, f.tell())
                cards.append(card)


def _card(key: str, value: str, comment: str = "") -> str:
    c = f"{key:<8}= {value:>20}"
    if comment:
        c += f" / {comment}"
    return f"{c:<80}"[:80]


def write_flipped(src: str | os.PathLike, dst: str | os.PathLike) -> None:
    """Copy a 2-D FITS image with its rows in the opposite order and ROWORDER changed to match.

    The pixels are the same; only their order in the file changes. Used to give a master frame
    the same row order as the lights, since eirin-stack reads both in file order.
    """
    h = read_header(src)
    shape = h.shape
    if len(shape) != 2:
        raise ValueError(f"{src}: expected a 2-D image, got NAXIS={len(shape)}")
    bitpix = h.get_int("BITPIX") or 0
    width, height = shape
    row = width * abs(bitpix) // 8
    new_order = "BOTTOM-UP" if h.top_down else "TOP-DOWN"
    cards = [c for c in h.cards if c[:8].strip() != "ROWORDER"]
    cards.append(_card("ROWORDER", f"'{new_order}'", "Order of the rows in the image array"))
    head = "".join(cards) + f"{'END':<80}"
    head += " " * (-len(head) % BLOCK)
    tmp = Path(str(dst) + ".part")
    with open(src, "rb") as f, open(tmp, "wb") as out:
        f.seek(h.size)
        data = f.read(row * height)
        if len(data) < row * height:
            raise ValueError(f"{src}: the image data is truncated")
        out.write(head.encode("ascii"))
        for y in range(height - 1, -1, -1):
            out.write(data[y * row : (y + 1) * row])
        out.write(b"\0" * (-(row * height) % BLOCK))
    os.replace(tmp, dst)
