#!/bin/sh
# Usage: tools/finalize.sh runs/v3/best.pt TAG VERSION
set -e
CK=$1; TAG=$2; VER=$3
cd "$(dirname "$0")/.."
./py bench/run_eirinsharpstar.py "$CK" "$TAG" 0.6 1.0 0.6:0.5
./py tools/make_report.py ss_${TAG}_s0.6 ss_${TAG}_s1.0 graxpert_s0.5 graxpert_s1.0 cc_a0.5 cc_a0.9 > /dev/null
./py tools/build_plugin.py "$CK" "$VER"
# full-size headless Siril test on a scratch copy (private cache, copied config)
T=${SCRATCH:-${TMPDIR:-/tmp}/eirinsharpstar-test}/fulltest
mkdir -p "$T/cache"; cp ~/.config/siril/config.1.4.ini "$T/config.ini"
cp example/NGC_6755_348x20s_2026-10-08_S50Pro_IRCUT_stack_spcc.fit "$T/full.fit"
cat > "$T/t.ssf" <<EOS
requires 1.4.0
load full.fit
pyscript $(pwd)/dist/EirinSharpStar/EirinSharpStar.py -strength=60
save full_out.fit
EOS
cd "$T" && XDG_CACHE_HOME="$T/cache" siril -i "$T/config.ini" -d "$T" -s "$T/t.ssf" 2>&1 | grep -E "EirinSharpStar|error|Error|Saving" | tail -8
