"""Build the EirinStack release zip.

    python3 tools/make_release.py VERSION [EIRIN_STACK_BINARY]   build dist/EirinStack-VERSION.zip
    python3 tools/make_release.py --check VERSION                VERSION and CHANGELOG.md agree?

Releases are built by CI, not here: `just stack-script-release VERSION` pushes the tag
stack-vVERSION, and .github/workflows/siril-stack.yml builds eirin-stack on ubuntu-22.04 (the
app's glibc baseline; a binary built on a newer distro won't start on older ones), runs this, and
publishes the zip with --latest=false (the app's updater reads the repository's latest release).

The binary defaults to ../../stacker/target/release/eirin-stack; it goes in bin/<platform>/ next to
the script, with its GPL licence text. Writes dist/EirinStack-VERSION.zip (one top-level
EirinStack/ folder, ready to add to Siril's script directories), its .sha256, and dist/notes.md
(the release notes: the CHANGELOG.md section plus what was bundled).
"""
import hashlib
import os
import re
import stat
import subprocess
import sys
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
REPO = ROOT.parent.parent
NAME = "EirinStack"
# The bundled binary is built on this machine; name its platform the way the script looks it up.
sys.path.insert(0, str(ROOT))
from eirinstack.stacker import EXE_NAME, platform_tag  # noqa: E402


def notes(version):
    """The CHANGELOG.md section of this version."""
    text = (ROOT / "CHANGELOG.md").read_text()
    m = re.search(rf"^## {re.escape(version)}\b.*?\n(.*?)(?=^## |\Z)", text, re.S | re.M)
    if not m:
        sys.exit(f'no "## {version}" section in CHANGELOG.md')
    return m.group(1).strip() + "\n"


def check(version):
    """VERSION in EirinStack.py and a CHANGELOG.md section must both name this version."""
    if not re.fullmatch(r"\d+\.\d+\.\d+", version):
        sys.exit(f"{version!r} is not a version (X.Y.Z)")
    notes(version)
    script = (ROOT / "EirinStack.py").read_text()
    if f'VERSION = "{version}"' not in script:
        sys.exit(f'EirinStack.py does not say VERSION = "{version}"')


def main():
    if len(sys.argv) == 3 and sys.argv[1] == "--check":
        check(sys.argv[2])
        print(f"EirinStack {sys.argv[2]}: VERSION and CHANGELOG.md agree")
        return
    if len(sys.argv) not in (2, 3):
        sys.exit(__doc__)
    version = sys.argv[1]
    check(version)
    exe = Path(sys.argv[2]) if len(sys.argv) == 3 else REPO / "stacker" / "target" / "release" / EXE_NAME
    if not exe.is_file():
        sys.exit(f"{exe} not found: run `just build-stacker` first")
    stacker_version = subprocess.run([str(exe), "--version"], capture_output=True, text=True, check=True).stdout.strip()
    # The newest glibc symbol version it links against = the oldest glibc it runs on.
    glibc = max((tuple(map(int, m)) for m in re.findall(rb"GLIBC_(\d+)\.(\d+)", exe.read_bytes())), default=None)
    needs = f" (needs glibc {glibc[0]}.{glibc[1]} or later)" if glibc else ""

    files = [(ROOT / "EirinStack.py", "EirinStack.py"), (ROOT / "README.md", "README.md"),
             (ROOT / "CHANGELOG.md", "CHANGELOG.md"), (ROOT / "LICENSE", "LICENSE")]
    files += [(p, f"eirinstack/{p.name}") for p in sorted((ROOT / "eirinstack").glob("*.py"))]
    files.append((REPO / "stacker" / "LICENSE", "bin/eirin-stack-LICENSE.txt"))

    out = ROOT / "dist" / f"{NAME}-{version}.zip"
    out.parent.mkdir(exist_ok=True)
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for src, name in files:
            z.write(src, f"{NAME}/{name}")
        info = zipfile.ZipInfo.from_file(exe, f"{NAME}/bin/{platform_tag()}/{EXE_NAME}")
        info.external_attr = (stat.S_IFREG | 0o755) << 16  # executable once unzipped
        info.compress_type = zipfile.ZIP_DEFLATED
        z.writestr(info, exe.read_bytes())
    h = hashlib.sha256(out.read_bytes()).hexdigest()
    (out.parent / (out.name + ".sha256")).write_text(f"{h}  {out.name}\n")
    (out.parent / "notes.md").write_text(
        notes(version)
        + f"\n---\n\nInstall: unzip, then add the `EirinStack` folder to Siril's *Preferences → Scripts → "
        f"Script storage directories* (Siril 1.4 or later); see the "
        f"[README](https://github.com/hawawa4/eirin/tree/stack-v{version}/siril/stack#readme).\n\n"
        f"Bundles {stacker_version} for {platform_tag()}{needs}. eirin-stack is GPL-3.0-or-later; its "
        f"source is `stacker/` at this tag.\n"
    )
    print(f"{out}  {os.path.getsize(out) / 1e6:.1f} MB  sha256 {h}  ({stacker_version}, {platform_tag()}{needs})")


if __name__ == "__main__":
    main()
