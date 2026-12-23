#!/bin/sh
# The plugin inside KOReader against the real Babel server, with a second
# client playing the phone.
#   (cd server && go build -o /tmp/babel ./cmd/babel)
#   BABEL=/tmp/babel KOREADER=/path/to/lib/koreader koreader/tests/live.sh
set -eu
: "${KOREADER:?set KOREADER}" "${BABEL:?set BABEL to a built server}"
tests=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
mkdir -p "$work/data" "$work/books" "$work/koreader/plugins" "$work/home"
ln -s "$tests/../babel.koplugin" "$work/koreader/plugins/babel.koplugin"
port=$((20000 + $$ % 20000))
BABEL_DATA="$work/data" BABEL_BOOKS="$work/books" BABEL_LISTEN="127.0.0.1:$port" BABEL_METADATA=off \
    "$BABEL" serve --dev > "$work/server.log" 2>&1 &
server=$!
trap 'kill "$server" 2>/dev/null || true; rm -rf "$work"' EXIT INT TERM
i=0
until grep -q "msg=listening\|\"listening\"\| listening " "$work/server.log" && [ -f "$work/data/dev-ca.pem" ]; do
    i=$((i + 1))
    if [ "$i" -gt 100 ] || ! kill -0 "$server" 2>/dev/null; then cat "$work/server.log" >&2; exit 1; fi
    sleep 0.1
done
code=$(sed -n 's/.*setup code: *//p' "$work/server.log")
cd "$KOREADER"
export KO_HOME="$work/koreader" SDL_VIDEODRIVER=dummy EMULATE_READER_W=1264 EMULATE_READER_H=1680 EMULATE_READER_DPI=300
timeout 180 ./luajit "$tests/live.lua" "$tests" "$work" "$port" "$code" > "$work/live.log" 2>&1 || {
    grep -v "^ffi\|^lib\|^has \| DEBUG " "$work/live.log" | tail -40; tail -20 "$work/server.log"; exit 1; }
grep "^LIVE" "$work/live.log"
