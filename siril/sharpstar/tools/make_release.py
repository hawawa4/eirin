"""Build the Siril script and the release zip.

    ./py tools/make_release.py CHECKPOINT VERSION

Writes dist/EirinSharpStar/ (script, models, README, LICENSE) and dist/EirinSharpStar-VERSION.zip
(one top-level EirinSharpStar/ folder, ready to add to Siril's script directories) plus its .sha256.
Publish (from siril/sharpstar/; tag prefix sharpstar-v so it never triggers the Eirin app's release
workflow, and --latest=false because the app's updater reads the repository's latest release):
    gh release create sharpstar-vVERSION dist/EirinSharpStar-VERSION.zip dist/EirinSharpStar-VERSION.zip.sha256 \\
        --repo hawawa4/eirin --latest=false --target main --title "EirinSharpStar VERSION" \\
        --notes-file <(./py tools/make_release.py --notes VERSION)
"""
import hashlib, os, re, subprocess, sys, zipfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
NAME = 'EirinSharpStar'


def notes(version):
    """The CHANGELOG.md section of this version."""
    text = open(os.path.join(ROOT, 'CHANGELOG.md')).read()
    m = re.search(rf'^## {re.escape(version)}\b.*?\n(.*?)(?=^## |\Z)', text, re.S | re.M)
    if not m:
        sys.exit(f'no "## {version}" section in CHANGELOG.md')
    return m.group(1).strip() + '\n'


def main():
    if len(sys.argv) == 3 and sys.argv[1] == '--notes':
        sys.stdout.write(notes(sys.argv[2])); return
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    ck, version = sys.argv[1], sys.argv[2]
    notes(version)   # fail early if the changelog entry is missing
    subprocess.run([sys.executable, os.path.join(ROOT, 'tools', 'build_plugin.py'), ck, version], check=True)
    src = os.path.join(ROOT, 'dist', NAME)
    files = ['EirinSharpStar.py', 'EirinSharpStar_model.pt', 'EirinSharpStar_model.onnx', 'README.md', 'LICENSE']
    missing = [f for f in files if not os.path.exists(os.path.join(src, f))]
    if missing:
        sys.exit(f'missing in {src}: {missing}')
    out = os.path.join(ROOT, 'dist', f'{NAME}-{version}.zip')
    with zipfile.ZipFile(out, 'w', zipfile.ZIP_DEFLATED) as z:
        for f in files:
            z.write(os.path.join(src, f), f'{NAME}/{f}')
    h = hashlib.sha256(open(out, 'rb').read()).hexdigest()
    open(out + '.sha256', 'w').write(f'{h}  {os.path.basename(out)}\n')
    print(f'{out}  {os.path.getsize(out) / 1e6:.1f} MB  sha256 {h}')


if __name__ == '__main__':
    main()
