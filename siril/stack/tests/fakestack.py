"""A stand-in for eirin-stack: same command line and events, writes small FITS outputs.

FAKE_STACK_MODE: ok (default) | fail | slow (waits so the test can cancel it)
"""
import json
import os
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from fitsutil import write_fits  # noqa: E402


def main():
    if sys.argv[1:] == ["--version"]:
        print("eirin-stack 0.0.0-fake")
        return 0
    if sys.argv[1:2] == ["doctor"]:
        print("some driver noise")
        print(json.dumps({"version": "0.0.0-fake", "gpu": "Fake GPU"}))
        return 0
    assert sys.argv[1:3] == ["job", "--spec"], sys.argv
    spec = json.loads(Path(sys.argv[3]).read_text())
    copy = os.environ.get("FAKE_STACK_SPEC_COPY")
    if copy:
        Path(copy).write_text(json.dumps(spec))
    mode = os.environ.get("FAKE_STACK_MODE", "ok")
    ev = lambda **e: print(json.dumps(e), flush=True)  # noqa: E731
    n = len(spec["subs"])
    ev(event="start", version="0.0.0-fake", subs=n)
    print("WARNING: radv is not a conformant Vulkan implementation")  # driver noise on stdout
    ev(event="framing", mode="min", detail="pointings spread 0.01 of the field")
    for i in range(0, n + 1):
        ev(event="step", step="analyze", label="Measuring frames", done=i, total=n)
    if mode == "slow":
        time.sleep(30)
    if mode == "fail":
        print("panic: out of memory", file=sys.stderr)
        ev(event="error", step="stack", msg="out of GPU memory")
        ev(event="done", ok=False, seconds=1.0)
        return 1
    ev(event="step", step="register", label="Registering frames")
    ev(event="step", step="stack", label="Stacking")
    frames = [{"file": s, "registered": True, "kept": i > 0, "reasons": [] if i else ["fwhm"]} for i, s in enumerate(spec["subs"])]
    ev(event="frames", total=n, registered=n, kept=n - 1, backend="Fake GPU", frames=frames)
    for kind in ("stack", "bge", "color"):
        out = spec["outputs"].get(kind)
        if out:
            write_fits(Path(out), 4, 4, {"STACKCNT": n - 1}, naxis3=3, bitpix=-32)
            ev(event="output", kind=kind, path=out, width=4, height=4, stackcnt=n - 1)
    if spec["color"]["enabled"]:
        ev(event="warning", step="color", msg="only 12 Gaia stars")
    ev(event="done", ok=True, seconds=3.5)
    return 0


if __name__ == "__main__":
    sys.exit(main())
