#!/bin/sh
# Runs the plugin tests inside a real KOReader.
#   KOREADER=/path/to/lib/koreader koreader/tests/run.sh
# Needs python3 with the "cryptography" package for the test servers.
set -eu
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
mkdir "$work/koreader"
cd "$KOREADER"
KO_HOME="$work/koreader" ./luajit "$tests/run.lua" "$tests" "$work"
