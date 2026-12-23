#!/bin/sh
# Runs the plugin tests inside a real KOReader.
#   KOREADER=/path/to/lib/koreader koreader/tests/run.sh
# Needs python3 with the "cryptography" package for the test servers.
set -eu
export PYTHONDONTWRITEBYTECODE=1
: "${KOREADER:?set KOREADER to the lib/koreader folder of a KOReader Linux release}"
tests=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
python3 "$tests/servers.py" "$work" &
servers=$!
trap 'kill "$servers" 2>/dev/null || true; rm -rf "$work"' EXIT INT TERM
i=0
while [ ! -f "$work/ports.json" ]; do
    i=$((i + 1))
    if [ "$i" -gt 100 ] || ! kill -0 "$servers" 2>/dev/null; then echo "test servers did not start" >&2; exit 1; fi
    sleep 0.1
done
mkdir -p "$work/koreader/plugins" "$work/home"
ln -s "$tests/../babel.koplugin" "$work/koreader/plugins/babel.koplugin"
cd "$KOREADER"
KO_HOME="$work/koreader" ./luajit "$tests/run.lua" "$tests" "$work"

# The whole plugin inside KOReader, on a screen the size of a Libra 2.
# SHOTS=<dir> keeps screenshots.
export KO_HOME="$work/koreader" SDL_VIDEODRIVER=dummy EMULATE_READER_W=1264 EMULATE_READER_H=1680 EMULATE_READER_DPI=300
rm -f "$work"/babel.requests
timeout 180 ./luajit "$tests/e2e.lua" "$tests" "$work" "${SHOTS:-}" > "$work/e2e.log" 2>&1 || {
    grep -v "^ffi\|^lib\|^has " "$work/e2e.log" | tail -60; exit 1; }
grep "^E2E" "$work/e2e.log"
# K-12: the token and password appear nowhere. Titles and book text appear only
# in KOReader's own lines that name the file (file names carry the title, K-7).
if grep -E "bbl_|correct horse" "$work/e2e.log" ||
    grep -v "/Babel/" "$work/e2e.log" | grep -E "The Long Paragraphs|Quiet window|From the phone"; then
    echo "a secret or private text reached the log" >&2; exit 1
fi
